package main

// Step 3: every MeshData stem of the Store as one uncompressed GLB (export_meshes.py): all LODs, all subsets, all parts.
// Outputs: meshes/<game path of stem>.glb, meshes/index.json, meshes/vertex_layouts.json, raw_buffers/<stem>_lodN.bin.

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bc2export/internal/glb"
	"bc2export/internal/meshfmt"
)

const noBlueprint = "(none)"

var (
	lodFile   = regexp.MustCompile(`(?i)^(.*)_lod(\d+)_data\.res$`)
	lodPrefix = regexp.MustCompile(`(?i)^.*lod\d+\|`)
)

// ---- placements (export_b_garage.load_placements with an unlimited radius: name, source, mesh and blueprint)

type placeRow struct {
	name, source, mesh, blueprint string // blueprint "" is None
}

var groupSource = map[string]string{
	"GameSharedResources.ForestEntityData":                 "ForestEntityData",
	"GameSharedResources.MiddlegrowthModelGroupEntityData": "MiddlegrowthModelGroupEntityData",
	"GameSharedResources.RigidModelGroupEntityData":        "RigidModelGroupEntityData",
	"GameSharedResources.StaticModelGroupEntityData":       "StaticModelGroupEntityData",
}

func (s *store) loadMeshPlacements(level string) ([]placeRow, error) {
	doc := s.loadTree("Levels/" + level + ".dbx")
	if doc == nil {
		return nil, fmt.Errorf("no JSON tree for Levels/%s.dbx", level)
	}
	var lvl *jnode
	for _, i := range doc.instances() {
		if i.Attrs["type"] == "GameSharedResources.LevelData" {
			lvl = i
			break
		}
	}
	if lvl == nil {
		return nil, fmt.Errorf("no LevelData")
	}
	var objects []*jnode
	for _, g := range items(lvl, "Objects") {
		objects = append(objects, doc.instance(g))
	}
	var rows []placeRow
	for _, inst := range objects {
		if inst == nil || inst.Attrs["type"] != "Entity.ReferenceObjectData" {
			continue
		}
		tr := field1(inst, "Transform")
		target := refOf(field1(inst, "ReferencedObject"))
		if tr == nil || tr.Count != 16 || tr.Width != 4 || target == "" {
			continue
		}
		partition, guid := refPartition(target), refGUID(target)
		bpDoc := s.loadTree(partition + ".dbx")
		if bpDoc == nil {
			continue
		}
		bp := bpDoc.instance(guid)
		entity := bp
		if bp != nil {
			if o := refOf(field1(bp, "Object")); o != "" {
				entity = bpDoc.instance(refGUID(o))
			}
		}
		if entity == nil {
			continue
		}
		meshRef := refOf(field1(entity, "Mesh"))
		if meshRef == "" {
			continue
		}
		name, _ := textOf(field1(entity, "Name"))
		if name == "" {
			name = partition
		}
		rows = append(rows, placeRow{name: name, source: "reference", mesh: refPartition(meshRef), blueprint: partition})
	}
	for _, group := range objects {
		if group == nil {
			continue
		}
		source, ok := groupSource[group.Attrs["type"]]
		if !ok {
			continue
		}
		for _, mg := range items(group, "MemberDatas") {
			member := doc.instance(mg)
			if member == nil {
				continue
			}
			me := doc.instance(refOf(field1(member, "MeshEntityType")))
			meshRef := refOf(field1(me, "Mesh"))
			if meshRef == "" {
				continue
			}
			bp := ""
			if mt := refOf(field1(member, "MemberType")); mt != "" {
				bp = refPartition(mt)
			}
			name, _ := textOf(field1(member, "Name"))
			if name == "" {
				name = refPartition(meshRef)
			}
			sp := field1(member, "SpawnDatas")
			if sp == nil {
				continue
			}
			for _, spawn := range sp.Children {
				en := field1(spawn, "Enumeration")
				if en == nil || len(en.Int32) == 0 {
					continue
				}
				rows = append(rows, placeRow{name: name, source: source, mesh: refPartition(meshRef), blueprint: bp})
			}
		}
	}
	return rows, nil
}

// category is export_full_map.category.
func category(r placeRow, meshType int) string {
	name := strings.ToLower(r.name)
	short := name
	if i := strings.LastIndex(name, "/"); i >= 0 {
		short = name[i+1:]
	}
	hasPrefix := func(prefixes ...string) bool {
		for _, p := range prefixes {
			if strings.HasPrefix(short, p) {
				return true
			}
		}
		return false
	}
	if strings.Contains(name, "invisiblewall") || hasPrefix("invwall", "occluder") {
		return "invisible"
	}
	// Vietnam (2026-11-22, not in Python; no older map has such a name): Bd_Mountain_01, Valley_BG_01 (hundreds of metres of backdrop) and the
	// NAM_Mist planes are backdrop too (no collision, drawn as backdrop).
	if hasPrefix("backdrop", "smokepillar", "bdmountain", "bdsmoke", "harbourbd", "bd_", "nam_mist") || strings.Contains(short, "backdrop") || strings.Contains(short, "_bg_") {
		return "backdrop"
	}
	if meshType == 4 || strings.Contains(name, "vegetation") || r.source == "ForestEntityData" || r.source == "MiddlegrowthModelGroupEntityData" {
		return "vegetation"
	}
	return "objects"
}

// ---- blueprint health tables

type healthRow struct {
	component *string
	health    float64
	rank, of  int
}

type bpTable struct {
	found   bool
	damaged map[string]bool
	list    []string // sorted
	names   map[string][]healthRow
}

type namedTable struct {
	name string
	t    *bpTable
}

func cleanFloat9(v float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 9, 64), 64)
	return r
}

// firstFloat is node.floats()[0], or ok false.
func firstFloat(n *jnode) (float64, bool) {
	if n == nil || n.Width != 4 || n.Count < 1 || len(n.BeHex) < 8 {
		return 0, false
	}
	b, err := hex.DecodeString(n.BeHex[:8])
	if err != nil {
		return 0, false
	}
	return float64(math.Float32frombits(binary.BigEndian.Uint32(b))), true
}

// healthTable is health_table + damaged_parts for one blueprint ("" is None). Not goroutine-safe (loadTree caches).
func (s *store) healthTable(blueprint string) *bpTable {
	t := &bpTable{damaged: map[string]bool{}, names: map[string][]healthRow{}}
	path := blueprint + ".dbx"
	if blueprint == "" || !s.has(path) {
		return t
	}
	doc := s.loadTree(path)
	if doc == nil {
		return t
	}
	intact, lower := map[string]bool{}, map[string]bool{}
	for _, inst := range doc.instances() {
		if inst.Attrs["type"] != "GameSharedResources.PartComponentData" {
			continue
		}
		type state struct {
			health float64
			mesh   string
		}
		var states []state
		for _, g := range items(inst, "HealthStates") {
			var st *jnode
			if g != "" {
				st = doc.instance(refGUID(g))
			}
			if st == nil {
				continue
			}
			if h, ok := firstFloat(field1(st, "Health")); ok {
				mn, _ := textOf(field1(st, "MeshName"))
				states = append(states, state{h, strings.ToLower(mn)})
			}
		}
		if len(states) == 0 {
			continue
		}
		t.found = true
		sort.SliceStable(states, func(i, j int) bool { return -states[i].health < -states[j].health })
		intact[states[0].mesh] = true
		for _, st := range states[1:] {
			lower[st.mesh] = true
		}
		var comp *string
		if c, ok := textOf(field1(inst, "Name")); ok {
			comp = &c
		}
		for rank, st := range states {
			if st.mesh != "" {
				t.names[st.mesh] = append(t.names[st.mesh], healthRow{comp, cleanFloat9(st.health), rank, len(states)})
			}
		}
	}
	for name := range lower {
		if name != "" && !intact[name] {
			t.damaged[name] = true
			t.list = append(t.list, name)
		}
	}
	sort.Strings(t.list)
	return t
}

// bare part name: without its 'export|lodN|' prefixes, lower-cased.
func barePartName(name string) string {
	if !strings.Contains(name, "|") {
		return strings.ToLower(name)
	}
	if loc := lodPrefix.FindStringIndex(name); loc != nil {
		return strings.ToLower(name[loc[1]:])
	}
	return strings.ToLower(name[strings.LastIndex(name, "|")+1:])
}

type partFlags struct {
	initial   map[string]bool
	health    *glb.Obj
	healthN   int
	initialOb *glb.Obj
}

func stateFlags(name string, tables []namedTable) partFlags {
	bare := barePartName(name)
	f := partFlags{initial: map[string]bool{}, health: glb.NewObj(), initialOb: glb.NewObj()}
	for _, nt := range tables {
		init := !nt.t.damaged[bare]
		f.initial[nt.name] = init
		f.initialOb.Set(nt.name, init)
		if rows := nt.t.names[bare]; len(rows) > 0 {
			arr := make([]any, len(rows))
			for i, r := range rows {
				var comp any
				if r.component != nil {
					comp = *r.component
				}
				arr[i] = glb.NewObj("component", comp, "health", r.health, "rank", r.rank, "of", r.of)
			}
			f.health.Set(nt.name, arr)
			f.healthN++
		}
	}
	return f
}

func damageLabel(initial map[string]bool, healthN int, tables []namedTable) string {
	if len(tables) == 0 {
		return "no_blueprint"
	}
	any := false
	for _, nt := range tables {
		if nt.t.found {
			any = true
		}
	}
	if !any {
		return "no_health_data"
	}
	if healthN == 0 {
		return "not_in_health_states"
	}
	all, some := true, false
	for _, v := range initial {
		all = all && v
		some = some || v
	}
	if all {
		return "initial"
	}
	if !some {
		return "lower_state"
	}
	return "mixed_by_blueprint"
}

func initialStateValue(initial map[string]bool) any {
	seen := map[bool]bool{}
	for _, v := range initial {
		seen[v] = true
	}
	if len(seen) == 1 {
		for v := range seen {
			return v
		}
	}
	return nil
}

// ---- jobs and results

type meshJob struct {
	stem       string
	lods       map[int]string
	kind       string
	hasKind    bool
	placed     bool
	placements int
	tables     []namedTable
}

type lodRow struct {
	file                                                                   string
	subsets, primitives, vertices, triangles, nondeg, crossing, degenerate int
}

type lod0Prim struct {
	zonly        bool
	nondeg       int
	counted      bool
	hasName      bool
	initial      map[string]bool
	libUsesParts bool
}

type sampleSet struct {
	keys []string
	m    map[string][]float64
}

func (s *sampleSet) add(k string, v float64) {
	if s.m == nil {
		s.m = map[string][]float64{}
	}
	if _, ok := s.m[k]; !ok {
		s.keys = append(s.keys, k)
	}
	s.m[k] = append(s.m[k], v)
}

type layoutEntry struct {
	id               string
	meshType, stride int
	fields           []meshfmt.Field
	text             string
	subsets          int
	vertices         int
	samples          sampleSet
	example          string
}

type stemResult struct {
	stem                        string
	row                         *glb.Obj
	status                      string
	glbBytes                    int
	meshType                    int
	hasMeshType                 bool
	layouts                     []*layoutEntry
	lod0                        []lod0Prim
	lodRows                     []*lodRow
	trsFailures                 int
	parts, identity, zeroTransl int
	failed                      bool
	placed                      bool
}

type meshCtx struct {
	out string
	w   *writer
	raw bool // primitives also carry their source vertex records (extras raw_vertices / raw_stride), for the world soldiers step
}

// addRawVertices stores the source vertex records of verts (stride bytes each, GLB vertex order) as one UBYTE accessor named in extras.
func addRawVertices(b *glb.Glb, extras *glb.Obj, data []byte, start, stride int, verts []int) {
	out := make([]byte, 0, stride*len(verts))
	for _, v := range verts {
		o := start + v*stride
		out = append(out, data[o:o+stride]...)
	}
	extras.Set("raw_vertices", b.Accessor(out, glb.UBYTE, "SCALAR", len(out), nil, nil, 0))
	extras.Set("raw_stride", stride)
}

func fieldsText(fields []meshfmt.Field) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = fmt.Sprintf("%d:%s:%s", f.Offset, f.Name, f.Format)
	}
	return strings.Join(parts, " ")
}

func layoutID(md *meshfmt.MeshData, lay *meshfmt.Layout) (string, string) {
	text := fieldsText(lay.Fields)
	return fmt.Sprintf("t%d_s%d_%08x", md.MeshType, lay.Stride, crc32.ChecksumIEEE([]byte(text))), text
}

func f32le(dst []byte, vals ...float64) []byte {
	for _, v := range vals {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(float32(v)))
	}
	return dst
}

// writePrimitive adds the accessors of one primitive; verts are source indices relative to the subset's first vertex.
func writePrimitive(b *glb.Glb, data []byte, start int, lay *meshfmt.Layout, tests *meshfmt.Tests, verts []int, tris [][3]int, extras *glb.Obj, palette int) *glb.Obj {
	stride := lay.Stride
	attrs := glb.NewObj()
	amap := glb.NewObj()
	count := len(verts)
	if count == 0 {
		panic(meshfmt.Error("min() arg is an empty sequence"))
	}
	// Position
	positions := make([][3]float64, count)
	for i, v := range verts {
		o := start + v*stride
		if lay.PosKind == "half4" {
			positions[i] = meshfmt.Half3(data, o)
		} else {
			positions[i] = [3]float64{meshfmt.F32At(data, o), meshfmt.F32At(data, o+4), meshfmt.F32At(data, o+8)}
		}
	}
	buf := make([]byte, 0, 12*count)
	lo, hi := positions[0], positions[0]
	for _, p := range positions {
		buf = f32le(buf, p[0], p[1], p[2])
		for k := 0; k < 3; k++ {
			if p[k] < lo[k] {
				lo[k] = p[k]
			}
			if p[k] > hi[k] {
				hi[k] = p[k]
			}
		}
	}
	attrs.Set("POSITION", b.Accessor(buf, glb.FLOAT, "VEC3", count, lo[:], hi[:], glb.ARRAY_BUFFER))
	amap.Set("POSITION", glb.NewObj("offset", 0, "source", lay.Fields[0].Format))
	var posW []float64
	if lay.PosKind == "half4" {
		posW = make([]float64, count)
		for i, v := range verts {
			posW[i] = meshfmt.HalfAt(data, start+v*stride+6)
		}
	}
	vec4 := func(off int) [][4]float64 {
		out := make([][4]float64, count)
		for i, v := range verts {
			out[i] = meshfmt.Half4(data, start+v*stride+off)
		}
		return out
	}
	unitOrZero := func(x, y, z float64) ([3]float64, bool) {
		length := math.Sqrt(float64(float64(float64(x*x)+float64(y*y)) + float64(z*z)))
		if length < 0.5 {
			return [3]float64{}, false
		}
		return [3]float64{x / length, y / length, z / length}, true
	}
	// Normal
	if lay.Normal >= 0 {
		raw := vec4(lay.Normal)
		buf = buf[:0]
		bad := 0
		for _, r := range raw {
			u, ok := unitOrZero(r[0], r[1], r[2])
			if !ok {
				bad++
				u = [3]float64{}
			}
			buf = f32le(buf, u[0], u[1], u[2])
		}
		attrs.Set("NORMAL", b.Accessor(buf, glb.FLOAT, "VEC3", count, nil, nil, glb.ARRAY_BUFFER))
		amap.Set("NORMAL", glb.NewObj("offset", lay.Normal, "source", "half4, xyz renormalised"))
		if bad > 0 {
			extras.Set("normal_invalid_vertices", bad)
		}
	}
	// Tangent
	tangentOK := false
	if lay.Tangent >= 0 {
		raw := vec4(lay.Tangent)
		tangentOK = lay.PosKind == "half4" && lay.Binormal < 0 && tests.Float("t_dpdu", 0) >= 0.8 &&
			tests.Float("t_along_dpdu", 1) <= 0.1 && tests.Float("hand_pos_w", 0) >= 0.9
		var followsUV any
		if t := tests.TangentUV(); t >= 0 {
			followsUV = t
		}
		if tangentOK {
			buf = buf[:0]
			for i, r := range raw {
				u, ok := unitOrZero(r[0], r[1], r[2])
				if !ok {
					u = [3]float64{}
				}
				buf = f32le(buf, -u[0], -u[1], -u[2], -posW[i])
			}
			attrs.Set("TANGENT", b.Accessor(buf, glb.FLOAT, "VEC4", count, nil, nil, glb.ARRAY_BUFFER))
			amap.Set("TANGENT", glb.NewObj("offset", lay.Tangent, "source", "half4; xyz = -stored, w = -position w", "follows_uv_offset", followsUV))
		} else {
			buf = buf[:0]
			for _, r := range raw {
				buf = f32le(buf, r[0], r[1], r[2], r[3])
			}
			attrs.Set("_TANGENT_RAW", b.Accessor(buf, glb.FLOAT, "VEC4", count, nil, nil, glb.ARRAY_BUFFER))
			amap.Set("_TANGENT_RAW", glb.NewObj("offset", lay.Tangent, "source", "half4 as stored", "follows_uv_offset", followsUV))
		}
		wNot1 := false
		for _, r := range raw {
			if r[3] != 1 {
				wNot1 = true
			}
		}
		if wNot1 {
			buf = buf[:0]
			for _, r := range raw {
				buf = f32le(buf, r[3])
			}
			attrs.Set("_TANGENT_SRC_W", b.Accessor(buf, glb.FLOAT, "SCALAR", count, nil, nil, glb.ARRAY_BUFFER))
			amap.Set("_TANGENT_SRC_W", glb.NewObj("offset", lay.Tangent+6, "source", "half, w of the stored vector; meaning not established"))
		}
	}
	extras.Set("tangent_established", tangentOK)
	if posW != nil && !tangentOK {
		not1 := false
		for _, w := range posW {
			if w != 1 {
				not1 = true
			}
		}
		if not1 {
			buf = f32le(buf[:0], posW...)
			attrs.Set("_POSITION_W", b.Accessor(buf, glb.FLOAT, "SCALAR", count, nil, nil, glb.ARRAY_BUFFER))
			amap.Set("_POSITION_W", glb.NewObj("offset", 6, "source", "half"))
		}
	}
	if lay.Binormal >= 0 {
		buf = buf[:0]
		for _, r := range vec4(lay.Binormal) {
			buf = f32le(buf, r[0], r[1], r[2], r[3])
		}
		attrs.Set("_BINORMAL_RAW", b.Accessor(buf, glb.FLOAT, "VEC4", count, nil, nil, glb.ARRAY_BUFFER))
		amap.Set("_BINORMAL_RAW", glb.NewObj("offset", lay.Binormal, "source", "half4 as stored"))
	}
	// Colour block
	if lay.Color >= 0 {
		buf = buf[:0]
		for _, r := range vec4(lay.Color) {
			buf = f32le(buf, r[0], r[1], r[2], r[3])
		}
		attrs.Set("_COLOR_RAW", b.Accessor(buf, glb.FLOAT, "VEC4", count, nil, nil, glb.ARRAY_BUFFER))
		amap.Set("_COLOR_RAW", glb.NewObj("offset", lay.Color, "source", "half4, x = y = z in all samples; use in shading not established"))
	}
	// UV slots
	nUV := 0
	for _, slot := range lay.UVSlots {
		off, kind := slot.Off, slot.Kind
		buf = buf[:0]
		for _, v := range verts {
			o := start + v*stride + off
			if kind == "half2" {
				buf = f32le(buf, meshfmt.HalfAt(data, o), meshfmt.HalfAt(data, o+2))
			} else {
				buf = f32le(buf, meshfmt.F32At(data, o), meshfmt.F32At(data, o+4))
			}
		}
		row := tests.UV[off]
		var name string
		if row != nil && row.NonzeroArea >= 0.01 {
			name = fmt.Sprintf("TEXCOORD_%d", nUV)
			nUV++
		} else if row != nil {
			name = fmt.Sprintf("_UV1D_%d", off)
		} else {
			name = fmt.Sprintf("_UV_%d", off)
		}
		attrs.Set(name, b.Accessor(buf, glb.FLOAT, "VEC2", count, nil, nil, glb.ARRAY_BUFFER))
		amap.Set(name, glb.NewObj("offset", off, "source", kind))
	}
	// Everything else
	for _, f := range lay.Fields {
		name, off := f.Name, f.Offset
		switch {
		case name == "part_id":
			buf = buf[:0]
			for _, v := range verts {
				buf = f32le(buf, float64(data[start+v*stride+off]))
			}
			attrs.Set("_PART_ID", b.Accessor(buf, glb.FLOAT, "SCALAR", count, nil, nil, glb.ARRAY_BUFFER))
			amap.Set("_PART_ID", glb.NewObj("offset", off, "source", "uint8x4, one repeated byte"))
		case strings.HasPrefix(name, "bone_index") || strings.HasPrefix(name, "bone_weight") || strings.HasPrefix(name, "slot_"):
			custom := "_" + strings.ToUpper(name)
			out := make([]byte, 0, 4*count)
			for _, v := range verts {
				o := start + v*stride + off
				out = append(out, data[o:o+4]...)
			}
			attrs.Set(custom, b.Accessor(out, glb.UBYTE, "VEC4", count, nil, nil, glb.ARRAY_BUFFER))
			amap.Set(custom, glb.NewObj("offset", off, "source", "uint8x4 as stored"))
		case f.Format == "float4":
			buf = buf[:0]
			for _, v := range verts {
				o := start + v*stride + off
				buf = f32le(buf, meshfmt.F32At(data, o), meshfmt.F32At(data, o+4), meshfmt.F32At(data, o+8), meshfmt.F32At(data, o+12))
			}
			custom := fmt.Sprintf("_FLOAT4_%d", off)
			attrs.Set(custom, b.Accessor(buf, glb.FLOAT, "VEC4", count, nil, nil, glb.ARRAY_BUFFER))
			amap.Set(custom, glb.NewObj("offset", off, "source", "float4 as stored; meaning not established"))
		}
	}
	if !attrs.Has("_PART_ID") && palette >= 0 {
		buf = buf[:0]
		for i := 0; i < count; i++ {
			buf = f32le(buf, float64(palette))
		}
		attrs.Set("_PART_ID", b.Accessor(buf, glb.FLOAT, "SCALAR", count, nil, nil, glb.ARRAY_BUFFER))
		amap.Set("_PART_ID", glb.NewObj("offset", nil, "source", "subset palette has one entry; no vertex field"))
	}
	// Source vertex index
	buf = buf[:0]
	for _, v := range verts {
		buf = f32le(buf, float64(v))
	}
	attrs.Set("_VERTEX_INDEX", b.Accessor(buf, glb.FLOAT, "SCALAR", count, nil, nil, glb.ARRAY_BUFFER))
	var idx int
	if count < 65536 {
		ib := make([]byte, 0, 6*len(tris))
		for _, t := range tris {
			for _, i := range t {
				ib = binary.LittleEndian.AppendUint16(ib, uint16(i))
			}
		}
		idx = b.Accessor(ib, glb.USHORT, "SCALAR", 3*len(tris), nil, nil, glb.ELEMENT_ARRAY_BUFFER)
	} else {
		ib := make([]byte, 0, 12*len(tris))
		for _, t := range tris {
			for _, i := range t {
				ib = binary.LittleEndian.AppendUint32(ib, uint32(i))
			}
		}
		idx = b.Accessor(ib, glb.UINT32, "SCALAR", 3*len(tris), nil, nil, glb.ELEMENT_ARRAY_BUFFER)
	}
	extras.Set("attribute_map", amap)
	return glb.NewObj("attributes", attrs, "indices", idx, "mode", 4, "extras", extras)
}

func partMatrix(p *meshfmt.Part) []float64 {
	a, t := p.Linear, p.Transl
	return []float64{a[0], a[1], a[2], 0.0, a[3], a[4], a[5], 0.0, a[6], a[7], a[8], 0.0, t[0], t[1], t[2], 1.0}
}

func matrixIsTRS(p *meshfmt.Part) bool {
	a := p.Linear
	cols := [3][3]float64{{a[0], a[1], a[2]}, {a[3], a[4], a[5]}, {a[6], a[7], a[8]}}
	det := meshfmt.Dot(meshfmt.Cross(cols[0], cols[1]), cols[2])
	shear := 0.0
	for _, ij := range [][2]int{{0, 1}, {0, 2}, {1, 2}} {
		if d := math.Abs(meshfmt.Dot(cols[ij[0]], cols[ij[1]])); d > shear {
			shear = d
		}
	}
	return det > 0 && shear < 1e-5
}

func roundTests(vals *glb.Obj) *glb.Obj {
	out := glb.NewObj()
	for _, kv := range vals.KVs {
		if f, ok := kv.V.(float64); ok {
			out.Set(kv.K, meshfmt.Round3(f))
		} else {
			out.Set(kv.K, kv.V)
		}
	}
	return out
}

func tablesNames(tables []namedTable) []string {
	out := make([]string, len(tables))
	for i, t := range tables {
		out[i] = t.name
	}
	return out
}

// exportStem is _export_stem: it never panics.
func (c *meshCtx) exportStem(s *store, job *meshJob) *stemResult {
	stem, tables := job.stem, job.tables
	glbRel := "meshes/" + treeRel(stem) + ".glb"
	setName := stem + ".res"
	res := &stemResult{stem: stem, status: "decoded", placed: job.placed}
	var failedSubsets []any
	var rawBuffers []any
	var emptySubsets []any
	var layoutIDs []string
	layoutSet := map[string]*layoutEntry{}
	var lodWithoutSet []int
	var setError, writeError string
	var meshset *meshfmt.MeshSet
	var kindV any
	if job.hasKind {
		kindV = job.kind
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				meshset = nil
				setError = fmt.Sprint(r)
			}
		}()
		raw, err := s.read(setName)
		if err != nil {
			panic(err.Error())
		}
		meshset = meshfmt.ParseMeshSet(raw, job.kind)
	}()
	assetExtras := glb.NewObj("game_path", stem, "kind", kindV, "coordinates", "game frame, metres, Y up")
	if meshset != nil {
		assetExtras.Set("lod_settings", meshset.LodSettings)
	} else {
		assetExtras.Set("lod_settings", nil)
	}
	assetExtras.Set("blueprints", tablesNames(tables))
	assetExtras.Set("placed", job.placed)
	b := glb.New(assetExtras)
	var lodNodes []int

	lodKeys := make([]int, 0, len(job.lods))
	for k := range job.lods {
		lodKeys = append(lodKeys, k)
	}
	sort.Ints(lodKeys)
	for _, lod := range lodKeys {
		name := job.lods[lod]
		lr := &lodRow{file: name}
		res.lodRows = append(res.lodRows, lr)
		func() {
			defer func() {
				if r := recover(); r != nil {
					msg := fmt.Sprint(r)
					failedSubsets = append(failedSubsets, glb.NewObj("lod", lod, "subset", nil, "error", msg))
					res.failed = true
				}
			}()
			c.exportLod(s, job, b, res, lod, name, lr, meshset, &lodNodes, &failedSubsets, &rawBuffers, &emptySubsets, &lodWithoutSet, layoutSet, &layoutIDs)
		}()
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				res.failed = true
				res.status = "failed"
				writeError = fmt.Sprint(r)
			}
		}()
		b.Scene(lodNodes)
		data := b.Bytes()
		if err := c.w.write(glbRel, data); err != nil {
			panic(err.Error())
		}
		res.glbBytes = len(data)
	}()
	if len(failedSubsets) > 0 {
		res.status = "partial"
	}
	lods := glb.NewObj()
	for i, lod := range lodKeys {
		lr := res.lodRows[i]
		lods.Set(strconv.Itoa(lod), glb.NewObj("file", lr.file, "subsets", lr.subsets, "primitives", lr.primitives, "vertices", lr.vertices,
			"triangles", lr.triangles, "triangles_nondegenerate", lr.nondeg, "crossing_triangles", lr.crossing, "degenerate_triangles", lr.degenerate))
	}
	row := glb.NewObj("game_path", stem, "glb", glbRel, "placed", job.placed, "placements", job.placements,
		"blueprints", tablesNames(tables), "kind", kindV, "status", res.status, "lods", lods)
	if rawBuffers == nil {
		rawBuffers = []any{}
	}
	if failedSubsets == nil {
		failedSubsets = []any{}
	}
	if layoutIDs == nil {
		layoutIDs = []string{}
	}
	row.Set("raw_buffers", rawBuffers)
	row.Set("failed_subsets", failedSubsets)
	row.Set("layouts", layoutIDs)
	if setError != "" {
		row.Set("set_error", setError)
	}
	if res.hasMeshType {
		row.Set("mesh_type", res.meshType)
	}
	if len(lodWithoutSet) > 0 {
		sort.Ints(lodWithoutSet)
		row.Set("lod_without_set_record", lodWithoutSet)
	}
	if len(emptySubsets) > 0 {
		row.Set("empty_subsets", emptySubsets)
	}
	if res.status != "failed" {
		row.Set("glb_bytes", res.glbBytes)
	} else {
		row.Set("error", writeError)
	}
	res.row = row
	for _, id := range layoutIDs {
		res.layouts = append(res.layouts, layoutSet[id])
	}
	return res
}

func (c *meshCtx) exportLod(s *store, job *meshJob, b *glb.Glb, res *stemResult, lod int, name string, lr *lodRow, meshset *meshfmt.MeshSet,
	lodNodes *[]int, failedSubsets, rawBuffers, emptySubsets *[]any, lodWithoutSet *[]int, layoutSet map[string]*layoutEntry, layoutIDs *[]string) {
	stem, tables := job.stem, job.tables
	data, err := s.read(name)
	if err != nil {
		panic(err.Error())
	}
	md := meshfmt.ParseMeshData(data)
	res.meshType, res.hasMeshType = md.MeshType, true
	var setLod *meshfmt.SetLod
	if meshset != nil && lod < len(meshset.Lods) {
		setLod = &meshset.Lods[lod]
	}
	if meshset != nil && setLod == nil {
		*lodWithoutSet = append(*lodWithoutSet, lod)
	}
	var parts []meshfmt.Part
	if setLod != nil {
		parts = setLod.Parts
	}
	libUsesParts := false
	if md.MeshType == 2 {
		for i := range parts {
			if strings.Contains(strings.ToLower(parts[i].Name), fmt.Sprintf("lod%d|", lod)) {
				libUsesParts = true
				break
			}
		}
	}
	useParts := (md.MeshType == 2 || md.MeshType == 4) && len(parts) > 0
	partPrims := map[int][]any{}
	var crossingPrims []any
	var unresolved []string
	var rawSubsets []any
	for sIndex := range md.Subsets {
		sb := &md.Subsets[sIndex]
		lr.subsets++
		var shader any
		if setLod != nil && len(setLod.Variations) > 0 && sIndex < setLod.NSub {
			shader = setLod.Variations[0].Shaders[sIndex]
		}
		zonly := strings.Contains(strings.ToLower(sb.Name), "zonly")
		base := glb.NewObj("subset", sb.Name, "subset_index", sIndex, "lod", lod, "zonly", zonly, "shader", shader,
			"source_prims", sb.Prims, "source_verts", sb.Verts)
		if sb.Verts == 0 || sb.Prims == 0 {
			*emptySubsets = append(*emptySubsets, glb.NewObj("lod", lod, "subset", sb.Name, "prims", sb.Prims, "verts", sb.Verts))
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					*failedSubsets = append(*failedSubsets, glb.NewObj("lod", lod, "subset", sb.Name, "error", fmt.Sprint(r)))
				}
			}()
			tris, start, baseV := meshfmt.SubsetView(data, md, sb)
			lay := meshfmt.DetectLayout(data, md, sb, start)
			positions := meshfmt.ReadPositions(data, start, sb, lay.PosKind)
			tests := meshfmt.SubsetTests(data, sb, lay, positions, tris, start)
			lid, ltext := layoutID(md, lay)
			entry := layoutSet[lid]
			if entry == nil {
				entry = &layoutEntry{id: lid, meshType: md.MeshType, stride: lay.Stride, fields: lay.Fields, text: ltext,
					example: name + ":" + sb.Name}
				layoutSet[lid] = entry
			}
			entry.subsets++
			entry.vertices += sb.Verts
			for _, key := range []string{"n_signed", "n_abs", "n_share_pos", "nt_abs", "hand_pos_w", "hand_b", "t_along_dpdu", "nxt_dot_b_abs", "nxt_dot_b_pos"} {
				if tests.Has(key) {
					entry.samples.add(key, tests.Float(key, 0))
				}
			}
			if tuv := tests.TangentUV(); tuv >= 0 {
				chosen := tests.UV[tuv]
				if chosen.HasTDpdu {
					tests.Vals.Set("t_dpdu", chosen.TDpdu)
					entry.samples.add("t_dpdu", chosen.TDpdu)
				} else {
					tests.Vals.Set("t_dpdu", 0)
					entry.samples.add("t_dpdu", 0)
				}
				entry.samples.add("tangent_uv_"+strconv.Itoa(tuv), 1)
			}
			for _, off := range tests.UVOrd {
				urow := tests.UV[off]
				entry.samples.add(fmt.Sprintf("uv%d_nonzero", off), urow.NonzeroArea)
				if urow.HasIQR && !urow.IQRNone {
					entry.samples.add(fmt.Sprintf("uv%d_iqr", off), urow.IQR)
				}
				if urow.HasRange {
					entry.samples.add(fmt.Sprintf("uv%d_min", off), urow.Min)
					entry.samples.add(fmt.Sprintf("uv%d_max", off), urow.Max)
				}
			}
			known := false
			for _, id := range *layoutIDs {
				if id == lid {
					known = true
				}
			}
			if !known {
				*layoutIDs = append(*layoutIDs, lid)
			}
			var unrec []int
			for _, f := range lay.Fields {
				if strings.HasPrefix(f.Name, "slot_") || strings.HasPrefix(f.Name, "bone_weight_raw") || f.Format == "float4" {
					unrec = append(unrec, f.Offset)
				}
			}
			if len(unrec) > 0 {
				rawSubsets = append(rawSubsets, glb.NewObj("subset", sb.Name, "byte_offset", sb.VOff+baseV*sb.Stride, "stride", sb.Stride,
					"verts", sb.Verts, "unrecognised_offsets", unrec))
			}
			base.Set("vertex_layout", lid)
			base.Set("position_format", lay.PosKind)
			base.Set("tests", roundTests(tests.Vals))
			if md.MeshType == 1 {
				pal := make([]int, len(sb.Palette))
				copy(pal, sb.Palette)
				base.Set("bone_palette", pal)
				base.Set("influences_field", sb.FieldU8)
			}
			// part ids per vertex
			var ids []int
			if useParts {
				if len(sb.Palette) == 1 {
					ids = make([]int, sb.Verts)
					for i := range ids {
						ids[i] = sb.Palette[0]
					}
				} else if lay.PartSlot >= 0 {
					ids = make([]int, sb.Verts)
					for i := range ids {
						ids[i] = int(data[start+i*sb.Stride+lay.PartSlot])
					}
				}
			}
			groups := map[int][][3]int{}
			var crossing [][3]int
			if useParts && ids != nil {
				for _, t := range tris {
					a, cc, d := ids[t[0]], ids[t[1]], ids[t[2]]
					if a == cc && cc == d {
						groups[a] = append(groups[a], t)
					} else {
						crossing = append(crossing, t)
					}
				}
			} else {
				groups[-1] = tris
				if useParts {
					unresolved = append(unresolved, sb.Name)
					base.Set("part_id_unresolved", true)
				}
			}
			pids := make([]int, 0, len(groups))
			for k := range groups {
				pids = append(pids, k)
			}
			sort.Ints(pids)
			remapTris := func(group [][3]int) ([]int, [][3]int) {
				remap := map[int]int{}
				var vs []int
				out := make([][3]int, 0, len(group))
				for _, t := range group {
					var ot [3]int
					for k, v := range t {
						nv, ok := remap[v]
						if !ok {
							nv = len(vs)
							remap[v] = nv
							vs = append(vs, v)
						}
						ot[k] = nv
					}
					out = append(out, ot)
				}
				return vs, out
			}
			nondegOf := func(group [][3]int) int {
				n := 0
				for _, t := range group {
					if t[0] != t[1] && t[0] != t[2] && t[1] != t[2] {
						n++
					}
				}
				return n
			}
			for _, pid := range pids {
				group := groups[pid]
				extras := base.Clone()
				var vs []int
				var remapped [][3]int
				if pid < 0 {
					vs = make([]int, sb.Verts)
					for i := range vs {
						vs[i] = i
					}
					remapped = group
				} else {
					vs, remapped = remapTris(group)
				}
				nondeg := nondegOf(group)
				var part *meshfmt.Part
				if pid >= 0 && pid < len(parts) {
					part = &parts[pid]
				}
				var pf partFlags
				if part != nil {
					pf = stateFlags(part.Name, tables)
				} else {
					pf = partFlags{initial: map[string]bool{}, health: glb.NewObj(), initialOb: glb.NewObj()}
					for _, nt := range tables {
						pf.initial[nt.name] = true
						pf.initialOb.Set(nt.name, true)
					}
				}
				var pidV, partName any
				if pid >= 0 {
					pidV = pid
				}
				damage := "no_part"
				if part != nil {
					partName = part.Name
					damage = damageLabel(pf.initial, pf.healthN, tables)
				}
				extras.Set("part_id", pidV)
				extras.Set("part_name", partName)
				extras.Set("triangles", len(group))
				extras.Set("triangles_nondegenerate", nondeg)
				extras.Set("triangles_degenerate", len(group)-nondeg)
				extras.Set("crosses_parts", false)
				extras.Set("counted_in_lib_totals", true)
				extras.Set("damage_state", damage)
				extras.Set("health", pf.health)
				extras.Set("initial_state_by_blueprint", pf.initialOb)
				extras.Set("initial_state", initialStateValue(pf.initial))
				palette := -1
				if useParts && len(sb.Palette) == 1 {
					palette = sb.Palette[0]
				}
				if c.raw {
					addRawVertices(b, extras, data, start, lay.Stride, vs)
				}
				prim := writePrimitive(b, data, start, lay, tests, vs, remapped, extras, palette)
				partPrims[pid] = append(partPrims[pid], prim)
				lr.primitives++
				lr.vertices += len(vs)
				lr.triangles += len(group)
				lr.nondeg += nondeg
				lr.degenerate += len(group) - nondeg
				if lod == 0 {
					res.lod0 = append(res.lod0, lod0Prim{zonly: zonly, nondeg: nondeg, counted: true, hasName: part != nil,
						initial: pf.initial, libUsesParts: libUsesParts})
				}
			}
			if len(crossing) > 0 {
				extras := base.Clone()
				vs, remapped := remapTris(crossing)
				nondeg := nondegOf(crossing)
				counted := !libUsesParts
				seen := map[int]bool{}
				for _, t := range crossing {
					for _, v := range t {
						seen[ids[v]] = true
					}
				}
				seenL := make([]int, 0, len(seen))
				for k := range seen {
					seenL = append(seenL, k)
				}
				sort.Ints(seenL)
				extras.Set("part_id", nil)
				extras.Set("part_name", nil)
				extras.Set("triangles", len(crossing))
				extras.Set("triangles_nondegenerate", nondeg)
				extras.Set("triangles_degenerate", len(crossing)-nondeg)
				extras.Set("crosses_parts", true)
				extras.Set("counted_in_lib_totals", counted)
				extras.Set("part_ids_seen", seenL)
				extras.Set("damage_state", "crosses_parts")
				extras.Set("health", glb.NewObj())
				extras.Set("initial_state_by_blueprint", glb.NewObj())
				extras.Set("initial_state", nil)
				extras.Set("note", "vertices stay in their own part's local space; each vertex needs the matrix of its _PART_ID")
				if c.raw {
					addRawVertices(b, extras, data, start, lay.Stride, vs)
				}
				crossingPrims = append(crossingPrims, writePrimitive(b, data, start, lay, tests, vs, remapped, extras, -1))
				lr.primitives++
				lr.vertices += len(vs)
				lr.triangles += len(crossing)
				lr.nondeg += nondeg
				lr.crossing += nondeg
				if lod == 0 {
					res.lod0 = append(res.lod0, lod0Prim{zonly: zonly, nondeg: nondeg, counted: counted, initial: map[string]bool{}, libUsesParts: libUsesParts})
				}
			}
		}()
	}
	// Nodes
	var children []int
	if useParts {
		for pid := range parts {
			part := &parts[pid]
			pf := stateFlags(part.Name, tables)
			prims := partPrims[pid]
			mesh := -1
			if len(prims) > 0 {
				mesh = b.Mesh(part.Name, prims)
			}
			isTRS := matrixIsTRS(part)
			if !isTRS {
				res.trsFailures++
			}
			bounds := make([]float64, 6)
			copy(bounds, part.Bounds[:])
			nodeExtras := glb.NewObj("part_id", pid, "part_name", part.Name, "part_name_hash", part.Hash, "matrix", partMatrix(part), "bounds", bounds,
				"decomposable_trs", isTRS, "damage_state", damageLabel(pf.initial, pf.healthN, tables), "health", pf.health,
				"initial_state_by_blueprint", pf.initialOb, "initial_state", initialStateValue(pf.initial))
			children = append(children, b.Node(part.Name, mesh, partMatrix(part), nil, nodeExtras))
			res.parts++
			if part.Linear == [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1} {
				res.identity++
			}
			if part.Transl == [3]float64{} {
				res.zeroTransl++
			}
		}
	}
	if prims := partPrims[-1]; len(prims) > 0 {
		children = append(children, b.Node("whole", b.Mesh("whole", prims), nil, nil, glb.NewObj("part_id", nil)))
	}
	if len(crossingPrims) > 0 {
		children = append(children, b.Node("crosses_parts", b.Mesh("crosses_parts", crossingPrims), nil, nil,
			glb.NewObj("note", "triangles whose vertices have different part ids; no single part matrix applies")))
	}
	if unresolved == nil {
		unresolved = []string{}
	}
	lodExtras := glb.NewObj("lod", lod, "file", name, "mesh_type", md.MeshType, "header_u16", md.HeaderU16,
		"header_tail_hex", hex.EncodeToString(md.HeaderTail), "index_width", md.IndexWidth, "vb_size", md.VBSize, "ib_size", md.IBSize,
		"unresolved_part_subsets", unresolved)
	if setLod != nil {
		variations := make([]any, len(setLod.Variations))
		for i, v := range setLod.Variations {
			variations[i] = glb.NewObj("reference", v.Reference, "shaders", v.Shaders)
		}
		masks := make([]string, len(setLod.PartMasks))
		for i, m := range setLod.PartMasks {
			masks[i] = "0x" + m.Text(16)
		}
		bounds := make([]float64, 6)
		copy(bounds, setLod.Bounds[:])
		var billboard any
		if setLod.BillboardShader != nil {
			billboard = *setLod.BillboardShader
		}
		lodExtras.Set("bounds", bounds)
		lodExtras.Set("set_size_field", setLod.SizeField)
		lodExtras.Set("shader_variations", variations)
		lodExtras.Set("part_masks_hex", masks)
		lodExtras.Set("billboard_shader", billboard)
		if setLod.HasBones {
			lodExtras.Set("bones", glb.NewObj("indices", setLod.BoneIndices, "hashes", setLod.BoneHashes))
		}
	} else {
		lodExtras.Set("no_set_record", true)
	}
	*lodNodes = append(*lodNodes, b.Node(fmt.Sprintf("lod%d", lod), -1, nil, children, lodExtras))
	if len(rawSubsets) > 0 {
		rawRel := "raw_buffers/" + treeRel(stem) + fmt.Sprintf("_lod%d.bin", lod)
		if err := c.w.write(rawRel, data[md.VBOffset:md.VBOffset+md.VBSize]); err != nil {
			panic(err.Error())
		}
		*rawBuffers = append(*rawBuffers, glb.NewObj("path", rawRel, "lod", lod, "subsets", rawSubsets))
	}
}

// ---- shader database input layouts (analyze_vertex_layouts.shader_db_layouts)

type dbArray [][3]int // (offset, dxgi, semantic) sorted

func shaderDBLayouts(data []byte) (keys []dbArray, counts []int) {
	var pos []int
	for i := 0; ; {
		j := bytes.Index(data[i:], []byte("DXBC"))
		if j < 0 {
			break
		}
		pos = append(pos, i+j)
		i += j + 4
	}
	index := map[string]int{}
	for k, here := range pos {
		nxt := len(data)
		if k+1 < len(pos) {
			nxt = pos[k+1]
		}
		size := int(binary.LittleEndian.Uint32(data[here+24:]))
		tail := here + size
		count := 0
		if tail+4 <= len(data) {
			count = int(binary.LittleEndian.Uint32(data[tail:]))
		}
		if !(0 < count && count < 20) || tail+4+count*28 > nxt {
			continue
		}
		rows := make([][7]uint32, count)
		ok := true
		for i := range rows {
			for f := 0; f < 7; f++ {
				rows[i][f] = binary.LittleEndian.Uint32(data[tail+4+i*28+4*f:])
			}
			if !(rows[i][4] < 200 && rows[i][5] == 0 && rows[i][3] == 0) {
				ok = false
			}
		}
		if !ok {
			continue
		}
		key := make(dbArray, count)
		for i, r := range rows {
			key[i] = [3]int{int(r[4]), int(r[2]), int(r[1])}
		}
		sort.Slice(key, func(i, j int) bool {
			for f := 0; f < 3; f++ {
				if key[i][f] != key[j][f] {
					return key[i][f] < key[j][f]
				}
			}
			return false
		})
		ks := fmt.Sprint(key)
		if at, seen := index[ks]; seen {
			counts[at]++
		} else {
			index[ks] = len(keys)
			keys = append(keys, key)
			counts = append(counts, 1)
		}
	}
	return
}

func dbArrayFits(elements dbArray, fields []meshfmt.Field) bool {
	byOffset := map[int]string{}
	for _, f := range fields {
		byOffset[f.Offset] = f.Format
	}
	isHalf2OrZero := func(s string, ok bool) bool { return ok && (s == "half2" || s == "zero") }
	for _, e := range elements {
		offset, dxgi := e[0], e[1]
		here, hok := byOffset[offset]
		switch dxgi {
		case 10:
			next, nok := byOffset[offset+4]
			if here != "half4" && !(isHalf2OrZero(here, hok) && isHalf2OrZero(next, nok)) {
				return false
			}
		case 34:
			if !isHalf2OrZero(here, hok) {
				return false
			}
		case 30:
			if !(hok && (here == "uint8x4" || here == "zero")) {
				return false
			}
		case 2:
			if !(hok && (here == "float4" || here == "float2" || here == "zero")) {
				return false
			}
		case 6:
			if here != "float3" {
				return false
			}
		default:
			return false
		}
	}
	return true
}

var dxgiNames = []struct {
	k int
	v string
}{{2, "R32G32B32A32_FLOAT"}, {6, "R32G32B32_FLOAT"}, {10, "R16G16B16A16_FLOAT"}, {13, "R16G16B16A16_SNORM"}, {16, "R32G32_FLOAT"},
	{28, "R8G8B8A8_UNORM"}, {30, "R8G8B8A8_UINT"}, {34, "R16G16_FLOAT"}, {37, "R16G16_SNORM"}, {38, "R16G16_SINT"}, {41, "R32_FLOAT"}}

// quantiles is export_meshes.quantiles.
func quantiles(values []float64) *glb.Obj {
	v := append([]float64(nil), values...)
	sort.Float64s(v)
	pick := func(q float64) float64 {
		i := int(q * float64(len(v)))
		if i > len(v)-1 {
			i = len(v) - 1
		}
		return meshfmt.Round3(v[i])
	}
	return glb.NewObj("n", len(v), "min", meshfmt.Round3(v[0]), "p05", pick(.05), "p50", pick(.5), "p95", pick(.95), "max", meshfmt.Round3(v[len(v)-1]))
}

// ---- the step

func runMeshes(game, mapName, out string) error {
	began := time.Now()
	m, err := loadMap(game, mapName)
	if err != nil {
		return err
	}
	s, err := openStore(game, out, m)
	if err != nil {
		return err
	}
	rows, err := s.loadMeshPlacements(m.Level)
	if err != nil {
		return err
	}
	type placedInfo struct {
		n          int
		blueprints map[string]bool
	}
	placed := map[string]*placedInfo{}
	uniquePairs := map[[2]string]bool{}
	for _, r := range rows {
		key := strings.ToLower(r.mesh)
		pi := placed[key]
		if pi == nil {
			pi = &placedInfo{blueprints: map[string]bool{}}
			placed[key] = pi
		}
		pi.n++
		bp := r.blueprint
		if bp == "" {
			bp = noBlueprint
		}
		pi.blueprints[bp] = true
		uniquePairs[[2]string{key, strings.ToLower(r.blueprint)}] = true
	}
	fmt.Println("placements", len(rows), "unique meshes", len(placed), "unique (mesh, blueprint)", len(uniquePairs))

	type stemInfo struct {
		stem string
		lods map[int]string
	}
	stems := map[string]*stemInfo{}
	var stemOrder []string
	for _, e := range s.ofType("MeshData") {
		mt := lodFile.FindStringSubmatch(e.Name)
		if mt == nil {
			continue
		}
		key := strings.ToLower(mt[1])
		si := stems[key]
		if si == nil {
			si = &stemInfo{stem: mt[1], lods: map[int]string{}}
			stems[key] = si
			stemOrder = append(stemOrder, key)
		}
		n, _ := strconv.Atoi(mt[2])
		si.lods[n] = e.Name
	}

	// Blueprints of unplaced meshes: every DBX with a PartComponentData, keyed by the partitions its 'Mesh' fields point to.
	other := map[string]map[string]bool{}
	var otherMu sync.Mutex
	var scanned atomic.Int64
	var dbxNames []*entryInfo
	for _, e := range s.all {
		if strings.HasSuffix(strings.ToLower(e.Name), ".dbx") {
			dbxNames = append(dbxNames, e)
		}
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(dbxNames) {
					return
				}
				e := dbxNames[i]
				raw, err := s.read(e.Name)
				if err != nil || !bytes.Contains(raw, []byte("PartComponentData")) || !bytes.HasPrefix(raw, []byte("{binary}")) {
					continue
				}
				scanned.Add(1)
				b, err := os.ReadFile(filepath.Join(out, "dbx", filepath.FromSlash(treeRel(e.Name)+".json")))
				if err != nil {
					continue
				}
				d := &jdoc{}
				if json.Unmarshal(b, d) != nil {
					continue
				}
				for _, inst := range d.instances() {
					ref := refOf(field1(inst, "Mesh"))
					if ref != "" && strings.Contains(ref, "/") {
						key := strings.ToLower(refPartition(ref))
						otherMu.Lock()
						if other[key] == nil {
							other[key] = map[string]bool{}
						}
						other[key][e.Name[:len(e.Name)-4]] = true
						otherMu.Unlock()
					}
				}
			}
		}()
	}
	wg.Wait()
	fmt.Println("stems", len(stems), "dbx with PartComponentData", scanned.Load(), "meshes they name", len(other))

	tableCache := map[string]*bpTable{}
	tablesFor := func(names []string) []namedTable {
		sort.Strings(names)
		var out []namedTable
		for _, bp := range names {
			key := strings.ToLower(bp)
			t, ok := tableCache[key]
			if !ok {
				if bp == noBlueprint {
					t = s.healthTable("")
				} else {
					t = s.healthTable(bp)
				}
				tableCache[key] = t
			}
			out = append(out, namedTable{bp, t})
		}
		return out
	}
	var jobs []*meshJob
	for _, key := range stemOrder {
		si := stems[key]
		set := s.info(key + ".res")
		job := &meshJob{stem: si.stem, lods: si.lods}
		if set != nil {
			job.kind, job.hasKind = set.Type, true
		}
		var names []string
		if p := placed[key]; p != nil {
			job.placed, job.placements = true, p.n
			for bp := range p.blueprints {
				names = append(names, bp)
			}
		} else {
			for bp := range other[key] {
				names = append(names, bp)
			}
		}
		job.tables = tablesFor(names)
		jobs = append(jobs, job)
	}
	sort.SliceStable(jobs, func(i, j int) bool { return strings.ToLower(jobs[i].stem) < strings.ToLower(jobs[j].stem) })

	for _, folder := range []string{"meshes", "raw_buffers"} {
		if err := os.RemoveAll(filepath.Join(out, folder)); err != nil {
			return err
		}
	}
	c := &meshCtx{out: out, w: &writer{root: out, dirs: map[string]bool{}}}
	results := make([]*stemResult, len(jobs))
	var done atomic.Int64
	next.Store(0)
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(jobs) {
					return
				}
				results[i] = c.exportStem(s, jobs[i])
				if n := done.Add(1); n%100 == 0 {
					fmt.Printf("%d/%d %.0fs\n", n, len(jobs), time.Since(began).Seconds())
				}
			}
		}()
	}
	wg.Wait()

	// layouts, first seen over results in stem order
	layouts := map[string]*layoutEntry{}
	var layoutOrder []string
	for _, r := range results {
		for _, e := range r.layouts {
			t := layouts[e.id]
			if t == nil {
				t = &layoutEntry{id: e.id, meshType: e.meshType, stride: e.stride, fields: e.fields, text: e.text, example: e.example}
				layouts[e.id] = t
				layoutOrder = append(layoutOrder, e.id)
			}
			t.subsets += e.subsets
			t.vertices += e.vertices
			for _, k := range e.samples.keys {
				for _, v := range e.samples.m[k] {
					t.samples.add(k, v)
				}
			}
		}
	}

	// reconcile
	byStem := map[string]*stemResult{}
	for _, r := range results {
		byStem[strings.ToLower(r.stem)] = r
	}
	tallies := map[string]int{}
	var tallyOrder []string
	missing := 0
	categories := map[string]map[string]int{}
	for _, row := range rows {
		r := byStem[strings.ToLower(row.mesh)]
		if r == nil || !r.hasMeshType {
			missing++
			continue
		}
		cat := category(row, r.meshType)
		mk := strings.ToLower(row.mesh)
		if categories[mk] == nil {
			categories[mk] = map[string]int{}
		}
		categories[mk][cat]++
		bp := row.blueprint
		if bp == "" {
			bp = noBlueprint
		}
		for _, p := range r.lod0 {
			if p.zonly || p.nondeg == 0 || !p.counted {
				continue
			}
			if r.meshType == 2 && p.libUsesParts && p.hasName {
				if v, ok := p.initial[bp]; ok && !v {
					continue
				}
			}
			if _, ok := tallies[cat]; !ok {
				tallyOrder = append(tallyOrder, cat)
			}
			tallies[cat] += p.nondeg
		}
	}
	tallyObj := glb.NewObj()
	for _, k := range tallyOrder {
		tallyObj.Set(k, tallies[k])
	}
	expect := glb.NewObj()
	if m.Expect != nil {
		for _, k := range []string{"objects", "vegetation", "backdrop"} {
			expect.Set(k, m.Expect[k])
		}
	}
	report := glb.NewObj("placements", len(rows), "unique_meshes", len(placed), "unique_mesh_blueprint", len(uniquePairs),
		"triangles", tallyObj, "expected", expect, "missing_placed_meshes", missing)

	totals := glb.NewObj()
	addTotal := func(k string, v int) {
		cur := 0
		if x, ok := totals.Get(k); ok {
			cur = x.(int)
		}
		totals.Set(k, cur+v)
	}
	var meshRows []any
	for _, r := range results {
		row := r.row
		addTotal("glb_bytes", r.glbBytes)
		addTotal("stems", 1)
		addTotal("placed", b2i(r.placed))
		addTotal("status_"+r.status, 1)
		addTotal("trs_failures", r.trsFailures)
		if r.parts > 0 {
			addTotal("parts", r.parts)
			addTotal("identity_linear", r.identity)
			addTotal("zero_translation", r.zeroTransl)
		}
		for _, lr := range r.lodRows {
			addTotal("primitives", lr.primitives)
			addTotal("vertices", lr.vertices)
			addTotal("triangles", lr.triangles)
			addTotal("triangles_nondegenerate", lr.nondeg)
			addTotal("crossing_triangles", lr.crossing)
			addTotal("degenerate_triangles", lr.degenerate)
		}
		cats := glb.NewObj()
		ck := sortedKeys(categories[strings.ToLower(r.stem)])
		for _, k := range ck {
			cats.Set(k, categories[strings.ToLower(r.stem)][k])
		}
		row.Set("categories", cats)
		meshRows = append(meshRows, row)
	}
	report.Set("totals", totals)
	report.Set("elapsed_s", math.Round(time.Since(began).Seconds()*10)/10)
	if err := c.w.write("meshes/index.json", glb.Marshal(glb.NewObj("report", report, "meshes", meshRows))); err != nil {
		return err
	}

	// vertex_layouts.json
	dbRaw, dbErr := s.read("Levels/" + m.Level + "/Shaders/Dx10_Single.res")
	var dbKeys []dbArray
	var dbCounts []int
	haveDB := false
	if b, err := dbRaw, dbErr; err == nil {
		dbKeys, dbCounts = shaderDBLayouts(b)
		haveDB = true
	}
	fitsLayout := func(key dbArray) bool {
		for _, id := range layoutOrder {
			if dbArrayFits(key, layouts[id].fields) {
				return true
			}
		}
		return false
	}
	arraysFit := 0
	for _, k := range dbKeys {
		if fitsLayout(k) {
			arraysFit++
		}
	}
	layoutsFit, subsetsFit, subsetsAll := 0, 0, 0
	for _, id := range layoutOrder {
		e := layouts[id]
		subsetsAll += e.subsets
		fit := false
		for _, k := range dbKeys {
			if dbArrayFits(k, e.fields) {
				fit = true
				break
			}
		}
		if fit {
			layoutsFit++
			subsetsFit += e.subsets
		}
	}
	agreement := glb.NewObj("arrays", len(dbKeys), "arrays_fitting_a_layout", arraysFit, "layouts", len(layoutOrder), "layouts_fitting_an_array", layoutsFit,
		"subsets_in_fitting_layouts", subsetsFit, "subsets", subsetsAll)
	order := append([]string(nil), layoutOrder...)
	sort.SliceStable(order, func(i, j int) bool { return layouts[order[i]].vertices > layouts[order[j]].vertices })
	var table []any
	for _, id := range order {
		e := layouts[id]
		tests := glb.NewObj()
		for _, key := range e.samples.keys {
			values := e.samples.m[key]
			switch {
			case strings.HasPrefix(key, "tangent_uv_"):
				tests.Set(key, len(values))
			case strings.HasSuffix(key, "_min"):
				mn := values[0]
				for _, v := range values {
					if v < mn {
						mn = v
					}
				}
				tests.Set(key, meshfmt.Round3(mn))
			case strings.HasSuffix(key, "_max"):
				mx := values[0]
				for _, v := range values {
					if v > mx {
						mx = v
					}
				}
				tests.Set(key, meshfmt.Round3(mx))
			default:
				tests.Set(key, quantiles(values))
			}
		}
		fields := make([]any, len(e.fields))
		for i, f := range e.fields {
			fields[i] = glb.NewObj("offset", f.Offset, "size", f.Size, "name", f.Name, "format", f.Format)
		}
		table = append(table, glb.NewObj("id", e.id, "mesh_type", e.meshType, "stride", e.stride, "fields", fields, "text", e.text,
			"subsets", e.subsets, "vertices", e.vertices, "example", e.example, "tests", tests))
	}
	dxgi := glb.NewObj()
	for _, kv := range dxgiNames {
		dxgi.Set(strconv.Itoa(kv.k), kv.v)
	}
	// Counter.most_common: stable, by count descending
	dbOrder := make([]int, len(dbKeys))
	for i := range dbOrder {
		dbOrder[i] = i
	}
	sort.SliceStable(dbOrder, func(i, j int) bool { return dbCounts[dbOrder[i]] > dbCounts[dbOrder[j]] })
	arrays := make([]any, 0, len(dbKeys))
	for _, i := range dbOrder {
		els := make([]any, len(dbKeys[i]))
		for k, e := range dbKeys[i] {
			els[k] = []int{e[0], e[1], e[2]}
		}
		arrays = append(arrays, glb.NewObj("count", dbCounts[i], "elements", els))
	}
	var source any
	if haveDB {
		source = "raw/" + treeRel("Levels/"+m.Level+"/Shaders/Dx10_Single.res")
	}
	if table == nil {
		table = []any{}
	}
	vl := glb.NewObj(
		"doc", "One entry per layout seen; a primitive's extras.vertex_layout names its entry and extras.attribute_map maps its attributes to source bytes. "+
			"Offsets are relative to the subset's first vertex. Test numbers are quantiles over subsets of that layout; see notes/meshes.md.",
		"layouts", table,
		"shader_db_layouts", glb.NewObj("source", source,
			"doc", "(byte offset, DXGI format, TEXCOORD semantic index) arrays stored in the database after signature-only DXBC containers; subsets are not mapped to them. These are the inputs each vertex shader reads, so a subset's full layout can hold more.",
			"dxgi", dxgi, "agreement_with_layouts", agreement, "arrays", arrays))
	if err := c.w.write("meshes/vertex_layouts.json", glb.Marshal(vl)); err != nil {
		return err
	}
	fmt.Println("reconcile", string(glb.Marshal(tallyObj)), "expected", string(glb.Marshal(expect)), "missing", missing)
	fmt.Println("shader database agreement", string(glb.Marshal(agreement)))
	fmt.Println(string(glb.Marshal(totals)), fmt.Sprintf("elapsed %.0fs", time.Since(began).Seconds()))
	if n := totals; n != nil {
		for _, k := range []string{"status_partial", "status_failed"} {
			if v, ok := n.Get(k); ok {
				fmt.Printf("WARNING %s = %v\n", k, v)
			}
		}
	}
	return nil
}

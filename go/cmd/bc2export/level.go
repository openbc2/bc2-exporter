package main

// Step 4: level.json (export_level.py): every placement with its world bounds, every level object with all its DBX
// fields, the weather settings. Reads the step-1 output (raw/, dbx/). Mesh bounds follow export_b_garage.mesh_chunks
// (LOD0, initial state, no ZOnly); parse_meshdata is ported here as the Python lib reads it.

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ---- DBX trees from dbx/<name>.json (own node type: it keeps the value kind that the Python tree has)

type lnode struct {
	Tag      string            `json:"tag"`
	Attrs    map[string]string `json:"attrs"`
	Children []*lnode          `json:"children"`
	Text     *string           `json:"text"`
	BytesHex *string           `json:"bytes_hex"`
	Count    int               `json:"count"`
	Width    int               `json:"width"`
	BeHex    *string           `json:"be_hex"`
}

type ldoc struct {
	Tree   []*lnode `json:"tree"`
	insts  []*lnode
	byGUID map[string]*lnode
}

func (d *ldoc) instances() []*lnode { return d.insts }

func (d *ldoc) instance(guid string) *lnode {
	if guid == "" {
		return nil
	}
	return d.byGUID[strings.ToLower(guid)]
}

type lctx struct {
	s    *store
	docs map[string]*ldoc
}

func (c *lctx) doc(gamePath string) (*ldoc, error) {
	key := strings.ToLower(gamePath)
	if d, ok := c.docs[key]; ok {
		return d, nil
	}
	e := c.s.info(gamePath)
	if e == nil {
		return nil, fmt.Errorf("no such entry: %s", gamePath)
	}
	b, err := os.ReadFile(filepath.Join(c.s.root, "dbx", filepath.FromSlash(treeRel(e.Name)+".json")))
	if err != nil {
		return nil, err
	}
	d := &ldoc{}
	if err := json.Unmarshal(b, d); err != nil {
		return nil, fmt.Errorf("%s: %v", gamePath, err)
	}
	d.byGUID = map[string]*lnode{}
	for _, part := range d.Tree {
		for _, ch := range part.Children {
			if ch.Tag == "instance" {
				d.insts = append(d.insts, ch)
				d.byGUID[strings.ToLower(ch.Attrs["guid"])] = ch
			}
		}
	}
	c.docs[key] = d
	return d, nil
}

func lField(n *lnode, name string) *lnode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c.Attrs["name"] == name {
			return c
		}
	}
	return nil
}

// lRef is the ref attribute of a field: ok false for None ("null" or absent).
func lRef(n *lnode, name string) (string, bool) {
	f := lField(n, name)
	if f == nil {
		return "", false
	}
	v, ok := f.Attrs["ref"]
	if !ok || v == "null" {
		return "", false
	}
	return v, true
}

func lText(n *lnode, name string) (string, bool) {
	f := lField(n, name)
	if f == nil || f.Text == nil {
		return "", false
	}
	return *f.Text, true
}

// lItems is items(): the ref attribute of every child.
func lItems(n *lnode, name string) []string {
	f := lField(n, name)
	var out []string
	if f != nil {
		for _, c := range f.Children {
			out = append(out, c.Attrs["ref"])
		}
	}
	return out
}

func (n *lnode) rawBytes() []byte {
	if n.BeHex == nil {
		return nil
	}
	b, _ := hex.DecodeString(*n.BeHex)
	return b
}

// lFloats is node.floats(): nil unless a raw value of width 4.
func lFloats(n *lnode) []float64 {
	if n == nil || n.BeHex == nil || n.Width != 4 {
		return nil
	}
	raw := n.rawBytes()
	out := make([]float64, n.Count)
	for i := range out {
		out[i] = float64(math.Float32frombits(binary.BigEndian.Uint32(raw[4*i:])))
	}
	return out
}

func lMatrix(n *lnode) []float64 {
	v := lFloats(lField(n, "Transform"))
	if len(v) == 16 {
		return v
	}
	return nil
}

func lI32(n *lnode) (int, bool) {
	if n == nil || n.BeHex == nil {
		return 0, false
	}
	raw := n.rawBytes()
	if len(raw) < 4 {
		return 0, false
	}
	return int(int32(binary.BigEndian.Uint32(raw))), true
}

func lSplitRef(r string) (string, string) {
	if i := strings.LastIndex(r, "/"); i >= 0 {
		return r[:i], r[i+1:]
	}
	return "", r
}

// lValue is export_level.value.
func lValue(n *lnode) any {
	if r, ok := n.Attrs["ref"]; ok {
		if r == "null" {
			return nil
		}
		return om("ref", r)
	}
	if n.Text != nil {
		return *n.Text
	}
	if n.BytesHex != nil {
		return om("bytes", *n.BytesHex)
	}
	if n.BeHex != nil {
		out := om("hex", *n.BeHex, "width", n.Width)
		raw := n.rawBytes()
		switch n.Width {
		case 4:
			floats := make([]any, n.Count)
			ints := make([]int, n.Count)
			for i := range floats {
				u := binary.BigEndian.Uint32(raw[4*i:])
				floats[i] = cleanFloat(math.Float32frombits(u))
				ints[i] = int(int32(u))
			}
			if n.Count == 1 {
				out.set("f", floats[0])
				out.set("i", ints[0])
			} else {
				out.set("f", floats)
				out.set("i", ints)
			}
		case 2:
			ints := make([]int, n.Count)
			for i := range ints {
				ints[i] = int(int16(binary.BigEndian.Uint16(raw[2*i:])))
			}
			out.set("i16", ints)
		}
		return out
	}
	if n.Tag == "array" {
		arr := make([]any, len(n.Children))
		for i, c := range n.Children {
			arr[i] = lValue(c)
		}
		return arr
	}
	if len(n.Children) == 0 {
		return newOmap()
	}
	named := newOmap()
	base := map[string]int{} // keys by the part before '#'
	for _, c := range n.Children {
		key := c.Attrs["name"]
		if key == "" {
			key = c.Tag
		}
		if named.has(key) { // keep every value if a name repeats
			key = fmt.Sprintf("%s#%d", key, base[key])
		}
		if !named.has(key) {
			base[strings.SplitN(key, "#", 2)[0]]++
		}
		named.set(key, lValue(c))
	}
	return named
}

func lInstanceRow(inst *lnode) *omap {
	fields := newOmap()
	for _, c := range inst.Children {
		key := c.Attrs["name"]
		if key == "" {
			key = c.Tag
		}
		fields.set(key, lValue(c))
	}
	var tv, gv any
	if t, ok := inst.Attrs["type"]; ok {
		tv = t
	}
	if g, ok := inst.Attrs["guid"]; ok {
		gv = g
	}
	row := om("type", tv, "guid", gv)
	if id := inst.Attrs["id"]; id != "" {
		row.set("id", id)
	}
	if m := lMatrix(inst); m != nil {
		row.set("transform", lClean(m))
	}
	row.set("fields", fields)
	return row
}

func lClean(v []float64) []any {
	out := make([]any, len(v))
	for i, x := range v {
		out[i] = cleanFloat(float32(x))
	}
	return out
}

// ---- placements (export_b_garage.load_placements with an unlimited radius)

type lrow struct {
	name, source, mesh, guid string
	blueprint                *string
	m                        []float64
}

type lskip struct {
	name, why string
	pos       [3]float64
}

var lGroupTypes = map[string]bool{
	"GameSharedResources.ForestEntityData":                 true,
	"GameSharedResources.MiddlegrowthModelGroupEntityData": true,
	"GameSharedResources.RigidModelGroupEntityData":        true,
	"GameSharedResources.StaticModelGroupEntityData":       true,
}

func (c *lctx) loadPlacements(level *ldoc) (flags *omap, rows []*lrow, skipped []lskip, groupTotal int, err error) {
	var lvl *lnode
	for _, i := range level.instances() {
		if i.Attrs["type"] == "GameSharedResources.LevelData" {
			lvl = i
			break
		}
	}
	if lvl == nil {
		return nil, nil, nil, 0, fmt.Errorf("no LevelData")
	}
	var objects []*lnode
	for _, g := range lItems(lvl, "Objects") {
		objects = append(objects, level.instance(g))
	}
	flags = newOmap()
	for _, i := range objects {
		if i != nil && i.Attrs["type"] == "GameSharedResources.CapturePointEntityData" {
			m := lMatrix(i)
			if m == nil {
				return nil, nil, nil, 0, fmt.Errorf("capture point without matrix")
			}
			k, ok := lText(i, "Name")
			if !ok {
				k = "null" // a None key becomes "null" in json.dumps
			}
			flags.set(k, []float64{m[12], m[13], m[14]})
		}
	}
	for _, inst := range objects {
		if inst == nil || inst.Attrs["type"] != "Entity.ReferenceObjectData" {
			continue
		}
		m := lMatrix(inst)
		target, ok := lRef(inst, "ReferencedObject")
		if m == nil || !ok {
			continue
		}
		partition, guid := lSplitRef(target)
		pos := [3]float64{m[12], m[13], m[14]}
		if !c.s.has(partition + ".dbx") {
			skipped = append(skipped, lskip{partition, "blueprint not in archives", pos})
			continue
		}
		bpDoc, err := c.doc(partition + ".dbx")
		if err != nil {
			return nil, nil, nil, 0, err
		}
		bp := bpDoc.instance(guid)
		entity := bp
		if bp != nil {
			if o, ok := lRef(bp, "Object"); ok {
				_, g := lSplitRef(o)
				entity = bpDoc.instance(g)
			}
		}
		meshRef, hasMesh := "", false
		if entity != nil {
			meshRef, hasMesh = lRef(entity, "Mesh")
		}
		name := partition
		if entity != nil {
			if t, ok := lText(entity, "Name"); ok && t != "" {
				name = t
			}
		}
		if !hasMesh {
			why := "no mesh: ?"
			if entity != nil {
				if t, ok := entity.Attrs["type"]; ok {
					why = "no mesh: " + t
				} else {
					why = "no mesh: None"
				}
			}
			skipped = append(skipped, lskip{name, why, pos})
			continue
		}
		mp, _ := lSplitRef(meshRef)
		bpName := partition
		rows = append(rows, &lrow{name: name, source: "reference", mesh: mp, m: m, guid: inst.Attrs["guid"], blueprint: &bpName})
	}
	for _, group := range objects {
		if group == nil || !lGroupTypes[group.Attrs["type"]] {
			continue
		}
		physRef, _ := lRef(group, "PhysicsData")
		physics := level.instance(physRef)
		assetRef, _ := lRef(physics, "Asset")
		havokRef := level.instance(assetRef)
		hn, _ := lText(havokRef, "Name")
		havokDoc, err := c.doc(hn + ".dbx")
		if err != nil {
			return nil, nil, nil, 0, err
		}
		var havok *lnode
		for _, i := range havokDoc.instances() {
			if lField(i, "Transforms") != nil {
				havok = i
				break
			}
		}
		if havok == nil {
			return nil, nil, nil, 0, fmt.Errorf("%s: no Transforms", hn)
		}
		values := lFloats(lField(havok, "Transforms"))
		en := lField(havok, "Enums")
		eraw := en.rawBytes()
		enums := make([]int, en.Count)
		for i := range enums {
			enums[i] = int(int32(binary.BigEndian.Uint32(eraw[4*i:])))
		}
		if len(values)%16 != 0 || len(values)/16 != len(enums) {
			return nil, nil, nil, 0, fmt.Errorf("Havok transform and enum counts differ")
		}
		cursor := 0
		for _, mg := range lItems(group, "MemberDatas") {
			member := level.instance(mg)
			meRef, _ := lRef(member, "MeshEntityType")
			meshEntity := level.instance(meRef)
			meshRef, _ := lRef(meshEntity, "Mesh")
			mp, _ := lSplitRef(meshRef)
			var spawns []*lnode
			if sp := lField(member, "SpawnDatas"); sp != nil {
				spawns = sp.Children
			}
			for _, spawn := range spawns {
				v, ok := lI32(lField(spawn, "Enumeration"))
				if cursor >= len(enums) || !ok || v != enums[cursor] {
					return nil, nil, nil, 0, fmt.Errorf("spawn enumeration does not match Havok order")
				}
				m := values[cursor*16 : cursor*16+16]
				name, ok := lText(member, "Name")
				if !ok || name == "" {
					name = mp
				}
				var bp *string
				if mt, ok := lRef(member, "MemberType"); ok {
					p, _ := lSplitRef(mt)
					bp = &p
				}
				typ := group.Attrs["type"]
				rows = append(rows, &lrow{name: name, source: typ[strings.LastIndex(typ, ".")+1:], mesh: mp, m: m,
					guid: fmt.Sprintf("%s-%d", group.Attrs["guid"], enums[cursor]), blueprint: bp})
				cursor++
			}
		}
		if cursor != len(enums) {
			return nil, nil, nil, 0, fmt.Errorf("group consumed %d of %d transforms", cursor, len(enums))
		}
		groupTotal += cursor
	}
	return flags, rows, skipped, groupTotal, nil
}

// ---- MeshData as the Python lib reads it (export_b_garage.parse_meshdata)

type lSubset struct {
	name      string
	positions [][3]float64
	faces     [][3]int
	palette   []int
	start     int
	stride    int
}

type lMesh struct {
	typ     int
	subsets []lSubset
	vbuf    []byte
}

type lErr string

func (e lErr) Error() string { return string(e) }

func lFail(format string, a ...any) { panic(lErr(fmt.Sprintf(format, a...))) }

// lCatch turns lFail panics into errors.
func lCatch(err *error) {
	if r := recover(); r != nil {
		if e, ok := r.(lErr); ok {
			*err = e
			return
		}
		panic(r)
	}
}

var le = binary.LittleEndian

func lHalf(h uint16) float64 {
	sign := 1.0
	if h&0x8000 != 0 {
		sign = -1
	}
	e := int(h>>10) & 31
	f := int(h & 1023)
	switch e {
	case 0:
		return sign * math.Ldexp(float64(f), -24)
	case 31:
		if f == 0 {
			return sign * math.Inf(1)
		}
		return math.NaN()
	}
	return sign * math.Ldexp(float64(1024+f), e-25)
}

func latin1Bytes(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

type lHeader struct {
	name                      string
	prims, verts, first, voff int
	stride, prim              int
	palette                   []int
}

func lParseMeshdata(data []byte) (m *lMesh, err error) {
	defer lCatch(&err)
	if len(data) < 7 {
		lFail("short MeshData")
	}
	typ := int(le.Uint32(data))
	count := int(data[6])
	pos := 7
	var headers []lHeader
	for i := 0; i < count; i++ {
		end := bytes.IndexByte(data[pos:], 0)
		if end < 0 {
			lFail("unterminated name")
		}
		h := lHeader{name: latin1Bytes(data[pos : pos+end])}
		pos += end + 1
		if pos+22 > len(data) {
			lFail("short header")
		}
		h.prims, h.verts, h.first, h.voff = int(le.Uint32(data[pos:])), int(le.Uint32(data[pos+4:])), int(le.Uint32(data[pos+8:])), int(le.Uint32(data[pos+12:]))
		h.stride, h.prim = int(data[pos+16]), int(data[pos+17])
		pn, pn2 := int(data[pos+19]), int(le.Uint16(data[pos+20:]))
		pos += 22
		if pn != pn2 {
			lFail("palette counts differ in %s", h.name)
		}
		if pos+2*pn > len(data) {
			lFail("short palette")
		}
		for k := 0; k < pn; k++ {
			h.palette = append(h.palette, int(le.Uint16(data[pos+2*k:])))
		}
		pos += 2 * pn
		headers = append(headers, h)
	}
	cand := -1
	limit := len(data) - 12
	if pos+(1<<20) < limit {
		limit = pos + (1 << 20)
	}
	var vb, ib, fmtv int
	for c := pos; c < limit; c++ {
		vb, ib, fmtv = int(le.Uint32(data[c:])), int(le.Uint32(data[c+4:])), int(le.Uint32(data[c+8:]))
		if (fmtv == 0 || fmtv == 1) && c+12+vb+ib == len(data) {
			cand = c
			break
		}
	}
	if cand < 0 {
		lFail("geometry payload not found")
	}
	vbuf := data[cand+12 : cand+12+vb]
	width := 2
	if fmtv == 1 {
		width = 4
	}
	indices := make([]int, ib/width)
	for i := range indices {
		if width == 4 {
			indices[i] = int(le.Uint32(data[cand+12+vb+4*i:]))
		} else {
			indices[i] = int(le.Uint16(data[cand+12+vb+2*i:]))
		}
	}
	formats := map[int]string{}
	for _, h := range headers {
		if _, ok := formats[h.stride]; ok {
			continue
		}
		var same []lHeader
		for _, o := range headers {
			if o.stride == h.stride {
				same = append(same, o)
			}
		}
		formats[h.stride] = lPositionFormat(vbuf, same)
	}
	var subsets []lSubset
	for _, h := range headers {
		n := h.prims + 2
		if h.prim == 3 {
			n = h.prims * 3
		}
		lo, hi := h.first, h.first+n
		if lo > len(indices) {
			lo = len(indices)
		}
		if hi > len(indices) {
			hi = len(indices)
		}
		chunk := indices[lo:hi]
		base := 0
		if len(chunk) > 0 {
			mx, mn := chunk[0], chunk[0]
			for _, v := range chunk {
				if v > mx {
					mx = v
				}
				if v < mn {
					mn = v
				}
			}
			if mx >= h.verts {
				base = mn
				if mx-base >= h.verts {
					lFail("index range too wide in %s", h.name)
				}
			}
		}
		start := h.voff + base*h.stride
		code := formats[h.stride]
		positions := make([][3]float64, h.verts)
		for i := range positions {
			o := start + i*h.stride
			if code == "f" {
				if o < 0 || o+12 > len(vbuf) {
					lFail("position read out of range")
				}
				for k := 0; k < 3; k++ {
					positions[i][k] = float64(math.Float32frombits(le.Uint32(vbuf[o+4*k:])))
				}
			} else {
				if o < 0 || o+6 > len(vbuf) {
					lFail("position read out of range")
				}
				for k := 0; k < 3; k++ {
					positions[i][k] = lHalf(le.Uint16(vbuf[o+2*k:]))
				}
			}
		}
		var faces [][3]int
		add := func(a, b, c int) {
			if a != b && b != c && a != c {
				faces = append(faces, [3]int{a - base, b - base, c - base})
			}
		}
		if h.prim == 3 {
			for i := 0; i+3 <= len(chunk); i += 3 {
				add(chunk[i], chunk[i+1], chunk[i+2])
			}
		} else {
			for i := 0; i+2 < len(chunk); i++ {
				if i%2 == 0 {
					add(chunk[i], chunk[i+1], chunk[i+2])
				} else {
					add(chunk[i+1], chunk[i], chunk[i+2])
				}
			}
		}
		subsets = append(subsets, lSubset{name: h.name, positions: positions, faces: faces, palette: h.palette, start: start, stride: h.stride})
	}
	return &lMesh{typ: typ, subsets: subsets, vbuf: vbuf}, nil
}

// lPositionFormat is position_format: "e" (half floats) or "f" (float32).
func lPositionFormat(vbuf []byte, hs []lHeader) string {
	step := func(v int) int {
		if s := v / 64; s > 1 {
			return s
		}
		return 1
	}
	marks, total := 0, 0
	for _, h := range hs {
		for i := 0; i < h.verts; i += step(h.verts) {
			total++
			o := h.voff + i*h.stride
			if o >= 0 && o+8 <= len(vbuf) && vbuf[o+6] == 0 && vbuf[o+7] == 0x3c {
				marks++
			}
		}
	}
	if total > 0 && float64(marks)/float64(total) >= 0.9 {
		return "e"
	}
	good, tot := 0, 0
	for _, h := range hs {
		for i := 0; i < h.verts; i += step(h.verts) {
			o := h.voff + i*h.stride
			if o < 0 || o+12 > len(vbuf) {
				lFail("position probe out of range")
			}
			for q := 0; q < 3; q++ {
				v := float64(math.Float32frombits(le.Uint32(vbuf[o+4*q:])))
				tot++
				if !math.IsNaN(v) && !math.IsInf(v, 0) && (v == 0 || (1e-4 < math.Abs(v) && math.Abs(v) < 4096)) {
					good++
				}
			}
		}
	}
	if tot < 1 {
		tot = 1
	}
	if float64(good)/float64(tot) >= 0.98 {
		return "f"
	}
	return "e"
}

// lPart is one composite_parts record: name and the 18 floats (nil when the record is cut off).
type lPart struct {
	name string
	vals []float64
}

func lCompositeParts(set []byte) (parts []lPart, err error) {
	defer lCatch(&err)
	lower := make([]byte, len(set))
	for i, c := range set {
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		lower[i] = c
	}
	pos := 0
	for {
		h := bytes.Index(lower[pos:], []byte("lod0|"))
		if h < 0 {
			return parts, nil
		}
		hit := pos + h
		e := bytes.IndexByte(set[hit:], 0)
		if e < 0 {
			lFail("unterminated part name")
		}
		end := hit + e
		p := lPart{name: latin1Bytes(set[hit+5 : end])}
		if end+73 <= len(set) {
			p.vals = make([]float64, 18)
			for i := range p.vals {
				p.vals[i] = float64(math.Float32frombits(le.Uint32(set[end+1+4*i:])))
			}
		}
		parts = append(parts, p)
		pos = end + 1
	}
}

func lPartIDs(vbuf []byte, s *lSubset) []int {
	n := len(s.positions)
	if len(s.palette) == 1 {
		ids := make([]int, n)
		for i := range ids {
			ids[i] = s.palette[0]
		}
		return ids
	}
	allowed := map[int]bool{}
	for _, p := range s.palette {
		allowed[p] = true
	}
	var best []int
	bestN := 0
	for offset := 12; offset < s.stride-3; offset += 4 {
		ids := make([]int, n)
		ok := true
		for i := 0; i < n; i++ {
			a := s.start + i*s.stride + offset
			if a >= len(vbuf) || a < 0 {
				lFail("part id read out of range")
			}
			end := a + 4
			if end > len(vbuf) {
				end = len(vbuf)
			}
			b := vbuf[a:end]
			same := true
			for _, c := range b {
				if c != b[0] {
					same = false
				}
			}
			if !same || !allowed[int(b[0])] {
				ok = false
				break
			}
			ids[i] = int(b[0])
		}
		if ok {
			distinct := map[int]bool{}
			for _, v := range ids {
				distinct[v] = true
			}
			if best == nil || len(distinct) > bestN {
				best, bestN = ids, len(distinct)
			}
		}
	}
	if best == nil {
		lFail("no part id field in %s", s.name)
	}
	return best
}

type lChunk struct {
	pts  [][3]float64
	tris int
}

// lMeshChunks is mesh_chunks: the LOD0 chunks visible at the start.
func (c *lctx) lMeshChunks(stem string, damaged map[string]bool) (typ int, chunks []lChunk, err error) {
	defer lCatch(&err)
	data, err := c.s.read(stem + "_lod0_data.res")
	if err != nil {
		return 0, nil, err
	}
	mesh, err := lParseMeshdata(data)
	if err != nil {
		return 0, nil, fmt.Errorf("%s: %v", stem, err)
	}
	var parts []lPart
	if mesh.typ == 2 && c.s.has(stem+".res") {
		set, err := c.s.read(stem + ".res")
		if err != nil {
			return 0, nil, err
		}
		if parts, err = lCompositeParts(set); err != nil {
			return 0, nil, err
		}
	}
	for si := range mesh.subsets {
		sub := &mesh.subsets[si]
		if strings.Contains(strings.ToLower(sub.name), "zonly") || len(sub.faces) == 0 {
			continue
		}
		if mesh.typ == 2 && len(parts) > 0 {
			ids := lPartIDs(mesh.vbuf, sub)
			seen := map[int]bool{}
			var order []int
			for _, id := range ids {
				if !seen[id] {
					seen[id] = true
					order = append(order, id)
				}
			}
			sort.Ints(order)
			for _, pid := range order {
				var part lPart
				if pid < len(parts) {
					part = parts[pid]
				} else {
					part = lPart{name: fmt.Sprintf("Part_%d", pid)}
				}
				if damaged[strings.TrimPrefix(strings.ToLower(part.name), "lod0|")] {
					continue
				}
				keep := map[int]bool{}
				var pts [][3]float64
				tris := 0
				for _, tri := range sub.faces {
					if ids[tri[0]] == pid && ids[tri[1]] == pid && ids[tri[2]] == pid {
						for _, v := range tri {
							if !keep[v] {
								keep[v] = true
								p := sub.positions[v]
								if part.vals != nil {
									lin, t := part.vals[6:15], part.vals[15:18]
									p = [3]float64{
										float64(p[0]*lin[0]) + float64(p[1]*lin[3]) + float64(p[2]*lin[6]) + t[0],
										float64(p[0]*lin[1]) + float64(p[1]*lin[4]) + float64(p[2]*lin[7]) + t[1],
										float64(p[0]*lin[2]) + float64(p[1]*lin[5]) + float64(p[2]*lin[8]) + t[2],
									}
								}
								pts = append(pts, p)
							}
						}
						tris++
					}
				}
				if len(pts) > 0 {
					chunks = append(chunks, lChunk{pts, tris})
				}
			}
		} else {
			chunks = append(chunks, lChunk{sub.positions, len(sub.faces)})
		}
	}
	return mesh.typ, chunks, nil
}

func lApply(m []float64, p [3]float64) [3]float64 {
	x, y, z := p[0], p[1], p[2]
	return [3]float64{
		float64(x*m[0]) + float64(y*m[4]) + float64(z*m[8]) + m[12],
		float64(x*m[1]) + float64(y*m[5]) + float64(z*m[9]) + m[13],
		float64(x*m[2]) + float64(y*m[6]) + float64(z*m[10]) + m[14],
	}
}

func lRound4(v [3]float64) []float64 {
	return []float64{pyRound(v[0], 4), pyRound(v[1], 4), pyRound(v[2], 4)}
}

// ---- the step

var lRequiredTypes = []string{"GameSharedResources.AlternateSpawnEntityData", "GameSharedResources.DamageAreaTriggerEntityData",
	"GameSharedResources.ClearAreaTriggerEntityData", "Entity.AreaGeometryEntityData",
	"GameSharedResources.GameEffectEntityData", "GameSharedResources.CapturePointEntityData",
	"GameSharedResources.VoiceOverEntityData", "Terrain.TerrainSplineData"}

func runLevel(game, mapName, out string) error {
	start := time.Now()
	nc, err := newCtx(game, mapName, out)
	if err != nil {
		return err
	}
	c := &lctx{s: nc.st, docs: map[string]*ldoc{}}
	m := nc.m
	levelDoc, err := c.doc("Levels/" + m.Level + ".dbx")
	if err != nil {
		return err
	}
	flags, rows, skipped, groupTotal, err := c.loadPlacements(levelDoc)
	if err != nil {
		return err
	}

	names := map[string]int{}
	type meshChunks struct {
		typ    int
		chunks []lChunk
	}
	cache := map[[2]string]*meshChunks{}
	byGUID := map[string]string{}
	placements := make([]any, 0, len(rows))
	categories, meshTypes := newCounterMap(), newCounterMap()
	uniqueMeshes := map[string]bool{}
	invisible, occluders := []string{}, []string{}
	for _, row := range rows {
		bp := ""
		if row.blueprint != nil {
			bp = *row.blueprint
		}
		key := [2]string{strings.ToLower(row.mesh), strings.ToLower(bp)}
		cm := cache[key]
		if cm == nil {
			damaged := nc.st.healthTable(bp).damaged
			typ, chunks, err := c.lMeshChunks(row.mesh, damaged)
			if err != nil {
				return err
			}
			cm = &meshChunks{typ, chunks}
			cache[key] = cm
		}
		cat := category(placeRow{name: row.name, source: row.source, mesh: row.mesh}, cm.typ)
		short := row.name
		if i := strings.LastIndex(short, "/"); i >= 0 {
			short = short[i+1:]
		}
		if short == "" {
			short = "object"
		}
		names[short]++
		label := fmt.Sprintf("%s_%04d", short, names[short])
		var lo, hi [3]float64
		first, tris := true, 0
		for _, ch := range cm.chunks {
			tris += ch.tris
			for _, p := range ch.pts {
				w := lApply(row.m, p)
				if first {
					lo, hi, first = w, w, false
					continue
				}
				for k := 0; k < 3; k++ {
					if w[k] < lo[k] {
						lo[k] = w[k]
					}
					if w[k] > hi[k] {
						hi[k] = w[k]
					}
				}
			}
		}
		if first {
			return fmt.Errorf("%s: no geometry", row.mesh)
		}
		var bpv any
		if row.blueprint != nil {
			bpv = *row.blueprint
		}
		placements = append(placements, om("label", label, "name", short, "asset", row.name, "source", row.source, "guid", row.guid, "blueprint", bpv,
			"mesh", row.mesh, "mesh_type", cm.typ, "category", cat, "matrix", lClean(row.m),
			"world_bounds_min_m", lRound4(lo), "world_bounds_max_m", lRound4(hi), "triangles_lod0_initial", tris))
		byGUID[strings.ToLower(row.guid)] = label
		categories.add(cat)
		meshTypes.add(fmt.Sprint(cm.typ))
		uniqueMeshes[strings.ToLower(row.mesh)] = true
		if cat == "invisible" {
			invisible = append(invisible, label)
		}
		if strings.HasPrefix(strings.ToLower(short), "occluder") {
			occluders = append(occluders, label)
		}
	}

	var instances []any
	typeCounts := newCounterMap()
	var levelData *omap
	for _, inst := range levelDoc.instances() {
		item := lInstanceRow(inst)
		if label, ok := byGUID[strings.ToLower(inst.Attrs["guid"])]; ok {
			item.set("placement_label", label)
		}
		instances = append(instances, item)
		t, _ := item.get("type")
		ts, _ := t.(string)
		typeCounts.add(ts)
		if levelData == nil && ts == "GameSharedResources.LevelData" {
			levelData = item
		}
	}
	if levelData == nil {
		return fmt.Errorf("no LevelData instance")
	}

	weatherPrefix := strings.ToLower(m.Weather)
	environment := newOmap()
	for _, e := range nc.st.all {
		k := strings.ToLower(e.Name)
		if strings.HasPrefix(k, weatherPrefix) && strings.HasSuffix(k, ".dbx") {
			wd, err := c.doc(e.Name)
			if err != nil {
				return err
			}
			list := []any{}
			for _, i := range wd.instances() {
				list = append(list, lInstanceRow(i))
			}
			environment.set(e.Name, list)
		}
	}
	unresolved := []string{}
	if b, err := os.ReadFile(filepath.Join(nc.root, "_status", "closure.json")); err == nil {
		var cl struct {
			Unresolved map[string]json.RawMessage `json:"unresolved"`
		}
		if err := json.Unmarshal(b, &cl); err != nil {
			return fmt.Errorf("closure.json: %v", err)
		}
		pref := strings.TrimRight(weatherPrefix, "/")
		for k := range cl.Unresolved {
			if strings.HasPrefix(k, pref) {
				unresolved = append(unresolved, k)
			}
		}
		sort.Strings(unresolved)
	}

	flagsOut := newOmap()
	for i, k := range flags.keys {
		p := flags.vals[i].([]float64)
		flagsOut.set(k, lRound4([3]float64{p[0], p[1], p[2]}))
	}
	req := newOmap()
	for _, t := range lRequiredTypes {
		req.set(t, typeCounts.n[t])
	}
	skippedOut := make([]any, len(skipped))
	for i, s := range skipped {
		skippedOut[i] = om("name", s.name, "why", s.why, "position_m", lRound4(s.pos))
	}
	note := m.WeatherNote
	if note == "" {
		note = fmt.Sprintf("All DBX under %s. Per-state settings are under States/; unresolved_weather_partitions lists partitions named in DBX that have no DBX in the archives.", m.Weather)
	}
	fields, _ := levelData.get("fields")
	doc := om(
		"level", m.Level, "units", "metres", "axes", "game frame, Y up",
		"matrix_layout", "16 floats, as in the DBX: rows are basis vectors, translation at [12:14]",
		"flags_m", flagsOut,
		"counts", om("placements_with_mesh", len(placements), "group_spawns", groupTotal,
			"categories", categories.omap(), "mesh_types", meshTypes.omap(),
			"unique_meshes", len(uniqueMeshes),
			"level_instances", len(instances), "instance_types", typeCounts.omap(),
			"reference_objects_without_mesh", len(skipped)),
		"required_types_present", req,
		"invisible_placements", invisible, "occluder_placements", occluders,
		"placements", placements,
		"reference_objects_without_mesh", skippedOut,
		"instances", instances,
		"environment", om("note", note, "unresolved_weather_partitions", unresolved, "partitions", environment),
		"level_data", fields)
	path := filepath.Join(nc.root, "level.json")
	if err := os.WriteFile(path, pyDump(doc, true), 0o644); err != nil {
		return err
	}
	fmt.Printf("level.json: %d placements, %d instances, %d weather partitions, unresolved weather %v; %.1fs\n",
		len(placements), len(instances), len(environment.keys), unresolved, time.Since(start).Seconds())
	return nil
}

package main

// bc2export destruction-chunks: Go port of the earlier browser prototype (arica; plus the parts of
// scripts/build-fx-data.js emitterOf and scripts/build-explosion-fx.js DESTRUCTION_EFFECTS it uses). Writes <out>/<map>/destruction-chunks/
// chunks.json, chunks.bin and the texture copies, including Arica's glass-break ParticleMesh emitters.
// Inputs: the export tree <fe> (default <out>/fe/<map>): dbx/**, meshes/Objects/Mesh_Particles/**.glb, textures/**.dds.

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func init() { registerPort("destruction-chunks", runDestructionChunks) }

var dcEffects = [][2]string{
	{"effect_brick_m_01", "effects/destruction/generic/object/debris/construction/effect_brick_m_01"},
	{"effect_bricks_red_01", "effects/destruction/generic/house/debris/effect_bricks_red_01"},
	{"effect_concreteblock_m_01", "effects/destruction/generic/object/debris/construction/effect_concreteblock_m_01"},
	{"effect_destruction_object_l_01", "effects/destruction/generic/object/effect_destruction_object_l_01"},
	{"effect_destruction_object_m_01", "effects/destruction/generic/object/effect_destruction_object_m_01"},
	{"effect_destructionsmoke_heavy_01", "effects/destruction/generic/house/smoke/effect_destructionsmoke_heavy_01"},
	{"effect_destructionsmoke_light_01", "effects/destruction/generic/house/smoke/effect_destructionsmoke_light_01"},
	{"effect_mec_brickblocks_gray", "effects/destruction/generic/house/debris/effect_mec_brickblocks_gray"},
	{"effect_metalbars_m_01", "effects/destruction/generic/object/debris/metal/effect_metalbars_m_01"},
	{"effect_metalplates_grey_01", "effects/destruction/generic/house/debris/effect_metalplates_grey_01"},
	{"effect_metalplates_m_01", "effects/destruction/generic/object/debris/metal/effect_metalplates_m_01"},
	{"effect_metalrods_m_01", "effects/destruction/generic/object/debris/metal/effect_metalrods_m_01"},
	{"effect_metalshards_m_01", "effects/destruction/generic/object/debris/metal/effect_metalshards_m_01"},
	{"effect_stoneblock_01", "fx/destruction/specific/objects/castleruins/effect_stoneblock_01"},
	{"effect_vehiclepartdestruction_l_01", "effects/destruction/generic/vehicles/effect_vehiclepartdestruction_l_01"},
	{"effect_vehiclepartdestruction_m_01", "effects/destruction/generic/vehicles/effect_vehiclepartdestruction_m_01"},
	{"effect_watertower_t01v01_br_tankdestruction_01", "effects/destruction/specific/street_objects/watertower_t01v01_br/effect_watertower_t01v01_br_tankdestruction_01"},
	{"effect_woodbeams_brown_01", "effects/destruction/generic/house/debris/effect_woodbeams_brown_01"},
	{"effect_woodboards_brown_01", "effects/destruction/generic/house/debris/effect_woodboards_brown_01"},
	{"effect_woodenbeam_brown_01", "effects/destruction/generic/object/debris/wood/effect_woodenbeam_brown_01"},
	{"effect_woodenboard_grey_01", "effects/destruction/generic/object/debris/wood/effect_woodenboard_grey_01"},
	{"effect_woodensplinter_brown_01", "effects/destruction/generic/object/debris/wood/effect_woodensplinter_brown_01"},
	{"effect_woodensplinter_grey_01", "effects/destruction/generic/house/debris/wood/effect_woodensplinter_grey_01"},
	{"fx_desctruction_guardtower_metalsheets", "fx/destruction/specific/objects/guardtower/fx_desctruction_guardtower_metalsheets"},
	{"fx_destruction_concreteblocks", "fx/destruction/specific/objects/guard_hut/fx_destruction_concreteblocks"},
	{"fx_destruction_destructionsmoke_heavy", "fx/destruction/specific/objects/guard_hut/fx_destruction_destructionsmoke_heavy"},
	{"fx_destruction_destructionsmoke_light", "fx/destruction/specific/objects/guard_hut/fx_destruction_destructionsmoke_light"},
	{"fx_destruction_metalplates", "fx/destruction/specific/objects/guard_hut/fx_destruction_metalplates"},
	{"fx_destruction_microdest_concrete", "fx/destruction/generic/objects/microdestruction/concrete/fx_destruction_microdest_concrete"},
	{"effect_glassbreakwindow_01", "effects/destruction/generic/glass/effect_glassbreakwindow_01"},
	{"fx_destruct_glasswindow_02", "fx/destruction/generic/objects/glass/fx_destruct_glasswindow_02"},
}

type dcTexture struct {
	file, name string
	srgb       bool
	maxSize    int
}

var dcTextures = map[string]dcTexture{
	"edge":       {"textures/Textures/Edge_Models/Edgemodels_t01v01_Df.dds", "edgemodels_t01v01_df.dds", true, 0},
	"concrete":   {"textures/Textures/MeshParticles/ConcreteBlock_M_01_Df.dds", "concreteblock_m_01_df.dds", true, 0},
	"dirt":       {"textures/Textures/_GENERAL/Dt_Dirt_001.dds", "dt_dirt_001.dds", true, 0},
	"occ":        {"textures/Textures/MeshParticles/Brick_Chunk_occ.dds", "brick_chunk_occ.dds", false, 0},
	"mskRust":    {"textures/Textures/_MASK/Msk_Plaster_Rust.dds", "msk_plaster_rust_256.dds", false, 256},
	"mskGeneric": {"textures/Textures/_MASK/Msk_Generic.dds", "msk_generic_256.dds", false, 256},
	"wood":       {"textures/Textures/_GENERAL/Dt_Wood_Old_001.dds", "dt_wood_old_001.dds", true, 0},
	"metalBulky": {"textures/Textures/_GENERAL/Dt_Metal_Bulky.dds", "dt_metal_bulky.dds", true, 0},
	"metalGalv":  {"textures/Textures/_GENERAL/Dt_Metal_Galvanized_001.dds", "dt_metal_galvanized_001.dds", true, 0},
	"glass":      {"textures/Textures/MeshParticles/CrackedGlass_01_C.dds", "crackedglass_01_c.dds", true, 0},
}

type dcMaterial struct {
	kind     string
	textures []string
	uv1      bool
}

func dcMaterialOfShader(shader, key string) dcMaterial {
	s := strings.ToLower(shader)
	has := func(sub string) bool { return strings.Contains(s, sub) }
	switch {
	case has("brick_m_01_mesh_material"):
		return dcMaterial{"brick", []string{"edge"}, false}
	case has("concreteblock_s_01_mesh_material"):
		return dcMaterial{"edge25", []string{"edge"}, false}
	case has("concreteblock_m_01_mesh_material"):
		return dcMaterial{"plain", []string{"concrete"}, false}
	case has("mec_brick_chunk"):
		return dcMaterial{"mec", []string{"edge", "mskRust", "occ"}, true}
	case has("particle_simple"):
		return dcMaterial{"plaster", []string{"dirt"}, false}
	case has("woodsplinter_brown"):
		return dcMaterial{"woodBrown", []string{"wood", "mskRust"}, false}
	case has("woodsplinter_grey"):
		return dcMaterial{"woodGrey", []string{"wood", "mskRust"}, false}
	case has("vehiclewreckparticle"):
		return dcMaterial{"wreck", []string{"metalGalv", "mskGeneric"}, false}
	case has("metalsheet_m_01_mesh_material"):
		return dcMaterial{"sheet", []string{"metalBulky"}, false}
	case has("stonewall_01"):
		return dcMaterial{"plain", []string{"concrete"}, false}
	case s == "objects/mesh_particles/generic/glass/glassshard01",
		s == "objects/mesh_particles/generic/glass/glassshard_sparkle01":
		// Both cooked shader keys bind CrackedGlass_01_C as sampler_Texture.
		return dcMaterial{"plain", []string{"glass"}, false}
	}
	cpFail("chunk mesh %s: no material rule for shader %s", key, shader)
	return dcMaterial{}
}

// dcCapDds: DDS DXT1 with the top mips dropped until the base is <= max (header rewritten).
func dcCapDds(buf []byte, max int) []byte {
	if string(buf[84:88]) != "DXT1" {
		cpFail("capDds: DXT1 only")
	}
	le := binary.LittleEndian
	h, w, mips, off := int(le.Uint32(buf[12:])), int(le.Uint32(buf[16:])), int(le.Uint32(buf[28:])), 128
	if mips == 0 {
		mips = 1
	}
	mx := func(a, b int) int {
		if a > b {
			return a
		}
		return b
	}
	for mx(w, h) > max && mips > 1 {
		off += mx(1, w>>2) * mx(1, h>>2) * 8
		w, h = mx(1, w>>1), mx(1, h>>1)
		mips--
	}
	out := append(append([]byte{}, buf[:128]...), buf[off:]...)
	le.PutUint32(out[12:], uint32(h))
	le.PutUint32(out[16:], uint32(w))
	le.PutUint32(out[20:], uint32(mx(1, w>>2)*mx(1, h>>2)*8))
	le.PutUint32(out[28:], uint32(mips))
	return out
}

// ---- dbx (ordered, JS object semantics) ----------------------------------------------------------------------------

type dcNode struct {
	Tag      string         `json:"tag"`
	Attrs    map[string]any `json:"attrs"`
	Children []*dcNode      `json:"children"`
	Text     *string        `json:"text"`
	BytesHex *string        `json:"bytes_hex"`
	Float32  []any          `json:"float32"`
	Int32    []any          `json:"int32"`
}

func (n *dcNode) attr(k string) (string, bool) {
	if n == nil || n.Attrs == nil {
		return "", false
	}
	s, ok := n.Attrs[k].(string)
	return s, ok
}

type dcFields struct {
	names []string
	m     map[string]*dcNode
}

// dcFieldsOf is fieldsOf: Object.fromEntries of the children by attrs.name (first position, last value).
func dcFieldsOf(n *dcNode) *dcFields {
	f := &dcFields{m: map[string]*dcNode{}}
	for _, c := range n.Children {
		name, _ := c.attr("name")
		if _, ok := f.m[name]; !ok {
			f.names = append(f.names, name)
		}
		f.m[name] = c
	}
	return f
}

func (f *dcFields) get(name string) *dcNode { return f.m[name] }

type dcInstances struct {
	order []string
	m     map[string]*dcNode
}

func dcInstancesOf(data []byte) *dcInstances {
	var doc struct {
		Tree []struct {
			Children []*dcNode `json:"children"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		cpFail("dbx json: %v", err)
	}
	by := &dcInstances{m: map[string]*dcNode{}}
	for _, part := range doc.Tree {
		for _, n := range part.Children {
			if n.Tag != "instance" {
				continue
			}
			g, _ := n.attr("guid")
			g = strings.ToLower(g)
			if _, ok := by.m[g]; !ok {
				by.order = append(by.order, g)
			}
			by.m[g] = n
		}
	}
	return by
}

func (b *dcInstances) get(ref string) *dcNode { return b.m[strings.ToLower(ref)] }

func (b *dcInstances) find(typ string) *dcNode {
	for _, g := range b.order {
		if t, _ := b.m[g].attr("type"); t == typ {
			return b.m[g]
		}
	}
	return nil
}

const dcJunk = -431602080

var dcIntFields = map[string]bool{"MaxCount": true, "MaxInstanceCount": true, "AnimationFrame": true}
var dcSkip = map[string]bool{"Pre": true, "Post": true, "Deprecated": true, "NextProcessor": true, "Edited": true, "EvaluatorInput": true, "AcceptsEvaluator": true, "DefaultValues": true,
	"WaitingForUbbe": true, "EvaluatorType": true, "ProcessorType": true, "EmitterParameter": true}
var dcTemplateFields = []string{"MaxCount", "Lifetime", "EmittableType", "Mesh", "Emissive", "Opaque", "AmbientLightBlendFactor", "AlphaAsColorBlendFactor", "ForceNiceSorting", "LocalSpace",
	"MaxDistanceForScaling", "DistanceScaleMinClamp", "DistanceScaleMaxClamp", "SoftParticlesFadeDistanceMultiplier"}

var dcGuidTail = regexp.MustCompile(`/[0-9a-f-]{36}$`)

func dcCamel(s string) string {
	if s == "" {
		cpFail("empty field name")
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// dcValue is value(c, name) of build-fx-data.js; wlUndefined where JS returns undefined.
func dcValue(c *dcNode, name string) any {
	if c.Tag == "complex" && c.Children != nil {
		o := wlNewObj()
		for _, x := range c.Children {
			xn, _ := x.attr("name")
			v := dcValue(x, xn)
			if _, u := v.(wlUndef); !u {
				o.set(dcCamel(xn), v)
			}
		}
		return o
	}
	if c.Tag == "complex" {
		if c.Float32 == nil {
			cpFail("complex %s has no float32", name)
		}
		out := []any{}
		for _, x := range c.Float32 {
			if f, ok := x.(float64); ok && f == dcJunk {
				continue
			}
			out = append(out, x)
		}
		return out
	}
	if c.Tag == "array" {
		return wlUndefined
	}
	if ref, ok := c.Attrs["ref"]; ok {
		s, _ := ref.(string)
		if s == "null" {
			return nil
		}
		return dcGuidTail.ReplaceAllString(s, "")
	}
	if c.Text != nil && c.Float32 == nil && c.BytesHex == nil {
		return *c.Text
	}
	if c.BytesHex != nil {
		return *c.BytesHex != "00"
	}
	if c.Float32 != nil {
		var src []any
		if dcIntFields[name] {
			if c.Int32 == nil {
				cpFail("field %s has no int32", name)
			}
			src = c.Int32
		} else {
			src = c.Float32
		}
		if len(src) == 0 {
			return wlUndefined
		}
		return src[0]
	}
	return wlUndefined
}

func dcProject(n *dcNode, only []string) *wlObj {
	out := wlNewObj()
	f := dcFieldsOf(n)
	for _, name := range f.names {
		if dcSkip[name] {
			continue
		}
		if only != nil {
			ok := false
			for _, o := range only {
				if o == name {
					ok = true
				}
			}
			if !ok {
				continue
			}
		}
		v := dcValue(f.m[name], name)
		if _, u := v.(wlUndef); !u {
			out.set(dcCamel(name), v)
		}
	}
	return out
}

var dcEtPrefix = regexp.MustCompile(`^Et`)
var dcPtPrefix = regexp.MustCompile(`^Pt`)

func dcEvaluators(n *dcNode, by *dcInstances) []any {
	list := []any{}
	pre := dcFieldsOf(n).get("Pre")
	ref := ""
	if pre != nil {
		ref, _ = pre.attr("ref")
	}
	for guard := 0; ref != "" && ref != "null" && guard < 8; guard++ {
		e := by.get(ref)
		if e == nil {
			cpFail("dbx: evaluator %s not found", ref)
		}
		f := dcFieldsOf(e)
		et := f.get("EvaluatorType")
		if et == nil || et.Text == nil {
			cpFail("evaluator %s has no EvaluatorType", ref)
		}
		var param any = nil
		if ep := f.get("EmitterParameter"); ep != nil && ep.Text != nil && *ep.Text != "EmitterParameterNone" {
			param = *ep.Text
		}
		o := wlNewObj().set("type", dcEtPrefix.ReplaceAllString(*et.Text, "")).set("parameter", param)
		p := dcProject(e, nil)
		for _, k := range p.keys {
			o.set(k, p.vals[k])
		}
		list = append(list, o)
		ref = ""
		if nx := f.get("Pre"); nx != nil {
			ref, _ = nx.attr("ref")
		}
	}
	return list
}

type dcEmitter struct {
	name        string
	probability any
	template    *wlObj
	processors  *wlObj
}

var dcEmitterRef = regexp.MustCompile(`^(.*)/([0-9a-f-]{36})$`)

func dcEmitterOf(src *cpSources, levelDir string, entity *dcNode) *dcEmitter {
	f := dcFieldsOf(entity)
	em := f.get("Emitter")
	if em == nil {
		cpFail("entity has no Emitter")
	}
	ref, _ := em.attr("ref")
	m := dcEmitterRef.FindStringSubmatch(ref)
	if m == nil {
		cpFail("dbx: bad emitter ref %s", ref)
	}
	file := "dbx/levels/" + levelDir + "/" + m[1] + ".dbx.json"
	data, ok := src.find(file)
	if !ok {
		cpFail("source %s: missing", file)
	}
	inst := dcInstancesOf(data)
	docInst := inst.m[m[2]]
	if docInst == nil || func() string { t, _ := docInst.attr("type"); return t }() != "Emitter.EmitterDocument" {
		cpFail("dbx: %s has no EmitterDocument %s", file, m[2])
	}
	template := inst.find("Emitter.EmitterTemplateData")
	if template == nil {
		cpFail("dbx: %s has no EmitterTemplateData", file)
	}
	processors := wlNewObj()
	for _, g := range inst.order {
		n := inst.m[g]
		nf := dcFieldsOf(n)
		ptn := nf.get("ProcessorType")
		if ptn == nil || ptn.Text == nil || *ptn.Text == "" {
			continue
		}
		entry := dcProject(n, nil)
		if ev := dcEvaluators(n, inst); len(ev) > 0 {
			entry.set("evaluators", ev)
		}
		if en := nf.get("Enable"); en != nil && en.BytesHex != nil && *en.BytesHex == "00" {
			entry.set("enable", false)
		}
		processors.set(dcPtPrefix.ReplaceAllString(*ptn.Text, ""), entry)
	}
	for _, need := range []string{"UpdateAge", "SpawnRate", "SpawnSpeed"} {
		if _, ok := processors.vals[need]; !ok {
			cpFail("dbx: %s lacks processor Pt%s", file, need)
		}
	}
	sp := f.get("SpawnProbability")
	if sp == nil || len(sp.Float32) == 0 {
		cpFail("emitter has no SpawnProbability")
	}
	parts := strings.Split(m[1], "/")
	return &dcEmitter{name: parts[len(parts)-1], probability: sp.Float32[0], template: dcProject(template, dcTemplateFields), processors: processors}
}

// ---- GLB mesh particle -------------------------------------------------------------------------------------------------

type dcGlbDoc struct {
	Accessors []struct {
		BufferView    int    `json:"bufferView"`
		ByteOffset    int    `json:"byteOffset"`
		ComponentType int    `json:"componentType"`
		Count         int    `json:"count"`
		Type          string `json:"type"`
	} `json:"accessors"`
	BufferViews []struct {
		ByteOffset int `json:"byteOffset"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
	Meshes []struct {
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    int            `json:"indices"`
			Extras     *struct {
				Zonly  any    `json:"zonly"`
				Shader string `json:"shader"`
			} `json:"extras"`
		} `json:"primitives"`
	} `json:"meshes"`
}

type dcMesh struct {
	positions, normals, uv, uv1 []float32
	indices                     []uint16
	shader                      string
}

func dcGlbPrimitive(buf []byte) *dcMesh {
	if len(buf) < 20 || binary.LittleEndian.Uint32(buf) != 0x46546c67 {
		cpFail("not a GLB")
	}
	jl := int(binary.LittleEndian.Uint32(buf[12:]))
	var g dcGlbDoc
	if err := json.Unmarshal(buf[20:20+jl], &g); err != nil {
		cpFail("glb json: %v", err)
	}
	bin := buf[20+jl+8:]
	readF := func(i, comps int) []float32 {
		a, bv := g.Accessors[i], g.BufferViews[g.Accessors[i].BufferView]
		if a.ComponentType != 5126 || (bv.ByteStride != 0 && bv.ByteStride != comps*4) {
			cpFail("accessor %d: unexpected layout", i)
		}
		off, n := bv.ByteOffset+a.ByteOffset, a.Count*comps
		out := make([]float32, n)
		for k := range out {
			out[k] = math.Float32frombits(binary.LittleEndian.Uint32(bin[off+4*k:]))
		}
		return out
	}
	var prims []int
	for i, p := range g.Meshes[0].Primitives {
		if p.Extras == nil || !wlTruthy(p.Extras.Zonly) {
			prims = append(prims, i)
		}
	}
	if len(prims) != 1 {
		cpFail("expected one visible primitive, got %d", len(prims))
	}
	p := g.Meshes[0].Primitives[prims[0]]
	m := &dcMesh{positions: readF(p.Attributes["POSITION"], 3), normals: readF(p.Attributes["NORMAL"], 3), uv: readF(p.Attributes["TEXCOORD_0"], 2), shader: p.Extras.Shader}
	if i, ok := p.Attributes["TEXCOORD_1"]; ok {
		m.uv1 = readF(i, 2)
	}
	a, bv := g.Accessors[p.Indices], g.BufferViews[g.Accessors[p.Indices].BufferView]
	if a.ComponentType != 5123 || (bv.ByteStride != 0 && bv.ByteStride != 2) {
		cpFail("accessor %d: unexpected layout", p.Indices)
	}
	off := bv.ByteOffset + a.ByteOffset
	m.indices = make([]uint16, a.Count)
	for k := range m.indices {
		m.indices[k] = binary.LittleEndian.Uint16(bin[off+2*k:])
	}
	return m
}

func dcRangesOf(proc *wlObj) []any {
	out := []any{}
	if proc == nil {
		return out
	}
	evs, _ := proc.get("evaluators").([]any)
	for _, e := range evs {
		eo := e.(*wlObj)
		if eo.get("type") == "Random" {
			out = append(out, []any{eo.get("min"), eo.get("max")})
		}
	}
	return out
}

func dcRawOf(proc *wlObj, typ string) *wlObj {
	if proc == nil {
		return nil
	}
	evs, _ := proc.get("evaluators").([]any)
	for _, e := range evs {
		eo := e.(*wlObj)
		if eo.get("type") == typ {
			return eo
		}
	}
	return nil
}

func dcNullish(v any) bool {
	if _, u := v.(wlUndef); u {
		return true
	}
	return v == nil
}

func dcOr(v, def any) any {
	if dcNullish(v) {
		return def
	}
	return v
}

func dcNum(v any, what string) float64 {
	f, ok := v.(float64)
	if !ok {
		cpFail("%s is not a number", what)
	}
	return f
}

type dcFile struct {
	name string
	data []byte
}

func dcBuild(src *cpSources) []dcFile {
	meshes, effects := wlNewObj(), wlNewObj()
	var blobs []byte
	usedTex := map[string]bool{}
	cursor := 0
	addMesh := func(ref string) string {
		parts := strings.Split(ref, "/")
		key := parts[len(parts)-1]
		if _, ok := meshes.vals[key]; ok {
			return key
		}
		rel := ref + ".glb"
		if strings.HasPrefix(rel, "objects/") {
			rel = "Objects/" + rel[len("objects/"):]
		}
		data, ok := src.find("meshes/" + rel)
		if !ok {
			cpFail("mesh %s: missing in the export", rel)
		}
		m := dcGlbPrimitive(data)
		mat := dcMaterialOfShader(m.shader, key)
		if mat.uv1 && m.uv1 == nil {
			cpFail("mesh %s: TEXCOORD_1 missing", key)
		}
		if !mat.uv1 {
			m.uv1 = nil
		}
		b := [6]float64{math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1), math.Inf(-1)}
		for i := 0; i < len(m.positions); i += 3 {
			for a := 0; a < 3; a++ {
				v := float64(m.positions[i+a])
				b[a] = math.Min(b[a], v)
				b[a+3] = math.Max(b[a+3], v)
			}
		}
		var segs [][]byte
		segs = append(segs, wlF32Bytes(m.positions), wlF32Bytes(m.normals), wlF32Bytes(m.uv), wlU16Bytes(m.indices))
		if m.uv1 != nil {
			segs = append(segs, wlF32Bytes(m.uv1))
		}
		offs := make([]int, len(segs))
		o := cursor
		for i, s := range segs {
			offs[i] = o
			blobs = append(blobs, s...)
			o += len(s)
		}
		cursor = o
		if cursor%4 != 0 {
			pad := 4 - cursor%4
			blobs = append(blobs, make([]byte, pad)...)
			cursor += pad
		}
		names, srgb := []any{}, []any{}
		for _, t := range mat.textures {
			usedTex[t] = true
			names = append(names, dcTextures[t].name)
			srgb = append(srgb, dcTextures[t].srgb)
		}
		bounds := make([]any, 6)
		for i, x := range b {
			bounds[i] = wlRound(x*1e5) / 1e5
		}
		var uv1 any
		if m.uv1 != nil {
			uv1 = offs[4]
		}
		meshes.set(key, wlNewObj().set("source", "meshes/"+rel).set("shader", m.shader).
			set("material", wlNewObj().set("kind", mat.kind).set("textures", names).set("srgb", srgb)).
			set("vertices", len(m.positions)/3).set("indices", len(m.indices)).
			set("positions", offs[0]).set("normals", offs[1]).set("uv", offs[2]).set("index", offs[3]).set("uv1", uv1).set("bounds", bounds))
		return key
	}
	const levelDir = "mp_006cq"
	for _, e := range dcEffects {
		name, dbx := e[0], e[1]
		file := "dbx/" + dbx + ".dbx.json"
		data, ok := src.find(file)
		if !ok {
			cpFail("source %s: missing", file)
		}
		by := dcInstancesOf(data)
		asset := by.find("Entity.EffectAsset")
		if asset == nil {
			cpFail("%s: no EffectAsset", dbx)
		}
		objRef, _ := dcFieldsOf(asset).get("Object").attr("ref")
		root := by.get(objRef)
		if root == nil {
			cpFail("%s: no root entity", dbx)
		}
		comps := dcFieldsOf(root).get("Components")
		list := []any{}
		for _, c := range comps.Children {
			cref, _ := c.attr("ref")
			e := by.get(cref)
			if t, _ := e.attr("type"); e == nil || t != "Emitter.EmitterEntityData" {
				continue
			}
			em := dcEmitterOf(src, levelDir, e)
			if em.template.get("emittableType") != "ParticleMesh" {
				continue
			}
			mref, ok := em.template.get("mesh").(string)
			if !ok {
				cpFail("emitter %s has no mesh", em.name)
			}
			meshKey := addMesh(mref)
			p := em.processors
			proc := func(n string) *wlObj { o, _ := p.vals[n].(*wlObj); return o }
			rigid := proc("SpawnSize") == nil
			rate := dcNum(proc("SpawnRate").get("spawnRate"), "spawnRate")
			window, _ := em.template.get("lifetime").(float64)
			maxCount := 0.0
			if mc, ok := em.template.get("maxCount").(float64); ok {
				maxCount = float64(int32(int64(mc)))
			}
			dir, dxyz, box := dcRawOf(proc("SpawnDirection"), "RotateVector"), dcRawOf(proc("SpawnDirection"), "RandomXYZ"), dcRawOf(proc("SpawnPosition"), "Box")
			rot, drag := dcRawOf(proc("SpawnRotation"), "RandomXYZ"), dcRawOf(proc("AirResistance"), "Polynomial")
			count, delayStep := 1.0, 0.0
			if window > 0 {
				count = math.Ceil(float64(rate*window) - 1e-6)
				delayStep = 1 / rate
			}
			count = math.Min(maxCount, count)
			xyz := func(o *wlObj, k ...string) []any {
				out := make([]any, len(k))
				for i, n := range k {
					out[i] = o.get(n)
				}
				return out
			}
			var coneDeg any = nil
			if dir != nil {
				coneDeg = dir.get("angle")
			}
			var dirXYZ any = nil
			if dxyz != nil {
				dirXYZ = xyz(dxyz, "minX", "maxX", "minY", "maxY", "minZ", "maxZ")
			}
			var boxV any = []any{0.0, 0.0, 0.0}
			if box != nil {
				boxV = box.get("dimensions")
			}
			var rotXYZ any = []any{0.0, 0.0, 0.0, 0.0, 0.0, 0.0}
			if rot != nil {
				rotXYZ = xyz(rot, "minX", "maxX", "minY", "maxY", "minZ", "maxZ")
			}
			var dragCurve any = nil
			if drag != nil {
				dragCurve = wlNewObj().set("coefficients", drag.get("coefficients")).set("scaleValue", drag.get("scaleValue")).set("minClamp", drag.get("minClamp")).set("maxClamp", drag.get("maxClamp"))
			}
			opt := func(n, k string, def any) any {
				if o := proc(n); o != nil {
					return dcOr(o.get(k), def)
				}
				return def
			}
			list = append(list, wlNewObj().set("name", em.name).set("mesh", meshKey).set("rigid", rigid).set("probability", em.probability).
				set("count", count).set("delayStep", delayStep).
				set("speed", proc("SpawnSpeed").get("speed")).set("speedRandom", dcRangesOf(proc("SpawnSpeed"))).
				set("coneDeg", coneDeg).set("dirXYZ", dirXYZ).set("box", boxV).
				set("size", opt("SpawnSize", "size", 1.0)).set("sizeRandom", dcRangesOf(proc("SpawnSize"))).
				set("rotXYZ", rotXYZ).
				set("rotSpeed", opt("SpawnRotationSpeed", "rotationSpeed", 0.0)).set("rotSpeedRandom", dcRangesOf(proc("SpawnRotationSpeed"))).
				set("gravity", opt("Gravity", "gravity", nil)).set("drag", opt("AirResistance", "dragFactor", 0.0)).set("dragCurve", dragCurve).
				set("life", proc("UpdateAge").get("lifetime")))
		}
		if len(list) > 0 {
			effects.set(name, wlNewObj().set("dbx", dbx).set("emitters", list))
		}
	}
	bin := blobs
	doc := wlNewObj().set("version", 1).
		set("notes", "BD-CH1: ParticleMesh chunk emitters of the destroyed-state effects (values copied from the dbx; rigid = havok debris emitter without SpawnSize / Gravity: the engine simulated them as rigid bodies). Units as in the data: speed m/s, angles degrees, rotSpeed rad/s (inferred), gravity m/s^2, drag 1/s.").
		set("binary", "chunks.bin").set("binaryBytes", len(bin)).set("meshes", meshes).set("effects", effects)
	files := []dcFile{{"chunks.json", []byte(wlStringify(doc) + "\n")}, {"chunks.bin", bin}}
	var texKeys []string
	for k := range usedTex {
		texKeys = append(texKeys, k)
	}
	sort.Slice(texKeys, func(i, j int) bool { return cpCmp(texKeys[i], texKeys[j]) < 0 })
	for _, k := range texKeys {
		t := dcTextures[k]
		b := src.need(t.file)
		if t.maxSize > 0 {
			b = dcCapDds(b, t.maxSize)
		}
		files = append(files, dcFile{t.name, b})
	}
	return files
}

func runDestructionChunks(args []string) (err error) {
	fs := flag.NewFlagSet("destruction-chunks", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id (arica only)")
	out := fs.String("out", "", "data root: reads <out>/fe/<map>, writes <out>/<map>/destruction-chunks")
	fe := fs.String("fe", "", "export tree root (default <out>/fe/<map>)")
	to := fs.String("to", "", "output folder (default <out>/<map>/destruction-chunks)")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	if *mapName != "arica" {
		return fmt.Errorf("destruction-chunks: only arica is ported (the JS skips absent sources for other maps)")
	}
	feRoot, dest := *fe, *to
	if feRoot == "" {
		feRoot = filepath.Join(*out, "fe", *mapName)
	}
	if dest == "" {
		dest = filepath.Join(*out, *mapName, "destruction-chunks")
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(cpErr); ok {
				err = fmt.Errorf("destruction-chunks: %s", string(e))
				return
			}
			panic(r)
		}
	}()
	t0 := time.Now()
	files := dcBuild(newCpSources(feRoot))
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	total := 0
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dest, f.name), f.data, 0o644); err != nil {
			return err
		}
		total += len(f.data)
	}
	fmt.Printf("wrote %d files (%d bytes) to %s; %d ms\n", len(files), total, dest, time.Since(t0).Milliseconds())
	return nil
}

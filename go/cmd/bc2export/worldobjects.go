package main

// Port of the earlier browser prototype (the map build, not --vehicles-only): world.json, world.bin, textures/, destruction.json,
// destruction.bin. The T2 material table (objmat.json: generated surface programs, from tools/transpile.py + validate_materials.py) is
// built in process (t2objects.go). The destruction table (a recording's composite ids and group sizes,
// tools/destruction_config_<level>.json) is embedded (frozen/). Everything else comes from the game folder through the in-process
// export steps (dbx, level, textures, materials, meshes, anim into the scratch export folder).
//
// Float handling follows Python: doubles all the way, narrowed to float32 only when an array('f') is appended to; every product is
// wrapped in float64() so that nothing fuses.

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
)

const (
	objCompositeMeshType = 2
	objMaxColourSat      = 0.4
	objKeepOriginal      = 0.5
	objUnwrapMargin      = 0.01
	objMinMetres         = 0.2
	objMaxMetres         = 30.0
)

var (
	objGlassMask    = "Textures/_MASK/Msk_Glas"       // Texture5 of the Glass shader, UNORM
	objGlassDirt    = "Textures/_GENERAL/Dt_Dirt_002" // Texture4, sRGB view
	objGlass        = regexp.MustCompile(`(?i)_(glass|windows?)$`)
	objNotColour    = regexp.MustCompile(`(?i)(^nm_|_nm$|_n$|^msk_|mask|_oc($|_|rgb)|oc_rgb|skyoc|testnoise|_atlas|atlas_|shadow)`)
	objGrime        = regexp.MustCompile(`(?i)^dt_(dirt|rust)`)
	objOcclusion    = regexp.MustCompile(`(?i)_oc(_\d+|_?rgb)?$`)
	objLoadable     = map[string]bool{"DXT1": true, "DXT3": true, "DXT5": true}
	objEnabledClass = map[string]bool{"pilot": true, "top35": true, "other": true}
)

var objIdentity = [16]float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}

func objPanic(format string, a ...any) { panic(fmt.Sprintf(format, a...)) }

// ---- the texture library

type texRow struct{ dds, format string }

type texLib struct {
	rows   map[string]texRow
	export string
	out    string
	used   map[string]int
	listed []*omap
}

func newTexLib(export, out string) (*texLib, error) {
	b, err := os.ReadFile(filepath.Join(export, "textures", "index.json"))
	if err != nil {
		return nil, err
	}
	doc, err := ojParse(b)
	if err != nil {
		return nil, err
	}
	l := &texLib{rows: map[string]texRow{}, export: export, out: out, used: map[string]int{}}
	for _, r := range ojList(ojGet(doc, "textures")) {
		l.rows[strings.ToLower(strings.TrimSuffix(ojStr(ojGet(r, "game_path")), ".res"))] = texRow{ojStr(ojGet(r, "dds")), ojStr(ojGet(r, "dds_format"))}
	}
	if err := os.RemoveAll(out); err != nil {
		return nil, err
	}
	return l, os.MkdirAll(out, 0o755)
}

func (l *texLib) has(path string) bool { _, ok := l.rows[strings.ToLower(path)]; return ok }

func (l *texLib) loadable(path string) bool {
	r, ok := l.rows[strings.ToLower(path)]
	if !ok {
		objPanic("KeyError: texture %q is not in textures/index.json", path)
	}
	return objLoadable[r.format]
}

func (l *texLib) use(path string) int {
	key := strings.ToLower(path)
	if i, ok := l.used[key]; ok {
		return i
	}
	r := l.rows[key]
	i := len(l.listed)
	l.used[key] = i
	data, err := os.ReadFile(filepath.Join(l.export, filepath.FromSlash(r.dds)))
	if err != nil {
		panic(err)
	}
	name := strconv.Itoa(i) + ".dds"
	if err := os.WriteFile(filepath.Join(l.out, name), data, 0o644); err != nil {
		panic(err)
	}
	l.listed = append(l.listed, om("file", name, "path", path, "format", r.format, "grey", objAvgSaturation(data) > objMaxColourSat))
	return i
}

// useOpt is library.use(path) for a path that may be None; the result is an int or nil.
func (l *texLib) useOpt(path string, ok bool) any {
	if !ok {
		return nil
	}
	return l.use(path)
}

func objAvgSaturation(dds []byte) float64 {
	block := 16
	if len(dds) >= 88 && string(dds[84:88]) == "DXT1" {
		block = 8
	}
	colour := binary.LittleEndian.Uint16(dds[len(dds)-block+block-8:])
	r, g, b := float64(colour>>11&31)/31, float64(colour>>5&63)/63, float64(colour&31)/31
	return math.Max(r, math.Max(g, b)) - math.Min(r, math.Min(g, b))
}

// ---- object materials (world/objmat.json)

type objMatKey struct {
	id    string
	other bool
}

type objMaterials struct {
	doc, keys, materials, programs *omap
	lib                            *texLib
	programIdx                     map[string]int
	programsOut                    []any
	materialIdx                    map[objMatKey]int
	materialsOut                   []*omap
	keyOf                          map[string]string
}

func newObjMaterials(b []byte, lib *texLib) (*objMaterials, error) {
	d, err := ojParse(b)
	if err != nil {
		return nil, err
	}
	o := &objMaterials{doc: ojMap(d), lib: lib, programIdx: map[string]int{}, materialIdx: map[objMatKey]int{}}
	o.keys, o.materials, o.programs = ojMap(ojGet(d, "keys")), ojMap(ojGet(d, "materials")), ojMap(ojGet(d, "programs"))
	o.keyOf = matKeyIndex(o.keys)
	validated := false
	for _, p := range o.programs.vals {
		validated = validated || ojHas(p, "validated")
	}
	if !validated {
		return nil, fmt.Errorf("objmat.json has no validation result: run tools/validate_materials.py after tools/transpile.py")
	}
	return o, nil
}

func (o *objMaterials) entry(dbKey string, ok bool) *omap {
	if !ok || dbKey == "" {
		return nil
	}
	v, _ := o.keys.get(dbKey)
	return ojMap(v)
}

func (o *objMaterials) program(entry *omap) *omap {
	m, _ := o.materials.get(ojStr(ojGet(entry, "material")))
	p, _ := o.programs.get(ojStr(ojGet(m, "program")))
	return ojMap(p)
}

func objBackdropProgram(p *omap) bool {
	return ojTruthy(ojGet(p, "blend")) || ojTruthy(ojGet(p, "cutout"))
}

func objSlotSet(program *omap) map[int]bool {
	s := map[int]bool{}
	for _, v := range ojList(ojGet(program, "slots")) {
		s[ojInt(v)] = true
	}
	return s
}

// check is ObjectMaterials.check: (reason, material id).
func (o *objMaterials) check(dbKey string, offsets map[int]bool, category string) (string, string) {
	e := o.entry(dbKey, true)
	if e == nil {
		return "not in the table", ""
	}
	if !e.has("material") {
		return "program unsupported", ""
	}
	mat, _ := o.materials.get(ojStr(ojGet(e, "material")))
	program := o.program(e)
	if category != "objects" && !(category == "backdrop" && objBackdropProgram(program)) {
		return "category without programs", ""
	}
	if !objEnabledClass[ojStr(ojGet(e, "class"))] {
		return "class " + ojStr(ojGet(e, "class")), ""
	}
	if !ojTruthy(ojGet(program, "validated")) {
		return "program not validated", ""
	}
	for s := range objSlotSet(program) {
		if !offsets[s] {
			return "vertex slots missing", ""
		}
	}
	if tx := ojMap(ojGet(mat, "textures")); tx != nil {
		for _, p := range tx.vals {
			if !o.lib.has(ojStr(p)) || !o.lib.loadable(ojStr(p)) {
				return "texture not loadable", ""
			}
		}
	}
	return "enabled", ojStr(ojGet(e, "material"))
}

func (o *objMaterials) slotsFor(keys []any, blendedOnly bool) map[int]bool {
	slots := map[int]bool{}
	for _, k := range keys {
		ks, ok := k.(string)
		e := o.entry(ks, ok)
		if e != nil && e.has("material") && objEnabledClass[ojStr(ojGet(e, "class"))] {
			p := o.program(e)
			if ojTruthy(ojGet(p, "validated")) && (objBackdropProgram(p) || !blendedOnly) {
				for s := range objSlotSet(p) {
					slots[s] = true
				}
			}
		}
	}
	return slots
}

// indexOf is ObjectMaterials.index_of.
func (o *objMaterials) indexOf(materialID, cls string) int {
	mk := objMatKey{materialID, cls == "other"}
	if i, ok := o.materialIdx[mk]; ok && cls == "pilot" {
		o.materialsOut[i].set("class", "pilot")
	}
	if _, ok := o.materialIdx[mk]; !ok {
		mv, _ := o.materials.get(materialID)
		material := ojMap(mv)
		pid := ojStr(ojGet(material, "program"))
		if _, ok := o.programIdx[pid]; !ok {
			o.programIdx[pid] = len(o.programsOut)
			program := ojMap(ojGet(o.programs, pid))
			pr := om("id", pid, "statements", ojGet(program, "statements"), "outputs", ojGet(program, "outputs"), "slots", ojGet(program, "slots"),
				"world", ojGet(program, "world"), "registers", ojGet(program, "registers"))
			if ojTruthy(ojGet(program, "normal")) {
				pr.set("normal", true)
			}
			if ojTruthy(ojGet(program, "unlit")) {
				pr.set("unlit", true)
			}
			for _, k := range []string{"blend", "time", "fade", "cutout"} {
				if ojTruthy(ojGet(program, k)) {
					pr.set(k, ojGet(program, k))
				}
			}
			o.programsOut = append(o.programsOut, pr)
		}
		tex := newOmap()
		if tx := ojMap(ojGet(material, "textures")); tx != nil {
			for i, r := range tx.keys {
				tex.set(r, o.lib.use(ojStr(tx.vals[i])))
			}
		}
		o.materialIdx[mk] = len(o.materialsOut)
		o.materialsOut = append(o.materialsOut, om("id", materialID, "key", o.matKey(materialID), "program", o.programIdx[pid], "textures", tex, "srgb", ojGet(material, "srgb"), "class", cls))
	}
	return o.materialIdx[mk]
}

func (o *objMaterials) hints(dbKey string, ok bool) *omap {
	if h := ojGet(o.entry(dbKey, ok), "fallback"); ojTruthy(h) {
		return ojMap(h)
	}
	return nil
}

func (o *objMaterials) constant(dbKey string, ok bool) any {
	c := ojGet(o.entry(dbKey, ok), "constant")
	if !ojTruthy(c) {
		return nil
	}
	return ojGet(c, "colour")
}

func (o *objMaterials) cutsWith(dbKey string, texturePath string) bool {
	p := ojStr(ojGet(o.entry(dbKey, true), "cutout_texture"))
	return p != "" && texturePath != "" && strings.EqualFold(p, texturePath)
}

// ---- GLB meshes

type primitive struct {
	uvOrder   []int
	uvs       map[int][]float64
	dataSlots map[int]bool
	bones     []float64
	weights   []float64
	hasSkin   bool
	extras    *omap
	matrix    [16]float64
	triangles [][3]int
	positions []float64
	normals   []float64 // nil: the primitive has none
}

func (p *primitive) subset() string { return ojStr(ojGet(p.extras, "subset")) }

func glbReadDoc(path string) (any, []byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	n := int(binary.LittleEndian.Uint32(data[12:]))
	doc, err := ojParse(data[20 : 20+n])
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return doc, data[20+n+8:], nil
}

var objNormDiv = map[int]float64{5120: 127, 5121: 255, 5122: 32767, 5123: 65535}

// glbValues is accessor_values: every component widened to float64 (normalised integers divided, floored at -1).
func glbValues(doc any, bin []byte, index int) []float64 {
	acc := ojList(ojGet(doc, "accessors"))[index]
	view := ojList(ojGet(doc, "bufferViews"))[ojInt(ojGet(acc, "bufferView"))]
	size := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[ojStr(ojGet(acc, "type"))]
	ct := ojInt(ojGet(acc, "componentType"))
	width := map[int]int{5120: 1, 5121: 1, 5122: 2, 5123: 2, 5125: 4, 5126: 4}[ct]
	count := ojInt(ojGet(acc, "count"))
	start := 0
	if v := ojGet(view, "byteOffset"); v != nil {
		start += ojInt(v)
	}
	if v := ojGet(acc, "byteOffset"); v != nil {
		start += ojInt(v)
	}
	stride := width * size
	if v := ojGet(view, "byteStride"); v != nil {
		stride = ojInt(v)
	}
	out := make([]float64, 0, count*size)
	for i := 0; i < count; i++ {
		off := start + i*stride
		for j := 0; j < size; j++ {
			q := off + j*width
			var v float64
			switch ct {
			case 5120:
				v = float64(int8(bin[q]))
			case 5121:
				v = float64(bin[q])
			case 5122:
				v = float64(int16(binary.LittleEndian.Uint16(bin[q:])))
			case 5123:
				v = float64(binary.LittleEndian.Uint16(bin[q:]))
			case 5125:
				v = float64(binary.LittleEndian.Uint32(bin[q:]))
			case 5126:
				v = float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[q:])))
			default:
				objPanic("unsupported component type %d", ct)
			}
			out = append(out, v)
		}
	}
	if b, _ := ojGet(acc, "normalized").(bool); b {
		d := objNormDiv[ct]
		for i, v := range out {
			out[i] = math.Max(v/d, -1.0)
		}
	}
	return out
}

func objMatrix(v any) [16]float64 {
	if v == nil {
		return objIdentity
	}
	var m [16]float64
	for i, x := range ojList(v) {
		m[i] = pyF(x)
	}
	return m
}

// loadMesh is load_mesh: LOD0 primitives without ZOnly subsets.
func loadMesh(path string, colourSlot bool) (prims []*primitive, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: %v", path, r)
		}
	}()
	doc, bin, err := glbReadDoc(path)
	if err != nil {
		return nil, err
	}
	nodes := ojList(ojGet(doc, "nodes"))
	roots := map[string]any{}
	for _, i := range ojList(ojGet(ojList(ojGet(doc, "scenes"))[0], "nodes")) {
		n := nodes[ojInt(i)]
		roots[ojStr(ojGet(n, "name"))] = n
	}
	lod0, ok := roots["lod0"]
	if !ok {
		objPanic("KeyError: lod0")
	}
	var list []any
	for _, i := range ojList(ojGet(lod0, "children")) {
		list = append(list, nodes[ojInt(i)])
	}
	if len(list) == 0 {
		list = []any{lod0}
	}
	meshes := ojList(ojGet(doc, "meshes"))
	for _, node := range list {
		if !ojHas(node, "mesh") {
			continue
		}
		matrix := objMatrix(ojGet(node, "matrix"))
		for _, pr := range ojList(ojGet(meshes[ojInt(ojGet(node, "mesh"))], "primitives")) {
			extras := ojMap(ojGet(pr, "extras"))
			if extras == nil {
				extras = newOmap()
			}
			if strings.Contains(strings.ToLower(ojStr(ojGet(extras, "subset"))), "zonly") {
				continue
			}
			attrs := ojMap(ojGet(pr, "attributes"))
			idx := glbValues(doc, bin, ojInt(ojGet(pr, "indices")))
			var tris [][3]int
			for i := 0; i+2 < len(idx); i += 3 {
				a, b, c := int(idx[i]), int(idx[i+1]), int(idx[i+2])
				if a != b && b != c && a != c {
					tris = append(tris, [3]int{a, b, c})
				}
			}
			p := &primitive{uvs: map[int][]float64{}, dataSlots: map[int]bool{}, extras: extras, matrix: matrix, triangles: tris}
			amap := ojMap(ojGet(extras, "attribute_map"))
			if amap != nil {
				for pass := 0; pass < 2; pass++ {
					for i, name := range amap.keys {
						isTex := strings.HasPrefix(name, "TEXCOORD_")
						if (pass == 0) != isTex {
							continue
						}
						info := amap.vals[i]
						off := ojGet(info, "offset")
						if (isTex || strings.HasPrefix(name, "_UV1D_")) && off != nil && attrs.has(name) {
							o := ojInt(off)
							if _, set := p.uvs[o]; !set {
								ai, _ := attrs.get(name)
								p.uvs[o] = glbValues(doc, bin, ojInt(ai))
								p.uvOrder = append(p.uvOrder, o)
							}
						}
					}
				}
			}
			if colourSlot && attrs.has("_COLOR_RAW") {
				off := ojInt(ojGet(ojGet(amap, "_COLOR_RAW"), "offset"))
				ai, _ := attrs.get("_COLOR_RAW")
				raw := glbValues(doc, bin, ojInt(ai))
				var v []float64
				for s := 0; s < len(raw); s += 4 {
					v = append(v, raw[s:min(s+2, len(raw))]...)
				}
				if _, set := p.uvs[off]; !set {
					p.uvOrder = append(p.uvOrder, off)
				}
				p.uvs[off] = v
				p.dataSlots[off] = true
			}
			if attrs.has("_BONE_INDEX_0") {
				bi, _ := attrs.get("_BONE_INDEX_0")
				bw, ok := attrs.get("_BONE_WEIGHT_0")
				if !ok {
					objPanic("KeyError: _BONE_WEIGHT_0")
				}
				p.bones, p.weights, p.hasSkin = glbValues(doc, bin, ojInt(bi)), glbValues(doc, bin, ojInt(bw)), true
			}
			pi, _ := attrs.get("POSITION")
			p.positions = glbValues(doc, bin, ojInt(pi))
			if attrs.has("NORMAL") {
				ni, _ := attrs.get("NORMAL")
				p.normals = glbValues(doc, bin, ojInt(ni))
			}
			prims = append(prims, p)
		}
	}
	return prims, nil
}

func objInitial(p *primitive, blueprint string, composite bool) bool {
	if !composite {
		return true
	}
	var v any = true
	if ojHas(p.extras, "initial_state") {
		v = ojGet(p.extras, "initial_state")
	}
	if m := ojMap(ojGet(p.extras, "initial_state_by_blueprint")); m != nil && m.has(blueprint) {
		v, _ = m.get(blueprint)
	}
	b, isBool := v.(bool)
	return !(isBool && !b)
}

// ---- geometry helpers (all doubles)

func objTransform(x, y, z float64, m *[16]float64) [3]float64 {
	return [3]float64{
		float64(float64(float64(x*m[0])+float64(y*m[4]))+float64(z*m[8])) + m[12],
		float64(float64(float64(x*m[1])+float64(y*m[5]))+float64(z*m[9])) + m[13],
		float64(float64(float64(x*m[2])+float64(y*m[6]))+float64(z*m[10])) + m[14],
	}
}

func objFaceNormal(a, b, c [3]float64) [3]float64 {
	ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
	return [3]float64{
		float64(uy*vz) - float64(uz*vy),
		float64(uz*vx) - float64(ux*vz),
		float64(ux*vy) - float64(uy*vx),
	}
}

// pySum is Python 3.12+'s sum() over floats: Neumaier compensated summation (the reference world was built with it).
func pySum(xs ...float64) float64 {
	f, c := 0.0, 0.0
	for _, x := range xs {
		t := f + x
		if math.Abs(f) >= math.Abs(x) {
			c += float64(f-t) + x
		} else {
			c += float64(x-t) + f
		}
		f = t
	}
	if c != 0 && !math.IsInf(c, 0) && !math.IsNaN(c) {
		f += c
	}
	return f
}

func objLen3(v [3]float64) float64 {
	return math.Sqrt(pySum(float64(v[0]*v[0]), float64(v[1]*v[1]), float64(v[2]*v[2])))
}

func objToInt8(v [3]float64) [3]int8 {
	l := objLen3(v)
	if l == 0 {
		return [3]int8{0, 127, 0}
	}
	var out [3]int8
	for i := range v {
		out[i] = int8(math.RoundToEven(float64(v[i]/l) * 127))
	}
	return out
}

// f64ToHalf is struct.pack('<e', x): round to nearest even straight from the double.
func f64ToHalf(f float64) uint16 {
	bits := math.Float64bits(f)
	sign := uint16(bits>>48) & 0x8000
	exp := int(bits>>52) & 0x7ff
	mant := bits & (1<<52 - 1)
	if exp == 0x7ff {
		if mant != 0 {
			return sign | 0x7e00
		}
		return sign | 0x7c00
	}
	if exp == 0 {
		return sign
	}
	e := exp - 1023
	full := mant | 1<<52
	var shift uint
	if e >= -14 {
		shift = 42
	} else {
		s := 28 - e
		if s > 63 {
			return sign
		}
		shift = uint(s)
	}
	m := full >> shift
	rem := full & (1<<shift - 1)
	half := uint64(1) << (shift - 1)
	if rem > half || (rem == half && m&1 == 1) {
		m++
	}
	if e >= -14 {
		// m holds the 11-bit significand (1.xxxxxxxxxx)
		if m == 1<<11 {
			m >>= 1
			e++
		}
		if e > 15 {
			objPanic("OverflowError: float too large to pack with e format")
		}
		return sign | uint16(e+15)<<10 | uint16(m&0x3ff)
	}
	return sign | uint16(m)
}

// ---- batches

type subsetRec struct {
	name    string
	shader  any
	first   int
	count   int
	key     string
	slot    any
	offsets map[int]bool
	hasPlan bool
	mapTex  any
	aoTex   any
	tint    any
	colour  any
}

type batch struct {
	uv0, uv1  []float32
	glassUV   bool // glass batch: uv0 only (the window shader samples Msk_Glas and Dt_Dirt_002 there), no uv1 / slots
	positions []float32
	normals   []int8
	indices   []uint32
	subsets   []*subsetRec
	slots     map[int][]uint16
}

func newBatch() *batch { return &batch{slots: map[int][]uint16{}} }

func (b *batch) vertexCount() int { return len(b.positions) / 3 }

func (b *batch) finishUVs() {
	if len(b.uv0) > 0 {
		missing := b.vertexCount()*2 - len(b.uv0)
		for i := 0; i < missing; i++ {
			b.uv0 = append(b.uv0, 0)
			b.uv1 = append(b.uv1, 0)
		}
	}
	for off, v := range b.slots {
		for n := b.vertexCount()*2 - len(v); n > 0; n-- {
			v = append(v, 0)
		}
		b.slots[off] = v
	}
}

type plan struct {
	mapSlot  *int
	mapScale float64
	aoSlot   *int
	tint     any
	slots    []int
	mapTex   any
	aoTex    any
	colour   any
}

func (b *batch) add(p *primitive, pl *plan) {
	base := b.vertexCount()
	remap := map[int]int{}
	var order []int
	m := p.matrix
	rot := m
	rot[12], rot[13], rot[14], rot[15] = 0, 0, 0, 1
	var world, stored [][3]float64
	first := len(b.indices)
	for _, t := range p.triangles {
		for _, v := range t {
			if _, ok := remap[v]; !ok {
				remap[v] = base + len(remap)
				order = append(order, v)
				world = append(world, objTransform(p.positions[v*3], p.positions[v*3+1], p.positions[v*3+2], &m))
				if p.normals != nil {
					stored = append(stored, objTransform(p.normals[v*3], p.normals[v*3+1], p.normals[v*3+2], &rot))
				}
			}
		}
		for _, v := range t {
			b.indices = append(b.indices, uint32(remap[v]))
		}
	}
	if p.normals == nil {
		acc := make([][3]float64, len(world))
		for _, t := range p.triangles {
			var pts [3]int
			for i, v := range t {
				pts[i] = remap[v] - base
			}
			face := objFaceNormal(world[pts[0]], world[pts[1]], world[pts[2]])
			for _, q := range pts {
				for ax := 0; ax < 3; ax++ {
					acc[q][ax] += face[ax]
				}
			}
		}
		stored = acc
	}
	for _, w := range world {
		b.positions = append(b.positions, float32(w[0]), float32(w[1]), float32(w[2]))
	}
	for _, n := range stored {
		i8 := objToInt8(n)
		b.normals = append(b.normals, i8[0], i8[1], i8[2])
	}
	s := &subsetRec{shader: ojGet(p.extras, "shader"), first: first, count: len(b.indices) - first, key: p.subset(), slot: ojGet(p.extras, "subset_index"), offsets: map[int]bool{}}
	name := p.subset()
	s.name = name[strings.LastIndex(name, "|")+1:]
	for o := range p.uvs {
		s.offsets[o] = true
	}
	if pl != nil {
		b.addUVs(p, order, pl, s)
	} else if b.glassUV {
		b.addGlassUV(p, order)
	}
	b.subsets = append(b.subsets, s)
}

func objMetresPerRepeat(p *primitive, uv []float64) float64 {
	surface, covered := 0.0, 0.0
	for _, t := range p.triangles {
		a, b, c := t[0], t[1], t[2]
		pt := func(i int) [3]float64 { return [3]float64{p.positions[i*3], p.positions[i*3+1], p.positions[i*3+2]} }
		n := objFaceNormal(pt(a), pt(b), pt(c))
		surface += objLen3(n) / 2
		covered += math.Abs(float64(float64((uv[b*2]-uv[a*2])*(uv[c*2+1]-uv[a*2+1]))-float64((uv[c*2]-uv[a*2])*(uv[b*2+1]-uv[a*2+1])))) / 2
	}
	if covered == 0 {
		return math.Inf(1)
	}
	return math.Sqrt(surface / covered)
}

// objUVSlots is uv_slots: (tiling offset, baked unwrap offset), each with an ok flag (None).
func objUVSlots(p *primitive, used []int) (detail int, dok bool, unwrap int, uok bool) {
	var offs []int
	for _, o := range p.uvOrder {
		if !p.dataSlots[o] {
			offs = append(offs, o)
		}
	}
	if len(offs) == 0 {
		return 0, false, 0, false
	}
	in := func(o int) bool {
		for _, x := range offs {
			if x == o {
				return true
			}
		}
		return false
	}
	smallest := func(xs []int) int {
		m := xs[0]
		for _, x := range xs {
			m = min(m, x)
		}
		return m
	}
	detail = smallest(offs)
	if f := ojGet(ojGet(ojGet(p.extras, "attribute_map"), "TANGENT"), "follows_uv_offset"); f != nil {
		if fi, ok := f.(int); ok && in(fi) {
			detail = fi
		}
	}
	if len(offs) > 1 && objMetresPerRepeat(p, p.uvs[detail]) > objMaxMetres {
		best, bestSize, found := 0, 0.0, false
		for _, o := range offs {
			size := objMetresPerRepeat(p, p.uvs[o])
			if objMinMetres <= size && size <= objMaxMetres && (!found || size < bestSize) {
				best, bestSize, found = o, size, true
			}
		}
		if found {
			detail = best
		}
	}
	sorted := append([]int(nil), offs...)
	sort.Ints(sorted)
	for _, o := range sorted {
		values := p.uvs[o]
		if o == detail {
			continue
		}
		all := true
		for _, v := range used {
			for ax := 0; ax < 2; ax++ {
				x := values[v*2+ax]
				if !(-objUnwrapMargin <= x && x <= 1+objUnwrapMargin) {
					all = false
				}
			}
		}
		if all {
			return detail, true, o, true
		}
	}
	if len(offs) == 1 {
		return detail, true, detail, true
	}
	return detail, true, 0, false
}

// addGlassUV: uv0 of a glass primitive (the first non-data uv set; a mesh without one gets the middle of the texture, mask 0 inside).
func (b *batch) addGlassUV(p *primitive, order []int) {
	var uv []float64
	for _, o := range p.uvOrder {
		if !p.dataSlots[o] {
			uv = p.uvs[o]
			break
		}
	}
	for _, v := range order {
		if len(uv) > 0 {
			b.uv0 = append(b.uv0, float32(uv[v*2]), float32(uv[v*2+1]))
		} else {
			b.uv0 = append(b.uv0, 0.5, 0.5)
		}
	}
}

func (b *batch) addUVs(p *primitive, order []int, pl *plan, s *subsetRec) {
	missing := b.vertexCount()*2 - len(order)*2 - len(b.uv0)
	for i := 0; i < missing; i++ {
		b.uv0 = append(b.uv0, 0)
		b.uv1 = append(b.uv1, 0)
	}
	detailOff, dok, unwrapOff, uok := objUVSlots(p, order)
	scale := 1.0
	if pl.mapSlot != nil {
		if _, ok := p.uvs[*pl.mapSlot]; ok {
			detailOff, dok, scale = *pl.mapSlot, true, pl.mapScale
		}
	}
	aoTex := pl.aoTex
	if pl.aoSlot != nil {
		if _, ok := p.uvs[*pl.aoSlot]; ok {
			unwrapOff, uok = *pl.aoSlot, true
		} else {
			aoTex = nil
		}
	}
	var detail, unwrap []float64
	if dok {
		detail = p.uvs[detailOff]
	}
	if uok {
		unwrap = p.uvs[unwrapOff]
	}
	for _, v := range order {
		if len(detail) > 0 {
			b.uv0 = append(b.uv0, float32(float64(detail[v*2]*scale)), float32(float64(detail[v*2+1]*scale)))
		} else {
			b.uv0 = append(b.uv0, 0, 0)
		}
		if len(unwrap) > 0 {
			b.uv1 = append(b.uv1, float32(unwrap[v*2]), float32(unwrap[v*2+1]))
		} else {
			b.uv1 = append(b.uv1, 0, 0)
		}
	}
	s.hasPlan = true
	if len(detail) > 0 {
		s.mapTex = pl.mapTex
	}
	if len(unwrap) > 0 {
		s.aoTex = aoTex
	}
	if ojTruthy(pl.tint) && s.mapTex != nil {
		s.tint = pl.tint
	}
	if ojTruthy(pl.colour) && s.mapTex == nil {
		s.colour = pl.colour
	}
	for _, off := range pl.slots {
		values := b.slots[off]
		for n := b.vertexCount()*2 - len(order)*2 - len(values); n > 0; n-- {
			values = append(values, 0)
		}
		source, ok := p.uvs[off]
		if !ok {
			for i := 0; i < len(order)*2; i++ {
				values = append(values, 0)
			}
		} else {
			for _, v := range order {
				values = append(values, f64ToHalf(source[v*2]), f64ToHalf(source[v*2+1]))
			}
		}
		b.slots[off] = values
	}
}

// ---- materials.json lookups

func objLookupSubset(meshEntry *omap, subset string, slot any) *omap {
	subsets := ojMap(ojGet(meshEntry, "subsets"))
	if subsets == nil {
		return nil
	}
	e, _ := subsets.get(subset)
	if ojTruthy(e) {
		return ojMap(e)
	}
	e, _ = subsets.get(subset + "#" + pyStr(slot))
	return ojMap(e)
}

func objSetIndex(meshEntry *omap, setRef string) any {
	if setRef == "" {
		return 0
	}
	for _, row := range ojList(ojGet(meshEntry, "shader_sets")) {
		if strings.EqualFold(ojStr(ojGet(row, "id")), setRef) {
			return ojGet(row, "index")
		}
	}
	return nil
}

type resPair struct {
	db, placed       string
	hasDB, hasPlaced bool
}

func objStrOpt(v any) (string, bool) { s, ok := v.(string); return s, ok }

// objResolve is resolve(): the pair, and why not ("" when resolved).
func objResolve(meshEntry *omap, subset string, slot any, setNumber int) (resPair, string) {
	e := objLookupSubset(meshEntry, subset, slot)
	if e == nil {
		return resPair{}, "no subset entry"
	}
	src := e
	for _, v := range ojList(ojGet(e, "variants")) {
		if iv, ok := ojGet(v, "set_index").(int); ok && iv == setNumber {
			src = ojMap(v)
			break
		}
	}
	var r resPair
	r.db, r.hasDB = objStrOpt(ojGet(src, "db_key"))
	r.placed, r.hasPlaced = objStrOpt(ojGet(src, "shader"))
	return r, ""
}

func objResolvedKey(rs []resPair) string {
	var sb strings.Builder
	for _, r := range rs {
		if r.hasDB {
			sb.WriteString("S" + r.db)
		} else {
			sb.WriteString("N")
		}
		sb.WriteByte(0)
		if r.hasPlaced {
			sb.WriteString("S" + r.placed)
		} else {
			sb.WriteString("N")
		}
		sb.WriteByte(1)
	}
	return sb.String()
}

// ---- the build context

type objBuild struct {
	export    string
	level     map[string]any
	placement []any // level placements (decodePy maps)
	materials *omap // materials.json "meshes"
	shaders   *omap // materials.json "shaders"
	lib       *texLib
	obj       *objMaterials
	glassSubsets []*omap // glass subsets with uv0: they get the texture numbers of Msk_Glas / Dt_Dirt_002
	dbKeys    []string
	dbIndex   map[string]int
	out       string
	dbxFiles  map[string]string
	dbxCache  map[string]*dbxTreeDoc
}

// planSubset is plan_subset.
func (ob *objBuild) planSubset(si *omap, category string) *plan {
	if !ojTruthy(si) {
		return nil
	}
	lib := ob.lib
	colour, hasColour, occlusion, hasOcc := ob.choosePaths(si)
	pl := &plan{mapScale: 1.0}
	dbKey, dbOK := objStrOpt(ojGet(si, "db_key"))
	var hints *omap
	if category != "vegetation" {
		hints = ob.obj.hints(dbKey, dbOK)
	}
	keys := []any{ojGet(si, "db_key")}
	for _, v := range ojList(ojGet(si, "variants")) {
		keys = append(keys, ojGet(v, "db_key"))
	}
	var slots map[int]bool
	if category == "objects" {
		slots = ob.obj.slotsFor(keys, false)
	} else if category == "backdrop" {
		slots = ob.obj.slotsFor(keys, true)
	}
	for s := range slots {
		pl.slots = append(pl.slots, s)
	}
	sort.Ints(pl.slots)
	var candidates []*omap
	for _, c := range ojList(ojGet(hints, "colours")) {
		t := ojStr(ojGet(c, "texture"))
		if lib.has(t) && lib.loadable(t) {
			candidates = append(candidates, ojMap(c))
		}
	}
	if len(candidates) > 0 {
		var original *omap
		for _, c := range candidates {
			if hasColour && strings.EqualFold(ojStr(ojGet(c, "texture")), colour) {
				original = c
				break
			}
		}
		better := candidates[0]
		if original != nil && pyF(ojGet(original, "sensitivity")) >= objKeepOriginal*pyF(ojGet(candidates[0], "sensitivity")) {
			better = original
		}
		colour, hasColour = ojStr(ojGet(better, "texture")), true
		if s := ojGet(better, "slot"); s != nil {
			v := ojInt(s)
			pl.mapSlot = &v
		}
		pl.mapScale = pyF(ojGet(better, "scale"))
		pl.tint = ojGet(better, "tint")
	}
	if ao := ojMap(ojGet(hints, "ao")); ao != nil && ojTruthy(ao) {
		at := ojStr(ojGet(ao, "texture"))
		if at != "" && ojGet(ao, "slot") != nil && lib.has(at) && lib.loadable(at) {
			if ojStr(ojGet(ao, "channel")) == "x" {
				occlusion, hasOcc = at, true
				v := ojInt(ojGet(ao, "slot"))
				pl.aoSlot = &v
			} else {
				occlusion, hasOcc = "", false
			}
		}
	}
	var constant any
	if category == "objects" && !hasColour {
		constant = ob.obj.constant(dbKey, dbOK)
	}
	if !hasColour && !hasOcc && len(pl.slots) == 0 && !ojTruthy(constant) {
		return nil
	}
	pl.mapTex = lib.useOpt(colour, hasColour)
	pl.aoTex = lib.useOpt(occlusion, hasOcc)
	pl.colour = constant
	return pl
}

// choosePaths is choose_paths: (colour, occlusion) texture paths by name roles.
func (ob *objBuild) choosePaths(si *omap) (colour string, hasColour bool, occlusion string, hasOcc bool) {
	var paths []string
	seen := map[string]bool{}
	if tx := ojMap(ojGet(si, "textures")); tx != nil {
		for _, v := range tx.vals {
			p := ojStr(v)
			if seen[p] {
				continue
			}
			seen[p] = true
			if ob.lib.loadable(p) {
				paths = append(paths, p)
			}
		}
	}
	base := func(p string) string { return p[strings.LastIndex(p, "/")+1:] }
	var plain, detail, grime []string
	for _, p := range paths {
		n := base(p)
		if objNotColour.MatchString(n) {
			continue
		}
		dt := strings.HasPrefix(strings.ToLower(n), "dt_")
		switch {
		case !dt:
			plain = append(plain, p)
		case !objGrime.MatchString(n):
			detail = append(detail, p)
		}
		if objGrime.MatchString(n) {
			grime = append(grime, p)
		}
	}
	switch {
	case len(plain) > 0:
		colour, hasColour = plain[0], true
	case len(detail) > 0:
		colour, hasColour = detail[0], true
	case len(grime) > 0:
		colour, hasColour = grime[0], true
	}
	for _, p := range paths {
		if objOcclusion.MatchString(base(p)) {
			occlusion, hasOcc = p, true
			break
		}
	}
	return
}

// addToBatches is add_to_batches.
func (ob *objBuild) addToBatches(p *primitive, solid, glass *batch, meshEntry *omap, category string) {
	isGlass := objGlass.MatchString(p.subset())
	var pl *plan
	if !isGlass {
		si := objLookupSubset(meshEntry, p.subset(), ojGet(p.extras, "subset_index"))
		pl = ob.planSubset(si, category)
	}
	if isGlass {
		glass.add(p, pl)
	} else {
		solid.add(p, pl)
	}
}

// subsetEntries is subset_entries.
func (ob *objBuild) subsetEntries(b *batch, resolved []resPair, isGlass bool, category string) []any {
	out := make([]any, 0, len(b.subsets))
	for i, s := range b.subsets {
		e := om("name", s.name, "shader", s.shader, "first", s.first, "count", s.count, "key", s.key)
		if isGlass && len(b.uv0) > 0 {
			ob.glassSubsets = append(ob.glassSubsets, e) // "mask" / "dirt" are set once the other textures are listed (see below)
		}
		if s.hasPlan {
			e.set("map", s.mapTex)
			e.set("ao", s.aoTex)
			if s.tint != nil {
				e.set("tint", s.tint)
			}
			if s.colour != nil {
				e.set("colour", s.colour)
			}
		}
		if !isGlass {
			r := resolved[i]
			if r.hasPlaced {
				e.set("placed", r.placed)
			} else {
				e.set("placed", nil)
			}
			if r.hasDB && r.db != "" {
				if _, ok := ob.dbIndex[r.db]; !ok {
					ob.dbIndex[r.db] = len(ob.dbKeys)
					ob.dbKeys = append(ob.dbKeys, r.db)
				}
				e.set("db", ob.dbIndex[r.db])
				_, materialID := ob.obj.check(r.db, s.offsets, category)
				mp, _ := e.get("map")
				if materialID != "" {
					e.set("mat", ob.obj.indexOf(materialID, ojStr(ojGet(ob.obj.entry(r.db, true), "class"))))
				} else if mi, ok := mp.(int); ok && category == "objects" && ob.lib.listed[mi] != nil &&
					ojStr(ojGet(ob.lib.listed[mi], "format")) == "DXT5" && ob.obj.cutsWith(r.db, ojStr(ojGet(ob.lib.listed[mi], "path"))) {
					e.set("cut", true)
				}
			}
		}
		out = append(out, e)
	}
	return out
}

// ---- world.bin writer

type binWriter struct {
	f   *os.File
	w   *bufio.Writer
	off int64
}

func newBinWriter(path string) (*binWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &binWriter{f: f, w: bufio.NewWriterSize(f, 1<<20)}, nil
}

func (w *binWriter) write(b []byte) int {
	off := w.off
	w.w.Write(b)
	w.off += int64(len(b))
	if pad := int((4 - w.off%4) % 4); pad != 0 {
		w.w.Write(make([]byte, pad))
		w.off += int64(pad)
	}
	return int(off)
}

func (w *binWriter) close() error {
	if err := w.w.Flush(); err != nil {
		w.f.Close()
		return err
	}
	return w.f.Close()
}

func bytesF32(v []float32) []byte {
	b := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(x))
	}
	return b
}

func bytesF32From64(v []float64) []byte {
	b := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(float32(x)))
	}
	return b
}

func bytesU16(v []uint16) []byte {
	b := make([]byte, len(v)*2)
	for i, x := range v {
		binary.LittleEndian.PutUint16(b[i*2:], x)
	}
	return b
}

func bytesU32(v []uint32) []byte {
	b := make([]byte, len(v)*4)
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[i*4:], x)
	}
	return b
}

func bytesI8(v []int8) []byte {
	b := make([]byte, len(v))
	for i, x := range v {
		b[i] = byte(x)
	}
	return b
}

// geomFields is write_geometry: the batch fields that locate the arrays (writes them in the order of the Python).
func geomFields(b *batch, w *binWriter) []any {
	var kv []any
	var extra []any
	if len(b.uv0) > 0 {
		extra = append(extra, "uv0_offset", w.write(bytesF32(b.uv0)))
		if !b.glassUV {
			extra = append(extra, "uv1_offset", w.write(bytesF32(b.uv1)))
		}
	}
	if len(b.slots) > 0 {
		var offs []int
		for o := range b.slots {
			offs = append(offs, o)
		}
		sort.Ints(offs)
		sl := newOmap()
		for _, o := range offs {
			sl.set(strconv.Itoa(o), w.write(bytesU16(b.slots[o])))
		}
		extra = append(extra, "slots", sl)
	}
	kv = append(kv, "vertices", b.vertexCount(), "indices", len(b.indices))
	kv = append(kv, extra...)
	kv = append(kv, "positions_offset", w.write(bytesF32(b.positions)), "normals_offset", w.write(bytesI8(b.normals)), "indices_offset", w.write(bytesU32(b.indices)))
	return kv
}

func objAppendFields(o *omap, kv []any) {
	for i := 0; i+1 < len(kv); i += 2 {
		o.set(kv[i].(string), kv[i+1])
	}
}

func objInstanceMatrix(p map[string]any) []float64 {
	m := make([]float64, 16)
	for i, v := range wlList(p["matrix"]) {
		m[i] = pyF(v)
	}
	return []float64{m[0], m[1], m[2], 0.0, m[4], m[5], m[6], 0.0, m[8], m[9], m[10], 0.0, m[12], m[13], m[14], 1.0}
}

func objIntList(v []int) []any {
	out := make([]any, len(v))
	for i, x := range v {
		out[i] = x
	}
	return out
}

// ---- the tool

type objGeom struct{ solid, glass *batch }

type objInst struct {
	stem, blueprint string
	glass           bool
	resolved        []resPair
	numbers         []int
}

type objPart struct {
	stem, blueprint string
	glass           bool
	resolved        []resPair
	numbers         []int
	drawn           []int // nil: all subsets
}

func (c *worldCtx) objectsExport() (string, error) {
	exp, err := c.ensureExport(false)
	if err != nil {
		return "", err
	}
	if !c.haveObjects {
		for _, s := range []struct {
			name string
			run  func() error
		}{
			{"textures", func() error { return runTextures(c.game, c.mapName, exp) }},
			{"materials", func() error { return runMaterials(c.game, c.mapName, exp) }},
			{"meshes", func() error { return runMeshes(c.game, c.mapName, exp) }},
			{"anim", func() error { return runAnim(c.game, c.mapName, exp) }},
		} {
			if err := s.run(); err != nil {
				return "", fmt.Errorf("export %s: %w", s.name, err)
			}
		}
		c.haveObjects = true
	}
	return exp, nil
}

// objReorderTextures puts the keys of a "textures" object in the order the Python export wrote them (materials.go: materialTextureOrder).
func objReorderTextures(tx *omap, order []string) *omap {
	out := newOmap()
	for _, k := range order {
		if v, ok := tx.get(k); ok && !out.has(k) {
			out.set(k, v)
		}
	}
	for i, k := range tx.keys {
		if !out.has(k) {
			out.set(k, tx.vals[i])
		}
	}
	return out
}

func objFixTextureOrder(materials, shaders *omap) {
	if len(materialTextureOrder) == 0 {
		return
	}
	fix := func(e *omap) {
		if e == nil {
			return
		}
		db, ok := e.get("db_key")
		if ds, isStr := db.(string); ok && isStr {
			if order, has := materialTextureOrder[ds]; has {
				if tx := ojMap(ojGet(e, "textures")); tx != nil {
					e.set("textures", objReorderTextures(tx, order))
				}
			}
		}
	}
	for _, me := range materials.vals {
		subsets := ojMap(ojGet(me, "subsets"))
		if subsets == nil {
			continue
		}
		for _, se := range subsets.vals {
			fix(ojMap(se))
			for _, v := range ojList(ojGet(se, "variants")) {
				fix(ojMap(v))
			}
		}
	}
	for i, name := range shaders.keys {
		if order, ok := materialTextureOrder[name]; ok {
			if tx := ojMap(ojGet(shaders.vals[i], "textures")); tx != nil {
				ojMap(shaders.vals[i]).set("textures", objReorderTextures(tx, order))
			}
		}
	}
}

func worldObjects(c *worldCtx) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
			if os.Getenv("BC2_DEBUG") != "" {
				err = fmt.Errorf("%v: %s", r, debug.Stack())
			}
		}
	}()
	exp, err := c.objectsExport()
	if err != nil {
		return err
	}
	levelDoc, err := readPyJSON(filepath.Join(exp, "level.json"))
	if err != nil {
		return err
	}
	level := asMap(levelDoc)
	placements := wlList(level["placements"])
	levelName := asStr(level["level"])

	// the set refs of the placements (placement_sets.py), only the ref is used here
	setRefs := make([]string, len(placements))
	{
		st, _, err := c.exportStore()
		if err != nil {
			return err
		}
		rows, err := st.loadPlacements(levelName)
		if err != nil {
			return err
		}
		if len(rows) != len(placements) {
			return fmt.Errorf("%d placement rows, %d placements in level.json", len(rows), len(placements))
		}
		for i, r := range rows {
			setRefs[i] = r.setRef
		}
	}

	mb, err := os.ReadFile(filepath.Join(exp, "materials.json"))
	if err != nil {
		return err
	}
	mdoc, err := ojParse(mb)
	if err != nil {
		return err
	}
	ob := &objBuild{export: exp, level: level, placement: placements, materials: ojMap(ojGet(mdoc, "meshes")), shaders: ojMap(ojGet(mdoc, "shaders")), dbIndex: map[string]int{}}
	objFixTextureOrder(ob.materials, ob.shaders)
	ib, err := os.ReadFile(filepath.Join(exp, "meshes", "index.json"))
	if err != nil {
		return err
	}
	idoc, err := ojParse(ib)
	if err != nil {
		return err
	}
	glbs := map[string]*omap{}
	stems := map[string]string{}
	for _, r := range ojList(ojGet(idoc, "meshes")) {
		k := strings.ToLower(ojStr(ojGet(r, "game_path")))
		glbs[k] = ojMap(r)
		stems[k] = filepath.Join(exp, filepath.FromSlash(ojStr(ojGet(r, "glb"))))
	}
	if err := os.MkdirAll(c.root, 0o755); err != nil {
		return err
	}
	if ob.lib, err = newTexLib(exp, filepath.Join(c.root, "textures")); err != nil {
		return err
	}
	var objmat []byte
	{
		// built in process from the scratch export (dbx, level.json, materials.json) and a shader dump of the game databases
		doc, err := t2ObjectsDoc(c.game, c.mapName, exp, filepath.Join(c.tmp, "t2dump"), 12, "")
		if err != nil {
			return fmt.Errorf("objmat: %w", err)
		}
		objmat = t2Escape(pyDump(doc, false))
	}
	if ob.obj, err = newObjMaterials(objmat, ob.lib); err != nil {
		return err
	}

	meshes := map[string][]*primitive{}
	geometry := map[string]*objGeom{}
	setNumbers := make([]int, len(placements))
	var instOrder []*objInst
	instIdx := map[string]*objInst{}
	for number, pv := range placements {
		p := asMap(pv)
		stem := strings.ToLower(asStr(p["mesh"]))
		blueprint := strings.ToLower(asStr(p["blueprint"]))
		category := asStr(p["category"])
		key := stem + "\x00" + blueprint
		meshEntry := ojMap(ojGetKey(ob.materials, stem))
		if _, ok := geometry[key]; !ok {
			if _, ok := meshes[stem]; !ok {
				path, ok := stems[stem]
				if !ok {
					return fmt.Errorf("placement %d: mesh %q is not in meshes/index.json", number, stem)
				}
				prims, err := loadMesh(path, false)
				if err != nil {
					return err
				}
				meshes[stem] = prims
			}
			composite := p["mesh_type"] == objCompositeMeshType
			solid, glass := newBatch(), newBatch()
			glass.glassUV = true
			for _, pr := range meshes[stem] {
				if len(pr.triangles) > 0 && objInitial(pr, blueprint, composite) {
					ob.addToBatches(pr, solid, glass, meshEntry, category)
				}
			}
			solid.finishUVs()
			geometry[key] = &objGeom{solid, glass}
		}
		setNumber := 0
		if ojTruthy(meshEntry) {
			switch v := objSetIndex(meshEntry, setRefs[number]).(type) {
			case int:
				setNumber = v
			}
		}
		setNumbers[number] = setNumber
		var resolved []resPair
		for _, s := range geometry[key].solid.subsets {
			r, _ := objResolve(meshEntry, s.key, s.slot, setNumber)
			resolved = append(resolved, r)
		}
		for gi, bt := range []*batch{geometry[key].solid, geometry[key].glass} {
			if len(bt.indices)/3 == 0 {
				continue
			}
			isGlass := gi == 1
			var rk []resPair
			if !isGlass {
				rk = resolved
			}
			ik := fmt.Sprintf("%s\x00%v\x00%s", key, isGlass, objResolvedKey(rk))
			in := instIdx[ik]
			if in == nil {
				in = &objInst{stem: stem, blueprint: blueprint, glass: isGlass, resolved: rk}
				instIdx[ik] = in
				instOrder = append(instOrder, in)
			}
			in.numbers = append(in.numbers, number)
		}
	}

	// batches, in the order of the Python: variants of one geometry are split per subset
	type gkey struct {
		stem, blueprint string
		glass           bool
	}
	var gOrder []gkey
	byGeom := map[gkey][]*objInst{}
	for _, in := range instOrder {
		k := gkey{in.stem, in.blueprint, in.glass}
		if _, ok := byGeom[k]; !ok {
			gOrder = append(gOrder, k)
		}
		byGeom[k] = append(byGeom[k], in)
	}
	var parts []*objPart
	for _, k := range gOrder {
		variants := byGeom[k]
		if len(variants) == 1 {
			v := variants[0]
			parts = append(parts, &objPart{k.stem, k.blueprint, k.glass, v.resolved, v.numbers, nil})
			continue
		}
		g := geometry[k.stem+"\x00"+k.blueprint]
		bt := g.solid
		if k.glass {
			bt = g.glass
		}
		count := len(bt.subsets)
		var varying, fixed []int
		for i := 0; i < count; i++ {
			distinct := map[string]bool{}
			for _, v := range variants {
				r := v.resolved[i]
				distinct[objResolvedKey([]resPair{r})] = true
			}
			if len(distinct) > 1 {
				varying = append(varying, i)
			} else {
				fixed = append(fixed, i)
			}
		}
		base := variants[0].resolved
		if len(fixed) > 0 {
			var all []int
			for _, v := range variants {
				all = append(all, v.numbers...)
			}
			sort.Ints(all)
			parts = append(parts, &objPart{k.stem, k.blueprint, k.glass, base, all, fixed})
		}
		type grp struct {
			combo   []resPair
			numbers []int
		}
		var gl []*grp
		gi := map[string]*grp{}
		for _, v := range variants {
			var combo []resPair
			for _, i := range varying {
				combo = append(combo, v.resolved[i])
			}
			ck := objResolvedKey(combo)
			g := gi[ck]
			if g == nil {
				g = &grp{combo: combo}
				gi[ck] = g
				gl = append(gl, g)
			}
			g.numbers = append(g.numbers, v.numbers...)
		}
		for _, g := range gl {
			merged := append([]resPair(nil), base...)
			for j, i := range varying {
				merged[i] = g.combo[j]
			}
			sort.Ints(g.numbers)
			parts = append(parts, &objPart{k.stem, k.blueprint, k.glass, merged, g.numbers, varying})
		}
	}

	w, err := newBinWriter(filepath.Join(c.root, "world.bin"))
	if err != nil {
		return err
	}
	var batches []any
	stored := map[gkey][]any{}
	for _, pt := range parts {
		g := geometry[pt.stem+"\x00"+pt.blueprint]
		bt := g.solid
		if pt.glass {
			bt = g.glass
		}
		matrices := make([]float64, 0, 16*len(pt.numbers))
		for _, n := range pt.numbers {
			matrices = append(matrices, objInstanceMatrix(asMap(placements[n]))...)
		}
		k := gkey{pt.stem, pt.blueprint, pt.glass}
		if _, ok := stored[k]; !ok {
			stored[k] = geomFields(bt, w)
		}
		category := asStr(asMap(placements[pt.numbers[0]])["category"])
		subsets := ob.subsetEntries(bt, pt.resolved, pt.glass, category)
		b := om("mesh", pt.stem, "glass", pt.glass, "category", category, "subsets", subsets, "instances", objIntList(pt.numbers))
		if pt.drawn != nil {
			b.set("draw", objIntList(pt.drawn))
		}
		objAppendFields(b, stored[k])
		b.set("matrices_offset", w.write(bytesF32From64(matrices)))
		batches = append(batches, b)
	}
	if err := w.close(); err != nil {
		return err
	}

	if err := ob.buildDestruction(c.root, levelName, level, meshes, glbs, geometry, setNumbers); err != nil {
		return err
	}

	// The two textures of the glass shader (Msk_Glas UNORM, .g = frame-edge dirt; Dt_Dirt_002 sRGB, .r = dirt, both at uv0) are listed after every
	// other texture (the destruction stage lists its own above), so no other texture number moves.
	if len(ob.glassSubsets) > 0 && ob.lib.has(objGlassMask) && ob.lib.has(objGlassDirt) {
		mask, dirt := ob.lib.use(objGlassMask), ob.lib.use(objGlassDirt)
		for _, e := range ob.glassSubsets {
			e.set("mask", mask)
			e.set("dirt", dirt)
		}
	}

	fields := []string{"label", "name", "asset", "guid", "blueprint", "mesh", "category", "triangles_lod0_initial"}
	var prow []any
	for _, pv := range placements {
		p := asMap(pv)
		r := newOmap()
		for _, f := range fields {
			r.set(f, p[f])
		}
		prow = append(prow, r)
	}
	var textures, materialsOut []any
	for _, t := range ob.lib.listed {
		textures = append(textures, t)
	}
	for _, m := range ob.obj.materialsOut {
		materialsOut = append(materialsOut, m)
	}
	dbk := make([]any, len(ob.dbKeys))
	for i, k := range ob.dbKeys {
		dbk[i] = k
	}
	meta := om("version", 3, "textures", textures, "prelude", ojGet(ob.obj.doc, "prelude"), "programs", ob.obj.programsOut,
		"materials", materialsOut, "db_keys", dbk, "batches", batches, "placements", prow)
	return os.WriteFile(filepath.Join(c.root, "world.json"), pyDump(meta, false), 0o644)
}

func ojGetKey(o *omap, k string) any {
	v, _ := o.get(k)
	return v
}

var _ = bytes.Equal

// matKeyIndex maps a material id to its stable game key: the FIRST entry of the T2 meta's keys (insertion order) whose material is that id,
// key = entry.db_key when present and not null, else the keys-map key. The own-material packs join on this key (scripts/objmat-own.mjs --pack).
func matKeyIndex(keys *omap) map[string]string {
	idx := map[string]string{}
	if keys == nil {
		return idx
	}
	for i, k := range keys.keys {
		m := ojStr(ojGet(keys.vals[i], "material"))
		if m == "" {
			continue
		}
		if _, ok := idx[m]; ok {
			continue
		}
		if d, ok := ojGet(keys.vals[i], "db_key").(string); ok {
			idx[m] = d
		} else {
			idx[m] = k
		}
	}
	return idx
}

func (o *objMaterials) matKey(id string) string {
	if k, ok := o.keyOf[id]; ok {
		return k
	}
	return id
}

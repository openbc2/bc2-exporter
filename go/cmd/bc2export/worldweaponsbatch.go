package main

// build_weapons.py with the parts of build_world.py it imports: GLB reading (load_mesh, accessor_values), Batch, TextureLibrary,
// choose_paths.

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"bc2export/internal/glb"
)

const (
	wMaxColourSaturation = 0.4
	wUnwrapMargin        = 0.01
	wMinMetres           = 0.2
	wMaxMetres           = 30.0
)

var (
	wNotColour  = regexp.MustCompile(`(?i)(^nm_|_nm$|_n$|^msk_|mask|_oc($|_|rgb)|oc_rgb|skyoc|testnoise|_atlas|atlas_|shadow)`)
	wGrime      = regexp.MustCompile(`(?i)^dt_(dirt|rust)`)
	wNotDiffuse = regexp.MustCompile(`(?i)^(oc(rgb)?_|envmap)`)
)

var wComponent = map[int]struct {
	size   int
	signed bool
	float  bool
	div    float64
}{5120: {1, true, false, 127}, 5121: {1, false, false, 255}, 5122: {2, true, false, 32767}, 5123: {2, false, false, 65535}, 5125: {4, false, false, 0}, 5126: {4, false, true, 0}}

var wCount = map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}

// wGLB is a parsed GLB: ordered JSON chunk plus the binary chunk.
type wGLB struct {
	doc any
	bin []byte
}

func wParseGLB(data []byte) (*wGLB, error) {
	jc, bin, err := glb.Chunks(data)
	if err != nil {
		return nil, err
	}
	doc, err := parseOrdered(jc)
	if err != nil {
		return nil, err
	}
	return &wGLB{doc, bin}, nil
}

// accessor is accessor_values: ints and floats widened to float64, normalized integers divided (clamped at -1).
func (g *wGLB) accessor(index int) []float64 {
	acc := oPath(g.doc, "accessors", index)
	view := oPath(g.doc, "bufferViews", oPath(acc, "bufferView"))
	width := wCount[oStr(oGet(acc, "type"))]
	ci := wComponent[oInt(oGet(acc, "componentType"))]
	if width == 0 || ci.size == 0 {
		panic(fmt.Sprintf("accessor %d: unsupported", index))
	}
	start := 0
	if v := oGet(view, "byteOffset"); v != nil {
		start += oInt(v)
	}
	if v := oGet(acc, "byteOffset"); v != nil {
		start += oInt(v)
	}
	stride := width * ci.size
	if v := oGet(view, "byteStride"); v != nil {
		stride = oInt(v)
	}
	normalized := oGet(acc, "normalized") == true
	count := oInt(oGet(acc, "count"))
	out := make([]float64, 0, count*width)
	for i := 0; i < count; i++ {
		for k := 0; k < width; k++ {
			p := start + i*stride + k*ci.size
			var v float64
			switch {
			case ci.float:
				v = float64(math.Float32frombits(binary.LittleEndian.Uint32(g.bin[p:])))
			case ci.size == 1 && ci.signed:
				v = float64(int8(g.bin[p]))
			case ci.size == 1:
				v = float64(g.bin[p])
			case ci.size == 2 && ci.signed:
				v = float64(int16(binary.LittleEndian.Uint16(g.bin[p:])))
			case ci.size == 2:
				v = float64(binary.LittleEndian.Uint16(g.bin[p:]))
			default:
				v = float64(binary.LittleEndian.Uint32(g.bin[p:]))
			}
			if normalized {
				v = math.Max(v/ci.div, -1.0)
			}
			out = append(out, v)
		}
	}
	return out
}

// wPrim is one load_mesh primitive (LOD0, no ZOnly subset); bones are the skeleton bone numbers of the per-vertex slots.
type wPrim struct {
	uvs       map[int][]float64
	uvOrder   []int
	bones     []int
	weights   []float64
	extras    *omap
	matrix    [16]float64
	triangles [][3]int
	positions []float64
	normals   []float64
	raw       []byte // source vertex records (extras raw_vertices), rawStride bytes each
	rawStride int
}

func (p *wPrim) extra(keys ...any) any { return oPath(p.extras, keys...) }

// wLoadMesh is load_mesh + skin_primitives of build_weapons.py in one pass (both walk the same primitives).
func wLoadMesh(g *wGLB) []*wPrim {
	nodesList := wlList(oGet(g.doc, "nodes"))
	var lod0 any
	for _, i := range wlList(oPath(g.doc, "scenes", 0, "nodes")) {
		n := nodesList[oInt(i)]
		if oStr(oGet(n, "name")) == "lod0" {
			lod0 = n
		}
	}
	if lod0 == nil {
		panic("KeyError: lod0")
	}
	var nodes []any
	for _, i := range wlList(oGet(lod0, "children")) {
		nodes = append(nodes, nodesList[oInt(i)])
	}
	if len(nodes) == 0 {
		nodes = []any{lod0}
	}
	var prims []*wPrim
	for _, node := range nodes {
		meshIdx := oGet(node, "mesh")
		if meshIdx == nil {
			continue
		}
		matrix := wIdentity16
		if m := oGet(node, "matrix"); m != nil {
			copy(matrix[:], oFloats(m))
		}
		for _, pr := range wlList(oPath(g.doc, "meshes", oInt(meshIdx), "primitives")) {
			extras, _ := oGet(pr, "extras").(*omap)
			if extras == nil {
				panic("KeyError: extras")
			}
			if strings.Contains(strings.ToLower(oStr(oGet(extras, "subset"))), "zonly") {
				continue
			}
			indices := g.accessor(oInt(oGet(pr, "indices")))
			var tris [][3]int
			for i := 0; i+3 <= len(indices); i += 3 {
				a, b, c := int(indices[i]), int(indices[i+1]), int(indices[i+2])
				if a != b && b != c && a != c {
					tris = append(tris, [3]int{a, b, c})
				}
			}
			attrs := oGet(pr, "attributes")
			p := &wPrim{uvs: map[int][]float64{}, extras: extras, matrix: matrix, triangles: tris}
			amap, _ := oGet(extras, "attribute_map").(*omap)
			var names []string
			if amap != nil {
				names = append(names, amap.keys...)
			}
			sort.SliceStable(names, func(i, j int) bool {
				return strings.HasPrefix(names[i], "TEXCOORD_") && !strings.HasPrefix(names[j], "TEXCOORD_")
			})
			for _, name := range names {
				info := oGet(amap, name)
				off := oGet(info, "offset")
				if (strings.HasPrefix(name, "TEXCOORD_") || strings.HasPrefix(name, "_UV1D_")) && off != nil && oGet(attrs, name) != nil {
					o := oInt(off)
					if _, ok := p.uvs[o]; !ok {
						p.uvs[o] = g.accessor(oInt(oGet(attrs, name)))
						p.uvOrder = append(p.uvOrder, o)
					}
				}
			}
			index := g.accessor(oInt(oGet(attrs, "_BONE_INDEX_0")))
			p.weights = g.accessor(oInt(oGet(attrs, "_BONE_WEIGHT_0")))
			palette := wlList(oGet(extras, "bone_palette"))
			p.bones = make([]int, len(index))
			for i, v := range index {
				p.bones[i] = oInt(palette[int(v)])
			}
			p.positions = g.accessor(oInt(oGet(attrs, "POSITION")))
			if n := oGet(attrs, "NORMAL"); n != nil {
				p.normals = g.accessor(oInt(n))
			}
			if ri := oGet(extras, "raw_vertices"); ri != nil {
				vals := g.accessor(oInt(ri))
				if stride := oInt(oGet(extras, "raw_stride")); stride > 0 && len(vals) == stride*len(p.positions)/3 {
					p.raw, p.rawStride = make([]byte, len(vals)), stride
					for i, v := range vals {
						p.raw[i] = byte(v)
					}
				}
			}
			prims = append(prims, p)
		}
	}
	return prims
}

// ---- Batch

type wSubset struct {
	first, count int
	mapTex       int // -1: none
	base         int   // first batch vertex of the primitive
	order        []int // source vertex of each batch vertex base, base + 1, ...
}

type wBatch struct {
	uv0, uv1  []float32
	positions []float32
	normals   []int8
	indices   []uint32
	subsets   []wSubset
	slots     map[int][]uint16
	slotOrder []int
}

func newWBatch() *wBatch { return &wBatch{slots: map[int][]uint16{}} }

func (b *wBatch) vertexCount() int { return len(b.positions) / 3 }

func (b *wBatch) finishUVs() {
	if len(b.uv0) > 0 {
		missing := b.vertexCount()*2 - len(b.uv0)
		b.uv0 = append(b.uv0, make([]float32, missing)...)
		b.uv1 = append(b.uv1, make([]float32, missing)...)
	}
	for o, v := range b.slots {
		b.slots[o] = append(v, make([]uint16, b.vertexCount()*2-len(v))...)
	}
}

func wFaceNormal(a, b, c []float64) [3]float64 {
	ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
	vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
	return [3]float64{uy*vz - uz*vy, uz*vx - ux*vz, ux*vy - uy*vx}
}

func wToInt8(v [3]float64) [3]int8 {
	length := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	if length == 0 {
		return [3]int8{0, 127, 0}
	}
	var o [3]int8
	for i := range v {
		o[i] = int8(math.RoundToEven(v[i] / length * 127))
	}
	return o
}

// wPlan is what Batch.add needs of a subset's material: the colour map (fallback) or the slots a program reads.
type wPlan struct {
	slots  []int
	mapTex int // -1: none
}

func (b *wBatch) add(p *wPrim, plan *wPlan) {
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
				x, y, z := wTransform(p.positions[v*3], p.positions[v*3+1], p.positions[v*3+2], &m)
				world = append(world, [3]float64{x, y, z})
				if p.normals != nil {
					x, y, z := wTransform(p.normals[v*3], p.normals[v*3+1], p.normals[v*3+2], &rot)
					stored = append(stored, [3]float64{x, y, z})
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
			face := wFaceNormal(world[pts[0]][:], world[pts[1]][:], world[pts[2]][:])
			for _, q := range pts {
				for axis := 0; axis < 3; axis++ {
					acc[q][axis] += face[axis]
				}
			}
		}
		stored = acc
	}
	for _, w := range world {
		for _, c := range w {
			b.positions = append(b.positions, float32(c))
		}
	}
	for _, n := range stored {
		for _, c := range wToInt8(n) {
			b.normals = append(b.normals, c)
		}
	}
	sub := wSubset{first: first, count: len(b.indices) - first, mapTex: -1, base: base, order: order}
	if plan != nil {
		b.addUVs(p, order, plan, &sub)
	}
	b.subsets = append(b.subsets, sub)
}

func wMetresPerRepeat(p *wPrim, uv []float64) float64 {
	surface, covered := 0.0, 0.0
	for _, t := range p.triangles {
		a, b, c := t[0], t[1], t[2]
		n := wFaceNormal(p.positions[a*3:a*3+3], p.positions[b*3:b*3+3], p.positions[c*3:c*3+3])
		surface += math.Sqrt(n[0]*n[0]+n[1]*n[1]+n[2]*n[2]) / 2
		covered += math.Abs((uv[b*2]-uv[a*2])*(uv[c*2+1]-uv[a*2+1])-(uv[c*2]-uv[a*2])*(uv[b*2+1]-uv[a*2+1])) / 2
	}
	if covered == 0 {
		return math.Inf(1)
	}
	return math.Sqrt(surface / covered)
}

// wUVSlots is uv_slots: (tiling UV offset, baked unwrap UV offset); -1 for None.
func wUVSlots(p *wPrim, used []int) (int, int) {
	if len(p.uvs) == 0 {
		return -1, -1
	}
	offsets := append([]int(nil), p.uvOrder...)
	minOff := offsets[0]
	for _, o := range offsets {
		if o < minOff {
			minOff = o
		}
	}
	detail := -1
	if v := oPath(p.extras, "attribute_map", "TANGENT", "follows_uv_offset"); v != nil {
		detail = oInt(v)
	}
	if _, ok := p.uvs[detail]; !ok {
		detail = minOff
	}
	if len(p.uvs) > 1 && wMetresPerRepeat(p, p.uvs[detail]) > wMaxMetres {
		best, bestSize := -1, 0.0
		for _, o := range offsets {
			size := wMetresPerRepeat(p, p.uvs[o])
			if wMinMetres <= size && size <= wMaxMetres && (best < 0 || size < bestSize) {
				best, bestSize = o, size
			}
		}
		if best >= 0 {
			detail = best
		}
	}
	sorted := append([]int(nil), offsets...)
	sort.Ints(sorted)
	margin := wUnwrapMargin
	hi := 1 + margin
	lo := -margin
	for _, o := range sorted {
		values := p.uvs[o]
		if o == detail {
			continue
		}
		ok := true
		for _, v := range used {
			for axis := 0; axis < 2; axis++ {
				if x := values[v*2+axis]; !(lo <= x && x <= hi) {
					ok = false
				}
			}
		}
		if ok {
			return detail, o
		}
	}
	if len(p.uvs) == 1 {
		return detail, detail
	}
	return detail, -1
}

func (b *wBatch) addUVs(p *wPrim, order []int, plan *wPlan, sub *wSubset) {
	missing := b.vertexCount()*2 - len(order)*2 - len(b.uv0)
	b.uv0 = append(b.uv0, make([]float32, missing)...)
	b.uv1 = append(b.uv1, make([]float32, missing)...)
	detailOffset, unwrapOffset := wUVSlots(p, order)
	detail := p.uvs[detailOffset]
	var unwrap []float64
	if unwrapOffset >= 0 {
		unwrap = p.uvs[unwrapOffset]
	}
	for _, v := range order {
		if len(detail) > 0 {
			b.uv0 = append(b.uv0, float32(detail[v*2]*1.0), float32(detail[v*2+1]*1.0))
		} else {
			b.uv0 = append(b.uv0, 0, 0)
		}
		if len(unwrap) > 0 {
			b.uv1 = append(b.uv1, float32(unwrap[v*2]), float32(unwrap[v*2+1]))
		} else {
			b.uv1 = append(b.uv1, 0, 0)
		}
	}
	if len(detail) > 0 {
		sub.mapTex = plan.mapTex
	}
	offs := append([]int(nil), plan.slots...)
	sort.Ints(offs)
	for _, off := range offs {
		values, ok := b.slots[off]
		if !ok {
			b.slotOrder = append(b.slotOrder, off)
		}
		values = append(values, make([]uint16, b.vertexCount()*2-len(order)*2-len(values))...)
		source := p.uvs[off]
		if source == nil {
			values = append(values, make([]uint16, len(order)*2)...)
		} else {
			for _, v := range order {
				values = append(values, wHalf(source[v*2]), wHalf(source[v*2+1]))
			}
		}
		b.slots[off] = values
	}
}

// wHalf is struct.pack('<e') (round to nearest even); the values come from float32 accessors.
func wHalf(v float64) uint16 {
	f := float32(v)
	bits := math.Float32bits(f)
	sign := uint16(bits>>16) & 0x8000
	exp := int(bits>>23&0xff) - 127
	mant := bits & 0x7fffff
	switch {
	case bits&0x7fffffff == 0:
		return sign
	case exp > 15:
		if exp == 128 && mant != 0 {
			return sign | 0x7e00
		}
		panic("OverflowError: float too large to pack with e format")
	case exp >= -14:
		h := uint32(exp+15)<<10 | mant>>13
		rem := mant & 0x1fff
		if rem > 0x1000 || rem == 0x1000 && h&1 == 1 {
			h++
		}
		if h >= 0x7c00 {
			panic("OverflowError: float too large to pack with e format")
		}
		return sign | uint16(h)
	case exp >= -25:
		full := mant | 0x800000
		shift := uint(-exp - 14 + 13)
		h := full >> shift
		rem := full & (1<<shift - 1)
		half := uint32(1) << (shift - 1)
		if rem > half || rem == half && h&1 == 1 {
			h++
		}
		return sign | uint16(h)
	}
	return sign
}

func wMuzzleOf(positions []float64) ([]float64, [][2]float64) {
	n := len(positions) / 3
	far := math.Inf(-1)
	for i := 0; i < n; i++ {
		far = math.Max(far, positions[i*3+2])
	}
	depth := 0.03
	var sx, sy float64
	cnt := 0
	for i := 0; i < n; i++ {
		if positions[i*3+2] >= far-depth {
			sx += positions[i*3]
			sy += positions[i*3+1]
			cnt++
		}
	}
	// Python's sum() starts at int 0, so the first term is added to 0
	point := []float64{pyRound(sx/float64(cnt), 4), pyRound(sy/float64(cnt), 4), pyRound(far, 4)}
	bounds := make([][2]float64, 3)
	for a := 0; a < 3; a++ {
		lo, hi := math.Inf(1), math.Inf(-1)
		for i := 0; i < n; i++ {
			lo, hi = math.Min(lo, positions[i*3+a]), math.Max(hi, positions[i*3+a])
		}
		bounds[a] = [2]float64{lo, hi}
	}
	return point, bounds
}

// wUsedPositions is used_positions: flat positions (node matrix applied) of the vertices the triangles use.
func wUsedPositions(prims []*wPrim) []float64 {
	var flat []float64
	for _, p := range prims {
		seen := map[int]bool{}
		for _, t := range p.triangles {
			for _, v := range t {
				seen[v] = true
			}
		}
		used := make([]int, 0, len(seen))
		for v := range seen {
			used = append(used, v)
		}
		sort.Ints(used)
		m := p.matrix
		for _, v := range used {
			x, y, z := wTransform(p.positions[v*3], p.positions[v*3+1], p.positions[v*3+2], &m)
			flat = append(flat, x, y, z)
		}
	}
	return flat
}

// ---- blob

type wBlob struct{ b []byte }

func (w *wBlob) pad() { w.b = append(w.b, make([]byte, (-len(w.b)%4+4)%4)...) }

func (w *wBlob) floats(v []float32) int {
	off := len(w.b)
	for _, f := range v {
		w.b = binary.LittleEndian.AppendUint32(w.b, math.Float32bits(f))
	}
	w.pad()
	return off
}

func (w *wBlob) int8s(v []int8) int {
	off := len(w.b)
	for _, c := range v {
		w.b = append(w.b, byte(c))
	}
	w.pad()
	return off
}

func (w *wBlob) uints(v []uint32) int {
	off := len(w.b)
	for _, c := range v {
		w.b = binary.LittleEndian.AppendUint32(w.b, c)
	}
	w.pad()
	return off
}

func (w *wBlob) halves(v []uint16) int {
	off := len(w.b)
	for _, c := range v {
		w.b = binary.LittleEndian.AppendUint16(w.b, c)
	}
	w.pad()
	return off
}

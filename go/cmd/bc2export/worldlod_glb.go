package main

// GLB reading and per-primitive derived data of the world-lod builder (port of the first half of scripts/build-world-lod.js).

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"sort"
	"strings"
)

type wlAttrInfo struct {
	Offset          *float64 `json:"offset"`
	FollowsUVOffset any      `json:"follows_uv_offset"`
}

type wlAttrEntry struct {
	name string
	info wlAttrInfo
}

// wlAttrMap keeps the key order of extras.attribute_map.
type wlAttrMap struct {
	list []wlAttrEntry
}

func (m *wlAttrMap) UnmarshalJSON(b []byte) error {
	o, ok := wlParse(b).(*wlObj)
	if !ok {
		return nil
	}
	for _, k := range o.keys {
		var info wlAttrInfo
		if raw, err := json.Marshal(wlToStd(o.vals[k])); err == nil {
			json.Unmarshal(raw, &info) // entries that are not objects stay empty
		}
		m.list = append(m.list, wlAttrEntry{k, info})
	}
	return nil
}

func (m *wlAttrMap) find(name string) *wlAttrInfo {
	for i := range m.list {
		if m.list[i].name == name {
			return &m.list[i].info
		}
	}
	return nil
}

// wlToStd converts ordered values to encoding/json friendly ones (order is not needed there).
func wlToStd(v any) any {
	switch x := v.(type) {
	case *wlObj:
		m := map[string]any{}
		for _, k := range x.keys {
			m[k] = wlToStd(x.vals[k])
		}
		return m
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = wlToStd(e)
		}
		return out
	}
	return v
}

type wlExtras struct {
	Subset       string    `json:"subset"`
	Shader       string    `json:"shader"`
	AttributeMap wlAttrMap `json:"attribute_map"`
	// InitialState is false for the damaged-state primitives (read by world-shadow-proxy; world-lod ignores it).
	InitialState *bool `json:"initial_state"`
}

type wlGlbPrim struct {
	Attributes map[string]int `json:"attributes"`
	Indices    *int           `json:"indices"`
	Extras     *wlExtras      `json:"extras"`
}

type wlGlbNode struct {
	Name     string    `json:"name"`
	Mesh     *int      `json:"mesh"`
	Matrix   []float64 `json:"matrix"`
	Children []int     `json:"children"`
}

type wlGlbAccessor struct {
	BufferView    *int   `json:"bufferView"`
	ByteOffset    int    `json:"byteOffset"`
	ComponentType int    `json:"componentType"`
	Count         int    `json:"count"`
	Type          string `json:"type"`
	Normalized    bool   `json:"normalized"`
}

type wlGlbDoc struct {
	Scenes []struct {
		Nodes []int `json:"nodes"`
	} `json:"scenes"`
	Nodes  []wlGlbNode `json:"nodes"`
	Meshes []struct {
		Primitives []wlGlbPrim `json:"primitives"`
	} `json:"meshes"`
	Access []wlGlbAccessor `json:"accessors"`
	Views  []struct {
		ByteOffset int `json:"byteOffset"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
}

type wlGlb struct {
	doc wlGlbDoc
	bin []byte
}

func wlReadGlb(buf []byte) *wlGlb {
	if len(buf) < 20 || binary.LittleEndian.Uint32(buf) != 0x46546c67 {
		cpFail("not a GLB")
	}
	jl := int(binary.LittleEndian.Uint32(buf[12:]))
	g := &wlGlb{bin: buf[20+jl+8:]}
	if err := json.Unmarshal(buf[20:20+jl], &g.doc); err != nil {
		cpFail("glb json: %v", err)
	}
	return g
}

// accessor returns the values as doubles (float / normalized: as JS Float64Array, others as Uint32Array wrap).
func (g *wlGlb) accessor(index int) []float64 {
	a := g.doc.Access[index]
	if a.BufferView == nil {
		cpFail("accessor %d has no bufferView", index)
	}
	view := g.doc.Views[*a.BufferView]
	comps := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
	var width int
	var divisor float64
	switch a.ComponentType {
	case 5120:
		width, divisor = 1, 127
	case 5121:
		width, divisor = 1, 255
	case 5122:
		width, divisor = 2, 32767
	case 5123:
		width, divisor = 2, 65535
	case 5125, 5126:
		width = 4
	default:
		cpFail("accessor %d: component type %d", index, a.ComponentType)
	}
	start := view.ByteOffset + a.ByteOffset
	stride := view.ByteStride
	if stride == 0 {
		stride = comps * width
	}
	out := make([]float64, a.Count*comps)
	for i := 0; i < a.Count; i++ {
		for c := 0; c < comps; c++ {
			at := start + i*stride + c*width
			var v float64
			switch a.ComponentType {
			case 5120:
				v = float64(int8(g.bin[at]))
			case 5121:
				v = float64(g.bin[at])
			case 5122:
				v = float64(int16(binary.LittleEndian.Uint16(g.bin[at:])))
			case 5123:
				v = float64(binary.LittleEndian.Uint16(g.bin[at:]))
			case 5125:
				v = float64(binary.LittleEndian.Uint32(g.bin[at:]))
			case 5126:
				v = float64(math.Float32frombits(binary.LittleEndian.Uint32(g.bin[at:])))
			}
			if a.Normalized {
				v = math.Max(v/divisor, -1)
			} else if a.ComponentType != 5126 {
				v = float64(uint32(int64(v)))
			}
			out[i*comps+c] = v
		}
	}
	return out
}

type wlPrim struct {
	glb        *wlGlb
	prim       *wlGlbPrim
	matrix     []float64
	part       string
	subset     string
	occurrence int
	shader     string

	done      bool
	used      []int
	index     []int
	world     [][3]float64
	int8      [][3]int
	slotIdx   map[int]int // byte offset -> accessor
	slotKeys  []int
	slotCache map[int][]float64
}

var wlIdentity = []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}

// wlLodPrimitives: primitives of the root `lodN` without ZOnly, in the order of build_world.py load_mesh; nil when there is no such root.
func wlLodPrimitives(g *wlGlb, level int) []*wlPrim {
	doc := &g.doc
	rootIdx := -1
	want := "lod" + string(rune('0'+level))
	for _, i := range doc.Scenes[0].Nodes {
		if doc.Nodes[i].Name == want {
			rootIdx = i
		}
	}
	if rootIdx < 0 {
		return nil
	}
	root := doc.Nodes[rootIdx]
	list := append([]int{}, root.Children...)
	hasChildren := len(list) > 0
	if !hasChildren {
		list = []int{rootIdx}
	}
	var out []*wlPrim
	seen := map[string]int{}
	for _, ni := range list {
		node := &doc.Nodes[ni]
		if node.Mesh == nil {
			continue
		}
		matrix := node.Matrix
		if matrix == nil {
			matrix = wlIdentity
		}
		for pi := range doc.Meshes[*node.Mesh].Primitives {
			prim := &doc.Meshes[*node.Mesh].Primitives[pi]
			if prim.Extras == nil {
				cpFail("primitive has no extras")
			}
			if strings.Contains(strings.ToLower(prim.Extras.Subset), "zonly") {
				continue
			}
			part := ""
			if hasChildren {
				s := strings.Split(node.Name, "|")
				part = s[len(s)-1]
			}
			ss := strings.Split(prim.Extras.Subset, "|")
			subset := ss[len(ss)-1]
			id := part + "\x00" + subset
			occ := seen[id]
			seen[id] = occ + 1
			out = append(out, &wlPrim{glb: g, prim: prim, matrix: matrix, part: part, subset: subset, occurrence: occ, shader: prim.Extras.Shader})
		}
	}
	return out
}

func wlTransform(x, y, z float64, m []float64) [3]float64 {
	return [3]float64{
		float64(x*m[0]) + float64(y*m[4]) + float64(z*m[8]) + m[12],
		float64(x*m[1]) + float64(y*m[5]) + float64(z*m[9]) + m[13],
		float64(x*m[2]) + float64(y*m[6]) + float64(z*m[10]) + m[14],
	}
}

func wlRoundHalfEven(x float64) float64 {
	r := wlRound(x)
	if math.Abs(math.Mod(x, 1)) == 0.5 && math.Mod(r, 2) != 0 {
		return r - 1
	}
	return r
}

func wlToInt8(v [3]float64) [3]int {
	length := wlHypot3(v[0], v[1], v[2])
	if length == 0 {
		return [3]int{0, 127, 0}
	}
	var out [3]int
	for i := 0; i < 3; i++ {
		out[i] = int(wlRoundHalfEven(float64(v[i]/length) * 127))
	}
	return out
}

func wlToHalf(value float64) uint16 {
	x := math.Float32bits(float32(value))
	sign := int32((x >> 16) & 0x8000)
	exp8 := int32((x >> 23) & 0xff)
	mant := int32(x & 0x7fffff)
	if exp8 == 0xff {
		m := int32(0)
		if mant != 0 {
			m = 0x200
		}
		return uint16(sign | 0x7c00 | m)
	}
	exp := exp8 - 127 + 15
	if exp >= 31 {
		return uint16(sign | 0x7c00)
	}
	if exp <= 0 {
		if exp < -10 {
			return uint16(sign)
		}
		m := mant | 0x800000
		shift := uint(14 - exp)
		half := int32(1) << (shift - 1)
		rem := m & ((int32(1) << shift) - 1)
		h := m >> shift
		if rem > half || (rem == half && h&1 != 0) {
			h++
		}
		return uint16(sign | h)
	}
	h := (exp << 10) | (mant >> 13)
	rem := mant & 0x1fff
	if rem > 0x1000 || (rem == 0x1000 && h&1 != 0) {
		h++
	}
	return uint16(sign | h)
}

// derived: used vertices in first-use order, filtered triangles, baked positions / int8 normals (Batch.add of build_world.py).
func (p *wlPrim) derived() *wlPrim {
	if p.done {
		return p
	}
	g := p.glb
	positions := g.accessor(p.prim.Attributes["POSITION"])
	var normals []float64
	hasNormals := false
	if ni, ok := p.prim.Attributes["NORMAL"]; ok {
		normals = g.accessor(ni)
		hasNormals = true
	}
	if p.prim.Indices == nil {
		cpFail("primitive has no indices")
	}
	raw := g.accessor(*p.prim.Indices)
	remap := map[int]int{}
	for i := 0; i+2 < len(raw); i += 3 {
		a, b, c := int(raw[i]), int(raw[i+1]), int(raw[i+2])
		if a == b || b == c || a == c {
			continue
		}
		for _, v := range [3]int{a, b, c} {
			if _, ok := remap[v]; !ok {
				remap[v] = len(p.used)
				p.used = append(p.used, v)
			}
			p.index = append(p.index, remap[v])
		}
	}
	m := p.matrix
	rotate := append(append([]float64{}, m[:12]...), 0, 0, 0, 1)
	p.world = make([][3]float64, len(p.used))
	for i, v := range p.used {
		p.world[i] = wlTransform(positions[v*3], positions[v*3+1], positions[v*3+2], m)
	}
	stored := make([][3]float64, len(p.used))
	if hasNormals {
		for i, v := range p.used {
			stored[i] = wlTransform(normals[v*3], normals[v*3+1], normals[v*3+2], rotate)
		}
	} else {
		for i := 0; i+2 < len(p.index); i += 3 {
			a, b, c := p.world[p.index[i]], p.world[p.index[i+1]], p.world[p.index[i+2]]
			ux, uy, uz := b[0]-a[0], b[1]-a[1], b[2]-a[2]
			vx, vy, vz := c[0]-a[0], c[1]-a[1], c[2]-a[2]
			f := [3]float64{float64(uy*vz) - float64(uz*vy), float64(uz*vx) - float64(ux*vz), float64(ux*vy) - float64(uy*vx)}
			for k := 0; k < 3; k++ {
				for c := 0; c < 3; c++ {
					stored[p.index[i+k]][c] += f[c]
				}
			}
		}
	}
	p.int8 = make([][3]int, len(p.used))
	for i := range stored {
		p.int8[i] = wlToInt8(stored[i])
	}
	p.done = true
	return p
}

// uvSlots: GLB UV slots by byte offset in the game's vertex (TEXCOORD_n wins over _UV1D_n at the same offset) -> accessor index.
func (p *wlPrim) uvSlots() map[int]int {
	if p.slotIdx != nil {
		return p.slotIdx
	}
	p.slotIdx = map[int]int{}
	list := append([]wlAttrEntry{}, p.prim.Extras.AttributeMap.list...)
	rank := func(n string) int {
		if strings.HasPrefix(n, "TEXCOORD_") {
			return 0
		}
		return 1
	}
	sort.SliceStable(list, func(i, j int) bool { return rank(list[i].name) < rank(list[j].name) })
	for _, e := range list {
		if !(strings.HasPrefix(e.name, "TEXCOORD_") || strings.HasPrefix(e.name, "_UV1D_")) || e.info.Offset == nil {
			continue
		}
		acc, ok := p.prim.Attributes[e.name]
		if !ok {
			continue
		}
		off := int(*e.info.Offset)
		if _, has := p.slotIdx[off]; !has {
			p.slotIdx[off] = acc
		}
	}
	for k := range p.slotIdx {
		p.slotKeys = append(p.slotKeys, k)
	}
	sort.Ints(p.slotKeys)
	return p.slotIdx
}

func (p *wlPrim) slotValues(offset int) []float64 {
	if p.slotCache == nil {
		p.slotCache = map[int][]float64{}
	}
	if v, ok := p.slotCache[offset]; ok {
		return v
	}
	acc, ok := p.uvSlots()[offset]
	if !ok {
		cpFail("no UV slot at %d", offset)
	}
	v := p.glb.accessor(acc)
	p.slotCache[offset] = v
	return v
}

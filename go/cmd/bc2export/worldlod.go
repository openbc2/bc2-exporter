package main

// bc2export world-lod: Go port of the earlier browser prototype (+ client/render/world-lod-pack.js is not needed:
// only the saving model used it). Writes <out>/<map>/world-lod/lod.bin + lod.json, byte-identical to the JS builder.
// PROVENANCE-world-lod.md, the run statistics and the saving model of the JS script are not produced.
// Inputs: <fe>/dbx, <fe>/meshes (the export tree, default <out>/fe/<map>) and the world pack <world>/world.json + world.bin (default <out>/<map>/world).

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func init() { registerPort("world-lod", runWorldLod) }

const wlHighestLevel = 2

type wlSubset struct {
	Name   string `json:"name"`
	First  int    `json:"first"`
	Count  int    `json:"count"`
	Shader string `json:"shader"`
}

type wlBatch struct {
	Category        string            `json:"category"`
	Glass           any               `json:"glass"`
	Mesh            string            `json:"mesh"`
	PositionsOffset int               `json:"positions_offset"`
	NormalsOffset   int               `json:"normals_offset"`
	IndicesOffset   int               `json:"indices_offset"`
	Uv0Offset       *int              `json:"uv0_offset"`
	Uv1Offset       *int              `json:"uv1_offset"`
	Vertices        int               `json:"vertices"`
	Indices         int               `json:"indices"`
	Subsets         []wlSubset        `json:"subsets"`
	Draw            []int             `json:"draw"`
	Slots           map[string]int    `json:"slots"`
	Instances       []json.RawMessage `json:"instances"`
}

type wlWorld struct {
	Batches []wlBatch `json:"batches"`
}

func wlTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0 && !math.IsNaN(x)
	case string:
		return x != ""
	}
	return true
}

func (b *wlBatch) drawnIn(index int) bool {
	if b.Draw == nil {
		return true
	}
	for _, d := range b.Draw {
		if d == index {
			return true
		}
	}
	return false
}

func (b *wlBatch) slotOffsets() []int {
	var out []int
	for k := range b.Slots {
		n, _ := strconv.Atoi(k)
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

type wlGeometry struct {
	key             string
	mesh            string
	positionsOffset int
	batches         []int
	consistent      bool
	drawn           map[int]bool
	instances       int
	lod0PerInstance float64
	weight          float64
}

func wlCollect(w *wlWorld) []*wlGeometry {
	by := map[string]*wlGeometry{}
	var order []*wlGeometry
	for id := range w.Batches {
		b := &w.Batches[id]
		if b.Category != "objects" || wlTruthy(b.Glass) {
			continue
		}
		key := b.Mesh + "#" + strconv.Itoa(b.PositionsOffset)
		g := by[key]
		if g == nil {
			g = &wlGeometry{key: key, mesh: b.Mesh, positionsOffset: b.PositionsOffset}
			by[key] = g
			order = append(order, g)
		}
		g.batches = append(g.batches, id)
	}
	for _, g := range order {
		first := &w.Batches[g.batches[0]]
		g.consistent = true
		for _, id := range g.batches {
			b := &w.Batches[id]
			ok := b.Vertices == first.Vertices && b.Indices == first.Indices && len(b.Subsets) == len(first.Subsets)
			if ok {
				for i, s := range b.Subsets {
					f := first.Subsets[i]
					if s.Name != f.Name || s.First != f.First || s.Count != f.Count {
						ok = false
						break
					}
				}
			}
			if !ok {
				g.consistent = false
				break
			}
		}
		g.drawn = map[int]bool{}
		for i := range first.Subsets {
			for _, id := range g.batches {
				if w.Batches[id].drawnIn(i) {
					g.drawn[i] = true
					break
				}
			}
		}
		for _, id := range g.batches {
			g.instances += len(w.Batches[id].Instances)
		}
		sum := 0.0
		for _, id := range g.batches {
			b := &w.Batches[id]
			t := 0.0
			for i, s := range b.Subsets {
				if b.drawnIn(i) {
					t += float64(s.Count) / 3
				} else {
					t += 0
				}
			}
			sum += float64(len(b.Instances)) * t
		}
		den := g.instances
		if den < 1 {
			den = 1
		}
		g.lod0PerInstance = sum / float64(den)
		g.weight = g.lod0PerInstance * float64(g.instances)
	}
	return order
}

type wlWorldArrays struct {
	positions []float32
	normals   []int8
	indices   []uint32
	uv0, uv1  []float32
	hasUv0    bool
	hasUv1    bool
	slots     map[int][]uint16
}

func wlSliceF32(bin []byte, off, n int) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(bin[off+i*4:]))
	}
	return out
}

func wlWorldArraysOf(bin []byte, b *wlBatch) *wlWorldArrays {
	v := b.Vertices
	w := &wlWorldArrays{slots: map[int][]uint16{}}
	w.positions = wlSliceF32(bin, b.PositionsOffset, v*3)
	w.normals = make([]int8, v*3)
	for i := range w.normals {
		w.normals[i] = int8(bin[b.NormalsOffset+i])
	}
	w.indices = make([]uint32, b.Indices)
	for i := range w.indices {
		w.indices[i] = binary.LittleEndian.Uint32(bin[b.IndicesOffset+i*4:])
	}
	if b.Uv0Offset != nil {
		w.hasUv0, w.uv0 = true, wlSliceF32(bin, *b.Uv0Offset, v*2)
	}
	if b.Uv1Offset != nil {
		w.hasUv1, w.uv1 = true, wlSliceF32(bin, *b.Uv1Offset, v*2)
	}
	for _, off := range b.slotOffsets() {
		at := b.Slots[strconv.Itoa(off)]
		s := make([]uint16, v*2)
		for i := range s {
			s[i] = binary.LittleEndian.Uint16(bin[at+i*2:])
		}
		w.slots[off] = s
	}
	return w
}

type wlStats struct{ normalMismatch, normalChecked int }

// wlSameSubset proves that world subset s is primitive p of the GLB; returns the vertex base or -1.
func wlSameSubset(w *wlWorldArrays, s *wlSubset, p *wlPrim, st *wlStats) int {
	d := p.derived()
	if s.Name != p.subset || s.Shader != p.shader || s.Count != len(d.index) {
		return -1
	}
	base := 0
	if s.Count != 0 {
		min, max := math.MaxInt64, -1
		for i := s.First; i < s.First+s.Count; i++ {
			v := int(w.indices[i])
			if v < min {
				min = v
			}
			if v > max {
				max = v
			}
		}
		base = min
		if max-min+1 != len(d.used) {
			return -1
		}
		for i := 0; i < s.Count; i++ {
			if int(w.indices[s.First+i])-base != d.index[i] {
				return -1
			}
		}
		for i := range d.used {
			for c := 0; c < 3; c++ {
				a := float64(w.positions[(base+i)*3+c])
				b := d.world[i][c]
				if math.Abs(a-b) > 1e-3+float64(1e-5*math.Abs(b)) {
					return -1
				}
			}
		}
		for i := range d.used {
			for c := 0; c < 3; c++ {
				if math.Abs(float64(w.normals[(base+i)*3+c])-float64(d.int8[i][c])) > 1 {
					st.normalMismatch++
					break
				}
			}
		}
		st.normalChecked += len(d.used)
	}
	return base
}

type wlUvChoice struct {
	zero      bool
	hasOffset bool
	offset    int
	hasScale  bool
	scale     float64
	ambiguous bool
}

// wlUvChoiceOf: the (UV slot offset, scale) that reproduces want (n x 2 floats) from the primitive's slots; nil if none does.
func wlUvChoiceOf(p *wlPrim, want []float32, hasWant bool, n int) *wlUvChoice {
	if !hasWant {
		return &wlUvChoice{zero: true}
	}
	any := false
	for i := 0; i < n*2; i++ {
		if want[i] != 0 {
			any = true
			break
		}
	}
	if !any {
		return &wlUvChoice{zero: true}
	}
	p.uvSlots()
	var found []wlUvChoice
	for _, offset := range p.slotKeys {
		values := p.slotValues(offset)
		used := p.derived().used
		scale, haveScale := 0.0, false
		for i := 0; i < n*2 && !haveScale; i++ {
			g := values[used[i>>1]*2+(i&1)]
			if math.Abs(g) > 1e-3 && want[i] != 0 {
				scale, haveScale = float64(want[i])/g, true
			}
		}
		if !haveScale {
			scale = 1
		}
		ok := true
		for i := 0; i < n*2 && ok; i++ {
			g := float64(values[used[i>>1]*2+(i&1)] * scale)
			if math.Abs(g-float64(want[i])) > 1e-5+float64(1e-4*math.Abs(float64(want[i]))) {
				ok = false
			}
		}
		if ok {
			sc := scale
			if math.Abs(scale-1) < 1e-6 {
				sc = 1
			}
			found = append(found, wlUvChoice{hasOffset: true, offset: offset, hasScale: true, scale: sc})
		}
	}
	if len(found) == 0 {
		return nil
	}
	c := found[0]
	c.ambiguous = len(found) > 1
	return &c
}

// ---- dbx LOD settings ---------------------------------------------------------------------------------------------

type wlSettings struct {
	ref, dbx, meshDbx string
	enable            bool
	distances         [5]float64
	enabled           [5]bool
	minScreenArea     float64
	lodCount          int32
	hasLodCount       bool
}

type wlBuilder struct {
	src       *cpSources
	settings  map[string]*wlSettings
	glbCache  map[string]*wlGlb
	worldJSON []byte
}

func wlTry(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(cpErr); ok {
				msg = string(e)
				return
			}
			panic(r)
		}
	}()
	f()
	return ""
}

func (b *wlBuilder) lodSettings(meshPath string) *wlSettings {
	meshDbx := b.src.resolve("dbx/" + meshPath + ".dbx.json")
	if meshDbx == "" {
		cpFail("no mesh dbx")
	}
	meshRel := meshDbx[len(b.src.root())+1:]
	data, err := os.ReadFile(meshDbx)
	if err != nil {
		cpFail("read %s: %v", meshDbx, err)
	}
	primary := cpIndexPartition(data).primary
	ref, state := primary.ref("LodSettings")
	var lodCount int32
	hasLodCount := false
	if primary.field("LodCount") != nil {
		lodCount, hasLodCount = primary.i32Of("LodCount"), true
	}
	if state != 2 || ref == "" {
		cpFail("mesh dbx has no LodSettings")
	}
	if v, ok := b.settings[ref]; ok {
		c := *v
		c.lodCount, c.hasLodCount, c.meshDbx = lodCount, hasLodCount, meshRel
		return &c
	}
	slash := strings.LastIndex(ref, "/")
	path, guid := ref[:slash], strings.ToLower(ref[slash+1:])
	file := b.src.resolve("dbx/" + path + ".dbx.json")
	if file == "" {
		cpFail("LodSettings dbx %s missing", path)
	}
	rel := file[len(b.src.root())+1:]
	fdata, err := os.ReadFile(file)
	if err != nil {
		cpFail("read %s: %v", file, err)
	}
	node := cpIndexPartition(fdata).byGuid[guid]
	if node == nil {
		cpFail("LodSettings instance %s missing in %s", guid, rel)
	}
	v := &wlSettings{ref: ref, dbx: rel}
	v.enable = node.boolOf("Enable")
	for k := 0; k < 5; k++ {
		v.distances[k] = node.f32Of(fmt.Sprintf("LodDistance%d", k))
	}
	for k := 0; k < 5; k++ {
		v.enabled[k] = node.boolOf(fmt.Sprintf("Lod%dEnabled", k))
	}
	v.minScreenArea = node.f32Of("MinScreenArea")
	b.settings[ref] = v
	c := *v
	c.lodCount, c.hasLodCount, c.meshDbx = lodCount, hasLodCount, meshRel
	return &c
}

// ---- geometry --------------------------------------------------------------------------------------------------------

type wlLevelSubset struct {
	name, part, shader     string
	first, count, replaces int
	lod0Vertices           int
	uv0, uv1               *wlUvChoice
	ambiguous              bool
}

type wlLevel struct {
	positions      []float32
	normals        []int8
	indices        []uint32
	uv0, uv1       []float32
	hasUv0, hasUv1 bool
	slots          map[int][]uint16
	slotKeys       []int
	subsets        []wlLevelSubset
	tangentDiffers int
	dropped        []int
	vertices       int
}

type wlEntry struct {
	g              *wlGeometry
	batch          *wlBatch
	settings       *wlSettings
	glbRel         string
	levels         [3]*wlLevel
	skippedLevels  map[int]string
	lod0Triangles  float64
	drawn          []int
	stats          wlStats
	extraLod0Prims int
}

type wlChoice struct {
	uv0, uv1 *wlUvChoice
	slots    map[int]bool
	slotKeys []int
}

func (b *wlBuilder) skip(g *wlGeometry, reason string, levels map[int]string) *wlObj {
	o := wlNewObj().set("key", g.key).set("mesh", g.mesh).set("instances", g.instances).
		set("lod0_triangles_per_instance", wlRound(g.lod0PerInstance)).set("reason", reason)
	if levels != nil {
		lo := wlNewObj()
		ks := make([]int, 0, len(levels))
		for k := range levels {
			ks = append(ks, k)
		}
		sort.Ints(ks)
		for _, k := range ks {
			lo.set(strconv.Itoa(k), levels[k])
		}
		o.set("levels", lo)
	}
	return o
}

func (b *wlBuilder) buildGeometry(g *wlGeometry, world *wlWorld, worldBin []byte) (*wlEntry, *wlObj) {
	batch := &world.Batches[g.batches[0]]
	if !g.consistent {
		return nil, b.skip(g, "batches sharing the geometry disagree on subsets", nil)
	}
	glbPath := b.src.resolve("meshes/" + g.mesh + ".glb")
	if glbPath == "" {
		return nil, b.skip(g, "no GLB in the export for this mesh", nil)
	}
	glbRel := glbPath[len(b.src.root())+1:]
	glb := b.glbCache[glbPath]
	if glb == nil {
		data, err := os.ReadFile(glbPath)
		if err != nil {
			cpFail("read %s: %v", glbPath, err)
		}
		glb = wlReadGlb(data)
		b.glbCache[glbPath] = glb
		if len(b.glbCache) > 3 {
			b.glbCache = map[string]*wlGlb{glbPath: glb}
		}
	}
	var settings *wlSettings
	if msg := wlTry(func() { settings = b.lodSettings(g.mesh) }); msg != "" {
		return nil, b.skip(g, "LOD settings: "+msg, nil)
	}
	lod0 := wlLodPrimitives(glb, 0)
	if lod0 == nil {
		return nil, b.skip(g, "GLB has no lod0 root", nil)
	}

	// 1. the LOD0 join
	w := wlWorldArraysOf(worldBin, batch)
	var stats wlStats
	unused := make([]bool, len(lod0))
	for i := range unused {
		unused[i] = true
	}
	type pair struct {
		p    *wlPrim
		base int
	}
	pairs := make([]pair, len(batch.Subsets))
	for si := range batch.Subsets {
		found, base := -1, -1
		for pi := range lod0 {
			if !unused[pi] {
				continue
			}
			base = wlSameSubset(w, &batch.Subsets[si], lod0[pi], &stats)
			if base >= 0 {
				found = pi
				break
			}
		}
		if found < 0 {
			return nil, b.skip(g, fmt.Sprintf("world subset %d (%s) matches no lod0 primitive of the GLB (initial-state filter or other geometry source)", si, batch.Subsets[si].Name), nil)
		}
		unused[found] = false
		pairs[si] = pair{lod0[found], base}
	}
	// 2. UV choice per drawn LOD0 subset
	var wanted []int
	for si := range g.drawn {
		wanted = append(wanted, si)
	}
	sort.Ints(wanted)
	choices := map[int]*wlChoice{}
	slotOffsets := batch.slotOffsets()
	for _, si := range wanted {
		p, base := pairs[si].p, pairs[si].base
		n := len(p.derived().used)
		sub := func(arr []float32, has bool) ([]float32, bool) {
			if !has {
				return nil, false
			}
			lo, hi := base*2, (base+n)*2
			if hi > len(arr) {
				hi = len(arr)
			}
			if lo > hi {
				lo = hi
			}
			return arr[lo:hi], true
		}
		a0, h0 := sub(w.uv0, w.hasUv0)
		a1, h1 := sub(w.uv1, w.hasUv1)
		c := &wlChoice{uv0: wlUvChoiceOf(p, a0, h0, n), uv1: wlUvChoiceOf(p, a1, h1, n), slots: map[int]bool{}}
		if c.uv0 == nil || c.uv1 == nil {
			which := "uv1"
			if c.uv0 == nil {
				which = "uv0"
			}
			return nil, b.skip(g, fmt.Sprintf("subset %d (%s): world %s equals no GLB UV slot", si, batch.Subsets[si].Name, which), nil)
		}
		for _, off := range slotOffsets {
			part := w.slots[off][base*2 : (base+n)*2]
			nz := false
			for _, x := range part {
				if x != 0 {
					nz = true
					break
				}
			}
			if !nz {
				continue
			}
			if _, has := p.uvSlots()[off]; !has {
				return nil, b.skip(g, fmt.Sprintf("subset %d: world slot %d has data the GLB has no UV at", si, off), nil)
			}
			values, used := p.slotValues(off), p.derived().used
			for i := 0; i < n*2; i++ {
				if wlToHalf(values[used[i>>1]*2+(i&1)]) != part[i] {
					return nil, b.skip(g, fmt.Sprintf("subset %d: world slot %d differs from the GLB values", si, off), nil)
				}
			}
			c.slots[off] = true
			c.slotKeys = append(c.slotKeys, off)
		}
		choices[si] = c
	}
	// 3. levels
	var levels [3]*wlLevel
	skippedLevels := map[int]string{}
	for level := 1; level <= wlHighestLevel; level++ {
		prims := wlLodPrimitives(glb, level)
		if prims == nil {
			skippedLevels[level] = fmt.Sprintf("GLB has no lod%d root", level)
			continue
		}
		id := func(p *wlPrim) string { return fmt.Sprintf("%s|%s|%d", p.part, p.subset, p.occurrence) }
		siOf := map[string]int{}
		for _, si := range wanted {
			siOf[id(pairs[si].p)] = si
		}
		lod0Ids := map[string]bool{}
		for _, p := range lod0 {
			lod0Ids[id(p)] = true
		}
		taken := map[int]bool{}
		reason := ""
		otherState := 0
		type row struct {
			si     int
			p0, pk *wlPrim
			c      *wlChoice
		}
		var rows []row
		for _, pk := range prims {
			si, ok := siOf[id(pk)]
			if !ok {
				if lod0Ids[id(pk)] {
					otherState++
					continue
				}
				reason = fmt.Sprintf("lod%d has part '%s' subset '%s' (shader %s) with no lod0 counterpart", level, pk.part, pk.subset, pk.shader)
				break
			}
			p0 := pairs[si].p
			taken[si] = true
			if pk.shader != p0.shader {
				reason = fmt.Sprintf("shader differs at part '%s' subset '%s': lod0 %s, lod%d %s", p0.part, p0.subset, p0.shader, level, pk.shader)
				break
			}
			c := choices[si]
			for _, wh := range []struct {
				name string
				ch   *wlUvChoice
			}{{"uv0", c.uv0}, {"uv1", c.uv1}} {
				if wh.ch.hasOffset {
					if _, has := pk.uvSlots()[wh.ch.offset]; !has {
						reason = fmt.Sprintf("UV slot %d (%s) missing at part '%s' subset '%s'", wh.ch.offset, wh.name, p0.part, p0.subset)
					}
				}
			}
			for _, off := range c.slotKeys {
				if _, has := pk.uvSlots()[off]; !has {
					reason = fmt.Sprintf("vertex slot %d missing at part '%s' subset '%s'", off, p0.part, p0.subset)
				}
			}
			if reason != "" {
				break
			}
			rows = append(rows, row{si, p0, pk, c})
		}
		if reason == "" {
			any := false
			for _, r := range rows {
				if len(r.pk.derived().index) > 0 {
					any = true
					break
				}
			}
			if !any {
				reason = fmt.Sprintf("no lod%d triangles for the subsets of this geometry (%d primitives belong to other states)", level, otherState)
			}
		}
		if reason != "" {
			skippedLevels[level] = reason
			continue
		}
		var dropped []int
		for _, si := range wanted {
			if !taken[si] {
				dropped = append(dropped, si)
			}
		}
		tangent := func(p *wlPrim) any {
			if i := p.prim.Extras.AttributeMap.find("TANGENT"); i != nil {
				return i.FollowsUVOffset
			}
			return nil
		}
		tangentDiffers := 0
		for _, r := range rows {
			if tangent(r.p0) != tangent(r.pk) {
				tangentDiffers++
			}
		}
		l := &wlLevel{slots: map[int][]uint16{}, tangentDiffers: tangentDiffers, dropped: dropped, hasUv0: batch.Uv0Offset != nil, hasUv1: batch.Uv1Offset != nil}
		l.slotKeys = slotOffsets
		for _, off := range slotOffsets {
			l.slots[off] = []uint16{}
		}
		vertexBase := 0
		for _, r := range rows {
			d := r.pk.derived()
			for i := range d.used {
				for c := 0; c < 3; c++ {
					l.positions = append(l.positions, float32(d.world[i][c]))
					l.normals = append(l.normals, int8(d.int8[i][c]))
				}
				for _, wh := range []struct {
					ch  *wlUvChoice
					out *[]float32
				}{{r.c.uv0, &l.uv0}, {r.c.uv1, &l.uv1}} {
					if !wh.ch.hasOffset {
						*wh.out = append(*wh.out, 0, 0)
					} else {
						v := r.pk.slotValues(wh.ch.offset)
						*wh.out = append(*wh.out, float32(v[d.used[i]*2]*wh.ch.scale), float32(v[d.used[i]*2+1]*wh.ch.scale))
					}
				}
				for _, off := range slotOffsets {
					if r.c.slots[off] {
						v := r.pk.slotValues(off)
						l.slots[off] = append(l.slots[off], wlToHalf(v[d.used[i]*2]), wlToHalf(v[d.used[i]*2+1]))
					} else {
						l.slots[off] = append(l.slots[off], 0, 0)
					}
				}
			}
			first := len(l.indices)
			for _, v := range d.index {
				l.indices = append(l.indices, uint32(v+vertexBase))
			}
			l.subsets = append(l.subsets, wlLevelSubset{name: r.p0.subset, part: r.p0.part, shader: r.pk.shader, first: first, count: len(d.index), replaces: r.si,
				lod0Vertices: len(r.p0.derived().used), uv0: r.c.uv0, uv1: r.c.uv1, ambiguous: r.c.uv0.ambiguous || r.c.uv1.ambiguous})
			vertexBase += len(d.used)
		}
		l.vertices = vertexBase
		levels[level] = l
	}
	if levels[1] == nil && levels[2] == nil {
		return nil, b.skip(g, "no usable level", skippedLevels)
	}
	lod0Triangles := 0.0
	for _, si := range wanted {
		lod0Triangles += float64(batch.Subsets[si].Count) / 3
	}
	unusedN := 0
	for _, u := range unused {
		if u {
			unusedN++
		}
	}
	return &wlEntry{g: g, batch: batch, settings: settings, glbRel: glbRel, levels: levels, skippedLevels: skippedLevels, lod0Triangles: lod0Triangles, drawn: wanted, stats: stats, extraLod0Prims: unusedN}, nil
}

// ---- output ------------------------------------------------------------------------------------------------------------

type wlPacker struct {
	bin []byte
}

func (p *wlPacker) put(raw []byte) int {
	at := len(p.bin)
	p.bin = append(p.bin, raw...)
	if pad := (4 - len(p.bin)%4) % 4; pad > 0 {
		p.bin = append(p.bin, make([]byte, pad)...)
	}
	return at
}

func wlF32Bytes(a []float32) []byte {
	b := make([]byte, len(a)*4)
	for i, v := range a {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	return b
}

func wlU32Bytes(a []uint32) []byte {
	b := make([]byte, len(a)*4)
	for i, v := range a {
		binary.LittleEndian.PutUint32(b[i*4:], v)
	}
	return b
}

func wlU16Bytes(a []uint16) []byte {
	b := make([]byte, len(a)*2)
	for i, v := range a {
		binary.LittleEndian.PutUint16(b[i*2:], v)
	}
	return b
}

func wlI8Bytes(a []int8) []byte {
	b := make([]byte, len(a))
	for i, v := range a {
		b[i] = byte(v)
	}
	return b
}

func wlSha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func wlNullable(has bool, v float64) any {
	if has {
		return v
	}
	return nil
}

func wlPack(entries []*wlEntry, skipped []*wlObj, world *wlObj, mode string) (bin []byte, jsonText string) {
	pk := &wlPacker{}
	meshes := map[string]*wlObj{}
	for _, e := range entries {
		levels := []any{nil, nil, nil}
		for li, l := range e.levels {
			if l == nil {
				continue
			}
			out := wlNewObj().set("triangles", float64(len(l.indices))/3).set("vertices", l.vertices).set("indices", len(l.indices))
			out.set("positions_offset", pk.put(wlF32Bytes(l.positions)))
			out.set("normals_offset", pk.put(wlI8Bytes(l.normals)))
			if l.hasUv0 {
				out.set("uv0_offset", pk.put(wlF32Bytes(l.uv0)))
			}
			if l.hasUv1 {
				out.set("uv1_offset", pk.put(wlF32Bytes(l.uv1)))
			}
			if len(l.slotKeys) > 0 {
				so := wlNewObj()
				for _, off := range l.slotKeys {
					so.set(strconv.Itoa(off), pk.put(wlU16Bytes(l.slots[off])))
				}
				out.set("slots", so)
			}
			out.set("indices_offset", pk.put(wlU32Bytes(l.indices)))
			subs := make([]any, 0, len(l.subsets))
			for _, s := range l.subsets {
				so := wlNewObj().set("name", s.name).set("part", s.part).set("shader", s.shader).set("first", s.first).set("count", s.count).set("replaces", s.replaces).
					set("lod0_vertices", s.lod0Vertices)
				so.set("uv0_slot", wlNullable(s.uv0.hasOffset, float64(s.uv0.offset))).set("uv0_scale", wlNullable(s.uv0.hasScale, s.uv0.scale)).
					set("uv1_slot", wlNullable(s.uv1.hasOffset, float64(s.uv1.offset))).set("uv_ambiguous", s.ambiguous)
				subs = append(subs, so)
			}
			out.set("subsets", subs)
			out.set("dropped_lod0_subsets", wlInts(l.dropped))
			out.set("tangent_slot_differs_subsets", l.tangentDiffers)
			levels[li] = out
		}
		lod0 := wlNewObj().set("triangles", e.lod0Triangles).set("drawn_subsets", wlInts(e.drawn)).set("vertices", e.batch.Vertices).set("indices", e.batch.Indices).
			set("triangles_per_instance_avg", wlRound(e.g.lod0PerInstance)).
			set("join_checks", wlNewObj().set("normalMismatch", e.stats.normalMismatch).set("normalChecked", e.stats.normalChecked)).
			set("unmatched_lod0_primitives", e.extraLod0Prims)
		dist := make([]any, 5)
		en := make([]any, 5)
		for i := 0; i < 5; i++ {
			dist[i] = e.settings.distances[i]
			en[i] = e.settings.enabled[i]
		}
		var lodCount any = wlUndefined
		if e.settings.hasLodCount {
			lodCount = int(e.settings.lodCount)
		}
		sk := wlNewObj()
		ks := make([]int, 0)
		for k := range e.skippedLevels {
			ks = append(ks, k)
		}
		sort.Ints(ks)
		for _, k := range ks {
			sk.set(strconv.Itoa(k), e.skippedLevels[k])
		}
		meshes[e.g.key] = wlNewObj().set("mesh", e.g.mesh).set("positions_offset", e.g.positionsOffset).set("batches", wlInts(e.g.batches)).set("instances", e.g.instances).
			set("category", "objects").set("lod0", lod0).set("distances", dist).set("enabled", en).set("min_screen_area", e.settings.minScreenArea).
			set("settings", wlNewObj().set("ref", e.settings.ref).set("dbx", e.settings.dbx).set("enable", e.settings.enable).set("mesh_dbx", e.settings.meshDbx).set("lod_count", lodCount)).
			set("glb", e.glbRel).set("levels", levels).set("skipped_levels", sk)
	}
	keys := make([]string, 0, len(meshes))
	for k := range meshes {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return cpCmp(keys[i], keys[j]) < 0 })
	sorted := wlNewObj()
	for _, k := range keys {
		sorted.set(k, meshes[k])
	}
	sort.SliceStable(skipped, func(i, j int) bool {
		return wlLocaleCompare(skipped[i].get("key").(string), skipped[j].get("key").(string)) < 0
	})
	sk := make([]any, len(skipped))
	for i, s := range skipped {
		sk[i] = s
	}
	doc := wlNewObj().set("version", 1).
		set("note", "LOD1/LOD2 of world `objects` geometries. key = `${batch.mesh}#${batch.positions_offset}` of world.json. levels = [null, LOD1|null, LOD2|null]; level vertices use the world pack layout (baked part matrices, int8 normals, uv0 detail UV, uv1 unwrap UV, slots = half2 by vertex byte offset); subsets[i].replaces = index into batch.subsets of the LOD0 subset it stands for (material, draw flag). distances = dbx LodDistance0..4 m; (inferred) LOD k from distances[k-1]; MinScreenArea and the meaning beyond the last level are (unverified).").
		set("args", wlNewObj().set("mode", mode)).set("world", world).set("bytes", len(pk.bin)).set("sha256", wlSha(pk.bin)).set("covered", len(keys)).
		set("meshes", sorted).set("skipped", sk)
	return pk.bin, wlStringify(doc) + "\n"
}

func wlBuild(src *cpSources, worldDir string, all bool, top int) (bin []byte, jsonText string, covered, skippedN, geoms int, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(cpErr); ok {
				err = fmt.Errorf("%s", string(e))
				return
			}
			panic(r)
		}
	}()
	wj, e1 := os.ReadFile(filepath.Join(worldDir, "world.json"))
	wb, e2 := os.ReadFile(filepath.Join(worldDir, "world.bin"))
	if e1 != nil {
		return nil, "", 0, 0, 0, e1
	}
	if e2 != nil {
		return nil, "", 0, 0, 0, e2
	}
	var world wlWorld
	if e := json.Unmarshal(wj, &world); e != nil {
		return nil, "", 0, 0, 0, fmt.Errorf("world.json: %v", e)
	}
	geometries := wlCollect(&world)
	sort.SliceStable(geometries, func(i, j int) bool {
		a, b := geometries[i], geometries[j]
		if d := b.weight - a.weight; d != 0 {
			return d < 0
		}
		return wlLocaleCompare(a.key, b.key) < 0
	})
	wanted := geometries
	if !all && top < len(wanted) {
		wanted = wanted[:top]
	}
	b := &wlBuilder{src: src, settings: map[string]*wlSettings{}, glbCache: map[string]*wlGlb{}}
	var entries []*wlEntry
	var skipped []*wlObj
	for _, g := range wanted {
		e, s := b.buildGeometry(g, &world, wb)
		if e != nil {
			entries = append(entries, e)
		} else {
			skipped = append(skipped, s)
		}
	}
	worldInfo := wlNewObj().set("json_sha256", wlSha(wj)).set("bin_sha256", wlSha(wb)).set("batches", len(world.Batches)).set("object_geometries", len(geometries))
	mode := "all"
	if !all {
		mode = fmt.Sprintf("top %d", top)
	}
	bin, jsonText = wlPack(entries, skipped, worldInfo, mode)
	return bin, jsonText, len(entries), len(skipped), len(geometries), nil
}

func runWorldLod(args []string) error {
	fs := flag.NewFlagSet("world-lod", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id")
	out := fs.String("out", "", "data root: reads <out>/fe/<map> and <out>/<map>/world, writes <out>/<map>/world-lod")
	fe := fs.String("fe", "", "export tree root (default <out>/fe/<map>)")
	world := fs.String("world", "", "world pack folder (default <out>/<map>/world)")
	to := fs.String("to", "", "output folder (default <out>/<map>/world-lod)")
	all := fs.Bool("all", false, "all geometries (default: --top 20)")
	top := fs.Int("top", 20, "the N geometries with the most LOD0 triangles x instances")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	if !*all && *top <= 0 {
		return fmt.Errorf("--top needs a positive number")
	}
	feRoot, worldDir, dest := *fe, *world, *to
	if feRoot == "" {
		feRoot = filepath.Join(*out, "fe", *mapName)
	}
	if worldDir == "" {
		worldDir = filepath.Join(*out, *mapName, "world")
	}
	if dest == "" {
		dest = filepath.Join(*out, *mapName, "world-lod")
	}
	t0 := time.Now()
	bin, js, covered, skipped, geoms, err := wlBuild(newCpSources(feRoot), worldDir, *all, *top)
	if err != nil {
		return fmt.Errorf("world-lod: %v", err)
	}
	files := []struct {
		name string
		data []byte
	}{{"lod.bin", bin}, {"lod.json", []byte(js)}}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		return err
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dest, f.name), f.data, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("world-lod: %s, %d of %d geometries covered, %d skipped; lod.bin %d B, lod.json %d B; %d ms\n", wlModeName(*all, *top), covered, geoms, skipped, len(bin), len(js), time.Since(t0).Milliseconds())
	return nil
}

func wlModeName(all bool, top int) string {
	if all {
		return "all"
	}
	return "top " + strconv.Itoa(top)
}

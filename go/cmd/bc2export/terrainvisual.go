package main

// Terrain step: VisualTerrain (parse_visual), layer derivation (derive_layers), layer masks, undergrowth, decal mesh tests.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

type vRec struct {
	shader, second, ug string
	first, tris        int
	bounds             [2][3]float64
	flag               int
}

type vBlock struct {
	tableOffset  int
	recs         []vRec
	nv, ni       int
	vOff, iOff   int
	zeroPadBytes int
}

type vItem struct {
	mesh, second, shader string
	params               [12]float64
	tail                 string
}

type vCombo struct {
	index     int
	patch, ug string
	a, b      int
	groups    [][]vItem
}

type vTile struct {
	bounds                        [2][3]float64
	pitch, border, slotsX, slotsY int
	grid                          int
	ids                           []uint16
	scale, patch                  []byte
	hf, atlas                     string
}

type visualT struct {
	tileCount   int
	blocks      []vBlock
	patchOffset int
	combos      []vCombo
	tiles       []vTile
}

type vReader struct {
	d   []byte
	pos int
}

func (r *vReader) u32() int {
	v := int(binary.LittleEndian.Uint32(r.d[r.pos:]))
	r.pos += 4
	return v
}

func (r *vReader) cstr() (string, error) {
	end := bytes.IndexByte(r.d[r.pos:], 0)
	if end < 0 {
		return "", errors.New("unterminated string")
	}
	s := string(r.d[r.pos : r.pos+end])
	r.pos += end + 1
	return s, nil
}

func (r *vReader) f32s(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = f32at(r.d, r.pos+4*i)
	}
	return out
}

// parseVisual is parse_visual(d): the whole file must be consumed.
func parseVisual(d []byte) (v *visualT, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("VisualTerrain: %v", r)
		}
	}()
	r := &vReader{d: d}
	v = &visualT{}
	v.tileCount = r.u32()
	for {
		count := int(binary.LittleEndian.Uint32(d[r.pos:]))
		head := d[min(r.pos+4, len(d)):min(r.pos+4+9, len(d))]
		wide := d[min(r.pos+4, len(d)):min(r.pos+80, len(d))]
		if string(head) != "Terrains/" || bytes.Contains(wide, []byte("PatchMaskShaders")) {
			break
		}
		r.pos += 4
		start := r.pos
		b := vBlock{}
		for k := 0; k < count; k++ {
			var rec vRec
			var e error
			if rec.shader, e = r.cstr(); e != nil {
				return nil, e
			}
			if rec.second, e = r.cstr(); e != nil {
				return nil, e
			}
			if rec.ug, e = r.cstr(); e != nil {
				return nil, e
			}
			rec.first = int(binary.LittleEndian.Uint32(d[r.pos:]))
			rec.tris = int(binary.LittleEndian.Uint32(d[r.pos+4:]))
			bb := make([]float64, 6)
			for i := range bb {
				bb[i] = f32at(d, r.pos+8+4*i)
			}
			copy(rec.bounds[0][:], bb[:3])
			copy(rec.bounds[1][:], bb[3:])
			rec.flag = int(binary.LittleEndian.Uint32(d[r.pos+32:]))
			r.pos += 36
			b.recs = append(b.recs, rec)
		}
		b.nv = int(binary.LittleEndian.Uint32(d[r.pos:]))
		vbytes := int(binary.LittleEndian.Uint32(d[r.pos+4:]))
		b.ni = int(binary.LittleEndian.Uint32(d[r.pos+8:]))
		r.pos += 12
		if vbytes != b.nv*28 {
			return nil, errors.New("decal vertex size is not 28")
		}
		b.vOff = r.pos
		r.pos += vbytes
		b.iOff = r.pos
		r.pos += b.ni * 4
		padStart := r.pos
		for binary.LittleEndian.Uint32(d[r.pos:]) == 0 {
			r.pos += 4
		}
		b.tableOffset = start - 4
		b.zeroPadBytes = r.pos - padStart
		v.blocks = append(v.blocks, b)
	}
	count := r.u32()
	v.patchOffset = r.pos
	for ci := 0; ci < count; ci++ {
		c := vCombo{index: ci}
		var e error
		if c.patch, e = r.cstr(); e != nil {
			return nil, e
		}
		if c.ug, e = r.cstr(); e != nil {
			return nil, e
		}
		c.a = int(binary.LittleEndian.Uint32(d[r.pos:]))
		c.b = int(binary.LittleEndian.Uint32(d[r.pos+4:]))
		groups := int(binary.LittleEndian.Uint32(d[r.pos+8:]))
		r.pos += 12
		for g := 0; g < groups; g++ {
			n := r.u32()
			var items []vItem
			for i := 0; i < n; i++ {
				var it vItem
				if it.mesh, e = r.cstr(); e != nil {
					return nil, e
				}
				if it.second, e = r.cstr(); e != nil {
					return nil, e
				}
				if it.shader, e = r.cstr(); e != nil {
					return nil, e
				}
				for k, f := range r.f32s(12) {
					it.params[k] = tCleanFloat(f)
				}
				it.tail = fmt.Sprintf("%x", d[r.pos+48:r.pos+50])
				r.pos += 50
				items = append(items, it)
			}
			c.groups = append(c.groups, items)
		}
		v.combos = append(v.combos, c)
	}
	nt := r.u32()
	for ti := 0; ti < nt; ti++ {
		var t vTile
		bb := r.f32s(6)
		copy(t.bounds[0][:], bb[:3])
		copy(t.bounds[1][:], bb[3:])
		t.pitch = int(binary.LittleEndian.Uint32(d[r.pos+24:]))
		t.border = int(binary.LittleEndian.Uint32(d[r.pos+28:]))
		t.slotsX = int(binary.LittleEndian.Uint32(d[r.pos+32:]))
		t.slotsY = int(binary.LittleEndian.Uint32(d[r.pos+36:]))
		n := int(binary.LittleEndian.Uint32(d[r.pos+40:]))
		r.pos += 44
		t.grid = n
		t.ids = tU16s(d[r.pos : r.pos+n*n*8])
		r.pos += n * n * 8
		t.scale = d[r.pos : r.pos+n*n*4]
		r.pos += n * n * 4
		if n2 := r.u32(); n2 != n {
			return nil, errors.New("tile grid size mismatch")
		}
		t.patch = d[r.pos : r.pos+n*n]
		r.pos += n * n
		var e error
		if t.hf, e = r.cstr(); e != nil {
			return nil, e
		}
		if t.atlas, e = r.cstr(); e != nil {
			return nil, e
		}
		v.tiles = append(v.tiles, t)
	}
	if r.pos != len(d) {
		return nil, fmt.Errorf("VisualTerrain parse stopped at %d of %d", r.pos, len(d))
	}
	return v, nil
}

// ---- layers

type layerCtx struct {
	order       []string
	nonLayers   []string
	comboTokens map[int][]string
	masked      map[string][]string // key: tokens joined by NUL
	atlasW      int
	centralLo   float64
	centralSize float64
}

func tkey(t []string) string { return strings.Join(t, "\x00") }

func (lc *layerCtx) maskedLayers(tokens []string) []string { return lc.masked[tkey(tokens)] }

func containsStr(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func indexStr(l []string, s string) int {
	for i, x := range l {
		if x == s {
			return i
		}
	}
	return -1
}

// splitByWordPairs is split_by_word_pairs(words, counts, limit): every set of adjacent word pairs whose gluing splits each name.
func splitByWordPairs(words [][]string, counts []int, limit int) [][][2]string {
	var pairs [][2]string
	seen := map[[2]string]bool{}
	for _, w := range words {
		for k := 0; k+1 < len(w); k++ {
			p := [2]string{w[k], w[k+1]}
			if !seen[p] {
				seen[p] = true
				pairs = append(pairs, p)
			}
		}
	}
	need := make([]int, len(words))
	for i, w := range words {
		need[i] = len(w) - counts[i]
		if need[i] < 0 {
			return nil
		}
	}
	uses := make([]map[[2]string]int, len(words))
	left := make([]int, len(words))
	for i, w := range words {
		uses[i] = map[[2]string]int{}
		for k := 0; k+1 < len(w); k++ {
			uses[i][[2]string{w[k], w[k+1]}]++
			left[i]++
		}
	}
	got := make([]int, len(words))
	var found [][][2]string
	var walk func(k int, chosen [][2]string)
	walk = func(k int, chosen [][2]string) {
		if len(found) >= limit {
			return
		}
		if k == len(pairs) {
			eq := true
			for i := range got {
				if got[i] != need[i] {
					eq = false
				}
			}
			if eq {
				c := append([][2]string(nil), chosen...)
				sort.Slice(c, func(i, j int) bool {
					if c[i][0] != c[j][0] {
						return c[i][0] < c[j][0]
					}
					return c[i][1] < c[j][1]
				})
				found = append(found, c)
			}
			return
		}
		p := pairs[k]
		type hit struct{ i, m int }
		var hits []hit
		for i, u := range uses {
			if u[p] > 0 {
				hits = append(hits, hit{i, u[p]})
			}
		}
		for _, glue := range []bool{false, true} {
			ok := true
			for _, h := range hits {
				left[h.i] -= h.m
				if glue {
					got[h.i] += h.m
				}
				if got[h.i] > need[h.i] || got[h.i]+left[h.i] < need[h.i] {
					ok = false
				}
			}
			if ok {
				if glue {
					walk(k+1, append(append([][2]string(nil), chosen...), p))
				} else {
					walk(k+1, chosen)
				}
			}
			for _, h := range hits {
				left[h.i] += h.m
				if glue {
					got[h.i] -= h.m
				}
			}
		}
	}
	walk(0, nil)
	return found
}

// deriveLayers is derive_layers(combos): the layer names, order and atlas-masked layers from the combinations alone.
func deriveLayers(combos []vCombo, lc *layerCtx) (*omap, error) {
	names := make([]string, len(combos))
	words := make([][]string, len(combos))
	for i, c := range combos {
		names[i] = rpart2(c.patch)
		words[i] = strings.Split(names[i], "_")
	}
	firstWords := map[string]bool{}
	for _, w := range words {
		firstWords[w[0]] = true
	}
	before := map[string]map[string]bool{}
	for _, w := range words {
		for k := 1; k < len(w); k++ {
			if before[w[k]] == nil {
				before[w[k]] = map[string]bool{}
			}
			before[w[k]][w[k-1]] = true
		}
	}
	var candidates []string
	for x, prev := range before {
		if !firstWords[x] && len(prev) == 1 {
			candidates = append(candidates, x)
		}
	}
	sort.Strings(candidates)
	split := func(glue map[string]bool) [][]string {
		var tokens [][]string
		for _, w := range words {
			out := []string{w[0]}
			for _, x := range w[1:] {
				if glue[x] {
					out[len(out)-1] += "_" + x
				} else {
					out = append(out, x)
				}
			}
			tokens = append(tokens, out)
		}
		return tokens
	}
	var valid [][]string
	for mask := 0; mask < 1<<uint(len(candidates)); mask++ {
		glue := map[string]bool{}
		var gl []string
		for k := range candidates {
			if mask>>uint(k)&1 == 1 {
				glue[candidates[k]] = true
				gl = append(gl, candidates[k])
			}
		}
		ok := true
		for i, t := range split(glue) {
			if len(t) != combos[i].a {
				ok = false
				break
			}
		}
		if ok {
			valid = append(valid, gl)
		}
	}
	var tokens [][]string
	var glued []string
	var pairRule [][2]string
	var pairStats *omap
	switch {
	case len(valid) == 0:
		counts := make([]int, len(combos))
		for i, c := range combos {
			counts[i] = c.a
		}
		solutions := splitByWordPairs(words, counts, 100000)
		pairSplit := func(rule map[[2]string]bool) [][]string {
			var out [][]string
			for _, w := range words {
				t := []string{w[0]}
				for k := 0; k+1 < len(w); k++ {
					if rule[[2]string{w[k], w[k+1]}] {
						t[len(t)-1] += "_" + w[k+1]
					} else {
						t = append(t, w[k+1])
					}
				}
				out = append(out, t)
			}
			return out
		}
		sizes := make([]int, len(solutions))
		for i, s := range solutions {
			rule := map[[2]string]bool{}
			for _, p := range s {
				rule[p] = true
			}
			distinct := map[string]bool{}
			for _, t := range pairSplit(rule) {
				for _, x := range t {
					distinct[x] = true
				}
			}
			sizes[i] = len(distinct)
		}
		minSize := 0
		if len(sizes) > 0 {
			minSize = sizes[0]
			for _, s := range sizes {
				minSize = min(minSize, s)
			}
		}
		var best [][][2]string
		for i, s := range solutions {
			if sizes[i] == minSize {
				best = append(best, s)
			}
		}
		if len(best) != 1 {
			return nil, fmt.Errorf("combination names: %d ways to split into u32_a layers (candidates %v), %d by word pairs, %d with the fewest layer names", len(valid), candidates, len(solutions), len(best))
		}
		pairRule = best[0]
		byCount := map[int]int{}
		var keys []int
		for _, s := range sizes {
			if byCount[s] == 0 {
				keys = append(keys, s)
			}
			byCount[s]++
		}
		sort.Ints(keys)
		bc := newOmap()
		for _, k := range keys {
			bc.set(strconv.Itoa(k), byCount[k])
		}
		pairStats = om("assignments_by_count", len(solutions), "fewest_layer_names", minSize, "assignments_by_layer_name_count", bc)
		rule := map[[2]string]bool{}
		for _, p := range pairRule {
			rule[p] = true
			glued = append(glued, p[0]+"_"+p[1])
		}
		tokens = pairSplit(rule)
	case len(valid) != 1:
		return nil, fmt.Errorf("combination names: %d ways to split into u32_a layers (candidates %v)", len(valid), candidates)
	default:
		glued = valid[0]
		g := map[string]bool{}
		for _, x := range glued {
			g[x] = true
		}
		tokens = split(g)
	}
	var seen []string
	for _, t := range tokens {
		for _, x := range t {
			if !containsStr(seen, x) {
				seen = append(seen, x)
			}
		}
	}
	edges := map[string]map[string]bool{}
	indeg := map[string]int{}
	for _, x := range seen {
		edges[x] = map[string]bool{}
	}
	for _, t := range tokens {
		for i := range t {
			for j := i + 1; j < len(t); j++ {
				if !edges[t[i]][t[j]] {
					edges[t[i]][t[j]] = true
					indeg[t[j]]++
				}
			}
		}
	}
	var order []string
	var ready []string
	for _, x := range seen {
		if indeg[x] == 0 {
			ready = append(ready, x)
		}
	}
	for len(ready) > 0 {
		bi := 0
		for i, x := range ready {
			if indexStr(seen, x) < indexStr(seen, ready[bi]) {
				bi = i
			}
		}
		x := ready[bi]
		ready = append(ready[:bi], ready[bi+1:]...)
		order = append(order, x)
		var ys []string
		for y := range edges[x] {
			ys = append(ys, y)
		}
		sort.Slice(ys, func(i, j int) bool { return indexStr(seen, ys[i]) < indexStr(seen, ys[j]) })
		for _, y := range ys {
			indeg[y]--
			if indeg[y] == 0 {
				ready = append(ready, y)
			}
		}
	}
	if len(order) != len(seen) {
		return nil, errors.New("layer order has a cycle")
	}
	var unordered []any
	{
		type pr struct{ a, b string }
		var prs []pr
		for _, a := range seen {
			for _, b := range seen {
				if a < b && !edges[a][b] && !edges[b][a] {
					prs = append(prs, pr{a, b})
				}
			}
		}
		sort.Slice(prs, func(i, j int) bool {
			if prs[i].a != prs[j].a {
				return prs[i].a < prs[j].a
			}
			return prs[i].b < prs[j].b
		})
		for _, p := range prs {
			unordered = append(unordered, []string{p.a, p.b})
		}
	}
	type multiRow struct {
		t []string
		b int
	}
	var multi []multiRow
	for i, t := range tokens {
		if len(t) > 1 {
			multi = append(multi, multiRow{t, combos[i].b})
		}
	}
	var solutions [][]string
	for mask := 0; mask < 1<<uint(len(order)); mask++ {
		U := map[string]bool{}
		for k := range order {
			if mask>>uint(k)&1 == 1 {
				U[order[k]] = true
			}
		}
		ok := true
		for _, m := range multi {
			n := 0
			for _, x := range m.t {
				if !U[x] {
					n++
				}
			}
			if n != m.b {
				ok = false
				break
			}
		}
		if ok {
			var s []string
			for _, x := range order {
				if U[x] {
					s = append(s, x)
				}
			}
			solutions = append(solutions, s)
		}
	}
	singles := newOmap()
	for i, t := range tokens {
		if len(t) == 1 {
			singles.set(t[0], combos[i].b)
		}
	}
	status := "ambiguous"
	switch len(solutions) {
	case 1:
		status = "unique"
	case 0:
		status = "none"
	}
	unmasked := []string{}
	if len(solutions) > 0 {
		unmasked = solutions[0]
	}
	if len(solutions) > 1 {
		for _, s := range solutions {
			if len(s) < len(unmasked) {
				unmasked = s
			}
		}
	}
	lc.order = order
	lc.nonLayers = unmasked
	lc.comboTokens = map[int][]string{}
	lc.masked = map[string][]string{}
	for i, t := range tokens {
		lc.comboTokens[combos[i].index] = t
	}
	for i, t := range tokens {
		if len(t) == 1 && combos[i].b == 0 {
			lc.masked[tkey(t)] = []string{}
		} else {
			m := []string{}
			for _, x := range t {
				if !containsStr(unmasked, x) {
					m = append(m, x)
				}
			}
			lc.masked[tkey(t)] = m
		}
	}
	mismatch := []string{}
	for i, t := range tokens {
		if len(lc.masked[tkey(t)]) != combos[i].b {
			mismatch = append(mismatch, names[i])
		}
	}
	sortedGlued := append([]string{}, glued...)
	sort.Strings(sortedGlued)
	if unordered == nil {
		unordered = []any{}
	}
	var solOut []any
	for _, s := range solutions {
		solOut = append(solOut, append([]string{}, s...))
	}
	if solOut == nil {
		solOut = []any{}
	}
	out := om("layers", append([]string{}, order...), "glued_words", sortedGlued, "names_split_into_u32_a", len(names), "combinations", len(names),
		"unordered_pairs", unordered, "unmasked_solutions", solOut, "unmasked_status", status, "unmasked_used", append([]string{}, unmasked...),
		"single_layer_combinations_u32_b", singles, "single_layer_rule", "a single-layer combination with u32_b = 0 has no masked layer",
		"combinations_where_masked_count_differs_from_u32_b", mismatch)
	if pairRule != nil {
		out.set("glue_rule", "word pairs: no single-word glue splits every name, so each adjacent word pair is glued or not, the same in every name; "+
			"of the assignments that split every name into u32_a layers, the only one with the fewest distinct layer names is used "+
			"(glued_words lists the glued pairs)")
		out.set("glue_rule_numbers", pairStats)
	}
	return out, nil
}

// ---- layer decals, tests

// layerDecals is layer_decals(decal_rows): layer -> decal name; given wins.
func layerDecals(given map[string]string, rows []*omap, lc *layerCtx, source map[string]string) map[string]string {
	if len(given) > 0 {
		return given
	}
	out := map[string]string{}
	for _, layer := range lc.order {
		var hit *omap
		how := "decal Name"
		isPPM := func(f *omap) bool {
			v, ok := f.get("MaskPixelsPerMeter")
			if !ok {
				return false
			}
			switch t := v.(type) {
			case int:
				return t != 0
			case float64:
				return t != 0
			}
			return false
		}
		for _, f := range rows {
			if isPPM(f) && strings.EqualFold(pyStrOf(f.mustGet("Name")), layer) {
				hit = f
				break
			}
		}
		if hit == nil {
			how = "decal material folder"
			for _, f := range rows {
				if mn, _ := f.mustGet("material_name").(string); isPPM(f) && strings.EqualFold(mn, layer) {
					hit = f
					break
				}
			}
		}
		if hit != nil {
			out[layer] = pyStrOf(hit.mustGet("Name"))
			source[layer] = how
		} else {
			source[layer] = "no decal with this Name or material folder: open item"
		}
	}
	return out
}

func tileBlockLayers(lc *layerCtx, v *visualT) [][]string {
	out := make([][]string, len(v.combos))
	for i, c := range v.combos {
		out[i] = lc.comboTokens[c.index]
	}
	return out
}

// layerTests is layer_tests(visual, decal_rows, atlas).
func layerTests(v *visualT, decalRows []*omap, lc *layerCtx, given map[string]string, source map[string]string) *omap {
	tile := v.tiles[0]
	n := tile.grid
	layers := tileBlockLayers(lc, v)
	used := newOcount[int]()
	for _, p := range tile.patch {
		used.add(int(p), 1)
	}
	okTiles, okScale := 0, 0
	perScale := map[string]*ocount[int]{}
	var perScaleKeys []string
	perID := map[int]map[string]bool{}
	disagree := newOcount[string]()
	for i := 0; i < n*n; i++ {
		L := layers[tile.patch[i]]
		masked := lc.maskedLayers(L)
		ids := tile.ids[4*i : 4*i+4]
		sc := tile.scale[4*i : 4*i+4]
		nid, nsc := 0, 0
		for k := 0; k < 4; k++ {
			nid += b2i(ids[k] != 0)
			nsc += b2i(sc[k] != 0)
		}
		okTiles += b2i(nid == len(masked))
		okScale += b2i(nsc == len(masked))
		if nid != len(masked) {
			disagree.add(strings.Join(L, "_")+fmt.Sprintf(": masked by u32_b %d, nonzero atlas ids %d", len(masked), nid), 1)
		}
		for j, l := range masked {
			if perScale[l] == nil {
				perScale[l] = newOcount[int]()
				perScaleKeys = append(perScaleKeys, l)
			}
			perScale[l].add(int(sc[j]), 1)
			id := int(ids[j])
			if perID[id] == nil {
				perID[id] = map[string]bool{}
			}
			perID[id][l] = true
		}
	}
	ppm := layerDecals(given, decalRows, lc, source)
	byName := map[string]*omap{}
	for _, f := range decalRows {
		byName[pyStrOf(f.mustGet("Name"))] = f
	}
	svp := newOmap()
	for _, l := range perScaleKeys {
		cnt := perScale[l]
		name, hasName := ppm[l]
		d := byName[name]
		if !hasName {
			d = nil
		}
		cells := newOmap()
		for _, k := range cnt.keys {
			cells.set(strconv.Itoa(k), cnt.n[k])
		}
		var decalV, ppmV, expected any
		if hasName {
			decalV = name
		}
		if d != nil {
			ppmV = d.mustGet("MaskPixelsPerMeter")
			expected = pyRoundInt(float64(64) / toF(d.mustGet("MaskPixelsPerMeter")) / (lc.centralSize / float64(n)))
		}
		row := om("cells_per_tile", cells, "dbx_decal", decalV, "dbx_MaskPixelsPerMeter", ppmV, "expected_64px_over_ppm_over_cell_m", expected)
		if how, ok := source[l]; ok {
			row.set("dbx_decal_match", how)
		}
		svp.set(l, row)
	}
	aligned := newOmap()
	for _, l := range perScaleKeys {
		block := perScale[l].mostCommon(1)[0]
		pos := map[[2]int]int{}
		conflict, cells := 0, 0
		for r := 0; r < n; r++ {
			for c := 0; c < n; c++ {
				i := r*n + c
				L := lc.maskedLayers(layers[tile.patch[i]])
				if k := indexStr(L, l); k >= 0 {
					t := int(tile.ids[4*i+k])
					key := [2]int{r / block, c / block}
					cells++
					if cur, ok := pos[key]; !ok {
						pos[key] = t
					} else if cur != t {
						conflict++
					}
				}
			}
		}
		aligned.set(l, om("cells", cells, "cells_with_another_tile_in_same_aligned_block", conflict, "cells_per_tile", block))
	}
	multi, idMax := 0, -1
	for k, s := range perID {
		if len(s) > 1 {
			multi++
		}
		idMax = max(idMax, k)
	}
	var hist []any
	for _, k := range used.mostCommon(8) {
		hist = append(hist, []int{k, used.n[k]})
	}
	usedMax := 0
	for _, k := range used.keys {
		usedMax = max(usedMax, k)
	}
	out := om("cells", n*n, "tile_id_count_equals_masked_layers", okTiles, "scale_count_equals_masked_layers", okScale,
		"atlas_ids_used_by_more_than_one_layer", multi, "atlas_id_max", idMax, "scale_vs_dbx_ppm", svp, "tile_blocks", aligned,
		"patch_index_max", usedMax, "patch_index_histogram_top", hist)
	if len(disagree.keys) > 0 {
		o := newOmap()
		for _, k := range disagree.mostCommon(0) {
			o.set(k, disagree.n[k])
		}
		o.set("note", "masks follow u32_b: such cells stay 0 in the layer mask. Which source is right is not established.")
		out.set("cells_where_u32_b_and_tile_table_disagree", o)
	}
	return out
}

// rebuildLayer is rebuild_layer: the world mask of one layer on the central tile.
func rebuildLayer(v *visualT, layer string, atlas []byte, lc *layerCtx, flipRow bool) ([]byte, int, int, int) {
	tile := v.tiles[0]
	n := tile.grid
	layers := tileBlockLayers(lc, v)
	hist := newOcount[int]()
	for i := 0; i < n*n; i++ {
		L := lc.maskedLayers(layers[tile.patch[i]])
		if k := indexStr(L, layer); k >= 0 {
			hist.add(int(tile.scale[4*i+k]), 1)
		}
	}
	cellsPerTile := hist.mostCommon(1)[0]
	perCell := 64 / cellsPerTile
	width := n * perCell
	out := make([]byte, width*width)
	pitch, slotsX := tile.pitch, tile.slotsX
	aw := lc.atlasW
	for r := 0; r < n; r++ {
		for c := 0; c < n; c++ {
			i := r*n + c
			L := lc.maskedLayers(layers[tile.patch[i]])
			k := indexStr(L, layer)
			if k < 0 {
				continue
			}
			t := int(tile.ids[4*i+k])
			sx, sy := t%slotsX, t/slotsX
			u0, v0 := (c%cellsPerTile)*perCell, (r%cellsPerTile)*perCell
			for j := 0; j < perCell; j++ {
				vv := v0 + j
				if flipRow {
					vv = 63 - (v0 + j)
				}
				row := sy*pitch + 1 + vv
				col := sx*pitch + 1 + u0
				copy(out[(r*perCell+j)*width+c*perCell:(r*perCell+j)*width+(c+1)*perCell], atlas[row*aw+col:row*aw+col+perCell])
			}
		}
	}
	return out, width, cellsPerTile, perCell
}

// maskVsMaterial is mask_vs_material(mask, width, grid, flip).
func maskVsMaterial(mask []byte, width int, grid *materialGrid, flip bool, lc *layerCtx) (under, rest *ocount[int]) {
	under, rest = newOcount[int](), newOcount[int]()
	px := lc.centralSize / float64(width)
	for j := 0; j < width; j++ {
		z := lc.centralLo + (float64(j)+0.5)*px
		rowIdx := j
		if flip {
			rowIdx = width - 1 - j
		}
		for i := 0; i < width; i++ {
			x := lc.centralLo + (float64(i)+0.5)*px
			v := grid.world(x, z)
			if mask[rowIdx*width+i] >= 128 {
				under.add(v, 1)
			} else {
				rest.add(v, 1)
			}
		}
	}
	return
}

// visualMeshTests is visual_mesh_tests(d, visual, query).
func visualMeshTests(d []byte, v *visualT, query heightQuery) []any {
	var out []any
	for _, b := range v.blocks {
		nv, ni := b.nv, b.ni
		pos := make([][3]float64, nv)
		for k := 0; k < nv; k++ {
			for a := 0; a < 3; a++ {
				pos[k][a] = f32at(d, b.vOff+28*k+4*a)
			}
		}
		var heights []float64
		for k := 0; k < nv; k += 3 {
			if h, ok := query(pos[k][0], pos[k][2]); ok {
				heights = append(heights, pos[k][1]-h)
			}
		}
		indices := make([]int, ni)
		maxIdx := 0
		for k := range indices {
			indices[k] = int(binary.LittleEndian.Uint32(d[b.iOff+4*k:]))
			maxIdx = max(maxIdx, indices[k])
		}
		inBounds, covered := 0, 0
		for _, rec := range b.recs {
			lo, hi := rec.bounds[0], rec.bounds[1]
			covered += rec.tris * 3
			end := min(rec.first+rec.tris*3, len(indices))
			for k := rec.first; k < end; k += 9 {
				p := pos[indices[k]]
				inBounds += b2i(lo[0]-1e-3 <= p[0] && p[0] <= hi[0]+1e-3 && lo[2]-1e-3 <= p[2] && p[2] <= hi[2]+1e-3)
			}
		}
		contiguous := true
		for k := 0; k+1 < len(b.recs); k++ {
			if b.recs[k].first+b.recs[k].tris*3 != b.recs[k+1].first {
				contiguous = false
			}
		}
		total, sumTris := 0, 0
		for _, r := range b.recs {
			total += max(1, r.tris/3+b2i(r.tris%3 > 0))
			sumTris += r.tris
		}
		sh := newOcount[string]()
		for _, r := range b.recs {
			sh.add(rpart2(r.shader), 1)
		}
		keys := append([]string(nil), sh.keys...)
		sort.Strings(keys)
		var shaders []any
		for _, k := range keys {
			shaders = append(shaders, []any{k, sh.n[k]})
		}
		if shaders == nil {
			shaders = []any{}
		}
		out = append(out, om("records", len(b.recs), "vertices", nv, "indices", ni, "triangles", ni/3, "records_cover_all_indices", covered == ni,
			"records_contiguous", contiguous, "sum_record_triangles", sumTris, "max_index_lt_vertices", maxIdx < nv,
			"zero_padding_bytes", b.zeroPadBytes, "sampled_vertices_inside_record_bounds_xz", inBounds, "sampled_vertices", total,
			"vertex_y_minus_terrain_m", tStats(heights, 3), "shaders", shaders))
	}
	return out
}

// undergrowthData is undergrowth(visual, tile, store): the JSON and the cell masks (path -> png pixels).
type ugMask struct {
	mesh   string
	pixels []byte
	n      int
}

func undergrowthData(v *visualT, lc *layerCtx, assets []string, layersDir string, rel func(string) string) (*omap, []ugMask) {
	combos := v.combos
	layers := tileBlockLayers(lc, v)
	type grp struct {
		meshes []string
		combos [][]string
		params map[string]map[string]vVariant
		pkeys  []string
	}
	var order []string
	groups := map[string]*grp{}
	for ci, c := range combos {
		for _, items := range c.groups {
			var key []string
			for _, it := range items {
				key = append(key, rpart2(it.mesh))
			}
			sort.Strings(key)
			k := strings.Join(key, "\x00")
			g := groups[k]
			if g == nil {
				g = &grp{meshes: key, params: map[string]map[string]vVariant{}}
				groups[k] = g
				order = append(order, k)
			}
			g.combos = append(g.combos, layers[ci])
			for _, it := range items {
				m := rpart2(it.mesh)
				if g.params[m] == nil {
					g.params[m] = map[string]vVariant{}
					g.pkeys = append(g.pkeys, m)
				}
				vr := vVariant{it.params, it.shader, it.tail}
				g.params[m][vr.key()] = vr
			}
		}
	}
	tests := newOmap()
	var rows []any
	for _, k := range order {
		g := groups[k]
		name := strings.Join(g.meshes, ",")
		withGroup := map[string]bool{}
		for _, l := range g.combos {
			withGroup[tkey(l)] = true
		}
		verdict := newOmap()
		var exact []string
		for _, layer := range lc.order {
			has := map[string]bool{}
			for _, l := range layers {
				if containsStr(l, layer) {
					has[tkey(l)] = true
				}
			}
			both, without := 0, 0
			for h := range has {
				if withGroup[h] {
					both++
				}
			}
			for w := range withGroup {
				if !has[w] {
					without++
				}
			}
			verdict.set(layer, om("combos_with_layer", len(has), "of_them_with_group", both, "group_combos_without_layer", without))
			if without == 0 && both == len(has) {
				exact = append(exact, layer)
			}
		}
		if exact == nil {
			exact = []string{}
		}
		tests.set(name, om("group_present_exactly_when_layer_present", exact, "per_layer", verdict))
		sortedMeshes := append([]string(nil), g.pkeys...)
		sort.Strings(sortedMeshes)
		var meshes []any
		for _, m := range sortedMeshes {
			vs := make([]vVariant, 0, len(g.params[m]))
			for _, x := range g.params[m] {
				vs = append(vs, x)
			}
			sort.Slice(vs, func(i, j int) bool { return vs[i].less(vs[j]) })
			var variants []any
			for _, x := range vs {
				variants = append(variants, om("params_raw", append([]float64(nil), x.params[:]...), "shader", x.shader, "tail_bytes", x.tail))
			}
			meshes = append(meshes, om("mesh", m, "variants", variants))
		}
		rows = append(rows, om("meshes", meshes, "combination_count", len(g.combos), "present_exactly_when_layer_present", exact))
	}
	tile := v.tiles[0]
	n := tile.grid
	masks := map[string]map[int]bool{}
	var maskKeys []string
	for ci, c := range combos {
		for _, items := range c.groups {
			for _, it := range items {
				m := rpart2(it.mesh)
				if masks[m] == nil {
					masks[m] = map[int]bool{}
					maskKeys = append(maskKeys, m)
				}
				masks[m][ci] = true
			}
		}
	}
	outMasks := newOmap()
	var pngs []ugMask
	for _, mesh := range maskKeys {
		allowed := masks[mesh]
		pixels := make([]byte, n*n)
		cnt := 0
		for i := 0; i < n*n; i++ {
			if allowed[int(tile.patch[i])] {
				pixels[i] = 255
				cnt++
			}
		}
		pngs = append(pngs, ugMask{mesh, pixels, n})
		outMasks.set(mesh, om("file", rel(path.Join(layersDir, "undergrowth", mesh+".png")), "cells_allowed", cnt, "cells", n*n, "cell_m", lc.centralSize/float64(n)))
	}
	ugSet := map[string]bool{}
	for _, c := range combos {
		if c.ug != "" {
			ugSet[c.ug] = true
		}
	}
	var ugs []string
	for s := range ugSet {
		ugs = append(ugs, s)
	}
	sort.Strings(ugs)
	if ugs == nil {
		ugs = []string{}
	}
	if rows == nil {
		rows = []any{}
	}
	return om("assets", assets, "groups", rows, "group_vs_layer_tests", tests, "cell_masks", outMasks, "ug_mask_shaders", ugs,
		"note", "params_raw meanings are not established; ug mask shader partitions are not in the archives. Masks are per 16 m cell of the central tile, row z, column x; 8-bit, 255 = combination lists the mesh; not a density."), pngs
}

type vVariant struct {
	params [12]float64
	shader string
	tail   string
}

func (v vVariant) key() string { return fmt.Sprint(v.params, "|", v.shader, "|", v.tail) }

func (v vVariant) less(o vVariant) bool {
	for i := range v.params {
		if v.params[i] != o.params[i] {
			return v.params[i] < o.params[i]
		}
	}
	if v.shader != o.shader {
		return v.shader < o.shader
	}
	return v.tail < o.tail
}

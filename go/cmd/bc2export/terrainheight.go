package main

// Terrain step: heightfield tiles and their tests (Height, tree_test, decode_mask, pyramid_tests, seam_tests, contact_test, mask_tests).

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
)

const heightHeaderLen = 0x31

type tHeight struct {
	name, stem                           string
	data                                 []byte
	lo, hi                               [3]float64
	res, levels, pyrLevels, gap24, gap28 int
	gap2c, maskSection, need             int
	samples                              []uint16
	suffix                               []byte
	dx, dz, dy                           float64
}

func f32at(d []byte, off int) float64 {
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(d[off:])))
}

func newHeight(name string, data []byte) (*tHeight, error) {
	if len(data) < heightHeaderLen {
		return nil, fmt.Errorf("%s: too short", name)
	}
	t := &tHeight{name: name, data: data}
	t.stem = strings.TrimSuffix(name[strings.LastIndex(name, "/")+1:], ".res")
	for k := 0; k < 3; k++ {
		t.lo[k] = f32at(data, 4*k)
		t.hi[k] = f32at(data, 12+4*k)
	}
	u := func(off int) int { return int(binary.LittleEndian.Uint32(data[off:])) }
	t.res, t.levels, t.pyrLevels, t.gap24, t.gap28 = u(0x18), u(0x1c), u(0x20), u(0x24), u(0x28)
	t.gap2c = int(data[0x2c])
	t.maskSection = u(0x2d)
	t.need = heightHeaderLen + 2*t.res*t.res
	if t.need > len(data) {
		return nil, fmt.Errorf("%s: too short", name)
	}
	t.samples = make([]uint16, t.res*t.res)
	for i := range t.samples {
		t.samples[i] = binary.LittleEndian.Uint16(data[heightHeaderLen+2*i:])
	}
	t.suffix = data[t.need:]
	t.dx = (t.hi[0] - t.lo[0]) / float64(t.res)
	t.dz = (t.hi[2] - t.lo[2]) / float64(t.res)
	t.dy = (t.hi[1] - t.lo[1]) / 65535
	return t, nil
}

func (t *tHeight) y(col, row int) float64 {
	return t.lo[1] + float64(float64(t.samples[row*t.res+col])*t.dy)
}

func (t *tHeight) treeBytes() int { return 4 * (pow4(t.levels) - 1) / 3 }

func pow4(n int) int { return 1 << (2 * uint(n)) }

func tU16s(b []byte) []uint16 {
	out := make([]uint16, len(b)/2)
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return out
}

func (t *tHeight) tree() []uint16 {
	return tU16s(t.suffix[t.maskSection : t.maskSection+t.treeBytes()])
}

func (t *tHeight) pyramidSizes() []int {
	if t.pyrLevels == 0 {
		return nil
	}
	out := []int{2}
	for k := 1; k < t.pyrLevels; k++ {
		out = append(out, 1<<uint(k)+1)
	}
	return out
}

func (t *tHeight) pyramid() map[int][]uint16 {
	all := tU16s(t.suffix[t.maskSection+t.treeBytes():])
	grids := map[int][]uint16{}
	pos := 0
	for _, size := range t.pyramidSizes() {
		grids[size] = all[pos : pos+size*size]
		pos += size * size
	}
	return grids
}

func (t *tHeight) covers(x, z float64) bool {
	return t.lo[0] <= x && x <= t.hi[0] && t.lo[2] <= z && z <= t.hi[2]
}

// heightAt is export_terrain.Tile.height with the given cell sizes.
func (t *tHeight) heightAt(x, z, dx, dz float64) float64 {
	fx := math.Min(math.Max((x-t.lo[0])/dx, 0.0), float64(t.res)-1.0)
	fz := math.Min(math.Max((z-t.lo[2])/dz, 0.0), float64(t.res)-1.0)
	col := min(int(fx), t.res-2)
	row := min(int(fz), t.res-2)
	u, v := fx-float64(col), fz-float64(row)
	a, b, c, d := t.y(col, row), t.y(col+1, row), t.y(col, row+1), t.y(col+1, row+1)
	if u >= v {
		return a + float64((b-a)*u) + float64((d-b)*v)
	}
	return a + float64((c-a)*v) + float64((d-c)*u)
}

// tileQuery is tile_query(): the height from the covering tile with the smallest cell. stretched uses extent/(res-1).
func tileQuery(tiles []*tHeight, stretched bool) heightQuery {
	cell := func(t *tHeight) (float64, float64) {
		if stretched {
			return (t.hi[0] - t.lo[0]) / float64(t.res-1), (t.hi[2] - t.lo[2]) / float64(t.res-1)
		}
		return t.dx, t.dz
	}
	return func(x, z float64) (float64, bool) {
		var best *tHeight
		var bdx, bdz float64
		for _, t := range tiles {
			if t.covers(x, z) {
				dx, dz := cell(t)
				if best == nil || dx < bdx {
					best, bdx, bdz = t, dx, dz
				}
			}
		}
		if best == nil {
			return 0, false
		}
		return best.heightAt(x, z, bdx, bdz), true
	}
}

// treeTest is tree_test(tile).
func treeTest(t *tHeight) *omap {
	tree := t.tree()
	res, levels := t.res, t.levels
	leaf := 1 << uint(levels-1)
	span := res / leaf
	mins, maxs := make([]int, leaf*leaf), make([]int, leaf*leaf)
	for gr := 0; gr < leaf; gr++ {
		r0, r1 := gr*span, min((gr+1)*span+1, res)
		for gc := 0; gc < leaf; gc++ {
			lo, hi := 70000, -1
			c0, c1 := gc*span, min((gc+1)*span+1, res)
			for row := r0; row < r1; row++ {
				for _, s := range t.samples[row*res+c0 : row*res+c1] {
					lo, hi = min(lo, int(s)), max(hi, int(s))
				}
			}
			mins[gr*leaf+gc], maxs[gr*leaf+gc] = lo, hi
		}
	}
	matched, total := 0, 0
	var perLevel []any
	grid := leaf
	lm, lx := mins, maxs
	for level := levels - 1; level >= 0; level-- {
		start := (pow4(level) - 1) / 3
		ok := 0
		for i := 0; i < grid*grid; i++ {
			if int(tree[2*(start+i)]) == lm[i] && int(tree[2*(start+i)+1]) == lx[i] {
				ok++
			}
		}
		perLevel = append(perLevel, om("level", level, "grid", grid, "exact", ok, "nodes", grid*grid))
		matched += ok
		total += grid * grid
		if grid > 1 {
			half := grid / 2
			nm, nx := make([]int, half*half), make([]int, half*half)
			for r := 0; r < half; r++ {
				for c := 0; c < half; c++ {
					idx := []int{(2*r)*grid + 2*c, (2*r)*grid + 2*c + 1, (2*r+1)*grid + 2*c, (2*r+1)*grid + 2*c + 1}
					mn, mx := lm[idx[0]], lx[idx[0]]
					for _, k := range idx {
						mn, mx = min(mn, lm[k]), max(mx, lx[k])
					}
					nm[r*half+c], nx[r*half+c] = mn, mx
				}
			}
			lm, lx, grid = nm, nx, half
		}
	}
	for i, j := 0, len(perLevel)-1; i < j; i, j = i+1, j-1 {
		perLevel[i], perLevel[j] = perLevel[j], perLevel[i]
	}
	return om("exact", matched, "nodes", total, "per_level", perLevel)
}

// decodeMask is decode_mask(tile): the 8-bit section A and its structure numbers.
func decodeMask(t *tHeight) ([]byte, *omap, error) {
	res := t.res
	sfx := t.suffix
	table := make([]int, res)
	for i := range table {
		table[i] = int(binary.LittleEndian.Uint32(sfx[4*i:]))
	}
	base := 4 * res
	out := make([]byte, 0, res*res)
	highBits, runs, end := 0, 0, 0
	contiguous := true
	for row := 0; row < res; row++ {
		pos := base + table[row]*2
		if end != 0 && pos != end {
			contiguous = false
		}
		got := 0
		for got < res {
			run := int(binary.LittleEndian.Uint16(sfx[pos:]))
			value := int(binary.LittleEndian.Uint16(sfx[pos+2:]))
			pos += 4
			if run == 0 {
				return nil, nil, fmt.Errorf("zero run in mask row %d", row)
			}
			for k := 0; k < run; k++ {
				out = append(out, byte(value&255))
			}
			if value > 255 {
				highBits++
			}
			got += run
			runs++
		}
		if got != res {
			return nil, nil, fmt.Errorf("mask row %d decodes to %d", row, got)
		}
		end = pos
	}
	return out, om("rows_exact", res, "runs", runs, "values_above_255", highBits, "contiguous_rows", contiguous,
		"end_offset", end, "section_bytes", t.maskSection, "padding_after_rows", hex.EncodeToString(sfx[end:t.maskSection])), nil
}

// tObject is the part of an objects.json row the terrain tests read.
type tObject struct {
	category, asset string
	pos             [3]float64
	lo, hi          [3]float64
}

// contactTest is contact_test(query, objects).
func contactTest(query heightQuery, objects []tObject) *omap {
	out := newOmap()
	groups := []struct {
		label  string
		wanted func(o *tObject) bool
	}{
		{"vegetation", func(o *tObject) bool { return o.category == "vegetation" }},
		{"trees", func(o *tObject) bool {
			return strings.Contains(o.asset, "PalmTree") || strings.Contains(o.asset, "/Trees/")
		}},
	}
	for _, g := range groups {
		var diffs []float64
		for i := range objects {
			o := &objects[i]
			if g.wanted(o) {
				if h, ok := query(o.pos[0], o.pos[2]); ok {
					diffs = append(diffs, o.pos[1]-h)
				}
			}
		}
		sort.Float64s(diffs)
		if len(diffs) == 0 {
			out.set(g.label, om("n", 0))
			continue
		}
		within := 0
		for _, d := range diffs {
			if math.Abs(d) <= 1 {
				within++
			}
		}
		out.set(g.label, om("n", len(diffs), "median", pyRound(medianFloats(diffs), 4), "p05", pyRound(diffs[len(diffs)/20], 3),
			"p95", pyRound(diffs[len(diffs)*19/20], 3), "within_1m", pyRound(float64(within)/float64(len(diffs)), 4)))
	}
	return out
}

func isBuilding(asset string) bool {
	return strings.Contains(asset, "/Buildings/") || strings.Contains(asset, "/buildings/") || strings.Contains(asset, "/Building")
}

// maskTests is mask_tests(mask, objects) with the central tile corner centralLo.
func maskTests(mask []byte, objects []tObject, centralLo float64) *omap {
	res := int(math.Sqrt(float64(len(mask))))
	for res*res > len(mask) {
		res--
	}
	for (res+1)*(res+1) <= len(mask) {
		res++
	}
	cell := func(x, z float64) (int, bool) {
		col, row := int(x-centralLo), int(z-centralLo)
		if 0 <= col && col < res && 0 <= row && row < res {
			return int(mask[row*res+col]), true
		}
		return 0, false
	}
	var hist [256]int
	for _, v := range mask {
		hist[v]++
	}
	out := om("cells", res*res, "value_255", hist[255], "value_0", hist[0], "values_1_254", res*res-hist[255]-hist[0])
	type grp struct{ hit, tot, n int }
	var order []string
	groups := map[string]*grp{}
	for i := range objects {
		o := &objects[i]
		var key string
		switch {
		case o.category == "vegetation":
			key = "vegetation"
		case o.category != "objects":
			continue
		case isBuilding(o.asset):
			key = "buildings"
		default:
			key = "other_objects"
		}
		hit, tot := 0, 0
		for x := o.lo[0]; x <= o.hi[0]; x += 2.0 {
			for z := o.lo[2]; z <= o.hi[2]; z += 2.0 {
				if v, ok := cell(x, z); ok {
					tot++
					hit += b2i(v < 128)
				}
			}
		}
		if tot > 0 {
			g := groups[key]
			if g == nil {
				g = &grp{}
				groups[key] = g
				order = append(order, key)
			}
			g.hit += hit
			g.tot += tot
			g.n++
		}
	}
	fp := newOmap()
	for _, k := range order {
		g := groups[k]
		fp.set(k, om("objects", g.n, "cells", g.tot, "fraction", pyRound(float64(g.hit)/float64(g.tot), 4)))
	}
	out.set("footprint_cells_below_128", fp)
	below := 0
	for k := 0; k < 128; k++ {
		below += hist[k]
	}
	out.set("all_cells_below_128", pyRound(float64(below)/float64(res*res), 4))
	hit, tot := 0, 0
	for i := range objects {
		o := &objects[i]
		if !isBuilding(o.asset) || o.category != "objects" {
			continue
		}
		for x := o.lo[0]; x <= o.hi[0]; x += 2.0 {
			for z := o.lo[2]; z <= o.hi[2]; z += 2.0 {
				col, row := int(x-centralLo), int(-centralLo-z)
				if 0 <= col && col < res && 0 <= row && row < res {
					tot++
					hit += b2i(mask[row*res+col] < 128)
				}
			}
		}
	}
	if tot > 0 {
		out.set("control_buildings_with_mask_mirrored_in_z", pyRound(float64(hit)/float64(tot), 4))
	} else {
		out.set("control_buildings_with_mask_mirrored_in_z", nil)
	}
	return out
}

// pyramidTests is pyramid_tests(tile).
func pyramidTests(t *tHeight) (*omap, map[int][]uint16) {
	grids := t.pyramid()
	sizes := t.pyramidSizes()
	total := 0
	for _, s := range sizes {
		total += s * s
	}
	out := om("sizes", sizes, "total_u16", total)
	res := t.res
	sample := func(c, r int) int { return int(t.samples[min(r, res-1)*res+min(c, res-1)]) }
	against := newOmap()
	for _, size := range sizes {
		step := res / (size - 1)
		g := grids[size]
		diffs := make([]int, 0, size*size)
		ab := make([]int, 0, size*size)
		for r := 0; r < size; r++ {
			for c := 0; c < size; c++ {
				d := int(g[r*size+c]) - sample(c*step, r*step)
				diffs = append(diffs, d)
				ab = append(ab, absInt(d))
			}
		}
		zeros, gmin, gmax := 0, int(g[0]), int(g[0])
		for _, v := range g {
			if v == 0 {
				zeros++
			}
			gmin, gmax = min(gmin, int(v)), max(gmax, int(v))
		}
		exact, maxAb := 0, 0
		for _, a := range ab {
			exact += b2i(a == 0)
			maxAb = max(maxAb, a)
		}
		against.set(fmt.Sprint(size), om("step_samples", step, "zeros", zeros, "min", gmin, "max", gmax,
			"median_abs_diff_to_point_sample", medianInts(ab), "max_abs_diff", maxAb,
			"mean_signed_diff", pyRoundAny(meanInts(diffs), 2), "exact_fraction", pyRound(float64(exact)/float64(len(ab)), 5)))
	}
	out.set("grid_vs_height_at_same_position_u16_units", against)
	subs := newOmap()
	for k := 0; k+1 < len(sizes); k++ {
		a, b := sizes[k], sizes[k+1]
		diffs := make([]int, 0, a*a)
		eq := 0
		for r := 0; r < a; r++ {
			for c := 0; c < a; c++ {
				d := int(grids[a][r*a+c]) - int(grids[b][2*r*b+2*c])
				diffs = append(diffs, d)
				eq += b2i(d == 0)
			}
		}
		subs.set(fmt.Sprintf("%d_vs_%d", a, b), om("exact", pyRound(float64(eq)/float64(len(diffs)), 4), "mean_signed", pyRoundAny(meanInts(diffs), 1)))
	}
	out.set("grid_vs_every_second_sample_of_next_grid", subs)
	gs := res/8 + 1
	m := gs - 1
	g := grids[gs]
	type symT struct {
		name string
		fn   func(c, r int) (int, int)
	}
	syms := []symT{
		{"identity", func(c, r int) (int, int) { return c, r }},
		{"flip_x", func(c, r int) (int, int) { return m - c, r }},
		{"flip_z", func(c, r int) (int, int) { return c, m - r }},
		{"flip_xz", func(c, r int) (int, int) { return m - c, m - r }},
		{"transpose", func(c, r int) (int, int) { return r, c }},
		{"transpose_flip_x", func(c, r int) (int, int) { return m - r, c }},
		{"transpose_flip_z", func(c, r int) (int, int) { return r, m - c }},
		{"transpose_flip_xz", func(c, r int) (int, int) { return m - r, m - c }},
	}
	symOut := newOmap()
	for _, s := range syms {
		var vals []int
		for r := 0; r < gs; r += 3 {
			for c := 0; c < gs; c += 3 {
				cc, rr := s.fn(c, r)
				vals = append(vals, absInt(int(g[r*gs+c])-sample(cc*8, rr*8)))
			}
		}
		symOut.set(s.name, medianInts(vals))
	}
	out.set(fmt.Sprintf("grid%d_median_abs_diff_under_symmetries", gs), symOut)
	blocks := newOmap()
	for _, name := range []string{"min", "max", "mean"} {
		for _, w := range []int{4, 8} {
			var ivals []int
			var fvals []float64
			for r := 0; r < gs; r += 5 {
				for c := 0; c < gs; c += 5 {
					var v []int
					for j := -w; j <= w; j += 2 {
						for i := -w; i <= w; i += 2 {
							v = append(v, sample(max(0, c*8+i), max(0, r*8+j)))
						}
					}
					gv := int(g[r*gs+c])
					switch name {
					case "min", "max":
						ext := v[0]
						for _, x := range v {
							if name == "min" {
								ext = min(ext, x)
							} else {
								ext = max(ext, x)
							}
						}
						ivals = append(ivals, absInt(gv-ext))
					default:
						s := 0
						for _, x := range v {
							s += x
						}
						fvals = append(fvals, math.Abs(float64(gv)-float64(s)/float64(len(v))))
					}
				}
			}
			key := fmt.Sprintf("%s_window_+-%d", name, w)
			if name == "mean" {
				blocks.set(key, medianFloats(fvals))
			} else {
				blocks.set(key, medianInts(ivals))
			}
		}
	}
	out.set(fmt.Sprintf("grid%d_median_abs_diff_to_block_filters", gs), blocks)
	return out, grids
}

// counts is counts(tiles, edge_indices).
func tileCounts(tiles []*tHeight, central *tHeight) *omap {
	edgeLen := func(res, step int) int {
		n := 0
		last := -1
		for i := 0; i < res; i += step {
			n++
			last = i
		}
		if last != res-1 {
			n++
		}
		return n
	}
	closing := func(step int) *omap {
		verts, tris := 0, 0
		for _, t := range tiles {
			s := 1
			if t == central {
				s = step
			}
			edge := edgeLen(t.res, s) + 1
			verts += edge * edge
			tris += 2 * (edge - 1) * (edge - 1)
		}
		return om("vertices", verts, "triangles", tris)
	}
	gv, gt := 0, 0
	for _, t := range tiles {
		gv += t.res * t.res
		gt += 2 * (t.res - 1) * (t.res - 1)
	}
	return om("defined_grid_without_closing_rows", om("vertices", gv, "triangles", gt),
		"old_tool_step_2_with_closing_rows", closing(2), "step_1_with_closing_rows", closing(1))
}

// seamTests is seam_tests(tiles).
func seamTests(tiles []*tHeight) *omap {
	var central *tHeight
	for _, t := range tiles {
		if central == nil || t.res > central.res {
			central = t
		}
	}
	find := func(x, z float64) *tHeight {
		for _, t := range tiles {
			if t.lo[0] <= x && x < t.hi[0] && t.lo[2] <= z && z < t.hi[2] {
				return t
			}
		}
		return nil
	}
	type stepRow struct {
		gap   any
		diffs []float64
	}
	stepKeys := []string{}
	steps := map[string]*stepRow{}
	exact := map[string]int{}
	res := central.res
	lo, hi, cell := central.lo[0], central.hi[0], central.dx
	var firstOuter *tHeight
	for _, t := range tiles {
		if t != central {
			firstOuter = t
			break
		}
	}
	oLast := 63
	if firstOuter != nil {
		oLast = firstOuter.res - 1
	}
	gapOf := func(t *tHeight) any {
		if t.dx == math.Trunc(t.dx) {
			return int(t.dx)
		}
		return t.dx
	}
	ring := func(t, n *tHeight) string {
		if n.res == t.res {
			return "outer"
		}
		return fmt.Sprintf("outer%d", n.res)
	}
	tally := func(name string, a *tHeight, ac, ar int, b *tHeight, bc, br int, gap any) {
		same := a.samples[ar*a.res+ac] == b.samples[br*b.res+bc]
		exact[name+".exact"] += b2i(same)
		exact[name+".total"]++
		row := steps[name]
		if row == nil {
			row = &stepRow{gap: gap}
			steps[name] = row
			stepKeys = append(stepKeys, name)
		}
		row.diffs = append(row.diffs, b.y(bc, br)-a.y(ac, ar))
	}
	cLast := res - 1
	for k := 0; k < res; k += 16 {
		pos := lo + float64(k)*cell
		if t := find(hi, pos); t != nil {
			tally(fmt.Sprintf("central_col%d_to_outer_col0", cLast), central, res-1, k, t, 0, pyInt((pos-t.lo[2])/t.dz), 1)
		}
		if t := find(pos, hi); t != nil {
			tally(fmt.Sprintf("central_row%d_to_outer_row0", cLast), central, k, res-1, t, pyInt((pos-t.lo[0])/t.dx), 0, 1)
		}
		if t := find(lo-16, pos); t != nil {
			tally(fmt.Sprintf("outer_col%d_to_central_col0", t.res-1), t, t.res-1, pyInt((pos-t.lo[2])/t.dz), central, 0, k, gapOf(t))
		}
		if t := find(pos, lo-16); t != nil {
			tally(fmt.Sprintf("outer_row%d_to_central_row0", t.res-1), t, pyInt((pos-t.lo[0])/t.dx), t.res-1, central, k, 0, gapOf(t))
		}
	}
	for _, t := range tiles {
		if t == central {
			continue
		}
		if n := find(t.hi[0], t.lo[2]); n != nil && n != central {
			for row := 0; row < t.res; row++ {
				f := (t.lo[2] + float64(row)*t.dz - n.lo[2]) / n.dz
				if 0 <= f && f < float64(n.res) && f == math.Trunc(f) {
					tally(fmt.Sprintf("outer_col%d_to_%s_col0", t.res-1, ring(t, n)), t, t.res-1, row, n, 0, int(f), gapOf(t))
				}
			}
		}
		if n := find(t.lo[0], t.hi[2]); n != nil && n != central {
			for col := 0; col < t.res; col++ {
				f := (t.lo[0] + float64(col)*t.dx - n.lo[0]) / n.dx
				if 0 <= f && f < float64(n.res) && f == math.Trunc(f) {
					tally(fmt.Sprintf("outer_row%d_to_%s_row0", t.res-1, ring(t, n)), t, col, t.res-1, n, int(f), 0, gapOf(t))
				}
			}
		}
	}
	edges := newOmap()
	for _, name := range stepKeys {
		row := steps[name]
		edges.set(name, om("gap_m", row.gap, "samples", exact[name+".total"], "u16_exactly_equal", exact[name+".exact"], "step_m", tStats(row.diffs, 3)))
	}
	type outerHit struct {
		t     *tHeight
		axis  string
		fixed int
	}
	lineTest := func(getOuter func(pos float64) *outerHit, getCentral func(k int) float64) *omap {
		var vals []float64
		for k := 0; k < res; k++ {
			pos := lo + float64(k)*cell
			hit := getOuter(pos)
			if hit == nil {
				continue
			}
			t := hit.t
			base := t.lo[0]
			if hit.axis == "z" {
				base = t.lo[2]
			}
			f := (pos - base) / t.dx
			i := min(int(f), t.res-2)
			u := f - float64(i)
			var a, b float64
			if hit.axis == "z" {
				a, b = t.y(hit.fixed, i), t.y(hit.fixed, i+1)
			} else {
				a, b = t.y(i, hit.fixed), t.y(i+1, hit.fixed)
			}
			vals = append(vals, float64(a*(1-u))+float64(b*u)-getCentral(k))
		}
		return tStats(vals, 3)
	}
	outerAt := func(x, z float64, key string, idx int) *outerHit {
		t := find(x, z)
		if t == nil || t == central {
			return nil
		}
		return &outerHit{t, key, idx}
	}
	edges.set("central_edge_vs_outer_edge_line_every_1m", om(
		fmt.Sprintf("col%d", cLast), lineTest(func(p float64) *outerHit { return outerAt(hi, p, "z", 0) }, func(k int) float64 { return central.y(res-1, k) }),
		fmt.Sprintf("row%d", cLast), lineTest(func(p float64) *outerHit { return outerAt(p, hi, "x", 0) }, func(k int) float64 { return central.y(k, res-1) }),
		"col0", lineTest(func(p float64) *outerHit { return outerAt(lo-16, p, "z", oLast) }, func(k int) float64 { return central.y(0, k) }),
		"row0", lineTest(func(p float64) *outerHit { return outerAt(p, lo-16, "x", oLast) }, func(k int) float64 { return central.y(k, 0) })))
	edgeCell := func(tile *tHeight) *omap {
		n := tile.res
		step := max(1, n/300)
		type tri struct{ a, b, c float64 }
		sides := []struct {
			name string
			get  func(k int) tri
		}{
			{"col_last", func(k int) tri { return tri{tile.y(n-1, k), tile.y(n-2, k), tile.y(n-3, k)} }},
			{"row_last", func(k int) tri { return tri{tile.y(k, n-1), tile.y(k, n-2), tile.y(k, n-3)} }},
			{"col_first", func(k int) tri { return tri{tile.y(0, k), tile.y(1, k), tile.y(2, k)} }},
			{"row_first", func(k int) tri { return tri{tile.y(k, 0), tile.y(k, 1), tile.y(k, 2)} }},
		}
		o := newOmap()
		for _, s := range sides {
			var e, nx []float64
			for k := 0; k < n; k += step {
				v := s.get(k)
				e = append(e, math.Abs(v.a-v.b))
				nx = append(nx, math.Abs(v.b-v.c))
			}
			o.set(s.name, om("edge_cell", tStats(e, 3), "next_cell", tStats(nx, 3)))
		}
		return o
	}
	rise := om("central", edgeCell(central))
	if firstOuter != nil {
		rise.set("outer_tile_001", edgeCell(firstOuter))
	}
	edges.set("abs_rise_m_edge_cell_vs_next_cell", rise)
	if firstOuter == nil {
		edges.set("single_tile_no_outer_tiles", true)
	}
	return edges
}

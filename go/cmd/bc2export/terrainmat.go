package main

// Terrain step: the material map (decode_material_map, MaterialGrid, material_tests).

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

var materialColors = [][3]int{{0, 0, 0}, {230, 200, 120}, {130, 130, 130}, {35, 35, 35}, {200, 120, 60}, {90, 160, 60}, {40, 80, 220},
	{220, 220, 60}, {200, 60, 200}, {60, 200, 200}, {240, 240, 240}, {120, 60, 30}, {60, 120, 30}, {30, 60, 120}, {160, 0, 0}, {0, 160, 0}}

// decodeMaterialMap is decode_material_map(data).
func decodeMaterialMap(data []byte) (res, nblocks int, blocks [][]byte, names []string, structure *omap, err error) {
	res = int(binary.LittleEndian.Uint32(data))
	nblocks = int(binary.LittleEndian.Uint16(data[4:]))
	pos := 6
	rowsOK := 0
	for b := 0; b < nblocks; b++ {
		size := int(binary.LittleEndian.Uint32(data[pos:]))
		pos += 4
		table := make([]int, 256)
		sum := 0
		for i := range table {
			table[i] = int(binary.LittleEndian.Uint16(data[pos+size+2*i:]))
			sum += table[i]
		}
		if sum != size {
			return 0, 0, nil, nil, nil, fmt.Errorf("material block row table does not sum to its size")
		}
		block := make([]byte, 0, 256*256)
		p := pos
		for _, count := range table {
			end := p + count
			row := make([]byte, 0, 256)
			for p < end {
				v := data[p]
				if p+2 < end && data[p+1] == v {
					n := int(data[p+2]) + 1
					for k := 0; k < n; k++ {
						row = append(row, v)
					}
					p += 3
				} else {
					row = append(row, v)
					p++
				}
			}
			if len(row) != 256 {
				return 0, 0, nil, nil, nil, fmt.Errorf("material row decodes to %d", len(row))
			}
			rowsOK++
			block = append(block, row...)
		}
		pos += size + 512
		blocks = append(blocks, block)
	}
	namesBytes := int(binary.LittleEndian.Uint32(data[pos:]))
	raw := data[pos+4 : pos+4+namesBytes]
	parts := strings.Split(string(raw), "\x00")
	parts = parts[:len(parts)-1]
	for _, p := range parts {
		names = append(names, p)
	}
	if pos+4+namesBytes != len(data) {
		return 0, 0, nil, nil, nil, fmt.Errorf("material map has trailing bytes")
	}
	return res, nblocks, blocks, names, om("rows_exact", rowsOK, "block_rows", 256, "block_bytes_per_row", 256, "names_offset", pos, "file_end_reached", true), nil
}

type materialGrid struct {
	blocks              [][]byte
	res, wide           int
	centralLo, centralS float64
}

func newMaterialGrid(blocks [][]byte, res int, centralLo, centralSize float64) (*materialGrid, error) {
	if len(blocks) != (res/512)*(res/256) {
		return nil, fmt.Errorf("material map: %d blocks for %d cells a side, expected %d", len(blocks), res, (res/512)*(res/256))
	}
	return &materialGrid{blocks: blocks, res: res, wide: res / 512, centralLo: centralLo, centralS: centralSize}, nil
}

func (g *materialGrid) at(col, row int) int {
	block := g.blocks[(row/256)*g.wide+col/512]
	b := block[(row%256)*256+(col%512)/2]
	if col%2 == 0 {
		return int(b & 15)
	}
	return int(b >> 4)
}

// world is MaterialGrid.world: the material at a world position, -1 outside the grid (None).
func (g *materialGrid) world(x, z float64) int {
	scale := float64(g.res) / g.centralS
	col, row := int(math.Floor((x-g.centralLo)*scale)), int(math.Floor((z-g.centralLo)*scale))
	if 0 <= col && col < g.res && 0 <= row && row < g.res {
		return g.at(col, row)
	}
	return -1
}

func (g *materialGrid) full() []byte {
	res := g.res
	out := make([]byte, res*res)
	for row := 0; row < res; row++ {
		line := out[row*res : (row+1)*res]
		for tc := 0; tc < g.wide; tc++ {
			part := g.blocks[(row/256)*g.wide+tc][(row%256)*256 : (row%256+1)*256]
			for i, b := range part {
				line[tc*512+2*i] = b & 15
				line[tc*512+2*i+1] = b >> 4
			}
		}
	}
	return out
}

// matName is names[k] with k == -1 meaning None ("outside" where the script writes it, else a lookup error).
func matNameOr(names []string, k int, none string) string {
	if k < 0 {
		return none
	}
	return names[k]
}

var roadKindRe = regexp.MustCompile(`(?i)asp|tarmac`)

// materialTests is material_tests(grid, names, query, water_y, spline_rows, water_positions, full).
func materialTests(grid *materialGrid, names []string, query heightQuery, waterY float64, splineRows []splineRow, waterPos [][3]float64, full []byte,
	centralLo, centralSize float64) *omap {
	out := newOmap()
	res := grid.res
	type pair struct{ a, b int }
	same := map[string]*pair{"interior": {}, "block_x": {}, "block_z": {}}
	for row := 0; row < res; row += 3 {
		for col := 0; col < res-1; col += 7 {
			k := "interior"
			if col%512 == 511 {
				k = "block_x"
			}
			same[k].a += b2i(full[row*res+col] == full[row*res+col+1])
			same[k].b++
		}
	}
	for col := 0; col < res; col += 3 {
		for row := 255; row < res-1; row += 256 {
			same["block_z"].a += b2i(full[row*res+col] == full[(row+1)*res+col])
			same["block_z"].b++
		}
	}
	nb := newOmap()
	for _, k := range []string{"interior", "block_x", "block_z"} {
		if same[k].b > 0 {
			nb.set(k, pyRound(float64(same[k].a)/float64(same[k].b), 4))
		}
	}
	out.set("neighbour_equal_fraction", nb)
	low, high := 0, 0
	rng := newPyRandom(7)
	total := len(grid.blocks) * 65536
	picks := make([]int, 300000)
	for i := range picks {
		picks[i] = rng.randbelow(total)
	}
	for _, pick := range picks {
		block, offset := pick/65536, pick%65536
		if offset%256 == 255 {
			continue
		}
		b := grid.blocks[block]
		v, w := b[offset], b[offset+1]
		low += b2i((v >> 4) != (w & 15))
		high += b2i((v & 15) != (w >> 4))
	}
	out.set("nibble_order_mismatches_across_byte_boundary", om("low_nibble_first", low, "high_nibble_first", high, "samples", len(picks)))

	byName := map[string]int{}
	for i, n := range names {
		byName[strings.ToLower(n)] = i
	}
	first := func(cands ...string) int {
		for _, n := range cands {
			if i, ok := byName[n]; ok {
				return i
			}
		}
		return -1
	}
	seabed, tarmac, dirt := first("seabed", "seafloor", "water"), first("tarmac", "asphalt"), first("dirt", "mud")
	nullable := func(i int) any {
		if i < 0 {
			return nil
		}
		return i
	}
	out.set("material_roles", om("seabed", nullable(seabed), "tarmac", nullable(tarmac), "dirt", nullable(dirt),
		"rule", "seabed: SeaBed/SeaFloor/Water; tarmac: Tarmac/Asphalt; dirt: Dirt, else Mud; by name, case-insensitive"))
	roadKind := func(m string) string {
		if roadKindRe.MatchString(m) {
			return "asphalt"
		}
		return "dirt"
	}
	type cand struct{ half, ox, oz int }
	cands := []cand{{1024, 0, 0}, {1024, 8, 0}, {1024, -8, 0}, {1024, 0, 8}, {1024, 0, -8}, {1536, 0, 0}, {2048, 0, 0}, {3072, 0, 0}}
	halfCentral := int(centralSize / 2)
	if halfCentral != 1024 {
		cands = append([]cand{{halfCentral, 0, 0}, {halfCentral, 8, 0}, {halfCentral, -8, 0}, {halfCentral, 0, 8}, {halfCentral, 0, -8}}, cands...)
	}
	loI, hiI := int(centralLo), int(centralLo+centralSize)
	var fits []any
	for _, c := range cands {
		scale := float64(res/2) / float64(c.half)
		t := map[[2]bool]int{}
		for z := loI + 24; z < hiI-24; z += 8 {
			for x := loI + 24; x < hiI-24; x += 8 {
				col, row := int(float64(x+c.ox+c.half)*scale), int(float64(z+c.oz+c.half)*scale)
				h, _ := query(float64(x), float64(z))
				t[[2]bool{h < waterY, grid.at(col, row) == seabed}]++
			}
		}
		marks := newOmap()
		bump := func(k string, n int) {
			v, _ := marks.get(k)
			cur, _ := v.(int)
			marks.set(k, cur+n)
		}
		for _, sr := range splineRows {
			col, row := int(((sr.x+float64(c.ox))+float64(c.half))*scale), int(((sr.z+float64(c.oz))+float64(c.half))*scale)
			if 0 <= col && col < res && 0 <= row && row < res {
				kind := roadKind(sr.material)
				bump(kind+"_points", 1)
				bump(kind+"_on_tarmac", b2i(tarmac >= 0 && grid.at(col, row) == tarmac))
				bump(kind+"_on_dirt", b2i(dirt >= 0 && grid.at(col, row) == dirt))
			}
		}
		den := func(a, b int) float64 { return float64(a) / float64(max(1, a+b)) }
		balance := (den(t[[2]bool{true, true}], t[[2]bool{true, false}]) + den(t[[2]bool{false, false}], t[[2]bool{false, true}])) / 2
		row := om("half_extent_m", c.half, "offset_m", []int{c.ox, c.oz})
		if seabed >= 0 {
			row.set("coast_balanced_accuracy", pyRound(balance, 4))
		} else {
			row.set("coast_balanced_accuracy", nil)
		}
		for i, k := range marks.keys {
			row.set(k, marks.vals[i])
		}
		fits = append(fits, row)
	}
	out.set("extent_fit", fits)

	table := map[[2]bool]int{}
	control := map[[2]bool]int{}
	for z := loI; z < hiI; z += 4 {
		for x := loI; x < hiI; x += 4 {
			y, _ := query(float64(x)+0.5, float64(z)+0.5)
			below := y < waterY
			table[[2]bool{below, grid.world(float64(x)+0.5, float64(z)+0.5) == seabed}]++
			control[[2]bool{below, grid.world(float64(x)+0.5, -float64(z)-0.5) == seabed}]++
		}
	}
	sum := func(t map[[2]bool]int) int {
		s := 0
		for _, v := range t {
			s += v
		}
		return s
	}
	rates := func(t map[[2]bool]int) *omap {
		return om("seabed_given_below_water", pyRound(float64(t[[2]bool{true, true}])/float64(max(1, t[[2]bool{true, true}]+t[[2]bool{true, false}])), 4),
			"seabed_given_above_water", pyRound(float64(t[[2]bool{false, true}])/float64(max(1, t[[2]bool{false, true}]+t[[2]bool{false, false}])), 4),
			"samples", sum(t))
	}
	if seabed < 0 {
		out.set("seabed_vs_height_below_water_level", om("water_y", waterY, "not_applicable", "no SeaBed/SeaFloor/Water name in the material map",
			"cells_below_water_y", table[[2]bool{true, false}], "samples", sum(table)))
	} else {
		out.set("seabed_vs_height_below_water_level", om("water_y", waterY, "claimed", rates(table), "control_mirrored_z", rates(control)))
	}

	slopes := map[int][]float64{}
	var slopeKeys []int
	for z := loI + 8; z < hiI-8; z += 8 {
		for x := loI + 8; x < hiI-8; x += 8 {
			a, _ := query(float64(x+4), float64(z))
			b, _ := query(float64(x-4), float64(z))
			c, _ := query(float64(x), float64(z+4))
			d, _ := query(float64(x), float64(z-4))
			gx, gz := (a-b)/8, (c-d)/8
			k := grid.world(float64(x), float64(z))
			if _, ok := slopes[k]; !ok {
				slopeKeys = append(slopeKeys, k)
			}
			slopes[k] = append(slopes[k], math.Hypot(gx, gz))
		}
	}
	sort.Ints(slopeKeys)
	sl := newOmap()
	for _, k := range slopeKeys {
		sl.set(names[k], tStats(slopes[k], 3))
	}
	out.set("slope_rise_per_m_by_material", sl)

	inside := newOcount[int]()
	n := 0
	for _, p := range waterPos {
		if v := grid.world(p[0], p[2]); v >= 0 {
			inside.add(v, 1)
			n++
		}
	}
	hist := newOmap()
	for _, k := range inside.mostCommon(0) {
		hist.set(names[k], inside.n[k])
	}
	out.set("material_under_water_mesh_vertices", om("n", n, "of", len(waterPos), "histogram", hist))

	per := map[string]*ocount[int]{}
	ctrl := map[string]*ocount[int]{}
	var perKeys []string
	for _, sr := range splineRows {
		if per[sr.material] == nil {
			per[sr.material] = newOcount[int]()
			perKeys = append(perKeys, sr.material)
		}
		per[sr.material].add(grid.world(sr.x, sr.z), 1)
	}
	for _, sr := range splineRows {
		if ctrl[sr.material] == nil {
			ctrl[sr.material] = newOcount[int]()
		}
		ctrl[sr.material].add(grid.world(sr.x, -sr.z), 1)
	}
	dump := func(c *ocount[int]) *omap {
		o := newOmap()
		for _, k := range c.mostCommon(0) {
			o.set(matNameOr(names, k, "outside"), c.n[k])
		}
		return o
	}
	sd := newOmap()
	for _, m := range perKeys {
		sd.set(m, om("claimed", dump(per[m]), "control_mirrored_z", dump(ctrl[m])))
	}
	out.set("spline_decal_points_by_decal_material", sd)
	return out
}

// materialFractions is fractions(counter, names).
func materialFractions(c *ocount[int], names []string) *omap {
	total := c.total()
	if total == 0 {
		total = 1
	}
	o := newOmap()
	for _, k := range c.mostCommon(0) {
		o.set(matNameOr(names, k, "None"), pyRound(float64(c.n[k])/float64(total), 4))
	}
	return o
}

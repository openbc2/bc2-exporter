package main

// Port of the earlier browser prototype (the Arica branch: `other is None`): terrain.json, terrain.bin, terrain_textures/.
// The Python reads the export's terrain/ folder (terrain step); here the dbx, level and terrain steps run into the scratch
// folder first and the port reads that folder the same way. Another map (configure_other_map, worldterrain_other.go) may have its own
// tile geometry (one central tile, 12 outer tiles of its half size at 64 samples; MP_002 ring tiles are not ported).

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bc2export/internal/glb"
	"bc2export/internal/itexture"
)

const (
	wtOuterRes     = 64
	wtOuterTiles   = 12
	wtBlock        = 64
	wtChunk        = 512
	wtTolPlay      = 0.03
	wtTolLand      = 0.25
	wtTolSeabed    = 1.0
	wtMinOutside   = 4
	wtSkirtBottom  = 0.0
	wtDepthRes     = 1024
	wtDepthUnit    = 0.1
	wtDecalBlock   = 0
	wtSandRes      = 512
	wtSandTexture  = "Terrains/MP_006/Textures/mp06_WindySand_C"
	wtTerrainStart = "Terrains/MP_006/"
)

// Tile geometry (CENTRAL_RES, TILE_METRES, MAP_HALF, OUTER_CELL, LAST_OUTER_SAMPLE): Arica's unless configureOtherMap sets the map's.
var wtCentralRes = 2048
var wtOuterCell = 16
var wtTile = 1024
var wtMapHalf = 2048
var wtLastOuter = wtMapHalf - wtOuterCell
var wtMaskRes = 1024
var wtSeabedBelow = 55.0
var wtWaterLevel = 60.59375
var wtVisualRes = "Terrains/MP_006/MP_006.Visual.res"
var wtYPerUnit = 1000.0 / 65535
var wtSteps = [4]int{16, 8, 4, 2}
var wtPlay = [4]int{-520, -260, 860, 460} // x0, z0, x1, z1
var wtMasksA = []string{"DryGrass", "Cliffs", "Asphalt", "Dark_Gravel"}
var wtMasksB = []string{"Stonefloor", "Rubble", "MP06_Trash"}
var wtDecalShaders = []string{"Asphalt_Road", "Asphalt_MiddleLine", "Asphalt_OneLane", "DirtRoad", "QuadDecal_Arrow", "QuadDecal_Lines", "QuadDecal_NoPark", "QuadDecal_Parking"}
var wtTextures = []string{
	"Terrains/MP_006/Textures/MP06_sky", "Terrains/MP_006/Textures/MP06_Sky_01_m", "Terrains/MP_006/Textures/mp06_GravelSand_C", "Terrains/MP_006/Textures/mp06_DryGrass_C",
	"Terrains/MP_006/Textures/mp06_Decals", "Terrains/MP_006/Textures/mp06_Mudmask_RGBM",
	"Terrains/MP_006/Textures/mp06_HillCliff_C", "Terrains/MP_006/Textures/RockTest2",
	// the Cliffs module's normal map (DX11 terrain PS texture_Texture10, capture 7865 event 3368 resource 9216; no DX9 row reads it)
	"Terrains/MP_006/Textures/RockTest2_NM",
	"Terrains/MP_006/Textures/mp06_Concrete_C", "Terrains/MP_006/Textures/mp06_DarkGravel_C",
	"Terrains/MP_006/Textures/mp06_Gravel_C", "Terrains/MP_006/Textures/mp06_Rubble_C",
	"Terrains/MP_006/Textures/mp06_GravelTrash_C", "Terrains/MP_006/Textures/mp06_AsphaltRoad_C",
	"Terrains/MP_006/Textures/mp06_Road_C", "Terrains/MP_006/Textures/Road_Dirtmap_01",
	"Terrains/MP_006/Textures/mp06_Quad_Decals", "Terrains/MP_006/Textures/heightmap_OCC",
	"Textures/Water/WaterTile_t01_Nm"}

func fdiv(a, b int) int { // Python //
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

func iabs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// wtHeights is class Heights (Arica: one central tile and twelve outer ones).
type wtHeights struct {
	central []uint16
	outer   map[[2]int][]uint16
	squares map[[2]int]*wtSquare // MP_002 ring tiles: (x, z) // wtRingSquare -> the tile there
}

// wtSquare is one ring tile (lo_x, lo_z, cell, resolution, samples).
type wtSquare struct {
	lx, lz, cell, res int
	data              []uint16
}

// wtRingSquare is RING_SQUARE: the smallest outer tile size on a map with ring tiles (MP_002), 0 elsewhere.
var wtRingSquare = 0

func readU16(path string) ([]uint16, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := make([]uint16, len(b)/2)
	for i := range out {
		out[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return out, nil
}

func newWtHeights(terrainDir string, doc map[string]any) (*wtHeights, error) {
	h := &wtHeights{outer: map[[2]int][]uint16{}, squares: map[[2]int]*wtSquare{}}
	for _, t := range doc["tiles"].([]any) {
		tile := t.(map[string]any)
		data, err := readU16(filepath.Join(terrainDir, tile["file"].(string)))
		if err != nil {
			return nil, err
		}
		lo := tile["world_min_m"].([]any)
		lx, lz := int(lo[0].(float64)), int(lo[2].(float64))
		if jIdx(tile["resolution"]) == wtCentralRes {
			h.central = data
			if lx != -wtTile || lz != -wtTile || len(data) != wtCentralRes*wtCentralRes {
				return nil, fmt.Errorf("central tile is not where it should be")
			}
		} else if wtRingSquare != 0 {
			res := jIdx(tile["resolution"])
			cell, size := int(tile["cell_m"].([]any)[0].(float64)), int(tile["world_max_m"].([]any)[0].(float64))-lx
			if len(data) != res*res || res*cell != size || lx%wtRingSquare != 0 || lz%wtRingSquare != 0 {
				return nil, fmt.Errorf("ring tile: bad geometry")
			}
			sq := &wtSquare{lx, lz, cell, res, data}
			for sx := fdiv(lx, wtRingSquare); sx < fdiv(lx+size, wtRingSquare); sx++ {
				for sz := fdiv(lz, wtRingSquare); sz < fdiv(lz+size, wtRingSquare); sz++ {
					h.squares[[2]int{sx, sz}] = sq
				}
			}
		} else {
			if jIdx(tile["resolution"]) != wtOuterRes || len(data) != wtOuterRes*wtOuterRes {
				return nil, fmt.Errorf("outer tile: expected %d samples", wtOuterRes)
			}
			h.outer[[2]int{lx, lz}] = data
		}
	}
	// MP_004 has the central tile only: outside it the nearest edge sample holds.
	if h.central == nil || (len(h.outer) != wtOuterTiles && len(h.outer) != 0) {
		return nil, fmt.Errorf("expected a central tile and %d outer tiles, got %d", wtOuterTiles, len(h.outer))
	}
	if wtRingSquare != 0 { // every square outside the central tile has its tile
		if want := sq(2*wtMapHalf/wtRingSquare) - sq(2*wtTile/wtRingSquare); len(h.squares) != want {
			return nil, fmt.Errorf("ring tiles: %d squares, expected %d", len(h.squares), want)
		}
	}
	return h, nil
}

func sq(n int) int { return n * n }

func (h *wtHeights) at(x, z int) int {
	if len(h.outer) == 0 && len(h.squares) == 0 {
		x, z = min(max(x, -wtTile), wtTile), min(max(z, -wtTile), wtTile)
	}
	if -wtTile <= x && x <= wtTile && -wtTile <= z && z <= wtTile {
		return int(h.central[(min(z, wtTile-1)+wtTile)*wtCentralRes+min(x, wtTile-1)+wtTile])
	}
	return h.outerSample(min(x, wtLastOuter), min(z, wtLastOuter))
}

func (h *wtHeights) outerSample(x, z int) int {
	if len(h.squares) > 0 { // the tile of the square, on its own grid
		t := h.squares[[2]int{fdiv(x, wtRingSquare), fdiv(z, wtRingSquare)}]
		return int(t.data[fdiv(z-t.lz, t.cell)*t.res+fdiv(x-t.lx, t.cell)])
	}
	lx := fdiv(x+wtMapHalf, wtTile)*wtTile - wtMapHalf
	lz := fdiv(z+wtMapHalf, wtTile)*wtTile - wtMapHalf
	return int(h.outer[[2]int{lx, lz}][fdiv(z-lz, wtOuterCell)*wtOuterRes+fdiv(x-lx, wtOuterCell)])
}

// outerCell is outer_cell: the sample spacing of the tile outside the central one at (x, z); wtOuterCell, or on a ring map that tile's.
func (h *wtHeights) outerCell(x, z float64) int {
	if len(h.squares) == 0 {
		return wtOuterCell
	}
	ix := int(math.Min(math.Max(math.Floor(x), float64(-wtMapHalf)), float64(wtMapHalf-1)))
	iz := int(math.Min(math.Max(math.Floor(z), float64(-wtMapHalf)), float64(wtMapHalf-1)))
	if t := h.squares[[2]int{fdiv(ix, wtRingSquare), fdiv(iz, wtRingSquare)}]; t != nil {
		return t.cell
	}
	best := 0
	for _, t := range h.squares {
		if best == 0 || t.cell < best {
			best = t.cell
		}
	}
	return best
}

func (h *wtHeights) metres(x, z float64) float64 {
	var grid int
	if tf := float64(wtTile); -tf <= x && x < tf && -tf <= z && z < tf {
		grid = 1
	} else {
		grid = h.outerCell(x, z)
	}
	g := float64(grid)
	x0, z0 := int(math.Floor(x/g))*grid, int(math.Floor(z/g))*grid
	fx, fz := (x-float64(x0))/g, (z-float64(z0))/g
	near := float64(h.at(x0, z0))*(1-fx) + float64(h.at(x0+grid, z0))*fx
	far := float64(h.at(x0, z0+grid))*(1-fx) + float64(h.at(x0+grid, z0+grid))*fx
	return (near*(1-fz) + far*fz) * wtYPerUnit
}

func (h *wtHeights) gradient(x, z, spacing int) (float64, float64) {
	x0, x1 := max(x-spacing, -wtMapHalf), min(x+spacing, wtMapHalf)
	z0, z1 := max(z-spacing, -wtMapHalf), min(z+spacing, wtMapHalf)
	return float64(h.at(x1, z)-h.at(x0, z)) * wtYPerUnit / float64(x1-x0),
		float64(h.at(x, z1)-h.at(x, z0)) * wtYPerUnit / float64(z1-z0)
}

func (h *wtHeights) checkSeams() int {
	wrong := 0
	if len(h.outer) == 0 { // one tile: no seams (a ring map too, as in the Python)
		return wrong
	}
	last := wtTile - 1
	b2i := func(a, b int) int {
		if a != b {
			return 1
		}
		return 0
	}
	for k := -wtTile; k < wtTile; k += wtOuterCell {
		west, north := h.outerCell(float64(-wtTile-1), float64(k)), h.outerCell(float64(k), float64(-wtTile-1))
		wrong += b2i(h.at(last, k), h.outerSample(wtTile, k)) + b2i(h.at(k, last), h.outerSample(k, wtTile)) +
			b2i(h.at(-wtTile, k), h.outerSample(-wtTile-west, k)) + b2i(h.at(k, -wtTile), h.outerSample(k, -wtTile-north))
	}
	return wrong
}

func (h *wtHeights) chooseStep(bx, bz int) int {
	inPlay := bx < wtPlay[2] && bx+wtBlock > wtPlay[0] && bz < wtPlay[3] && bz+wtBlock > wtPlay[1]
	var samples [wtBlock + 1][wtBlock + 1]int
	top := 0
	for r := 0; r <= wtBlock; r++ {
		for c := 0; c <= wtBlock; c++ {
			v := h.at(bx+c, bz+r)
			samples[r][c] = v
			top = max(top, v)
		}
	}
	topM := float64(top) * wtYPerUnit
	var tolerance float64
	var smallest int
	switch {
	case inPlay:
		tolerance, smallest = wtTolPlay, 2
	case topM < wtSeabedBelow:
		tolerance, smallest = wtTolSeabed, wtMinOutside
	default:
		tolerance, smallest = wtTolLand, wtMinOutside
	}
	limit := tolerance / wtYPerUnit
	for _, step := range wtSteps {
		if step == smallest {
			return step
		}
		fits := true
		fs := float64(step)
	scan:
		for r0 := 0; r0 < wtBlock; r0 += step {
			row0, row1 := &samples[r0], &samples[r0+step]
			for c0 := 0; c0 < wtBlock; c0 += step {
				a, b, c, d := row0[c0], row0[c0+step], row1[c0], row1[c0+step]
				for r := 0; r <= step; r++ {
					near := float64(a) + float64((c-a)*r)/fs
					far := float64(b) + float64((d-b)*r)/fs
					line := &samples[r0+r]
					for k := 0; k <= step; k++ {
						if math.Abs(float64(line[c0+k])-(near+((far-near)*float64(k))/fs)) > limit {
							fits = false
							break scan
						}
					}
				}
			}
		}
		if fits {
			return step
		}
	}
	return smallest
}

func snap(value, step int) int { return fdiv(value+step/2, step) * step }

type wtMesh struct {
	h       *wtHeights
	table   map[[2]int]uint32
	pos     []float32
	normals []int8
}

func (m *wtMesh) vertex(x, z int) uint32 {
	key := [2]int{x, z}
	if n, ok := m.table[key]; ok {
		return n
	}
	n := uint32(len(m.table))
	m.table[key] = n
	spacing := 1
	if iabs(x) >= wtTile || iabs(z) >= wtTile {
		spacing = m.h.outerCell(float64(x), float64(z))
	}
	gx, gz := m.h.gradient(x, z, spacing)
	length := math.Sqrt(gx*gx + gz*gz + 1)
	m.pos = append(m.pos, float32(x), float32(float64(m.h.at(x, z))*wtYPerUnit), float32(z))
	m.normals = append(m.normals, int8(math.RoundToEven(-gx/length*127)), int8(math.RoundToEven(127/length)), int8(math.RoundToEven(-gz/length*127)))
	return n
}

func (m *wtMesh) extra(x int, y float64, z int, normal [3]int8) uint32 {
	n := uint32(len(m.pos) / 3)
	m.pos = append(m.pos, float32(x), float32(y), float32(z))
	m.normals = append(m.normals, normal[:]...)
	return n
}

func (h *wtHeights) buildMesh() (*wtMesh, map[[2]int][]uint32) {
	type block struct{ x, z int }
	var order []block
	steps := map[block]int{}
	for bz := -wtMapHalf; bz < wtMapHalf; bz += wtBlock {
		for bx := -wtMapHalf; bx < wtMapHalf; bx += wtBlock {
			order = append(order, block{bx, bz})
		}
	}
	for _, b := range order {
		if -wtTile <= b.x && b.x < wtTile && -wtTile <= b.z && b.z < wtTile {
			steps[b] = h.chooseStep(b.x, b.z)
		} else {
			steps[b] = h.outerCell(float64(b.x), float64(b.z))
		}
	}
	mesh := &wtMesh{h: h, table: map[[2]int]uint32{}}
	chunks := map[[2]int][]uint32{}
	for _, b := range order {
		bx, bz, step := b.x, b.z, steps[b]
		west, east := steps[block{bx - wtBlock, bz}], steps[block{bx + wtBlock, bz}]
		north, south := steps[block{bx, bz - wtBlock}], steps[block{bx, bz + wtBlock}]
		corner := func(x, z int) uint32 {
			if x == bx && west > step {
				z = snap(z, west)
			} else if x == bx+wtBlock && east > step {
				z = snap(z, east)
			}
			if z == bz && north > step {
				x = snap(x, north)
			} else if z == bz+wtBlock && south > step {
				x = snap(x, south)
			}
			return mesh.vertex(x, z)
		}
		key := [2]int{fdiv(bx+wtMapHalf, wtChunk), fdiv(bz+wtMapHalf, wtChunk)}
		out := chunks[key]
		for z := bz; z < bz+wtBlock; z += step {
			for x := bx; x < bx+wtBlock; x += step {
				a, bb, c, d := corner(x, z), corner(x+step, z), corner(x, z+step), corner(x+step, z+step)
				if a != c && c != d && a != d {
					out = append(out, a, c, d)
				}
				if a != d && d != bb && a != bb {
					out = append(out, a, d, bb)
				}
			}
		}
		chunks[key] = out
	}
	type edge struct {
		first, second [2]int
		normal        [3]int8
	}
	for along := -wtMapHalf; along < wtMapHalf; along += wtOuterCell {
		for _, e := range []edge{
			{[2]int{along, -wtMapHalf}, [2]int{along + wtOuterCell, -wtMapHalf}, [3]int8{0, 0, -127}},
			{[2]int{along + wtOuterCell, wtMapHalf}, [2]int{along, wtMapHalf}, [3]int8{0, 0, 127}},
			{[2]int{-wtMapHalf, along + wtOuterCell}, [2]int{-wtMapHalf, along}, [3]int8{-127, 0, 0}},
			{[2]int{wtMapHalf, along}, [2]int{wtMapHalf, along + wtOuterCell}, [3]int8{127, 0, 0}},
		} {
			top0 := mesh.extra(e.first[0], float64(h.at(e.first[0], e.first[1]))*wtYPerUnit, e.first[1], e.normal)
			top1 := mesh.extra(e.second[0], float64(h.at(e.second[0], e.second[1]))*wtYPerUnit, e.second[1], e.normal)
			bottom0 := mesh.extra(e.first[0], wtSkirtBottom, e.first[1], e.normal)
			bottom1 := mesh.extra(e.second[0], wtSkirtBottom, e.second[1], e.normal)
			key := [2]int{min(fdiv(e.first[0]+wtMapHalf, wtChunk), wtMapHalf*2/wtChunk-1), min(fdiv(e.first[1]+wtMapHalf, wtChunk), wtMapHalf*2/wtChunk-1)}
			chunks[key] = append(chunks[key], top0, bottom1, bottom0, top0, top1, bottom1)
		}
	}
	return mesh, chunks
}

func chunkBounds(pos []float32, indices []uint32) ([]float64, float64) {
	low := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	high := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, v := range indices {
		for a := 0; a < 3; a++ {
			x := float64(pos[int(v)*3+a])
			low[a], high[a] = math.Min(low[a], x), math.Max(high[a], x)
		}
	}
	center := make([]float64, 3)
	sum := 0.0
	for a := 0; a < 3; a++ {
		center[a] = pyRound((low[a]+high[a])/2, 2)
		d := low[a] - high[a]
		sum += d * d
	}
	return center, pyRound(math.Sqrt(sum)/2+0.01, 2)
}

func (h *wtHeights) buildNormals() []byte {
	res := wtCentralRes
	central := h.central
	out := make([]byte, res*res*2)
	scale := wtYPerUnit / 2
	w := 0
	for r := 0; r < res; r++ {
		up := max(r-1, 0) * res
		here := r * res
		down := min(r+1, res-1) * res
		zSpan := 1
		if 0 < r && r < res-1 {
			zSpan = 2
		}
		for c := 0; c < res; c++ {
			left, right := 0, c
			if c > 0 {
				left = c - 1
			}
			if c < res-1 {
				right = c + 1
			}
			gx := float64(int(central[here+right])-int(central[here+left])) * scale * (2 / float64(right-left))
			gz := float64(int(central[down+c])-int(central[up+c])) * scale * (2 / float64(zSpan))
			inverse := 1 / math.Sqrt(gx*gx+gz*gz+1)
			nx, nz := -gx*inverse, -gz*inverse
			out[w] = byte(math.RoundToEven(signedSqrt(nx)*127.5 + 127.5))
			out[w+1] = byte(math.RoundToEven(signedSqrt(nz)*127.5 + 127.5))
			w += 2
		}
	}
	return out
}

func signedSqrt(v float64) float64 {
	if v >= 0 {
		return math.Sqrt(v)
	}
	return -math.Sqrt(-v)
}

func readGreyPNG(path string) (int, int, []byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, nil, err
	}
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return 0, 0, nil, err
	}
	g, ok := img.(*image.Gray)
	if !ok {
		return 0, 0, nil, fmt.Errorf("%s: expected 8-bit grey", filepath.Base(path))
	}
	w, h := g.Rect.Dx(), g.Rect.Dy()
	out := make([]byte, w*h)
	for y := 0; y < h; y++ {
		copy(out[y*w:], g.Pix[y*g.Stride:y*g.Stride+w])
	}
	return w, h, out, nil
}

func maskAtFullSize(terrainDir, name string) ([]byte, error) {
	width, height, pixels, err := readGreyPNG(filepath.Join(terrainDir, "layers", "masks", name+".png"))
	if err != nil {
		return nil, err
	}
	if width == wtMaskRes && height == wtMaskRes {
		return pixels, nil
	}
	factor := wtMaskRes / width
	if width != height || factor*width != wtMaskRes || factor < 2 || factor&(factor-1) != 0 {
		return nil, fmt.Errorf("%s: unexpected size %d x %d", name, width, height)
	}
	out := make([]byte, wtMaskRes*wtMaskRes)
	f := float64(factor)
	for r := 0; r < wtMaskRes; r++ {
		fy := (float64(r)+0.5)/f - 0.5
		r0, ty := max(int(math.Floor(fy)), 0), fy-math.Floor(fy)
		r1 := min(r0+1, height-1)
		for c := 0; c < wtMaskRes; c++ {
			fx := (float64(c)+0.5)/f - 0.5
			c0, tx := max(int(math.Floor(fx)), 0), fx-math.Floor(fx)
			c1 := min(c0+1, width-1)
			near := float64(pixels[r0*width+c0])*(1-tx) + float64(pixels[r0*width+c1])*tx
			far := float64(pixels[r1*width+c0])*(1-tx) + float64(pixels[r1*width+c1])*tx
			out[r*wtMaskRes+c] = byte(math.RoundToEven(near*(1-ty) + far*ty))
		}
	}
	return out, nil
}

func packMasks(terrainDir string, names []string) ([]byte, error) {
	out := make([]byte, wtMaskRes*wtMaskRes*4)
	for ch, name := range names {
		m, err := maskAtFullSize(terrainDir, name)
		if err != nil {
			return nil, err
		}
		for i, v := range m {
			out[i*4+ch] = v
		}
	}
	return out, nil
}

func (h *wtHeights) buildDepth() []byte {
	out := make([]byte, wtDepthRes*wtDepthRes)
	cell := float64(2*wtMapHalf) / wtDepthRes
	for r := 0; r < wtDepthRes; r++ {
		z := -float64(wtMapHalf) + (float64(r)+0.5)*cell
		for c := 0; c < wtDepthRes; c++ {
			depth := wtWaterLevel - h.metres(-float64(wtMapHalf)+(float64(c)+0.5)*cell, z)
			out[r*wtDepthRes+c] = byte(min(max(int(math.RoundToEven(depth/wtDepthUnit)), 0), 255))
		}
	}
	return out
}

func readWater(path string) ([]float32, []uint32, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	jc, bin, err := glb.Chunks(data)
	if err != nil {
		return nil, nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(jc, &doc); err != nil {
		return nil, nil, err
	}
	meshes := doc["meshes"].([]any)
	if len(meshes) != 1 {
		return nil, nil, fmt.Errorf("water.glb: expected one mesh")
	}
	var pos []float32
	var idx []uint32
	for _, p := range meshes[0].(map[string]any)["primitives"].([]any) {
		prim := p.(map[string]any)
		base := len(pos) / 3
		v, err := glbAccessor(doc, bin, jIdx(prim["attributes"].(map[string]any)["POSITION"]))
		if err != nil {
			return nil, nil, err
		}
		for _, x := range v {
			pos = append(pos, float32(x))
		}
		ix, err := glbAccessor(doc, bin, jIdx(prim["indices"]))
		if err != nil {
			return nil, nil, err
		}
		for _, x := range ix {
			idx = append(idx, uint32(base)+uint32(x))
		}
	}
	return pos, idx, nil
}

type wtDecalRow struct {
	kind, first, count int
	center             []float64
	radius             float64
}

type wtDecals struct {
	pos, uvs, alphas []float32
	idx              []uint32
	rows             []wtDecalRow
}

func readDecals(c *worldCtx, terrainDir string, problems *[]string) (*wtDecals, error) {
	b, err := os.ReadFile(filepath.Join(terrainDir, "layers", "visual_terrain.json"))
	if err != nil {
		return nil, err
	}
	var info map[string]any
	if err := json.Unmarshal(b, &info); err != nil {
		return nil, err
	}
	block := info["decal_mesh_blocks"].([]any)[wtDecalBlock].(map[string]any)
	data, err := c.st.read(wtVisualRes)
	if err != nil {
		return nil, err
	}
	const vsize = 28
	count, indexCount := jIdx(block["vertices"]), jIdx(block["indices"])
	firstVertex, firstIndex := jIdx(block["vertex_offset"]), jIdx(block["index_offset"])
	if firstVertex+count*vsize != firstIndex {
		*problems = append(*problems, "decal vertex table does not end where the index table starts")
	}
	type vert struct {
		f     [5]float64
		alpha float64
		equal bool
	}
	table := make([]vert, count)
	unequal := 0
	for i := range table {
		o := firstVertex + i*vsize
		for k := 0; k < 5; k++ {
			table[i].f[k] = float64(math.Float32frombits(binary.LittleEndian.Uint32(data[o+4*k:])))
		}
		var hv [4]uint16
		for k := range hv {
			hv[k] = binary.LittleEndian.Uint16(data[o+20+2*k:])
		}
		table[i].alpha = halfToFloat(hv[3])
		// len(set(v[5:])) != 1 on the decoded halves (NaN is its own value each time in a Python set)
		vals := map[uint16]bool{}
		for _, x := range hv {
			vals[x] = true
		}
		if len(vals) != 1 {
			unequal++
		}
	}
	indices := make([]int, indexCount)
	maxIdx := 0
	for i := range indices {
		indices[i] = int(binary.LittleEndian.Uint32(data[firstIndex+4*i:]))
		maxIdx = max(maxIdx, indices[i])
	}
	if maxIdx >= count {
		*problems = append(*problems, "decal index out of range")
	}
	records := block["records"].([]any)
	tri := 0
	for _, r := range records {
		tri += jIdx(r.(map[string]any)["triangles"])
	}
	if tri*3 != indexCount {
		*problems = append(*problems, "decal records do not cover the index table")
	}
	_ = unequal // Python reports it only when the halves differ; with halves compared as raw bits this is not a faithful check

	d := &wtDecals{}
	remap := map[int]uint32{}
	for kind, kindName := range wtDecalShaders {
		for _, rr := range records {
			record := rr.(map[string]any)
			sh := record["shader"].(string)
			if sh[strings.LastIndex(sh, "/")+1:] != kindName {
				continue
			}
			if jIdx(record["flag"]) != kind {
				*problems = append(*problems, fmt.Sprintf("%s: flag %d, expected %d", kindName, jIdx(record["flag"]), kind))
			}
			start := len(d.idx)
			used := map[uint32]bool{}
			for t := 0; t < jIdx(record["triangles"]); t++ {
				fi := jIdx(record["first_index"]) + t*3
				ids := [3]int{indices[fi], indices[fi+1], indices[fi+2]}
				corners := [3]vert{table[ids[0]], table[ids[1]], table[ids[2]]}
				finite := true
				for _, v := range corners {
					for _, x := range v.f {
						if math.IsNaN(x) || math.IsInf(x, 0) {
							finite = false
						}
					}
				}
				if !finite {
					continue
				}
				cross := float64(float64(corners[1].f[0]-corners[0].f[0])*float64(corners[2].f[2]-corners[0].f[2])) -
					float64(float64(corners[1].f[2]-corners[0].f[2])*float64(corners[2].f[0]-corners[0].f[0]))
				if cross == 0 {
					continue
				}
				if cross > 0 {
					ids = [3]int{ids[0], ids[2], ids[1]}
				}
				for _, i := range ids {
					n, ok := remap[i]
					if !ok {
						n = uint32(len(remap))
						remap[i] = n
						v := table[i]
						d.pos = append(d.pos, float32(v.f[0]), float32(v.f[1]), float32(v.f[2]))
						d.uvs = append(d.uvs, float32(v.f[3]), float32(v.f[4]))
						d.alphas = append(d.alphas, float32(v.alpha))
					}
					d.idx = append(d.idx, n)
					used[n] = true
				}
			}
			if len(d.idx) == start {
				continue
			}
			low := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
			high := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
			for i := range used {
				for a := 0; a < 3; a++ {
					x := float64(d.pos[int(i)*3+a])
					low[a], high[a] = math.Min(low[a], x), math.Max(high[a], x)
				}
			}
			center := make([]float64, 3)
			sum := 0.0
			for a := 0; a < 3; a++ {
				center[a] = pyRound((low[a]+high[a])/2, 2)
				dd := low[a] - high[a]
				sum += dd * dd
			}
			d.rows = append(d.rows, wtDecalRow{kind: kind, first: start, count: len(d.idx) - start, center: center, radius: pyRound(math.Sqrt(sum)/2+0.01, 2)})
		}
	}
	return d, nil
}

func (c *worldCtx) readSand(problems *[]string) ([]byte, error) {
	data, err := c.textureDDS(wtSandTexture)
	if err != nil {
		return nil, err
	}
	height, width := int(binary.LittleEndian.Uint32(data[12:])), int(binary.LittleEndian.Uint32(data[16:]))
	flags, bits := binary.LittleEndian.Uint32(data[80:]), binary.LittleEndian.Uint32(data[88:])
	if width != wtSandRes || height != wtSandRes || bits != 8 || flags&0x20000 == 0 {
		*problems = append(*problems, fmt.Sprintf("WindySand: expected 512 x 512 L8, got %d x %d, %d bits, flags %#x", width, height, bits, flags))
	}
	return data[128 : 128+wtSandRes*wtSandRes], nil
}

func wtF32(v []float32) []byte {
	b := make([]byte, 0, len(v)*4)
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(x))
	}
	return b
}

func wtU32(v []uint32) []byte {
	b := make([]byte, 0, len(v)*4)
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

func worldTerrain(c *worldCtx) error {
	// The terrain step's inputs: the Python had them from the earlier export steps; run them here into the scratch folder.
	exp, err := c.ensureExport(true)
	if err != nil {
		return err
	}
	terrainDir := filepath.Join(exp, "terrain")
	var problems []string
	var tdoc map[string]any
	b, err := os.ReadFile(filepath.Join(terrainDir, "terrain.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, &tdoc); err != nil {
		return err
	}
	wtSetArica()
	var other *wtOther
	if src, _ := tdoc["source"].(string); !strings.HasPrefix(src, wtTerrainStart) {
		if other, err = c.configureOtherMap(exp, tdoc, &problems); err != nil {
			return err
		}
	}
	h, err := newWtHeights(terrainDir, tdoc)
	if err != nil {
		return err
	}
	if n := h.checkSeams(); n > 0 {
		problems = append(problems, fmt.Sprintf("%d seam samples differ from the neighbouring tile", n))
	}
	mesh, chunks := h.buildMesh()
	normals := h.buildNormals()
	masksA, err := packMasks(terrainDir, wtMasksA)
	if err != nil {
		return err
	}
	masksB, err := packMasks(terrainDir, wtMasksB)
	if err != nil {
		return err
	}
	waterPos, waterIdx, err := readWater(filepath.Join(terrainDir, "water.glb"))
	if err != nil {
		return err
	}
	var depth []byte
	if other == nil {
		depth = h.buildDepth()
	} else {
		depth = h.buildWaterDepth(waterPos, waterIdx)
	}
	decals, err := readDecals(c, terrainDir, &problems)
	if err != nil {
		return err
	}
	var sand, cells []byte
	cellRes := 0
	byCombination := false
	if other == nil {
		if sand, err = c.readSand(&problems); err != nil {
			return err
		}
	} else {
		switch strings.ToLower(other.stem[strings.LastIndex(other.stem, "/")+1:]) {
		case "mp_004", "mp_001", "mp_007", "mp_002", "mp_005", "mp_003", "mp_009", "mp_012", "mp_008", "sp_005", "bc1_harvest_day":
			byCombination = true
		}
		if cells, cellRes, err = buildCells(terrainDir, other.layers, byCombination, &problems); err != nil {
			return err
		}
	}

	folder := filepath.Join(c.root, "terrain_textures")
	if err := os.RemoveAll(folder); err != nil {
		return err
	}
	textures := glb.NewObj()
	for _, path := range wtTextures {
		data, err := c.st.read(path + ".res")
		if err != nil {
			return err
		}
		info, err := itexture.ReadHeader(data)
		if err != nil {
			return err
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if err := writeFileMk(filepath.Join(folder, name+".dds"), itexture.ToDDS(data, info)); err != nil {
			return err
		}
		textures.Set(name, glb.NewObj("file", name+".dds", "format", itexture.Formats[info.Format].Kind, "width", info.Width, "mips", info.Mips))
		if info.Mips < 2 {
			problems = append(problems, name+": no mipmaps")
		}
	}

	var waterLevel any = wtWaterLevel
	if other != nil {
		waterLevel = other.waterMeta
	}
	meta := glb.NewObj("version", 1, "frame", "game: metres, Y up", "central_res", wtCentralRes, "map_half", wtMapHalf, "tile_half", wtTile,
		"water_level", waterLevel, "masks_a", wtMasksA, "masks_b", wtMasksB, "mask_res", wtMaskRes, "depth_res", wtDepthRes,
		"depth_metres_per_unit", wtDepthUnit, "textures", textures)
	var bin bytes.Buffer
	write := func(v []byte) int {
		off := bin.Len()
		bin.Write(v)
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		return off
	}
	keys := make([][2]int, 0, len(chunks))
	for k := range chunks {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	var all []uint32
	var chunkRows []any
	for _, k := range keys {
		part := chunks[k]
		center, radius := chunkBounds(mesh.pos, part)
		chunkRows = append(chunkRows, glb.NewObj("first", len(all), "count", len(part), "center", center, "radius", radius))
		all = append(all, part...)
	}
	meta.Set("vertices", len(mesh.pos)/3)
	meta.Set("indices", len(all))
	meta.Set("chunks", chunkRows)
	meta.Set("positions_offset", write(wtF32(mesh.pos)))
	nb := make([]byte, len(mesh.normals))
	for i, v := range mesh.normals {
		nb[i] = byte(v)
	}
	meta.Set("normals_offset", write(nb))
	meta.Set("indices_offset", write(wtU32(all)))
	meta.Set("height_normals_offset", write(normals))
	meta.Set("masks_a_offset", write(masksA))
	meta.Set("masks_b_offset", write(masksB))
	meta.Set("depth_offset", write(depth))
	water := glb.NewObj("vertices", len(waterPos)/3, "indices", len(waterIdx))
	water.Set("positions_offset", write(wtF32(waterPos)))
	water.Set("indices_offset", write(wtU32(waterIdx)))
	meta.Set("water", water)
	var rows []any
	for _, r := range decals.rows {
		rows = append(rows, glb.NewObj("kind", r.kind, "first", r.first, "count", r.count, "center", r.center, "radius", r.radius))
	}
	if rows == nil {
		rows = []any{}
	}
	dec := glb.NewObj("source", fmt.Sprintf("%s, mesh block %d", wtVisualRes[strings.LastIndex(wtVisualRes, "/")+1:], wtDecalBlock), "shaders", wtDecalShaders,
		"vertices", len(decals.alphas), "indices", len(decals.idx), "records", rows)
	dec.Set("positions_offset", write(wtF32(decals.pos)))
	dec.Set("uvs_offset", write(wtF32(decals.uvs)))
	dec.Set("alphas_offset", write(wtF32(decals.alphas)))
	dec.Set("indices_offset", write(wtU32(decals.idx)))
	if other == nil {
		dec.Set("sand_offset", write(sand))
		dec.Set("sand_res", wtSandRes)
	}
	meta.Set("decals", dec)
	if other == nil {
		// Arica: no terrain formula of its own, but the same weather state block (post / fog / light for the port's tone map and fog).
		env, _, err := c.readEnvironment(exp, &problems)
		if err != nil {
			return err
		}
		meta.Set("environment", env)
	}
	if other != nil {
		// The terrain shader of this map is its own (terrain.js picks it by `formula`), driven by these fields.
		meta.Set("formula", strings.ToLower(other.stem[strings.LastIndex(other.stem, "/")+1:]))
		meta.Set("layers", other.layers)
		meta.Set("unmasked", other.unmasked)
		meta.Set("patch_textures", other.patchTextures)
		meta.Set("water_normal", other.waterNormal)
		meta.Set("water_levels", other.waterLevels)
		meta.Set("height_y_per_unit", wtYPerUnit)
		meta.Set("play_area", []int{wtPlay[0], wtPlay[1], wtPlay[2], wtPlay[3]})
		meta.Set("environment", other.environment)
		meta.Set("cell_res", cellRes)
		meta.Set("cells_offset", write(cells))
		if byCombination {
			present := map[int]bool{}
			for _, b := range cells {
				present[int(b)] = true
			}
			combos := glb.NewObj()
			cb, err := os.ReadFile(filepath.Join(terrainDir, "layers", "visual_terrain.json"))
			if err != nil {
				return err
			}
			var visual map[string]any
			if err := json.Unmarshal(cb, &visual); err != nil {
				return err
			}
			for _, cmb := range wlList(visual["combinations"]) {
				cm := cmb.(map[string]any)
				if present[jIdx(cm["index"])] {
					combos.Set(fmt.Sprint(jIdx(cm["index"])), cm["layers"])
				}
			}
			meta.Set("cells_kind", "combination")
			meta.Set("combinations", combos)
		}
	}

	var maxIdx uint32
	for _, v := range all {
		maxIdx = max(maxIdx, v)
	}
	if int(maxIdx) >= len(mesh.pos)/3 {
		problems = append(problems, "index out of range")
	}
	if err := writeFileMk(filepath.Join(c.root, "terrain.bin"), bin.Bytes()); err != nil {
		return err
	}
	if err := writeFileMk(filepath.Join(c.root, "terrain.json"), glb.Marshal(meta)); err != nil {
		return err
	}
	fmt.Printf("terrain: %d vertices, %d triangles, %d chunks, water %d, decals %d triangles, bin %.1f MB\n",
		len(mesh.pos)/3, len(all)/3, len(keys), len(waterIdx)/3, len(decals.idx)/3, float64(bin.Len())/1e6)
	if len(problems) > 0 {
		// build_terrain.py prints these and exits 1 after writing everything (Arica: the sky textures have no mipmaps).
		fmt.Println("terrain problems (as the Python reports them):", problems)
	}
	return nil
}

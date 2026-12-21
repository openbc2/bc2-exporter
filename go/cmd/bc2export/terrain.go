package main

// Step 6: terrain/ (export_terrain_full.py): heightfield tiles and their suffix sections, material map, VisualTerrain layers and
// undergrowth masks, decals, splines, water, terrain.json. Input: raw/ and dbx/ of step 1 and level.json of the level step
// (the placements stand in for the old objects.json). The Python status logs (_status/terrain.json) are not written.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bc2export/internal/fbrb"
	"bc2export/internal/glb"
)

func pyFloatStr(f float64) string { return glb.PyFloat(f) }

type archRec struct {
	rel string
	arc *fbrb.Archive
	e   *fbrb.Entry
}

// openRecords lists every index record of every archive of the map (common.Store.records), in archive order.
func openRecords(game string, m *mapDef) ([]archRec, error) {
	arcs := make([]*fbrb.Archive, len(m.Order))
	errs := make([]error, len(m.Order))
	var wg sync.WaitGroup
	for i, rel := range m.Order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			arcs[i], errs[i] = fbrb.Open(filepath.Join(game, filepath.FromSlash(rel)))
		}()
	}
	wg.Wait()
	var out []archRec
	for i, a := range arcs {
		if errs[i] != nil {
			return nil, errs[i]
		}
		for k := range a.Entries {
			out = append(out, archRec{m.Order[i], a, &a.Entries[k]})
		}
	}
	return out, nil
}

// loadTerrainObjects reads the placements of level.json as the rows objects.json held (3 decimals).
func loadTerrainObjects(root string) ([]tObject, error) {
	b, err := os.ReadFile(filepath.Join(root, "level.json"))
	if err != nil {
		return nil, fmt.Errorf("level.json (run the level step first): %w", err)
	}
	var doc struct {
		Placements []struct {
			Category string    `json:"category"`
			Asset    string    `json:"asset"`
			Matrix   []float64 `json:"matrix"`
			Min      []float64 `json:"world_bounds_min_m"`
			Max      []float64 `json:"world_bounds_max_m"`
		} `json:"placements"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	out := make([]tObject, 0, len(doc.Placements))
	for _, p := range doc.Placements {
		if len(p.Matrix) < 15 || len(p.Min) < 3 || len(p.Max) < 3 {
			continue
		}
		o := tObject{category: p.Category, asset: p.Asset}
		for k := 0; k < 3; k++ {
			o.pos[k] = pyRound(p.Matrix[12+k], 3)
			o.lo[k] = pyRound(p.Min[k], 3)
			o.hi[k] = pyRound(p.Max[k], 3)
		}
		out = append(out, o)
	}
	return out, nil
}

// parseWater is export_terrain.parse_water.
func parseWater(data []byte) (bodies int, positions [][3]float64, faces [][3]int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("water mesh: %v", r)
		}
	}()
	pos := 0
	u32 := func() int { v := int(binary.LittleEndian.Uint32(data[pos:])); pos += 4; return v }
	bodies = u32()
	for b := 0; b < bodies; b++ {
		count := u32()
		base := len(positions)
		for i := 0; i < count; i++ {
			var p [3]float64
			for k := 0; k < 3; k++ {
				p[k] = f32at(data, pos+12*i+4*k)
			}
			positions = append(positions, p)
		}
		pos += count * 12
		icount := u32()
		if icount%3 != 0 {
			return 0, nil, nil, fmt.Errorf("water index count is not divisible by 3")
		}
		idx := make([]int, icount)
		for i := range idx {
			idx[i] = int(binary.LittleEndian.Uint32(data[pos+4*i:]))
			if idx[i] >= count {
				return 0, nil, nil, fmt.Errorf("water index out of range")
			}
		}
		pos += icount * 4
		for i := 0; i < icount; i += 3 {
			faces = append(faces, [3]int{idx[i] + base, idx[i+1] + base, idx[i+2] + base})
		}
	}
	if pos != len(data) {
		return 0, nil, nil, fmt.Errorf("water mesh left %d bytes unread", len(data)-pos)
	}
	return
}

func cstrAt(d []byte, pos int) (string, int) {
	end := pos
	for d[end] != 0 {
		end++
	}
	return string(d[pos:end]), end + 1
}

// glbOf converts the omaps of the JSON tree to glb.Obj so that glb.Marshal can write them.
func glbOf(v any) any {
	switch x := v.(type) {
	case *omap:
		o := glb.NewObj()
		for i, k := range x.keys {
			o.Set(k, glbOf(x.vals[i]))
		}
		return o
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = glbOf(e)
		}
		return out
	}
	return v
}

func f32bytes(vals []float64) []byte {
	out := make([]byte, 0, 4*len(vals))
	for _, v := range vals {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(v)))
	}
	return out
}

func u32bytes(vals []int) []byte {
	out := make([]byte, 0, 4*len(vals))
	for _, v := range vals {
		out = binary.LittleEndian.AppendUint32(out, uint32(v))
	}
	return out
}

// buildWaterGLB writes water.glb as the script does (glb.Glb with asset extras, one mesh, one node).
func buildWaterGLB(extras *glb.Obj, bodies int, wpos [][3]float64, wfaces [][3]int, uv []float64, withUV bool) (data []byte, minM, maxM []float64) {
	var bin []byte
	var views, accs []any
	accessor := func(d []byte, comp int, kind string, count int, mn, mx any, target int) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		view := glb.NewObj("buffer", 0, "byteOffset", len(bin), "byteLength", len(d))
		if target != 0 {
			view.Set("target", target)
		}
		bin = append(bin, d...)
		views = append(views, view)
		acc := glb.NewObj("bufferView", len(views)-1, "componentType", comp, "count", count, "type", kind)
		if mn != nil {
			acc.Set("min", mn)
		}
		if mx != nil {
			acc.Set("max", mx)
		}
		accs = append(accs, acc)
		return len(accs) - 1
	}
	flatPos := make([]float64, 0, len(wpos)*3)
	minM, maxM = []float64{math.Inf(1), math.Inf(1), math.Inf(1)}, []float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, p := range wpos {
		for k := 0; k < 3; k++ {
			flatPos = append(flatPos, p[k])
			minM[k] = math.Min(minM[k], p[k])
			maxM[k] = math.Max(maxM[k], p[k])
		}
	}
	posAcc := accessor(f32bytes(flatPos), glb.FLOAT, "VEC3", len(wpos), minM, maxM, glb.ARRAY_BUFFER)
	var flat []int
	for _, f := range wfaces {
		flat = append(flat, f[0], f[1], f[2])
	}
	imin, imax := flat[0], flat[0]
	for _, v := range flat {
		imin, imax = min(imin, v), max(imax, v)
	}
	idx := accessor(u32bytes(flat), glb.UINT32, "SCALAR", len(flat), []int{imin}, []int{imax}, glb.ELEMENT_ARRAY_BUFFER)
	attrs := glb.NewObj("POSITION", posAcc)
	if withUV {
		attrs.Set("_WATER_UV_RAW", accessor(f32bytes(uv), glb.FLOAT, "VEC2", len(uv)/2, nil, nil, glb.ARRAY_BUFFER))
	}
	prim := glb.NewObj("attributes", attrs, "indices", idx, "mode", 4)
	mesh := glb.NewObj("name", "Water", "primitives", []any{prim}, "extras", glb.NewObj("bodies", bodies))
	node := glb.NewObj("name", "Water", "mesh", 0)
	scene := glb.NewObj("name", "scene", "nodes", []int{0})
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	asset := glb.NewObj("version", "2.0", "generator", glb.Generator)
	if extras != nil && extras.Len() > 0 {
		asset.Set("extras", extras)
	}
	doc := glb.NewObj("asset", asset, "buffers", []any{glb.NewObj("byteLength", len(bin))}, "bufferViews", views, "accessors", accs,
		"meshes", []any{mesh}, "nodes", []any{node}, "scenes", []any{scene}, "scene", 0)
	blob := glb.Marshal(doc)
	for len(blob)%4 != 0 {
		blob = append(blob, ' ')
	}
	total := 12 + 8 + len(blob) + 8 + len(bin)
	out := []byte("glTF")
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, uint32(total))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(blob)))
	out = append(out, "JSON"...)
	out = append(out, blob...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(bin)))
	out = append(out, "BIN\x00"...)
	out = append(out, bin...)
	return out, minM, maxM
}

var waterRefRe = regexp.MustCompile(`(?i)"ref":\s*"([^"]*-water/[^"]*)"`)
var sourceFileRe = regexp.MustCompile(`(?i)\.(raw|png|tga|psd|bmp)$`)

func diffRanges(a, b []byte) *omap {
	n := min(len(a), len(b))
	prefix := 0
	for prefix < n && a[prefix] == b[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < n-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	return om("package_bytes", len(a), "dist_bytes", len(b), "common_prefix_bytes", prefix, "common_suffix_bytes", suffix,
		"differing_region_package", []int{prefix, len(a) - suffix}, "differing_region_dist", []int{prefix, len(b) - suffix})
}

func runTerrain(game, mapName, out string) error {
	start := time.Now()
	nc, err := newCtx(game, mapName, out)
	if err != nil {
		return err
	}
	st, m, root := nc.st, nc.m, nc.root
	conf := m
	prefix := "Terrains/" + m.Terrain + "/"
	stem := m.Terrain
	dir := filepath.Join(root, "terrain")
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	wr := func(rel string, data []byte) error {
		return writeFileMk(filepath.Join(root, filepath.FromSlash(rel)), data)
	}
	wrJSON := func(rel string, v any) error { return wr(rel, tDump(v)) }
	records, err := openRecords(game, m)
	if err != nil {
		return err
	}
	objects, err := loadTerrainObjects(root)
	if err != nil {
		return err
	}

	// tiles
	var names []string
	for _, e := range st.all {
		if e.Type == "TerrainHeightfield" && strings.HasPrefix(strings.ToLower(e.Name), strings.ToLower(prefix)) {
			names = append(names, e.Name)
		}
	}
	sort.Strings(names)
	var tiles []*tHeight
	for _, n := range names {
		d, err := st.read(n)
		if err != nil {
			return err
		}
		t, err := newHeight(n, d)
		if err != nil {
			return err
		}
		tiles = append(tiles, t)
	}
	if len(tiles) == 0 {
		return fmt.Errorf("no heightfield tiles under %s", prefix)
	}
	query := tileQuery(tiles, false)
	central := tiles[0]
	for _, t := range tiles {
		if t.res > central.res {
			central = t
		}
	}
	if central.lo[0] != central.lo[2] || central.hi[0]-central.lo[0] != central.hi[2]-central.lo[2] {
		return fmt.Errorf("central tile is not square: %v .. %v", central.lo, central.hi)
	}
	centralLo, centralSize := central.lo[0], central.hi[0]-central.lo[0]
	if float64(central.res) != centralSize {
		return fmt.Errorf("central tile is not 1 m a sample: %d samples over %v m", central.res, centralSize)
	}

	// 1. heights
	var rows []any
	for _, t := range tiles {
		if err := wr("terrain/heights/"+t.stem+".u16", t.data[heightHeaderLen:t.need]); err != nil {
			return err
		}
		if err := wr("terrain/heights/"+t.stem+".suffix.bin", t.suffix); err != nil {
			return err
		}
		smin, smax := t.samples[0], t.samples[0]
		for _, s := range t.samples {
			smin, smax = min(smin, s), max(smax, s)
		}
		rows = append(rows, om("name", t.name, "file", "heights/"+t.stem+".u16", "suffix_file", "heights/"+t.stem+".suffix.bin", "resolution", t.res,
			"world_min_m", t.lo[:], "world_max_m", t.hi[:], "cell_m", []float64{t.dx, t.dz},
			"y_scale", fmt.Sprintf("y = %s + s * %s / 65535", pyFloatStr(t.lo[1]), pyFloatStr(t.hi[1]-t.lo[1])), "y_scale_m_per_unit", t.dy,
			"sample_min", int(smin), "sample_max", int(smax),
			"y_min_m", pyRound(t.lo[1]+float64(smin)*t.dy, 4), "y_max_m", pyRound(t.lo[1]+float64(smax)*t.dy, 4),
			"triangles_defined_grid", 2*(t.res-1)*(t.res-1), "undecoded_suffix_bytes_before", len(t.suffix),
			"header_0x18", om("res", t.res, "quadtree_levels", t.levels, "pyramid_levels", t.pyrLevels, "u32_0x24_unexplained", t.gap24,
				"u32_0x28", t.gap28, "u8_0x2c", t.gap2c, "mask_section_bytes_u32_0x2d", t.maskSection)))
	}
	layoutOK := newOmap()
	treeResults := newOmap()
	for _, t := range tiles {
		expected := t.maskSection + t.treeBytes()
		for _, s := range t.pyramidSizes() {
			expected += 2 * s * s
		}
		layoutOK.set(t.stem, om("suffix_bytes", len(t.suffix), "mask_plus_tree_plus_pyramid", expected, "equal", expected == len(t.suffix)))
		treeResults.set(t.stem, treeTest(t))
	}
	mask, maskStruct, err := decodeMask(central)
	if err != nil {
		return err
	}
	if err := wr("terrain/layers/heightfield000_section_u8.bin", mask); err != nil {
		return err
	}
	if err := wr("terrain/layers/heightfield000_section_u8.png", pngBytes(central.res, central.res, mask, nil)); err != nil {
		return err
	}
	maskResult := maskTests(mask, objects, centralLo)
	pyramidResult, pyramidGrids := pyramidTests(central)
	gs := central.res/8 + 1
	g257 := pyramidGrids[gs]
	top := 0
	for _, v := range g257 {
		top = max(top, int(v))
	}
	pp := make([]byte, len(g257))
	for i, v := range g257 {
		pp[i] = byte(min(255, int(v)*255/top))
	}
	if err := wr(fmt.Sprintf("terrain/layers/heightfield000_pyramid_%d.png", gs), pngBytes(gs, gs, pp, nil)); err != nil {
		return err
	}
	seam := seamTests(tiles)
	count := tileCounts(tiles, central)
	contact := contactTest(query, objects)
	contactStretched := contactTest(tileQuery(tiles, true), objects)

	// 6. water
	terrainDbxPath := filepath.Join(root, "dbx", filepath.FromSlash(treeRel(st.info(prefix+stem+".dbx").Name)+".json"))
	terrainDbxRaw, err := os.ReadFile(terrainDbxPath)
	if err != nil {
		return err
	}
	var waterRefs []string
	{
		set := map[string]bool{}
		for _, mt := range waterRefRe.FindAllStringSubmatch(string(terrainDbxRaw), -1) {
			set[mt[1]] = true
		}
		for r := range set {
			waterRefs = append(waterRefs, r)
		}
		sort.Strings(waterRefs)
	}
	waterAsset, waterRef := "", any(nil)
	if len(waterRefs) > 0 {
		waterRef = waterRefs[0]
		waterAsset = rpart0(waterRefs[0])
	}
	waterMeshName := prefix + stem + ".Water.Mesh.res"
	waterResName := prefix + stem + ".Water.res"
	waterRaw, err := st.read(waterResName)
	if err != nil {
		return err
	}
	meshData, err := st.read(waterMeshName)
	if err != nil {
		return err
	}
	bodies, wpos, wfaces, err := parseWater(meshData)
	if err != nil {
		return err
	}
	var water *omap
	var uv []float64
	water, uv = decodeWater(waterRaw, wpos, wfaces, waterRef, waterAsset, st)
	var submeshes any
	if water != nil {
		submeshes = water.mustGet("submeshes")
	}
	var waterAssetV any
	if waterAsset != "" {
		waterAssetV = waterAsset
	}
	extras := glb.NewObj("source", waterMeshName, "frame", "game: metres, Y up", "private_use", true,
		"water", glb.NewObj("asset_ref", waterAssetV, "submeshes", glbOf(submeshes)))
	glbBytes, minM, maxM := buildWaterGLB(extras, bodies, wpos, wfaces, uv, water != nil)
	if err := wr("terrain/water.glb", glbBytes); err != nil {
		return err
	}
	// The Python research counts (m.Expect) are gone with the rule-derived map definition: nothing to compare the water mesh with.
	gotW := [3]int{bodies, len(wfaces), len(wpos)}
	var expectedW, okW any
	if m.Expect != nil {
		wantW := [3]int{m.Expect["water_bodies"], m.Expect["water"], m.Expect["water_vertices"]}
		if gotW != wantW {
			return fmt.Errorf("water mesh counts differ: %v want %v", gotW, wantW)
		}
		expectedW, okW = om("bodies", wantW[0], "triangles", wantW[1], "vertices", wantW[2]), true
	}
	waterGLB := om("file", "water.glb", "bodies", bodies, "triangles", len(wfaces), "vertices", len(wpos),
		"expected", expectedW, "ok", okW, "min_m", minM, "max_m", maxM)
	var waterOut any = om()
	if water != nil {
		waterOut = water
	}
	if err := wrJSON("terrain/water.json", om("glb", waterGLB, "visual_water", waterOut)); err != nil {
		return err
	}

	// DBX: decals and splines
	terrainTree, err := loadDbxTree(terrainDbxPath)
	if err != nil {
		return err
	}
	levelInfo := st.info("Levels/" + m.Level + ".dbx")
	levelTree, err := loadDbxTree(filepath.Join(root, "dbx", filepath.FromSlash(treeRel(levelInfo.Name)+".json")))
	if err != nil {
		return err
	}
	decalJSON, decalByGuid, _ := exportDecals(terrainTree, query, prefix+stem+".dbx")
	decalJSON.set("material_partitions_in_archives", fmt.Sprintf("see material_partition_check: True where %smaterials/<name>.dbx is in the archives", strings.ToLower(prefix)))
	splineJSON, splineRows := exportSplines(levelTree, terrainTree, query, "Levels/"+m.Level+".dbx", prefix, stem)
	if err := wrJSON("terrain/splines.json", splineJSON); err != nil {
		return err
	}
	var decalRowList []*omap
	for _, in := range dInstances(terrainTree) {
		if f := decalByGuid[in.guid]; f != nil {
			decalRowList = append(decalRowList, f)
		}
	}

	// 3. material map
	materialName := prefix + stem + "-MaterialMap.res"
	mres, mblocks, blocks, matNames, structure, err := decodeMaterialMap(mustRead(st, materialName))
	if err != nil {
		return err
	}
	if err := wr("terrain/layers/material_map_blocks.bin", concatBytes(blocks)); err != nil {
		return err
	}
	grid, err := newMaterialGrid(blocks, mres, centralLo, centralSize)
	if err != nil {
		return err
	}
	full := grid.full()
	if err := wr("terrain/layers/material_map.png", pngBytes(mres, mres, full, materialColors[:max(7, len(matNames))])); err != nil {
		return err
	}
	var hist [256]int
	for _, v := range full {
		hist[v]++
	}
	matDbxInfo := st.info(prefix + stem + "-MaterialMap.dbx")
	matTree, err := loadDbxTree(filepath.Join(root, "dbx", filepath.FromSlash(treeRel(matDbxInfo.Name)+".json")))
	if err != nil {
		return err
	}
	var dbxNames []string
	if insts := dInstances(matTree); len(insts) > 0 {
		l, _ := dFields(insts[0]).mustGet("MaterialNames").([]any)
		for _, x := range l {
			dbxNames = append(dbxNames, pyStrOf(x))
		}
	}
	waterLevel := wpos[0][1]
	for _, p := range wpos {
		waterLevel = math.Max(waterLevel, p[1])
	}
	matTests := materialTests(grid, matNames, query, waterLevel, splineRows, wpos, full, centralLo, centralSize)
	legend := newOmap()
	var present []int
	for i, n := range matNames {
		legend.set(strconv.Itoa(i), om("name", n, "color_rgb", []int{materialColors[i][0], materialColors[i][1], materialColors[i][2]}, "cells", hist[i]))
	}
	for v := 0; v < 256; v++ {
		if hist[v] > 0 {
			present = append(present, v)
		}
	}
	matWorld := materialWorldText(tiles, mres, centralLo, centralSize)
	material := om("source", materialName, "res", mres, "blocks", mblocks, "block_cells", []int{512, 256}, "block_grid", []int{mres / 512, mres / 256},
		"structure", structure,
		"format", "u32 res; u16 block count; each block: u32 size; RLE rows; 256 u16 row sizes (sum = size). Row: byte a; if next byte equals a, the third byte n gives a repeated n+1 times; else a is one literal. Row decodes to 256 bytes, 2 cells a byte, low nibble first. Then u32 names size and NUL-separated names.",
		"world", matWorld, "names_in_file", matNames, "names_in_dbx", dbxNames, "names_equal", strSliceEq(matNames, dbxNames),
		"legend", legend, "nibble_values_present", present,
		"outputs", []string{"layers/material_map.png", "layers/material_map_blocks.bin"}, "tests", matTests)

	// 3. VisualTerrain, atlas, layers
	visualName := prefix + stem + ".Visual.res"
	atlasName := prefix + stem + ".MaskTileAtlas.res"
	atlasRaw := mustRead(st, atlasName)
	atlasPixels := atlasRaw[92:]
	atlasW, atlasH := int(binary.LittleEndian.Uint32(atlasRaw[16:])), int(binary.LittleEndian.Uint32(atlasRaw[20:]))
	if atlasW*atlasH != len(atlasPixels) {
		return fmt.Errorf("mask atlas: header %dx%d does not match %d pixel bytes", atlasW, atlasH, len(atlasPixels))
	}
	lc := &layerCtx{atlasW: atlasW, centralLo: centralLo, centralSize: centralSize}
	vd := mustRead(st, visualName)
	visual, err := parseVisual(vd)
	if err != nil {
		return err
	}
	derivation, err := deriveLayers(visual.combos, lc)
	if err != nil {
		return err
	}
	tile0 := visual.tiles[0]
	layerTokens := tileBlockLayers(lc, visual)
	cellCounts := newOcount[string]()
	for _, p := range tile0.patch {
		for _, l := range lc.maskedLayers(layerTokens[p]) {
			cellCounts.add(l, 1)
		}
	}
	controlLayers := conf.ControlLayers
	if len(controlLayers) == 0 {
		controlLayers = cellCounts.mostCommon(2)
	}
	winner := st.info(visualName).Archive
	var distRec *archRec
	for i := range records {
		r := &records[i]
		if strings.EqualFold(r.e.Name, visualName) && r.rel != winner && r.e.Live() {
			distRec = r
		}
	}
	var distCompare any
	if distRec != nil {
		p, err := distRec.arc.OpenPayload()
		if err != nil {
			return err
		}
		dist, err := p.Read(distRec.e)
		p.Close()
		if err != nil {
			return err
		}
		dv, err := parseVisual(dist)
		if err != nil {
			return err
		}
		blk := func(v *visualT) []any {
			var o []any
			for _, b := range v.blocks {
				o = append(o, []int{len(b.recs), b.nv, b.ni})
			}
			return o
		}
		var recsEq []any
		for i := range visual.blocks {
			if i < len(dv.blocks) {
				recsEq = append(recsEq, deepEq(visual.blocks[i].recs, dv.blocks[i].recs))
			}
		}
		if recsEq == nil {
			recsEq = []any{}
		}
		distCompare = om("archive", distRec.rel, "whole_file_parses", true, "diff", diffRanges(vd, dist), "blocks_package", blk(visual), "blocks_dist", blk(dv),
			"combos_equal", deepEq(visual.combos, dv.combos), "tile_tables_equal", deepEq(visual.tiles, dv.tiles), "records_equal", recsEq)
	}
	meshTests := visualMeshTests(vd, visual, query)
	source := map[string]string{}
	lt := layerTests(visual, decalRowList, lc, conf.LayerDecals, source)
	layerFiles := newOmap()
	layerSet := map[string]bool{}
	for _, t := range layerTokens {
		for _, l := range lc.maskedLayers(t) {
			layerSet[l] = true
		}
	}
	var sortedLayers []string
	for l := range layerSet {
		sortedLayers = append(sortedLayers, l)
	}
	sort.Strings(sortedLayers)
	for _, layer := range sortedLayers {
		maskPx, width, cellsPerTile, perCell := rebuildLayer(visual, layer, atlasPixels, lc, false)
		if err := wr("terrain/layers/masks/"+layer+".png", pngBytes(width, width, maskPx, nil)); err != nil {
			return err
		}
		lf := om("file", "terrain/layers/masks/"+layer+".png", "width", width, "cells_per_tile", cellsPerTile, "pixels_per_cell", perCell,
			"pixels_per_meter", float64(perCell)/(centralSize/float64(tile0.grid)))
		under, rest := maskVsMaterial(maskPx, width, grid, false, lc)
		lf.set("coverage_fraction", pyRound(float64(under.total())/float64(width*width), 4))
		lf.set("material_under_mask", materialFractions(under, matNames))
		lf.set("material_elsewhere", materialFractions(rest, matNames))
		if containsStr(controlLayers, layer) {
			under, _ := maskVsMaterial(maskPx, width, grid, true, lc)
			lf.set("control_mask_mirrored_z_material_under_mask", materialFractions(under, matNames))
			flipPx, _, _, _ := rebuildLayer(visual, layer, atlasPixels, lc, true)
			under, _ = maskVsMaterial(flipPx, width, grid, false, lc)
			lf.set("control_tile_rows_flipped_material_under_mask", materialFractions(under, matNames))
		}
		layerFiles.set(layer, lf)
	}
	n := tile0.grid
	gain := 4
	maxPatch := 0
	for _, p := range tile0.patch {
		maxPatch = max(maxPatch, int(p))
	}
	if maxPatch*4 > 255 {
		gain = 255 / maxPatch
	}
	pi := make([]byte, len(tile0.patch))
	for i, p := range tile0.patch {
		pi[i] = byte(int(p) * gain)
	}
	if err := wr("terrain/layers/patch_index_128.png", pngBytes(n, n, pi, nil)); err != nil {
		return err
	}
	if err := wr("terrain/layers/patch_index_128.u8", tile0.patch); err != nil {
		return err
	}
	if err := wr("terrain/layers/mask_tile_atlas.png", pngBytes(atlasW, atlasH, atlasPixels, nil)); err != nil {
		return err
	}
	var tileRows []any
	for _, t := range visual.tiles {
		nz := 0
		for _, v := range t.ids {
			nz += b2i(v != 0)
		}
		ph := newOcount[int]()
		for _, p := range t.patch {
			ph.add(int(p), 1)
		}
		var phl []any
		for _, k := range ph.mostCommon(6) {
			phl = append(phl, []int{k, ph.n[k]})
		}
		tileRows = append(tileRows, om("heightfield", t.hf, "atlas", t.atlas, "bounds", boundsOut(t.bounds), "atlas_pitch", t.pitch, "u32_after_pitch", t.border,
			"atlas_slots_x", t.slotsX, "atlas_slots_y", t.slotsY, "grid", t.grid, "cell_m", (t.bounds[1][0]-t.bounds[0][0])/float64(t.grid),
			"nonzero_tile_ids", nz, "patch_histogram", phl))
	}
	var combosOut []any
	aIs, bIs := 0, 0
	for _, c := range visual.combos {
		tk := lc.comboTokens[c.index]
		aEq := c.a == len(tk)
		bEq := c.b == len(lc.maskedLayers(tk))
		aIs += b2i(aEq)
		bIs += b2i(bEq)
		combosOut = append(combosOut, om("index", c.index, "patch_mask_shader", c.patch, "ug_mask_shader", c.ug, "layers", append([]string{}, tk...),
			"u32_a", c.a, "u32_b", c.b, "undergrowth_groups", len(c.groups), "a_equals_layer_count", aEq, "b_equals_masked_layer_count", bEq))
	}
	var blocksOut []any
	for _, b := range visual.blocks {
		var recs []any
		for _, r := range b.recs {
			recs = append(recs, om("shader", r.shader, "second_string", r.second, "ug_shader", r.ug, "first_index", r.first, "triangles", r.tris,
				"bounds", boundsOut(r.bounds), "flag", r.flag))
		}
		if recs == nil {
			recs = []any{}
		}
		blocksOut = append(blocksOut, om("table_offset", b.tableOffset, "vertices", b.nv, "indices", b.ni, "vertex_offset", b.vOff, "index_offset", b.iOff,
			"zero_padding_bytes", b.zeroPadBytes, "records", recs))
	}
	if err := wrJSON("terrain/layers/visual_terrain.json", om(
		"source", visualName, "tile_count_u32", visual.tileCount, "whole_file_parse", true,
		"format", "u32 tiles; N decal mesh blocks (u32 records; record: shader, second string, ug shader, u32 first index, u32 triangles, 6f bounds, u32 flag; u32 vertices, u32 vertex bytes, u32 indices; 28-byte vertices; u32 indices; zero padding); u32 combinations; combination records; u32 tiles; tile records (6f bounds, u32 66, 1, 15, 7, N; N*N of 4 u16 atlas ids; N*N of 4 u8 cells-per-tile; u32 N; N*N u8 combination index; heightfield and atlas names)",
		"decal_mesh_blocks", blocksOut, "decal_mesh_tests", meshTests, "combinations", combosOut, "tiles", tileRows, "layer_tests", lt,
		"layer_masks", layerFiles, "dist_comparison", distCompare)); err != nil {
		return err
	}
	visualOut := om("derivation", derivation, "decal_mesh_tests", meshTests, "layer_tests", lt, "layer_masks", layerFiles, "dist_comparison", distCompare,
		"combination_count", len(combosOut), "a_is_layer_count", aIs, "b_is_masked_layer_count", bIs)

	var assets []string
	lowPrefix := strings.ToLower(prefix + "undergrowth/")
	for _, e := range st.all {
		if strings.HasPrefix(strings.ToLower(e.Name), lowPrefix) {
			assets = append(assets, e.Name)
		}
	}
	sort.Strings(assets)
	if assets == nil {
		assets = []string{}
	}
	ugData, ugPngs := undergrowthData(visual, lc, assets, "terrain/layers", func(p string) string { return p })
	ugJSON := om("source", prefix+stem+".Visual.res patch section")
	for i, k := range ugData.keys {
		ugJSON.set(k, ugData.vals[i])
	}
	for _, p := range ugPngs {
		if err := wr("terrain/layers/undergrowth/"+p.mesh+".png", pngBytes(p.n, p.n, p.pixels, nil)); err != nil {
			return err
		}
	}
	if err := wrJSON("terrain/undergrowth.json", ugJSON); err != nil {
		return err
	}

	// decals.json
	type shRow struct {
		records, triangles int
		flags              map[int]bool
	}
	var shKeys []string
	byShader := map[string]*shRow{}
	for _, b := range visual.blocks {
		for _, r := range b.recs {
			row := byShader[r.shader]
			if row == nil {
				row = &shRow{flags: map[int]bool{}}
				byShader[r.shader] = row
				shKeys = append(shKeys, r.shader)
			}
			row.records++
			row.triangles += r.tris
			row.flags[r.flag] = true
		}
	}
	vts := newOmap()
	for _, k := range shKeys {
		row := byShader[k]
		var fl []int
		for f := range row.flags {
			fl = append(fl, f)
		}
		sort.Ints(fl)
		vts.set(k, om("records", row.records, "triangles", row.triangles, "flags", fl))
	}
	decalJSON.set("visual_terrain_shaders", vts)
	decalJSON.set("visual_decal_mesh_note", "Decal mesh records and tests: layers/visual_terrain.json.")
	terrainDbxEntry := st.info(prefix + stem + ".dbx")
	var shadowed any
	for i := range records {
		r := &records[i]
		if r.e.Live() && strings.EqualFold(r.e.Name, prefix+stem+".dbx") && r.rel != terrainDbxEntry.Archive {
			shadowed = om("path", "raw/_shadowed/"+strings.TrimSuffix(strings.ReplaceAll(r.rel, "/", "__"), ".fbrb")+"/"+treeRel(r.e.Name), "bytes", int(r.e.Size),
				"note", "not converted here: the winner is the copy in "+terrainDbxEntry.Archive)
			break
		}
	}
	decalJSON.set("shadowed_mp_common_copy", shadowed)
	refSet := map[string]bool{}
	if dl, ok := decalJSON.mustGet("decals").([]any); ok {
		for _, d := range dl {
			if mo, ok := d.(*omap).mustGet("Material").(*omap); ok {
				r, _ := mo.mustGet("ref").(string)
				refSet[rpart0(r)] = true
			}
		}
	}
	var refList []string
	for r := range refSet {
		refList = append(refList, r)
	}
	sort.Strings(refList)
	mpc := newOmap()
	for _, r := range refList {
		mpc.set(r, st.has(r+".dbx"))
	}
	decalJSON.set("material_partition_check", mpc)
	if err := wrJSON("terrain/decals.json", decalJSON); err != nil {
		return err
	}

	// terrain.json
	atlasHeader := make([]uint32, 8)
	for i := range atlasHeader {
		atlasHeader[i] = binary.LittleEndian.Uint32(atlasRaw[4*i:])
	}
	outerSet := func(get func(t *tHeight) int) string {
		set := map[int]bool{}
		for _, t := range tiles {
			if t != central {
				set[get(t)] = true
			}
		}
		var l []int
		for k := range set {
			l = append(l, k)
		}
		sort.Ints(l)
		return pyIntsRepr(l)
	}
	allSet := func(get func(t *tHeight) int) string {
		set := map[int]bool{}
		for _, t := range tiles {
			set[get(t)] = true
		}
		var l []int
		for k := range set {
			l = append(l, k)
		}
		sort.Ints(l)
		return pyIntsRepr(l)
	}
	texts := map[string]bool{}
	{
		stack := append([]any(nil), terrainTree...)
		for len(stack) > 0 {
			node := stack[len(stack)-1].(dnode)
			stack = stack[:len(stack)-1]
			if kids, ok := dKids(node); ok {
				stack = append(stack, kids...)
			}
			if tx := dStr(node, "text"); sourceFileRe.MatchString(tx) {
				texts[tx] = true
			}
		}
	}
	var missing []string
	for t := range texts {
		if !st.has(strings.ReplaceAll(t, "\\", "/")) {
			missing = append(missing, t)
		}
	}
	sort.Strings(missing)
	examples := missing
	if len(examples) > 20 {
		examples = examples[:20]
	}
	if examples == nil {
		examples = []string{}
	}
	joining := conf.JoiningNote
	if joining == "" {
		joining = defaultJoiningNote
	}
	contactExpected := conf.ContactExpected
	if contactExpected == "" {
		contactExpected = defaultContactExpected
	}
	sectionA := conf.SectionAMeaning
	if sectionA == "" {
		sectionA = defaultSectionAMeaning
	}
	minSample := central.samples[0]
	for _, s := range central.samples {
		minSample = min(minSample, s)
	}
	slots := "pitch " + strconv.Itoa(tile0.pitch) + " px (64 px tile with 1 px border each side), " + strconv.Itoa(tile0.slotsX) + " columns by " + strconv.Itoa(tile0.slotsY) + " rows, id = row*columns+col"
	hfData := newOmap()
	for _, in := range dInstances(terrainTree) {
		if instType(in) == "Terrain.TerrainHeightfieldData" {
			hfData.set(in.guid, dFields(in))
		}
	}
	tdInst := dFields(findInst(terrainTree, "Terrain.TerrainData"))
	old2, _ := count.mustGet("old_tool_step_2_with_closing_rows").(*omap)
	var step2Expected, step2OK any
	if m.Expect != nil {
		s2 := om("vertices", m.Expect["step2_vertices"], "triangles", m.Expect["step2"])
		step2Expected, step2OK = om("triangles", m.Expect["step2"], "vertices", m.Expect["step2_vertices"]), omapEqual(old2, s2)
	}
	terrainJSON := om(
		"source", prefix+stem+".Heightfield-*.res, read through common.Store",
		"frame", "game: metres, Y up",
		"tiles", rows,
		"sampling", om(
			"order", "rows of z, columns of x, row-major: sample index = row * res + col, first sample at the tile's lo corner",
			"position", "x = lo.x + col * dx, z = lo.z + row * dz, col and row in [0, res-1], dx = (hi.x-lo.x)/res, dz = (hi.z-lo.z)/res",
			"height", "y = lo.y + s * (hi.y - lo.y) / 65535",
			"no_closing_row", "A tile holds res samples: the last sample lies one cell before hi. No extra row exists in the source and none is added to heights/*.u16.",
			"joining", joining, "seam_numbers", "verification.seams"),
		"verification", om("triangle_counts", count, "expected_step_2", step2Expected,
			"step_2_ok", step2OK, "contact_test", contact, "contact_expected", contactExpected,
			"contact_control_spacing_extent_over_res_minus_1", contactStretched, "seams", seam),
		"suffix", om(
			"layout", "suffix = section A (u32 at 0x2d bytes) + min/max quadtree + pyramid",
			"sizes_add_up", layoutOK, "quadtree", om("format", "(u16 min, u16 max) per node, root first, each level row-major (grid 2^level), cell covers its samples and the far edge sample", "tests", treeResults),
			"section_a", om("tile", central.stem+" only", "format", "res u32 row offsets (unit 2 bytes) from the end of the table, then rows of (u16 run, u16 value), values 0..255",
				"structure", maskStruct, "file", "layers/heightfield000_section_u8.bin", "png", "layers/heightfield000_section_u8.png", "tests", maskResult, "meaning", sectionA),
			"pyramid", pyramidResult,
			"pyramid_png", fmt.Sprintf("layers/heightfield000_pyramid_%d.png", gs),
			"pyramid_meaning", fmt.Sprintf("Grid sizes prove the pyramid layout. The values are not a point sample, simple block filter or next level subsampled (numbers above); the filter is not established. Coarser grids run lower and reach 0, while the source height minimum is %d. Left in the suffix.", minSample)),
		"header", om("u32_0x18", "resolution",
			"u32_0x1c", fmt.Sprintf("quadtree levels: %d central, %s outer; node count (4^L-1)/3 confirmed by the size sum (suffix.sizes_add_up)", central.levels, outerSet(func(t *tHeight) int { return t.levels })),
			"u32_0x20", fmt.Sprintf("pyramid grid count: %d central, %s outer; sizes %s sum to the section", central.pyrLevels, outerSet(func(t *tHeight) int { return t.pyrLevels }), pyIntsRepr(central.pyramidSizes())),
			"u32_0x24", fmt.Sprintf("%d central, %s outer: unexplained", central.gap24, outerSet(func(t *tHeight) int { return t.gap24 })),
			"u32_0x28", "values "+allSet(func(t *tHeight) int { return t.gap28 }), "u8_0x2c", "values "+allSet(func(t *tHeight) int { return t.gap2c }),
			"u32_0x2d", fmt.Sprintf("byte length of suffix section A: %d central, %s outer", central.maskSection, outerSet(func(t *tHeight) int { return t.maskSection }))),
		"material_map", material,
		"layers", visualOut,
		"mask_tile_atlas", om("file", "raw/"+treeRel(st.info(atlasName).Name), "png", "layers/mask_tile_atlas.png", "header_u32", atlasHeader, "pixel_offset", 92,
			"width", atlasW, "height", atlasH,
			"format", fmt.Sprintf("8-bit one channel: pixel bytes = width*height = %d; header u32[4], u32[5] are width and height", atlasW*atlasH), "slots", slots),
		"terrain_data", tdInst,
		"heightfield_data", hfData,
		"files_missing_from_game", om("note", "Source files named in terrain DBX text fields (.raw/.png/.tga/.psd/.bmp) and absent from the archives in scope.", "examples", examples, "count", len(missing)),
		"water", "water.json, water.glb", "splines", "splines.json", "decals", "decals.json", "undergrowth", "undergrowth.json")
	if err := wrJSON("terrain/terrain.json", terrainJSON); err != nil {
		return err
	}
	fmt.Printf("terrain: %d heightfield tiles, %d layers, water %d triangles; %.1fs\n", len(tiles), len(sortedLayers), len(wfaces), time.Since(start).Seconds())
	return nil
}

func findInst(tree []any, typ string) dinst {
	for _, in := range dInstances(tree) {
		if instType(in) == typ {
			return in
		}
	}
	return dinst{n: dnode{}}
}

func mustRead(st *store, name string) []byte {
	d, err := st.read(name)
	if err != nil {
		panic(err)
	}
	return d
}

func concatBytes(parts [][]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func strSliceEq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func boundsOut(b [2][3]float64) []any {
	return []any{append([]float64(nil), b[0][:]...), append([]float64(nil), b[1][:]...)}
}

// omapEqual is dict equality (order ignored) for flat int dicts.
func omapEqual(a, b *omap) bool {
	if a == nil || b == nil || len(a.keys) != len(b.keys) {
		return false
	}
	for i, k := range a.keys {
		v, ok := b.get(k)
		if !ok || v != a.vals[i] {
			return false
		}
	}
	return true
}

func materialWorldText(tiles []*tHeight, res int, centralLo, centralSize float64) string {
	if centralSize == 2048 && res == 4096 {
		return "cell (col,row) covers x = -1024+col/2, z = -1024+row/2: the central 2048 m at 0.5 m a cell, not the 4096 m terrain; extent_fit in tests is the proof"
	}
	perM := float64(res) / centralSize
	maxHi, minLo := tiles[0].hi[0], tiles[0].lo[0]
	for _, t := range tiles {
		maxHi, minLo = math.Max(maxHi, t.hi[0]), math.Min(minLo, t.lo[0])
	}
	g := func(f float64) string { return strconv.FormatFloat(f, 'g', 6, 64) }
	return fmt.Sprintf("cell (col,row) covers x = %d+col/%s, z = %d+row/%s: the central %s m at %s m a cell, not the %s m terrain (assumed by analogy with the 2048 m central tiles); extent_fit in tests is the proof",
		int(centralLo), g(perM), int(centralLo), g(perM), g(centralSize), g(1/perM), g(maxHi-minLo))
}

// decodeWater is the visual_water block of the script (Terrains/<t>/<t>.Water.res), nil with no vertices when it does not parse.
func decodeWater(raw []byte, wpos [][3]float64, wfaces [][3]int, waterRef any, waterAsset string, st *store) (out *omap, uv []float64) {
	defer func() {
		if r := recover(); r != nil {
			out, uv = nil, nil
		}
	}()
	// the layout: parseVisualWater (worldwaterorig.go), the one reader of this resource
	vw, err := parseVisualWater(raw)
	if err != nil {
		return nil, nil
	}
	recordCount, stride := vw.first, vw.stride
	nverts := len(vw.verts) / stride
	verts := make([][18]float64, nverts)
	for i := range verts {
		for k := 0; k < 18; k++ {
			verts[i][k] = halfToFloat(binary.LittleEndian.Uint16(vw.verts[stride*i+2*k:]))
		}
	}
	icount := len(vw.indices)
	indices := make([]int, icount)
	for i := range indices {
		indices[i] = int(vw.indices[i])
	}
	var flat []int
	for _, f := range wfaces {
		flat = append(flat, f[0], f[1], f[2])
	}
	var shaders []any
	for _, sh := range vw.shaders {
		shaders = append(shaders, om("shader", sh[0], "second_string", sh[1]))
	}
	if shaders == nil {
		shaders = []any{}
	}
	var subs []any
	for _, sub := range vw.subs {
		mat, tris, first, length := sub.shader, sub.triangles, sub.first, sub.count
		ys := newOcount[float64]()
		var xs [][3]float64
		for _, ix := range indices[first : first+length] {
			ys.add(wpos[ix][1], 1)
			xs = append(xs, wpos[ix])
		}
		yl := newOmap()
		for _, k := range ys.keys {
			yl.set(pyFloatStr(k), ys.n[k])
		}
		mn, mx := make([]float64, 3), make([]float64, 3)
		for k := 0; k < 3; k++ {
			mn[k], mx[k] = xs[0][k], xs[0][k]
			for _, p := range xs {
				mn[k], mx[k] = math.Min(mn[k], p[k]), math.Max(mx[k], p[k])
			}
		}
		subs = append(subs, om("u32_0", mat, "triangles", tris, "first_index", first, "index_count", length, "y_level_vertex_refs", yl, "min_m", mn, "max_m", mx))
	}
	if subs == nil {
		subs = []any{}
	}
	tail := float64(vw.tail)
	pos := vw.end
	errMax := 0.0
	for i := range wpos {
		m := 0.0
		for k := 0; k < 3; k++ {
			m = math.Max(m, math.Abs(verts[i][k]-wpos[i][k]))
		}
		errMax = math.Max(errMax, m)
	}
	colNames := []string{"x", "y", "z", "w", "normal_x", "normal_y", "normal_z", "normal_w", "tangent_x", "tangent_y", "tangent_z", "tangent_w", "u", "v", "pad0", "pad1", "pad2", "pad3"}
	columns := newOmap()
	for k := 0; k < 18; k++ {
		col := make([]float64, len(verts))
		set := map[float64]bool{}
		for i, v := range verts {
			col[i] = v[k]
			set[v[k]] = true
		}
		mn, mx := minMaxF(col)
		columns.set(colNames[k], om("min", mn, "max", mx, "distinct", len(set)))
	}
	tlen := make([]float64, len(verts))
	var notUp []any
	for i, v := range verts {
		tlen[i] = math.Hypot(v[8], v[10])
		if !(v[4] == 0 && v[5] == 1 && v[6] == 0) {
			notUp = append(notUp, i)
		}
	}
	if notUp == nil {
		notUp = []any{}
	}
	inArch := any(nil)
	if waterAsset != "" {
		inArch = st.has(waterAsset + ".dbx")
	}
	same := len(indices) == len(flat)
	for i := 0; same && i < len(flat); i++ {
		same = indices[i] == flat[i]
	}
	for _, v := range verts {
		uv = append(uv, v[12], v[13])
	}
	out = om("file_bytes", len(raw), "parsed_to_end", pos == len(raw), "u32_first_unexplained", recordCount, "vertex_stride", stride,
		"vertex_count", nverts, "index_count", icount, "indices_identical_to_mesh_res", same, "position_max_abs_diff_to_mesh_res_m", errMax,
		"half_float_columns", columns, "tangent_xz_length", tStats(tlen, 3), "normal_not_0_1_0_vertices", notUp,
		"shaders", shaders, "submeshes", subs, "trailing_float", tail, "asset_ref", waterRef, "asset_ref_in_archives", inArch)
	return out, uv
}

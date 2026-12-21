package main

// build_terrain.py for a map other than Arica: configure_other_map, read_environment, build_water_depth and build_cells. The mutable
// package variables of worldterrain.go (wtYPerUnit, wtPlay, ...) are what the Python's module globals are; wtSetArica puts Arica's back.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bc2export/internal/glb"
	"bc2export/internal/shaderdb"
)

type wtCfg struct {
	maskRes                                    int
	y                                          float64
	play                                       [4]int
	seabed, water                              float64
	masksA, masksB, decalShaders, textures     []string
	visual                                     string
	centralRes, outerCell, tile, mapHalf       int
}

var wtAricaCfg wtCfg

func init() {
	wtAricaCfg = wtCfg{wtMaskRes, wtYPerUnit, wtPlay, wtSeabedBelow, wtWaterLevel, wtMasksA, wtMasksB, wtDecalShaders, wtTextures, wtVisualRes, wtCentralRes, wtOuterCell, wtTile, wtMapHalf}
}

func wtSetArica() {
	a := wtAricaCfg
	wtMaskRes = a.maskRes
	wtCentralRes, wtOuterCell, wtTile, wtMapHalf = a.centralRes, a.outerCell, a.tile, a.mapHalf
	wtLastOuter = wtMapHalf - wtOuterCell
	wtRingSquare = 0
	wtYPerUnit, wtPlay, wtSeabedBelow, wtWaterLevel = a.y, a.play, a.seabed, a.water
	wtMasksA, wtMasksB, wtDecalShaders, wtTextures, wtVisualRes = a.masksA, a.masksB, a.decalShaders, a.textures, a.visual
}

// wtOther is what main needs besides the module globals (the dict configure_other_map returns).
type wtOther struct {
	stem          string
	layers        []string
	unmasked      []string
	patchTextures []string
	waterNormal   any
	environment   *glb.Obj
	waterLevels   []any
	waterMeta     any // WATER_LEVEL as the JSON had it (an int on Oasis)
}

func strList(v any) []string {
	var out []string
	for _, x := range wlList(v) {
		out = append(out, asStr(x))
	}
	return out
}

func pctile(values []float64, fraction float64) float64 {
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	return s[min(len(s)-1, int(fraction*float64(len(s))))]
}

// shaderTextures is materials.json's `shaders` reduced to name -> the paths of textures_by_register (a later shader of the same name replaces).
func (c *worldCtx) shaderTextures() (map[string][]string, error) {
	m, err := loadMap(c.game, c.mapName)
	if err != nil {
		return nil, err
	}
	data, err := c.st.read(fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", m.Level))
	if err != nil {
		return nil, err
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		return nil, err
	}
	mats, err := compileMaterials(db, map[string]any{})
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, m := range mats {
		var paths []string
		for _, r := range m.ByRegister {
			paths = append(paths, r.Path)
		}
		out[m.Name] = paths
	}
	return out, nil
}

func (c *worldCtx) configureOtherMap(exp string, terrain map[string]any, problems *[]string) (*wtOther, error) {
	tiles := wlList(terrain["tiles"])
	f64 := func(v any) float64 { return v.(float64) }
	var central map[string]any
	for _, t := range tiles {
		tm := t.(map[string]any)
		lo, hi := tm["world_min_m"].([]any), tm["world_max_m"].([]any)
		if f64(lo[0]) <= 0 && 0 < f64(hi[0]) && f64(lo[2]) <= 0 && 0 < f64(hi[2]) {
			central = tm
			break
		}
	}
	if central == nil {
		return nil, fmt.Errorf("no central tile")
	}
	res, half := jIdx(central["resolution"]), int(-f64(central["world_min_m"].([]any)[0]))
	cell := central["cell_m"].([]any)
	if res != 2*half || f64(cell[0]) != 1 || f64(cell[1]) != 1 {
		return nil, fmt.Errorf("central tile: %d samples over %d m, expected 1 m cells", res, 2*half)
	}
	mapHalf, outerCell := 0, 0
	for _, t := range tiles {
		tm := t.(map[string]any)
		if jIdx(tm["resolution"]) == res {
			continue
		}
		for _, k := range []string{"world_min_m", "world_max_m"} {
			for _, a := range []int{0, 2} {
				mapHalf = max(mapHalf, int(math.Abs(f64(tm[k].([]any)[a]))))
			}
		}
		outerCell = int(f64(tm["cell_m"].([]any)[0]))
	}
	single := mapHalf == 0 && outerCell == 0 // a map with the central tile only (MP_004): the geometry stays
	wtCentralRes, wtTile = res, half
	if !single {
		// outer tiles: 64 samples over the central tile's half size each, one cell size; or (MP_002) a ring of square tiles of their own samples
		wtRingSquare = 0
		cells := map[int]bool{}
		minSize, maxCell := 0, 0
		for _, t := range tiles {
			tm := t.(map[string]any)
			if jIdx(tm["resolution"]) == res {
				continue
			}
			tc, lo, hi := tm["cell_m"].([]any), tm["world_min_m"].([]any), tm["world_max_m"].([]any)
			cells[int(f64(tc[0]))] = true
			maxCell = max(maxCell, int(f64(tc[0])))
			if size := int(f64(hi[0]) - f64(lo[0])); minSize == 0 || size < minSize {
				minSize = size
			}
		}
		if len(cells) > 1 {
			outerCell, wtRingSquare = maxCell, minSize
			for _, t := range tiles {
				tm := t.(map[string]any)
				if jIdx(tm["resolution"]) == res {
					continue
				}
				tc, lo, hi := tm["cell_m"].([]any), tm["world_min_m"].([]any), tm["world_max_m"].([]any)
				if f64(tc[0]) != f64(tc[1]) || float64(jIdx(tm["resolution"]))*f64(tc[0]) != f64(hi[0])-f64(lo[0]) {
					return nil, fmt.Errorf("ring tiles: expected square tiles of their own samples")
				}
			}
		} else {
			for _, t := range tiles {
				tm := t.(map[string]any)
				if jIdx(tm["resolution"]) == res {
					continue
				}
				lo, hi, tc := tm["world_min_m"].([]any), tm["world_max_m"].([]any), tm["cell_m"].([]any)
				if jIdx(tm["resolution"]) != wtOuterRes || int(f64(tc[0])) != outerCell || f64(tc[0]) != f64(tc[1]) || int(f64(hi[0])-f64(lo[0])) != half {
					return nil, fmt.Errorf("outer tiles: expected 64 samples over the central tile's half size each (%d m) at one cell size", half)
				}
			}
		}
		wtMapHalf, wtOuterCell = mapHalf, outerCell
	}
	wtLastOuter = wtMapHalf - wtOuterCell
	name := central["name"].(string)
	stem := name[:strings.LastIndex(name, ".Heightfield")] // Terrains/BC1_Oasis/BC1_Oasis
	folder := stem[:strings.LastIndex(stem, "/")]
	wtYPerUnit = f64(central["y_scale_m_per_unit"])
	for _, t := range tiles {
		if f64(t.(map[string]any)["y_scale_m_per_unit"]) != wtYPerUnit {
			*problems = append(*problems, "tiles differ in their height scale")
		}
	}
	wtVisualRes = stem + ".Visual.res"

	derivation := asMap(asMap(terrain["layers"])["derivation"])
	layers := strList(derivation["layers"])
	unmasked := map[string]bool{}
	for _, n := range strList(derivation["unmasked_used"]) {
		unmasked[n] = true
	}
	var masked []string
	for _, n := range layers {
		if !unmasked[n] {
			masked = append(masked, n)
		}
	}
	if len(masked) > 8 {
		return nil, fmt.Errorf("%d masked layers, two RGBA mask textures hold 8", len(masked))
	}
	wtMasksA, wtMasksB = masked[:min(4, len(masked))], []string{}
	if len(masked) > 4 {
		wtMasksB = masked[4:]
	}
	maskRes := wtMaskRes
	for _, n := range masked {
		b, err := os.ReadFile(filepath.Join(exp, "terrain", "layers", "masks", n+".png"))
		if err != nil {
			return nil, err
		}
		maskRes = max(maskRes, int(binary.BigEndian.Uint32(b[16:])))
	}
	wtMaskRes = maskRes // the largest mask sets it

	level, err := c.levelJSON(exp)
	if err != nil {
		return nil, err
	}
	var xs, zs []float64
	for _, p := range wlList(level["placements"]) {
		m := wlList(asMap(p)["matrix"])
		xs, zs = append(xs, pyF(m[12])), append(zs, pyF(m[14]))
	}
	wtPlay = [4]int{int(math.Floor(pctile(xs, 0.01))) - 60, int(math.Floor(pctile(zs, 0.01))) - 60,
		int(math.Ceil(pctile(xs, 0.99))) + 60, int(math.Ceil(pctile(zs, 0.99))) + 60}

	wd, err := readPyJSON(filepath.Join(exp, "terrain", "water.json"))
	if err != nil {
		return nil, err
	}
	wg := asMap(asMap(wd)["glb"])
	minY, maxY := wlList(wg["min_m"])[1], wlList(wg["max_m"])[1]
	wtWaterLevel = pyF(minY)
	wtSeabedBelow = wtWaterLevel - 5.0
	levels := map[float64]bool{}
	var waterLevels []any
	for _, y := range []any{minY, maxY} {
		r := pyRoundAny(y, 4)
		if !levels[pyF(r)] {
			levels[pyF(r)] = true
			waterLevels = append(waterLevels, r)
		}
	}
	sort.Slice(waterLevels, func(i, j int) bool { return pyF(waterLevels[i]) < pyF(waterLevels[j]) })

	// Textures: everything the terrain's patch shaders, its decal shaders and its water shader name.
	shaders, err := c.shaderTextures()
	if err != nil {
		return nil, err
	}
	vb, err := os.ReadFile(filepath.Join(exp, "terrain", "layers", "visual_terrain.json"))
	if err != nil {
		return nil, err
	}
	var visual map[string]any
	if err := json.Unmarshal(vb, &visual); err != nil {
		return nil, err
	}
	records := wlList(wlList(visual["decal_mesh_blocks"])[wtDecalBlock].(map[string]any)["records"])
	type flagName struct {
		flag int
		name string
	}
	seen := map[flagName]bool{}
	var decalNames []flagName
	recShaders := map[string]bool{}
	for _, r := range records {
		rm := r.(map[string]any)
		sh := rm["shader"].(string)
		recShaders[sh] = true
		fn := flagName{jIdx(rm["flag"]), sh[strings.LastIndex(sh, "/")+1:]}
		if !seen[fn] {
			seen[fn] = true
			decalNames = append(decalNames, fn)
		}
	}
	sort.Slice(decalNames, func(i, j int) bool {
		if decalNames[i].flag != decalNames[j].flag {
			return decalNames[i].flag < decalNames[j].flag
		}
		return decalNames[i].name < decalNames[j].name
	})
	wtDecalShaders = nil
	for i, fn := range decalNames {
		wtDecalShaders = append(wtDecalShaders, fn.name)
		if fn.flag != i {
			*problems = append(*problems, fmt.Sprintf("decal flags are not 0..n-1: %v", decalNames))
		}
	}
	textures := func(prefix string) []string {
		set := map[string]bool{}
		for name, paths := range shaders {
			if strings.HasPrefix(strings.ToLower(name), strings.ToLower(prefix)) {
				for _, p := range paths {
					set[p] = true
				}
			}
		}
		return sortedKeys(set)
	}
	patch := textures(stem + "/PatchMaskShaders/")
	decalSet := map[string]bool{}
	for sh := range recShaders {
		for _, p := range textures(sh) {
			decalSet[p] = true
		}
	}
	var waterShaders []string
	for name := range shaders {
		if strings.HasPrefix(strings.ToLower(name), strings.ToLower(folder+"/Shaders/")) && strings.Contains(strings.ToLower(name), "water") {
			waterShaders = append(waterShaders, name)
		}
	}
	sort.Strings(waterShaders)
	last := func(p string) string { return p[strings.LastIndex(p, "/")+1:] }
	var waterNormal []string
	if len(waterShaders) > 0 {
		wt := textures(waterShaders[0])
		for _, p := range wt {
			if strings.HasSuffix(p, "_N") && !strings.Contains(strings.ToLower(last(p)), "spec") {
				waterNormal = append(waterNormal, p)
			}
		}
		if len(waterNormal) == 0 {
			for _, p := range wt {
				if strings.HasSuffix(strings.ToLower(last(p)), "_nm") {
					waterNormal = append(waterNormal, p)
				}
			}
		}
		if len(waterNormal) == 0 && len(wt) == 1 {
			waterNormal = wt
		}
	}
	if len(waterNormal) != 1 {
		*problems = append(*problems, fmt.Sprintf("water normal map: %v from %v", waterNormal, waterShaders))
	}
	env, sky, err := c.readEnvironment(exp, problems)
	if err != nil {
		return nil, err
	}
	wtTextures = append(append(append(append([]string{}, patch...), sortedKeys(decalSet)...), waterNormal...), sky...)
	o := &wtOther{stem: stem, layers: layers, unmasked: sortedKeys(unmasked), environment: env, waterLevels: waterLevels, waterMeta: minY}
	for _, p := range patch {
		o.patchTextures = append(o.patchTextures, last(p))
	}
	sort.Strings(o.patchTextures)
	if len(waterNormal) > 0 {
		o.waterNormal = last(waterNormal[0])
	}
	return o, nil
}

// readEnvironment is read_environment: sky and sun of the map's one weather state, from level.json. Returns the sky texture game paths too.
func (c *worldCtx) readEnvironment(exp string, problems *[]string) (*glb.Obj, []string, error) {
	level, err := c.levelJSON(exp)
	if err != nil {
		return nil, nil, err
	}
	partitions := asMap(asMap(level["environment"])["partitions"])
	var entity, systems []map[string]any
	for _, i := range wlList(level["instances"]) {
		if im := asMap(i); im["type"] == "GameSharedResources.WeatherStateEntityData" {
			entity = append(entity, asMap(im["fields"]))
		}
	}
	type row struct {
		name   string
		guid   string
		fields map[string]any
	}
	byType := map[string][]row{}
	pnames := sortedKeys(partitions)
	for _, name := range pnames {
		for _, item := range wlList(partitions[name]) {
			im := asMap(item)
			kind := asStr(im["type"])
			byType[kind] = append(byType[kind], row{name, strings.ToLower(asStr(im["guid"])), asMap(im["fields"])})
			if kind == "Weather.WeatherSystemData" {
				systems = append(systems, asMap(im["fields"]))
			}
		}
	}
	// The state the level shows: the `State` (an index into WeatherSystemData.States) of the WeatherStateEntityData that transitions on
	// spawn (StartTransitionOnSpawn 1; the others are the win / custom states). MP_004: GR_Custom 4 = MP04_Noon2 (its other three entities
	// State 5 / 6 / 5 are the win states; every DefaultState 4); MP_007 2 = State1; MP_005 CQ_custom 2; MP_009CQ 1 = MP09_Default_01b;
	// MP_SP_005CQ 11 = Canyon; Arica 4. When the spawn entities disagree or none is marked: the DefaultState every entity agrees on. Only
	// then the old guess, a partition named /States/Default/. States are matched by their game path (the ref without its guid), so the
	// engine's generic weather/default/states/default never matches a level's own <system>/States/Default.
	agreed := func(field string, spawnOnly bool) int {
		v, seen := -1, false
		for _, e := range entity {
			if spawnOnly && asStr(asMap(e["StartTransitionOnSpawn"])["bytes"]) != "01" {
				continue
			}
			f, ok := e[field]
			if !ok {
				return -1
			}
			n := jInt(asMap(f)["i"])
			if seen && n != v {
				return -1
			}
			v, seen = n, true
		}
		return v
	}
	initial, current := "", ""
	if len(entity) >= 1 && len(systems) == 1 {
		states := wlList(systems[0]["States"])
		statePath := func(i int) string {
			if 0 <= i && i < len(states) {
				return strings.ToLower(rsplit0(asStr(asMap(states[i])["ref"])))
			}
			return ""
		}
		initial = statePath(agreed("State", true))
		current = statePath(agreed("DefaultState", false))
	}
	pickState := func(rows []row, state string) []row {
		var out []row
		for _, r := range rows {
			if n := strings.ToLower(r.name); strings.HasPrefix(n, state+"/") || n == state+".dbx" {
				out = append(out, r)
			}
		}
		return out
	}
	levelState := "" // the game path of the state the level names, when one was found (written as environment.state; null = a guess or none)
	for kind, rows := range byType {
		if len(rows) <= 1 {
			continue
		}
		taken := false
		for _, state := range []string{initial, current} {
			if state == "" {
				continue
			}
			if chosen := pickState(rows, state); len(chosen) == 1 {
				fmt.Printf("note: %s: %d weather states, the level's state %s taken\n", kind, len(rows), state)
				byType[kind] = chosen
				taken = true
				levelState = state
				break
			}
		}
		if taken {
			continue
		}
		var def []row
		for _, r := range rows {
			if strings.Contains(r.name, "/States/Default/") {
				def = append(def, r)
			}
		}
		if len(def) == 1 {
			fmt.Printf("note: %s: %d weather states, the Default one taken (a guess)\n", kind, len(rows))
			byType[kind] = def
		}
	}
	one := func(kind string) map[string]any {
		rows := byType[kind]
		if len(rows) != 1 {
			*problems = append(*problems, fmt.Sprintf("%s: %d objects, expected one weather state", kind, len(rows)))
		}
		if len(rows) == 0 {
			return map[string]any{}
		}
		return rows[0].fields
	}
	value := func(field any) any {
		f := asMap(field)["f"]
		if l, ok := f.([]any); ok {
			return l[:min(3, len(l))]
		}
		return f
	}
	settings, static, clouds := one("Weather.WeatherSystemSettings"), one("Weather.StaticCloudLayerData"), one("Weather.DynamicCloudLayerData")
	sky, sun, light := one("Weather.DynamicSkyData"), one("Weather.DynamicSunData"), one("Weather.DynamicOutdoorLightData")
	panorama := asMap(clouds["PanoramicCloudLayer"])
	names := map[string]string{}
	var skyTextures []string
	for _, key := range []string{"PanoramicTexture", "PanoramicAlphaTexture"} {
		field := asMap(asMap(static["PanoramicCloudLayer"])[key])
		if ref := asStr(field["ref"]); ref != "" {
			target := ref[:strings.LastIndex(ref, "/")]
			if n, ok := c.st.textureName(target); ok {
				names[key] = n
			} else {
				*problems = append(*problems, fmt.Sprintf("%s %s not in the exported textures", key, target))
			}
		}
	}
	for _, key := range []string{"PanoramicTexture", "PanoramicAlphaTexture"} {
		if n := names[key]; n != "" {
			skyTextures = append(skyTextures, n)
		}
	}
	nameOrNil := func(key string) any {
		if n := names[key]; n != "" {
			return n[strings.LastIndex(n, "/")+1:]
		}
		return nil
	}
	var blend any
	if v, ok := settings["PanoramicCloudBlendMode"]; ok {
		blend = v
	}
	// The rest of the state for the client's original post chain (client/render/env-from-weather.js): sky base terms, sun halo, tone map and
	// colour correction, the environment fog's line points and distances. A missing object leaves its fields null.
	state, post, fog := one("Weather.WeatherSystemState"), one("Render.DynamicPostProcessData"), one("Weather.DynamicFogData")
	coefficient := func(field any) any { // the constant term (index 3) of a HorizontalCoefficients row
		if l, ok := asMap(field)["f"].([]any); ok && len(l) >= 4 {
			return l[3]
		}
		return nil
	}
	pair := func(field any) any {
		if l, ok := asMap(field)["f"].([]any); ok && len(l) >= 2 {
			return l[:2]
		}
		return nil
	}
	// The state's LensFlare (Weather.DynamicLensFlareData, the lens flare chain of the post pass): the state names it by a ref whose last part is the
	// partition guid; a state without the field (the win / dawn states, Isla ...) has no flare chain and the client's flare input stays black. null = none.
	var lensFlare any
	if ref := asStr(asMap(state["LensFlare"])["ref"]); ref != "" {
		guid := strings.ToLower(ref[strings.LastIndex(ref, "/")+1:])
		for _, r := range byType["Weather.DynamicLensFlareData"] {
			if r.guid != guid {
				continue
			}
			f := r.fields
			lensFlare = glb.NewObj("threshold", value(f["BloomThreshold"]), "count", jInt(asMap(f["BloomFlareCount"])["i"]), "blur_scale", value(f["BlurScale"]),
				"colors", []any{value(f["Color1"]), value(f["Color2"]), value(f["Color3"]), value(f["Color4"])},
				"texcoords", []any{value(f["TexCoord1"]), value(f["TexCoord2"]), value(f["TexCoord3"]), value(f["TexCoord4"])},
				"sun_bleed", value(f["SunBleedColor"]))
		}
		if lensFlare == nil {
			*problems = append(*problems, "LensFlare "+ref+" is not among the weather partitions")
		}
	}
	env := glb.NewObj(
		"sky", glb.NewObj("panorama", nameOrNil("PanoramicTexture"), "alpha", nameOrNil("PanoramicAlphaTexture"), "blend", blend,
			"rotation", value(panorama["Rotation"]), "transparency", value(panorama["Trancparency"]), "uv_max_y", value(panorama["PanoramicUVMaxY"]),
			"haze", value(sky["HazeColor"]), "additive_threshold", value(panorama["AdditiveThreshhold"]),
			"horizontal", []any{coefficient(sky["HorizontalCoefficientsR"]), coefficient(sky["HorizontalCoefficientsG"]), coefficient(sky["HorizontalCoefficientsB"])},
			"horizontal_gain", value(sky["HorizontalGain"]), "haze_fade", []any{value(sky["HazeFadeMin"]), value(sky["HazeFadeMax"])},
			"halo", value(sky["HaloColor"]), "halo_back", value(sky["HaloBackReflectionGain"])),
		"sun", glb.NewObj("theta", value(sun["Theta"]), "phi", value(sun["Phi"]), "color", value(sun["Color"]), "size", value(sun["Size"]), "gain", value(sun["Gain"])),
		"light", glb.NewObj("key", value(light["KeyColor"]), "key_intensity", value(light["KeyColorIntensity"]), "top", value(light["TopColor"]),
			"top_intensity", value(light["TopColorIntensity"]), "bottom", value(light["BottomColor"]), "bottom_intensity", value(light["BottomColorIntensity"])),
		"post", glb.NewObj("brightness", value(post["Brightness"]), "contrast", value(post["Contrast"]), "saturation", value(post["Saturation"]),
			"hue", value(post["Hue"]), "middle_gray", value(post["MiddleGray"]), "min_exposure", value(post["MinExposure"]),
			"max_exposure", value(post["MaxExposure"]), "adjust_time", value(post["TonemapAdjustTime"]),
			// Shader bloomScale = this x GlobalPostProcessSettings+0x168 (2.0) (re:S0940, re:S2635).
			"bloom_scale", value(post["BloomScale"]),
			// The state's lens flare chain data (the post pass adds its texture), null when the state has none.
			"lens_flare", lensFlare),
		"fog", glb.NewObj("points", []any{pair(fog["LinearPoint1"]), pair(fog["LinearPoint2"]), pair(fog["LinearPoint3"])},
			"zmin", value(state["Zmin"]), "view_distance", value(state["ViewDistance"]), "world_view_distance", value(state["WorldViewDistance"])))
	if rows := byType["Render.DynamicPostProcessData"]; levelState == "" && len(rows) == 1 {
		// One state only (Oasis, Harvest Day, NAM_MP_002CQ): nothing to choose. Its folder stands for its name.
		levelState = strings.ToLower(rsplit0(rows[0].name))
	}
	if levelState != "" {
		env.Set("state", levelState)
	} else {
		env.Set("state", nil)
	}
	return env, skyTextures, nil
}

func jInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	return -1
}

// buildWaterDepth is build_water_depth: R8 like buildDepth, with the height of the water mesh itself instead of one constant.
func (h *wtHeights) buildWaterDepth(pos []float32, idx []uint32) []byte {
	cell := float64(2*wtMapHalf) / wtDepthRes
	n := wtDepthRes * wtDepthRes
	top := make([]float64, n)
	has := make([]bool, n)
	for t := 0; t+2 < len(idx); t += 3 {
		pt := func(k int) (float64, float64, float64) {
			i := int(idx[t+k]) * 3
			return float64(pos[i]), float64(pos[i+1]), float64(pos[i+2])
		}
		ax, ay, az := pt(0)
		bx, by, bz := pt(1)
		cx, cy, cz := pt(2)
		area := float64((bx-ax)*(cz-az)) - float64((bz-az)*(cx-ax))
		if area == 0 {
			continue
		}
		c0 := max(0, int(math.Floor((math.Min(ax, math.Min(bx, cx))+float64(wtMapHalf))/cell-0.5)))
		c1 := min(wtDepthRes-1, int(math.Ceil((math.Max(ax, math.Max(bx, cx))+float64(wtMapHalf))/cell-0.5)))
		r0 := max(0, int(math.Floor((math.Min(az, math.Min(bz, cz))+float64(wtMapHalf))/cell-0.5)))
		r1 := min(wtDepthRes-1, int(math.Ceil((math.Max(az, math.Max(bz, cz))+float64(wtMapHalf))/cell-0.5)))
		for r := r0; r <= r1; r++ {
			z := float64(-wtMapHalf) + (float64(r)+0.5)*cell
			for c := c0; c <= c1; c++ {
				x := float64(-wtMapHalf) + (float64(c)+0.5)*cell
				u := (float64((bx-x)*(cz-z)) - float64((bz-z)*(cx-x))) / area
				v := (float64((cx-x)*(az-z)) - float64((cz-z)*(ax-x))) / area
				w := 1 - u - v
				if u >= -1e-9 && v >= -1e-9 && w >= -1e-9 {
					y := float64(u*ay) + float64(v*by) + float64(w*cy)
					k := r*wtDepthRes + c
					if !has[k] || y > top[k] {
						top[k], has[k] = y, true
					}
				}
			}
		}
	}
	out := make([]byte, n)
	for r := 0; r < wtDepthRes; r++ {
		z := float64(-wtMapHalf) + (float64(r)+0.5)*cell
		for c := 0; c < wtDepthRes; c++ {
			if k := r*wtDepthRes + c; has[k] {
				depth := top[k] - h.metres(float64(-wtMapHalf)+(float64(c)+0.5)*cell, z)
				out[k] = byte(min(max(int(math.RoundToEven(depth/wtDepthUnit)), 0), 255))
			}
		}
	}
	return out
}

// buildCells is build_cells: grid x grid bytes over the central tile (row z, column x), the layers of each cell's patch shader that no mask carries.
func buildCells(terrainDir string, layers []string, byCombination bool, problems *[]string) ([]byte, int, error) {
	vb, err := os.ReadFile(filepath.Join(terrainDir, "layers", "visual_terrain.json"))
	if err != nil {
		return nil, 0, err
	}
	var visual map[string]any
	if err := json.Unmarshal(vb, &visual); err != nil {
		return nil, 0, err
	}
	combos := map[int][]string{}
	for _, c := range wlList(visual["combinations"]) {
		cm := c.(map[string]any)
		combos[jIdx(cm["index"])] = strList(cm["layers"])
	}
	grid := 0
	for _, t := range wlList(visual["tiles"]) {
		b := wlList(t.(map[string]any)["bounds"])[0].([]any)
		if b[0].(float64) == -float64(wtTile) && b[1].(float64) == 0 && b[2].(float64) == -float64(wtTile) {
			grid = jIdx(t.(map[string]any)["grid"])
			break
		}
	}
	if grid == 0 {
		return nil, 0, fmt.Errorf("no tile of the visual terrain at the central tile's corner")
	}
	index, err := os.ReadFile(filepath.Join(terrainDir, "layers", "patch_index_128.u8"))
	if err != nil {
		return nil, 0, err
	}
	if grid*grid != len(index) {
		return nil, 0, fmt.Errorf("patch index: %d bytes for a grid of %d", len(index), grid)
	}
	layerIndex := func(name string) int {
		for i, l := range layers {
			if l == name {
				return i
			}
		}
		panic("layer " + name)
	}
	has := func(names []string, n string) bool {
		for _, x := range names {
			if x == n {
				return true
			}
		}
		return false
	}
	out := make([]byte, grid*grid)
	for k, combo := range index {
		names := combos[int(combo)]
		if byCombination {
			out[k] = combo
			continue
		}
		v := 0
		if has(names, "Cliffs") {
			v |= 1
		}
		if has(names, "SeaFloor") {
			v |= 2
		}
		out[k] = byte(v | layerIndex(names[0])<<2)
	}
	// Agreement with the masks, per masked layer, rows of z as the masks are and transposed: only a problem when the transposed one fits better.
	for _, name := range append(append([]string{}, wtMasksA...), wtMasksB...) {
		mask, err := maskAtFullSize(terrainDir, name)
		if err != nil {
			return nil, 0, err
		}
		per := wtMaskRes / grid
		var disagree [2]int
		for r := 0; r < grid; r++ {
			for c := 0; c < grid; c++ {
				block := false
			scan:
				for i := 0; i < per; i++ {
					for j := 0; j < per; j++ {
						if mask[(r*per+i)*wtMaskRes+c*per+j] != 0 {
							block = true
							break scan
						}
					}
				}
				for key, rc := range [2][2]int{{r, c}, {c, r}} {
					if has(combos[int(index[rc[0]*grid+rc[1]])], name) != block {
						disagree[key]++
					}
				}
			}
		}
		if disagree[0] > disagree[1] {
			*problems = append(*problems, name+": the patch index agrees better with the mask transposed")
		}
	}
	return out, grid, nil
}

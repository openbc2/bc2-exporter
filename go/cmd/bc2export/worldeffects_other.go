package main

// build_effects.py, the rows of LEVELS other than Arica's (so far Oasis, BC1_Oasis_CQ): the level constants (fxUseLevel), the wrecks' effects
// read from the wreck blueprints (wreck_effects) and the boats' wake and spray (water_effects, water.png).

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"bc2export/internal/glb"
)

type fxRow struct {
	level, dir, materials, atlas string
	wrecks, effects              []kv
	placedKinds, placedSkipped   []string
	bursts                       []kv
	cellSlots                    map[[2]int][2]int
	water                        []string
	fromWrecks                   bool
	stateEffects                 []string // wreck game paths whose first part's HealthState Effects count (MP_004)
	transform16                  bool
	gameEffects                  bool
}

var fxArica = fxRow{level: "levels/MP_006CQ", dir: "levels/mp_006cq", materials: "levels/mp_006cq/Materials_Win32", atlas: "Levels/MP_006CQ/emittertexturealpha",
	wrecks: fxWrecks, effects: weFxEffects, placedKinds: fxPlacedKinds, bursts: fxBursts, cellSlots: fxCellSlots}

// build_world.py OASIS_VEHICLES / OASIS_WRECKS (the game path of each; humvee, cobra, pwc, m3a3, bmd3 in that order).
var fxOasisModels = []string{"humvee", "cobra", "pwc", "m3a3", "bmd3"}
var fxOasisVehicles = map[string]string{
	"humvee": "Objects/Vehicles/Land/Humvee/Humvee", "cobra": "Objects/Vehicles/Land/Cobra/Cobra", "pwc": "Objects/Vehicles/Sea/PWC/PWC_test",
	"m3a3": "Objects/Vehicles/Land/M3A3/M3A3", "bmd3": "Objects/Vehicles/Land/BMD3/BMD3",
}
var fxOasisWrecks = map[string]string{
	"humvee": "Objects/Vehicles/Land/Humvee/Humvee_Wreck", "cobra": "Objects/Vehicles/Land/Cobra/Cobra_Wreck", "pwc": "Objects/Vehicles/Sea/PWC/PWC_Wreck",
	"m3a3": "Objects/Vehicles/Land/M3A3/M3A3_Wreck", "bmd3": "Objects/Vehicles/Land/BMD3/BMD3_Wreck",
}

func fxOasisRow() fxRow {
	r := fxRow{level: "levels/BC1_Oasis_CQ", dir: "levels/bc1_oasis_cq", materials: "levels/bc1_oasis_cq/materials_win32",
		atlas: "Levels/BC1_Oasis_CQ/emittertexturealpha", cellSlots: map[[2]int][2]int{}, fromWrecks: true, water: []string{"pwc"},
		placedKinds: []string{"fx_amb_bc1_oasis_smokepillardense_xxl", "fx_amb_mp06_smokepillardense_xxl", "fx_ambwar_mp06_softsmoke_m_01"},
		placedSkipped: []string{"fx_generic_mist_area_coast_m", "fx_amb_bags_all_01_area", "fx_amb_mp06_debris_flying_area_slow_m", "fx_amb_mp06_debris_flying_spot_m",
			"fx_amb_mp06_debris_flying_spot_s", "fx_amb_mp06_debris_flying_spot_slow_m", "fx_amb_mp06_sandmist_l", "fx_amb_mp06_sandmist_m"}}
	for _, m := range fxOasisModels {
		if m != "pwc" {
			r.wrecks = append(r.wrecks, kv{m, fxOasisWrecks[m]})
		}
	}
	r.bursts = append([]kv{}, fxBursts[:3]...)
	for _, m := range fxOasisModels {
		r.bursts = append(r.bursts, kv{m, fxOasisVehicles[m]})
		if m != "pwc" {
			r.bursts = append(r.bursts, kv{m + "_wreck", fxOasisWrecks[m]})
		}
	}
	return r
}

// build_world.py MP004_VEHICLES / MP004_WRECKS (model, game path; the order of the dicts).
var fxMp004Models = []string{"ah60", "mi24", "pbl"}
var fxMp004Vehicles = map[string]string{"ah60": "Objects/Vehicles/Air/AH60/AH60", "mi24": "Objects/Vehicles/Air/Mi24/Mi24", "pbl": "Objects/Vehicles/Sea/Pbl/Pbl"}
var fxMp004Wrecks = []kv{
	{"ah60", "Objects/Vehicles/Air/AH60/AH60_Wreck_Main"}, {"ah60_front", "Objects/Vehicles/Air/AH60/AH60_Wreck_Front"},
	{"ah60_tail", "Objects/Vehicles/Air/AH60/AH60_Wreck_Tail"}, {"mi24", "Objects/Vehicles/Air/Mi24/Mi24_Wreck_Main"},
	{"mi24_tail", "Objects/Vehicles/Air/Mi24/Mi25_Wreck_Tail"}, {"pbl", "Objects/Vehicles/Sea/Pbl/Pbl_Wreck"},
}

func fxMp004Row() fxRow {
	r := fxRow{level: "levels/MP_004", dir: "levels/mp_004", materials: "levels/mp_004/materials_win32", atlas: "Levels/MP_004/emittertexturealpha",
		placedKinds: []string{"fx_amb_mp04_heavyfire_l", "fx_amb_mp04_smokepillarsoft_xl"}, placedSkipped: []string{"factorysmoke_01"},
		cellSlots: map[[2]int][2]int{}, fromWrecks: true, transform16: true, water: []string{"pwc", "pbl"}}
	r.wrecks = []kv{{"m3a3", fxOasisWrecks["m3a3"]}}
	r.bursts = append([]kv{}, fxBursts[:3]...)
	r.bursts = append(r.bursts, kv{"pwc", fxOasisVehicles["pwc"]}, kv{"m3a3", fxOasisVehicles["m3a3"]}, kv{"m3a3_wreck", fxOasisWrecks["m3a3"]})
	for _, w := range fxMp004Wrecks {
		r.wrecks = append(r.wrecks, w)
		r.stateEffects = append(r.stateEffects, w.v)
	}
	for _, m := range fxMp004Models {
		var wp string
		for _, w := range fxMp004Wrecks {
			if w.k == m {
				wp = w.v
			}
		}
		r.bursts = append(r.bursts, kv{m, fxMp004Vehicles[m]}, kv{m + "_wreck", wp})
	}
	return r
}

// MP_001 (import_mapy step 26): wrecks of Arica's M1A2 and T90 and Oasis's M3A3 and BMD3 (the quad's wreck names no effect), bursts as Arica's
// plus the M3A3 and BMD3 and their wrecks; fires and one debris smoke column placed, burning ash, flying debris and the muzzle flash left out by name.
func fxMp001Row() fxRow {
	r := fxRow{level: "levels/MP_001", dir: "levels/mp_001", materials: "levels/mp_001/materials_win32", atlas: "Levels/MP_001/emittertexturealpha",
		placedKinds: []string{"fx_amb_mp01_fire_s", "fx_amb_mp01_fire_l", "fx_amb_mp01_fire_xxl", "fx_amb_mp01_debris_smoke_area_xl"},
		placedSkipped: []string{"fx_amb_mp01_burningash_area_l", "fx_amb_mp01_burningash_area_m", "fx_amb_mp01_debris_flying_area_s",
			"fx_amb_mp01_debris_flying_area_xl", "fx_amb_mp01_helattack_muzzleflash"},
		cellSlots: map[[2]int][2]int{}, fromWrecks: true, transform16: true}
	r.wrecks = append(append([]kv{}, fxArica.wrecks...), kv{"m3a3", fxOasisWrecks["m3a3"]}, kv{"bmd3", fxOasisWrecks["bmd3"]})
	r.bursts = append([]kv{}, fxArica.bursts...)
	for _, m := range []string{"m3a3", "bmd3"} {
		r.bursts = append(r.bursts, kv{m, fxOasisVehicles[m]}, kv{m + "_wreck", fxOasisWrecks[m]})
	}
	return r
}

// MP_007 (build_effects.py step 30): wrecks of Oasis's M3A3 and BMD3, bursts as MP_001's; six smoke pillars placed, snow weather left out by name.
func fxMp007Row() fxRow {
	r := fxMp001Row()
	r.level, r.dir, r.materials, r.atlas = "levels/MP_007", "levels/mp_007", "levels/mp_007/materials_win32", "Levels/MP_007/emittertexturealpha"
	r.placedKinds = []string{"fx_amb_mp07_smokepillar_xxl"}
	r.placedSkipped = []string{"fx_amb_mp07_snowflakes", "fx_amb_mp07_snowstorm_l", "fx_amb_mp07_snowstorm_xl"}
	r.wrecks = []kv{{"m3a3", fxOasisWrecks["m3a3"]}, {"bmd3", fxOasisWrecks["bmd3"]}}
	return r
}

// MP_002 (build_effects.py step 34): wrecks of the M3A3 and the AH-60's three (fire from the first part's HealthState), bursts as MP_001's plus the
// AH-60 and its wreck; the level's GameEffectEntityData are placed effects.
func fxMp002Row() fxRow {
	r := fxMp001Row()
	r.level, r.dir, r.materials, r.atlas = "levels/MP_002", "levels/mp_002", "levels/mp_002/materials_win32", "Levels/MP_002/emittertexturealpha"
	r.placedKinds = []string{"fx_amb_mp2_citydistant_smokepillar_xl", "fx_smokepillardense_xl", "fx_smokepillarsoft_xl", "fx_heavyfire_xl"}
	r.placedSkipped = []string{"fx_veg_fallingleafs_green_01", "fx_amb_mp02_aa_tracers", "fx_amb_mp02_planebombing_01", "fx_amb_mp2_cruisermissiles",
		"fx_ambwar_citybomb_explosion", "fx_gasexplosion_xl", "fx_mpdetonationpack", "fx_electricalexplo_powerline_preexplo_01",
		"fx_electricalexplo_powerline_01", "fx_electrilcalexplo_powerline_flash_01", "fx_house_delay_groundsmoke",
		"fx_house_delay_crumbling", "fx_vexp_tanks", "fx_amb_mp02_victoryrus_f18_flamestrail"}
	r.wrecks = []kv{{"m3a3", fxOasisWrecks["m3a3"]}}
	for _, w := range fxMp004Wrecks {
		if strings.HasPrefix(w.k, "ah60") {
			r.wrecks = append(r.wrecks, w)
			r.stateEffects = append(r.stateEffects, w.v)
		}
	}
	r.bursts = append(r.bursts, kv{"ah60", fxMp004Vehicles["ah60"]}, kv{"ah60_wreck", fxMp004Wrecks[0].v})
	r.gameEffects = true
	return r
}

func fxUseLevel(name string) error {
	var r fxRow
	switch name {
	case "MP_006CQ":
		r = fxArica
	case "BC1_Oasis_CQ":
		r = fxOasisRow()
	case "MP_004":
		r = fxMp004Row()
	case "MP_001":
		r = fxMp001Row()
	case "MP_007":
		r = fxMp007Row()
	case "MP_002":
		r = fxMp002Row()
	default:
		return fmt.Errorf("effects: only the rows MP_006CQ, BC1_Oasis_CQ, MP_004, MP_001, MP_007 and MP_002 of build_effects.py LEVELS are ported, not %s", name)
	}
	fxApply(r)
	return nil
}

func fxApply(r fxRow) {
	fxLevel, fxDir, fxMaterials, fxAtlas = r.level, r.dir, r.materials, r.atlas
	fxWrecks, weFxEffects, fxPlacedKinds, fxPlacedSkipped, fxBursts = r.wrecks, r.effects, r.placedKinds, r.placedSkipped, r.bursts
	fxCellSlots, fxWater, fxFromWrecks = r.cellSlots, r.water, r.fromWrecks
	fxStateEffects, fxTransform16, fxGameEffects = r.stateEffects, r.transform16, r.gameEffects
}

// ---- the derived row: a level without a hand row of LEVELS gets one read from its own data. Nothing is invented; what the data does not name stays empty.

var fxFireSmoke = regexp.MustCompile(`(?i)fire|smoke|flame`)

// fxSplitPlaced is the placed-effect rule of the hand rows: the effects a level places are kept when their name says fire, smoke or flame (and
// the blueprint is an EffectEntityData, not a static model such as MP_004's factorysmoke_01); mist, ash, flying debris, leaves, snow, sand, splashes,
// muzzle flashes and the like are left out by name. (It reproduces the MP_001, Oasis, MP_004 and MP_007 tables; MP_002's hand list also leaves out
// event effects that carry "smoke" in their name, which no name rule can tell.)
func fxSplitPlaced(names []string) (kinds, skipped []string) {
	for _, n := range names {
		if fxFireSmoke.MatchString(n) {
			kinds = append(kinds, n)
		} else {
			skipped = append(skipped, n)
		}
	}
	return
}

// derivedRow is the row of a level read from its data: placed effects (ReferenceObjectData naming fx/ and the enabled GameEffectEntityData), and the
// vehicles the level's VehicleSpawnEntityData offer, with their wrecks (the SpawnedBanger of a HealthStateData whose blueprint is named *wreck*).
func (e *effectsCtx) derivedRow(name string) fxRow {
	low := strings.ToLower(name)
	r := fxRow{level: "levels/" + name, dir: "levels/" + low, materials: "levels/" + low + "/materials_win32", atlas: "Levels/" + name + "/emittertexturealpha",
		cellSlots: map[[2]int][2]int{}, fromWrecks: true, transform16: true, gameEffects: true}
	var names []string
	seen := map[string]bool{}
	var vehicles []string
	addVehicle := func(p string) {
		if !seen["v:"+p] && strings.HasPrefix(strings.ToLower(p), "objects/vehicles/") { // spawners also offer stationary weapons
			seen["v:"+p] = true
			vehicles = append(vehicles, rsplit0(p))
		}
	}
	// the Vehicles array of a spawner (one vehicle per team) holds structs, which the instance table drops: read them from the tree
	doc, err := e.c.dbxDoc(e.exp, r.level)
	if err != nil {
		panic(err)
	}
	for _, root := range dbxTree(doc) {
		for _, ch := range wlList(asMap(root)["children"]) {
			inst := asMap(ch)
			if inst["tag"] != "instance" || !strings.HasSuffix(asStr(asMap(inst["attrs"])["type"]), ".VehicleSpawnEntityData") {
				continue
			}
			for _, f := range wlList(inst["children"]) {
				if a := asMap(f); a["tag"] == "array" && asMap(a["attrs"])["name"] == "Vehicles" {
					for _, it := range wlList(a["children"]) {
						for _, v := range wlList(asMap(it)["children"]) {
							if va := asMap(asMap(v)["attrs"]); va["name"] == "Vehicle" && strings.Contains(asStr(va["ref"]), "/") {
								addVehicle(asStr(va["ref"]))
							}
						}
					}
				}
			}
		}
	}
	lvl := e.inst(r.level)
	lvl.each(func(_ string, in *wdinst) {
		ref := ""
		switch in.kind {
		case "ReferenceObjectData":
			ref = asStr(in.f["ReferencedObject"])
		case "GameEffectEntityData":
			if v, ok := in.f["Enabled"]; !ok || truthy(v) {
				ref = asStr(in.f["Effect"])
			}
		case "VehicleSpawnEntityData":
			if p := asStr(in.f["Vehicle"]); strings.Contains(p, "/") {
				addVehicle(p)
			}
		}
		if strings.HasPrefix(ref, "fx/") && !seen[lastTwo(ref)] {
			seen[lastTwo(ref)] = true
			names = append(names, lastTwo(ref)+"|"+rsplit0(ref))
		}
	})
	var kinds []string
	for _, n := range names {
		nm, path, _ := strings.Cut(n, "|")
		isEffect := false
		e.inst(path).each(func(_ string, in *wdinst) { isEffect = isEffect || in.kind == "EffectEntityData" })
		if k, _ := fxSplitPlaced([]string{nm}); len(k) == 1 && isEffect && e.texturedEmitters(r.dir, path) {
			kinds = append(kinds, nm)
		} else {
			r.placedSkipped = append(r.placedSkipped, nm)
		}
	}
	r.placedKinds = kinds
	r.bursts = append([]kv{}, fxArica.bursts[:3]...)
	// a burst needs an ExplosionEntityData with a DetonationEffect (burstKinds); a vehicle or wreck without one gets no burst (MP_009CQ's pwc_test wreck)
	detonates := func(p string) bool {
		ok := false
		e.inst(p).each(func(_ string, in *wdinst) {
			if _, s := in.f["DetonationEffect"].(string); in.kind == "ExplosionEntityData" && s && pyStr(in.f["DetonationEffect"]) != "null" {
				ok = true
			}
		})
		return ok
	}
	for _, v := range vehicles {
		model := strings.ToLower(lastOne(v))
		if detonates(v) {
			r.bursts = append(r.bursts, kv{model, v})
		}
		var wrecks []string
		e.inst(v).each(func(_ string, in *wdinst) {
			if in.kind != "HealthStateData" {
				return
			}
			if b := asStr(in.f["SpawnedBanger"]); strings.Contains(b, "/") && strings.Contains(strings.ToLower(lastOne(rsplit0(b))), "wreck") {
				p := rsplit0(b)
				for _, w := range wrecks {
					if w == p {
						return
					}
				}
				wrecks = append(wrecks, p)
			}
		})
		for i, w := range wrecks {
			key := model
			if i > 0 {
				stem := strings.ToLower(lastOne(w))
				if j := strings.Index(stem, "wreck_"); j >= 0 {
					stem = stem[j+len("wreck_"):]
				}
				key = model + "_" + stem
			}
			r.wrecks = append(r.wrecks, kv{key, w})
			if i == 0 && detonates(w) {
				r.bursts = append(r.bursts, kv{model + "_wreck", w})
			}
		}
	}
	return r
}

type fxState struct {
	path   string
	offset []any
}

// stateEffects is state_effects: the Effects of the HealthStates of a wreck's first PartComponentData, at that part's Transform (fxStateEffects wrecks only).
func (e *effectsCtx) stateEffects(gamePath string) []fxState {
	listed := false
	for _, p := range fxStateEffects {
		listed = listed || p == gamePath
	}
	if !listed {
		return nil
	}
	t := e.inst(gamePath)
	var found []fxState
	done := false
	t.each(func(_ string, in *wdinst) {
		if done || in.kind != "PartComponentData" {
			return
		}
		done = true
		for _, st := range wlList(in.f["HealthStates"]) {
			s := strings.ToLower(asStr(st))
			if s == "" {
				continue
			}
			if x := t.m[s]; x != nil && x.kind == "HealthStateData" {
				for _, ef := range wlList(x.f["Effects"]) {
					if p := asStr(ef); p != "" {
						found = append(found, fxState{rsplit0(p), translation(must(in.f, "Transform"))})
					}
				}
			}
		}
	})
	return found
}

// wreckEffects is wreck_effects: name -> game path of the effects the wrecks spawn with them (EffectComponentData that start on spawn and
// stop on unspawn) whose emitters are all screen-aligned quads that spawn no emitter of their own.
func (e *effectsCtx) wreckEffects() []kv {
	var found []kv
	have := map[string]bool{}
	for _, w := range fxWrecks {
		e.inst(w.v).each(func(_ string, in *wdinst) {
			if in.kind != "EffectComponentData" || in.f["StartTrigger"] != "ectSpawn" || in.f["StopTrigger"] != "ectUnSpawn" {
				return
			}
			path := rsplit0(asStr(must(in.f, "Effect")))
			name := lastOne(path)
			if have[name] {
				return
			}
			if e.screenQuadsOnly(path) {
				have[name] = true
				found = append(found, kv{name, path})
			} else {
				fmt.Println("wreck effect left out (not only screen quads):", name)
			}
		})
		for _, st := range e.stateEffects(w.v) {
			name := lastOne(st.path)
			if have[name] {
				continue
			}
			if e.screenQuadsOnly(st.path) {
				have[name] = true
				found = append(found, kv{name, st.path})
			} else {
				fmt.Println("wreck effect left out (not only screen quads):", name)
			}
		}
	}
	return found
}

var fxWaterBoats = map[string]string{"pwc": "Objects/Vehicles/Sea/PWC/PWC_test", "pbl": "Objects/Vehicles/Sea/Pbl/Pbl"}

type fxWaterSource struct {
	what, name, path string
	place            []any
}

// waterSources is water_sources: every VehicleWaterEffectData of a boat's WaterEffects (spray) and WaterStreakEffects (streak), at Position moved by
// the cumulative translation of the components above it.
func (e *effectsCtx) waterSources(gamePath string) []fxWaterSource {
	t := e.inst(gamePath)
	root := ""
	for _, g := range t.order {
		if t.m[g].kind == "VehicleEntityData" {
			root = g
			break
		}
	}
	if root == "" {
		panic("no VehicleEntityData in " + gamePath)
	}
	var found []fxWaterSource
	var walk func(guid string, offset [3]float64, turned bool)
	walk = func(guid string, offset [3]float64, turned bool) {
		f := t.m[guid].f
		if tr, ok := f["Transform"].([]any); ok && guid != root && len(tr) >= 12 {
			rows := tr
			if len(tr) == 16 {
				rows = nil
				for row := 0; row < 4; row++ {
					rows = append(rows, tr[4*row:4*row+3]...)
				}
			}
			for i := 0; i < 9; i++ {
				want := 0.0
				if i == 0 || i == 4 || i == 8 {
					want = 1
				}
				if d := pyF(rows[i]) - want; d > 1e-4 || d < -1e-4 {
					turned = true
				}
			}
			for i := 0; i < 3; i++ {
				offset[i] += pyF(rows[9+i])
			}
		}
		for _, field := range [][2]string{{"WaterEffects", "spray"}, {"WaterStreakEffects", "streak"}} {
			list := wlList(f[field[0]])
			if turned && len(list) > 0 {
				panic(gamePath + ": water effects under a turned component")
			}
			for _, ref := range list {
				effect := t.get(asStr(ref)).f
				pos := wlList(must(effect, "Position"))
				place := make([]any, 3)
				for i := 0; i < 3; i++ {
					place[i] = pyRound(offset[i]+pyF(pos[i]), 5)
				}
				path := rsplit0(asStr(must(effect, "Effect")))
				found = append(found, fxWaterSource{field[1], lastOne(path), path, place})
			}
		}
		for _, ch := range wlList(f["Components"]) {
			if s := strings.ToLower(asStr(ch)); s != "" {
				if _, ok := t.m[s]; ok {
					walk(s, offset, turned)
				}
			}
		}
	}
	walk(root, [3]float64{}, false)
	return found
}

// waterEffects is water_effects plus its atlas (water.png): the `water` entry of effects.json.
func (e *effectsCtx) waterEffects(boats []string) (*glb.Obj, error) {
	models, effects, emitters := glb.NewObj(), glb.NewObj(), glb.NewObj()
	for _, model := range boats {
		rows := []any{}
		for _, src := range e.waterSources(fxWaterBoats[model]) {
			rows = append(rows, glb.NewObj("kind", src.what, "effect", src.name, "place", src.place))
			if effects.Has(src.name) {
				continue
			}
			keys := []any{}
			e.inst(src.path).each(func(_ string, in *wdinst) {
				if in.kind != "EmitterEntityData" {
					return
				}
				ref := asStr(must(in.f, "Emitter"))
				key := lastTwo(ref)
				t := e.inst(fxDir + "/" + rsplit0(ref))
				var template fdict
				t.each(func(_ string, x *wdinst) {
					if template == nil && x.kind == "EmitterTemplateData" {
						template = x.f
					}
					if x.kind == "EmitterData" && truthy(x.f["Enable"]) {
						panic(key + ": spawns emitters")
					}
				})
				data := e.readEmitter(ref)
				data.Set("type", must(template, "EmittableType"))
				var sizeX, spawn fdict
				var param1 []string
				t.each(func(_ string, x *wdinst) {
					if x.kind == "UpdateSizeXData" && sizeX == nil && truthy(x.f["Enable"]) {
						sizeX = x.f
					}
					if x.kind == "SpawnPositionData" && spawn == nil && truthy(x.f["Enable"]) {
						spawn = x.f
					}
					if x.f["EmitterParameter"] == "EmitterParameter1" {
						param1 = append(param1, x.kind)
					}
				})
				if sizeX != nil {
					if c := e.curve(t, sizeX); c != nil {
						data.Set("size_x", c)
					} else {
						data.Set("size_x", nil)
					}
				} else {
					data.Set("size_x", nil)
				}
				sort.Strings(param1)
				pl := []any{}
				for _, p := range param1 {
					pl = append(pl, p)
				}
				data.Set("param1", pl)
				var pivot any = []any{0, 0, 0}
				if spawn != nil {
					if box := t.m[strings.ToLower(asStr(spawn["Pre"]))]; box != nil && box.kind == "BoxEvaluatorData" {
						pv := wlList(must(box.f, "Pivot"))
						if len(pv) > 3 {
							pv = pv[:3]
						}
						pivot = pv
					}
				}
				data.Set("box_pivot", pivot)
				emitters.Set(key, data)
				keys = append(keys, key)
			})
			effects.Set(src.name, keys)
		}
		models.Set(model, rows)
	}
	w, h, err := e.buildAtlas(emitters, e.c.root, "water.png")
	if err != nil {
		return nil, err
	}
	return glb.NewObj("image", "water.png", "models", models, "effects", effects, "emitters", emitters, "size", []any{w, h}), nil
}

// texturedEmitters: every emitter of the effect has an enabled UpdateTextureCoordsData (the atlas rectangle readEmitter needs). An effect with one that has
// none (NAM_MP_003CQ treefire: a ParticleMesh emitter, mesh particles are not drawn), or one missing from the export, is a skipped placed kind of the derived row.
func (e *effectsCtx) texturedEmitters(dir, gamePath string) (ok bool) { // dir: the row's emitter folder (fxDir is set only after derivedRow)
	defer func() { // an emitter missing from the level's export: not exportable either (as burstAvailable)
		if recover() != nil {
			ok = false
		}
	}()
	ok = true
	e.inst(gamePath).each(func(_ string, in *wdinst) {
		if in.kind != "EmitterEntityData" || !ok {
			return
		}
		has := false
		e.inst(dir + "/" + rsplit0(asStr(in.f["Emitter"]))).each(func(_ string, x *wdinst) {
			if x.kind == "UpdateTextureCoordsData" {
				if _, pt := x.f["ProcessorType"]; pt && truthy(x.f["Enable"]) {
					has = true
				}
			}
		})
		ok = has
	})
	return ok
}

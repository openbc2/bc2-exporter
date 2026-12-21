package main

// Port of the earlier browser prototype Arica row of LEVELS (MP_006CQ): effects.json and effects.png.
// The Python's destruction_dust reads world/destruction.json and world/world.json (build_world outputs); here the blueprint list is
// derived the way build_destruction derives it (level.json placements of mesh type 2 whose part table has a part with more than one
// health state), and a placement's number is its index in level.json (world.json keeps that order). Other maps are not ported.

import (
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"

	"bc2export/internal/glb"
)

const (
	fxImpactMat  = "Handgrenade_explosion"
	compositeMsh = 2
)

// The level's row of LEVELS (fxUseLevel sets them; Arica's are the defaults).
var (
	fxLevel         = "levels/MP_006CQ"
	fxDir           = "levels/mp_006cq"
	fxMaterials     = "levels/mp_006cq/Materials_Win32"
	fxAtlas         = "Levels/MP_006CQ/emittertexturealpha"
	fxPlacedSkipped []string
	fxWater         []string // boats whose wake and spray are written
	fxStateEffects  []string
	fxTransform16   bool
	fxFromWrecks    bool     // EFFECTS is None: the wrecks' effects come from the wreck blueprints
	fxGameEffects   bool     // MP_002 (step 34) and derived rows: GameEffectEntityData of the level table are placed effects too
)

type kv struct{ k, v string }

var fxWrecks = []kv{{"m1a2", "Objects/Vehicles/Land/M1A2/M1A2_Wreck"}, {"t90", "Objects/Vehicles/Land/T90/T90_Wreck"}}
var weFxEffects = []kv{{"fx_heavyfire_l", "FX/FireSmoke/HeavyFire/FX_HeavyFire_L"}, {"fx_heavyfire_s", "FX/FireSmoke/HeavyFire/FX_HeavyFire_S"}}
var fxPlacedKinds = []string{"fx_ambwar_mp06_heavyfire_m_01", "fx_ambwar_mp06_heavyfire_l_01", "fx_ambwar_mp06_heavysmoke_m_01", "fx_ambwar_mp06_softsmoke_m_01", "fx_amb_mp06_smokepillardense_xxl"}
var fxBursts = []kv{
	{"grenade", "Objects/Weapons/Handheld/HandGrenade/HandGrenade_Firing"},
	{"c4", "Objects/Weapons/Handheld/C4_Explosives/C4_Explosives_Firing"},
	{"mine", "Objects/Weapons/Handheld/AT_Mine/AT_Mine_Firing"},
	{"m1a2", "Objects/Vehicles/Land/M1A2/M1A2"}, {"m1a2_wreck", "Objects/Vehicles/Land/M1A2/M1A2_Wreck"},
	{"t90", "Objects/Vehicles/Land/T90/T90"}, {"t90_wreck", "Objects/Vehicles/Land/T90/T90_Wreck"},
	{"quadbike", "Objects/Vehicles/Land/QuadBike/QuadBike"}, {"quadbike_wreck", "Objects/Vehicles/Land/QuadBike/QuadBike_Wreck"},
}
var fxImpacts = []kv{{"fx_impact_sand_m", "FX/Impacts/Sand/FX_Impact_Sand_M"}, {"fx_impact_dirt_m", "FX/Impacts/Dirt/FX_Impact_Dirt_M"}, {"fx_impact_generic_m", "FX/Impacts/Generic/FX_Impact_Generic_M"}}
var fxExtraBursts = []kv{{"fx_smokegrenade_l", "FX/Weapons/Misc/SmokeGrenade_L/FX_SmokeGrenade_L"}, {"fx_smokegrenade_handgun", "FX/Weapons/Misc/SmokeGrenade_HandGun/FX_SmokeGrenade_HandGun"}}
var fxCellSlots = map[[2]int][2]int{{1795, 131}: {40, 300}, {771, 515}: {1268, 128}, {3, 515}: {1530, 200}, {771, 771}: {1790, 256}, {1539, 515}: {180, 300}, {1987, 323}: {350, 350}}
var fxDust = regexp.MustCompile(`(?i)smoke|mist`)

func must(m fdict, k string) any {
	v, ok := m[k]
	if !ok {
		panic(fmt.Sprintf("KeyError: %s", k))
	}
	return v
}

func translation(t any) []any {
	l := wlList(t)
	if len(l) == 16 {
		return l[12:15]
	}
	return l[9:12]
}

func lastTwo(ref string) string { // ref.split('/')[-2]
	p := strings.Split(ref, "/")
	return p[len(p)-2]
}
func lastOne(ref string) string { p := strings.Split(ref, "/"); return p[len(p)-1] }
func rsplit0(ref string) string { return ref[:strings.LastIndex(ref, "/")] }

type effectsCtx struct {
	c           *worldCtx
	exp         string
	emitters    *glb.Obj
	burstParts  *glb.Obj
	cullDist    *glb.Obj
	leftOut     *glb.Obj
	frames      map[string]int
	emitterData map[string]fdict // unused placeholder to keep names unique
}

func (e *effectsCtx) inst(path string) *dtable { return e.c.dbxInstances(e.exp, path) }

func (e *effectsCtx) curve(t *dtable, processor fdict) *glb.Obj {
	ref, _ := processor["Pre"].(string)
	if ref == "" || ref == "null" {
		return nil
	}
	in := t.get(ref)
	f := in.f
	switch in.kind {
	case "PolynomialData":
		return glb.NewObj("c", must(f, "Coefficients"), "min", must(f, "MinClamp"), "max", must(f, "MaxClamp"), "scale", must(f, "ScaleValue"))
	case "PolynomialColorInterpData":
		return glb.NewObj("c", must(f, "Coefficients"), "color0", must(f, "Color0"), "color1", must(f, "Color1"))
	case "RandomEvaluatorData":
		return glb.NewObj("random", []any{must(f, "Min"), must(f, "Max")})
	case "BoxEvaluatorData":
		return glb.NewObj("box", must(f, "Dimensions"))
	case "RotateVectorData":
		return glb.NewObj("angle", must(f, "Angle"), "plane", must(f, "RotateWithinPlane"))
	case "SphereEvaluatorData":
		return glb.NewObj("sphere", glb.NewObj("scale", must(f, "Scale"), "radius", must(f, "Radius"), "pivot", must(f, "Pivot")))
	case "RandomXYZEvaluatorData":
		return glb.NewObj("xyz", []any{must(f, "MinX"), must(f, "MaxX"), must(f, "MinY"), must(f, "MaxY"), must(f, "MinZ"), must(f, "MaxZ")})
	}
	panic(fmt.Sprintf("evaluator %s", in.kind))
}

func (e *effectsCtx) spread(t *dtable, processor fdict, field string) any {
	value := must(processor, field)
	r := e.curve(t, processor)
	if r != nil && !r.Has("random") {
		return []any{value, value}
	}
	if r != nil {
		rv, _ := r.Get("random")
		rl := rv.([]any)
		return []any{pyMul(value, rl[0]), pyMul(value, rl[1])}
	}
	return []any{value, value}
}

func objGet(o *glb.Obj, k string) any {
	if o == nil {
		return nil
	}
	v, _ := o.Get(k)
	return v
}

func (e *effectsCtx) readEmitter(reference string) *glb.Obj {
	defer func() { // name the emitter in a failure (the caller's recover turns it into the step error)
		if r := recover(); r != nil {
			panic(fmt.Sprintf("emitter %s: %v", reference, r))
		}
	}()
	path := rsplit0(reference)
	t := e.inst(fxDir + "/" + path)
	var template fdict
	byKind := map[string]fdict{}
	t.each(func(_ string, in *wdinst) {
		if template == nil && in.kind == "EmitterTemplateData" {
			template = in.f
		}
	})
	t.each(func(_ string, in *wdinst) {
		if strings.HasSuffix(in.kind, "Data") {
			if _, ok := in.f["ProcessorType"]; ok && truthy(must(in.f, "Enable")) {
				byKind[in.kind] = in.f
			}
		}
	})
	if template == nil {
		panic("no EmitterTemplateData")
	}
	constant := func() *glb.Obj {
		return glb.NewObj("c", []any{0, 0, 0, 1}, "min", -1e9, "max", 1e9, "scale", 1)
	}
	get := func(k string) fdict { return byKind[k] }
	var box, cone *glb.Obj
	if f := get("SpawnPositionData"); f != nil {
		box = e.curve(t, f)
	}
	if f := get("SpawnDirectionData"); f != nil {
		cone = e.curve(t, f)
	}
	age := get("UpdateAgeData")
	coords := asMap(must(get("UpdateTextureCoordsData"), "TextureInfo1"))
	colorData := get("UpdateColorData")
	color := e.curve(t, colorData)
	if color == nil {
		color = glb.NewObj("c", []any{0, 0, 0, 0}, "color0", must(colorData, "Color"), "color1", must(colorData, "Color"))
	}
	frame, gravity, force := get("SpawnAnimationFrameData"), get("GravityData"), get("LocalForceData")
	roll, rollSpeed, drag := get("SpawnRotationData"), get("SpawnRotationSpeedData"), get("AirResistanceData")

	maxCount := must(template, "MaxCount")
	if !truthy(maxCount) {
		maxCount = nil
	}
	var boxV any = []any{0, 0, 0}
	if box != nil && box.Has("box") {
		boxV = objGet(box, "box")
	}
	var coneV any = 0
	if cone != nil && cone.Has("angle") {
		coneV = objGet(cone, "angle")
	}
	pair := func(f fdict, field string) any {
		if f != nil {
			return e.spread(t, f, field)
		}
		return []any{0, 0}
	}
	valCurve := func(f fdict, field string, def any) any {
		if f == nil {
			return glb.NewObj("value", def, "curve", nil)
		}
		var cv any
		if c := e.curve(t, f); c != nil {
			cv = c
		}
		return glb.NewObj("value", must(f, field), "curve", cv)
	}
	curveOr := func(f fdict, alt *glb.Obj) any {
		if f != nil {
			if c := e.curve(t, f); c != nil {
				return c
			}
		}
		return alt
	}
	var levelMin any
	if f := get("UpdateAlphaLevelMinData"); f != nil {
		if c := e.curve(t, f); c != nil {
			levelMin = c
		}
	}
	var levelMax any
	if f := get("UpdateAlphaLevelMaxData"); f != nil {
		levelMax = valCurve(f, "MaxLevel", 0)
	}
	exponent := valCurve(get("UpdateAlphaLevelScaleData"), "Exponent", 1)
	if get("UpdateAlphaLevelScaleData") == nil {
		exponent = glb.NewObj("value", 1, "curve", nil)
	}
	frames := any(1)
	if frame != nil {
		if c := e.curve(t, frame); c != nil {
			frames = int(math.Ceil(pyF(wlList(objGet(c, "random"))[1])))
		}
	}
	gravityV := glb.NewObj("value", 0, "curve", nil)
	if gravity != nil {
		gravityV = valCurve(gravity, "Gravity", 0).(*glb.Obj)
	}
	forceV := glb.NewObj("value", []any{0, 0, 0}, "curve", nil)
	if force != nil {
		forceV = valCurve(force, "LocalForce", nil).(*glb.Obj)
	}
	out := glb.NewObj(
		"name", must(template, "Name"), "max_count", maxCount,
		"emissive", must(template, "Emissive"), "rate", must(get("SpawnRateData"), "SpawnRate"), "life", must(age, "Lifetime"),
		"alpha_as_color", must(template, "AlphaAsColorBlendFactor"), "ambient_blend", must(template, "AmbientLightBlendFactor"), "act_as_point_light", must(template, "ActAsPointLight"),
		"kill_with_emitter", must(template, "KillParticlesWithEmitter"), "local_space", must(template, "LocalSpace"), "follow_source", must(template, "FollowSpawnSource"),
		"template_lifetime", must(template, "Lifetime"), "soft_fade", must(template, "SoftParticlesFadeDistanceMultiplier"),
		"max_spawn_distance", must(template, "MaxSpawnDistance"), "culling_factor", must(template, "ParticleCullingFactor"), "min_screen_area", must(template, "MinScreenArea"),
		"distance_scale", glb.NewObj("max_distance", must(template, "MaxDistanceForScaling"), "min", must(template, "DistanceScaleMinClamp"), "max", must(template, "DistanceScaleMaxClamp")),
		"box", boxV, "cone", coneV, "speed", e.spread(t, get("SpawnSpeedData"), "Speed"), "size", e.spread(t, get("SpawnSizeData"), "Size"),
		"roll", pair(roll, "Rotation"), "roll_speed", pair(rollSpeed, "RotationSpeed"),
		"gravity", gravityV, "force", forceV,
		"color", color, "alpha", curveOr(get("UpdateTransparencyData"), constant()), "grow", curveOr(get("UpdateSizeData"), constant()), "spin", curveOr(get("UpdateRotationData"), constant()),
		"level_min", levelMin, "level_max", levelMax, "exponent", exponent,
		"frames", frames,
		"texture", glb.NewObj("origin", []any{must(coords, "TextureOriginU"), must(coords, "TextureOriginV")}, "step", []any{must(coords, "AnimationStepU"), must(coords, "AnimationStepV")},
			"frame_count", must(coords, "AnimationFrameCount"), "columns", must(coords, "AnimationFrameColumnCount")),
	)
	if drag != nil {
		out.Set("drag", valCurve(drag, "DragFactor", 0))
	}
	if box != nil && box.Has("sphere") {
		out.Set("sphere", objGet(box, "sphere"))
	}
	if cone != nil && cone.Has("xyz") {
		out.Set("direction_box", objGet(cone, "xyz"))
	}
	if cone != nil && truthy(objGet(cone, "plane")) {
		out.Set("cone_in_plane", 1)
	}
	return out
}

func (e *effectsCtx) templateOf(emitterRef string) (fdict, bool) {
	et := e.inst(fxDir + "/" + rsplit0(emitterRef))
	var template fdict
	hasChild := false
	et.each(func(_ string, in *wdinst) {
		if template == nil && in.kind == "EmitterTemplateData" {
			template = in.f
		}
		if in.kind == "EmitterData" && truthy(in.f["Enable"]) {
			hasChild = true
		}
	})
	if template == nil {
		panic("no EmitterTemplateData in " + emitterRef)
	}
	return template, hasChild
}

func (e *effectsCtx) screenQuadsOnly(gamePath string) bool {
	ok := true
	e.inst(gamePath).each(func(_ string, in *wdinst) {
		if in.kind != "EmitterEntityData" {
			return
		}
		tpl, child := e.templateOf(asStr(in.f["Emitter"]))
		if asStr(tpl["EmittableType"]) != "ScreenAlignedQuad" || child {
			ok = false
		}
	})
	return ok
}

// burstAvailable: the effect blueprint and every emitter it names exist in the level's export.
func (e *effectsCtx) burstAvailable(gamePath string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	e.inst(gamePath).each(func(_ string, in *wdinst) {
		if in.kind == "EmitterEntityData" {
			e.inst(fxDir + "/" + rsplit0(asStr(must(in.f, "Emitter"))))
		}
	})
	return true
}

func (e *effectsCtx) addBurst(name, gamePath string, keep *regexp.Regexp) int {
	if v, ok := e.burstParts.Get(name); ok {
		return len(v.([]any))
	}
	t := e.inst(gamePath)
	var cull any
	found := false
	t.each(func(_ string, in *wdinst) {
		if !found && in.kind == "EffectEntityData" {
			cull, found = must(in.f, "CullDistance"), true
		}
	})
	if !found {
		panic("no EffectEntityData in " + gamePath)
	}
	e.cullDist.Set(name, cull)
	parts := []any{}
	e.burstParts.Set(name, parts)
	t.each(func(_ string, in *wdinst) {
		if in.kind != "EmitterEntityData" {
			return
		}
		emitter := asStr(must(in.f, "Emitter"))
		key := lastTwo(emitter)
		tpl, child := e.templateOf(emitter)
		if asStr(tpl["EmittableType"]) != "ScreenAlignedQuad" || child || (keep != nil && !keep.MatchString(key)) {
			var cur []any
			if v, ok := e.leftOut.Get(name); ok {
				cur = v.([]any)
			}
			e.leftOut.Set(name, append(cur, fmt.Sprintf("%s (%s)", key, asStr(tpl["EmittableType"]))))
			return
		}
		e.emitters.Set(key, e.readEmitter(emitter))
		parts = append(parts, glb.NewObj("emitter", key, "offset", translation(in.f["Transform"]), "probability", must(in.f, "SpawnProbability")))
		e.burstParts.Set(name, parts)
	})
	return len(parts)
}

// partStates is read_part_table reduced to what build_destruction tests: the number of health states of each PartComponentData.
func (e *effectsCtx) partStates(blueprint string) []int {
	doc, err := e.c.dbxDoc(e.exp, blueprint)
	if err != nil {
		return nil
	}
	guid := map[string]map[string]any{}
	var order []string
	var walk func(n any)
	walk = func(n any) {
		m := asMap(n)
		if m["tag"] == "instance" {
			g := strings.ToLower(asMap(m["attrs"])["guid"].(string))
			if _, ok := guid[g]; !ok {
				order = append(order, g)
			}
			guid[g] = m
		}
		for _, c := range wlList(m["children"]) {
			walk(c)
		}
	}
	for _, r := range dbxTree(doc) {
		walk(r)
	}
	var out []int
	for _, g := range order {
		node := guid[g]
		if !strings.HasSuffix(asStr(asMap(node["attrs"])["type"]), "PartComponentData") {
			continue
		}
		n := 0
		for _, c := range wlList(node["children"]) {
			if asMap(asMap(c)["attrs"])["name"] == "HealthStates" {
				n = len(wlList(asMap(c)["children"]))
				break
			}
		}
		out = append(out, n)
	}
	return out
}

func (e *effectsCtx) destructionDust(placements []any) *glb.Obj {
	numberOf := map[string]int{}
	for n, p := range placements {
		numberOf[strings.ToLower(asStr(asMap(p)["guid"]))] = n
	}
	// build_destruction: by_blueprint, in order of first appearance
	type key struct{ mesh, bp string }
	seen := map[key]bool{}
	var stems []string
	tables := map[string][]int{}
	tableOf := func(bp string) []int {
		k := strings.ToLower(bp)
		if t, ok := tables[k]; ok {
			return t
		}
		t := e.partStates(bp)
		tables[k] = t
		return t
	}
	for _, p := range placements {
		pm := asMap(p)
		if pm["mesh_type"] != compositeMsh {
			continue
		}
		bp, ok := pm["blueprint"].(string)
		if !ok {
			continue
		}
		more := false
		for _, n := range tableOf(bp) {
			more = more || n > 1
		}
		if !more {
			continue
		}
		k := key{strings.ToLower(asStr(pm["mesh"])), strings.ToLower(bp)}
		if !seen[k] {
			seen[k] = true
			stems = append(stems, k.mesh)
		}
	}
	parts := glb.NewObj()
	collapse := glb.NewObj()
	seconds := glb.NewObj()
	done := map[string]bool{}
	for _, mesh := range stems {
		stem := strings.TrimSuffix(mesh, "_mesh")
		if done[stem] {
			continue
		}
		done[stem] = true
		if _, err := e.c.dbxDoc(e.exp, stem); err != nil {
			continue
		}
		t := e.inst(stem)
		var rows []any
		t.each(func(_ string, in *wdinst) {
			if in.kind != "PartComponentData" {
				return
			}
			states := []any{}
			for _, r := range wlList(must(in.f, "HealthStates")) {
				names := []any{}
				for _, ef := range wlList(t.get(asStr(r)).f["Effects"]) {
					effect := asStr(ef)
					if effect == "" || !(strings.HasPrefix(effect, "fx/") || strings.HasPrefix(effect, "effects/")) {
						continue
					}
					name := lastTwo(effect)
					if e.addBurst(name, rsplit0(effect), fxDust) > 0 {
						names = append(names, name)
					}
				}
				states = append(states, names)
			}
			rows = append(rows, glb.NewObj("offset", translation(must(in.f, "Transform")), "states", states))
		})
		any1 := false
		for _, r := range rows {
			for _, s := range wlList(objGet(r.(*glb.Obj), "states")) {
				any1 = any1 || len(wlList(s)) > 0
			}
		}
		if any1 {
			parts.Set(stem, rows)
		}
		t.each(func(_ string, in *wdinst) {
			if in.kind == "SpawnableEffectComponentData" {
				for _, ef := range wlList(in.f["Effects"]) {
					effect := asStr(ef)
					if strings.Contains(effect, "/fx_house_collapse/") {
						e.addBurst("fx_house_collapse", rsplit0(effect), nil)
						collapse.Set(stem, glb.NewObj("effect", "fx_house_collapse", "offset", translation(must(in.f, "Transform"))))
					}
				}
			}
			if in.kind == "StaticModelEntityData" && truthy(in.f["AboutToBeDestroyedTime"]) {
				seconds.Set(stem, in.f["AboutToBeDestroyedTime"])
			}
		})
	}
	level := e.inst(fxLevel)
	doc, err := e.c.dbxDoc(e.exp, fxLevel)
	if err != nil {
		panic(err)
	}
	var root map[string]any
	for _, node := range dbxTree(doc) {
		for _, ch := range wlList(asMap(node)["children"]) {
			c := asMap(ch)
			if root == nil && c["tag"] == "instance" && strings.HasSuffix(asStr(asMap(c["attrs"])["type"]), "LevelData") {
				root = c
			}
		}
	}
	var connections map[string]any
	for _, ch := range wlList(root["children"]) {
		if asMap(asMap(ch)["attrs"])["name"] == "EventConnections" {
			connections = asMap(ch)
			break
		}
	}
	about := glb.NewObj()
	for _, it := range wlList(connections["children"]) {
		row := map[string]any{}
		for _, ch := range wlList(asMap(it)["children"]) {
			child := asMap(ch)
			name, _ := asMap(child["attrs"])["name"].(string)
			if name == "Source" || name == "Target" {
				row[name] = asMap(child["attrs"])["ref"]
				continue
			}
			row[name] = nil
			for _, x := range wlList(child["children"]) {
				if asMap(asMap(x)["attrs"])["name"] == "Name" {
					row[name] = asMap(x)["text"]
					break
				}
			}
		}
		source, target := strings.ToLower(asStr(row["Source"])), strings.ToLower(asStr(row["Target"]))
		num, isNum := numberOf[source]
		tin := level.m[target]
		if row["SourceEvent"] != "onAboutToBeDestroyed" || row["TargetEvent"] != "Start" || tin == nil || tin.kind != "GameEffectEntityData" || !isNum {
			continue
		}
		reference := rsplit0(asStr(must(tin.f, "Effect")))
		name := lastOne(reference)
		if e.addBurst(name, reference, fxDust) > 0 {
			k := fmt.Sprint(num)
			cur, _ := about.Get(k)
			l, _ := cur.([]any)
			about.Set(k, append(l, glb.NewObj("effect", name, "position", translation(must(tin.f, "Transform")))))
		}
	}
	return glb.NewObj("parts", parts, "collapse", collapse, "about_seconds", seconds, "about", about)
}

func (e *effectsCtx) impactTable() *glb.Obj {
	t := e.inst(fxMaterials)
	names := map[string]string{}
	t.each(func(g string, in *wdinst) {
		if in.kind == "MaterialData" {
			names[g] = asStr(must(in.f, "Name"))
		}
	})
	found := glb.NewObj()
	t.each(func(_ string, in *wdinst) {
		if in.kind != "MaterialRelationData" {
			return
		}
		a, aok := names[strings.ToLower(pyStr(must(in.f, "Material1")))]
		b, bok := names[strings.ToLower(pyStr(must(in.f, "Material2")))]
		if !(aok && a == fxImpactMat) && !(bok && b == fxImpactMat) {
			return
		}
		other, ok := b, bok
		if aok && a == fxImpactMat {
			other, ok = b, bok
		} else {
			other, ok = a, aok
		}
		for _, r := range wlList(must(in.f, "Data")) {
			ri := t.get(asStr(r))
			if ri.kind == "MaterialRelationEffectData" && pyStr(must(ri.f, "ImpactEffect")) != "null" {
				if !ok {
					panic("impact table: unnamed material")
				}
				found.Set(strings.ToLower(other), lastTwo(asStr(ri.f["ImpactEffect"])))
			}
		}
	})
	return found
}

func (e *effectsCtx) wreckOffsets(gamePath string) []any {
	t := e.inst(gamePath)
	parent := map[string]string{}
	t.each(func(g string, in *wdinst) {
		for _, ch := range wlList(in.f["Components"]) {
			if s := asStr(ch); s != "" {
				parent[strings.ToLower(s)] = g
			}
		}
	})
	known := func(n string) bool {
		for _, f := range weFxEffects {
			if f.k == n {
				return true
			}
		}
		return false
	}
	out := []any{}
	t.each(func(g string, in *wdinst) {
		if in.kind != "EffectComponentData" {
			return
		}
		name := lastTwo(asStr(must(in.f, "Effect")))
		if !known(name) {
			return
		}
		if in.f["StartTrigger"] != "ectSpawn" || in.f["StopTrigger"] != "ectUnSpawn" {
			panic(name + ": triggers")
		}
		var pivot any
		for above, ok := parent[g]; ok; above, ok = parent[above] {
			if ai := t.m[above]; ai != nil && ai.kind == "ChildComponentData" {
				pivot = translation(must(ai.f, "Transform"))
			}
		}
		out = append(out, glb.NewObj("effect", name, "offset", translation(must(in.f, "Transform")), "turret_pivot", pivot))
	})
	for _, st := range e.stateEffects(gamePath) {
		if known(lastOne(st.path)) {
			out = append(out, glb.NewObj("effect", lastOne(st.path), "offset", st.offset, "turret_pivot", nil))
		}
	}
	return out
}

type fxPlaced struct {
	effect    string
	transform []any
}

func (e *effectsCtx) placedEffects() ([]any, []kv) {
	t := e.inst(fxLevel)
	found := []any{}
	t.each(func(_ string, in *wdinst) {
		ref := ""
		if in.kind == "ReferenceObjectData" {
			ref = pyStr(in.f["ReferencedObject"])
			if _, ok := in.f["ReferencedObject"]; !ok {
				ref = ""
			}
		}
		if fxGameEffects && in.kind == "GameEffectEntityData" {
			ref = pyStr(in.f["Effect"])
			if v, ok := in.f["Effect"]; !ok || v == nil {
				ref = ""
			}
			if v, ok := in.f["Enabled"]; ok && !truthy(v) { // a disabled effect does not burn
				ref = ""
			}
		}
		if !strings.HasPrefix(ref, "fx/") {
			return
		}
		name := lastTwo(ref)
		for _, s := range fxPlacedSkipped {
			if s == name {
				return
			}
		}
		ok := false
		for _, k := range fxPlacedKinds {
			ok = ok || k == name
		}
		if !ok {
			panic("placed effect " + name)
		}
		tr := wlList(must(in.f, "Transform"))
		if fxTransform16 && len(tr) == 16 {
			var rows []any
			for row := 0; row < 4; row++ {
				rows = append(rows, tr[4*row:4*row+3]...)
			}
			tr = rows
		}
		if len(tr) > 12 {
			tr = tr[:12]
		}
		found = append(found, glb.NewObj("effect", name, "transform", tr))
	})
	var paths []kv
	for _, name := range fxPlacedKinds {
		hit := ""
		t.each(func(_ string, in *wdinst) {
			if hit != "" {
				return
			}
			for _, field := range []string{"ReferencedObject", "Effect"} {
				if s, ok := in.f[field].(string); ok && (field == "ReferencedObject" || fxGameEffects) && strings.Contains(s, "/"+name+"/") && hit == "" {
					hit = rsplit0(s)
				}
			}
		})
		if hit == "" {
			panic("no path for placed effect " + name)
		}
		paths = append(paths, kv{name, hit})
	}
	return found, paths
}

func (e *effectsCtx) burstKinds() (*glb.Obj, []kv) {
	kinds := glb.NewObj()
	var paths []kv
	for _, b := range fxBursts {
		ref := ""
		e.inst(b.v).each(func(_ string, in *wdinst) {
			if ref == "" && in.kind == "ExplosionEntityData" && pyStr(in.f["DetonationEffect"]) != "null" {
				if s, ok := in.f["DetonationEffect"].(string); ok {
					ref = s
				}
			}
		})
		if ref == "" {
			panic(b.k + ": no DetonationEffect in " + b.v)
		}
		name := lastTwo(ref)
		kinds.Set(b.k, name)
		replaced := false
		for i := range paths {
			if paths[i].k == name {
				paths[i].v, replaced = rsplit0(ref), true
			}
		}
		if !replaced {
			paths = append(paths, kv{name, rsplit0(ref)})
		}
	}
	return kinds, paths
}

type fxCell struct {
	origin  [2]float64
	step    [2]float64
	frames  int
	columns int
}

type fxItem struct {
	cell                 *fxCell
	sx, sy, w, h, x, y   int
	slot                 bool
}

func pyRoundF(v float64) int { return int(math.RoundToEven(v)) }

func (e *effectsCtx) buildAtlas(emitters *glb.Obj, out string, name string) (int, int, error) {
	data, err := e.c.textureDDS(fxAtlas)
	if err != nil {
		return 0, 0, err
	}
	height, width := int(fxLe32(data[12:])), int(fxLe32(data[16:]))
	pixels := data[128 : 128+width*height]
	var cells []*fxCell
	byOrigin := map[[2]float64]*fxCell{}
	for _, kv := range emitters.KVs {
		em := kv.V.(*glb.Obj)
		tex := objGet(em, "texture").(*glb.Obj)
		og, st := wlList(objGet(tex, "origin")), wlList(objGet(tex, "step"))
		key := [2]float64{pyF(og[0]), pyF(og[1])}
		fr := objGet(em, "frames").(int)
		c := byOrigin[key]
		if c == nil {
			c = &fxCell{origin: key, step: [2]float64{pyF(st[0]), pyF(st[1])}, frames: fr, columns: int(pyF(objGet(tex, "columns")))}
			byOrigin[key] = c
			cells = append(cells, c)
		}
		c.frames = max(c.frames, fr)
	}
	var placed []fxItem
	xAt, rowHeight := 0, 0
	for _, c := range cells {
		rowsOf := (c.frames + c.columns - 1) / c.columns
		w, h := pyRoundF(c.step[0]*float64(width)), pyRoundF(c.step[1]*float64(height))
		slot, hasSlot := fxCellSlots[[2]int{pyRoundF(c.origin[0] * float64(width)), pyRoundF(c.origin[1] * float64(height))}]
		for frame := 0; frame < c.frames; frame++ {
			col, row := frame%c.columns, frame/c.columns
			base := [2]int{xAt, 0}
			if hasSlot {
				base = slot
			}
			placed = append(placed, fxItem{cell: c, sx: pyRoundF((c.origin[0] + float64(col)*c.step[0]) * float64(width)), sy: pyRoundF((c.origin[1] + float64(row)*c.step[1]) * float64(height)),
				w: w, h: h, x: base[0] + col*w, y: base[1] + row*h, slot: hasSlot})
		}
		if !hasSlot {
			xAt += c.columns * w
			rowHeight = max(rowHeight, rowsOf*h)
		}
	}
	image := make([]byte, xAt*rowHeight)
	order := make([]fxItem, 0, len(placed))
	for _, it := range placed {
		if !it.slot {
			order = append(order, it)
		}
	}
	for _, it := range placed {
		if it.slot {
			order = append(order, it)
		}
	}
	for _, it := range order {
		for line := 0; line < it.h; line++ {
			src := (it.sy+line)*width + it.sx
			dst := image[(it.y+line)*xAt+it.x : (it.y+line)*xAt+it.x+it.w]
			if it.slot {
				for _, b := range dst {
					if b != 0 {
						return 0, 0, fmt.Errorf("cell slot is not empty")
					}
				}
			}
			copy(dst, pixels[src:src+it.w])
		}
	}
	if err := writeFileMk(filepath.Join(out, name), pngBytes(xAt, rowHeight, image, nil)); err != nil {
		return 0, 0, err
	}
	for _, kv := range emitters.KVs {
		em := kv.V.(*glb.Obj)
		tex := objGet(em, "texture").(*glb.Obj)
		og := wlList(objGet(tex, "origin"))
		key := [2]float64{pyF(og[0]), pyF(og[1])}
		rects := []any{}
		for _, it := range placed {
			if it.cell.origin == key {
				rects = append(rects, []float64{float64(it.x) / float64(xAt), float64(it.y) / float64(rowHeight), float64(it.w) / float64(xAt), float64(it.h) / float64(rowHeight)})
			}
		}
		if n := objGet(em, "frames").(int); len(rects) > n {
			rects = rects[:n]
		}
		em.Set("rects", rects)
	}
	return xAt, rowHeight, nil
}

func fxLe32(b []byte) uint32 { return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24 }

func worldEffects(c *worldCtx) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	exp, err := c.ensureExport(false)
	if err != nil {
		return err
	}
	level, err := c.levelJSON(exp)
	if err != nil {
		return err
	}
	e := &effectsCtx{c: c, exp: exp, emitters: glb.NewObj(), burstParts: glb.NewObj(), cullDist: glb.NewObj(), leftOut: glb.NewObj()}
	derived := false
	if err := fxUseLevel(asStr(level["level"])); err != nil {
		derived = true
		// no hand row: the row is read from the level's own data
		fxApply(e.derivedRow(asStr(level["level"])))
		fmt.Printf("effects: derived row for %s: %d wrecks, %d placed kinds, %d skipped\n", asStr(level["level"]), len(fxWrecks), len(fxPlacedKinds), len(fxPlacedSkipped))
	}
	if fxFromWrecks {
		weFxEffects = e.wreckEffects()
	}
	effects := glb.NewObj()
	placed, placedPaths := e.placedEffects()
	bursts, burstPaths := e.burstKinds()
	all := append(append([]kv{}, weFxEffects...), placedPaths...)
	for _, k := range all {
		t := e.inst(k.v)
		var refs []string
		var cull any
		cullSet := false
		t.each(func(_ string, in *wdinst) {
			if in.kind == "EmitterEntityData" {
				refs = append(refs, asStr(must(in.f, "Emitter")))
			}
			if !cullSet && in.kind == "EffectEntityData" {
				cull, cullSet = must(in.f, "CullDistance"), true
			}
		})
		e.cullDist.Set(k.k, cull)
		keys := []any{}
		for _, ref := range refs {
			key := lastTwo(ref)
			e.emitters.Set(key, e.readEmitter(ref))
			keys = append(keys, key)
		}
		effects.Set(k.k, keys)
	}
	dust := e.destructionDust(wlList(level["placements"]))
	for _, k := range burstPaths {
		e.addBurst(k.k, k.v, nil)
	}
	for _, list := range [][]kv{fxImpacts, fxExtraBursts} {
		for _, k := range list {
			if derived && !e.burstAvailable(k.v) { // the level's own copy of the effect's emitters decides which of the fixed effects it has
				fmt.Println("burst effect left out (level has no emitters for it):", k.k)
				continue
			}
			e.addBurst(k.k, k.v, nil)
		}
	}
	impact := glb.NewObj("table", e.impactTable(), "default", "fx_impact_generic_m")
	wrecks := glb.NewObj()
	for _, w := range fxWrecks {
		wrecks.Set(w.k, e.wreckOffsets(w.v))
	}
	w, h, err := e.buildAtlas(e.emitters, c.root, "effects.png")
	if err != nil {
		return err
	}
	doc := glb.NewObj("image", "effects.png", "size", []any{w, h}, "effects", effects, "cull_distance", e.cullDist, "emitters", e.emitters, "wrecks", wrecks,
		"placed", placed, "bursts", bursts, "burst_parts", e.burstParts, "left_out", e.leftOut, "dust", dust, "impact", impact)
	if len(fxWater) > 0 {
		water, err := e.waterEffects(fxWater)
		if err != nil {
			return err
		}
		doc.Set("water", water)
	}
	fmt.Printf("effects: %d emitters, %d placed, %d burst effects, atlas %d x %d, dust blueprints %d\n", e.emitters.Len(), len(placed), e.burstParts.Len(), w, h, objLen(dust, "parts"))
	return writeFileMk(filepath.Join(c.root, "effects.json"), wlDump(doc))
}

func objLen(o *glb.Obj, k string) int {
	if v, ok := objGet(o, k).(*glb.Obj); ok {
		return v.Len()
	}
	return 0
}

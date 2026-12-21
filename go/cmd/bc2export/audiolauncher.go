package main

// The launcher pack (port of scripts/build-launcher-audio.js): data/common/launcher-audio/ + data/common/PROVENANCE-launcher-audio.md.
// Presentation data of the HK416 underbarrel 40 mm launcher mode (G40-A) as a manifest pack (served at /map/launcher-audio/ by the
// generic pack loader). Notes of the JS builder:
//   Fire / distant / reload one-shots: the decoded WAVs of Sound/Weapons/Handheld/{US_rgl_XM320,UL_rgl_HK416} encoded to Opus (96k, source
//   channels kept). The `flight` loop WAVs (Rocket_Trail_Loop_Close_01, Projectile_Loop_Close_01: loops in the original) stay byte copies
//   in WAV form (the decoded WAV as the sound step writes it).
//   trail.json: the projection of FX_Trail_GrenadeRocket (the 40 mm projectile trail: one TrailSmoke emitter + one sound entity) made
//   by the E2 dbx projector (emitterOf / project / evaluators of build-fx-data.js, ported below as b2Emitter / b2Project / b2Evaluators;
//   the dbx files come from the game archives: fx/weapons/trails/fx_trail_grenaderocket.dbx and levels/mp_006cq/fx/... emitter dbx).
//   [C] Sound values (Loudness / MaxInstanceCount / MasterMinDistance / MasterDistanceSlope) read from the dbx
//       Sound/Weapons/Handheld/US_rgl_XM320/US_rgl_XM320_fire (113, 16) and UL_rgl_HK416_Reload_{1p,3p} (90, 10); they are written into the
//       manifest as constants (like the JS builder; the dbx is not re-read here).
//   [P] distant layer gains not read; the 40 mm detonation sound is the existing grenade-audio pack (FX_SoundOnly_S ->
//       Sound/Explosions/Close/Explosion_Small), NOT repeated here.
//   [U] loudness / instances of the template behind the SoundEntity GrenadeRocket_Projectile are not extracted; Rocket_Trail_Loop_Close_01 +
//       Projectile_Loop_Close_01 are its close wave refs.
// The sources are pinned by bytes + sha256 of the decoded WAV (the JS builder had no pins, only a 1 MiB limit; the values are those
// printed in its PROVENANCE file).

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "launcher", build: buildLauncherAudio, extra: []string{"common/PROVENANCE-launcher-audio.md"}})
}

// ---- the E2 dbx projector (build-fx-data.js)

const b2Junk = -431602080 // 0xCDCDCDCD padding of the 4th component of vec3 fields

var (
	b2Skip = map[string]bool{"Pre": true, "Post": true, "Deprecated": true, "NextProcessor": true, "Edited": true, "EvaluatorInput": true, "AcceptsEvaluator": true,
		"DefaultValues": true, "WaitingForUbbe": true, "EvaluatorType": true, "ProcessorType": true, "EmitterParameter": true}
	b2IntFields    = map[string]bool{"MaxCount": true, "MaxInstanceCount": true, "AnimationFrame": true}
	b2TemplateOnly = []string{"MaxCount", "Lifetime", "EmittableType", "Mesh", "Emissive", "Opaque", "AmbientLightBlendFactor", "AlphaAsColorBlendFactor", "ForceNiceSorting", "LocalSpace",
		"MaxDistanceForScaling", "DistanceScaleMinClamp", "DistanceScaleMaxClamp", "SoftParticlesFadeDistanceMultiplier"}
	b2RefTail = regexp.MustCompile(`/[0-9a-f-]{36}$`)
	b2EmRef   = regexp.MustCompile(`^(.*)/([0-9a-f-]{36})$`)
)

func b2Camel(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// b2Named is Object.entries(fieldsOf(n)): the named children, first-seen order, last value.
func b2Named(n *sdNode) ([]string, map[string]*sdNode) {
	var order []string
	by := map[string]*sdNode{}
	if n == nil {
		return order, by
	}
	for _, c := range n.Children {
		name, ok := c.Attrs["name"]
		if !ok {
			continue
		}
		if _, seen := by[name]; !seen {
			order = append(order, name)
		}
		by[name] = c
	}
	return order, by
}

// b2Value is value(c, name) of build-fx-data.js; ok is false for undefined.
func b2Value(c *sdNode, name string) (any, bool) {
	if c.Tag == "complex" && c.Children != nil {
		o := om()
		for _, x := range c.Children {
			if v, ok := b2Value(x, x.Attrs["name"]); ok {
				o.set(b2Camel(x.Attrs["name"]), v)
			}
		}
		return o, true
	}
	if c.Tag == "complex" {
		out := []any{}
		for _, x := range c.Float32 {
			if f, ok := x.(float64); ok && f == b2Junk {
				continue
			}
			out = append(out, x)
		}
		return out, true
	}
	if c.Tag == "array" {
		return nil, false
	}
	if ref, ok := c.Attrs["ref"]; ok {
		if ref == "null" {
			return nil, true
		}
		return b2RefTail.ReplaceAllString(ref, ""), true
	}
	if c.Text != nil && c.Float32 == nil && c.BytesHex == nil {
		return *c.Text, true
	}
	if c.BytesHex != nil {
		return *c.BytesHex != "00", true
	}
	if c.Float32 != nil {
		if b2IntFields[name] {
			if len(c.Int32) == 0 {
				return nil, false
			}
			return float64(c.Int32[0]), true
		}
		if len(c.Float32) == 0 {
			return nil, false
		}
		return c.Float32[0], true
	}
	return nil, false
}

func b2Project(n *sdNode, only []string) *omap {
	out := om()
	order, by := b2Named(n)
	for _, name := range order {
		if b2Skip[name] {
			continue
		}
		if only != nil {
			found := false
			for _, o := range only {
				found = found || o == name
			}
			if !found {
				continue
			}
		}
		if v, ok := b2Value(by[name], name); ok {
			out.set(b2Camel(name), v)
		}
	}
	return out
}

func b2Evaluators(n *sdNode, v *dbxView) ([]any, error) {
	list := []any{}
	ref := sdRefOf(sdFields(n)["Pre"])
	for guard := 0; ref != "" && ref != "null" && guard < 8; guard++ {
		e := v.by[strings.ToLower(ref)]
		if e == nil {
			return nil, fmt.Errorf("dbx: evaluator %s not found", ref)
		}
		f := sdFields(e)
		param := any(nil)
		if f["EmitterParameter"] != nil && f["EmitterParameter"].Text != nil && *f["EmitterParameter"].Text != "EmitterParameterNone" {
			param = *f["EmitterParameter"].Text
		}
		o := om("type", strings.TrimPrefix(sdText(f["EvaluatorType"]), "Et"), "parameter", param)
		p := b2Project(e, nil)
		for i, k := range p.keys {
			o.set(k, p.vals[i])
		}
		list = append(list, o)
		ref = sdRefOf(f["Pre"])
	}
	return list, nil
}

// b2Emitter is emitterOf(entity, by) (not lenient; level mp_006cq).
func (a *audioCtx) b2Emitter(entity *sdNode) (*omap, error) {
	f := sdFields(entity)
	ref := sdRefOf(f["Emitter"])
	m := b2EmRef.FindStringSubmatch(ref)
	if m == nil {
		return nil, fmt.Errorf("dbx: bad emitter ref %s", ref)
	}
	file := "dbx/levels/mp_006cq/" + m[1] + ".dbx.json"
	_, doc, err := a.dbxFile("levels/mp_006cq/" + m[1] + ".dbx")
	if err != nil {
		return nil, err
	}
	inst := newDbxView(doc)
	docInst := inst.by[m[2]]
	if docInst == nil || docInst.Attrs["type"] != "Emitter.EmitterDocument" {
		return nil, fmt.Errorf("dbx: %s has no EmitterDocument %s", file, m[2])
	}
	tpls := inst.ofType("Emitter.EmitterTemplateData")
	if len(tpls) == 0 {
		return nil, fmt.Errorf("dbx: %s has no EmitterTemplateData", file)
	}
	template := tpls[0]
	processors := om()
	for _, n := range inst.all {
		pt := sdFields(n)["ProcessorType"]
		if pt == nil || pt.Text == nil || *pt.Text == "" {
			continue
		}
		entry := b2Project(n, nil)
		ev, err := b2Evaluators(n, inst)
		if err != nil {
			return nil, err
		}
		if len(ev) > 0 {
			entry.set("evaluators", ev)
		}
		if en := sdFields(n)["Enable"]; en != nil && en.BytesHex != nil && *en.BytesHex == "00" {
			entry.set("enable", false)
		}
		processors.set(strings.TrimPrefix(*pt.Text, "Pt"), entry)
	}
	et := sdFields(template)["EmittableType"]
	isMesh := et != nil && et.Text != nil && *et.Text == "ParticleMesh"
	need := []string{"UpdateAge", "SpawnRate", "SpawnSpeed", "SpawnSize", "UpdateTextureCoords", "UpdateColor", "UpdateTransparency"}
	if isMesh {
		need = []string{"UpdateAge", "SpawnRate", "SpawnSpeed", "SpawnSize"}
	}
	for _, k := range need {
		if !processors.has(k) {
			return nil, fmt.Errorf("dbx: %s lacks processor Pt%s", file, k)
		}
	}
	sp, ok1 := sdNum(f["SpawnProbability"])
	if f["SpawnProbability"] == nil || f["SpawnProbability"].Float32 == nil || !ok1 {
		return nil, fmt.Errorf("dbx: %s: no SpawnProbability", file)
	}
	if f["MaxInstanceCount"] == nil || len(f["MaxInstanceCount"].Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", file)
	}
	parts := strings.Split(m[1], "/")
	return om("name", parts[len(parts)-1], "spawnProbability", sp, "maxInstanceCount", int(f["MaxInstanceCount"].Int32[0]),
		"source", om("file", file, "emitterGuid", strings.ToUpper(m[2]), "entityGuid", entity.Attrs["guid"]),
		"template", b2Project(template, b2TemplateOnly), "processors", processors), nil
}

// ---- the pack

func buildLauncherAudio(a *audioCtx) ([]audioFile, error) {
	const xm = "Sound/Weapons/Handheld/US_rgl_XM320/"
	const hk = "Sound/Weapons/Handheld/UL_rgl_HK416/"
	const pj = "Sound/Weapons/Projectiles/"
	type snd struct {
		role string
		pin  apin
	}
	sounds := []snd{
		{"fire", apin{rel: xm + "US_rgl_XM320_fire_1_Wave.wav"}},
		{"fire", apin{rel: xm + "US_rgl_XM320_fire_2_Wave.wav"}},
		{"fire", apin{rel: xm + "US_rgl_XM320_fire_3_Wave.wav"}},
		{"distant", apin{rel: xm + "US_rgl_XM320_fire_distant_1_Wave.wav"}},
		{"distant", apin{rel: xm + "US_rgl_XM320_fire_distant_2_Wave.wav"}},
		{"reload1p", apin{rel: hk + "UL_rgl_HK416_reload_1p_Wave.wav"}},
		{"reload3p", apin{rel: hk + "UL_rgl_HK416_reload_3p_Wave.wav"}},
		{"flight", apin{rel: pj + "Rocket_Trail_Loop_Close_01_Wave.wav"}},
		{"flight", apin{rel: pj + "Projectile_Loop_Close_01_Wave.wav"}},
	}
	pins := make([]apin, len(sounds))
	for i, s := range sounds {
		pins[i] = s.pin
	}
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("launcher")
	var files []audioFile
	var listed []any
	var inputs []string
	total := 0
	fire, distant, flight := []any{}, []any{}, []any{}
	reload := om()
	for i, s := range sounds {
		p := s.pin
		sec, err := wavSeconds(src[i].wav, p.rel)
		if err != nil {
			return nil, err
		}
		name, data := opusOf(baseOf(p.rel)), src[i].opus
		if s.role == "flight" {
			name, data = baseOf(p.rel), src[i].wav
		}
		files = append(files, audioFile{dir + "/" + name, data})
		listed = append(listed, om("name", name, "bytes", len(data), "sha256", sha256Hex(data)))
		inputs = append(inputs, fmt.Sprintf("| §%s§ | %d | %s | %s |", p.rel, len(src[i].wav), src[i].shaCell(), name))
		total += len(data)
		row := om("file", name, "seconds", sec.seconds)
		if err := a.setLoopFields(row, p.rel, &src[i].info); err != nil {
			return nil, err
		}
		switch s.role {
		case "reload1p":
			reload.set("file", name)
			reload.set("seconds", sec.seconds)
		case "reload3p":
			reload.set("file3p", name)
			reload.set("seconds3p", sec.seconds)
		case "fire":
			fire = append(fire, row)
		case "distant":
			distant = append(distant, row)
		default:
			flight = append(flight, row)
		}
	}
	// projectile trail effect: FX_Trail_GrenadeRocket = 1 emitter (TrailSmoke) + 1 sound entity
	const trailName, trailGuid, trailKey = "FX/Weapons/Trails/FX_Trail_GrenadeRocket", "FA8B065D-4F9A-4F72-80EF-F0D37BC4DF9D", "grenadeTrail"
	const trailFile = "dbx/FX/Weapons/Trails/FX_Trail_GrenadeRocket.dbx.json"
	js, doc, err := a.dbxFile("FX/Weapons/Trails/FX_Trail_GrenadeRocket.dbx")
	if err != nil {
		return nil, err
	}
	by := newDbxView(doc)
	asset := by.by[strings.ToLower(trailGuid)]
	if asset == nil || sdText(sdFields(asset)["Name"]) != trailName {
		return nil, fmt.Errorf("dbx: %s is not %s", trailFile, trailName)
	}
	rootEntity := by.by[strings.ToLower(sdRefOf(sdFields(asset)["Object"]))]
	if rootEntity == nil {
		return nil, fmt.Errorf("dbx: %s: no root entity", trailFile)
	}
	emitters, soundTpls := []any{}, []any{}
	for _, cref := range sdRefList(sdFields(rootEntity)["Components"]) {
		e := by.by[strings.ToLower(cref)]
		if e == nil {
			return nil, fmt.Errorf("dbx: %s: component %s not found", trailFile, cref)
		}
		switch e.Attrs["type"] {
		case "Emitter.EmitterEntityData":
			em, err := a.b2Emitter(e)
			if err != nil {
				return nil, err
			}
			emitters = append(emitters, em)
		case "Audio.SoundEntityData":
			if st := sdFields(e)["SoundTemplate"]; st != nil && st.Attrs["ref"] != "" {
				soundTpls = append(soundTpls, b2RefTail.ReplaceAllString(st.Attrs["ref"], ""))
			} else {
				soundTpls = append(soundTpls, nil)
			}
		default:
			return nil, fmt.Errorf("dbx: unexpected component %s", e.Attrs["type"])
		}
	}
	mic := sdFields(rootEntity)["MaxInstanceCount"]
	if mic == nil || len(mic.Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", trailFile)
	}
	trail := []byte(jsStringify(om("version", 1, "note", "Same projection as data/common/fx/impacts.json: processors.<Name> scalars + evaluators; atlas = data/common/fx/emittertexturealpha.dds.",
		"effects", om(trailKey, om("name", trailName, "assetGuid", trailGuid, "source", trailFile, "maxInstanceCount", int(mic.Int32[0]), "emitters", emitters, "soundTemplates", soundTpls))), 1) + "\n")
	files = append(files, audioFile{dir + "/trail.json", trail})
	listed = append(listed, om("name", "trail.json", "bytes", len(trail), "sha256", sha256Hex(trail)))
	total += len(trail)
	inputs = append(inputs, fmt.Sprintf("| §dbx/FX/Weapons/Trails/FX_Trail_GrenadeRocket.dbx§ (as %s, %d bytes) + its emitter dbx (projection -> trail.json) | - | trail.json §%s§ | trail.json |", trailFile, len(js), sha256Hex(trail)))

	launcher := om("fire", fire, "distant", distant, "flight", flight, "reload", reload,
		"fireParams", om("loudness", 113, "maxInstances", 16, "minDistance", 0, "slope", 1, "source", "US_rgl_XM320_fire (dbx); distant layer gains not read (inferred)"),
		"reloadParams", om("loudness", 90, "maxInstances", 10, "minDistance", 0, "slope", 1, "source", "UL_rgl_HK416_Reload_1p / _3p (dbx)"),
		"flightParams", om("note", "FX_Trail_GrenadeRocket carries a SoundEntity GrenadeRocket_Projectile; Rocket_Trail_Loop_Close_01 + Projectile_Loop_Close_01 are its close wave refs; loudness/instances of that template not extracted (unverified)"),
		"explosion", om("pack", "grenade-audio", "note", "Explosion_Small family (FX_SoundOnly_S -> Sound/Explosions/Close/Explosion_Small), already served as /map/grenade-audio/"))
	manifest := []byte(jsStringify(om("version", 1, "files", listed, "launcher", launcher), 2) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# launcher-audio provenance (G40-A)

Derived. `+audioProvRegen("launcher")+` Reason: presentation of the HK416 underbarrel 40 mm launcher mode (fire / reload / flight loop sounds, projectile trail effect).
Served at /map/launcher-audio/ by the generic pack loader. `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (fire / distant / reload: Opus in Ogg, `+audioEnc+`, bitexact, no metadata; the two flight loops stay WAV byte copies; trail.json = derived projection of the dbx).

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(strings.Join(inputs, "\n")) + "\n\nManifest: " + strconv.Itoa(len(manifest)) + " bytes, `" + sha256Hex(manifest) + "`.\n"
	files = append(files, audioFile{"common/PROVENANCE-launcher-audio.md", []byte(prov)})
	return files, nil
}

package main

// The mcom pack (Rush M-COM station presentation): data/common/mcom/{manifest.json, effects.json, emittertexturealpha.dds, *.opus, PROVENANCE.md}.
// Everything is read from the MP_004 (Isla Inocentes) archives, whatever --map the audio run has: the station blueprint, its sounds and its
// effects live in mp_common / the Rush levels, not in Arica's archives.
//
// What the level data says (Levels/MP_004 LevelData.EventConnections, one cluster per station, the same on every station):
//   Arm / Defuse = GameInteractionEntityData (IEArmSDK / IEDefuseSDK), PreInteractionSoundEffect = Sound/Weapons/Handheld/SDK/SDK_Planting_and_Disarming_Charge
//   Arm.OnInteraction -> GameSoundEntity(SDK_Alarm).Start; Defuse.OnInteraction / station.onDestroyed -> SDK_Alarm.Stop
//   SDK_Alarm.OnStart / OnStop -> GameEffectEntity(FX_MPDetonationPack).Start / Stop (the charge on the crate)
//   Charge_Trigger (fuse) .OnTrigger -> station.Destroy -> MPobjective health state 0 (Health 0) effects:
//     FX_MPGoldcrate_State_1, FX_MPGoldcrate_MetalShard_State_1, FX_MPGoldcrate_ElectricalExplosion
//   ElectricalExplosion components: Sound/Explosions/Close/Explosion_Small (already the grenade-audio pack's `explosion`), Fire_Particle_Tail_L, emitters;
//   MetalShard_State_1: Metal_Plate_Particle_Tail_S, emitters. Intact state (Health 500): BFBC2_Ambient_Object_Objective (the hum).
// The emitters use the MP_004 particle atlas (Levels/MP_004/emittertexturealpha), which differs from Arica's common/fx one, so the pack carries it.

import (
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "mcom", dir: "common/mcom", build: buildMcom})
}

const mcomMap = "mp_004"

// mcomSounds: manifest key -> sound template (below Sound/). Every wave of the template's sampler wave maps is exported.
var mcomSounds = [][2]string{
	{"alarm", "Weapons/Handheld/SDK/SDK_Alarm"},
	{"attach", "Weapons/Handheld/SDK/SDK_Planting_and_Disarming_Charge"},
	{"tailFire", "Explosions/Particle_Tails/Gas_Fire/Fire_Particle_Tail_L"},
	{"tailMetal", "Explosions/Particle_Tails_2/Metal_Plate/Metal_Plate_Particle_Tail_S"},
}

// mcomEffects: effects.json key (dest_<key>) -> effect blueprint.
var mcomEffects = [][2]string{
	{"fx_mpgoldcrate_electricalexplosion", "FX/Ambient/Generic/Objects/MP_GoldCrate/FX_MPGoldcrate_ElectricalExplosion"},
	{"fx_mpgoldcrate_state_1", "FX/Ambient/Generic/Objects/MP_GoldCrate/FX_MPGoldcrate_State_1"},
	{"fx_mpgoldcrate_metalshard_state_1", "FX/Ambient/Generic/Objects/MP_GoldCrate/FX_MPGoldcrate_MetalShard_State_1"},
	{"fx_mpdetonationpack", "FX/Ambient/Generic/Objects/MP_DetonationPack/FX_MPDetonationPack"},
}

// mcomWaves are the wave game paths (below sound/wav/, .wav) of one template, in wave-map order, with their Loop type.
func (a *audioCtx) mcomWaves(rel string) ([]string, []string, error) {
	_, doc, err := a.dbxFile("Sound/" + rel + ".dbx")
	if err != nil {
		return nil, nil, err
	}
	v := newDbxView(doc)
	var waves, loops []string
	for _, n := range v.ofType("Audio.SamplerWaveMapEntry") {
		f := sdFields(n)
		ref := sdRefOf(f["Wave"])
		parts := strings.Split(ref, "/")
		if len(parts) < 3 {
			return nil, nil, fmt.Errorf("%s: bad wave ref %q", rel, ref)
		}
		// the wave partition's own Name keeps the archive's case (the ref is lower case)
		wp := strings.Join(parts[:len(parts)-1], "/")
		_, wdoc, err := a.dbxFile(wp + ".dbx")
		if err != nil {
			return nil, nil, err
		}
		name := ""
		for _, w := range newDbxView(wdoc).all {
			if t := sdText(sdFields(w)["Name"]); t != "" && strings.EqualFold(t, wp) {
				name = t
				break
			}
		}
		if name == "" {
			return nil, nil, fmt.Errorf("%s: wave partition %s has no Name", rel, wp)
		}
		waves = append(waves, name+".wav")
		loops = append(loops, sdText(f["Loop"]))
	}
	if len(waves) == 0 {
		return nil, nil, fmt.Errorf("%s: no waves", rel)
	}
	return waves, loops, nil
}

func buildMcom(a0 *audioCtx) ([]audioFile, error) {
	a := a0
	if a.mapID != mcomMap {
		var err error
		if a, err = newAudioCtx(a0.sc.game, mcomMap, a0.out); err != nil {
			return nil, err
		}
	}
	dir := audioDir("mcom")
	type tpl struct {
		key, rel     string
		waves, loops []string
	}
	var tpls []tpl
	var pins []apin
	seen := map[string]int{}
	for _, s := range mcomSounds {
		w, l, err := a.mcomWaves(s[1])
		if err != nil {
			return nil, err
		}
		tpls = append(tpls, tpl{s[0], s[1], w, l})
		for _, x := range w {
			if _, ok := seen[strings.ToLower(x)]; !ok {
				seen[strings.ToLower(x)] = len(pins)
				pins = append(pins, apin{rel: x})
			}
		}
	}
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	var files []audioFile
	var listed []any
	var inputs []string
	names := map[string]bool{}
	total := 0
	for i, p := range pins {
		name := opusOf(path.Base(p.rel))
		if names[name] {
			return nil, fmt.Errorf("duplicate basename %s", name)
		}
		names[name] = true
		wi, err := wavSeconds(src[i].wav, p.rel)
		if err != nil {
			return nil, err
		}
		row := om("name", name, "bytes", len(src[i].opus), "sha256", sha256Hex(src[i].opus), "seconds", wi.seconds)
		if err := a.setLoopFields(row, p.rel, &src[i].info); err != nil {
			return nil, err
		}
		listed = append(listed, row)
		files = append(files, audioFile{dir + "/" + name, src[i].opus})
		total += len(src[i].opus)
		inputs = append(inputs, fmt.Sprintf("| §%s§ | %d | %s | %s |", p.rel, len(src[i].wav), src[i].shaCell(), name))
	}
	sounds := om()
	for _, t := range tpls {
		info, _, err := a.c4TemplateInfo(t.rel)
		if err != nil {
			return nil, err
		}
		var ws []any
		for i, w := range t.waves {
			ws = append(ws, om("file", opusOf(path.Base(w)), "loop", t.loops[i]))
		}
		info.set("waves", ws)
		sounds.set(t.key, info)
	}

	// effects
	levelDir := strings.ToLower(a.sc.m.Level)
	eff := om()
	var effNames []string
	for _, e := range mcomEffects {
		fx, err := a.mcomEffect(e[1], levelDir)
		if err != nil {
			return nil, err
		}
		if em, _ := fx.get("emitters"); len(em.([]any)) == 0 {
			return nil, fmt.Errorf("effect %s: no quad emitter", e[1])
		}
		fx.set("map", mcomMap)
		eff.set("dest_"+e[0], fx)
		effNames = append(effNames, e[0])
	}
	sort.Strings(effNames)
	ebody := []byte(jsStringify(om("version", 1, "notes", "M-COM station effects of the MP_004 export (destroyed state 0 + the armed charge), the destruction-effects.json format; ParticleMesh emitters are listed under skippedEmitters. Atlas: emittertexturealpha.dds next to this file (Levels/"+a.sc.m.Level+").", "effects", eff), 1) + "\n")
	atlasPath := "Levels/" + a.sc.m.Level + "/emittertexturealpha"
	atlas, err := a.texDDS(atlasPath)
	if err != nil {
		return nil, err
	}
	// the screen material Shaders/Root/BC2/Materials/SCREEN_NoSignal (mesh shader set slot "Screen" of Objective_Mesh): its two samplers
	var texRows []string
	var texFiles []audioFile
	for _, t := range [][2]string{{"Textures/_GENERAL/Noise_Alpha", "Noise_Alpha.dds"}, {"Textures/_GENERAL/RGB_Screen_Pixel", "RGB_Screen_Pixel.dds"}} {
		d, err := a.texDDS(t[0])
		if err != nil {
			return nil, err
		}
		texFiles = append(texFiles, audioFile{dir + "/" + t[1], d})
		texRows = append(texRows, fmt.Sprintf("%s = §textures/%s.dds§, %d bytes, §%s§.", t[1], t[0], len(d), sha256Hex(d)))
	}

	manifest := []byte(jsStringify(om("version", 1, "level", "Levels/"+a.sc.m.Level, "files", listed, "sounds", sounds,
		"effects", om("destroyed", []any{"fx_mpgoldcrate_electricalexplosion", "fx_mpgoldcrate_state_1", "fx_mpgoldcrate_metalshard_state_1"}, "armed", []any{"fx_mpdetonationpack"}),
		"explosion", om("pack", "grenade-audio", "template", "Sound/Explosions/Close/Explosion_Small", "note", "component of FX_MPGoldcrate_ElectricalExplosion; the grenade-audio pack serves it as `explosion`"),
		"graph", om(
			"arm", "GameInteractionEntityData IEArmSDK, PreInteractionSoundEffect SDK_Planting_and_Disarming_Charge",
			"defuse", "GameInteractionEntityData IEDefuseSDK, PreInteractionSoundEffect SDK_Planting_and_Disarming_Charge",
			"armed", "Arm.OnInteraction -> SDK_Alarm.Start; SDK_Alarm.OnStart -> FX_MPDetonationPack.Start",
			"stop", "Defuse.OnInteraction / station.onDestroyed -> SDK_Alarm.Stop; SDK_Alarm.OnStop -> FX_MPDetonationPack.Stop",
			"destroyed", "Charge_Trigger.OnTrigger -> station.Destroy -> MPobjective HealthStates[0] (Health 0) effects",
			"intact", "MPobjective HealthStates[3] (Health 500) effect BFBC2_Ambient_Object_Objective"),
		"screen", om("shader", "Shaders/Root/BC2/Materials/SCREEN_NoSignal", "sampler_Texture2", "Noise_Alpha.dds", "sampler_Texture", "RGB_Screen_Pixel.dds",
			"uv", "TEXCOORD4.zw of the vertex shader = the half2 at vertex byte 36"),
		"unverified", []any{"the PreInteractionSoundEffect start / stop timing is engine code (not read)", "wave choice of the attach sampler (three waves) not decoded", "cone emitter OutsideVolume not applied"}), 1) + "\n")
	nAudio := len(files)
	files = append(files, audioFile{dir + "/manifest.json", manifest}, audioFile{dir + "/effects.json", ebody}, audioFile{dir + "/emittertexturealpha.dds", atlas})
	files = append(files, texFiles...)
	prov := bt(`# data/common/mcom provenance

Derived (deterministic). `+audioProvRegen("mcom")+` Presentation only (client/rush-mcom.js). Read from the `+mcomMap+` archives (Levels/`+a.sc.m.Level+`).
`+strconv.Itoa(nAudio)+` sound files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`). effects.json: `+strings.Join(effNames, ", ")+` (`+strconv.Itoa(len(ebody))+` bytes, §`+sha256Hex(ebody)+`§).
emittertexturealpha.dds = §textures/`+atlasPath+`.dds§ as the textures step writes it, `+strconv.Itoa(len(atlas))+` bytes, §`+sha256Hex(atlas)+`§.
`+strings.Join(texRows, "\n")+`
Manifest: `+strconv.Itoa(len(manifest))+` bytes, §`+sha256Hex(manifest)+`§.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(strings.Join(inputs, "\n")) + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

// mcomEmitterIn is emitterIn with one relaxation: an emitter without PtSpawnSpeed (FX_MPGoldcrate_State_1 em_mpgoldcrate_mistsmoke_01, a 15 s mist that
// only drifts) gets the default speed 0 instead of being skipped. Everything else is emitterIn, verbatim.
func (a *audioCtx) mcomEmitterIn(levelDir string, entity *sdNode) (*omap, error) {
	em, err := a.emitterIn(levelDir, entity)
	if err == nil || !strings.Contains(err.Error(), "lacks processor PtSpawnSpeed") {
		return em, err
	}
	f := sdFields(entity)
	m := b2EmRef.FindStringSubmatch(sdRefOf(f["Emitter"]))
	if m == nil {
		return nil, err
	}
	_, doc, derr := a.dbxFile("levels/" + levelDir + "/" + m[1] + ".dbx")
	if derr != nil {
		return nil, derr
	}
	inst := newDbxView(doc)
	tpls := inst.ofType("Emitter.EmitterTemplateData")
	if len(tpls) == 0 {
		return nil, err
	}
	processors := om()
	for _, n := range inst.all {
		pt := sdFields(n)["ProcessorType"]
		if pt == nil || pt.Text == nil || *pt.Text == "" {
			continue
		}
		entry := b2Project(n, nil)
		ev, eerr := b2Evaluators(n, inst)
		if eerr != nil {
			return nil, eerr
		}
		if len(ev) > 0 {
			entry.set("evaluators", ev)
		}
		if en := sdFields(n)["Enable"]; en != nil && en.BytesHex != nil && *en.BytesHex == "00" {
			entry.set("enable", false)
		}
		processors.set(strings.TrimPrefix(*pt.Text, "Pt"), entry)
	}
	for _, k := range []string{"UpdateAge", "SpawnRate", "SpawnSize", "UpdateTextureCoords", "UpdateColor", "UpdateTransparency"} {
		if !processors.has(k) {
			return nil, fmt.Errorf("dbx: lacks processor Pt%s", k)
		}
	}
	processors.set("SpawnSpeed", om("enable", true, "speed", 0))
	sp, ok := sdNum(f["SpawnProbability"])
	if !ok || f["MaxInstanceCount"] == nil || len(f["MaxInstanceCount"].Int32) == 0 {
		return nil, fmt.Errorf("dbx: no SpawnProbability / MaxInstanceCount")
	}
	parts := strings.Split(m[1], "/")
	file := "dbx/levels/" + levelDir + "/" + m[1] + ".dbx.json"
	return om("name", parts[len(parts)-1], "spawnProbability", sp, "maxInstanceCount", int(f["MaxInstanceCount"].Int32[0]),
		"source", om("file", file, "emitterGuid", strings.ToUpper(m[2]), "entityGuid", entity.Attrs["guid"]),
		"template", b2Project(tpls[0], b2TemplateOnly), "processors", processors), nil
}

// mcomEffect is exEffect with mcomEmitterIn (same output shape).
func (a *audioCtx) mcomEffect(dbx, levelDir string) (*omap, error) {
	file := "dbx/" + dbx + ".dbx.json"
	_, doc, err := a.dbxFile(dbx + ".dbx")
	if err != nil {
		return nil, err
	}
	by := newDbxView(doc)
	assets := by.ofType("Entity.EffectAsset")
	if len(assets) == 0 || !strings.EqualFold(sdText(sdFields(assets[0])["Name"]), dbx) {
		return nil, fmt.Errorf("dbx: %s is not %s", file, dbx)
	}
	asset := assets[0]
	root := by.by[strings.ToLower(sdRefOf(sdFields(asset)["Object"]))]
	if root == nil {
		return nil, fmt.Errorf("dbx: %s: no root entity", file)
	}
	skippedComps, skippedEm, emitters := []any{}, []any{}, []any{}
	var ents []*sdNode
	for _, r := range sdRefList(sdFields(root)["Components"]) {
		e := by.by[strings.ToLower(r)]
		switch {
		case e == nil:
			skippedComps = append(skippedComps, nil)
		case e.Attrs["type"] == "Emitter.EmitterEntityData":
			ents = append(ents, e)
		default:
			skippedComps = append(skippedComps, e.Attrs["type"])
		}
	}
	mic := sdFields(root)["MaxInstanceCount"]
	if mic == nil || len(mic.Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", file)
	}
	for _, e := range ents {
		em, err := a.mcomEmitterIn(levelDir, e)
		if err != nil {
			parts := strings.Split(sdRefOf(sdFields(e)["Emitter"]), "/")
			skippedEm = append(skippedEm, parts[len(parts)-2]+": "+exLacks.ReplaceAllString(err.Error(), "$1"))
			continue
		}
		tpl, _ := em.get("template")
		if et, _ := tpl.(*omap).get("emittableType"); et == "ParticleMesh" {
			nm, _ := em.get("name")
			skippedEm = append(skippedEm, nm.(string))
			continue
		}
		emitters = append(emitters, em)
	}
	// the EffectEntityData screen flash (TriggerPostEffect): recorded so the client's table (client/effect-post-flash.js) can be checked against the data
	post := om()
	rf := sdFields(root)
	if t := rf["TriggerPostEffect"]; t != nil && t.BytesHex != nil && *t.BytesHex == "01" {
		pf := func(name string) any {
			if v, ok := sdNum(rf[name]); ok {
				return v
			}
			return nil
		}
		var br []any
		if n := rf["PostEffectBrightnessOffset"]; n != nil && len(n.Float32) >= 3 {
			br = n.Float32[:3]
		}
		post = om("brightness", br, "contrast", pf("PostEffectContrastOffset"), "fadeIn", pf("PostEffectFadeInTime"), "fadeOut", pf("PostEffectFadeOutTime"), "sizeScale", pf("PostEffectSizeScale"), "falloff", pf("PostEffectDistanceFallof"))
	}
	out := om("name", sdText(sdFields(asset)["Name"]), "source", file, "maxInstanceCount", int(mic.Int32[0]), "skippedComponents", skippedComps, "skippedEmitters", skippedEm, "emitters", emitters)
	if len(post.keys) > 0 {
		out.set("postEffect", post)
	}
	return out, nil
}

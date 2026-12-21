package main

// The audio-data pack (port of scripts/build-audio-data.js, "F1-A"): data/common/audio/ (manifest.json, PROVENANCE.md, *.opus, flat).
// Footsteps slice 1 (Sand / Tarmac / Dirt walk + sprint x4, Ladder climb x14, Clothes_Land_01..03, Character_Jump_1..3). Sources are the
// decoded WAVs of Sound/Character/ (pinned in b1AudioPinText: bytes + sha256 as listed in docs/reports/T-footsteps-voices-feasibility.md
// "Slice 1"; EA-XAS, integer decode), encoded to Opus 96k (source channels kept), one-shots, none looped. Served at /map/audio/<name>.
// The pack name is audio-data (the folder is common/audio/).
// manifest.json carries the template values read from dbx/Sound/Character/Footsteps/{Sand,Tarmac,Dirt}/Footsteps_*.dbx.json,
// Landing/Landing_Dirt.dbx.json and the 46-name material table of dbx/levels/mp_006cq/Materials_Win32.dbx.json; they are copied
// from the JS builder as constants (not re-read here):
//   [C] collision material name -> native footstep group: MaterialRelationData with Material2 null -> MaterialPropertySoundData.
//       SoldierSettings -> MaterialSoldierSoundSettings.FootStepSound; 46 names resolve. "Fabric" has no FootStepSound (only LandSound
//       landing_dirt) and is mapped to dirt; Wood_Log is tarmac and Tree_*_Branch are forest in the data (as read).
//   [C] ladder climb (L4): Objects/Soldiers/Common/DefaultSoldierSound.dbx (ClimbSound -> Climb_Ladder, TimeBetweenTriggers.Climb 0.49)
//       and Sound/Character/Footsteps/Ladder/Climb_Ladder.dbx (Loudness 85, MasterMinDistance 0, MasterDistanceSlope 1.0,
//       MaxInstanceCount 48; one sampler "Ladder" over the 14 waves).
//   [P] climb amp = the "Speed / Volume" ScaleClamp unconnected values (4.5 / 0.15 / 1.0), roles INFERRED: amplitude 0.15 .. 1.0 over
//       0 .. 4.5 m/s.
//   [U] the sampler Pitch / Amplitude / Delay nodes of the ladder template and the "Clothes" sampler wave map were not found.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/opusenc"
)

func init() {
	registerAudioPack(audioPack{name: "audio-data", dir: "common/audio", build: buildAudioDataAudio})
}

const audioDataGroups = `tarmac|Brick Bridge Concrete Concrete_indestructible Glass_bulletproof Objective Plastic Stone Tarmac Wood_Log
metal|Armoured_Jeep Attack_Helo ChickenWire ChickenWire_Opaque Civilian_Vehicle Light_Jeep Metal Metal_Barrel Metal_Light Metal_Seethrough Plastic_Cone RazorWire Stationary_Metal Tank Vehicle_Part_Armored Vehicle_Part_Metal
wood|MiddleGrowth Tree_Banger_Trunk Tree_Static_Trunk Wood Wood_Banger Wood_Fragile Wood_Furniture Wood_Seethrough
dirt|Dirt OutsideTerrain Sandbags Fabric
sand|Sand
desert_gravel|Gravel
water|SeaBed Water
forest|Tree_Banger_Branch Tree_Static_Branch
grass|Default defaultMaterial`

func buildAudioDataAudio(a *audioCtx) ([]audioFile, error) {
	pins := append(b1Pins(b1AudioPinText, "Character/"), audioDataExtraPins...)
	src, err := b1Prepare(a, pins, func(int) opusenc.Options { return opusenc.Options{} }, false)
	if err != nil {
		return nil, err
	}
	dir := audioDir("audio-data")
	var files []audioFile
	var listed []any
	var rows []string
	var allNames []string // names in pin order
	var allRels []string
	seen := map[string]bool{}
	total := 0
	for i, p := range pins {
		name := opusOf(baseOf(p.rel))
		if seen[name] {
			return nil, fmt.Errorf("duplicate basename %s", name)
		}
		seen[name] = true
		allNames = append(allNames, name)
		allRels = append(allRels, "sound/wav/"+p.rel)
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		source := "sound/wav/" + p.rel
		listed = append(listed, om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "source", source, "sourceBytes", src[i].srcBytes(), "sourceSha256", src[i].srcSha()))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", name, len(op), sha256Hex(op), source, src[i].srcBytes(), src[i].srcSha()))
		total += len(op)
	}
	// names(re): pin names whose source path contains sub (case-insensitive when ci)
	names := func(sub string, ci bool) []string {
		var out []string
		for i, r := range allRels {
			x := r
			if ci {
				x, sub = strings.ToLower(x), strings.ToLower(sub)
			}
			if strings.Contains(x, sub) {
				out = append(out, allNames[i])
			}
		}
		return out
	}
	surface := func(d string, loudness, minDistance float64) *omap {
		return om("walk", names("/Footsteps/"+d+"/walk_", true), "sprint", names("/Footsteps/"+d+"/sprint_", true),
			"loudness", loudness, "minDistance", minDistance, "slope", 1.3, "maxInstances", 48)
	}
	materials := om()
	for _, line := range strings.Split(audioDataGroups, "\n") {
		g := strings.SplitN(line, "|", 2)
		for _, n := range strings.Split(g[1], " ") {
			materials.set(n, g[0])
		}
	}
	if len(materials.keys) != 46 {
		return nil, fmt.Errorf("material table must have 46 names")
	}
	pair := func(x, y float64) []any { return []any{x, y} }
	jl, err := readAudioDataJumpLand(a, materials, names("Clothes_Land_", false), names("FreeFall_01_Wave", false))
	if err != nil {
		return nil, err
	}
	manifest := om("version", 1,
		"footsteps", om(
			"timeBetweenS", om("stand", 0.273, "crouch", 0.45),
			"phases3p", []any{0.32, 0.82},
			"sprintSpeed", 4.4,
			"walkAmp", []any{pair(0, 0.1), pair(3, 1)},
			"sprintAmp", []any{pair(4.45, 1), pair(5, 3)},
			"pitch", []any{0.95, 1.15},
			"surfaces", om("sand", surface("Sand", 79, 2), "tarmac", surface("Tarmac", 80, 1), "dirt", surface("Dirt", 80, 2)),
			"materials", materials,
			"groupFallback", om("metal", "tarmac", "wood", "tarmac", "desert_gravel", "dirt", "grass", "dirt", "forest", "dirt", "water", "dirt"),
			"terrain", "dirt"),
		"climb", om("files", names("Climb_Ladder_", false), "timeBetweenS", 0.49, "loudness", 85, "minDistance", 0, "slope", 1, "maxInstances", 48,
			"amp", []any{pair(0, 0.15), pair(4.5, 1)}),
		"land", om("files", names("Clothes_Land_", false), "loudness", 85, "minDistance", 2, "slope", 1.7, "maxInstances", 16,
			"secondFootDelayS", pair(0, 0.2), "amp", pair(1, 1.9), "pitch", pair(0.8, 1.2),
			"materials", jl.landMaterials, "secondFootPitch", pair(jl.secondFoot[0], jl.secondFoot[1])),
		"jump", om("files", names("Character_Jump_", false), "loudness", 85, "minDistance", 1, "slope", 2, "maxInstances", 8,
			"pitch", pair(jl.jumpPitch[0], jl.jumpPitch[1])),
		"freeFall", om("files", jl.freeFallFiles, "loudness", jl.ff.loudness, "minDistance", jl.ff.minDistance, "slope", jl.ff.slope, "maxInstances", jl.ff.maxInstances),
		"files", listed)
	mf := []byte(jsStringify(manifest, 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", mf})
	prov := bt(`# data/common/audio provenance

Derived (deterministic, no timestamps) data. `+audioProvRegen("audio-data")+`
Sources (read from the game archives, decoded as the sound step does; the table paths name that decoded layout): the WAVs named in exporter source file audiopins_b1.go (a path list; nothing is compared with a pin), encoded to Opus in Ogg (`+audioEnc+`, source channels kept; extension .opus); manifest.json carries the template values read from dbx/Sound/Character/Footsteps/{Sand,Tarmac,Dirt}/Footsteps_*.dbx.json, Landing/Landing_Dirt.dbx.json and the 46-name material table from dbx/levels/mp_006cq/Materials_Win32.dbx.json (constants of the Go file exporter source file audiodata.go, header: material groups and ladder template values, (inferred) climb amp roles, (unverified) ladder pitch / amplitude / delay nodes and the Clothes sampler not found).
Jump / land / free-fall fields are READ at build time: land.materials = collision material -> LandSound group (Materials_Win32.dbx: Entity.MaterialRelationData with Material2 null -> MaterialPropertySoundData.SoldierSettings -> MaterialSoldierSoundSettings.LandSound; the group is the Landing_<group> template name); land.files = Clothes_Land_01..07, checked against the wave map of the "Clothes" sampler of Landing_Dirt.dbx; land.secondFootPitch = the "Random Pitch 2nd Foot" NumberGeneratorNode Min / Max shared by most Landing_*.dbx templates (Dirt 0.8..1.2 and Water 0.9..1.1 differ and are not applied per surface); jump.pitch = the Random NumberGeneratorNode of Sound/Character/Clothing/Character_Jump.dbx; freeFall = Sound/Character/FX/Free_Fall_01.dbx (sampler wave map -> FreeFall_01_Wave, Random off, one DatLogarithmic cone emitter MinDistance / DistanceSlope, template Loudness / MaxInstanceCount). The extra waves Clothes_Land_04..07 and FreeFall_01_Wave are listed like the others (paths only).
Why: original footsteps, landing and jump sounds; served as a pack at §/map/audio/<name>§. The file table lists the Opus file's bytes / sha256 and the source WAV's bytes / sha256 (measured in this run, not pinned).
Total `+fmt.Sprint(len(pins))+` files, `+fmt.Sprint(total)+` bytes (excluding manifest.json and this file).

| file | bytes | sha256 | source | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

// audioDataExtraPins are the waves added for the jump / land / free-fall manifest fields (re:S2604): Clothes_Land_04..07 (01..03 are in b1AudioPinText) and the free-fall wave. EA-XAS: bytes + sha256 of the decoded WAV; the free-fall wave is EALayer3 (frames pinned only).
var audioDataExtraPins = []apin{
	apin{rel: "Sound/Character/Clothing/Clothes_Land_04_Wave.wav"},
	apin{rel: "Sound/Character/Clothing/Clothes_Land_05_Wave.wav"},
	apin{rel: "Sound/Character/Clothing/Clothes_Land_06_Wave.wav"},
	apin{rel: "Sound/Character/Clothing/Clothes_Land_07_Wave.wav"},
	apin{rel: "Sound/Character/FX/FreeFall_01_Wave.wav"}, // EALayer3 (float decode): channels / rate / frames pinned, sha256 measured,
}

const audioDataMaterialsDbx = "levels/mp_006cq/Materials_Win32.dbx"

type audioDataFreeFall struct {
	loudness, minDistance, slope float64
	maxInstances                 int
}

type audioDataJumpLand struct {
	landMaterials *omap      // collision material -> LandSound group, in the order of footsteps.materials
	secondFoot    [2]float64 // land.secondFootPitch
	jumpPitch     [2]float64 // jump.pitch
	freeFallFiles []string
	ff            audioDataFreeFall
}

// audioF32 rounds a float32 value read from a dbx list to its shortest decimal (0.800000012 -> 0.8).
func audioF32(f float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'g', -1, 32), 64)
	return r
}

// samplerWaves lists the wave names (lower case, no extension) of the first group's wave map of the sampler named name, in map
// order, and the group's fields.
func samplerWaves(v *dbxView, name string) ([]string, map[string]*sdNode, error) {
	for _, sn := range v.ofType("Audio.SamplerNode") {
		nf := sdFields(sn)
		if sdText(nf["Name"]) != name {
			continue
		}
		grefs := sdRefList(nf["Groups"])
		if len(grefs) == 0 {
			return nil, nil, fmt.Errorf("sampler %s: no group", name)
		}
		gn, err := v.get(grefs[0])
		if err != nil {
			return nil, nil, err
		}
		g := sdFields(gn)
		var waves []string
		for _, w := range sdRefList(g["WaveMap"]) {
			en, err := v.get(w)
			if err != nil {
				return nil, nil, err
			}
			parts := strings.Split(sdRefOf(sdFields(en)["Wave"]), "/")
			if len(parts) < 2 {
				return nil, nil, fmt.Errorf("sampler %s: bad wave ref", name)
			}
			waves = append(waves, strings.ToLower(parts[len(parts)-2]))
		}
		return waves, g, nil
	}
	return nil, nil, fmt.Errorf("no sampler named %s", name)
}

// numberGenRange is Min / Max of the uniform NumberGeneratorNode named name ("" = the only one in the template).
func numberGenRange(v *dbxView, name string) ([2]float64, error) {
	var found []*sdNode
	for _, n := range v.ofType("Audio.NumberGeneratorNode") {
		if name == "" || sdText(sdFields(n)["Name"]) == name {
			found = append(found, n)
		}
	}
	if len(found) != 1 {
		return [2]float64{}, fmt.Errorf("expected one NumberGeneratorNode %q, found %d", name, len(found))
	}
	f := sdFields(found[0])
	if sdText(f["NumberType"]) != "GTRandomUniform" {
		return [2]float64{}, fmt.Errorf("NumberGeneratorNode %q is not GTRandomUniform", name)
	}
	lo, err1 := sdNeedNum(f["Min"], "Min")
	hi, err2 := sdNeedNum(f["Max"], "Max")
	if err1 != nil || err2 != nil {
		return [2]float64{}, fmt.Errorf("NumberGeneratorNode %q: no Min / Max", name)
	}
	return [2]float64{audioF32(lo), audioF32(hi)}, nil
}

// readAudioDataJumpLand reads the optional manifest values (re:S2605) from the dbx of the game data.
// materials is the footsteps.materials table (its names and order are kept); clothes / freeFall are the pinned file names.
func readAudioDataJumpLand(a *audioCtx, materials *omap, clothes, freeFall []string) (*audioDataJumpLand, error) {
	r := &audioDataJumpLand{}
	// 1. land.materials: Materials_Win32.dbx
	_, doc, err := a.dbxFile(audioDataMaterialsDbx)
	if err != nil {
		return nil, err
	}
	v := newDbxView(doc)
	groupOf := map[string]string{} // material name -> LandSound group
	landTpls := map[string]bool{}  // LandSound template paths (ref without the guid)
	for _, rel := range v.ofType("Entity.MaterialRelationData") {
		f := sdFields(rel)
		if sdRefOf(f["Material2"]) != "null" {
			continue
		}
		mn := v.by[strings.ToLower(sdRefOf(f["Material1"]))]
		if mn == nil {
			continue
		}
		name := sdText(sdFields(mn)["Name"])
		for _, it := range sdRefList(f["Data"]) {
			dn, err := v.get(it)
			if err != nil {
				return nil, err
			}
			if dn.Attrs["type"] != "GameSharedResources.MaterialPropertySoundData" {
				continue
			}
			ss := sdRefOf(sdFields(dn)["SoldierSettings"])
			if ss == "" || ss == "null" {
				continue
			}
			sn, err := v.get(ss)
			if err != nil {
				return nil, err
			}
			land := sdRefOf(sdFields(sn)["LandSound"])
			parts := strings.Split(land, "/")
			if land == "" || land == "null" || len(parts) < 2 {
				continue
			}
			grp := strings.TrimPrefix(parts[len(parts)-2], "landing_")
			if grp == parts[len(parts)-2] {
				return nil, fmt.Errorf("%s: LandSound %s is not a landing_ template", name, land)
			}
			if old, ok := groupOf[name]; ok && old != grp {
				return nil, fmt.Errorf("%s: two LandSound groups %s / %s", name, old, grp)
			}
			groupOf[name] = grp
			landTpls[strings.Join(parts[:len(parts)-1], "/")] = true
		}
	}
	r.landMaterials = om()
	for _, n := range materials.keys {
		g, ok := groupOf[n]
		if !ok {
			return nil, fmt.Errorf("material %s has no LandSound in %s", n, audioDataMaterialsDbx)
		}
		r.landMaterials.set(n, g)
	}
	// 2. second-foot pitch: the "Random Pitch 2nd Foot" range shared by most Landing_* templates; the Clothes wave map of Landing_Dirt
	var tpls []string
	for t := range landTpls {
		tpls = append(tpls, t)
	}
	sort.Strings(tpls)
	count := map[[2]float64]int{}
	for _, t := range tpls {
		_, d2, err := a.dbxFile(t + ".dbx")
		if err != nil {
			return nil, err
		}
		v2 := newDbxView(d2)
		rg, err := numberGenRange(v2, "Random Pitch 2nd Foot")
		if err != nil {
			return nil, fmt.Errorf("%s: %v", t, err)
		}
		count[rg]++
		if strings.HasSuffix(t, "/landing_dirt") {
			waves, _, err := samplerWaves(v2, "Clothes")
			if err != nil {
				return nil, fmt.Errorf("%s: %v", t, err)
			}
			var want []string
			for _, c := range clothes {
				want = append(want, strings.ToLower(strings.TrimSuffix(c, ".opus")))
			}
			sort.Strings(waves)
			sort.Strings(want)
			if strings.Join(waves, ",") != strings.Join(want, ",") {
				return nil, fmt.Errorf("%s: Clothes wave map %v differs from the pinned land files %v", t, waves, want)
			}
		}
	}
	best, bestN := [2]float64{}, 0
	for rg, n := range count {
		if n > bestN || (n == bestN && rg[1] > best[1]) {
			best, bestN = rg, n
		}
	}
	if bestN == 0 {
		return nil, fmt.Errorf("no Landing_* templates")
	}
	r.secondFoot = best
	// 3. jump.pitch
	_, d3, err := a.dbxFile("Sound/Character/Clothing/Character_Jump.dbx")
	if err != nil {
		return nil, err
	}
	if r.jumpPitch, err = numberGenRange(newDbxView(d3), ""); err != nil {
		return nil, fmt.Errorf("Character_Jump: %v", err)
	}
	// 4. freeFall
	_, d4, err := a.dbxFile("Sound/Character/FX/Free_Fall_01.dbx")
	if err != nil {
		return nil, err
	}
	v4 := newDbxView(d4)
	waves, g, err := samplerWaves(v4, "Sampler")
	if err != nil {
		return nil, fmt.Errorf("Free_Fall_01: %v", err)
	}
	if len(waves) != 1 || len(freeFall) != 1 || strings.ToLower(strings.TrimSuffix(freeFall[0], ".opus")) != waves[0] {
		return nil, fmt.Errorf("Free_Fall_01: wave map %v does not match the pinned file %v", waves, freeFall)
	}
	if g["Random"] == nil || g["Random"].BytesHex == nil || *g["Random"].BytesHex != "00" {
		return nil, fmt.Errorf("Free_Fall_01: sampler Random is not off")
	}
	r.freeFallFiles = freeFall
	tp := v4.ofType("Audio.SoundTemplate")
	ems := v4.ofType("Audio.SoundSourceConeEmitter")
	if len(tp) != 1 || len(ems) != 1 {
		return nil, fmt.Errorf("Free_Fall_01: expected one template and one cone emitter")
	}
	tf, ef := sdFields(tp[0]), sdFields(ems[0])
	if sdText(ef["AttenuationType"]) != "DatLogarithmic" {
		return nil, fmt.Errorf("Free_Fall_01: emitter attenuation %s", sdText(ef["AttenuationType"]))
	}
	if r.ff.loudness, err = sdNeedNum(tf["Loudness"], "Free_Fall_01 Loudness"); err != nil {
		return nil, err
	}
	if r.ff.minDistance, err = sdNeedNum(ef["MinDistance"], "Free_Fall_01 MinDistance"); err != nil {
		return nil, err
	}
	if r.ff.slope, err = sdNeedNum(ef["DistanceSlope"], "Free_Fall_01 DistanceSlope"); err != nil {
		return nil, err
	}
	if tf["MaxInstanceCount"] == nil || len(tf["MaxInstanceCount"].Int32) == 0 {
		return nil, fmt.Errorf("Free_Fall_01: no MaxInstanceCount")
	}
	r.ff.loudness, r.ff.minDistance, r.ff.slope = audioF32(r.ff.loudness), audioF32(r.ff.minDistance), audioF32(r.ff.slope)
	r.ff.maxInstances = int(tf["MaxInstanceCount"].Int32[0])
	return r, nil
}

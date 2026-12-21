package main

// The UAV Hellfire cue pack: data/common/uav-audio/ (manifest.json + four Opus files) + data/common/PROVENANCE-uav-audio.md.
// Research: docs/reports/uav-hellfire-sound-and-gun-2026-11-24.md (game repo), section 1.
// [C] UAV_Firing (FiringFunctionData): FireSoundEffect = UAV_Mark_Target_Sound -> template Sound/Vehicles/Air/UAV/UAV_Mark_Target (one wave UAV_Mark_Target_Wave, flat emitter),
//     ProjectileFireSound = Sound/Ambients/Ambient_Effects/Jet_Pass_By_Ambients_01 (one sampler, Random 1, nine one-shot waves Jet_Fly_By_01..09_Wave, flat emitter min 500 / slope 0, Delay port).
//     Only the UAV Hellfire sets ProjectileFireSound among the firing files.
// Shipped (user decision 2026-11-24): three of the nine pass-bys, to keep the pack small: the shortest (05, 7.16 s), the most common length (06; 06 / 07 / 08 are all 12.41 s) and the median (04, 14.35 s).
// [U] who triggers ProjectileFireSound and for which listeners; the client plays both for the pilot only (user decision), as flat 2D sounds.
// Encoding as the parachute pack (Opus 96k, source channels kept).

import (
	"fmt"
	"strconv"
)

func init() {
	registerAudioPack(audioPack{name: "uav", build: buildUavAudio, extra: []string{"common/PROVENANCE-uav-audio.md"}})
}

func buildUavAudio(a *audioCtx) ([]audioFile, error) {
	const markRel = "Sound/Vehicles/Air/UAV/UAV_Mark_Target_Wave.wav"
	const jetDir = "Sound/Ambients/Ambient_Effects/"
	jets := []string{"Jet_Fly_By_05_Wave", "Jet_Fly_By_06_Wave", "Jet_Fly_By_04_Wave"} // shortest, most common length, median (see the header)
	pins := []apin{{rel: markRel}}
	for _, j := range jets {
		pins = append(pins, apin{rel: jetDir + j + ".wav"})
	}
	markT, err := a.b2ReadTemplate("Vehicles/Air/UAV/UAV_Mark_Target")
	if err != nil {
		return nil, err
	}
	jetT, err := a.b2ReadTemplate("Ambients/Ambient_Effects/Jet_Pass_By_Ambients_01")
	if err != nil {
		return nil, err
	}
	if len(markT.waves) != 1 || lowerASCII(markT.waves[0].name) != "uav_mark_target_wave" {
		return nil, fmt.Errorf("uav pack: UAV_Mark_Target wave is %v", markT.waves)
	}
	var jetAll []any
	have := map[string]bool{}
	for _, w := range jetT.waves {
		jetAll = append(jetAll, w.name)
		have[w.name] = true
	}
	for _, j := range jets {
		if !have[j] && !have[lowerASCII(j)] {
			return nil, fmt.Errorf("uav pack: %s is not a wave of Jet_Pass_By_Ambients_01", j)
		}
	}
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("uav")
	var files []audioFile
	var listed []any
	var rows []string
	total := 0
	var markRow *omap
	var jetRows []any
	for i, p := range pins {
		name := opusOf(baseOf(p.rel))
		sec, err := wavSeconds(src[i].wav, p.rel)
		if err != nil {
			return nil, err
		}
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		listed = append(listed, om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "seconds", sec.seconds))
		rows = append(rows, fmt.Sprintf("| §%s§ | %d | %s | %s |", p.rel, len(src[i].wav), src[i].shaCell(), name))
		row := om("file", name, "seconds", sec.seconds)
		if err := a.setLoopFields(row, p.rel, &src[i].info); err != nil {
			return nil, err
		}
		if i == 0 {
			markRow = row
		} else {
			jetRows = append(jetRows, row)
		}
		total += len(op)
	}
	tplInfo := func(t *b2Tpl, name string) *omap {
		o := om("template", name)
		if t.loudOK {
			o.set("loudness", t.loudness)
		}
		o.set("maxInstances", t.maxInst)
		o.set("emitter", t.emitter)
		o.set("delay", t.delay)
		o.set("random", t.random)
		return o
	}
	mark := tplInfo(markT, "Sound/Vehicles/Air/UAV/UAV_Mark_Target")
	mark.set("wave", markRow)
	mark.set("source", "UAV_Firing FiringFunctionData.FireSoundEffect = Effects/Weapons/SoundEffects/UAV_Mark_Target_Sound (SoundEntityData, MaxInstanceCount 8)")
	jet := tplInfo(jetT, "Sound/Ambients/Ambient_Effects/Jet_Pass_By_Ambients_01")
	jet.set("waves", jetRows)
	jet.set("templateWaves", jetAll)
	jet.set("source", "UAV_Firing FiringFunctionData.ProjectileFireSound")
	manifest := []byte(jsStringify(om("version", 1, "files", listed, "markTarget", mark, "jetPassBy", jet,
		"unverified", []any{"who triggers ProjectileFireSound and for which listeners is not read: the client plays both sounds for the pilot only",
			"the template Delay port value is the start delay of the pass-by; the flat emitter has no distance falloff (slope 0)",
			"six of the nine pass-by waves are not shipped (size)"}), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# uav-audio provenance

Derived. `+audioProvRegen("uav")+` Presentation only. Served at /map/uav-audio/ by the generic pack loader. `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, source channels kept).
UAV_Firing FireSoundEffect -> UAV_Mark_Target; ProjectileFireSound -> Jet_Pass_By_Ambients_01 (nine waves, three shipped: 05 shortest, 06 the 12.41 s group, 04 median). (unverified) the playing code and its listeners.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(joinLines(rows)) + "\n"
	files = append(files, audioFile{"common/PROVENANCE-uav-audio.md", []byte(prov)})
	return files, nil
}

func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

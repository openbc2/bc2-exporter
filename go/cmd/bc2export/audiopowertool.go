package main

// The repair tool pack: data/common/powertool-audio/ (manifest.json + three Opus files) + data/common/PROVENANCE-powertool-audio.md.
// Engineer PWR-700 (PowerTool) loops, played by client/audio/powertool-audio.js. Templates Sound/Weapons/Handheld/PowerTool/PowerTool_{Fire,Repair,Sabotage}.dbx [C]:
//   Fire     wave PowerTool_Fire_Wave     wave-map Loop LtInstantRelease (Start / Stop events)
//   Repair   wave PowerTool_Repair_Wave   wave-map Loop LtInstantRelease
//   Sabotage wave PowerTool_Sabotage_Wave wave-map Loop LtForward
// The weapon's LoopingFireSound 1 (PowerTool_Firing.dbx) makes the fire sound a loop that Stop releases: onset 0..loop0 once, loop [loop0, loop1] while held, the tail (loop1..end)
// once on release (client/loop-voice.js). [P] roles from the names: Fire = no vehicle target, Repair = friendly vehicle, Sabotage = enemy vehicle; which template the native code starts per
// target state is not read [U]. Encoding as the other packs (Opus 96k, source channels kept). loop_mode / loop / offset come from the shared setLoopFields (sound-bank segments + wave map).

import (
	"fmt"
	"strconv"
)

func init() {
	registerAudioPack(audioPack{name: "powertool", build: buildPowertoolAudio, extra: []string{"common/PROVENANCE-powertool-audio.md"}})
}

func buildPowertoolAudio(a *audioCtx) ([]audioFile, error) {
	const relDir = "Sound/Weapons/Handheld/PowerTool/"
	roles := []string{"fire", "repair", "sabotage"}
	pins := []apin{{rel: relDir + "PowerTool_Fire_Wave.wav"}, {rel: relDir + "PowerTool_Repair_Wave.wav"}, {rel: relDir + "PowerTool_Sabotage_Wave.wav"}}
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("powertool")
	var files []audioFile
	var listed []any
	var rows []string
	sounds := om()
	total := 0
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
		sounds.set(roles[i], row)
		total += len(op)
	}
	manifest := []byte(jsStringify(om("version", 1, "files", listed, "sounds", sounds,
		"unverified", []any{"which template the native code starts per target state (Fire / Repair / Sabotage) is not read: roles are from the names", "the 3P / remote audience and attenuation are not part of this pack"}), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# powertool-audio provenance

Derived. `+audioProvRegen("powertool")+` Presentation only. Served at /map/powertool-audio/ by the generic pack loader. `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, source channels kept).
Sound/Weapons/Handheld/PowerTool/PowerTool_{Fire,Repair,Sabotage}.dbx name the three waves and their wave-map loop modes (Fire / Repair LtInstantRelease, Sabotage LtForward); PowerTool_Firing.dbx LoopingFireSound 1. (inferred) roles from the names; (unverified) the playing code.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(joinLines(rows)) + "\n"
	files = append(files, audioFile{"common/PROVENANCE-powertool-audio.md", []byte(prov)})
	return files, nil
}

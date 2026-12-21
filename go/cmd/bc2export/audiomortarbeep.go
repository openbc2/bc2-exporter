package main

// The mortar beep pack: data/common/mortar-beep-audio/ (manifest.json + two Opus files) + data/common/PROVENANCE-mortar-beep-audio.md.
// The two HUD sounds of the Recon mortar strike designator, played by client/mortar-beep.js for the designating player only.
// Menu/hudConfig.dbx.json (UIHudConfig fields) [C]: MortarStrikeLocking -> Sound/Weapons/Handheld/MortarStrike/MortarStrike_Fire_Wave (0.9213 s,
//   Normalize 1, not streaming), MortarStrikeFiring -> Sound/Weapons/Handheld/MortarStrike/MortarStrike_Confirmation_01_Wave (0.4984 s).
//   The same Locking wave is LaserDesignatorLocking; LaserDesignatorLocked is C4_Detonator_deploy_1p (not used here).
// The weapon effect Effects/Weapons/SoundEffects/MortarStrike_Fire_Sound -> template Sound/Weapons/Handheld/MortarStrike/MortarStrike_Fire plays the
//   same wave with wave-map Loop = LtInstantRelease (Start / Stop events, Loudness 96) [C]: the 0.92 s sample is a loop that Stop cuts at once.
// [P] roles: Locking = while the hold runs, Firing = at the confirmation. The code that calls the HUD sounds is not read [U].
// Encoding as the parachute pack (Opus 96k, source channels kept).

import (
	"fmt"
	"strconv"
)

func init() {
	registerAudioPack(audioPack{name: "mortar-beep", build: buildMortarBeepAudio, extra: []string{"common/PROVENANCE-mortar-beep-audio.md"}})
}

func buildMortarBeepAudio(a *audioCtx) ([]audioFile, error) {
	const relDir = "Sound/Weapons/Handheld/MortarStrike/"
	pins := []apin{{rel: relDir + "MortarStrike_Fire_Wave.wav"}, {rel: relDir + "MortarStrike_Confirmation_01_Wave.wav"}}
	roles := []string{"locking", "firing"} // hudConfig keys MortarStrikeLocking / MortarStrikeFiring
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("mortar-beep")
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
		// loop_mode / loop (sound-bank segments) / offset: the shared fields, loop_mode from MortarStrike_Fire.dbx's wave map (LtInstantRelease for the beep)
		row := om("file", name, "seconds", sec.seconds)
		if err := a.setLoopFields(row, p.rel, &src[i].info); err != nil {
			return nil, err
		}
		sounds.set(roles[i], row)
		total += len(op)
	}
	manifest := []byte(jsStringify(om("version", 1, "hudConfig", om("locking", "MortarStrikeLocking", "firing", "MortarStrikeFiring"), "files", listed, "sounds", sounds,
		"unverified", []any{"the game code that plays the two HUD sounds (loop vs repeat, stop on lock) is not read", "the beep rate is constant: no rate / pitch parameter in the data"}), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# mortar-beep-audio provenance

Derived. `+audioProvRegen("mortar-beep")+` Presentation only. Served at /map/mortar-beep-audio/ by the generic pack loader. `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, source channels kept).
Menu/hudConfig.dbx MortarStrikeLocking / MortarStrikeFiring name the two waves; the weapon effect MortarStrike_Fire_Sound (template MortarStrike_Fire) loops the Fire wave (Loop LtInstantRelease). (inferred) roles; (unverified) the playing code.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(joinLines(rows)) + "\n"
	files = append(files, audioFile{"common/PROVENANCE-mortar-beep-audio.md", []byte(prov)})
	return files, nil
}

func joinLines(rows []string) string {
	s := ""
	for i, r := range rows {
		if i > 0 {
			s += "\n"
		}
		s += r
	}
	return s
}

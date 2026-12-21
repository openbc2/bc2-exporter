package main

// The award pack: data/common/award-audio/ (manifest.json + two Opus files) + data/common/PROVENANCE-award-audio.md.
// The two toast sounds of the award popups (pins / stars, insignias / token), named by MP_Awards AwardData.SoundName [C]:
//   Sound/UI/Award_Trophies_01_Wave (pins + stars), Sound/UI/Award_Unlock_Separate_01_Wave (insignias + token).
// Research: docs/reports/bc2-award-unlock-popups-2026-11-24.md (game repo). Encoding as the parachute pack (Opus 96k, source channels kept).

import (
	"fmt"
	"strconv"
)

func init() {
	registerAudioPack(audioPack{name: "award", build: buildAwardAudio, extra: []string{"common/PROVENANCE-award-audio.md"}})
}

func buildAwardAudio(a *audioCtx) ([]audioFile, error) {
	const relDir = "Sound/UI/"
	pins := []apin{{rel: relDir + "Award_Trophies_01_Wave.wav"}, {rel: relDir + "Award_Unlock_Separate_01_Wave.wav"}}
	roles := []string{"trophies", "unlock"} // pins + stars / insignias + token
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("award")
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
		"unverified", []any{"the game code that plays the toast sound (tick, volume) is not read"}), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# award-audio provenance

Derived. `+audioProvRegen("award")+` Presentation only. Served at /map/award-audio/ by the generic pack loader. `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, source channels kept).
MP_Awards AwardData.SoundName: pins + stars -> Award_Trophies_01_Wave, insignias + token -> Award_Unlock_Separate_01_Wave. (unverified) the playing code.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(joinLines(rows)) + "\n"
	files = append(files, audioFile{"common/PROVENANCE-award-audio.md", []byte(prov)})
	return files, nil
}

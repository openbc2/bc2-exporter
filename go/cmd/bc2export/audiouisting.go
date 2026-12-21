package main

// The ui-sting pack: <out>/common/ui-sting-audio/ (manifest.json, PROVENANCE.md, .opus). The interface waves that hudConfig names and the client
// plays on Sound/SimpleSound:
//   UIHudConfig.WeaponPickupSound            -> Sound/UI/Pickup_Weapon_01_Wave (0.67 s)
//   UIHudConfig.MPVictorySoundUs / Ru        -> Sound/UI/victory_us_won_Wave / victory_ru_won_Wave (10.2 s, streaming)
//   UIHudConfig.MPDefeatSoundUs / Ru         -> Sound/UI/victory_us_lost_Wave / victory_ru_lost_Wave
//   UIHudConfig.ObjectiveCompletedSound      -> Sound/UI/Logic_Objective_Completed_01_Wave
// (Menu/hudConfig.dbx.json, field -> wave read from the dbx; the Mec pair is not an Arica faction and is not shipped.)
// Encoding: Opus in Ogg, application audio, 96k, source channels kept.

import (
	"fmt"
	"strconv"
	"strings"

	"bc2export/internal/opusenc"
)

func init() {
	registerAudioPack(audioPack{name: "ui-sting", build: buildUISting})
}

func buildUISting(a *audioCtx) ([]audioFile, error) {
	pins := []apin{
		{rel: "Sound/UI/Pickup_Weapon_01_Wave.wav"},
		{rel: "Sound/UI/victory_us_won_Wave.wav"},
		{rel: "Sound/UI/victory_us_lost_Wave.wav"},
		{rel: "Sound/UI/victory_ru_won_Wave.wav"},
		{rel: "Sound/UI/victory_ru_lost_Wave.wav"},
		{rel: "Sound/UI/Logic_Objective_Completed_01_Wave.wav"},
	}
	fields := []string{"WeaponPickupSound", "MPVictorySoundUs", "MPDefeatSoundUs", "MPVictorySoundRu", "MPDefeatSoundRu", "ObjectiveCompletedSound"}
	src, err := b1Prepare(a, pins, func(int) opusenc.Options { return opusenc.Options{Bitrate: 96000, Application: "audio"} }, false)
	if err != nil {
		return nil, err
	}
	dir := audioDir("ui-sting")
	var files []audioFile
	var listed []any
	var rows []string
	sounds := om()
	total := 0
	for i, p := range pins {
		sec, err := wavSeconds(src[i].wav, p.rel)
		if err != nil {
			return nil, err
		}
		name := opusOf(baseOf(p.rel))
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		listed = append(listed, om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "seconds", sec.seconds))
		sounds.set(fields[i], name)
		rows = append(rows, fmt.Sprintf("| §%s§ | %s | %d ms | %d Hz | %d | %s |", p.rel, fields[i], int(sec.seconds*1000+0.5), src[i].info.Rate, src[i].info.Channels, name))
		total += len(op)
	}
	manifest := []byte(jsStringify(om("version", 1, "hudConfig", sounds, "files", listed), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# data/common/ui-sting-audio provenance

Derived. `+audioProvRegen("ui-sting")+` `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, libopus 1.6.1 (bc2export, opus-go) 96k, application audio, source channels kept).
Manifest: {version, hudConfig: {field: file}, files}. The field -> wave links are read from Menu/hudConfig.dbx.json (the sound/ui/<wave> refs of WeaponPickupSound, MPVictorySoundUs / Ru, MPDefeatSoundUs / Ru, ObjectiveCompletedSound). (unverified) when the original client plays them.

| source wave (game path) | hudConfig field | duration | rate | channels | output file |
|---|---|---|---|---|---|
`) + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

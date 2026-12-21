package main

// The reload pack (port of scripts/build-reload-audio.js): data/common/reload-audio/{*.opus,manifest.json} + data/common/PROVENANCE-reload-audio.md.
// Reload / pump / bolt / fire / distant one-shots of the weapons imported from B1 on, plus the HUD ammo-pickup click, as a manifest pack
// (served at /map/reload-audio/ by the generic pack loader; client/weapon-audio.js merges manifest.reload into the extra reloads).
// Values from dbx Sound/Weapons/Handheld/<dir>/*Reload*: Loudness 94 / MinDistance 1 / DistanceSlope 1.4 / MaxInstanceCount 10 for every row;
// SCAR-L 3p MaxInstanceCount 4 (maxInstances3p); the fire / distant rows carry slope 1.0 / 0.6 and maxInstances 8 / 6 [P] (copied from the
// SPAS-12 / M24 rows); the SCAR-L 1p template carries no MinDistance / DistanceSlope (the defaults are PROVISIONAL [P]).
// Which waves a weapon gets is the frozen result of the JS derivation (audioweapon.go). The HUD row: [C] hudConfig AmmoPickupSound ->
// sound/ui/pickup_ammo_wave; the trigger "on each resupply addition" is the user's memory of the original [P].

import (
	"fmt"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "reload", build: buildReloadAudio, extra: []string{"common/PROVENANCE-reload-audio.md"}})
}

func buildReloadAudio(a *audioCtx) ([]audioFile, error) {
	rows, err := b3ParseRows(b3ReloadRowsText)
	if err != nil {
		return nil, err
	}
	var pins []apin // every wav the rows name, once, in row order
	listed := map[string]bool{}
	for _, r := range rows {
		for _, rel := range []string{r.wav1, r.wav3} {
			if rel != "" && !listed[rel] {
				listed[rel] = true
				pins = append(pins, apin{rel: rel})
			}
		}
	}
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	by := map[string]*srcWav{}
	for i, p := range pins {
		by[p.rel] = src[i]
	}
	dir := audioDir("reload")
	var files []audioFile
	var inputs []string
	var fileRows []any
	have := map[string]bool{}
	total := 0
	reload := om()
	for _, r := range rows {
		views := []string{r.wav1}
		if r.wav3 != "" {
			views = append(views, r.wav3)
		}
		for _, rel := range views {
			s := by[rel]
			if s == nil {
				return nil, fmt.Errorf("%s: wav %s has no pin", r.id, rel)
			}
			if len(s.wav) < 44 || string(s.wav[0:4]) != "RIFF" || len(s.wav) > 2*1024*1024 {
				return nil, fmt.Errorf("%s: not a RIFF WAV of at most 2 MiB", rel)
			}
			name := opusOf(baseOf(rel))
			if !have[name] {
				have[name] = true
				files = append(files, audioFile{dir + "/" + name, s.opus})
				fileRows = append(fileRows, om("name", name, "bytes", len(s.opus), "sha256", sha256Hex(s.opus)))
				total += len(s.opus)
			}
			inputs = append(inputs, fmt.Sprintf("| §%s§ | %d | %s | %s |", rel, len(s.wav), s.shaCell(), name))
		}
		e := om("file", opusOf(baseOf(r.wav1)))
		if err := a.setLoopFields(e, r.wav1, &by[r.wav1].info); err != nil {
			return nil, err
		}
		if r.wav3 != "" {
			e.set("file3p", opusOf(baseOf(r.wav3)))
			w3 := om()
			if err := a.setLoopFields(w3, r.wav3, &by[r.wav3].info); err != nil {
				return nil, err
			}
			e.set("loop_mode3p", w3.vals[0])
			e.set("loop3p", w3.vals[1])
		}
		e.set("loudness", 94)
		e.set("minDistance", 1)
		e.set("slope", 1.4)
		e.set("maxInstances", 10)
		e.set("attenuation", "DatLogarithmic")
		for _, kv := range r.patch {
			f, err := strconv.ParseFloat(kv[1], 64)
			if err != nil {
				return nil, fmt.Errorf("%s: patch %s", r.id, kv[0])
			}
			e.set(kv[0], f)
		}
		reload.set(r.id, e)
	}
	manifest := []byte(jsStringify(om("version", 1, "files", fileRows, "reload", reload), 2) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# reload-audio provenance (B1)

Derived. `+audioProvRegen("reload")+` Reason: the 16-file / 7.5 MB caps of /map/sounds/extra.json are full (4 weapons + glass).
Served at /map/reload-audio/ by the generic pack loader; the client merges manifest.reload into the extra reloads. The pack files are Opus in Ogg (`+audioEnc+`, bitexact, no metadata, source channels kept) of the WAVs decoded from the game archives (about `+fmt.Sprintf("%.2f", float64(total)/1e6)+` MB in total, `+strconv.Itoa(len(files)-1)+` files).
The wave of each row is the frozen result of an earlier derivation (weapon rows + dbx chain).

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(strings.Join(inputs, "\n")) + "\n\nManifest: " + strconv.Itoa(len(manifest)) + " bytes, `" + sha256Hex(manifest) + "`.\n"
	files = append(files, audioFile{"common/PROVENANCE-reload-audio.md", []byte(prov)})
	return files, nil
}

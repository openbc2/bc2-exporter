package main

// The drone-radio pack (port of scripts/build-drone-radio-audio.js): data/common/drone-radio/ (manifest.json, PROVENANCE.md, *.opus).
// Radio chatter for the FPV drone (client/fly/fly-radio-chatter.js). Sources (sound/wav/Sound/): VO/EN/MP/Commander (US commander radio
// lines "_R_"), VO/Common/MP/RU/Commander (RU commander radio lines "_R_"), VO_Radio_Effects_Waves (the game's own radio effect waves:
// 7 Off_Click squelch-close sounds, 7 Static noise beds). Decoded WAVs encoded to Opus in Ogg (voice lines 32k, radio effects 64k,
// application audio; nothing is looped, the static plays from a random offset). Served at /map/drone-radio/<file>.
// Selection is a fixed rule over sorted names (no timestamps): per faction first the "_01" variant of every event, then "_02"
// variants, only lines <= 4.0 s (mono only), at most 60 per faction. The sources are not pinned (the selection reads the archive's
// wave list); the manifest carries each source's bytes + sha256.
//   [P] us = VO/EN/MP/Commander, ru = VO/Common/MP/RU/Commander (Common/ suggests the original-language Russian recording, not verified
//       by listening). The lines are clean voice, NOT radio filtered [P] (the game applies the filter at runtime: Sound/VO/VO_Radio,
//       VO_Radio_Effects dbx); squelch = VO_Radio_Effects_Off_Click_01..07, static = VO_Radio_Effects_Static_01..07.
// Manifest: { version: 1, lines: [{ file, seconds, faction, kind: 'commander' }], squelch: [{ file, seconds, kind: 'off' }],
// static: [{ file, seconds }], files: [{ file, bytes, sha256, source, sourceBytes, sourceSha256 }] }. See docs/reports/drone-radio-audio-research.md.

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/opusenc"
)

func init() { registerAudioPack(audioPack{name: "drone-radio", dir: "common/drone-radio", build: buildDroneRadioAudio}) }

const (
	radioMaxLineS   = 4.0
	radioPerFaction = 60
	radioFxDir      = "Sound/VO_Radio_Effects_Waves"
	radioSourcePfx  = "EXP/sound/wav/"
)

var radioFactions = [][2]string{{"us", "Sound/VO/EN/MP/Commander"}, {"ru", "Sound/VO/Common/MP/RU/Commander"}}

var (
	radioLineRe = regexp.MustCompile(`(?i)^(.*)_R_(\d+)_wave\.wav$`)
	radioFxRe   = regexp.MustCompile(`^VO_Radio_Effects_(Off_Click|Static)_(\d+)_Wave\.wav$`)
)

type radioSrc struct {
	rel, name, file, faction string
	n                        int
	seconds                  float64
	static                   bool
	bitrate                  int
}

func buildDroneRadioAudio(a *audioCtx) ([]audioFile, error) {
	// plan every candidate source once, then decode them all (the selection needs channels and length)
	lists := map[string][]string{}
	var cands []string
	for _, f := range radioFactions {
		lists[f[0]] = b1ListWaves(a, f[1])
		cands = append(cands, lists[f[0]]...)
	}
	fxList := b1ListWaves(a, radioFxDir)
	cands = append(cands, fxList...)
	if err := a.ensure(cands); err != nil {
		return nil, err
	}
	wavs := map[string][]byte{}
	decode := func(rel string) ([]byte, error) {
		if w, ok := wavs[rel]; ok {
			return w, nil
		}
		w, _, err := a.decodeWaveToWav(rel)
		if err != nil {
			return nil, err
		}
		wavs[rel] = w
		return w, nil
	}
	var jobs []radioSrc
	nLines := 0
	for _, f := range radioFactions {
		groups := map[string][]radioSrc{}
		for _, rel := range lists[f[0]] {
			name := baseOf(rel)
			m := radioLineRe.FindStringSubmatch(name)
			if m == nil {
				continue // only "_R_" (radio) lines; "_S_" / "_T_" variants and unnumbered files are skipped
			}
			w, err := decode(rel)
			if err != nil {
				return nil, err
			}
			sec, ch, _, err := b1Seconds(w)
			if err != nil {
				return nil, fmt.Errorf("%s: %v", rel, err)
			}
			if ch != 1 || sec > radioMaxLineS {
				continue
			}
			n, _ := strconv.Atoi(m[2])
			groups[m[1]] = append(groups[m[1]], radioSrc{rel: rel, name: name, n: n, seconds: sec, faction: f[0], bitrate: 32000})
		}
		var keys []string
		for k := range groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, g := range groups {
			sort.SliceStable(g, func(i, j int) bool { return g[i].n < g[j].n })
		}
		var fp []radioSrc
		for rank := 0; rank < 8; rank++ {
			for _, k := range keys {
				if g := groups[k]; rank < len(g) && len(fp) < radioPerFaction {
					fp = append(fp, g[rank])
				}
			}
		}
		for i := range fp {
			fp[i].file = fmt.Sprintf("%s_%02d.opus", f[0], i+1)
		}
		nLines += len(fp)
		jobs = append(jobs, fp...)
	}
	nPicked := len(jobs)
	for _, rel := range fxList {
		name := baseOf(rel)
		w, err := decode(rel)
		if err != nil {
			return nil, err
		}
		sec, _, _, err := b1Seconds(w)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", rel, err)
		}
		m := radioFxRe.FindStringSubmatch(name)
		if m == nil {
			continue
		}
		file := "squelch_" + m[2] + ".opus"
		if m[1] == "Static" {
			file = "static_" + m[2] + ".opus"
		}
		jobs = append(jobs, radioSrc{rel: rel, name: name, file: file, seconds: sec, static: m[1] == "Static", bitrate: 64000})
	}
	if nLines == 0 {
		return nil, fmt.Errorf("no radio lines found in the archives")
	}
	pins := make([]apin, len(jobs))
	for i, j := range jobs {
		pins[i] = apin{rel: j.rel}
	}
	enc, err := b1PrepareKnown(pins, func(i int) opusenc.Options { return opusenc.Options{Bitrate: jobs[i].bitrate} }, wavs, false)
	if err != nil {
		return nil, err
	}
	dir := audioDir("drone-radio")
	var files []audioFile
	var listed, lines, squelch, statics []any
	var rows []string
	for i, j := range jobs {
		w, op := wavs[j.rel], enc[i]
		files = append(files, audioFile{dir + "/" + j.file, op})
		src := radioSourcePfx + j.rel
		listed = append(listed, om("file", j.file, "bytes", len(op), "sha256", sha256Hex(op), "source", src, "sourceBytes", len(w), "sourceSha256", sha256Hex(w)))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", j.file, len(op), sha256Hex(op), src, len(w), sha256Hex(w)))
		switch {
		case i < nPicked:
			lines = append(lines, om("file", j.file, "seconds", j.seconds, "faction", j.faction, "kind", "commander"))
		case j.static:
			statics = append(statics, om("file", j.file, "seconds", j.seconds))
		default:
			squelch = append(squelch, om("file", j.file, "seconds", j.seconds, "kind", "off"))
		}
	}
	manifest := []byte(jsStringify(om("version", 1, "lines", lines, "squelch", squelch, "static", statics, "files", listed), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# data/common/drone-radio provenance

Derived (deterministic, no timestamps) data (radio chatter for the FPV drone). `+audioProvRegen("drone-radio")+`
Sources (read from the game archives, decoded as the sound step does; "EXP/sound/wav/" in the table names that decoded layout): already-decoded WAVs (16-bit PCM mono; 16 kHz voice lines, 32 / 48 kHz effects) encoded to Opus in Ogg (libopus 1.6.1 (bc2export, opus-go), 32k for voice lines, 64k for effects, application audio; extension .opus); the table lists the Opus bytes / sha256 and the source WAV's bytes / sha256; manifest §seconds§ are the source WAV lengths.
Lines: the §_R_§ (radio) commander lines of the Conquest/Rush multiplayer VO, per faction the first variant of every event, then second, third ... variants, <= 4 s, at most 60.
us = VO/EN/MP/Commander, ru = VO/Common/MP/RU/Commander (Common/ suggests the original-language Russian recording (inferred), not verified by listening). The lines are clean voice, NOT radio filtered (inferred)
(the game applies the filter at runtime: Sound/VO/VO_Radio, VO_Radio_Effects dbx); squelch = VO_Radio_Effects_Off_Click_01..07 (squelch-close clicks), static = VO_Radio_Effects_Static_01..07.
Served as a pack at §/map/drone-radio/<file>§.

| file | bytes | sha256 | source | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

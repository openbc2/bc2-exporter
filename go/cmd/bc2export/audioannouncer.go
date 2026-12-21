package main

// The announcer pack (port of scripts/build-announcer-audio.js, which imported the WAV reader of build-drone-radio-audio.js):
// data/common/announcer/ (manifest.json, PROVENANCE.md, *.ogg). The original BC2 Conquest announcer lines (level-placed
// VoiceOverEntityData, see docs/reports/bc2-voice-callouts.md section 1a; team-wide, non-positional).
// Sources (sound/wav/Sound/VO/): US = EN/bc2_us/gm/{gmcq,gmge} "vomp_us_*"; RU = Common/bc2_ru/gm/{gmcq,gmge} "vomp_ru_*" (the
// Russian-language set), fallback EN/bc2_ru/gm "vomp_ruen_*" only for an event where the Common set has no file (none was missing).
// Every variant of an event is kept (sorted by number). Re-encoded 48 kHz mono WAV -> Opus in Ogg (24k, application voip, mono,
// 48 kHz; extension .ogg). Wiring and event mapping: docs/reports/bc2-voice-callouts.md section 1a, docs/bc2_original_mechanics.md 8e.
//   [P] language of the RU set not verified by listening; the Common/ placement and the "ru" vs "ruen" stem suggest original Russian
//       vs Russian team in English.
// Manifest: { version: 1, format: 'ogg', lines: { <event>: { us: [file], ru: [file] } }, durations: { <file>: seconds } (source
// length), files: [{ file, bytes, sha256, source }] }. The sources are not pinned (the variants are listed from the archive).

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/opusenc"
)

func init() { registerAudioPack(audioPack{name: "announcer", dir: "common/announcer", build: buildAnnouncerAudio}) }

type annSource struct{ dir, stem string }

type annEvent struct {
	name string
	us   []annSource
	ru   []annSource
}

func annEv(name, gm, us, ru, ruen string) annEvent {
	return annEvent{name,
		[]annSource{{"EN/bc2_us/gm/" + gm, "vomp_us_" + us + "_r"}},
		[]annSource{{"Common/bc2_ru/gm/" + gm, "vomp_ru_" + ru + "_r"}, {"EN/bc2_ru/gm/" + gm, "vomp_ruen_" + ruen + "_r"}}}
}

// event order of the JS Object.entries
var annEvents = []annEvent{
	annEv("flag_taken", "gmcq", "gmcq_flag_taken", "gmcq_flag_taken", "gmcq_flag_taken"),
	annEv("flag_lost", "gmcq", "gmcq_flag_lost", "gmcq_flag_lost", "gmcq_flag_lost"),
	annEv("team_almost_lost", "gmcq", "gmcq_team_almost_lost", "gmcq_team_almost_lost", "gmcq_team_almost_lost"),
	annEv("team_almost_won", "gmcq", "gmcq_team_almost_won", "gmcq_team_almost_won", "gmcq_team_almost_won"),
	annEv("round_won", "gmge", "gmge_won", "gmge_won", "gmge_won"),
	annEv("round_lost", "gmge", "gmge_lost", "gmge_lost", "gmge_lost"),
	annEv("round_start", "gmge", "gmge_start_round", "gmge_start_round", "gmge_start_round"),
	// the mortar strike call (VOEvent VOMP_Commander_Confirm_Coordinates_Received, EventType ETMortarStrike, VOListenerParam Listener
	// LptInflictor = the caller only; Sound/VO_triggers/MP/{US,RU}/VO_MP_*_Gameinfo.dbx). Played by client/mortar-vo.js, not by the announcer.
	annEv("mortar_confirm", "gmge", "gmge_mortarstrike_confirm", "gmge_mortarstrike_confirm", "gmge_mortarstrike_confirm"),
}

type annVariant struct {
	rel  string
	n    int
	file string
	src  string
	sec  float64
}

// annVariants is variantsOf(): the "<stem>_<n>_wave.wav" files of a directory, sorted by n.
func annVariants(a *audioCtx, s annSource) []annVariant {
	re := regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(s.stem) + `_(\d+)_wave\.wav$`)
	var out []annVariant
	for _, rel := range b1ListWaves(a, "Sound/VO/"+s.dir) {
		if m := re.FindStringSubmatch(baseOf(rel)); m != nil {
			n, _ := strconv.Atoi(m[1])
			out = append(out, annVariant{rel: rel, n: n})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].n < out[j].n })
	return out
}

func buildAnnouncerAudio(a *audioCtx) ([]audioFile, error) {
	used := map[string]string{}
	langLines := map[string][]annVariant{} // "<event>/<lang>" -> variants
	var all []annVariant
	for _, ev := range annEvents {
		for _, l := range []struct {
			lang string
			srcs []annSource
		}{{"us", ev.us}, {"ru", ev.ru}} {
			key := ev.name + "/" + l.lang
			for _, s := range l.srcs {
				vs := annVariants(a, s)
				if len(vs) == 0 {
					continue
				}
				used[key] = s.stem
				for i := range vs {
					vs[i].file = fmt.Sprintf("%s_%s_%02d.ogg", l.lang, ev.name, i+1)
					vs[i].src = "EXP/sound/wav/Sound/VO/" + s.dir + "/" + baseOf(vs[i].rel)
				}
				langLines[key] = vs
				break // the first source that has files wins; the fallback is not mixed in
			}
			if len(langLines[key]) == 0 {
				return nil, fmt.Errorf("no source lines for %s", key)
			}
			all = append(all, langLines[key]...)
		}
	}
	rels := make([]string, len(all))
	for i, v := range all {
		rels[i] = v.rel
	}
	if err := a.ensure(rels); err != nil {
		return nil, err
	}
	wavs := map[string][]byte{}
	pins := make([]apin, len(all))
	for i, v := range all {
		w, _, err := a.decodeWaveToWav(v.rel)
		if err != nil {
			return nil, err
		}
		sec, _, _, err := b1Seconds(w)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", v.rel, err)
		}
		all[i].sec = sec
		wavs[v.rel] = w
		pins[i] = apin{rel: v.rel}
	}
	enc, err := b1PrepareKnown(pins, func(int) opusenc.Options { return opusenc.Options{Bitrate: 24000, Application: "voip"} }, wavs, true)
	if err != nil {
		return nil, err
	}
	dir := audioDir("announcer")
	var files []audioFile
	var listed []any
	var rows []string
	durations := om()
	for i, v := range all {
		files = append(files, audioFile{dir + "/" + v.file, enc[i]})
		durations.set(v.file, v.sec)
		lrow := om("file", v.file, "bytes", len(enc[i]), "sha256", sha256Hex(enc[i]), "source", v.src)
		if err := a.setLoopFields(lrow, v.rel, nil); err != nil { // voice lines: LtNone unless a template loops them
			return nil, err
		}
		listed = append(listed, lrow)
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s |", v.file, len(enc[i]), sha256Hex(enc[i]), v.src))
	}
	lines := om()
	var counts []string
	for _, ev := range annEvents {
		us, ru := langLines[ev.name+"/us"], langLines[ev.name+"/ru"]
		lo := om()
		for _, p := range []struct {
			lang string
			vs   []annVariant
		}{{"us", us}, {"ru", ru}} {
			var fs []any
			for _, v := range p.vs {
				fs = append(fs, v.file)
			}
			lo.set(p.lang, fs)
		}
		lines.set(ev.name, lo)
		counts = append(counts, fmt.Sprintf("| %s | %d | %d | %s | %s |", ev.name, len(us), len(ru), used[ev.name+"/us"], used[ev.name+"/ru"]))
	}
	manifest := []byte(jsStringify(om("version", 1, "format", "ogg", "lines", lines, "durations", durations, "files", listed), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# data/common/announcer provenance

Derived (deterministic, no timestamps) data: the original BC2 Conquest announcer lines (team-wide, non-positional) and the mortar strike confirmation (§mortar_confirm§: VOMP_Commander_Confirm_Coordinates_Received, heard by the caller only). `+audioProvRegen("announcer")+`
Sources (read from the game archives, decoded as the sound step does; "EXP/sound/wav/" in the table names that decoded layout), under §Sound/VO/§.
Selection: EVERY variant of each event, sorted by variant number; US = §EN/bc2_us/gm/{gmcq,gmge}§ (§vomp_us_*§, English). RU = §Common/bc2_ru/gm/{gmcq,gmge}§ (§vomp_ru_*§, the Russian-language set (inferred: language not verified by listening; the
§Common/§ placement and the §ru§ vs §ruen§ stem suggest original Russian vs Russian team in English)); the §EN/bc2_ru§ (§vomp_ruen_*§) lines are NOT used unless a Common set is missing for an event (none was missing).
Encoding: 48 kHz mono 16-bit WAV decoded from the archives -> libopus 1.6.1 (bc2export, opus-go), 24k, application voip, mono, 48 kHz (Opus in Ogg, extension .ogg).
manifest.json: §durations§ are the source WAV lengths in seconds.

| event | us files | ru files | us source stem | ru source stem |
|---|---|---|---|---|
`) + strings.Join(counts, "\n") + bt(`

| file | bytes | sha256 | source |
|---|---|---|---|
`) + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

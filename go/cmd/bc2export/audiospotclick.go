package main

// The spot-click pack: data/common/spot-click/ (manifest.json, PROVENANCE.md, .opus). Two original UI sounds for the spot key:
// "empty" (Q pressed, nothing marked) = VO_Radio_Effects_Off_Click_07 (radio squelch, the shortest of the seven, 345 ms),
// "throttled" (Q pressed inside the 3 s throttle) = Menu_NoGo_1. The other candidates (PC_Select_Click_01, PC_Cancel_Click_01,
// Weapons/Deploy/trigger_click) are decoded for the PROVENANCE table only and not shipped. Roles are our choice [U ours].
// Encoding: Opus in Ogg, application audio (clicks are short transients), 48k, source channels kept.

import (
	"fmt"
	"strconv"
	"strings"

	"bc2export/internal/opusenc"
)

func init() {
	registerAudioPack(audioPack{name: "spot-click", dir: "common/spot-click", build: buildSpotClickAudio})
}

func buildSpotClickAudio(a *audioCtx) ([]audioFile, error) {
	var pins []apin
	var roles []string // "empty" / "throttled" / "" (candidate only)
	for i := 1; i <= 7; i++ {
		pins = append(pins, apin{rel: fmt.Sprintf("Sound/VO_Radio_Effects_Waves/VO_Radio_Effects_Off_Click_%02d_Wave.wav", i)})
		role := ""
		if i == 7 { // the shortest (345 ms); 01..06 last 0.64..2.96 s, decoded for the table only
			role = "empty"
		}
		roles = append(roles, role)
	}
	pins = append(pins, apin{rel: "Sound/UI/Menu_NoGo_1_Wave.wav"})
	roles = append(roles, "throttled")
	for _, r := range []string{"Sound/UI/PC_Select_Click_01_Wave.wav", "Sound/UI/PC_Cancel_Click_01_Wave.wav", "Sound/Weapons/Deploy/trigger_click_Wave.wav"} {
		pins = append(pins, apin{rel: r})
		roles = append(roles, "")
	}
	src, err := b1Prepare(a, pins, func(int) opusenc.Options { return opusenc.Options{Bitrate: 48000, Application: "audio"} }, false)
	if err != nil {
		return nil, err
	}
	dir := audioDir("spot-click")
	var files []audioFile
	var listed []any
	var rows []string
	lists := map[string][]any{}
	total := 0
	for i, p := range pins {
		sec, err := wavSeconds(src[i].wav, p.rel)
		if err != nil {
			return nil, err
		}
		name := opusOf(baseOf(p.rel))
		shipped := roles[i] != ""
		if shipped {
			op := src[i].opus
			files = append(files, audioFile{dir + "/" + name, op})
			listed = append(listed, om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "seconds", sec.seconds))
			lists[roles[i]] = append(lists[roles[i]], name)
			total += len(op)
		}
		rows = append(rows, fmt.Sprintf("| §%s§ | %d ms | %d Hz | %d | %s | %s |", p.rel, int(sec.seconds*1000+0.5), src[i].info.Rate, src[i].info.Channels, roles[i], map[bool]string{true: name, false: "(not shipped)"}[shipped]))
	}
	manifest := []byte(jsStringify(om("version", 1, "empty", lists["empty"], "throttled", lists["throttled"], "files", listed), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# data/common/spot-click provenance

Derived. `+audioProvRegen("spot-click")+` Presentation only (UI feedback of the spot key). Served at /map/spot-click/ by the generic pack loader. `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, libopus 1.6.1 (bc2export, opus-go) 48k, application audio, source channels kept).
Manifest: {version, empty: [files], throttled: [files], files: [...]}. empty = VO_Radio_Effects_Off_Click_07 (radio squelch, shortest of seven), throttled = Menu_NoGo_1. Roles are our choice (our choice); no original code that plays them was read. Candidates decoded but not shipped are listed with measured duration / rate / channels.

| source wave (game path) | duration | rate | channels | role | output file |
|---|---|---|---|---|---|
`) + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

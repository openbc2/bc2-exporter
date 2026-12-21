package main

// The conquest, defib, combat and motionsensor packs (ports of scripts/build-{conquest,defib,combat,motionsensor}-audio.js).

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// parsePinText reads a source list: one rel below sound/wav/Sound per line.
func parsePinText(text string) []apin {
	var out []apin
	for _, l := range strings.Fields(text) {
		out = append(out, apin{rel: "Sound/" + l})
	}
	return out
}

// round4 is Math.round(x * 1e4) / 1e4.
func round4(x float64) float64 { return math.Floor(x*1e4+0.5) / 1e4 }

func baseOf(rel string) string { return path.Base(rel) }

// ---- conquest

func init() { registerAudioPack(audioPack{name: "conquest", build: buildConquestAudio}) }

func buildConquestAudio(a *audioCtx) ([]audioFile, error) {
	type pin struct {
		src string
		dur float64
	}
	pins := []pin{
		{"BC2_HUD_Capping_Flag_01_Wave.wav", 0.7},
		{"BC2_HUD_Loosing_Flag_01_Wave.wav", 0.885},
		{"BC2_HUD_CappingFlag_Completed_01_Wave.wav", 5.5},
	}
	var ap []apin
	for _, p := range pins {
		ap = append(ap, apin{rel: "Sound/UI/" + p.src})
	}
	src, err := a.prepare(ap)
	if err != nil {
		return nil, err
	}
	dir := audioDir("conquest")
	var files []audioFile
	var listed []any
	type row struct {
		name, sha, source, ssha string
		bytes, sbytes           int
	}
	var rows []row
	for i, p := range pins {
		name := opusOf(p.src)
		files = append(files, audioFile{dir + "/" + name, src[i].opus})
		r := row{name, sha256Hex(src[i].opus), "EXP/sound/wav/Sound/UI/" + p.src, src[i].srcSha(), len(src[i].opus), src[i].srcBytes()}
		rows = append(rows, r)
		listed = append(listed, om("name", r.name, "bytes", r.bytes, "sha256", r.sha, "source", r.source, "sourceBytes", r.sbytes, "sourceSha256", r.ssha))
	}
	n := func(i int) string { return opusOf(pins[i].src) }
	cq := []*omap{om("file", n(0), "periodS", pins[0].dur), om("file", n(1), "periodS", pins[1].dur), om("file", n(2), "durationS", pins[2].dur)}
	for i, o := range cq { // UI waves: no sound template plays them, so loop_mode LtNone (the client repeats the ticks itself)
		if err := a.setLoopFields(o, ap[i].rel, &src[i].info); err != nil {
			return nil, err
		}
	}
	manifest := om("version", 1, "tick", cq[0], "losing", cq[1], "captured", cq[2], "files", listed)
	files = append(files, audioFile{dir + "/manifest.json", []byte(jsStringify(manifest, 1) + "\n")})
	var tbl []string
	for _, r := range rows {
		tbl = append(tbl, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", r.name, r.bytes, r.sha, strings.TrimPrefix(r.source, "EXP/sound/wav/"), r.sbytes, r.ssha))
	}
	prov := bt(`# data/common/conquest-audio provenance

Derived (deterministic, no timestamps) data (Conquest flag capture sounds). `+audioProvRegen("conquest")+`
Sources (read-only): the game archives; the WAVs are decoded by bc2export (EA-XAS 2ch 48 kHz), not compared with a pin, encoded to Opus in Ogg (`+audioEnc+`, bitexact, no metadata, source channels kept; extension .opus). The table lists the Opus file's bytes / sha256 and the source WAV's bytes / sha256.
There is no dbx sound template for these three files, so the emitter, loudness, looping and the trigger are NOT in the data. Measured from the WAVs: the two ticks are a 30-40 ms full-scale click followed by digital silence
to the end of the file (0.700 s / 0.885 s), so a gapless loop of the file gives the tick rate (inferred); the stinger is 5.5 s. The trigger rule and gains are ours (unverified) (client/conquest-audio.js).
Served as a pack at §/map/conquest-audio/<name>§.

| file | bytes | sha256 | source (game path, decoded from the archives) | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + strings.Join(tbl, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

// ---- defib

type wavInfo struct {
	seconds        float64
	channels, rate int
}

// wavSeconds is wavSeconds() of build-defib-audio.js.
func wavSeconds(d []byte, name string) (wavInfo, error) {
	if len(d) < 44 || string(d[0:4]) != "RIFF" || string(d[8:12]) != "WAVE" {
		return wavInfo{}, fmt.Errorf("%s: not a RIFF WAVE", name)
	}
	pos, byteRate, nbytes, channels, rate := 12, 0, 0, 0, 0
	u16 := func(o int) int { return int(d[o]) | int(d[o+1])<<8 }
	u32 := func(o int) int { return u16(o) | u16(o+2)<<16 }
	for pos+8 <= len(d) {
		id, size := string(d[pos:pos+4]), u32(pos+4)
		if id == "fmt " {
			channels, rate, byteRate = u16(pos+10), u32(pos+12), u32(pos+16)
		}
		if id == "data" {
			nbytes = size
			if len(d)-pos-8 < nbytes {
				nbytes = len(d) - pos - 8
			}
			break
		}
		pos += 8 + size + (size & 1)
	}
	if byteRate == 0 || nbytes == 0 {
		return wavInfo{}, fmt.Errorf("%s: no fmt/data", name)
	}
	return wavInfo{round4(float64(nbytes) / float64(byteRate)), channels, rate}, nil
}

func init() {
	registerAudioPack(audioPack{name: "defib", build: buildDefibAudio, extra: []string{"common/PROVENANCE-defib-audio.md"}})
}

func buildDefibAudio(a *audioCtx) ([]audioFile, error) {
	const dirRel = "Sound/Weapons/Handheld/Defibrillator/"
	waves := []string{"Defibrillator_Ready_01_Wave.wav", "Defibrillator_Fire_Close_01_Wave.wav"}
	dbxNames := []string{"Defibrillator_Deploy", "Defibrillator_Fire_01", "Defibrillator_Fire_Close_01_Wave", "Defibrillator_Ready_01_Wave"}
	var ap []apin
	for _, w := range waves {
		ap = append(ap, apin{rel: dirRel + w})
	}
	src, err := a.prepare(ap)
	if err != nil {
		return nil, err
	}
	dir := audioDir("defib")
	var files []audioFile
	var listed []any
	var inputs []string
	secs := map[string]float64{}
	total := 0
	for i, w := range waves {
		data := src[i].wav
		if len(data) > 1024*1024 {
			return nil, fmt.Errorf("%s: over 1 MiB", w)
		}
		wi, err := wavSeconds(data, w)
		if err != nil {
			return nil, err
		}
		name := opusOf(w)
		files = append(files, audioFile{dir + "/" + name, src[i].opus})
		lrow := om("name", name, "bytes", len(src[i].opus), "sha256", sha256Hex(src[i].opus), "seconds", wi.seconds)
		if err := a.setLoopFields(lrow, dirRel+w, &src[i].info); err != nil {
			return nil, err
		}
		listed = append(listed, lrow)
		total += len(src[i].opus)
		secs[w] = wi.seconds
		inputs = append(inputs, fmt.Sprintf("| §%s%s§ | %d | §%s§ | %s |", dirRel, w, len(data), sha256Hex(data), name))
	}
	for _, n := range dbxNames {
		js, _, err := a.dbxFile(dirRel + n + ".dbx")
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, fmt.Sprintf("| §%s%s.dbx§ (as dbx/...dbx.json) | %d | §%s§ | (values read, nothing copied) |", dirRel, n, len(js), sha256Hex(js)))
	}
	ready, closeF := opusOf(waves[0]), opusOf(waves[1])
	sound := func(template string, layers []any, loudness float64, cone float64, skip bool, extra ...any) *omap {
		o := om("template", template, "layers", layers, "loudness", loudness, "maxInstances", 30, "minDistance", 0, "slope", 1,
			"attenuation", "DatLinear", "coneMinDistance", cone, "skipDuplicates", skip)
		for i := 0; i+1 < len(extra); i += 2 {
			o.set(extra[i].(string), extra[i+1])
		}
		return o
	}
	sounds := om(
		"deploy", sound("Defibrillator_Deploy", []any{om("file", ready, "delay", 0)}, 85, 1.5, false),
		"fire", sound("Defibrillator_Fire_01", []any{om("file", closeF, "delay", 0), om("file", ready, "delay", 3.1)}, 100, 3, true, "duplicateDistance", 5, "duplicateFrames", 3),
	)
	manifestObj := om("version", 1, "files", listed, "sounds", sounds, "unverified", []any{
		"Fire_01 ScaleClamp / HighPass / Physics filter chain not decoded", "cone emitter OutsideVolume -12 dB not applied", "trigger events not read from the game code"})
	manifest := []byte(jsStringify(manifestObj, 2) + "\n")
	nAudio := len(files)
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# defib-audio provenance

Derived. `+audioProvRegen("defib")+` Presentation only.
Served at /map/defib-audio/ by the generic pack loader. `+strconv.Itoa(nAudio)+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, bitexact, no metadata, source channels kept). Structure / values: graph + loudness + delay 3.1 s, (unverified) filter nodes.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(strings.Join(inputs, "\n")) + "\n\nManifest: " + strconv.Itoa(len(manifest)) + " bytes, `" + sha256Hex(manifest) + "`.\n"
	files = append(files, audioFile{"common/PROVENANCE-defib-audio.md", []byte(prov)})
	return files, nil
}

// ---- combat

func init() { registerAudioPack(audioPack{name: "combat", build: buildCombatAudio}) }

func buildCombatAudio(a *audioCtx) ([]audioFile, error) {
	pins := parsePinText(combatPinText)
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("combat")
	type row struct {
		rel, name, sha string
		bytes          int
	}
	var files []audioFile
	var rows []row
	var listed []any
	seen := map[string]bool{}
	total := 0
	for i, p := range pins {
		name := opusOf(baseOf(p.rel))
		if seen[name] {
			return nil, fmt.Errorf("duplicate basename %s", name)
		}
		seen[name] = true
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		rel := "sound/wav/" + p.rel
		rows = append(rows, row{rel, name, sha256Hex(op), len(op)})
		total += len(op)
		lrow := om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "source", rel, "sourceBytes", src[i].srcBytes(), "sourceSha256", src[i].srcSha())
		if err := a.setLoopFields(lrow, p.rel, &src[i].info); err != nil {
			return nil, err
		}
		listed = append(listed, lrow)
	}
	names := func(re *regexp.Regexp) []any {
		out := []any{}
		for _, r := range rows {
			if re.MatchString(r.rel) {
				out = append(out, r.name)
			}
		}
		return out
	}
	imp := func(m string) []any { return names(regexp.MustCompile(`(?i)/melee_impact_` + m + `_`)) }
	em := func(loud, minD, slope float64, max int) *omap {
		return om("loudness", loud, "minDistance", minD, "slope", slope, "maxInstances", max)
	}
	manifest := om("version", 1,
		"knife", om(
			"swing", names(regexp.MustCompile(`Knife_Attack_0\d_Wave`)), "kill", names(regexp.MustCompile(`Knife_Attack_Kill_`)),
			"impact", om("body", imp("body"), "hard", imp("hard"), "metal", imp("metal"), "wood", imp("wood"), "soft", imp("soft")),
			"emitters", om(
				"swing", em(110, 1.5, 2.3, 16), "kill", em(120, 2, 3.5, 16), "body", em(115, 2, 4, 12), "hard", em(100, 1, 2.5, 8),
				"metal", em(100, 1, 2.5, 5), "soft", em(100, 2.049, 3.5, 8), "wood", em(100, 1, 2.5, 8))),
		"death", om(
			"close", names(regexp.MustCompile(`US_Death_Scream_Close_`)), "distant", names(regexp.MustCompile(`US_Death_Scream_Distant_`)),
			"switchDistanceM", 12, "distantDelayS", 0.212, "loudness", 106, "maxInstances", 5,
			"emitters", om("close", om("minDistance", 1, "slope", 1), "distant", om("minDistance", 1, "slope", 1))),
		"files", listed)
	files = append(files, audioFile{dir + "/manifest.json", []byte(jsStringify(manifest, 1) + "\n")})
	var tbl []string
	for i, r := range rows {
		tbl = append(tbl, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", r.name, r.bytes, r.sha, pins[i].rel, src[i].srcBytes(), src[i].srcSha()))
	}
	prov := bt(`# data/common/combat-audio provenance

Derived (deterministic, no timestamps) data. `+audioProvRegen("combat")+`
Sources (read-only): the game archives; the WAVs are decoded by bc2export, not compared with a pin, encoded to Opus in Ogg (`+audioEnc+`, source channel count kept; extension .opus). manifest.json carries the emitter values read from the dbx (see the comment in the script).
Why: original knife swing/kill/impact sounds and soldier death screams (close + distant layers); served as a pack at §/map/combat-audio/<name>§. The file table lists the Opus file's bytes and sha256 and the source WAV's bytes / sha256 (measured in this run, not pinned).
Total `+strconv.Itoa(len(rows))+` files, `+strconv.Itoa(total)+` bytes (excluding manifest.json and this file).

| file | bytes | sha256 | source (game path, decoded from the archives) | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + strings.Join(tbl, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

// ---- motionsensor

// msTemplateInfo is templateInfo() of build-motionsensor-audio.js: the info object (in key order) and the resolved wave.
func (a *audioCtx) msTemplateInfo(name string) (*omap, string, error) {
	const rel = "Weapons/Handheld/MotionSensor/"
	_, doc, err := a.dbxFile("Sound/" + rel + name + ".dbx")
	if err != nil {
		return nil, "", err
	}
	v := newDbxView(doc)
	ts := v.ofType("Audio.SoundTemplate")
	if len(ts) == 0 {
		return nil, "", fmt.Errorf("%s: no Audio.SoundTemplate", name)
	}
	t := sdFields(ts[0])
	var cone *sdNode
	coneRe := regexp.MustCompile(`^Audio\.SoundSource\w*Emitter$`)
	for _, n := range v.all {
		if coneRe.MatchString(n.Attrs["type"]) {
			cone = n
			break
		}
	}
	var waves []string
	for _, n := range v.ofType("Audio.SamplerWaveMapEntry") {
		w := sdFields(n)["Wave"]
		if w == nil {
			return nil, "", fmt.Errorf("%s: wave map entry without Wave", name)
		}
		parts := strings.Split(w.Attrs["ref"], "/")
		if len(parts) < 2 {
			return nil, "", fmt.Errorf("%s: bad wave ref", name)
		}
		waves = append(waves, parts[len(parts)-2])
	}
	if len(waves) != 1 {
		return nil, "", fmt.Errorf("%s: expected one sampler wave, found %d", name, len(waves))
	}
	need := func(field string) (*sdNode, error) {
		c := t[field]
		if c == nil {
			return nil, fmt.Errorf("%s: template has no %s", name, field)
		}
		return c, nil
	}
	loud, err := need("Loudness")
	if err != nil {
		return nil, "", err
	}
	mi, err := need("MaxInstanceCount")
	if err != nil {
		return nil, "", err
	}
	skip, err := need("SkipDuplicateSpawns")
	if err != nil {
		return nil, "", err
	}
	lv, _ := sdNum(loud)
	miv := 0.0
	if len(mi.Int32) > 0 {
		miv = float64(mi.Int32[0])
	}
	or := func(c *sdNode, d float64) float64 {
		if f, ok := sdNum(c); ok {
			return f
		}
		return d
	}
	info := om("template", "Sound/"+rel+name, "wave", waves[0], "loudness", lv, "maxInstances", miv,
		"minDistance", or(t["MasterMinDistance"], 0), "slope", or(t["MasterDistanceSlope"], 1))
	if cone != nil {
		f := sdFields(cone)
		info.set("emitterType", strings.TrimPrefix(cone.Attrs["type"], "Audio.SoundSource"))
		setNum := func(key string, c *sdNode) {
			if x, ok := sdNum(c); ok { // JSON.stringify drops an undefined value
				info.set(key, x)
			}
		}
		setNum("coneMinDistance", f["MinDistance"])
		setNum("coneSlope", f["DistanceSlope"])
		at := f["AttenuationType"]
		if at == nil || at.Text == nil {
			return nil, "", fmt.Errorf("%s: emitter has no AttenuationType", name)
		}
		info.set("attenuation", *at.Text)
		if f["OutsideVolume"] != nil {
			setNum("outsideVolumeDb", f["OutsideVolume"])
		} else {
			info.set("outsideVolumeDb", nil)
		}
	} else {
		info.set("emitterType", nil)
		info.set("coneMinDistance", nil)
		info.set("coneSlope", nil)
		info.set("attenuation", nil)
		info.set("outsideVolumeDb", nil)
	}
	info.set("skipDuplicates", skip.BytesHex != nil && *skip.BytesHex == "01")
	if d, ok := sdNum(t["PreventDuplicateSpawnDistance"]); ok {
		info.set("duplicateDistance", d)
	} else {
		info.set("duplicateDistance", nil)
	}
	return info, waves[0], nil
}

func init() {
	registerAudioPack(audioPack{name: "motionsensor", build: buildMotionsensorAudio, extra: []string{"common/PROVENANCE-motionsensor-audio.md"}})
}

func buildMotionsensorAudio(a *audioCtx) ([]audioFile, error) {
	const waveDir = "Weapons/Handheld/MotionSensor"
	type pin struct{ file string }
	pins := []pin{
		{"MotionSensor_Fire_Start_Wave.wav"},
		{"Motion_Sensor_Beep_Detected_01_Wave.wav"},
		{"Motion_Sensor_Beep_Detected_In_Vehicle_01_Wave.wav"},
	}
	sounds := [][3]string{
		{"fireStart", "MotionSensor_FireStart", "MotionSensor_Fire_Start_Wave.wav"},
		{"beepFromSensor", "Motion_Sensor_Beep_From_Sensor_01", "Motion_Sensor_Beep_Detected_01_Wave.wav"},
		{"beepInVehicle", "Motion_Sensor_Beep_In_Vehicle_01", "Motion_Sensor_Beep_Detected_In_Vehicle_01_Wave.wav"},
	}
	var ap []apin
	for _, p := range pins {
		ap = append(ap, apin{rel: "Sound/" + waveDir + "/" + p.file})
	}
	src, err := a.prepare(ap)
	if err != nil {
		return nil, err
	}
	dir := audioDir("motionsensor")
	var files []audioFile
	var listed []any
	var inputs []string
	byWave := map[string]string{}
	seconds := map[string]float64{}
	total := 0
	for i, p := range pins {
		d := src[i].wav
		if string(d[0:4]) != "RIFF" || int(d[34])|int(d[35])<<8 != 16 || string(d[36:40]) != "data" {
			return nil, fmt.Errorf("%s: unexpected WAV layout", p.file)
		}
		ch := int(d[22]) | int(d[23])<<8
		rate := int(d[24]) | int(d[25])<<8 | int(d[26])<<16 | int(d[27])<<24
		dsz := int(d[40]) | int(d[41])<<8 | int(d[42])<<16 | int(d[43])<<24
		sec := round4(float64(dsz) / float64(rate*ch*2))
		name := opusOf(p.file)
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		lrow := om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "channels", ch, "sourceSeconds", sec)
		if err := a.setLoopFields(lrow, "Sound/"+waveDir+"/"+p.file, &src[i].info); err != nil {
			return nil, err
		}
		listed = append(listed, lrow)
		inputs = append(inputs, fmt.Sprintf("| §Sound/%s/%s§ | %d | §%s§ | %s |", waveDir, p.file, len(d), src[i].sha(), name))
		byWave[strings.ToLower(strings.TrimSuffix(p.file, ".wav"))] = name
		seconds[name] = sec
		total += len(op)
	}
	sObj := om()
	for _, s := range sounds {
		info, wave, err := a.msTemplateInfo(s[1])
		if err != nil {
			return nil, err
		}
		want := strings.ToLower(strings.TrimSuffix(s[2], ".wav"))
		if strings.ToLower(wave) != want {
			return nil, fmt.Errorf("%s resolves to wave %s, pinned %s", s[1], wave, s[2])
		}
		file := byWave[want]
		info.set("durationSeconds", seconds[file])
		info.set("layers", []any{om("file", file, "delay", 0)})
		sObj.set(s[0], info)
	}
	manifest := []byte(jsStringify(om("version", 1, "files", listed, "sounds", sObj, "unverified", []any{
		"cone emitter OutsideVolume (-12 dB on fireStart / beepFromSensor) recorded as outsideVolumeDb, not applied",
		"which game event plays which template comes from the names / data fields only (SpottingSound = beepFromSensor)",
		"the beep cadence is the sensor pulse (1.5 s), not part of the sound"}), 1) + "\n")
	nAudio := len(files)
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# motionsensor-audio provenance

Derived. `+audioProvRegen("motionsensor")+` Presentation only.
Served at /map/motionsensor-audio/ by the generic pack loader. `+strconv.Itoa(nAudio)+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, bitexact, no metadata, source channels kept). Structure / values: templates + loudness, resolved waves, (unverified) list in the manifest.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(strings.Join(inputs, "\n")) + "\n\nManifest: " + strconv.Itoa(len(manifest)) + " bytes, `" + sha256Hex(manifest) + "`.\n"
	files = append(files, audioFile{"common/PROVENANCE-motionsensor-audio.md", []byte(prov)})
	return files, nil
}

package main

// The parachute pack (port of scripts/build-parachute-audio.js): data/common/parachute-audio/ + data/common/PROVENANCE-parachute-audio.md.
// Sounds of the parachute as a manifest pack (served at /map/parachute-audio/ by the generic pack loader).
// Inputs: Sound/Character/Equipment/Parachute_{Activate_1,Start_01,Stop_01}_Wave.wav (EALayer3, float decode: pinned by channels /
// rate / frames, the sha256 is measured) encoded to Opus (96k, source channels kept).
// Values READ from Sound/Character/Equipment/Parachute_Activate.dbx (one Audio.SoundTemplate, 23 nodes; the three *_Wave.dbx only
// name the waves: Activate_1 5.0069 s, Start_01 2.6435 s, Stop_01 2.5075 s, all IsStreaming, Normalize 1):
//   [C] two public events, "Start" and "Stop", received by a ReceiveNode. Start triggers the sampler "Loop" and the sampler "Start";
//       Stop releases the sampler "Loop" and triggers the sampler "Stop" (checked from the connections at build time).
//   [C] sampler "Loop" -> Parachute_Activate_1_Wave, wave-map Loop = LtForward (looping); "Start" -> Parachute_Start_01_Wave, LtNone
//       (one-shot); "Stop" -> Parachute_Stop_01_Wave, LtNone (one-shot). Pitch 1, amplitude 1, no delay, no random.
//   [C] template: Loudness 92, MaxInstanceCount 8, MasterMinDistance 0, MasterDistanceSlope 1, SkipDuplicateSpawns 0 (distance 10 /
//       3 frames unused), AILoudness -1, DopplerFactor 1.
//   [C] each sampler has its own SoundOutput on its own Audio.SoundSourceFlatEmitter (not a cone): MinDistance 10, DistanceSlope 20,
//       DatLogarithmic, Gain 0, Angle 90.
//   [P] roles from names + wiring: Start = open (canopy deploys, plays together with the loop), Loop = loop (while the chute is
//       open, released by Stop), Stop = close (chute cut / landing). Which game moment sends the Start / Stop events is not read
//       from the game code.
//   [U] the ADSR / LFO / Physics(Distance) / ScaleClamp / Condition(>= 0.9) / Camera / Rumble nodes: they drive a camera pitch / yaw /
//       roll wobble and pad rumble from the Start event and a physics distance; not decoded, not applied (first-person camera / pad,
//       not sound).
//   [U] what "Release" does to a looping sampler (immediate stop or tail) is not read; the Stop one-shot plays on top. Gapless
//       looping of the Opus file (encoder pre-skip) is not measured.

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "parachute", build: buildParachuteAudio,
		extra: []string{"common/PROVENANCE-parachute-audio.md"}})
}

const parachuteTemplate = "Character/Equipment/Parachute_Activate"

type parachuteSampler struct {
	name, wave, loop    string
	started, released   []string
	pitch               float64
	emType, emAttenuate string
	emMin, emSlope      float64
}

func sdNeedNum(c *sdNode, what string) (float64, error) {
	f, ok := sdNum(c)
	if !ok {
		return 0, fmt.Errorf("dbx: no number in %s", what)
	}
	return f, nil
}

// readParachuteTemplate is readTemplate() of the JS builder: the checked wiring of the Audio.SoundTemplate.
func readParachuteTemplate(a *audioCtx) (samplers []parachuteSampler, loudness, maxInst, minDist, slope float64, skip bool, js []byte, err error) {
	js, doc, err := a.dbxFile("Sound/" + parachuteTemplate + ".dbx")
	if err != nil {
		return
	}
	v := newDbxView(doc)
	tpls := v.ofType("Audio.SoundTemplate")
	if len(tpls) != 1 {
		err = fmt.Errorf("expected one Audio.SoundTemplate")
		return
	}
	tpl := sdFields(tpls[0])
	if n := len(sdRefList(tpl["Nodes"])); n != 23 {
		err = fmt.Errorf("template shape changed (23 nodes expected, found %d)", n)
		return
	}
	events := map[string]string{} // event instance -> name
	var names []string
	for _, id := range sdRefList(tpl["PublicEvents"]) {
		n, e := v.get(id)
		if e != nil {
			err = e
			return
		}
		events[strings.ToLower(id)] = sdText(sdFields(n)["Name"])
		names = append(names, sdText(sdFields(n)["Name"]))
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "Start,Stop" {
		err = fmt.Errorf("public events %v", names)
		return
	}
	portEvent := map[string]string{} // receive node out port -> event name
	for _, rn := range v.ofType("Audio.ReceiveNode") {
		for _, e := range sdRefList(sdFields(rn)["Entries"]) {
			en, e2 := v.get(e)
			if e2 != nil {
				err = e2
				return
			}
			ef := sdFields(en)
			portEvent[sdRefOf(ef["Out"])] = events[strings.ToLower(sdRefOf(ef["Source"]))]
		}
	}
	var conns []map[string]*sdNode
	for _, n := range v.ofType("Audio.SoundNodeConnection") {
		conns = append(conns, sdFields(n))
	}
	outs := v.ofType("Audio.OutputNode")
	if len(outs) == 0 {
		err = fmt.Errorf("no Audio.OutputNode")
		return
	}
	var entries []map[string]*sdNode
	for _, id := range sdRefList(sdFields(outs[0])["Entries"]) {
		n, e := v.get(id)
		if e != nil {
			err = e
			return
		}
		entries = append(entries, sdFields(n))
	}
	from := func(port string) []string {
		out := []string{}
		for _, c := range conns {
			if sdRefOf(c["TargetPort"]) != port {
				continue
			}
			if ev, ok := portEvent[sdRefOf(c["SourcePort"])]; ok {
				out = append(out, ev)
			}
		}
		sort.Strings(out)
		return out
	}
	for _, sn := range v.ofType("Audio.SamplerNode") {
		nf := sdFields(sn)
		name := sdText(nf["Name"])
		grefs := sdRefList(nf["Groups"])
		if len(grefs) == 0 {
			err = fmt.Errorf("%s: no group", name)
			return
		}
		gn, e := v.get(grefs[0])
		if e != nil {
			err = e
			return
		}
		g := sdFields(gn)
		wrefs := sdRefList(g["WaveMap"])
		if len(wrefs) == 0 {
			err = fmt.Errorf("%s: no wave map entry", name)
			return
		}
		en, e := v.get(wrefs[0])
		if e != nil {
			err = e
			return
		}
		entry := sdFields(en)
		parts := strings.Split(sdRefOf(entry["Wave"]), "/")
		if len(parts) < 2 {
			err = fmt.Errorf("%s: bad wave ref", name)
			return
		}
		wave := parts[len(parts)-2] // ref = <asset path>/<guid>
		var oc map[string]*sdNode
		for _, c := range conns {
			if sdRefOf(c["SourcePort"]) == sdRefOf(g["Output"]) {
				oc = c
				break
			}
		}
		if oc == nil {
			err = fmt.Errorf("%s: no output connection", name)
			return
		}
		var ent map[string]*sdNode
		for _, c := range entries {
			if sdRefOf(c["In"]) == sdRefOf(oc["TargetPort"]) {
				ent = c
				break
			}
		}
		if ent == nil {
			err = fmt.Errorf("%s: no output entry", name)
			return
		}
		so, e := v.get(sdRefOf(ent["Output"]))
		if e != nil {
			err = e
			return
		}
		emNode, e := v.get(sdRefOf(sdFields(so)["Emitter"]))
		if e != nil {
			err = e
			return
		}
		em := sdFields(emNode)
		s := parachuteSampler{name: name, wave: wave, loop: sdText(entry["Loop"]),
			started: from(sdRefOf(g["Trigger"])), released: from(sdRefOf(g["Release"])), emType: emNode.Attrs["type"], emAttenuate: sdText(em["AttenuationType"])}
		if s.pitch, err = sdNeedNum(entry["BasePitch"], name+" BasePitch"); err != nil {
			return
		}
		if s.emMin, err = sdNeedNum(em["MinDistance"], name+" MinDistance"); err != nil {
			return
		}
		if s.emSlope, err = sdNeedNum(em["DistanceSlope"], name+" DistanceSlope"); err != nil {
			return
		}
		samplers = append(samplers, s)
	}
	if loudness, err = sdNeedNum(tpl["Loudness"], "Loudness"); err != nil {
		return
	}
	if len(tpl["MaxInstanceCount"].Int32) == 0 {
		err = fmt.Errorf("no MaxInstanceCount")
		return
	}
	maxInst = float64(tpl["MaxInstanceCount"].Int32[0])
	if minDist, err = sdNeedNum(tpl["MasterMinDistance"], "MasterMinDistance"); err != nil {
		return
	}
	if slope, err = sdNeedNum(tpl["MasterDistanceSlope"], "MasterDistanceSlope"); err != nil {
		return
	}
	sk := tpl["SkipDuplicateSpawns"]
	skip = sk != nil && sk.BytesHex != nil && *sk.BytesHex == "01"
	return
}

func buildParachuteAudio(a *audioCtx) ([]audioFile, error) {
	const relDir = "Sound/Character/Equipment/"
	pins := []apin{
		apin{rel: relDir + "Parachute_Activate_1_Wave.wav"},
		apin{rel: relDir + "Parachute_Start_01_Wave.wav"},
		apin{rel: relDir + "Parachute_Stop_01_Wave.wav"},
	}
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("parachute")
	type fileRow struct {
		name    string
		seconds float64
		loop    *[2]int
		rate    int
	}
	var files []audioFile
	var listed []any
	var inputs []string
	byLower := map[string]fileRow{}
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
		inputs = append(inputs, fmt.Sprintf("| §%s§ | %d | %s | %s |", p.rel, len(src[i].wav), src[i].shaCell(), name))
		byLower[strings.ToLower(name)] = fileRow{name, sec.seconds, src[i].info.Loop, src[i].info.Rate}
		total += len(op)
	}
	samplers, loudness, maxInst, minDist, slope, skip, js, err := readParachuteTemplate(a)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", parachuteTemplate, err)
	}
	inputs = append(inputs, fmt.Sprintf("| §Sound/%s.dbx§ (as dbx/...dbx.json) | %d | §%s§ | (values read, nothing copied) |", parachuteTemplate, len(js), sha256Hex(js)))
	role := map[string]string{"Start": "open", "Loop": "loop", "Stop": "close"} // [P] names + wiring
	type snd struct {
		role string
		o    *omap
		s    parachuteSampler
	}
	bySampler := map[string]*snd{}
	sounds := om()
	for _, s := range samplers {
		r := role[s.name]
		if r == "" {
			return nil, fmt.Errorf("unknown sampler %s", s.name)
		}
		f, ok := byLower[strings.ToLower(s.wave+".opus")]
		if !ok {
			return nil, fmt.Errorf("%s: wave %s is not a pinned file", s.name, s.wave)
		}
		if s.loop != "LtForward" && s.loop != "LtNone" {
			return nil, fmt.Errorf("%s: loop type %s", s.name, s.loop)
		}
		mode, loop := waveLoopFields(f.loop, f.rate, s.loop)
		o := om("sampler", s.name, "file", f.name, "seconds", f.seconds, "loop_mode", mode, "loop", loop, "startedBy", s.started, "releasedBy", s.released,
			"loudness", loudness, "maxInstances", maxInst, "minDistance", s.emMin, "slope", s.emSlope, "attenuation", s.emAttenuate,
			"emitter", strings.TrimPrefix(s.emType, "Audio."), "pitch", s.pitch)
		sounds.set(r, o)
		bySampler[r] = &snd{r, o, s}
	}
	expect := map[string][3]string{"open": {"Start", "Start", ""}, "loop": {"Loop", "Start", "Stop"}, "close": {"Stop", "Stop", ""}}
	for r, e := range expect {
		s := bySampler[r]
		if s == nil || s.s.name != e[0] || strings.Join(s.s.started, ",") != e[1] || strings.Join(s.s.released, ",") != e[2] {
			return nil, fmt.Errorf("wiring of %s differs from the documented graph", r)
		}
	}
	manifest := []byte(jsStringify(om("version", 1, "template", "Sound/"+parachuteTemplate,
		"events", om("Start", []any{"open", "loop"}, "Stop", []any{"close"}, "StopReleases", []any{"loop"}),
		"masterMinDistance", minDist, "masterSlope", slope, "skipDuplicates", skip, "files", listed, "sounds", sounds,
		"unverified", []any{"roles (open / loop / close) and the game moments of the Start / Stop events are from names + wiring only",
			"ADSR / LFO / Physics / Condition / Camera / Rumble nodes (camera wobble, pad rumble) not decoded",
			"effect of Release on the loop sampler (cut or tail) not read", "gapless loop of the Opus file not measured"}), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	nAudio := len(listed)
	prov := bt(`# parachute-audio provenance

Derived. `+audioProvRegen("parachute")+` Presentation only.
Served at /map/parachute-audio/ by the generic pack loader. `+strconv.Itoa(nAudio)+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, bitexact, no metadata, source channels kept). Structure / values:
(events Start / Stop, sampler wiring, loop flags, Loudness 92, MaxInstanceCount 8, flat emitters MinDistance 10 / slope 20 DatLogarithmic; (inferred) roles open / loop / close; (unverified) camera / rumble nodes, Release behaviour, gapless loop).
The source WAVs are EALayer3 (float decode): nothing about them is compared with a pin, the sha256 is "measured on this machine" and may differ by one LSB elsewhere.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(strings.Join(inputs, "\n")) + "\n\nManifest: " + strconv.Itoa(len(manifest)) + " bytes, `" + sha256Hex(manifest) + "`.\n"
	files = append(files, audioFile{"common/PROVENANCE-parachute-audio.md", []byte(prov)})
	return files, nil
}

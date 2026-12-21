package main

// The c4 pack (port of scripts/build-c4-audio.js, with gasLayers() of scripts/build-grenade-audio.js).

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// sdPort is portValue(): the UnconnectedValue of a port instance.
func sdPort(v *dbxView, ref string) (float64, error) {
	n := v.by[strings.ToLower(ref)]
	if n == nil {
		return 0, fmt.Errorf("dbx: port %s not found", ref)
	}
	x, ok := sdNum(sdFields(n)["UnconnectedValue"])
	if !ok {
		return 0, fmt.Errorf("dbx: port %s has no UnconnectedValue", ref)
	}
	return x, nil
}

func sdRef(n *sdNode, what string) (string, error) {
	if n == nil {
		return "", fmt.Errorf("dbx: missing %s", what)
	}
	r, ok := n.Attrs["ref"]
	if !ok {
		return "", fmt.Errorf("dbx: %s has no ref", what)
	}
	return r, nil
}

func sdChildRef(n *sdNode, what string) (string, error) {
	if n == nil || len(n.Children) == 0 {
		return "", fmt.Errorf("dbx: %s has no children", what)
	}
	return sdRef(n.Children[0], what)
}

type c4Clamp struct {
	name  string
	stage [4]float64
}

// c4Wiring is SAMPLER_WIRING: sampler name -> (crossfader index, side) per factor.
var c4Wiring = map[string][][2]int{"Distant": {{0, 1}, {1, 0}}, "Far Off": {{1, 1}}, "Close": {{0, 0}, {1, 0}}}

var (
	c4ClampRe = regexp.MustCompile(`(?i)clamp|distant|close`)
	c4DelayRe = regexp.MustCompile(`(?i)delay`)
	c4WaveRe  = regexp.MustCompile(`_wave$`)
)

func stageArr(s [4]float64) []any { return []any{s[0], s[1], s[2], s[3]} }

func (a *audioCtx) gasLayers(rel string, fileOf func(string) (string, error)) (*omap, error) {
	_, doc, err := a.dbxFile("Sound/" + rel + ".dbx")
	if err != nil {
		return nil, err
	}
	v := newDbxView(doc)
	ts := v.ofType("Audio.SoundTemplate")
	if len(ts) == 0 {
		return nil, fmt.Errorf("dbx: %s: no template", rel)
	}
	tf := sdFields(ts[0])
	var clamps []c4Clamp
	for _, n := range v.ofType("Audio.ScaleClampNode") {
		f := sdFields(n)
		c := c4Clamp{}
		if f["Name"] != nil && f["Name"].Text != nil {
			c.name = *f["Name"].Text
		}
		for i, k := range []string{"InMin", "InMax", "OutMin", "OutMax"} {
			r, err := sdRef(f[k], k)
			if err != nil {
				return nil, err
			}
			if c.stage[i], err = sdPort(v, r); err != nil {
				return nil, err
			}
		}
		clamps = append(clamps, c)
	}
	var xf, delay []c4Clamp
	for _, c := range clamps {
		if c.stage[2] == 0 && c.stage[3] == 1 && c.stage[1] <= 250 && c4ClampRe.MatchString(c.name) {
			xf = append(xf, c)
		}
		if c4DelayRe.MatchString(c.name) && c.stage[1] > 500 {
			delay = append(delay, c)
		}
	}
	sort.SliceStable(xf, func(i, j int) bool { return xf[i].stage[0] < xf[j].stage[0] })
	if len(xf) != 2 || len(delay) != 1 {
		return nil, fmt.Errorf("dbx: %s: expected 2 crossfader ramps and 1 delay ramp, found %d / %d", rel, len(xf), len(delay))
	}
	srcs := v.ofType("Audio.SoundSource")
	if len(srcs) == 0 {
		return nil, fmt.Errorf("dbx: %s: no Audio.SoundSource", rel)
	}
	er, err := sdChildRef(sdFields(srcs[0])["Emitters"], "Emitters")
	if err != nil {
		return nil, err
	}
	first := v.by[strings.ToLower(er)]
	if first == nil || first.Attrs["type"] != "Audio.SoundSourceFlatEmitter" {
		return nil, fmt.Errorf("dbx: %s: first emitter is not a flat emitter", rel)
	}
	ef := sdFields(first)
	var layers []any
	for _, n := range v.ofType("Audio.SamplerNode") {
		sf := sdFields(n)
		if sf["Name"] == nil || sf["Name"].Text == nil {
			return nil, fmt.Errorf("dbx: %s: sampler without Name", rel)
		}
		name := *sf["Name"].Text
		wiring, ok := c4Wiring[name]
		if !ok {
			continue // LFE, Urban Bang Layer
		}
		gr, err := sdChildRef(sf["Groups"], "Groups")
		if err != nil {
			return nil, err
		}
		gn := v.by[strings.ToLower(gr)]
		if gn == nil {
			return nil, fmt.Errorf("dbx: %s: group %s not found", rel, gr)
		}
		g := sdFields(gn)
		pr, err := sdRef(g["Pitch"], "Pitch")
		if err != nil {
			return nil, err
		}
		pitch, err := sdPort(v, pr)
		if err != nil {
			return nil, err
		}
		ar, err := sdRef(g["Amplitude"], "Amplitude")
		if err != nil {
			return nil, err
		}
		amp, err := sdPort(v, ar)
		if err != nil {
			return nil, err
		}
		var factors []any
		for _, w := range wiring {
			factors = append(factors, om("ramp", []any{stageArr(xf[w[0]].stage)}, "side", w[1]))
		}
		minD, ok1 := sdNum(ef["MinDistance"])
		slope, ok2 := sdNum(ef["DistanceSlope"])
		gain, ok3 := sdNum(ef["Gain"])
		if !ok3 {
			gain = 0
		}
		var waves []any
		if g["WaveMap"] == nil {
			return nil, fmt.Errorf("dbx: %s: group without WaveMap", rel)
		}
		for _, w := range g["WaveMap"].Children {
			wr, err := sdRef(w, "WaveMap item")
			if err != nil {
				return nil, err
			}
			wn := v.by[strings.ToLower(wr)]
			if wn == nil {
				return nil, fmt.Errorf("dbx: %s: wave map entry %s not found", rel, wr)
			}
			wf := sdFields(wn)
			ref, err := sdRef(wf["Wave"], "Wave")
			if err != nil {
				return nil, err
			}
			parts := strings.Split(ref, "/")
			if len(parts) < 2 {
				return nil, fmt.Errorf("dbx: %s: bad wave ref %s", rel, ref)
			}
			file, err := fileOf(parts[len(parts)-2])
			if err != nil {
				return nil, err
			}
			bp, okb := sdNum(wf["BasePitch"])
			if !okb {
				bp = 1
			}
			wo := om("file", file, "gain", 1, "pitch", round4(pitch*bp))
			if err := a.setLoopFields(wo, strings.Join(parts[:len(parts)-1], "/")+".wav", nil); err != nil {
				return nil, err
			}
			waves = append(waves, wo)
		}
		lay := om("role", strings.Replace(strings.ToLower(name), " ", "", 1), "amp", amp, "delayRamp", []any{stageArr(delay[0].stage)}, "factors", factors)
		if ok1 {
			lay.set("min", minD)
		}
		if ok2 {
			lay.set("slope", slope)
		}
		lay.set("gainDb", gain)
		lay.set("waves", waves)
		layers = append(layers, lay)
	}
	loud, _ := sdNum(tf["Loudness"])
	if tf["MaxInstanceCount"] == nil || len(tf["MaxInstanceCount"].Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", rel)
	}
	return om("loudness", loud, "maxInstances", int(tf["MaxInstanceCount"].Int32[0]), "template", "Sound/"+rel, "layers", layers), nil
}

// c4TemplateInfo is templateInfo() of build-c4-audio.js (skip is the SkipDuplicateSpawns flag).
func (a *audioCtx) c4TemplateInfo(rel string) (info *omap, skip bool, err error) {
	_, doc, err := a.dbxFile("Sound/" + rel + ".dbx")
	if err != nil {
		return nil, false, err
	}
	v := newDbxView(doc)
	ts := v.ofType("Audio.SoundTemplate")
	if len(ts) == 0 {
		return nil, false, fmt.Errorf("%s: no Audio.SoundTemplate", rel)
	}
	t := sdFields(ts[0])
	var cone *sdNode
	if cs := v.ofType("Audio.SoundSourceConeEmitter"); len(cs) > 0 {
		cone = cs[0]
	}
	loud, ok := sdNum(t["Loudness"])
	if !ok || t["MaxInstanceCount"] == nil || len(t["MaxInstanceCount"].Int32) == 0 {
		return nil, false, fmt.Errorf("%s: template without Loudness / MaxInstanceCount", rel)
	}
	or := func(c *sdNode, d float64) float64 {
		if f, ok := sdNum(c); ok {
			return f
		}
		return d
	}
	info = om("template", "Sound/"+rel, "loudness", loud, "maxInstances", int(t["MaxInstanceCount"].Int32[0]),
		"minDistance", or(t["MasterMinDistance"], 0), "slope", or(t["MasterDistanceSlope"], 1))
	if cone != nil {
		f := sdFields(cone)
		if x, ok := sdNum(f["MinDistance"]); ok {
			info.set("coneMinDistance", x)
		}
		if x, ok := sdNum(f["DistanceSlope"]); ok {
			info.set("coneSlope", x)
		}
		if f["AttenuationType"] == nil || f["AttenuationType"].Text == nil {
			return nil, false, fmt.Errorf("%s: emitter without AttenuationType", rel)
		}
		info.set("attenuation", *f["AttenuationType"].Text)
	} else {
		info.set("coneMinDistance", nil)
		info.set("coneSlope", nil)
		info.set("attenuation", nil)
	}
	sk := t["SkipDuplicateSpawns"]
	if sk == nil {
		return nil, false, fmt.Errorf("%s: template without SkipDuplicateSpawns", rel)
	}
	skip = sk.BytesHex != nil && *sk.BytesHex == "01"
	info.set("skipDuplicates", skip)
	return info, skip, nil
}

func init() {
	registerAudioPack(audioPack{name: "c4", build: buildC4Audio, extra: []string{"common/PROVENANCE-c4-audio.md"}})
}

func buildC4Audio(a *audioCtx) ([]audioFile, error) {
	pins := parsePinText(c4PinText)
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("c4")
	var files []audioFile
	var listed []any
	var inputs []string
	byLower := map[string]string{}
	seen := map[string]bool{}
	total := 0
	var names []string
	for i, p := range pins {
		name := opusOf(baseOf(p.rel))
		if seen[name] {
			return nil, fmt.Errorf("duplicate basename %s", name)
		}
		seen[name] = true
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		listed = append(listed, om("name", name, "bytes", len(op), "sha256", sha256Hex(op)))
		inputs = append(inputs, fmt.Sprintf("| §%s§ | %d | §%s§ | %s |", p.rel, len(src[i].wav), sha256Hex(src[i].wav), name))
		byLower[strings.ToLower(name)] = name
		names = append(names, name)
		total += len(op)
	}
	fileOf := func(wave string) (string, error) {
		if n, ok := byLower[wave+".opus"]; ok {
			return n, nil
		}
		if n, ok := byLower[c4WaveRe.ReplaceAllString(wave, "")+"_wave.opus"]; ok {
			return n, nil
		}
		return "", fmt.Errorf("explosion wave %s is not a pinned file", wave)
	}
	one := func(rel, wave string) (*omap, error) {
		info, _, err := a.c4TemplateInfo(rel)
		if err != nil {
			return nil, err
		}
		f, err := fileOf(wave)
		if err != nil {
			return nil, err
		}
		info.set("layers", []any{om("file", f, "delay", 0)})
		return info, nil
	}
	sounds := om()
	for _, s := range [][3]string{
		{"throw", "Weapons/Handheld/C4/C4_Explosives_throw_1p", "c4_explosioves_throw_1p_wave"},
		{"deploy", "Weapons/Handheld/C4/C4_Detonator_deploy_1p", "c4_detonator_deploy_1p_wave"},
		{"fire", "Weapons/Handheld/C4/C4_Detonator_fire_1p", "c4_detonator_fire_1p_wave"},
		{"attach", "MAOISM/Special_Objects/C4/C4_Attach", "c4_attach_01_wave"},
	} {
		o, err := one(s[1], s[2])
		if err != nil {
			return nil, err
		}
		sounds.set(s[0], o)
	}
	explosion, err := a.gasLayers("Explosions/Close/Explosion_Big", fileOf)
	if err != nil {
		return nil, err
	}
	if _, skip, err := a.c4TemplateInfo("Explosions/Close/Explosion_Big"); err == nil {
		explosion.set("skipDuplicates", skip)
	} else {
		explosion.set("skipDuplicates", nil)
	}
	explosion.set("duplicateDistance", 10)
	explosion.set("duplicateFrames", 3)
	used := map[string]bool{}
	lv, _ := explosion.get("layers")
	for _, l := range lv.([]any) {
		w, _ := l.(*omap).get("waves")
		for _, x := range w.([]any) {
			f, _ := x.(*omap).get("file")
			used[f.(string)] = true
		}
	}
	bigRe := regexp.MustCompile(`(?i)^Explosion_Big_`)
	for _, n := range names {
		if bigRe.MatchString(n) && !used[n] {
			return nil, fmt.Errorf("%s is pinned but not referenced by the Explosion_Big layers", n)
		}
	}
	manifest := []byte(jsStringify(om("version", 1, "files", listed, "sounds", sounds, "explosion", explosion, "unverified", []any{
		"OutsideVolume -12 dB of the 1P cone emitters not applied", "C4_Attach second sampler (Vehicle_Part_Detach_02..08) not baked",
		"LFE / Urban Bang / Forest layers of Explosion_Big skipped", "trigger events not read from the game code"}), 1) + "\n")
	nAudio := len(files)
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# c4-audio provenance

Derived. `+audioProvRegen("c4")+` Presentation only.
Served at /map/c4-audio/ by the generic pack loader. `+strconv.Itoa(nAudio)+` files, `+strconv.Itoa(total)+` bytes (Opus in Ogg, `+audioEnc+`, bitexact, no metadata, source channels kept). Structure / values: templates + loudness, layer table of Explosion_Big, (unverified) list in the manifest.

| input (game path, read from the archives) | bytes | sha256 | output file |
|---|---|---|---|
`) + bt(strings.Join(inputs, "\n")) + "\n\nManifest: " + strconv.Itoa(len(manifest)) + " bytes, `" + sha256Hex(manifest) + "`.\n"
	files = append(files, audioFile{"common/PROVENANCE-c4-audio.md", []byte(prov)})
	return files, nil
}

package main

// The destruction pack (port of scripts/build-destruction-audio.js): <map>/destruction-audio/ (a MAP folder, not common/): the original
// building-collapse sounds and the wall-part destruction sounds as a manifest pack (served at /map/destruction-audio/ by the generic pack
// loader), plus manifest.json (template values read from the dbx) and PROVENANCE.md. Notes of the JS builder:
//   Decoded WAVs encoded to Opus (96k, stereo kept); none is looped, the rumble plays once from t = 0.
//   collapse: Sound/Explosions/Pre_Rendered_Destruction/Concrete_House_Destruction_Big (the Audio.SoundEntityData of FX_House_Collapse,
//             which House_06_8x8 / House_07_12x12 spawn) and GuardTower_Collapse (GuardTower_Destruction, which the GuardTower blueprint's
//             destroyed state names).
//   wall:     the SoundTemplates the destroyed-state effects of the Brick table entries name (<map>/destruction/parts.json
//             `effects[*].sounds`: Particle_Tails_2 concrete / plaster / wood / metal ... + Smoke_Dust).
//   rumble:   Sound/Explosions/Pre_Rendered_Destruction/Pre_Event_Big_House_Destruction_01 (13 s rumble from t = 0; the original names it
//             only in FX_House_Delay_Crumbling, a level-placed effect). USER DECISION 2026-11-13: the client plays it during the 5 s
//             collapse warning (our placement, provisional).
//   [C] template values (Loudness, MaxInstanceCount, first emitter, sampler Pitch / Amplitude / Delay ports, wave map) read from the dbx.
//   [P] the amplitude port "Prox Boost" of the collapse templates is a proximity parameter and is NOT applied; the building -> collapse key
//       table (BUILDINGS / MAP_AUDIO of the JS: only what the blueprints name; ind_factory has no collapse effect and takes `fallback`)
//       is ours, provisional. Oasis: House_06_8x8 / House_07_12x12 / House_08_18x10 name fx_house_collapse (-> 'house'); no GuardTower asset
//       collapses in Oasis's destruction pack, so 'tower' is not built there.
//   [U] loudness has no known linear mapping.
// --map <id>: the pack of the map of the run (bc2export audio --map arica|oasis), read from that map's archives and from
// <out>/<id>/destruction/parts.json (an earlier build step; read from the --out data root). For a map other than arica a template or WAV the
// archives lack is skipped and listed under `absent` in manifest.json, never replaced by Arica's.
// The sources are the waves the dbx chain names; none is pinned by size / sha256.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "destruction", dir: "<map>/destruction-audio", build: buildDestructionAudio})
}

type b2Collapse struct{ template, evidence string }

var b2CollapseKeys = map[string]b2Collapse{
	"house": {"Explosions/Pre_Rendered_Destruction/Concrete_House_Destruction_Big", "FX_House_Collapse (dbx/FX/Destruction/Generic/House/HouseCollapse) Audio.SoundEntityData; spawned by House_06_8x8 and House_07_12x12"},
	"tower": {"Explosions/Pre_Rendered_Destruction/GuardTower_Collapse", "Sound/Explosions/Pre_Rendered_Destruction/GuardTower_Destruction (EffectAsset -> SoundEntityData -> GuardTower_Collapse); named by the GuardTower blueprint destroyed state"},
}

type b2MapAudio struct {
	collapse  []string
	buildings [][2]string
	text      string
}

var b2MapAudioTable = map[string]b2MapAudio{
	"arica": {[]string{"house", "tower"}, [][2]string{
		{"objects/buildings/house_06_8x8/house_06_8x8_havok", "house"},
		{"objects/buildings/house_07_12x12/house_07_12x12_havok", "house"},
		{"objects/buildings/guardtower/guardtower_havok", "tower"}}, "house_06 / house_07 / guardtower"},
	"oasis": {[]string{"house"}, [][2]string{
		{"objects/buildings/house_06_8x8/house_06_8x8_havok", "house"},
		{"objects/buildings/house_07_12x12/house_07_12x12_havok", "house"},
		{"objects/buildings/house_08_18x10/house_08_18x10_havok", "house"}}, "house_06 / house_07 / house_08"},
}

const (
	b2RumbleTemplate = "Explosions/Pre_Rendered_Destruction/Pre_Event_Big_House_Destruction_01"
	b2RumbleEvidence = "FX_House_Delay_Crumbling (level-placed effect) names it; played by us during the collapse warning"
	b2Fallback       = "house"
)

type b2Wave struct{ dir, name string }

type b2Tpl struct {
	loudness, maxInst float64
	loudOK            bool
	emitter           *omap
	random            bool
	pitch, amp, delay *omap
	waves             []b2Wave
}

func b2Opt(o *omap, k string, c *sdNode) {
	if f, ok := sdNum(c); ok {
		o.set(k, f)
	}
}

// b2ReadTemplate is readTemplate(rel) of the JS builder.
func (a *audioCtx) b2ReadTemplate(rel string) (*b2Tpl, error) {
	_, doc, err := a.dbxFile("Sound/" + rel + ".dbx")
	if err != nil {
		return nil, err
	}
	v := newDbxView(doc)
	ts := v.ofType("Audio.SoundTemplate")
	if len(ts) == 0 {
		return nil, fmt.Errorf("dbx: %s is not a SoundTemplate", rel)
	}
	tf := sdFields(ts[0])
	samplers := v.ofType("Audio.SamplerNode")
	if len(samplers) != 1 {
		return nil, fmt.Errorf("dbx: %s has %d sampler nodes", rel, len(samplers))
	}
	grefs := sdRefList(sdFields(samplers[0])["Groups"])
	if len(grefs) != 1 {
		return nil, fmt.Errorf("dbx: %s has %d sampler groups", rel, len(grefs))
	}
	gn, err := v.get(grefs[0])
	if err != nil {
		return nil, err
	}
	g := sdFields(gn)
	port := func(name string) (*omap, error) {
		pn, err := v.get(sdRefOf(g[name]))
		if err != nil {
			return nil, err
		}
		pf := sdFields(pn)
		o := om()
		if wi := pf["WireIndex"]; !(wi != nil && len(wi.Int32) > 0 && wi.Int32[0] == -1) {
			o.set("wired", true)
		}
		b2Opt(o, "value", pf["UnconnectedValue"])
		return o, nil
	}
	t := &b2Tpl{}
	// emitter of the first source emitter
	srcN, err := v.get(sdRefOf(tf["SoundSource"]))
	if err != nil {
		return nil, err
	}
	er, err := sdChildRef(sdFields(srcN)["Emitters"], "Emitters")
	if err != nil {
		return nil, err
	}
	en, err := v.get(er)
	if err != nil {
		return nil, err
	}
	ef := sdFields(en)
	if ef["AttenuationType"] == nil || ef["AttenuationType"].Text == nil {
		return nil, fmt.Errorf("dbx: %s: emitter without AttenuationType", rel)
	}
	t.emitter = om("type", *ef["AttenuationType"].Text)
	b2Opt(t.emitter, "min", ef["MinDistance"])
	b2Opt(t.emitter, "slope", ef["DistanceSlope"])
	gain, ok := sdNum(ef["Gain"])
	if !ok {
		gain = 0
	}
	t.emitter.set("gainDb", gain)
	t.loudness, t.loudOK = sdNum(tf["Loudness"])
	if mi := tf["MaxInstanceCount"]; mi != nil && len(mi.Int32) > 0 {
		t.maxInst = float64(mi.Int32[0])
	}
	t.random = g["Random"] != nil && g["Random"].BytesHex != nil && *g["Random"].BytesHex == "01"
	for _, p := range []struct {
		name string
		dst  **omap
	}{{"Pitch", &t.pitch}, {"Amplitude", &t.amp}, {"Delay", &t.delay}} {
		if *p.dst, err = port(p.name); err != nil {
			return nil, err
		}
	}
	if g["WaveMap"] == nil {
		return nil, fmt.Errorf("dbx: %s: group without WaveMap", rel)
	}
	for _, wr := range sdRefList(g["WaveMap"]) {
		wn, err := v.get(wr)
		if err != nil {
			return nil, err
		}
		parts := strings.Split(sdRefOf(sdFields(wn)["Wave"]), "/") // sound/explosions/.../<name>/<guid>
		if len(parts) < 3 {
			return nil, fmt.Errorf("dbx: %s: bad wave ref", rel)
		}
		parts = parts[:len(parts)-1]
		t.waves = append(t.waves, b2Wave{strings.Join(parts[:len(parts)-1], "/"), parts[len(parts)-1]})
	}
	return t, nil
}

// b2Src is one source WAV of the pack, in first-seen order.
type b2Src struct {
	pin    apin
	name   string // output .opus name (the dbx wave name, lower case)
	source string // game path below sound/wav/ as the archive spells it
}

var b2WaveSuffix = regexp.MustCompile(`_wave$`)

func buildDestructionAudio(a *audioCtx) ([]audioFile, error) {
	mapID := a.mapID
	arica := mapID == "arica"
	cfg, ok := b2MapAudioTable[mapID]
	if !ok {
		keys := make([]string, 0, len(b2MapAudioTable))
		for k := range b2MapAudioTable {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return nil, fmt.Errorf("no destruction audio config for map %q (known: %s); see b2MapAudioTable", mapID, strings.Join(keys, ", "))
	}
	out := a.out
	if out == "" {
		return nil, fmt.Errorf("the --out data root is unknown (needed to read %s/destruction/parts.json)", mapID)
	}
	partsPath := filepath.Join(out, mapID, "destruction", "parts.json")
	var srcs []*b2Src
	seen := map[string]bool{}
	absent := struct{ templates, waves []any }{[]any{}, []any{}}
	// resolve: the decoded WAV of a wave asset (name.wav, else name-without-_wave + _waveData.wav), planned in the sound store
	resolve := func(w b2Wave) (string, error) {
		base := "Sound/" + strings.TrimPrefix(w.dir, "sound/") + "/"
		cands := []string{base + w.name + ".wav", base + b2WaveSuffix.ReplaceAllString(w.name, "") + "_waveData.wav"}
		if err := a.ensure(cands); err != nil {
			return "", err
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		for _, c := range cands {
			if t := a.tasks[strings.ToLower("sound/wav/"+c)]; t != nil {
				return c, nil
			}
		}
		return "", fmt.Errorf("wave %s/%s: no decoded WAV found", w.dir, w.name)
	}
	add := func(w b2Wave) (string, error) {
		rel, err := resolve(w)
		if err != nil {
			return "", err
		}
		oname := opusOf(baseOf(strings.ToLower(rel)))
		if !seen[oname] {
			seen[oname] = true
			a.mu.Lock()
			src := strings.TrimPrefix(a.tasks[strings.ToLower("sound/wav/"+rel)].wav, "sound/wav/")
			a.mu.Unlock()
			srcs = append(srcs, &b2Src{apin{rel: rel}, oname, src})
		}
		return oname, nil
	}
	tplOut := func(rel string) (*omap, error) {
		t, err := a.b2ReadTemplate(rel)
		if err != nil {
			if arica {
				return nil, err
			}
			absent.templates = append(absent.templates, rel)
			return nil, nil
		}
		var names []any
		for _, w := range t.waves {
			n, err := add(w)
			if err != nil {
				if arica {
					return nil, err
				}
				absent.waves = append(absent.waves, w.dir+"/"+w.name)
				continue
			}
			names = append(names, n)
		}
		if names == nil {
			names = []any{}
		}
		o := om()
		if t.loudOK {
			o.set("loudness", t.loudness)
		}
		o.set("maxInstances", t.maxInst)
		o.set("emitter", t.emitter)
		o.set("random", t.random)
		o.set("pitch", t.pitch)
		o.set("amplitude", t.amp)
		o.set("delay", t.delay)
		o.set("files", names)
		return o, nil
	}
	collapse := om()
	for _, key := range cfg.collapse {
		c := b2CollapseKeys[key]
		o, err := tplOut(c.template)
		if err != nil {
			return nil, err
		}
		if o != nil {
			o.set("template", "Sound/"+c.template)
			o.set("evidence", c.evidence)
			collapse.set(key, o)
		}
	}
	rumble, err := tplOut(b2RumbleTemplate)
	if err != nil {
		return nil, err
	}
	var rumbleV any
	if rumble != nil {
		rumble.set("template", "Sound/"+b2RumbleTemplate)
		rumble.set("evidence", b2RumbleEvidence)
		rumbleV = rumble
	}
	// wall sounds: every sound template named by an effect of the Brick table entries (parts.json), keyed by lower-case template name
	pb, err := os.ReadFile(partsPath)
	if err != nil {
		return nil, fmt.Errorf("source %s: %v", partsPath, err)
	}
	var parts struct {
		Entries []struct {
			Effects []string `json:"effects"`
		} `json:"entries"`
		Effects map[string]struct {
			Sounds []string `json:"sounds"`
		} `json:"effects"`
		Assets map[string]struct {
			Parts []struct {
				States []struct {
					Effects []string `json:"effects"`
				} `json:"states"`
			} `json:"parts"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(pb, &parts); err != nil {
		return nil, fmt.Errorf("%s: %v", partsPath, err)
	}
	used := map[string]bool{}
	for _, e := range parts.Entries {
		for _, n := range e.Effects {
			used[n] = true
		}
	}
	// part state effects too: window panes (effect_glassbreakwindow_01) and one-part doors / hatches are not in the Brick table entries
	for _, a := range parts.Assets {
		for _, p := range a.Parts {
			for _, st := range p.States {
				for _, n := range st.Effects {
					used[n] = true
				}
			}
		}
	}
	usedNames := make([]string, 0, len(used))
	for n := range used {
		usedNames = append(usedNames, n)
	}
	sort.Strings(usedNames)
	templates, effects := om(), om()
	explosionsRe := regexp.MustCompile(`(?i)^explosions/`)
	for _, name := range usedNames {
		fx, ok := parts.Effects[name]
		if !ok {
			continue
		}
		keys := []any{}
		for _, s := range fx.Sounds {
			i := strings.Index(s, "|")
			tname, dir := s, ""
			if i >= 0 {
				tname, dir = s[:i], s[i+1:]
				if j := strings.Index(dir, "|"); j >= 0 { // JS destructuring takes the first two fields
					dir = dir[:j]
				}
			}
			// wall tails + the window glass break (effect_glassbreakwindow_01 -> Glass_Window_Break); explosions and ambients are not wall sounds
			if !strings.HasPrefix(dir, "sound/explosions/particle_tails_2/") && dir != "sound/maoism/generic_materials/glass" {
				continue
			}
			key := strings.ToLower(tname)
			if !templates.has(key) {
				o, err := tplOut(explosionsRe.ReplaceAllString(strings.TrimPrefix(dir, "sound/")+"/"+tname, "Explosions/"))
				if err != nil {
					return nil, err
				}
				if o != nil {
					templates.set(key, o)
				}
			}
			if templates.has(key) {
				keys = append(keys, key)
			}
		}
		if len(keys) > 0 {
			effects.set(name, keys)
		}
	}
	// encode every source (parallel)
	pins := make([]apin, len(srcs))
	for i, s := range srcs {
		pins[i] = s.pin
	}
	prep, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := packDir(audioPack{name: "destruction"}, mapID)
	var files []audioFile
	var listed []any
	var rows []string
	total := 0
	for i, s := range srcs {
		op := prep[i].opus
		files = append(files, audioFile{dir + "/" + s.name, op})
		listed = append(listed, om("name", s.name, "bytes", len(op), "sha256", sha256Hex(op)))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", s.name, len(op), sha256Hex(op), s.source, len(prep[i].wav), "`"+prep[i].sha()+"`"))
		total += len(op)
	}
	buildings := om()
	for _, b := range cfg.buildings {
		buildings.set(b[0], b[1])
	}
	m := om("version", 1,
		"notes", "BD-SND: collapse + wall destruction sound templates read from the dbx (loudness has no known linear mapping; emitter min/slope as in the dbx; amplitude port \"Prox Boost\" of the collapse templates is a proximity parameter and NOT applied). Warning phase: `rumble` (Pre_Event_Big_House_Destruction_01, 13 s) is played by the client during the warning; the original places it with a level effect.",
		"collapse", collapse, "rumble", rumbleV, "buildings", buildings, "fallback", b2Fallback, "wall", om("effects", effects, "templates", templates))
	if !arica {
		m.set("absent", om("templates", absent.templates, "waves", absent.waves))
	}
	m.set("files", listed)
	manifest := []byte(jsStringify(m, 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	collapseNote := "the collapse ones are 48 kHz stereo"
	if arica {
		collapseNote = "the four collapse ones are 1.2-2.7 MB each, 48 kHz stereo"
	}
	prov := bt(`# data/`+mapID+`/destruction-audio provenance

Derived data. `+audioProvRegen("destruction")+` (run with --map `+mapID+`; reads `+mapID+`/destruction/parts.json of the data root.)
Sources: dbx/Sound/** SoundTemplates for the values and the decoded WAVs of sound/wav/Sound/** from the game archives (the table lists the game path below sound/wav/). Template list of the wall sounds: data/`+mapID+`/destruction/parts.json (effects named by the Brick table entries).
Why: building collapse sound (`+cfg.text+`) and the wall-part destroyed-state sounds (Particle_Tails_2 tails) so collapses and wall breaks are not silent; served at §/map/destruction-audio/<name>§.
Encoding: the decoded WAVs (`+collapseNote+`) -> Opus in Ogg (`+audioEnc+`, bitexact, no metadata; extension .opus); the table lists the Opus bytes / sha256 and the source WAV's bytes / sha256; the pack total is `+strconv.Itoa(total)+` bytes.
Also copied: Pre_Event_Big_House_Destruction_01 (13 s rumble; the original names it only in FX_House_Delay_Crumbling, a level-placed effect; the client plays it during the collapse warning).

| file | bytes | sha256 | source (below sound/wav) | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + bt(strings.Join(rows, "\n")) + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

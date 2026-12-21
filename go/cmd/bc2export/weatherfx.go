package main

// The weather effects of the Rust port (weather-effects task): the rain, sand,
// snow, ash, debris and leaf effects of other levels and the rain / thunder sounds, as assets Rust can spawn anywhere on Arica.
//   common/fx/weather-effects.json        the effects in the shape of common/fx/effects-level.json (fxrustRun.effectDoc with full = true,
//                                          levelfx.go; `load_pack` reads it). No placements: an effect placed in its own level is exported
//                                          as the effect asset. Extra keys per effect: level (the level whose emitter documents were read)
//                                          and atlas (the particle atlas the emitters' texture cells point into, below common/fx/).
//   common/fx/weather-atlas/<level>.dds    that level's particle atlas, a byte copy as common/fx/emittertexturealpha.dds (texDDS). The cells
//                                          stay the level's own: the atlases differ per level (MP_005 2048 x 2048, MP_006CQ 2048 x 1024).
//   common/fx/weather-sounds.json          the sound templates in the sound-graphs.json format (soundgraph.go), a second graph pack like
//   + common/fx/waves/*.opus               vehicle-sounds.json: the effects' sound components, the rain beds and the thunder.
//   common/fx/PROVENANCE-weatherfx.md
// Run after fxrust and levelfx: bc2export audio --map arica --out <rust data root> --only weatherfx. An effect key effects.json or
// effects-level.json already has, and a template sound-graphs.json already has, is left out (Arica ships it) and listed in the provenance.
// Each source level is opened with its own archive chain (newAudioCtx), as the mcom pack opens MP_004.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "weatherfx", dir: "common/fx", build: buildWeatherFx})
}

// wxSource is one level and what the pack takes from it. Prefixes are lower-case partition paths (below the archive root, no .dbx).
type wxSource struct {
	level   string   // level folder (loadMap name)
	effects []string // EffectAsset partitions
	sounds  []string // SoundTemplate partitions
	waves   []string // wave partitions (…_Wave): the SoundTemplates that name one of them
}

// wxSources: the levels and names of OpenBC2 docs/wip/weather-maps-survey.md 2-3, weather-sand-report.md 2 / 4 and
// weather-data-report.md 3.4 / 4.
var wxSources = []wxSource{
	{level: "sp_03",
		effects: []string{"fx/ambient/levelspecific/sp03/fx_amb_sp3_rain", "fx/ambient/levelspecific/sp03/fx_amb_sp3_waterdripping",
			"fx/ambient/levelspecific/sp03/fx_amb_sp03_blowingleafs", "fx/ambient/levelspecific/sp03/fx_amb_sp3_dustparticles"},
		sounds: []string{"sound/ambients/local_ambients/sp_03/sp03_ambient_riverrun_rain", "sound/ambients/local_ambients/sp_03/sp03_ambient_jungle_sniper_rain",
			"sound/ambients/local_ambients/sp_03/sp03_ambient_aguirre_yard_rain", "sound/ambients/local_ambients/sp_03/sp03_ambient_junglethunder",
			"sound/action_bubbles/rome/sp03/sniper_section/thunder", "sound/ambients/ambient_effects/thunder_rumble"},
		waves: []string{"sound/ambients/local_ambients/sp_03/sp03_ambient_jungle_rain_thunder", "sound/big_world/generic/big_world_generic_thunder/"}},
	{level: "sp_007", sounds: []string{"sound/ambients/local_ambients/sp_07/sp07_ambient_jungle_prisoncamp_rain"}},
	{level: "mp_005", effects: []string{"fx/ambient/levelspecific/mp05/fx_amb_mp05_sandmist", "fx/ambient/levelspecific/mp05/fx_amb_mp05_sandground",
		"fx/ambient/levelspecific/mp05/fx_amb_mp05_blowingleafs", "fx/ambient/levelspecific/mp05/fx_ambwar_mp05_desertimpact"}},
	{level: "mp_007", effects: []string{"fx/ambient/levelspecific/mp07/fx_amb_mp07_snow"}},
	{level: "mp_012gr", effects: []string{"fx/ambient/levelspecific/mp12/fx_amb_mp12_snowstorm", "fx/ambient/levelspecific/mp12/fx_amb_mp12_frostymist"}},
	{level: "mp_001", effects: []string{"fx/ambient/levelspecific/mp01/fx_amb_mp01_burningash", "fx/ambient/levelspecific/mp01/fx_amb_mp01_debris_flying",
		"fx/ambient/generic/trash/"}},
	{level: "mp_006cq", effects: []string{"fx/ambient/levelspecific/mp06/fx_amb_mp06_debris_flying"}},
	{level: "mp_002", effects: []string{"fx/ambient/generic/vegitation/fx_veg_fallingleafs"}},
	{level: "nam_mp_002cq", effects: []string{"fx/vietnam/ambient/global/fx_amb_bamboobush_fallingleaves"}},
	{level: "sp_005", effects: []string{"fx/ambient/generic/debris/fx_amb_flyingash"}},
	{level: "mp_009cq", effects: []string{"fx/ambient/levelspecific/mp09/fx_amb_mp09_debirs", "fx/ambient/levelspecific/mp09/fx_amb_mp09_fallingleaves"}},
	{level: "nam_mp_006cq", effects: []string{"fx/vietnam/ambient/nam_mp06/fx_amb_nam_mp06_flyingdebris"}},
	{level: "nam_mp_007cq", effects: []string{"fx/vietnam/ambient/nam_mp07/fx_amb_nam_mp07_flyingdebris", "fx/vietnam/ambient/global/fx_amb_jungletree_fallingleaves"}},
}

const wxEffectsNotes = "Weather effects of other levels (rain, sand, snow, ash, flying debris, leaves) as effect assets, in the shape of effects-level.json " +
	"(the same projection: entity, sounds, emitters with entity.fields, templateExtra, chains, child / base). No placements. Per effect: level = the level " +
	"whose emitter documents were read (levels/<level>/...), atlas = the particle atlas (below common/fx/) the emitters' textureInfo1 cells point into: " +
	"the level's own cells, not moved onto MP_006CQ's atlas. A child emitter row (childOf) takes the level and atlas of its parent."

const wxSoundsNotes = "Weather sound templates (the effects' sound components, rain beds, thunder) in the sound-graphs.json format (soundgraph.go), " +
	"read from each template's own level; waves in waves/ next to this file. sound_states is empty (sound-graphs.json carries them)."

// wxHome is what the Arica packs already carry: effect keys of effects.json / effects-level.json and template names of sound-graphs.json.
type wxHome struct {
	effects   map[string]string // key -> file
	templates map[string]bool
}

func wxReadHome(out string) (*wxHome, error) {
	h := &wxHome{effects: map[string]string{}, templates: map[string]bool{}}
	for _, name := range []string{"effects.json", "effects-level.json"} {
		path := filepath.Join(out, "common", "fx", name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("weatherfx needs the fxrust / levelfx packs in the data root: %w", err)
		}
		var pack struct {
			Effects map[string]json.RawMessage `json:"effects"`
		}
		if err := json.Unmarshal(data, &pack); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for k := range pack.Effects {
			h.effects[k] = name
		}
	}
	path := filepath.Join(out, "common", "fx", "sound-graphs.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("weatherfx needs the fxrust pack's sound-graphs.json in the data root: %w", err)
	}
	var graphs struct {
		Templates map[string]json.RawMessage `json:"templates"`
	}
	if err := json.Unmarshal(data, &graphs); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for k := range graphs.Templates {
		h.templates[k] = true
	}
	return h, nil
}

// wxPartitions are the partitions of the level's archive chain below one of the prefixes (case of the archive entry, sorted); wave
// partitions (…_wave) only when waves is true, else none of them.
func wxPartitions(ctx *audioCtx, prefixes []string, waves bool) []string {
	var out []string
	for key, rec := range ctx.sc.store.index {
		if !strings.HasSuffix(key, ".dbx") {
			continue
		}
		part := strings.TrimSuffix(key, ".dbx")
		if strings.HasSuffix(part, "_wave") != waves {
			continue
		}
		for _, p := range prefixes {
			if strings.HasPrefix(part, p) {
				out = append(out, strings.TrimSuffix(rec.e.Name, ".dbx"))
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// wxTemplatesOf are the SoundTemplate instances of a partition as refs (partition/guid) with their Name.
func wxTemplatesOf(d *b3Dbx, part string) [][2]string {
	p := d.load(part)
	if p == nil {
		return nil
	}
	var out [][2]string
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Audio.SoundTemplate" {
			continue
		}
		name, _ := in.f.get("Name").(string)
		out = append(out, [2]string{part + "/" + g, name})
	}
	return out
}

// wxRun is one source level of the pack.
type wxRun struct {
	src      wxSource
	r        *fxrustRun
	atlas    string           // atlas file below common/fx/ ("" = no effect of this level was exported)
	docs     map[string]*omap // effect key -> projection
	shipped  []string         // "key (file)" / "template (sound-graphs.json)" left out: Arica's packs carry them
	missing  []string         // what was asked and not written, with the reason
	wantRows []string         // names of the templates wanted (once each)
}

func buildWeatherFx(a *audioCtx) ([]audioFile, error) {
	home, err := wxReadHome(a.out)
	if err != nil {
		return nil, err
	}
	var runs []*wxRun
	allDocs := map[string]*omap{}
	levelOf := map[string]string{} // effect key -> level of the run that exported it
	for _, src := range wxSources {
		ctx, err := newAudioCtx(a.sc.game, src.level, a.out)
		if err != nil {
			// a level folder the install lacks (the Vietnam folders): a problem row, the other levels go on
			runs = append(runs, &wxRun{src: src, r: &fxrustRun{}, docs: map[string]*omap{},
				missing: []string{fmt.Sprintf("level %s not opened: %v", src.level, err)}})
			continue
		}
		r := &fxrustRun{a: ctx, d: newB3Dbx(ctx), effectParts: map[string]bool{}, effectKeys: map[string]string{}, full: true,
			children: map[string]fxChild{}, emLevel: strings.ToLower(ctx.sc.m.Level), waveWanted: map[string]string{}, waveUsedBy: map[string]string{}}
		run := &wxRun{src: src, r: r, docs: map[string]*omap{}}
		runs = append(runs, run)

		// effects
		parts := wxPartitions(ctx, src.effects, false)
		for _, p := range src.effects {
			found := false
			for _, part := range parts {
				if strings.HasPrefix(fxLower(part), p) {
					found = true
				}
			}
			if !found {
				run.missing = append(run.missing, fmt.Sprintf("effect %s*: no partition in the %s archives", p, src.level))
			}
		}
		for _, part := range parts {
			key := fxEffectKey(part)
			if file, ok := home.effects[key]; ok {
				run.shipped = append(run.shipped, key+" ("+file+")")
				continue
			}
			if old, ok := levelOf[key]; ok {
				run.shipped = append(run.shipped, key+" (exported from "+old+")")
				continue
			}
			doc, err := r.effectDoc(part)
			if err != nil {
				run.missing = append(run.missing, fmt.Sprintf("effect %s: %v", key, err))
				continue
			}
			skAny, _ := doc.get("skippedEmitters")
			for _, s := range skAny.([]any) {
				run.missing = append(run.missing, fmt.Sprintf("effect %s: emitter left out: %v", key, s))
			}
			emAny, _ := doc.get("emitters")
			if len(emAny.([]any)) == 0 {
				run.missing = append(run.missing, fmt.Sprintf("effect %s: no emitter", key))
				continue
			}
			run.docs[key] = doc
			levelOf[key] = src.level
		}
		r.addChildren(run.docs, map[string]string{})
		if len(run.docs) > 0 {
			run.atlas = "weather-atlas/" + run.r.emLevel + ".dds"
		}
		for _, key := range lfxKeys(wxKeySet(run.docs)) {
			doc := run.docs[key]
			doc.set("level", run.r.emLevel)
			doc.set("atlas", run.atlas)
			if _, dup := allDocs[key]; dup {
				run.shipped = append(run.shipped, key+" (child emitter exported from another level)")
				continue
			}
			allDocs[key] = doc
		}

		// sounds: the effects' sound components, the named templates, the templates of the named waves
		want := func(ref, name, effectPart, who string) {
			if home.templates[name] {
				run.shipped = append(run.shipped, name+" (sound-graphs.json)")
				return
			}
			r.graphWant(ref, effectPart, who)
			run.wantRows = addUnique(run.wantRows, name)
		}
		for _, key := range lfxKeys(wxKeySet(run.docs)) {
			part, _ := run.docs[key].get("name")
			partName, _ := part.(string)
			guid, _ := run.docs[key].get("assetGuid")
			guidText, _ := guid.(string)
			if partName == "" || guidText == "" {
				continue
			}
			for _, tm := range r.d.findTemplates(partName+"/"+strings.ToLower(guidText), partName) {
				in, _, _ := r.d.resolve(tm.ref, "")
				name := ""
				if in != nil {
					name, _ = in.f.get("Name").(string)
				}
				want(tm.ref, name, r.canon(partName), "weather effect "+key)
			}
		}
		named := wxPartitions(ctx, src.sounds, false)
		for _, p := range src.sounds {
			n := 0
			for _, part := range named {
				if strings.HasPrefix(fxLower(part), p) {
					for _, t := range wxTemplatesOf(r.d, part) {
						want(t[0], t[1], "", "weather template")
						n++
					}
				}
			}
			if n == 0 {
				run.missing = append(run.missing, fmt.Sprintf("template %s*: no SoundTemplate partition in the %s archives", p, src.level))
			}
		}
		if len(src.waves) > 0 {
			if err := run.waveOwners(want); err != nil {
				return nil, err
			}
		}
	}

	// effects file: limits and childOf as levelfx
	effects, meshDoc, nEmitters, err := lfxEffects(allDocs, map[string]map[string]bool{})
	if err != nil {
		return nil, err
	}
	var problems []any
	var files []audioFile
	var provRows []string
	addFile := func(name string, data []byte, source string) {
		files = append(files, audioFile{"common/fx/" + name, data})
		provRows = append(provRows, fmt.Sprintf("| %s | %d | %s | %s |", name, len(data), sha256Hex(data), source))
	}
	for _, run := range runs {
		for _, m := range run.missing {
			problems = append(problems, run.src.level+": "+m)
		}
	}
	if problems == nil {
		problems = []any{}
	}
	fxFile := append(pyDump(om("version", 1, "notes", wxEffectsNotes, "problems", problems, "meshes", meshDoc, "effects", effects), true), '\n')
	addFile("weather-effects.json", fxFile, "derived from the EffectAsset partitions and levels/<level>/ emitter documents listed below")
	for _, run := range runs {
		if run.atlas == "" {
			continue
		}
		path := "Levels/" + run.r.a.sc.m.Level + "/emittertexturealpha"
		atlas, err := run.r.a.texDDS(path)
		if err != nil {
			return nil, err
		}
		addFile(run.atlas, atlas, "textures/"+path+".dds")
	}

	// sounds: one graph per level run, merged by template name
	templates := om()
	var names []string
	byName := map[string]*omap{}
	waveSeen := map[string]bool{}
	for _, run := range runs {
		r := run.r
		if r.sg == nil {
			continue
		}
		if err := r.graphPass1(); err != nil {
			return nil, fmt.Errorf("weatherfx %s: %w", run.src.level, err)
		}
		waves, waveFiles, err := r.decodeWaves()
		if err != nil {
			return nil, fmt.Errorf("weatherfx %s: %w", run.src.level, err)
		}
		t, err := r.graphTemplates(waves)
		if err != nil {
			return nil, fmt.Errorf("weatherfx %s: %w", run.src.level, err)
		}
		for i, name := range t.keys {
			if _, dup := byName[name]; dup {
				continue
			}
			byName[name] = t.vals[i].(*omap)
			names = append(names, name)
		}
		for _, f := range waveFiles {
			if waveSeen[f.name] {
				continue
			}
			waveSeen[f.name] = true
			addFile(f.name, f.data, f.source)
		}
		for _, p := range r.problems {
			problems = append(problems, run.src.level+": "+p)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		templates.set(n, byName[n])
	}
	sndFile := append(pyDump(om("version", 1, "notes", wxSoundsNotes, "sound_states", om(), "templates", templates), true), '\n')
	addFile("weather-sounds.json", sndFile, "derived from the SoundTemplate partitions listed below")

	// provenance
	var levelRows []string
	nShipped := 0
	for _, run := range runs {
		keys := lfxKeys(wxKeySet(run.docs))
		nShipped += len(run.shipped)
		levelRows = append(levelRows, fmt.Sprintf("| %s | %s | %s | %s | %s |", run.src.level, wxCell(keys), wxCell(run.wantRows), wxCell(run.shipped), wxCell(run.missing)))
	}
	prov := bt(fmt.Sprintf(`# common/fx provenance (weather effects, weatherfx)

Generated by §bc2export audio --map arica --only weatherfx§ (bc2-exporter weatherfx.go; deterministic) from the game archives of each source level
(its own archive chain); needs the fxrust / levelfx packs in the data root (keys they carry are left out). Opus = %s.
weather-effects.json: %d effects, %d emitters, %d particle meshes named (not exported here). weather-sounds.json: %d templates. Left out (Arica ships them): %d.

| level | effects written | templates wanted | left out (shipped) | missing |
|---|---|---|---|---|
%s

Problems (also in weather-effects.json "problems"): %d.

| file | bytes | sha256 | source |
|---|---|---|---|
%s
`, audioEnc, len(effects.keys), nEmitters, len(meshDoc.keys), len(names), nShipped, strings.Join(levelRows, "\n"), len(problems), strings.Join(provRows, "\n")))
	files = append(files, audioFile{"common/fx/PROVENANCE-weatherfx.md", []byte(prov)})
	fmt.Printf("[weatherfx] effects %d (emitters %d, meshes %d) atlases %d templates %d waves %d shipped %d problems %d\n",
		len(effects.keys), nEmitters, len(meshDoc.keys), wxCountAtlases(runs), len(names), len(waveSeen), nShipped, len(problems))
	for _, p := range problems {
		fmt.Println("[weatherfx] PROBLEM", p)
	}
	return files, nil
}

// waveOwners wants the SoundTemplates that name one of the run's wave partitions: every non-wave sound/ partition of the chain whose dbx
// text holds the wave partition name. A wave no template names is a missing row.
func (run *wxRun) waveOwners(want func(ref, name, effectPart, who string)) error {
	ctx, d := run.r.a, run.r.d
	waves := wxPartitions(ctx, run.src.waves, true)
	if len(waves) == 0 {
		run.missing = append(run.missing, fmt.Sprintf("waves %v: no wave partition in the %s archives", run.src.waves, run.src.level))
		return nil
	}
	owners := wxPartitions(ctx, []string{"sound/"}, false)
	named := map[string]bool{}
	wanted := map[string]bool{}
	for _, part := range owners {
		js := d.partJSON(part)
		if js == nil {
			continue
		}
		text := strings.ToLower(string(js))
		hit := false
		for _, w := range waves {
			if strings.Contains(text, strings.ToLower(w)+"/") {
				named[w] = true
				hit = true
			}
		}
		if !hit {
			continue
		}
		for _, t := range wxTemplatesOf(d, part) {
			if !wanted[t[0]] {
				wanted[t[0]] = true
				want(t[0], t[1], "", "weather wave owner")
			}
		}
	}
	for _, w := range waves {
		if !named[w] {
			run.missing = append(run.missing, fmt.Sprintf("wave %s: no SoundTemplate of the %s archives names it", w, run.src.level))
		}
	}
	return nil
}

func wxKeySet(m map[string]*omap) map[string]bool {
	out := map[string]bool{}
	for k := range m {
		out[k] = true
	}
	return out
}

func wxCell(list []string) string {
	if len(list) == 0 {
		return "-"
	}
	return strings.ReplaceAll(strings.Join(list, "; "), "|", "/")
}

func wxCountAtlases(runs []*wxRun) int {
	n := 0
	for _, run := range runs {
		if run.atlas != "" {
			n++
		}
	}
	return n
}

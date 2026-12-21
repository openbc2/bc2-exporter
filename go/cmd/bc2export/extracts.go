package main

// The extract list: simple "take this original sound wave (or texture) and write it as <out>" rows, one JSON file instead of Go code per
// asset. extracts.json is embedded in the program; `bc2export extracts --extracts <file>` (and `player --extracts <file>`) reads another
// file instead, for development. Adding a row = one line of that file, no Go.
//
//	{"version": 1, "sets": [ {set}, ... ]}
//	set  {"name", "dir", "manifest", "rows": [row, ...]} + for wave sets "template_key" (needed when a row has "template"),
//	     for texture sets "level" (the level whose archives hold the textures) and optional "notes". Everything is written below
//	     <out> (the data root of set B): files at <out>/<dir>/<row out>, the set's manifest at <out>/<dir>/<manifest>.
//	row  {"kind": "wave", "src": <Sound/... wave name, or a prefix ending in "*" = every wave below it>, "out": <file below dir, .opus;
//	     a folder ending in "/" for a "*" src: each wave gets that folder + its flattened name>, "mix": "keep" | "stereo",
//	     "template": <sound template path: its loudness / emitter fields are copied into the manifest row under the set's template_key>}
//	row  {"kind": "texture", "src": <ITexture name: last path part, or the whole resource path>, "out": <file below dir, .dds>}
//
// A wave set's manifest is {version, files: [row per file, in list order]}; a texture set's is {version, notes, level, textures: {name:
// {file, format, width, mips, game_path}}}. mix "stereo" folds a 6-channel wave to 2 the way the original's mixer does (extractsStereo).
// A wave is Opus in Ogg (internal/opusenc defaults); a texture is a DDS written by itexture.ToDDS.

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bc2export/internal/glb"
	"bc2export/internal/itexture"
	"bc2export/internal/opusenc"
)

//go:embed extracts.json
var extractsDefault []byte

func init() { registerPort("extracts", runExtracts) }

const extractsDownmixRule = "L + 0.707*C + Ls; R + 0.707*C + Rs; drop LFE (the original mixer's 6 to 2 matrix)"

type extractRow struct {
	Kind     string `json:"kind"`
	Src      string `json:"src"`
	Out      string `json:"out"`
	Mix      string `json:"mix"`
	Template string `json:"template"`
}

type extractSet struct {
	Name        string       `json:"name"`
	Dir         string       `json:"dir"`
	Manifest    string       `json:"manifest"`
	TemplateKey string       `json:"template_key"`
	Level       string       `json:"level"`
	Notes       string       `json:"notes"`
	Rows        []extractRow `json:"rows"`
}

type extractList struct {
	Version int          `json:"version"`
	Sets    []extractSet `json:"sets"`
}

// parseExtracts reads and validates a list (no game data needed); every error names the set and the row.
func parseExtracts(data []byte) (*extractList, error) {
	var list extractList
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&list); err != nil {
		return nil, fmt.Errorf("extracts: bad list: %w", err)
	}
	if dec.More() {
		return nil, fmt.Errorf("extracts: bad list: text after the JSON value")
	}
	if list.Version != 1 {
		return nil, fmt.Errorf("extracts: list version %d, this program reads 1", list.Version)
	}
	if len(list.Sets) == 0 {
		return nil, fmt.Errorf("extracts: the list has no sets")
	}
	names := map[string]bool{}
	outs := map[string]string{} // lower-case path below the data root -> what writes it
	claim := func(path, who string) error {
		key := strings.ToLower(path)
		if prev := outs[key]; prev != "" {
			return fmt.Errorf("extracts: %s writes %s, which %s writes too", who, path, prev)
		}
		outs[key] = who
		return nil
	}
	for _, set := range list.Sets {
		if err := set.validate(names, claim); err != nil {
			return nil, err
		}
	}
	return &list, nil
}

func extractPathOK(p string) bool {
	return p != "" && !strings.ContainsAny(p, "\\:") && !strings.HasPrefix(p, "/") && !strings.Contains(p, "..") && !strings.Contains(p, "//")
}

func (set *extractSet) validate(names map[string]bool, claim func(path, who string) error) error {
	if set.Name == "" || names[set.Name] {
		return fmt.Errorf("extracts: set name %q is empty or listed twice", set.Name)
	}
	names[set.Name] = true
	where := "set " + set.Name
	if !extractPathOK(set.Dir) || !extractPathOK(set.Manifest) || strings.HasSuffix(set.Dir, "/") || strings.Contains(set.Manifest, "/") {
		return fmt.Errorf("extracts: %s: dir %q / manifest %q must be a relative folder and a file name", where, set.Dir, set.Manifest)
	}
	if len(set.Rows) == 0 {
		return fmt.Errorf("extracts: %s has no rows", where)
	}
	if err := claim(set.Dir+"/"+set.Manifest, where+" manifest"); err != nil {
		return err
	}
	kind := set.Rows[0].Kind
	for i, row := range set.Rows {
		who := fmt.Sprintf("%s row %d (src %q)", where, i+1, row.Src)
		if row.Kind != "wave" && row.Kind != "texture" {
			return fmt.Errorf("extracts: %s: unknown kind %q (wave or texture)", who, row.Kind)
		}
		if row.Kind != kind {
			return fmt.Errorf("extracts: %s: kind %q in a %q set (a set writes one manifest, one kind)", who, row.Kind, kind)
		}
		if row.Src == "" || !extractPathOK(row.Out) {
			return fmt.Errorf("extracts: %s: src and out are needed, out a relative path (%q)", who, row.Out)
		}
		wild := strings.HasSuffix(row.Src, "*")
		if wild && (row.Kind != "wave" || !strings.HasSuffix(row.Out, "/")) {
			return fmt.Errorf("extracts: %s: a src ending in * is for waves, with out a folder ending in /", who)
		}
		ext := map[string]string{"wave": ".opus", "texture": ".dds"}[row.Kind]
		if !wild && !strings.HasSuffix(row.Out, ext) {
			return fmt.Errorf("extracts: %s: out must end in %s", who, ext)
		}
		if row.Kind == "texture" && (row.Mix != "" || row.Template != "") {
			return fmt.Errorf("extracts: %s: mix and template are for waves", who)
		}
		if row.Mix != "" && row.Mix != "keep" && row.Mix != "stereo" {
			return fmt.Errorf("extracts: %s: unknown mix %q (keep or stereo)", who, row.Mix)
		}
		if row.Template != "" && (set.TemplateKey == "" || wild) {
			return fmt.Errorf("extracts: %s: a template needs the set's template_key and a single wave", who)
		}
		if !wild { // a folder row's files are checked when its waves are listed
			if err := claim(set.Dir+"/"+row.Out, who); err != nil {
				return err
			}
		}
	}
	if kind == "texture" && set.Level == "" {
		return fmt.Errorf("extracts: %s: a texture set needs its level", where)
	}
	if kind == "wave" && set.Level != "" {
		return fmt.Errorf("extracts: %s: level is for texture sets (waves are read from the --map level)", where)
	}
	return nil
}

func runExtracts(args []string) error {
	fs := flag.NewFlagSet("extracts", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	mapName := fs.String("map", "arica", "level whose sound archives hold the waves")
	out := fs.String("out", "", "data root of set B")
	file := fs.String("extracts", "", "development override: read this list instead of the embedded one")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("extracts: need --out <rust data root>")
	}
	data := extractsDefault
	if *file != "" {
		var err error
		if data, err = os.ReadFile(*file); err != nil {
			return fmt.Errorf("extracts: %w", err)
		}
	}
	list, err := parseExtracts(data)
	if err != nil {
		return err
	}
	var audio *audioCtx // opened when a wave set needs it
	for _, set := range list.Sets {
		start := time.Now()
		var n, total int
		if set.Rows[0].Kind == "wave" {
			if audio == nil {
				if audio, err = newAudioCtx(*game, *mapName, *out); err != nil {
					return err
				}
			}
			n, total, err = set.writeWaves(audio, *out)
		} else {
			n, total, err = set.writeTextures(*game, *out)
		}
		if err != nil {
			return fmt.Errorf("extracts: set %s: %w", set.Name, err)
		}
		fmt.Printf("[extracts] %-14s %3d files %9d bytes  %.1fs\n", set.Name, n, total, time.Since(start).Seconds())
	}
	return nil
}

// ---- waves

type extractWave struct {
	row  *extractRow
	wave string // canonical wave name from the archives
	rel  string // sound planner's WAV path below sound/wav/
	out  string // file below the set's dir
}

// extractWaveSources lists the waves of a set in list order (the waves of a "*" row sorted by name). Some waves have a Wave record in
// the common archives; others have only their SNS segments in the level's store (streaming_sounds): the Wave record is used when present,
// otherwise the sound planner joins the standalone segments.
func (set *extractSet) waveSources(store *sStore) ([]extractWave, error) {
	exact := map[string]bool{}
	var prefixes []string
	for _, row := range set.Rows {
		if strings.HasSuffix(row.Src, "*") {
			prefixes = append(prefixes, strings.ToLower(strings.TrimSuffix(row.Src, "*")))
		} else {
			exact[strings.ToLower(row.Src)] = true
		}
	}
	type source struct{ wave, rel string }
	found := map[string]source{}
	for _, rec := range store.winners {
		isWave := rec.e.Type == "Wave"
		var wave, rel string
		switch {
		case isWave:
			wave = safeRel(rec.e.Name[:len(rec.e.Name)-4])
			rel = wave + ".wav"
		case strings.HasSuffix(rec.key, ".res") && strings.Contains(rec.key, "_wavedatasns_"):
			stem := safeRel(rec.e.Name[:strings.LastIndex(rec.key, "_wavedatasns_")])
			wave, rel = stem+"_Wave", stem+"_waveData.wav"
		default:
			continue
		}
		key := strings.ToLower(wave)
		wanted := exact[key]
		for _, p := range prefixes {
			wanted = wanted || strings.HasPrefix(key, p)
		}
		if !wanted {
			continue
		}
		if _, ok := found[key]; !ok || isWave {
			found[key] = source{wave, rel}
		}
	}
	var list []extractWave
	taken := map[string]string{}
	add := func(row *extractRow, s source, out string) error {
		if prev := taken[strings.ToLower(out)]; prev != "" {
			return fmt.Errorf("row src %q: %s is written by %q too", row.Src, out, prev)
		}
		taken[strings.ToLower(out)] = row.Src
		list = append(list, extractWave{row, s.wave, s.rel, out})
		return nil
	}
	for i := range set.Rows {
		row := &set.Rows[i]
		if !strings.HasSuffix(row.Src, "*") {
			s, ok := found[strings.ToLower(row.Src)]
			if !ok {
				return nil, fmt.Errorf("row src %q: no such wave in the game archives", row.Src)
			}
			if err := add(row, s, row.Out); err != nil {
				return nil, err
			}
			continue
		}
		prefix := strings.ToLower(strings.TrimSuffix(row.Src, "*"))
		var keys []string
		for key := range found {
			if strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
			}
		}
		if len(keys) == 0 {
			return nil, fmt.Errorf("row src %q: no waves below it in the game archives", row.Src)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if err := add(row, found[key], row.Out+fxWaveFile(found[key].wave)); err != nil {
				return nil, err
			}
		}
	}
	return list, nil
}

// extractTemplateFields reads the WaveAsset of a wave and the SimpleSound-style template that plays it (loudness, emitter and
// duplicate-spawn fields), the object a row with "template" adds to its manifest row.
func extractTemplateFields(a *audioCtx, wave, template string) (*omap, error) {
	d := newB3Dbx(a)
	asset := d.load(wave)
	if asset == nil || len(asset.order) == 0 || asset.inst[asset.order[0]].typ != "Audio.WaveAsset" {
		return nil, fmt.Errorf("no WaveAsset in %s", wave)
	}
	f := asset.inst[asset.order[0]].f
	waveAsset := om("name", f.get("Name"), "source_file", f.get("SourceFile"), "classification", b3RefLower(f.get("Classification")),
		"length_seconds", b3Num(f.get("LengthInSeconds")), "streaming", fxBool(f.get("IsStreaming")),
		"on_demand", fxBool(f.get("IsOnDemand")), "seekable", fxBool(f.get("Seekable")),
		"normalize", fxBool(f.get("Normalize")), "remix_to_quad", fxBool(f.get("RemixToQuad")))

	g := b3NewGraph(d, template)
	var ref, bus string
	for _, id := range g.order {
		node := g.inst[id]
		switch node.typ {
		case "Audio.SoundTemplate":
			ref = template + "/" + id
			f = node.f
		case "Audio.OutputNode":
			bus, _ = node.f.get("ConnectTo").(string)
		}
	}
	if ref == "" || bus == "" {
		return nil, fmt.Errorf("missing template or output bus in %s", template)
	}
	an, err := d.analyzeTemplate(ref)
	if err != nil {
		return nil, err
	}
	samplers := make([]any, 0, len(an.samplers))
	for _, s := range an.samplers {
		samplers = append(samplers, om("pitch", s.pitch, "amplitude", s.amp, "delay", s.delay, "paths", s.paths))
	}
	return om("wave_asset", waveAsset, "template", an.name, "bus", bus, "loudness", an.loudness,
		"ai_loudness", b3Num(f.get("AILoudness")), "lfe_loudness", b3Num(f.get("LfeLoudness")),
		"dialog_loudness", b3Num(f.get("DialogLoudness")), "reverb_loudness", an.reverb,
		"max_instances", fxInt(f.get("MaxInstanceCount")), "master_pitch", an.masterPitch, "doppler", an.doppler,
		"master_min_distance", b3Num(f.get("MasterMinDistance")), "master_distance_slope", b3Num(f.get("MasterDistanceSlope")),
		"obstruction_radius", an.obstruction, "skip_duplicate_spawns", an.skipDup, "duplicate_distance", an.dupDist,
		"duplicate_frames", an.dupFrames, "samplers", samplers), nil
}

func extractWaveRow(file, gamePath string, info waveInfo, writtenChannels int, gain float64, template *omap, templateKey string) *omap {
	row := om("file", file, "game_path", gamePath, "source_channels", info.Channels, "channels", writtenChannels, "sample_rate", info.Rate,
		"seconds", pyRound(float64(info.Frames)/float64(info.Rate), 3))
	if info.Channels == 6 && writtenChannels == 2 {
		row.set("downmix_rule", extractsDownmixRule)
		row.set("downmix_gain", gain)
	}
	if template != nil {
		row.set(templateKey, template)
	}
	return row
}

// extractsStereo mixes a 6-channel wave to stereo the way the original's mixer does when it plays 6 channels on 2
// (its channel matrix [C, RE of the sound mixer]: d0 = L + 0.707 C + Ls, d1 = R + 0.707 C + Rs, LFE dropped; channel
// order L, C, R, Ls, Rs, LFE, which decodeEAL3 keeps), then applies one no-clip gain to the whole wave.
// The explicit float64 conversions round each product, so no platform fuses them (arm64 FMA) and every OS writes the same file.
func extractsStereo(pcm []int16) ([]int16, float64) {
	const mix = 0.707
	frames := len(pcm) / 6
	stereo := make([]float64, frames*2)
	gain := 1.0
	for i := 0; i < frames; i++ {
		s := pcm[i*6 : i*6+6]
		center := float64(mix * float64(s[1]))
		left := float64(float64(s[0]) + center)
		right := float64(float64(s[2]) + center)
		stereo[i*2] = float64(left + float64(s[3]))
		stereo[i*2+1] = float64(right + float64(s[4]))
	}
	for _, sample := range stereo {
		if sample > 32767 {
			gain = min(gain, 32767/sample)
		} else if sample < -32768 {
			gain = min(gain, -32768/sample)
		}
	}
	out := make([]int16, len(stereo))
	for i, sample := range stereo {
		out[i] = int16(math.Round(sample * gain))
	}
	return out, gain
}

// writeWaves decodes, mixes and encodes the waves of a set and writes them and the manifest; it returns the file count and bytes.
func (set *extractSet) writeWaves(a *audioCtx, out string) (int, int, error) {
	sources, err := set.waveSources(a.sc.store)
	if err != nil {
		return 0, 0, err
	}
	rels := make([]string, len(sources))
	for i, source := range sources {
		rels[i] = source.rel
	}
	if err := a.ensure(rels); err != nil {
		return 0, 0, err
	}
	var rows []any
	count, total := 0, 0
	for _, source := range sources {
		task := a.tasks[strings.ToLower("sound/wav/"+source.rel)]
		if task == nil {
			return 0, 0, fmt.Errorf("no task for %s", source.rel)
		}
		dec, err := a.sc.decodeSegs(task)
		if err != nil {
			return 0, 0, fmt.Errorf("%s: %w", task.gamePath, err)
		}
		info := waveInfo{Channels: dec.ch, Rate: dec.rate, Frames: len(dec.pcm) / dec.ch}
		samples, ch, gain := dec.pcm, dec.ch, 1.0
		switch {
		case ch == 1 || ch == 2:
		case ch == 6 && source.row.Mix == "stereo":
			samples, gain = extractsStereo(samples)
			ch = 2
		default:
			return 0, 0, fmt.Errorf("%s: unsupported channel count %d with mix %q", task.gamePath, ch, source.row.Mix)
		}
		encoded, err := opusenc.Encode(&opusenc.PCM{Rate: dec.rate, Channels: ch, Samples: samples}, opusenc.Options{})
		if err != nil {
			return 0, 0, fmt.Errorf("%s: %w", task.gamePath, err)
		}
		var template *omap
		if source.row.Template != "" {
			if template, err = extractTemplateFields(a, source.wave, source.row.Template); err != nil {
				return 0, 0, fmt.Errorf("%s: %w", source.row.Src, err)
			}
		}
		rows = append(rows, extractWaveRow(source.out, task.gamePath, info, ch, gain, template, set.TemplateKey))
		if err := writeFileMk(filepath.Join(out, filepath.FromSlash(set.Dir+"/"+source.out)), encoded); err != nil {
			return 0, 0, err
		}
		count++
		total += len(encoded)
	}
	manifest := []byte(jsStringify(om("version", 1, "files", rows), 1) + "\n")
	if err := writeFileMk(filepath.Join(out, filepath.FromSlash(set.Dir+"/"+set.Manifest)), manifest); err != nil {
		return 0, 0, err
	}
	return count + 1, total + len(manifest), nil
}

// ---- textures

func (set *extractSet) writeTextures(game, out string) (int, int, error) {
	c, err := newCtx(game, set.Level, out)
	if err != nil {
		return 0, 0, err
	}
	// ITexture entries by last path part (lower case) and by whole resource path; a name that is not unique is an error, never a pick
	byName := map[string][]*entryInfo{}
	for _, e := range c.st.ofType("ITexture") {
		stem := strings.TrimSuffix(strings.TrimSuffix(e.Name, ".res"), ".RES")
		byName[strings.ToLower(stem)] = append(byName[strings.ToLower(stem)], e)
		last := strings.ToLower(stem[strings.LastIndex(stem, "/")+1:])
		if last != strings.ToLower(stem) {
			byName[last] = append(byName[last], e)
		}
	}
	textures := glb.NewObj()
	total := 0
	for i, row := range set.Rows {
		found := byName[strings.ToLower(row.Src)]
		if len(found) != 1 {
			return 0, 0, fmt.Errorf("row %d (src %q): %d ITexture entries in the %s archives", i+1, row.Src, len(found), c.m.Name)
		}
		data, err := c.st.read(found[0].Name)
		if err != nil {
			return 0, 0, err
		}
		info, err := itexture.ReadHeader(data)
		if err != nil {
			return 0, 0, fmt.Errorf("row %d (src %q): %w", i+1, row.Src, err)
		}
		dds := itexture.ToDDS(data, info)
		if err := writeFileMk(filepath.Join(out, filepath.FromSlash(set.Dir+"/"+row.Out)), dds); err != nil {
			return 0, 0, err
		}
		total += len(dds)
		key := row.Src[strings.LastIndex(row.Src, "/")+1:]
		textures.Set(key, glb.NewObj("file", row.Out, "format", itexture.Formats[info.Format].Kind, "width", info.Width, "mips", info.Mips,
			"game_path", strings.TrimSuffix(found[0].Name, ".res")))
		fmt.Printf("[extracts] %s %s %d mips %d bytes\n", key, itexture.Formats[info.Format].Kind, info.Mips, len(dds))
	}
	meta := glb.NewObj("version", 1, "notes", set.Notes, "level", c.m.Name, "textures", textures)
	manifest := glb.Marshal(meta)
	if err := writeFileMk(filepath.Join(out, filepath.FromSlash(set.Dir+"/"+set.Manifest)), manifest); err != nil {
		return 0, 0, err
	}
	return len(set.Rows) + 1, total + len(manifest), nil
}

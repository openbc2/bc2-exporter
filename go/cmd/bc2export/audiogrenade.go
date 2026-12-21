package main

// The grenade pack (port of scripts/build-grenade-audio.js): data/common/grenade-audio/ (flat) + manifest.json + PROVENANCE.md.
// Hand grenade pin / throw / bounce one-shots, the gas explosion sound of the explosive props and the Explosion_Big far / distant waves
// (decoded WAVs of the game archives encoded to Opus 96k, all one-shots, none looped), served by the generic pack loader at /map/grenade-audio/.
// Notes of the JS builder:
//   [C] emitter values READ from the dbx Sound/Weapons/Handheld/US_hgr_M67/US_hgr_M67_pin_remove (loudness 94, max 4, slope 1), US_hgr_M67_Fire
//       (1P release: 94, max 16), US_hgr_m67_Fire_3p (94, max 4), MAOISM/Special_Objects/Hand_Grenade/Hand_Grenade_Scrape_Roll (hard: 92,
//       max 8), _Scrape_Roll_Soft (soft: 90, max 8), _Metal (90, max 8), _Wood (92, max 8); min distance 0 means the default 1 [P]
//       (written into the manifest as constants, like the JS builder).
//   [P] which wave sits behind the Metal / Wood templates is NOT read: bullet-impact metal hollow and melee wood waves are PROVISIONAL
//       stand-ins (G0 report).
//   [C] explosionGas (PROP-FX): the gas explosion sound of the explosive props; the effects name it themselves (their Audio.SoundEntityData):
//       FX_GasExplosion_M and _L_Silo -> Sound/Explosions/Close/Explosion_Gas_Small, FX_GasExplosion_L -> Explosion_Gas_01. Same graph
//       topology as Explosion_Small: samplers Distant / Far Off / Close behind two crossfaders (close/distant, distant/far off) with the first
//       emitter, a distance delay ramp; the LFE and Urban Bang Layer samplers are skipped. Values READ from the dbx (loudness, max instances,
//       emitter min / slope / gain, ramps, sampler Amplitude / Pitch and per-wave BasePitch) by (a *audioCtx).gasLayers (audioc4.go).
//   [P] the wiring (which sampler sits on which crossfader side) is copied from Small; wave gain is 1.
//   [U] the LFE explosion waves (sub-bass channel) are skipped.
//
// NOT REBUILT HERE: the small explosion (manifest `explosion`: the layer table of sounds.json explosions.small, template
// Sound/Explosions/Close/Explosion_Small, loudness 114, max_instances 16, layers far / close(Far files) / close(Close files), with its
// wave gains and durations) and its 27 Opus files (the B rows of b2GrenadePinText: Explosion_Small_{Distant 1-12, Far 01-06, Close 1-9},
// named Explosions__<dir>__<name>.opus, byte copies). Both are read from the world-sounds pack (`bc2export audio --only world-sounds`,
// audioworld.go, itself built from the game archives): <world>/sounds.json + <world>/sounds/<name>.opus, where <world> is --world,
// default <out>/<map>/world. So world-sounds runs first (player: audio-go needs world-sounds). Nothing is compared with a pin.
// Everything else is rebuilt from the archives.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "grenade", build: buildGrenadeAudio})
}

type b2GPin struct {
	root, rel string
	name      string
}

func b2GrenadePins() []b2GPin {
	var out []b2GPin
	for _, l := range strings.Split(strings.TrimSpace(b2GrenadePinText), "\n") {
		f := strings.Fields(l)
		out = append(out, b2GPin{f[0], f[1], opusOf(baseOf(f[1]))})
	}
	return out
}

func buildGrenadeAudio(a *audioCtx) ([]audioFile, error) {
	pins := b2GrenadePins()
	if a.world == "" {
		return nil, fmt.Errorf("the world folder is unknown (--world, default <out>/<map>/world: sounds.json + sounds/ written by `bc2export audio --only world-sounds`; needed for the small explosion, see the header of audiogrenade.go)")
	}
	var eIdx []int
	var apins []apin
	for i, p := range pins {
		if p.root == "E" {
			eIdx = append(eIdx, i)
			apins = append(apins, apin{rel: "Sound/" + p.rel})
		}
	}
	src, err := a.prepare(apins)
	if err != nil {
		return nil, err
	}
	srcOf := map[int]*srcWav{}
	for k, i := range eIdx {
		srcOf[i] = src[k]
	}
	dir := audioDir("grenade")
	var files []audioFile
	var listed []any
	var rows []string
	seen := map[string]bool{}
	byLower := map[string]string{}
	total := 0
	for i, p := range pins {
		if seen[p.name] {
			return nil, fmt.Errorf("duplicate basename %s", p.name)
		}
		seen[p.name] = true
		var enc []byte
		var source, srcSha string
		var srcBytes int
		if p.root == "E" {
			enc = srcOf[i].opus
			source = "EXP/sound/wav/Sound/" + p.rel
			srcBytes, srcSha = srcOf[i].srcBytes(), srcOf[i].srcSha()
		} else {
			b, err := os.ReadFile(filepath.Join(a.world, "sounds", filepath.FromSlash(p.rel)))
			if err != nil {
				return nil, fmt.Errorf("source B:%s: %v (the small explosion is read from the world-sounds pack in %s: run `bc2export audio --only world-sounds` first, see the header of audiogrenade.go)", p.rel, err, a.world)
			}
			// an opus file of the world-sounds pack, carried as it is: the row records what was read
			srcBytes, srcSha = len(b), sha256Hex(b)
			enc = b
			source = "BW/sounds/" + p.rel
		}
		shaCell := "`" + srcSha + "`"
		files = append(files, audioFile{dir + "/" + p.name, enc})
		listed = append(listed, om("name", p.name, "bytes", len(enc), "sha256", sha256Hex(enc), "sourceBytes", srcBytes, "sourceSha256", srcSha, "source", source))
		if p.root == "E" {
			source = "Sound/" + p.rel
		}
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", p.name, len(enc), sha256Hex(enc), source, srcBytes, shaCell))
		byLower[strings.ToLower(p.name)] = p.name
		total += len(enc)
	}
	names := func(re string) []any {
		r := regexp.MustCompile(re)
		out := []any{}
		for _, p := range pins {
			if r.MatchString(p.name) {
				out = append(out, p.name)
			}
		}
		return out
	}
	em := func(loudness, maxInst int) *omap {
		return om("loudness", loudness, "minDistance", 1, "slope", 1, "maxInstances", maxInst)
	}
	hg := func(k string) []any { return names("^Hand_Grenade_Impact_" + k + "_") }
	// the small explosion block: layersOf() of the JS builder over sounds.json explosions.small
	sj, err := os.ReadFile(filepath.Join(a.world, "sounds.json"))
	if err != nil {
		return nil, err
	}
	explosion, err := b2ExplosionLayers(sj)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", filepath.Join(a.world, "sounds.json"), err)
	}
	for _, l := range explosion.vals[explosion.idx["layers"]].([]any) {
		for _, w := range l.(*omap).vals[l.(*omap).idx["waves"]].([]any) {
			if f := w.(*omap).vals[w.(*omap).idx["file"]].(string); !seen[f] {
				return nil, fmt.Errorf("explosion wave %s is not a pinned file", f)
			}
		}
	}
	fileOf := func(wave string) (string, error) {
		if n, ok := byLower[wave+".opus"]; ok {
			return n, nil
		}
		if n, ok := byLower[c4WaveRe.ReplaceAllString(wave, "")+"_wave.opus"]; ok {
			return n, nil
		}
		return "", fmt.Errorf("gas explosion wave %s is not a pinned file", wave)
	}
	gas := om()
	for _, g := range [][2]string{{"small", "Explosions/Close/Explosion_Gas_Small"}, {"big", "Explosions/Close/Explosion_Gas_01"}} {
		o, err := a.gasLayers(g[1], fileOf)
		if err != nil {
			return nil, err
		}
		gas.set(g[0], o)
	}
	manifest := jsStringify(om("version", 1,
		"pin", om("files", names("_1P_FireStart_"), "emitter", em(94, 4)),
		"throw", om("local", names("_1P_FireRelease_"), "remote", names("_3P_FireRelease_"), "emitterLocal", em(94, 16), "emitterRemote", em(94, 4)),
		"bounce", om("hard", hg("Hard"), "soft", hg("Soft"), "metal", names("^Bullet_Impact_Metal_Hollow_"), "wood", names("^Melee_impact_wood_"),
			"emitters", om("hard", em(92, 8), "soft", em(90, 8), "metal", em(90, 8), "wood", em(92, 8))),
		"explosion", explosion, "explosionGas", gas, "files", listed), 1)
	mb := []byte(manifest + "\n")
	files = append(files, audioFile{dir + "/manifest.json", mb})
	prov := bt(`# data/common/grenade-audio provenance

Derived data. `+audioProvRegen("grenade")+` Served as a pack at §/map/grenade-audio/<name>§.
Why: original hand grenade pin / throw / bounce sounds, the small detonation sound, the gas explosion sound of the explosive props.
Sources: the decoded WAVs of sound/wav/Sound of the game archives (EXP rows: the bytes + sha256 of the decoded WAV are listed as measured in this run, nothing is compared with a pin; encoded to Opus in Ogg: `+audioEnc+`, bitexact, no metadata, source channels kept; extension .opus), plus the manifest §explosionGas.{small,big}§ layer tables read from the dbx (Explosion_Gas_Small / Explosion_Gas_01; see gasLayers in audioc4.go) and the 20 Explosion_Big_Far / Explosion_Big_Distant waves they use.
Not rebuilt here (BW rows): the 27 small-explosion Opus files (byte copies; a row lists the bytes + sha256 of the file read) and the manifest §explosion§ layer table (sounds.json explosions.small, sha256 of the sounds.json used: `+sha256Hex(sj)+`) are read from the world-sounds pack (§bc2export audio --only world-sounds§: <data root>/<map>/world, or --world); see the header of exporter source file audiogrenade.go.
Skipped: the two LFE explosion waves (sub-bass channel).
Total `+strconv.Itoa(len(listed))+` files, `+strconv.Itoa(total)+` bytes (excluding manifest.json and this file).

| file | bytes | sha256 | source (EXP rows: game path below sound/wav; BW rows: sounds/ of the world-sounds pack) | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + bt(strings.Join(rows, "\n")) + "\n\nManifest: " + strconv.Itoa(len(mb)) + " bytes, `" + sha256Hex(mb) + "`.\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

// b2ExplosionLayers is layersOf() of the former JS builder: the small explosion block of sounds.json (LFE layer skipped).
func b2ExplosionLayers(sj []byte) (*omap, error) {
	var doc struct {
		Explosions struct {
			Small *struct {
				Loudness     float64 `json:"loudness"`
				MaxInstances float64 `json:"max_instances"`
				Layers       []struct {
					Role      string       `json:"role"`
					Amp       float64      `json:"amp"`
					DelayRamp any          `json:"delay_ramp"`
					Paths     []b2ExpPath `json:"paths"`
					Waves     []struct {
						File     string   `json:"file"`
						Gain     float64  `json:"gain"`
						Dur      float64  `json:"dur"`
						LoopMode string   `json:"loop_mode"`
						Loop     any      `json:"loop"`
						Offset   any      `json:"offset"`
					} `json:"waves"`
				} `json:"layers"`
			} `json:"small"`
		} `json:"explosions"`
	}
	if err := json.Unmarshal(sj, &doc); err != nil {
		return nil, err
	}
	small := doc.Explosions.Small
	if small == nil || small.Layers == nil {
		return nil, fmt.Errorf("no explosions.small")
	}
	layers := []any{}
	for _, l := range small.Layers {
		if l.Role == "lfe" {
			continue
		}
		var path *b2ExpPath
		for i := range l.Paths {
			if e := l.Paths[i].Emitter; e != nil && e.Type != "Lfe" {
				path = &l.Paths[i]
				break
			}
		}
		if path == nil {
			return nil, fmt.Errorf("explosion layer %s has no usable path", l.Role)
		}
		factors := []any{}
		for _, f := range path.Factors {
			side := 0
			if f.Side != 0 {
				side = 1
			}
			factors = append(factors, om("ramp", f.Ramp, "side", side))
		}
		waves := []any{}
		for _, w := range l.Waves {
			// the wave entries of world/sounds.json already carry the shared loop fields (waveLoopFields); copied as they are
			wo := om("file", w.File, "gain", w.Gain, "dur", w.Dur, "loop_mode", w.LoopMode, "loop", w.Loop)
			if wo.vals[4] == "" {
				wo.set("loop_mode", "LtNone")
			}
			if w.Offset != nil {
				wo.set("offset", w.Offset)
			}
			waves = append(waves, wo)
		}
		layers = append(layers, om("role", l.Role, "amp", l.Amp, "delayRamp", l.DelayRamp, "factors", factors,
			"min", path.Emitter.Min, "slope", path.Emitter.Slope, "gainDb", path.Emitter.GainDb, "waves", waves))
	}
	return om("loudness", small.Loudness, "maxInstances", int(small.MaxInstances), "layers", layers), nil
}

type b2ExpPath struct {
	Factors []struct {
		Ramp any     `json:"ramp"`
		Side float64 `json:"side"`
	} `json:"factors"`
	Emitter *struct {
		Type   string  `json:"type"`
		Min    float64 `json:"min"`
		Slope  float64 `json:"slope"`
		GainDb float64 `json:"gain_db"`
	} `json:"emitter"`
}

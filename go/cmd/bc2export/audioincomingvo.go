package main

// The incoming-vo pack (port of scripts/build-incoming-vo-audio.js): data/common/incoming-vo/ (manifest.json, PROVENANCE.md, *.opus, flat).
// The "Grenade!" shouts of the original (VO event ETIncomingGrenade, 3 variants per voice) for the kits Assault, Demolition (= our
// Engineer), Support (= our Medic), Recon, sides US and RU. Decoded WAVs of the archives (US lives under Sound/VO/EN/MP/<Kit>, RU under
// Sound/VO/Common/MP/RU/<Kit>), the path list b1IncomingPinText (EALayer3, float decode: nothing is compared with a pin and no source hash is recorded). Opus 96k. Served by the generic pack loader at /map/incoming-vo/.
//   [C] emitter (re:S2606, VO_Scream): cone 360, DistanceSlope 0.4; group pause 8.367 s, Chance 100.
//   [P] loudness / min distance are ours (not read for the VO emitter).
// Manifest: { version: 1, voices: { US|RU: { assault|demolition|support|recon: [file x3] } }, pauseS, emitter, files: [{ name, bytes,
// sha256, source, sourceBytes, sourceSha256 }] }.

import (
	"fmt"
	"strings"

	"bc2export/internal/opusenc"
)

func init() { registerAudioPack(audioPack{name: "incoming-vo", dir: "common/incoming-vo", build: buildIncomingVoAudio}) }

func buildIncomingVoAudio(a *audioCtx) ([]audioFile, error) {
	// b1IncomingPinText: the source list (rel below Sound/VO/). The sources are EALayer3 (float decode, go-mp3: not
	// byte-comparable between machines / decoders), so the manifest rows get sourceBytes 0 / sourceSha256 "" like every
	// EALayer3 source (srcWav.srcBytes / srcSha).
	var pins []apin
	for _, l := range strings.Split(strings.TrimSpace(b1IncomingPinText), "\n") {
		pins = append(pins, apin{rel: "Sound/VO/" + strings.Fields(l)[0]})
	}
	l3 := pins
	src, err := b1Prepare(a, l3, func(int) opusenc.Options { return opusenc.Options{} }, false)
	if err != nil {
		return nil, err
	}
	dir := audioDir("incoming-vo")
	var files []audioFile
	var listed []any
	var rows []string
	names := make([]string, len(pins))
	seen := map[string]bool{}
	total := 0
	for i, p := range pins {
		name := opusOf(baseOf(p.rel))
		if seen[name] {
			return nil, fmt.Errorf("duplicate basename %s", name)
		}
		seen[name] = true
		names[i] = name
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		source := "sound/wav/" + p.rel
		srcBytes, srcSha := src[i].srcBytes(), src[i].srcSha()
		listed = append(listed, om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "source", source, "sourceBytes", srcBytes, "sourceSha256", srcSha))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", name, len(op), sha256Hex(op), source, srcBytes, srcSha))
		total += len(op)
	}
	voices := om()
	for _, side := range []string{"US", "RU"} {
		so := om()
		for _, k := range [][2]string{{"assault", "Assault"}, {"demolition", "Demolition"}, {"support", "Support"}, {"recon", "Recon"}} {
			var fs []any
			for _, n := range names {
				if strings.HasPrefix(n, "VOMP_"+side+k[1]+"_") {
					fs = append(fs, n)
				}
			}
			so.set(k[0], fs)
		}
		voices.set(side, so)
	}
	manifest := []byte(jsStringify(om("version", 1, "voices", voices, "pauseS", 8.367,
		"emitter", om("loudness", 100, "minDistance", 1, "slope", 0.4, "maxInstances", 3), "files", listed), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# data/common/incoming-vo provenance

Derived (deterministic, no timestamps) data. `+audioProvRegen("incoming-vo")+`
Sources (read from the game archives, decoded as the sound step does; the table paths name that decoded layout): EALayer3 WAVs (float decode) named in exporter source file audiopins_b1.go (a path list; nothing is compared with a pin); the source bytes / sha256 columns are 0 / empty (a float decode may differ by one LSB between machines, so no source hash is recorded). Encoded to Opus in Ogg (`+audioEnc+`, extension .opus).
Why: the "Grenade!" shout of a threatened soldier (VO event ETIncomingGrenade), voices US / RU x assault / demolition / support / recon x 3 variants; served as a pack at §/map/incoming-vo/<name>§.
Emitter: cone 360, DistanceSlope 0.4 ; loudness / min distance are ours (inferred) (not read for the VO emitter); group pause 8.367 s, Chance 100 .
Total `+fmt.Sprint(len(pins))+` files, `+fmt.Sprint(total)+` bytes (excluding manifest.json and this file).

| file | bytes | sha256 | source | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

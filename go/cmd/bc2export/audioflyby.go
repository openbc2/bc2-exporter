package main

// The bullet-flyby pack (port of scripts/build-bullet-flyby-audio.js): data/common/bullet-flyby/ (manifest.json, PROVENANCE.md, *.opus).
// Original bullet fly-by sounds, decoded WAVs of Sound/MAOISM/Bullet_FlyBys/, Opus 96k, one-shots, none looped: Bullet_Fly_By_Crack_01..25
// (the supersonic crack set, mono 16-bit) and Bullet_Flyby_01..25 (the whiz set, mono 16-bit) of the default template Bullet_Fly_By
// (assault / LMG / SMG bullets). Every source is verified against the bytes + sha256 pinned in b1FlybyPinText (computed 2026-11-16;
// EA-XAS, integer decode); a mismatch fails the build. Served by the generic pack loader at /map/bullet-flyby/.
//   [C] template values (docs/reports/suppression-research.md): default template Loudness 97, pitch Random 0.95-1.20, 3D emitter.
//   [U] which set plays at what distance (client/fly/fly-nearmiss.js).
// Manifest: { version: 1, crack: [name], whiz: [name], files: [{ name, bytes, sha256, source, sourceBytes, sourceSha256 }] }.

import (
	"fmt"
	"strings"

	"bc2export/internal/opusenc"
)

func init() { registerAudioPack(audioPack{name: "bullet-flyby", dir: "common/bullet-flyby", build: buildBulletFlybyAudio}) }

func buildBulletFlybyAudio(a *audioCtx) ([]audioFile, error) {
	pins := b1Pins(b1FlybyPinText, "MAOISM/Bullet_FlyBys/")
	src, err := b1Prepare(a, pins, func(int) opusenc.Options { return opusenc.Options{} }, false)
	if err != nil {
		return nil, err
	}
	dir := audioDir("bullet-flyby")
	var files []audioFile
	var listed []any
	var rows []string
	var crack, whiz []string
	for i, p := range pins {
		name := opusOf(baseOf(p.rel))
		op := src[i].opus
		files = append(files, audioFile{dir + "/" + name, op})
		source := "EXP/sound/wav/" + p.rel
		listed = append(listed, om("name", name, "bytes", len(op), "sha256", sha256Hex(op), "source", source, "sourceBytes", src[i].srcBytes(), "sourceSha256", src[i].srcSha()))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s | %d | %s |", name, len(op), sha256Hex(op), source, src[i].srcBytes(), src[i].srcSha()))
		switch {
		case strings.HasPrefix(name, "Bullet_Fly_By_Crack_"):
			crack = append(crack, name)
		case strings.HasPrefix(name, "Bullet_Flyby_"):
			whiz = append(whiz, name)
		}
	}
	manifest := []byte(jsStringify(om("version", 1, "crack", crack, "whiz", whiz, "files", listed), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(`# data/common/bullet-flyby provenance

Derived (deterministic, no timestamps) data (bullet fly-by sounds for the FPV near-miss cue). `+audioProvRegen("bullet-flyby")+`
Sources (read from the game archives, decoded as the sound step does; "EXP/sound/wav/" in the table names that decoded layout): the WAVs (mono 16-bit PCM, 44.1 / 48 kHz) named in exporter source file audiopins_b1.go (a path list; nothing is compared with a pin), encoded to Opus in Ogg (`+audioEnc+`, extension .opus). The table lists the Opus file's bytes / sha256 and the source WAV's bytes / sha256.
Only the default-template sets are packed (Bullet_Fly_By_Crack 25, Bullet_Flyby 25); sniper / 30 mm / distant sets are not. The original sound template is a 3D emitter with
random pitch 0.95-1.20 ; which set plays at which miss distance, panning and gain are ours (unverified) (client/fly/fly-nearmiss.js). Served as a pack at §/map/bullet-flyby/<name>§.

| file | bytes | sha256 | source | source bytes | source sha256 |
|---|---|---|---|---|---|
`) + strings.Join(rows, "\n") + "\n"
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

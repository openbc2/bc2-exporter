package main

// The fx pack (port of scripts/build-fx-data.js): data/common/fx/ = the original bullet-impact particle data and sounds.
//   emittertexturealpha.dds   the atlas of the level, byte copy of the texture (itexture -> DDS as the textures step writes it)
//   7 wood destruction + 16 bullet impact sounds, decoded WAV -> Opus (96k)
//   impacts.json              the 7 impact effects: per emitter the dbx values (the E2 projection, b2Emitter of audiolauncher.go)
//   manifest.json             name, bytes, sha256, source path of every file
//   PROVENANCE.md
// Everything is read from the game archives. The other 11 JS builders imported helpers of build-fx-data.js; their ports use
// b2Emitter / b2Project of audiolauncher.go. data/common/fx/emittertexturenormals_rgba.dds is written by explosion-fx, not here.

import (
	"fmt"
	"strings"

	"bc2export/internal/itexture"
)

func init() {
	registerAudioPack(audioPack{name: "fx", dir: "common/fx", build: buildFxData})
}

// texDDS is the DDS file of the texture "<path>.res" (path below the archive root, e.g. Levels/MP_006CQ/emittertexturealpha), as the
// textures step writes it.
func (a *audioCtx) texDDS(path string) ([]byte, error) {
	rec := a.sc.store.index[strings.ToLower(path)+".res"]
	if rec == nil {
		return nil, fmt.Errorf("source textures/%s.dds: missing", path)
	}
	data, err := rec.read()
	if err != nil {
		return nil, fmt.Errorf("source textures/%s.dds: %v", path, err)
	}
	info, err := itexture.ReadHeader(data)
	if err != nil {
		return nil, fmt.Errorf("source textures/%s.dds: %v", path, err)
	}
	blob := itexture.ToDDS(data, info)
	if len(blob) != itexture.ExpectedDDSSize(info) {
		return nil, fmt.Errorf("source textures/%s.dds: DDS size %d, expected %d", path, len(blob), itexture.ExpectedDDSSize(info))
	}
	return blob, nil
}

type fxEffect struct{ key, file, name, guid string }

var fxEffects = []fxEffect{
	{"concrete", "FX/Impacts/Concrete/FX_Impact_Concrete_XS", "FX/Impacts/Concrete/FX_Impact_Concrete_XS", "0A7955E5-F4F5-4BD2-9EBD-6B0B1147F688"},
	{"metal", "FX/Impacts/Metal/FX_Impact_Metal_Thick_S", "FX/Impacts/Metal/FX_Impact_Metal_Thick_S", "727C55BA-7D8C-4809-A862-A1384AB06017"},
	{"wood", "FX/Impacts/Wood/FX_Impact_Wood_XS", "FX/Impacts/Wood/FX_Impact_Wood_XS", "B03A6AC5-2D04-40E5-9332-2B24BC8E6B81"},
	{"sand", "FX/Impacts/Sand/FX_Impact_Sand_XS", "FX/Impacts/Sand/FX_Impact_Sand_XS", "7DE24F82-E3DE-4233-9A54-B31C7BAD632C"},
	{"dirt", "FX/Impacts/Dirt/FX_Impact_Dirt_XS", "FX/Impacts/Dirt/FX_Impact_Dirt_XS", "17F4EDD1-0729-431B-A12B-0CF3ED31AD9A"},
	{"character", "FX/Impacts/Character/FX_Impact_Character_S", "FX/Impacts/Character/FX_Impact_Character_S", "38199F03-046A-40F0-B330-56C6D897D2C4"},
	{"characterDeath", "FX/Impacts/Character/FX_Impact_Character_Death_01", "FX/Impacts/Character/FX_Impact_Character_Death_01", "A0B9A7F8-E9B1-4785-BB13-CD0DA5EBB2F8"},
}

func fxSounds() []apin {
	const wood = "Sound/Explosions/Particle_Tails_2/Wood/"
	const imp = "Sound/MAOISM/Bullet_Impacts/"
	pad := func(n int) string { return fmt.Sprintf("%02d", n) }
	var out []apin
	for n := 1; n <= 3; n++ {
		out = append(out, fxPin(wood+"Wood_Fence_Particle_Tail_"+pad(n)+"_Wave.wav"))
	}
	for n := 1; n <= 4; n++ {
		out = append(out, fxPin(wood+"Wood_Particle_Tail_S_"+pad(n)+"_Wave.wav"))
	}
	for _, stem := range []string{"Bullet_Impact_Concrete", "Bullet_Impact_Metal_Hollow", "Bullet_Impact_Wood", "Bullet_impact_dirt"} {
		for n := 1; n <= 4; n++ {
			out = append(out, fxPin(imp+stem+"_"+pad(n)+"_Wave.wav"))
		}
	}
	return out
}

// buildFxImpacts is buildImpacts() of build-fx-data.js.
func (a *audioCtx) buildFxImpacts() (*omap, error) {
	effects := om()
	for _, fx := range fxEffects {
		file := "dbx/" + fx.file + ".dbx.json"
		_, doc, err := a.dbxFile(fx.file + ".dbx")
		if err != nil {
			return nil, err
		}
		by := newDbxView(doc)
		asset := by.by[strings.ToLower(fx.guid)]
		if asset == nil || sdText(sdFields(asset)["Name"]) != fx.name {
			return nil, fmt.Errorf("dbx: %s is not %s (%s)", file, fx.name, fx.guid)
		}
		root := by.by[strings.ToLower(sdRefOf(sdFields(asset)["Object"]))]
		if root == nil {
			return nil, fmt.Errorf("dbx: %s: no root entity", file)
		}
		var entities []*sdNode
		for _, r := range sdRefList(sdFields(root)["Components"]) {
			e := by.by[strings.ToLower(r)]
			if e == nil || e.Attrs["type"] != "Emitter.EmitterEntityData" {
				return nil, fmt.Errorf("dbx: %s has a component that is not an EmitterEntityData", file)
			}
			entities = append(entities, e)
		}
		mic := sdFields(root)["MaxInstanceCount"]
		if mic == nil || len(mic.Int32) == 0 {
			return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", file)
		}
		emitters := []any{}
		for _, e := range entities {
			em, err := a.b2Emitter(e)
			if err != nil {
				return nil, err
			}
			emitters = append(emitters, em)
		}
		effects.set(fx.key, om("name", fx.name, "assetGuid", fx.guid, "source", file, "maxInstanceCount", int(mic.Int32[0]), "emitters", emitters))
	}
	return om("version", 1,
		"notes", "Values copied from the original dbx (units as in the data). processors.<Name> = scalar fields of that processor; evaluators = its Pre chain (Random min/max and Polynomial c[a,b,c,d]/scale/clamp multiply the base value; PolynomialColorInterp is the colour curve). parameter = EmitterParameterN as in the data (meaning unknown). Blend mode / shader are NOT in the data.",
		"effects", effects), nil
}

func buildFxData(a *audioCtx) ([]audioFile, error) {
	pins := fxSounds()
	src, err := a.prepare(pins)
	if err != nil {
		return nil, err
	}
	dir := audioDir("fx")
	type row struct {
		name, source string
		data         []byte
		srcBytes     int
		srcSha       string
	}
	var rows []row
	atlas, err := a.texDDS("Levels/MP_006CQ/emittertexturealpha")
	if err != nil {
		return nil, err
	}
	rows = append(rows, row{name: "emittertexturealpha.dds", source: "textures/Levels/MP_006CQ/emittertexturealpha.dds", data: atlas})
	for i, p := range pins {
		rows = append(rows, row{name: opusOf(baseOf(p.rel)), source: "sound/wav/" + p.rel, data: src[i].opus, srcBytes: len(src[i].wav), srcSha: src[i].sha()})
	}
	imp, err := a.buildFxImpacts()
	if err != nil {
		return nil, err
	}
	impacts := []byte(jsStringify(imp, 1) + "\n")
	rows = append(rows, row{name: "impacts.json", source: "derived from dbx/FX/Impacts/*/FX_Impact_*_XS|S|Character_*.dbx.json + dbx/levels/mp_006cq/fx/impacts/*/*.dbx.json", data: impacts})

	listed := []any{}
	var files []audioFile
	total := 0
	var lines []string
	for _, r := range rows {
		files = append(files, audioFile{dir + "/" + r.name, r.data})
		o := om("name", r.name, "bytes", len(r.data), "sha256", sha256Hex(r.data), "source", r.source)
		sb, ss := "", ""
		if r.srcBytes != 0 {
			o.set("sourceBytes", r.srcBytes)
			o.set("sourceSha256", r.srcSha)
			sb, ss = fmt.Sprint(r.srcBytes), r.srcSha
		}
		listed = append(listed, o)
		total += len(r.data)
		lines = append(lines, fmt.Sprintf("| %s | %d | %s | %s | %s | %s |", r.name, len(r.data), sha256Hex(r.data), r.source, sb, ss))
	}
	sounds := om("source", "dbx Sound/MAOISM/Bullet_Impacts/Bullet_Impact_*, Sound/Explosions/Particle_Tails_2/Wood/*",
		"impact", om("maxInstances", 30, "loudness", 100, "minDistance", 5, "slope", 2),
		"woodBreak", om("fence", om("loudness", 97, "maxInstances", 8, "minDistance", 5, "slope", 2), "small", om("loudness", 88, "maxInstances", 8, "minDistance", 5, "slope", 2)))
	manifest := []byte(jsStringify(om("version", 1, "sounds", sounds, "files", listed), 1) + "\n")
	files = append(files, audioFile{dir + "/manifest.json", manifest})
	prov := bt(fmt.Sprintf(`# data/common/fx provenance

Generated by §bc2export audio --only fx§ (bc2-exporter; deterministic, no timestamps). Output is derived data.
Sources: the game archives (textures/Levels/MP_006CQ, sound/wav/..., dbx/FX/Impacts, dbx/levels/mp_006cq/fx). The atlas is a byte copy; the sounds are the decoded WAVs encoded to Opus in Ogg (%s; extension .opus; source bytes / sha256 in the last two columns), plus §impacts.json§ (a projection of the dbx emitter definitions to plain values; the dbx is not modified).
Why: original bullet-impact particles (atlas + emitter parameters) and sounds, and the wood destruction sound; served read-only by the gateway on §/map/fx/<name>§ (listed in §manifest.json§).
Total %d files, %d bytes (excluding manifest.json and this file).

| file | bytes | sha256 | source (game path) | source bytes | source sha256 |
|---|---|---|---|---|---|
%s
`, audioEnc, len(listed), total, strings.Join(lines, "\n")))
	files = append(files, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

func fxPin(rel string) apin { return apin{rel: rel} }

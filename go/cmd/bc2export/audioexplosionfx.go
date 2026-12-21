package main

// The explosion-fx pack (port of scripts/build-explosion-fx.js): data/common/explosion-fx/{effects.json, destruction-effects.json,
// manifest.json, PROVENANCE.md} + common/fx/emittertexturenormals_rgba.dds (the particle normal atlas decoded from DXT5 to RGBA8).
// The original emitter definitions of the explosion surface effects, the smoke launcher cloud, the destroyed-state effects of the
// breakable walls and the gas-explosion effects of the explosive props (the last three from the OASIS archives, like the JS builder),
// projected like common/fx/impacts.json. Read from the game archives.

import (
	"encoding/binary"
	"fmt"
	"regexp"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "explosion-fx", dir: "common/explosion-fx", build: buildExplosionFx, extra: []string{"common/fx/emittertexturenormals_rgba.dds"}})
}

var exEffects = [][3]string{
	{"generic_m", "FX/Impacts/Generic/FX_Impact_Generic_M", ""},
	{"dirt_m", "FX/Impacts/Dirt/FX_Impact_Dirt_M", ""},
	{"sand_m", "FX/Impacts/Sand/FX_Impact_Sand_M", ""},
	{"smoke", "FX/Weapons/Misc/SmokeGrenade_HandGun/FX_SmokeGrenade_HandGun", ""},
	// the tank / IFV smoke launcher grenade's cloud: DetonationEffect of Objects/Vehicles/Common/smoke_launcher_Firing (ExplosionEntityData 8C757F82)
	{"smoke_l", "FX/Weapons/Misc/SmokeGrenade_L/FX_SmokeGrenade_L", ""},
	{"grenade_trail", "FX/Weapons/Trails/FX_Trail_GrenadeRocket", ""},
	{"smoke_trail", "FX/Weapons/Misc/SmokeGrenade_L/FX_SmokeGrenade_L_Trail", ""},
	{"detonation_l", "FX/Explostions/Detonations/Generic/FX_Detonation_L", ""},
}

var exDestruction = [][2]string{
	{"effect_brick_m_01", "effects/destruction/generic/object/debris/construction/effect_brick_m_01"},
	{"effect_bricks_red_01", "effects/destruction/generic/house/debris/effect_bricks_red_01"},
	{"effect_concreteblock_m_01", "effects/destruction/generic/object/debris/construction/effect_concreteblock_m_01"},
	{"effect_destruction_object_l_01", "effects/destruction/generic/object/effect_destruction_object_l_01"},
	{"effect_destruction_object_m_01", "effects/destruction/generic/object/effect_destruction_object_m_01"},
	{"effect_destructionsmoke_heavy_01", "effects/destruction/generic/house/smoke/effect_destructionsmoke_heavy_01"},
	{"effect_destructionsmoke_light_01", "effects/destruction/generic/house/smoke/effect_destructionsmoke_light_01"},
	{"effect_mec_brickblocks_gray", "effects/destruction/generic/house/debris/effect_mec_brickblocks_gray"},
	{"effect_metalbars_m_01", "effects/destruction/generic/object/debris/metal/effect_metalbars_m_01"},
	{"effect_metalplates_grey_01", "effects/destruction/generic/house/debris/effect_metalplates_grey_01"},
	{"effect_metalplates_m_01", "effects/destruction/generic/object/debris/metal/effect_metalplates_m_01"},
	{"effect_metalrods_m_01", "effects/destruction/generic/object/debris/metal/effect_metalrods_m_01"},
	{"effect_metalshards_m_01", "effects/destruction/generic/object/debris/metal/effect_metalshards_m_01"},
	{"effect_stoneblock_01", "fx/destruction/specific/objects/castleruins/effect_stoneblock_01"},
	{"effect_vehiclepartdestruction_l_01", "effects/destruction/generic/vehicles/effect_vehiclepartdestruction_l_01"},
	{"effect_vehiclepartdestruction_m_01", "effects/destruction/generic/vehicles/effect_vehiclepartdestruction_m_01"},
	{"effect_watertower_t01v01_br_tankdestruction_01", "effects/destruction/specific/street_objects/watertower_t01v01_br/effect_watertower_t01v01_br_tankdestruction_01"},
	{"effect_woodbeams_brown_01", "effects/destruction/generic/house/debris/effect_woodbeams_brown_01"},
	{"effect_woodboards_brown_01", "effects/destruction/generic/house/debris/effect_woodboards_brown_01"},
	{"effect_woodenbeam_brown_01", "effects/destruction/generic/object/debris/wood/effect_woodenbeam_brown_01"},
	{"effect_woodenboard_grey_01", "effects/destruction/generic/object/debris/wood/effect_woodenboard_grey_01"},
	{"effect_woodensplinter_brown_01", "effects/destruction/generic/object/debris/wood/effect_woodensplinter_brown_01"},
	{"effect_woodensplinter_grey_01", "effects/destruction/generic/house/debris/wood/effect_woodensplinter_grey_01"},
	{"fx_desctruction_guardtower_metalsheets", "fx/destruction/specific/objects/guardtower/fx_desctruction_guardtower_metalsheets"},
	{"fx_destruction_concreteblocks", "fx/destruction/specific/objects/guard_hut/fx_destruction_concreteblocks"},
	{"fx_destruction_destructionsmoke_heavy", "fx/destruction/specific/objects/guard_hut/fx_destruction_destructionsmoke_heavy"},
	{"fx_destruction_destructionsmoke_light", "fx/destruction/specific/objects/guard_hut/fx_destruction_destructionsmoke_light"},
	{"fx_destruction_metalplates", "fx/destruction/specific/objects/guard_hut/fx_destruction_metalplates"},
	{"fx_destruction_microdest_concrete", "fx/destruction/generic/objects/microdestruction/concrete/fx_destruction_microdest_concrete"},
}

var exProps = [][2]string{
	{"fx_gasexplosion_m", "fx/explostions/gasexplosions/fx_gasexplosion_m"},
	{"fx_gasexplosion_l", "fx/explostions/gasexplosions/fx_gasexplosion_l"},
	{"fx_gasexplosion_l_silo", "fx/explostions/gasexplosions/fx_gasexplosion_l_silo"},
}

var exLacks = regexp.MustCompile(`^dbx: .*?(lacks)`)

// emitterIn is emitterOf(entity, by, false, {root, levelDir}) of build-fx-data.js, reading the dbx of the given context's map.
func (a *audioCtx) emitterIn(levelDir string, entity *sdNode) (*omap, error) {
	f := sdFields(entity)
	m := b2EmRef.FindStringSubmatch(sdRefOf(f["Emitter"]))
	if m == nil {
		return nil, fmt.Errorf("dbx: bad emitter ref %s", sdRefOf(f["Emitter"]))
	}
	file := "dbx/levels/" + levelDir + "/" + m[1] + ".dbx.json"
	_, doc, err := a.dbxFile("levels/" + levelDir + "/" + m[1] + ".dbx")
	if err != nil {
		return nil, err
	}
	inst := newDbxView(doc)
	if n := inst.by[m[2]]; n == nil || n.Attrs["type"] != "Emitter.EmitterDocument" {
		return nil, fmt.Errorf("dbx: %s has no EmitterDocument %s", file, m[2])
	}
	tpls := inst.ofType("Emitter.EmitterTemplateData")
	if len(tpls) == 0 {
		return nil, fmt.Errorf("dbx: %s has no EmitterTemplateData", file)
	}
	template := tpls[0]
	processors := om()
	for _, n := range inst.all {
		pt := sdFields(n)["ProcessorType"]
		if pt == nil || pt.Text == nil || *pt.Text == "" {
			continue
		}
		entry := b2Project(n, nil)
		ev, err := b2Evaluators(n, inst)
		if err != nil {
			return nil, err
		}
		if len(ev) > 0 {
			entry.set("evaluators", ev)
		}
		if en := sdFields(n)["Enable"]; en != nil && en.BytesHex != nil && *en.BytesHex == "00" {
			entry.set("enable", false)
		}
		processors.set(strings.TrimPrefix(*pt.Text, "Pt"), entry)
	}
	et := sdFields(template)["EmittableType"]
	need := []string{"UpdateAge", "SpawnRate", "SpawnSpeed", "SpawnSize", "UpdateTextureCoords", "UpdateColor", "UpdateTransparency"}
	if et != nil && et.Text != nil && *et.Text == "ParticleMesh" {
		need = need[:4]
	}
	for _, k := range need {
		if !processors.has(k) {
			return nil, fmt.Errorf("dbx: %s lacks processor Pt%s", file, k)
		}
	}
	sp, ok := sdNum(f["SpawnProbability"])
	if !ok || f["MaxInstanceCount"] == nil || len(f["MaxInstanceCount"].Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no SpawnProbability / MaxInstanceCount", file)
	}
	parts := strings.Split(m[1], "/")
	return om("name", parts[len(parts)-1], "spawnProbability", sp, "maxInstanceCount", int(f["MaxInstanceCount"].Int32[0]),
		"source", om("file", file, "emitterGuid", strings.ToUpper(m[2]), "entityGuid", entity.Attrs["guid"]),
		"template", b2Project(template, b2TemplateOnly), "processors", processors), nil
}

// exEffect is destructionEffect(dbx, root, src) of the JS builder (lenient: emitters it cannot project are listed).
func (a *audioCtx) exEffect(dbx, levelDir string) (*omap, error) {
	file := "dbx/" + dbx + ".dbx.json"
	_, doc, err := a.dbxFile(dbx + ".dbx")
	if err != nil {
		return nil, err
	}
	by := newDbxView(doc)
	assets := by.ofType("Entity.EffectAsset")
	if len(assets) == 0 || !strings.EqualFold(sdText(sdFields(assets[0])["Name"]), dbx) {
		return nil, fmt.Errorf("dbx: %s is not %s", file, dbx)
	}
	asset := assets[0]
	root := by.by[strings.ToLower(sdRefOf(sdFields(asset)["Object"]))]
	if root == nil {
		return nil, fmt.Errorf("dbx: %s: no root entity", file)
	}
	skippedComps, skippedEm, emitters := []any{}, []any{}, []any{}
	var ents []*sdNode
	for _, r := range sdRefList(sdFields(root)["Components"]) {
		e := by.by[strings.ToLower(r)]
		switch {
		case e == nil:
			skippedComps = append(skippedComps, nil)
		case e.Attrs["type"] == "Emitter.EmitterEntityData":
			ents = append(ents, e)
		default:
			skippedComps = append(skippedComps, e.Attrs["type"])
		}
	}
	mic := sdFields(root)["MaxInstanceCount"]
	if mic == nil || len(mic.Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", file)
	}
	for _, e := range ents {
		em, err := a.emitterIn(levelDir, e)
		if err != nil {
			parts := strings.Split(sdRefOf(sdFields(e)["Emitter"]), "/")
			skippedEm = append(skippedEm, parts[len(parts)-2]+": "+exLacks.ReplaceAllString(err.Error(), "$1"))
			continue
		}
		tpl, _ := em.get("template")
		if et, _ := tpl.(*omap).get("emittableType"); et == "ParticleMesh" {
			nm, _ := em.get("name")
			skippedEm = append(skippedEm, nm.(string))
			continue
		}
		emitters = append(emitters, em)
	}
	return om("name", sdText(sdFields(asset)["Name"]), "source", file, "maxInstanceCount", int(mic.Int32[0]), "skippedComponents", skippedComps, "skippedEmitters", skippedEm, "emitters", emitters), nil
}

// rgbaDds is an uncompressed A8B8G8R8 DDS (byte order R, G, B, A), base level only.
func rgbaDds(w, h int, rgba []byte) []byte {
	hd := make([]byte, 128)
	put := func(o int, v uint32) { binary.LittleEndian.PutUint32(hd[o:], v) }
	put(0, 0x20534444)
	put(4, 124)
	put(8, 0x1|0x2|0x4|0x1000|0x8)
	put(12, uint32(h))
	put(16, uint32(w))
	put(20, uint32(w*4))
	put(76, 32)
	put(80, 0x41)
	put(88, 32)
	put(92, 0xff)
	put(96, 0xff00)
	put(100, 0xff0000)
	put(104, 0xff000000)
	put(108, 0x1000)
	return append(hd, rgba...)
}

func buildExplosionFx(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	levelDir := strings.ToLower(a.sc.m.Level)
	// effects.json
	effects := om()
	for _, fx := range exEffects {
		file := "dbx/" + fx[1] + ".dbx.json"
		_, doc, err := a.dbxFile(fx[1] + ".dbx")
		if err != nil {
			return nil, err
		}
		by := newDbxView(doc)
		assets := by.ofType("Entity.EffectAsset")
		if len(assets) == 0 || sdText(sdFields(assets[0])["Name"]) != fx[1] {
			return nil, fmt.Errorf("dbx: %s is not %s", file, fx[1])
		}
		root := by.must(rkRef(sdFields(assets[0])["Object"]))
		skippedComps := []any{}
		var ents []*sdNode
		for _, r := range sdRefList(sdFields(root)["Components"]) {
			e := by.by[strings.ToLower(r)]
			switch {
			case e == nil:
				skippedComps = append(skippedComps, nil)
			case e.Attrs["type"] == "Emitter.EmitterEntityData":
				ents = append(ents, e)
			default:
				skippedComps = append(skippedComps, e.Attrs["type"])
			}
		}
		if len(ents) == 0 {
			return nil, fmt.Errorf("dbx: %s has no emitter", file)
		}
		ems := []any{}
		for _, e := range ents {
			em, err := a.emitterIn(levelDir, e)
			if err != nil {
				return nil, err
			}
			src, _ := em.get("source")
			sf, _ := src.(*omap).get("file")
			part := strings.TrimSuffix(strings.TrimPrefix(sf.(string), "dbx/"), ".json")
			_, edoc, err := a.dbxFile(part)
			if err != nil {
				return nil, err
			}
			tf := sdFields(newDbxView(edoc).first("Emitter.EmitterTemplateData"))
			extra := om()
			for _, k := range []string{"VertexPixelLightingBlendFactor", "GlobalLocalNormalBlendFactor", "ParticleCullingFactor", "ActAsPointLight"} {
				c := tf[k]
				if c == nil {
					continue
				}
				var v any
				if c.Float32 != nil {
					v = c.Float32[0]
				} else {
					v = c.BytesHex == nil || *c.BytesHex != "00"
				}
				extra.set(strings.ToLower(k[:1])+k[1:], v)
			}
			em.set("templateExtra", extra)
			ems = append(ems, em)
		}
		effects.set(fx[0], om("name", fx[1], "source", file, "maxInstanceCount", rkInt(sdFields(root)["MaxInstanceCount"]), "skippedComponents", skippedComps, "emitters", ems))
	}
	body := []byte(jsStringify(om("version", 1, "notes", "Same format as data/common/fx/impacts.json (values copied from the original dbx). Smoke launcher cloud + the M-size explosion surface effects", "effects", effects), 1) + "\n")

	// destruction-effects.json
	deff := om()
	for _, d := range exDestruction {
		fx, err := a.exEffect(d[1], levelDir)
		if err != nil {
			return nil, err
		}
		if em, _ := fx.get("emitters"); len(em.([]any)) > 0 {
			deff.set("dest_"+d[0], fx)
		}
	}
	oa, err := newAudioCtx(a.sc.game, "oasis", a.out)
	if err != nil {
		return nil, err
	}
	for _, p := range exProps {
		fx, err := oa.exEffect(p[1], strings.ToLower(oa.sc.m.Level))
		if err != nil {
			return nil, err
		}
		if em, _ := fx.get("emitters"); len(em.([]any)) == 0 {
			return nil, fmt.Errorf("prop effect %s: no quad emitter", p[1])
		}
		fx.set("map", "oasis")
		deff.set("dest_"+p[0], fx)
	}
	dbody := []byte(jsStringify(om("version", 1, "notes", "BD-S2c: destroyed-state effects of the breakable wall parts; PROP-FX: the gas explosion effects of the explosive props (dest_fx_gasexplosion_*, from the oasis export). Same format as effects.json; ParticleMesh emitters skipped.", "effects", deff), 1) + "\n")

	// normal atlas
	const normalsPath = "Levels/MP_006CQ/emittertexturenormals"
	src, err := a.texDDS(normalsPath)
	if err != nil {
		return nil, err
	}
	if len(src) < 128 || binary.LittleEndian.Uint32(src[84:]) != 0x35545844 {
		return nil, fmt.Errorf("normal atlas is not a DXT5 DDS")
	}
	img, err := decodeDxt5(src)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(img.pix))
	for i := 0; i < img.w*img.h; i++ {
		out[4*i], out[4*i+1], out[4*i+2], out[4*i+3] = img.pix[4*i], img.pix[4*i+3], img.pix[4*i+1], 255
	}
	nm := rgbaDds(img.w, img.h, out)

	prov := bt(fmt.Sprintf(`# data/common/explosion-fx provenance

Generated by §bc2export audio --only explosion-fx§ (bc2-exporter; deterministic). Derived data. Sources: the game archives (Arica for the effects, Oasis for the gas-explosion prop effects).
Why: original emitter parameters of the grenade explosion surface effects and the smoke launcher cloud (FX1), rendered with the particle atlas of data/common/fx.

| file | bytes | sha256 | source |
|---|---|---|---|
| effects.json | %d | %s | derived from dbx/FX/Impacts/{Generic,Dirt,Sand}/FX_Impact_*_M, dbx/FX/Weapons/Misc/SmokeGrenade_HandGun/FX_SmokeGrenade_HandGun, dbx/FX/Weapons/Misc/SmokeGrenade_L/FX_SmokeGrenade_L + the trail / detonation effects and their dbx/levels/mp_006cq/fx/** emitters |
| destruction-effects.json | %d | %s | BD-S2c / PROP-FX: the destroyed-state effects of the breakable wall parts (Arica) and the gas explosion effects (Oasis); ParticleMesh emitters are listed under skippedEmitters |

SM4: §../fx/emittertexturenormals_rgba.dds§ (data/common/fx/, served at /map/fx/) = the level's particle normal atlas decoded from DXT5 to uncompressed RGBA8 %dx%d (R = X, G = Y, B = Z, A = 255; base level), %d bytes, sha256 %s.
Source: §textures/%s.dds§ %d bytes, sha256 %s. Why: per-pixel lighting of the smoke particles (client/render/impact-fx.js §normals§ option); the browser needs no S3TC extension.
`, len(body), sha256Hex(body), len(dbody), sha256Hex(dbody), img.w, img.h, len(nm), sha256Hex(nm), "Levels/MP_006CQ/emittertexturenormals", len(src), sha256Hex(src)))
	dir := audioDir("explosion-fx")
	return []audioFile{{dir + "/effects.json", body}, {dir + "/destruction-effects.json", dbody}, {"common/fx/emittertexturenormals_rgba.dds", nm},
		{dir + "/PROVENANCE.md", []byte(prov)}}, nil
}

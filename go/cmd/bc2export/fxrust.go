package main

// The shot-feel data pack of the Rust port (OpenBC2 docs/shotfeel-design.md, wave A1): <out>/common/fx/.
//   relations.json    per level: (bullet material x surface material) -> impact effect, decal, impact sound, read from the level's
//                     Materials_Win32.dbx (the same MaterialRelationData rows as impactTable() of worldeffects.go, for the bullet materials)
//   effects.json      every effect the relations, the weapons' FireEffects1p/3p muzzle entries and the bullets' trail effects name,
//                     projected like muzzle-fx/effects.json (b2Emitter of audiolauncher.go; fxrust.go emitter(): also the flame arms, the entity transform)
//   impact-sounds.json + waves/*.opus   the sound templates of the relations' ImpactSound with all their waves
//   decals.json + decals/*.dds          the Decal.DecalTemplateData rows and the textures of their shaders (cooked shader db)
//   weapons.json      per port weapon id: firing dbx facts, muzzle pair, muzzle1p / muzzle3p (offset, rotation, zoom fields per FireEffects entry), bullet (material, tracer, fly-by), fire sound template
//   flyby.json        the fly-by sound templates the bullets name
//   fire-extra.json + fire/*.opus       fire sound templates of the port weapons that world/sounds.json and weapon-sounds/entries.json lack
//   emittertexturealpha.dds             the level atlas, byte copy
//   PROVENANCE-fxrust.md
// Nothing is chosen by file name: weapon -> SoldierWeaponData -> WeaponFiring -> PrimaryFire -> {FireEffects1p/3p, Shot.ProjectileData,
// FireSoundEffect}; the weapon list is the embedded weapon-manifest.json (dbxDir / dbxMain). Every value is read from the dbx archives.
// New code only: the existing fx / muzzle-fx / world-sounds / weaponextra packs are not touched.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/shaderdb"
)

func init() {
	registerAudioPack(audioPack{name: "fxrust", dir: "common/fx", build: buildFxRust})
}

// Levels whose Materials_Win32.dbx is read (folder names below Levels/); the first one is the context of the run.
var fxrustLevels = []string{"mp_006cq", "mp_001", "mp_002", "mp_003", "mp_004", "mp_005", "mp_007", "nam_mp_005cq",
	"bc1_oasis_cq", "nam_mp_002cq", "mp_009cq", "mp_012cq", "mp_008", "mp_sp_005cq", "bc1_harvest_day_cq", "nam_mp_003cq"}

// The bullet materials of the relations table (MaterialData Name); the bullets of the 46 weapons add their own.
var fxrustBulletMats = []string{"Bullet", "HMG_bullet", "Sniper_bullet", "Shotgun_pellet"}

const fxrustAtlas = "Levels/MP_006CQ/emittertexturealpha"

type fxrustWeaponRow struct {
	ID       string `json:"id"`
	DbxDir   string `json:"dbxDir"`
	DbxMain  string `json:"dbxMain"`
	Variants map[string]struct {
		DbxMain string `json:"dbxMain"`
	} `json:"variants"`
}

type fxrustManifest struct {
	Weapons []fxrustWeaponRow `json:"weapons"`
}

// fxrustFile is one output file; sources are listed in the PROVENANCE table.
type fxrustFile struct {
	name, source string
	data         []byte
	srcBytes     int
	srcSha       string
}

type fxrustRun struct {
	a        *audioCtx
	d        *b3Dbx
	problems []string
	dvCount  map[string][2]int // processor type -> {DefaultValues.x != 1, total}, per exported emitter (log only)

	effectParts  map[string]bool   // canonical partition of an effect to export -> true
	effectKeys   map[string]string // effect key (lower-case last path component) -> canonical partition
	decalParts   map[string]bool
	soundRefs    map[string]string // canonical sound template partition -> full ref (partition/guid)
	flybyRefs    map[string]string // same for the fly-by templates
	bulletMats   map[string]bool
	matName      map[string]string // lower-case material name -> MaterialData Name of the run level (the bullets of the dbx differ in case: shotgun_pellet)
	waveWanted   map[string]string // lower-case wave partition -> real-case partition ("Sound/...")
	waveOrder    []string
	waveUsedBy   map[string]string
	extraSoundBy map[string]b3WRow // SoldierWeaponData Name -> firing row of the weapons whose fire sound is in no other pack
	proj         *projState        // the projectile kinds (projrust.go): extra effects, sound templates, explosion relations
	fallbackLevels map[string]*fxFallbackLevel // fallbackEmitterDoc: the opened fallback levels (nil = not opened yet)
	homeAtlas      [2]float64                  // width, height (px) of MP_006CQ's particle atlas (set with fallbackLevels)
	homeCells      map[string]*omap            // homeAtlasCells: texture -> textureInfo1 in MP_006CQ's atlas (nil = not read yet)
	sg           *sgState          // the sound graph pack (soundgraph.go)
	gadgetSnd    []*gadgetSndRow   // gadget -> sound rows (gadgetsound.go)
	soldierSnd   *soldierSndData   // soldier-sounds.json (soldiersoundrust.go)
	// levelfx.go (effects-level.json): emitter / effectDoc write every field of the data, and the child emitters (PtEmitter) are
	// collected here: effect key of the child -> its emitter ref. Off in the fxrust pack: effects.json keeps its bytes.
	full     bool
	children map[string]fxChild
	// emLevel (weatherfx.go): the folder below levels/ whose emitter documents the run reads, with their own texture cells (no fallback
	// level, no move onto MP_006CQ's atlas); "" = mp_006cq and its fallback levels.
	emLevel string
}

func fxRound(x float64) float64 {
	// the shortest decimal that is the same float32 (0.699999988 -> 0.7)
	s := strconv.FormatFloat(float64(float32(x)), 'f', -1, 32)
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// fxNum is a dbx number (float32 slot) as a plain float, nil when the field is absent.
func fxNum(x any) any {
	switch v := x.(type) {
	case nil:
		return nil
	case b3FI:
		return fxRound(v.f)
	case float64:
		return fxRound(v)
	case int64:
		return int(v)
	}
	return nil
}

// fxInt is a dbx integer field (the int32 view of the float32 slot), nil when absent.
func fxInt(x any) any {
	switch v := b3Int(x).(type) {
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return nil
}

// fxVec3 is a dbx vec3 field node (4 floats, the 4th is padding) as 3 plain floats, nil when absent.
func fxVec3(n *sdNode) any {
	if n == nil || len(n.Float32) < 3 {
		return nil
	}
	out := []any{}
	for i := 0; i < 3; i++ {
		out = append(out, fxRoundAny(n.Float32[i]))
	}
	return out
}

// fxFlag is a dbx bool field node, nil when absent.
func fxFlag(n *sdNode) any {
	if n == nil || n.BytesHex == nil {
		return nil
	}
	return *n.BytesHex != "00"
}

func fxBool(x any) any {
	s, ok := x.(string)
	if !ok {
		return nil
	}
	return s == "x01"
}

func fxRefOf(x any) string {
	r, ok := x.(b3Ref)
	if !ok || string(r) == "null" {
		return ""
	}
	return string(r)
}

func fxObj(x any) *b3Obj {
	o, _ := x.(*b3Obj)
	if o == nil {
		return &b3Obj{m: map[string]any{}}
	}
	return o
}

func fxLower(s string) string { return strings.ToLower(s) }

// canon is the partition name in the case of the archive entry ("FX/Impacts/Rock/FX_Impact_Rock_XS").
func (r *fxrustRun) canon(part string) string {
	rec := r.a.sc.store.index[fxLower(part)+".dbx"]
	if rec == nil {
		return part
	}
	return strings.TrimSuffix(rec.e.Name, ".dbx")
}

func (r *fxrustRun) problem(format string, args ...any) {
	r.problems = append(r.problems, fmt.Sprintf(format, args...))
}

// effectKey is the key of an effect in effects.json: the lower-case last component of its partition.
func fxEffectKey(part string) string { return fxLower(part[strings.LastIndex(part, "/")+1:]) }

// useEffect registers an effect ref ("fx/.../name/guid") for effects.json and returns its key ("" for a null ref).
func (r *fxrustRun) useEffect(ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	part := r.canon(b3Dir(ref))
	key := fxEffectKey(part)
	if old, ok := r.effectKeys[key]; ok && old != part {
		return "", fmt.Errorf("effect key %s names both %s and %s", key, old, part)
	}
	r.effectKeys[key] = part
	r.effectParts[part] = true
	return key, nil
}

// ---- effects.json

var fxrustFlameArm = mzFirearm

// emitter is b2Emitter (audiolauncher.go) with two differences, so the shared projection stays as the JS pack wrote it:
//   - a flame arm (`*_FireArm_NN`, EmittableType Quad) has no PtSpawnSpeed: it is not required for it (it moves with the effect,
//     it is not thrown); every other emitter needs the processors b2Emitter needs;
//   - the emitter gets the keys b2Emitter does not write: entity (the Emitter.EmitterEntityData Transform, 4 x 3 floats: right, up,
//     forward, position, row-vector layout of the dbx; the 4th column is padding), templateExtra (FollowSpawnSource,
//     KillParticlesWithEmitter, ParticleCullingFactor, LifetimeFrameCount) and, on a flame arm only, for a processor with a Lookup array (UpdateClipScale),
//     processors.<Name>.lookup = the raw floats. flame = true on a flame arm.
// fallbackEmitterDoc reads an emitter document Arica Conquest (mp_006cq) does not load (the Kornet's FX_Trail_TOW2 / FX_Muzz_ATLauncher
// emitters) from the fallback level that does (ovFallbackDBs: Arica Rush MP_006 loads the Kornet stand). That level's particle atlas differs
// from MP_006CQ's (common/fx/emittertexturealpha.dds), so the caller moves the emitter's texture cells onto MP_006CQ's atlas (fallbackAtlasRemap).
func (r *fxrustRun) fallbackEmitterDoc(rel string) (string, *sdDoc, [2]float64, error) {
	if r.fallbackLevels == nil {
		r.fallbackLevels = map[string]*fxFallbackLevel{}
		home, err := fxAtlasSize(r.a)
		if err != nil {
			return "", nil, [2]float64{}, err
		}
		r.homeAtlas = home
		for _, level := range ovFallbackDBs["mp_006cq"] {
			ctx, err := newAudioCtx(r.a.sc.game, level, r.a.out)
			if err != nil {
				r.problem("emitter fallback level %s: %v", level, err)
				continue
			}
			atlas, err := fxAtlasSize(ctx)
			if err != nil {
				r.problem("emitter fallback level %s: %v", level, err)
				continue
			}
			r.fallbackLevels[level] = &fxFallbackLevel{ctx: ctx, atlas: atlas}
		}
	}
	for _, level := range ovFallbackDBs["mp_006cq"] {
		fl := r.fallbackLevels[level]
		if fl == nil {
			continue
		}
		_, doc, err := fl.ctx.dbxFile("levels/" + level + "/" + rel + ".dbx")
		if err == nil {
			return "dbx/levels/" + level + "/" + rel + ".dbx.json", doc, fl.atlas, nil
		}
	}
	return "", nil, [2]float64{}, fmt.Errorf("not in the fallback levels %v either", ovFallbackDBs["mp_006cq"])
}

// fxFallbackLevel is one opened fallback level of fallbackEmitterDoc and the size (px) of its particle atlas.
type fxFallbackLevel struct {
	ctx   *audioCtx
	atlas [2]float64
}

// homeAtlasCells: texture name (and fxCellPair of texture + normal map) -> the UpdateTextureCoords textureInfo1 (b2Project) of an mp_006cq emitter that draws that texture: where the
// texture sits in MP_006CQ's particle atlas. Read once from every emitter document of levels/mp_006cq.
func (r *fxrustRun) homeAtlasCells() (map[string]*omap, error) {
	if r.homeCells != nil {
		return r.homeCells, nil
	}
	cells := map[string]*omap{}
	for _, rec := range r.a.sc.store.winners {
		if !strings.HasPrefix(rec.key, "levels/mp_006cq/fx/") || !strings.HasSuffix(rec.key, ".dbx") {
			continue
		}
		_, doc, err := r.a.dbxFile(rec.e.Name)
		if err != nil {
			return nil, err
		}
		inst := newDbxView(doc)
		for _, n := range inst.all {
			pt := sdFields(n)["ProcessorType"]
			if pt == nil || pt.Text == nil || *pt.Text != "PtUpdateTextureCoords" {
				continue
			}
			ti, _ := b2Project(n, nil).get("textureInfo1")
			info, _ := ti.(*omap)
			if info == nil {
				continue
			}
			texture, _ := info.get("texture")
			name, _ := texture.(string)
			if name != "" && cells[name] == nil {
				cells[name] = info
			}
			normalmap, _ := info.get("normalmap")
			if pair := fxCellPair(name, normalmap); name != "" && cells[pair] == nil {
				cells[pair] = info
			}
		}
	}
	r.homeCells = cells
	return cells, nil
}

// fallbackAtlasRemap moves the texture cells of a fallback-level emitter onto MP_006CQ's atlas: every processor textureInfo1 that names a texture
// takes the origin (and the normal map origin) of the same texture in an mp_006cq emitter. The frame layout (frame count, columns, step) must be
// the same there; a texture MP_006CQ's atlas lacks, or another layout, is an error (the emitter is skipped).
func (r *fxrustRun) fallbackAtlasRemap(processors *omap, file string, atlas [2]float64) error {
	cells, err := r.homeAtlasCells()
	if err != nil {
		return err
	}
	for _, name := range processors.keys {
		entry, _ := processors.get(name)
		p, _ := entry.(*omap)
		if p == nil {
			continue
		}
		ti, _ := p.get("textureInfo1")
		info, _ := ti.(*omap)
		if info == nil {
			continue
		}
		texture, _ := info.get("texture")
		tex, _ := texture.(string)
		if tex == "" {
			continue
		}
		home := cells[tex]
		if home == nil && r.full {
			// levelfx.go: the emitter stays in the pack without a cell (the reader does not draw it), with where the texture really is
			p.set("textureInfo1", nil)
			p.set("sourceCell", om("level", strings.Split(file, "/")[2], "atlasSize", []any{atlas[0], atlas[1]}, "textureInfo1", info))
			r.problem("%s: texture %s is not in MP_006CQ's particle atlas: the emitter has no cell (sourceCell)", file, tex)
			continue
		}
		if home == nil {
			return fmt.Errorf("%s: texture %s is not in MP_006CQ's particle atlas", file, tex)
		}
		mineMap, _ := info.get("normalmap")
		homeMap, _ := home.get("normalmap")
		// the same texture is in MP_006CQ with several normal maps (smokearrow1: default and smokethick_03_2x2_nm): levelfx.go takes the
		// cell of the emitter's own pair
		if pair := cells[fxCellPair(tex, mineMap)]; r.full && pair != nil {
			home, homeMap = pair, mineMap
		}
		if fmt.Sprint(mineMap) != fmt.Sprint(homeMap) {
			return fmt.Errorf("%s: texture %s normal map %v differs from MP_006CQ's %v", file, tex, mineMap, homeMap)
		}
		// the frame cell (step) must be the same size in pixels in both atlases; frame count / columns stay the emitter's own
		for axis, field := range []string{"animationStepU", "animationStepV"} {
			mine, _ := info.get(field)
			theirs, _ := home.get(field)
			mineF, ok1 := fxRemapNum(mine)
			theirsF, ok2 := fxRemapNum(theirs)
			if !ok1 || !ok2 || math.Abs(mineF*atlas[axis]-theirsF*r.homeAtlas[axis]) > 0.5 {
				return fmt.Errorf("%s: texture %s %s %v (atlas %v px) is another cell size than MP_006CQ's %v (atlas %v px)", file, tex, field, mine, atlas[axis], theirs, r.homeAtlas[axis])
			}
		}
		for _, field := range []string{"textureOriginU", "textureOriginV", "animationStepU", "animationStepV", "nmTextureOriginU", "nmTextureOriginV", "nmAnimationStepU", "nmAnimationStepV"} {
			v, _ := home.get(field)
			info.set(field, v)
		}
	}
	return nil
}

// fxCellPair is the homeAtlasCells key of a texture with one normal map.
func fxCellPair(texture string, normalmap any) string {
	return texture + "|" + fmt.Sprint(normalmap)
}

// fxRemapNum is a projected dbx number (float64 or json.Number) as float64.
func fxRemapNum(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	}
	return 0, false
}

// fxAtlasSize is the width and height (px) of a level's particle atlas from its DDS header (dwHeight at byte 12, dwWidth at 16).
func fxAtlasSize(ctx *audioCtx) ([2]float64, error) {
	dds, err := ctx.texDDS("Levels/" + ctx.sc.m.Level + "/emittertexturealpha")
	if err != nil {
		return [2]float64{}, err
	}
	if len(dds) < 20 || string(dds[:4]) != "DDS " {
		return [2]float64{}, fmt.Errorf("Levels/%s/emittertexturealpha: not a DDS", ctx.sc.m.Level)
	}
	height := binary.LittleEndian.Uint32(dds[12:16])
	width := binary.LittleEndian.Uint32(dds[16:20])
	return [2]float64{float64(width), float64(height)}, nil
}

func (r *fxrustRun) emitter(entity *sdNode, flame bool) (*omap, error) {
	a := r.a
	f := sdFields(entity)
	ref := sdRefOf(f["Emitter"])
	m := b2EmRef.FindStringSubmatch(ref)
	if m == nil {
		return nil, fmt.Errorf("dbx: bad emitter ref %s", ref)
	}
	level := "mp_006cq"
	if r.emLevel != "" {
		level = r.emLevel
	}
	file := "dbx/levels/" + level + "/" + m[1] + ".dbx.json"
	_, doc, err := a.dbxFile("levels/" + level + "/" + m[1] + ".dbx")
	if err != nil && r.emLevel != "" {
		return nil, err
	}
	// fallbackAtlas = the size of the fallback level's particle atlas when the document came from there; zero = MP_006CQ's own document
	var fallbackAtlas [2]float64
	if err != nil {
		var ferr error
		file, doc, fallbackAtlas, ferr = r.fallbackEmitterDoc(m[1])
		if ferr != nil {
			return nil, fmt.Errorf("%v; %v", err, ferr)
		}
	}
	inst := newDbxView(doc)
	docInst := inst.by[m[2]]
	if docInst == nil || docInst.Attrs["type"] != "Emitter.EmitterDocument" {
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
		lookup := sdFields(n)["Lookup"]
		if lookup != nil && lookup.Tag == "array" && len(lookup.Float32) > 0 {
			floats := []any{}
			for _, x := range lookup.Float32 {
				floats = append(floats, fxRoundAny(x))
			}
			entry.set("lookup", floats)
		}
		ptName := strings.TrimPrefix(*pt.Text, "Pt")
		if dv := fxDefaultValues(sdFields(n)["DefaultValues"]); dv != nil {
			entry.set("defaultValues", dv)
			r.countDefaultValues(ptName, dv)
		}
		if r.full {
			r.fullProcessor(n, entry)
		}
		processors.set(ptName, entry)
	}
	if fallbackAtlas[0] > 0 {
		if err := r.fallbackAtlasRemap(processors, file, fallbackAtlas); err != nil {
			return nil, err
		}
	}
	// E4-08: the original's quad routine needs only UpdateAge (and SpawnRate to emit); a missing SpawnSpeed / SpawnSize /
	// UpdateColor / UpdateTransparency has a default, so every emitter type needs just these two.
	need := []string{"UpdateAge", "SpawnRate"}
	for _, k := range need {
		// the vehicle part debris (PtSpawnCompositeMeshParts) has no SpawnRate: it spawns one particle per mesh part
		if !processors.has(k) && !(r.full && processors.has("SpawnCompositeMeshParts")) {
			return nil, fmt.Errorf("dbx: %s lacks processor Pt%s", file, k)
		}
	}
	sp, ok1 := sdNum(f["SpawnProbability"])
	if f["SpawnProbability"] == nil || f["SpawnProbability"].Float32 == nil || !ok1 {
		return nil, fmt.Errorf("dbx: %s: no SpawnProbability", file)
	}
	if f["MaxInstanceCount"] == nil || len(f["MaxInstanceCount"].Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", file)
	}
	tr := f["Transform"]
	if tr == nil || len(tr.Float32) != 16 {
		return nil, fmt.Errorf("dbx: %s: entity %s has no 16-float Transform", file, entity.Attrs["guid"])
	}
	transform := []any{}
	for row := 0; row < 4; row++ {
		for col := 0; col < 3; col++ {
			transform = append(transform, fxRoundAny(tr.Float32[row*4+col]))
		}
	}
	tplOut := b2Project(template, b2TemplateOnly)
	parts := strings.Split(m[1], "/")
	em := om("name", parts[len(parts)-1], "spawnProbability", sp, "maxInstanceCount", int(f["MaxInstanceCount"].Int32[0]),
		"source", om("file", file, "emitterGuid", strings.ToUpper(m[2]), "entityGuid", entity.Attrs["guid"]),
		"template", tplOut, "processors", processors)
	em.set("entity", om("transform", transform))
	extra := b2Project(template, []string{"FollowSpawnSource", "KillParticlesWithEmitter", "ParticleCullingFactor",
		"GlobalLocalNormalBlendFactor", "VertexPixelLightingBlendFactor", "MaxSpawnDistance", "MinScreenArea", "OverrideScreenAreaCulling", "MeshCullingDistance"})
	// LifetimeFrameCount is an int32 (b2IntFields stays as it is: the launcher pack bytes must not change); b2Project would write float bits
	if lfc := sdFields(template)["LifetimeFrameCount"]; lfc != nil && len(lfc.Int32) > 0 {
		extra.set("lifetimeFrameCount", int(lfc.Int32[0]))
	}
	em.set("templateExtra", extra)
	if zl := sdFields(template)["ZOcclusionLookup"]; zl != nil && zl.Tag == "array" && len(zl.Float32) > 0 {
		floats := []any{}
		for _, x := range zl.Float32 {
			floats = append(floats, fxRoundAny(x))
		}
		tplOut.set("zOcclusionLookup", floats)
	}
	if flame {
		em.set("flameArm", true)
	}
	if r.full {
		r.fullEmitter(em, entity, template, docInst, inst)
	}
	return em, nil
}

// fxRoundAny is fxRound for a float that may arrive as any (a non-number stays as it is).
func fxRoundAny(x any) any {
	if v, ok := x.(float64); ok {
		return fxRound(v)
	}
	return x
}

// effectDoc is the projection of an effect partition like mzEffect (muzzle-fx), except: ParticleMesh emitters stay in `emitters`
// (their template says emittableType ParticleMesh), an effect without emitter components gets an empty list instead of an error.
func (r *fxrustRun) effectDoc(part string) (*omap, error) {
	a := r.a
	rel := "dbx/" + part + ".dbx.json"
	_, doc, err := a.dbxFile(part + ".dbx")
	if err != nil {
		return nil, err
	}
	by := newDbxView(doc)
	assets := by.ofType("Entity.EffectAsset")
	if len(assets) == 0 {
		return nil, fmt.Errorf("dbx: %s has no EffectAsset", rel)
	}
	asset := assets[0]
	root := by.by[fxLower(sdRefOf(sdFields(asset)["Object"]))]
	if root == nil {
		return nil, fmt.Errorf("dbx: %s: no root entity", rel)
	}
	mic := sdFields(root)["MaxInstanceCount"]
	if mic == nil || len(mic.Int32) == 0 {
		return nil, fmt.Errorf("dbx: %s: no MaxInstanceCount", rel)
	}
	skippedComps, skippedEm, emitters := []any{}, []any{}, []any{}
	for _, ref := range sdRefList(sdFields(root)["Components"]) {
		e := by.by[fxLower(ref)]
		if e == nil {
			skippedComps = append(skippedComps, nil)
			continue
		}
		if e.Attrs["type"] != "Emitter.EmitterEntityData" {
			skippedComps = append(skippedComps, e.Attrs["type"])
			continue
		}
		parts := strings.Split(sdRefOf(sdFields(e)["Emitter"]), "/")
		emRef := parts[len(parts)-2]
		flame := fxrustFlameArm.MatchString(emRef)
		em, err := r.emitter(e, flame)
		if err != nil {
			skippedEm = append(skippedEm, emRef+": "+mzLacks.ReplaceAllString(err.Error(), "$1"))
			continue
		}
		emitters = append(emitters, em)
	}
	if r.full {
		out := om("name", sdText(sdFields(asset)["Name"]), "assetGuid", strings.ToUpper(asset.Attrs["guid"]), "source", rel,
			"maxInstanceCount", int(mic.Int32[0]), "skippedEmitters", skippedEm, "emitters", emitters)
		r.fullEffect(out, root, by)
		return out, nil
	}
	return om("name", sdText(sdFields(asset)["Name"]), "assetGuid", strings.ToUpper(asset.Attrs["guid"]), "source", rel,
		"maxInstanceCount", int(mic.Int32[0]), "skippedComponents", skippedComps, "skippedEmitters", skippedEm, "emitters", emitters), nil
}

func (r *fxrustRun) buildEffects() (*omap, int, error) {
	keys := make([]string, 0, len(r.effectKeys))
	for k := range r.effectKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	effects := om()
	nEmitters := 0
	for _, k := range keys {
		doc, err := r.effectDoc(r.effectKeys[k])
		if err != nil && strings.HasSuffix(err.Error(), ": missing") {
			// a level of the run names an effect partition the archives do not hold (seen: nam / bc1 levels): no row, a problem line
			r.problem("effect %s: %v", k, err)
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		em, _ := doc.get("emitters")
		nEmitters += len(em.([]any))
		effects.set(k, doc)
	}
	return effects, nEmitters, nil
}

// ---- sound templates (impact sounds, fly-by)

// wantWave registers a wave partition ("sound/.../x_wave" without guid) and returns the file name of its opus.
func (r *fxrustRun) wantWave(wave string) string {
	key := fxLower(wave)
	real, ok := r.waveWanted[key]
	if !ok {
		real = r.canon(wave)
		r.waveWanted[key] = real
		r.waveOrder = append(r.waveOrder, key)
	}
	return fxWaveFile(real)
}

// fxWaveFile is "Sound/MAOISM/Bullet_Impacts/X_Wave" -> "MAOISM__Bullet_Impacts__X_Wave.opus".
func fxWaveFile(real string) string {
	tail := strings.TrimPrefix(real, "Sound/")
	tail = strings.TrimPrefix(tail, "sound/")
	return strings.ReplaceAll(tail, "/", "__") + ".opus"
}

type fxrustWaveInfo struct {
	file          string
	dur           float64
	rate, ch, frames int
	loop          *[2]int
}

// templateDoc is the sheet of a sound template: every sampler (all roles) with its waves, ports and emitter paths.
func (r *fxrustRun) templateDoc(ref string, waves map[string]*fxrustWaveInfo, prefix string) (*omap, error) {
	an, err := r.d.analyzeTemplate(ref)
	if err != nil {
		return nil, err
	}
	layers := []any{}
	for _, s := range an.samplers {
		ws := []any{}
		for _, wv := range s.waves {
			file := r.wantWave(wv.wave)
			wi := waves[file]
			if wi == nil {
				ws = append(ws, om("file", prefix+file, "loop_mode", wv.loopMode, "pitch", pyRound(wsOr1(wv.basePitch), 3)))
				continue
			}
			mode, loop := waveLoopFields(wi.loop, wi.rate, wv.loopMode)
			ws = append(ws, om("loop_mode", mode, "file", prefix+file, "dur", pyRound(float64(wi.frames)/float64(wi.rate), 3), "loop", loop,
				"pitch", pyRound(wsOr1(wv.basePitch), 3), "channels", wi.ch))
		}
		layers = append(layers, sgGated(s.gate, om("role", s.role, "random", s.random, "pitch", s.pitch, "amp", s.amp, "delay", s.delay, "delay_ramp", s.delayRamp,
			"amp_ramp", s.ampRamp, "offset", s.offset, "paths", s.paths, "waves", ws)))
	}
	return om("template", an.name, "loudness", an.loudness, "max_instances", an.maxInst, "master_pitch", an.masterPitch, "doppler", an.doppler,
		"params", an.params, "layers", layers, "obstruction_radius", an.obstruction, "reverb_loudness", an.reverb, "skip_duplicate_spawns", an.skipDup,
		"duplicate_distance", an.dupDist, "duplicate_frames", an.dupFrames), nil
}

// ---- weapons

type fxrustWeapon struct {
	id       string
	variant  string
	name     string // SoldierWeaponData Name = sounds.json key
	mainPart string
	fnPart   string // partition of the FiringFunctionData (row.fpart is the WeaponFiringData partition; PrimaryFire may live elsewhere)
	row      b3WRow
	info     *omap
	material string
}

// muzzleRows is the muzzle1p / muzzle3p list of a firing function (instance fnGuid of partition fnPart): one row per FireEffects1p /
// 3p entry whose effect lies under fx/weapons/muzzleflashes, in the dbx order, with the placement fields as read: offset / zoomOffset
// (vec3, weapon frame), rotation / zoomRotation (Euler angles as stored, probably degrees: the shell entries hold 45 / 20), the zoom
// flags. The effect is the effects.json key (registered for the pack). Read from the raw dbx nodes (a vec3 field is a childless
// complex node with float32 values; the b3 value tree drops those).
func (r *fxrustRun) muzzleRows(fnPart, fnGuid, field string) ([]any, error) {
	_, doc, err := r.a.dbxFile(fnPart + ".dbx")
	if err != nil {
		return nil, err
	}
	node := newDbxView(doc).by[strings.ToLower(fnGuid)]
	if node == nil {
		return nil, fmt.Errorf("dbx: %s has no instance %s", fnPart, fnGuid)
	}
	var items []*sdNode
	if arr := sdFields(node)[field]; arr != nil {
		items = arr.Children
	}
	rows := []any{}
	for _, item := range items {
		e := sdFields(item)
		ref := sdRefOf(e["Effect"])
		if !strings.Contains(fxLower(ref), "/muzzleflashes/") {
			continue
		}
		key, err := r.useEffect(ref)
		if err != nil {
			return nil, err
		}
		rows = append(rows, om("effect", key, "offset", fxVec3(e["Offset"]), "rotation", fxVec3(e["Rotation"]),
			"zoomOffset", fxVec3(e["ZoomOffset"]), "useZoomOffset", fxFlag(e["UseZoomOffset"]),
			"disableDuringZoom", fxFlag(e["DisableDuringZoom"]),
			"zoomRotation", fxVec3(e["ZoomRotation"]), "useZoomRotation", fxFlag(e["UseZoomRotation"])))
	}
	return rows, nil
}

// fxWeaponAssetRefs collects every WeaponAsset ref below v (the attachment / mode entries of a weapon dbx), in document order.
func fxWeaponAssetRefs(v any, out *[]string) {
	switch x := v.(type) {
	case *b3Obj:
		for _, k := range x.keys {
			if ref, ok := x.m[k].(b3Ref); ok && k == "WeaponAsset" && string(ref) != "null" {
				*out = append(*out, string(ref))
			}
			fxWeaponAssetRefs(x.m[k], out)
		}
	case []any:
		for _, e := range x {
			fxWeaponAssetRefs(e, out)
		}
	}
}

// firingAlternatives lists the other SoldierWeaponData partitions the weapon dbx names through WeaponAsset (scope attachments,
// launcher modes) whose WeaponFiring is another file than the main one: their muzzle rows and whether they equal the main rows.
// The pack's muzzle1p / muzzle3p stay those of the main firing file (what the port uses); this only records the difference.
func (r *fxrustRun) firingAlternatives(p *b3Part, mainPart, mainFiring string, rows1, rows3 []any) (*omap, error) {
	var refs []string
	for _, g := range p.order {
		fxWeaponAssetRefs(p.inst[g].f, &refs)
	}
	out := om()
	seen := map[string]bool{}
	for _, ref := range refs {
		part := b3Dir(ref)
		if fxLower(part) == fxLower(mainPart) || seen[fxLower(part)] {
			continue
		}
		seen[fxLower(part)] = true
		ap := r.d.load(part)
		if ap == nil {
			continue
		}
		var sw *b3Inst
		for _, g := range ap.order {
			if ap.inst[g].typ == "GameSharedResources.SoldierWeaponData" {
				sw = ap.inst[g]
				break
			}
		}
		if sw == nil {
			continue
		}
		fi, fpart, _ := r.d.resolve(fxRefOf(sw.f.get("WeaponFiring")), part)
		if fi == nil || fxLower(fpart) == fxLower(mainFiring) {
			continue
		}
		fn, fnPart, fnGuid := r.d.resolve(fxRefOf(fi.f.get("PrimaryFire")), fpart)
		if fn == nil {
			continue
		}
		alt1, err := r.muzzleRows(fnPart, fnGuid, "FireEffects1p")
		if err != nil {
			return nil, err
		}
		alt3, err := r.muzzleRows(fnPart, fnGuid, "FireEffects3p")
		if err != nil {
			return nil, err
		}
		same := string(pyDump(om("a", alt1, "b", alt3), true)) == string(pyDump(om("a", rows1, "b", rows3), true))
		entry := om("dbx", r.canon(part), "firingDbx", r.canon(fpart), "sameMuzzleAsMain", same)
		if !same {
			entry.set("muzzle1p", alt1)
			entry.set("muzzle3p", alt3)
		}
		out.set(fxEffectKey(part), entry)
	}
	return out, nil
}

// walkWeapon reads one SoldierWeaponData partition down to the firing function and the bullet. Every unresolved step is an error.
func (r *fxrustRun) walkWeapon(id, variant, mainPart string) (*fxrustWeapon, error) {
	d := r.d
	p := d.load(mainPart)
	if p == nil {
		return nil, fmt.Errorf("%s: partition %s not found", id, mainPart)
	}
	var sw *b3Inst
	for _, g := range p.order {
		if p.inst[g].typ == "GameSharedResources.SoldierWeaponData" {
			sw = p.inst[g]
			break
		}
	}
	if sw == nil {
		return nil, fmt.Errorf("%s: %s has no SoldierWeaponData", id, mainPart)
	}
	name, _ := sw.f.get("Name").(string)
	wfRef := fxRefOf(sw.f.get("WeaponFiring"))
	fi, fpart, _ := d.resolve(wfRef, mainPart)
	if fi == nil {
		return nil, fmt.Errorf("%s: WeaponFiring %q does not resolve", id, wfRef)
	}
	pfRef := fxRefOf(fi.f.get("PrimaryFire"))
	fn, fnPart, fnGuid := d.resolve(pfRef, fpart)
	if fn == nil {
		return nil, fmt.Errorf("%s: PrimaryFire %q does not resolve", id, pfRef)
	}
	w := &fxrustWeapon{id: id, variant: variant, name: name, mainPart: mainPart, fnPart: fnPart, row: b3WRow{file: mainPart, fpart: fpart, function: fn}}
	f := fn.f
	logic := fxObj(f.get("FireLogic"))
	ammo := fxObj(f.get("Ammo"))
	shot := fxObj(f.get("Shot"))
	info := om("dbx", mainPart, "weaponName", name, "firingDbx", r.canon(fpart),
		"rateOfFire", fxNum(b3Num(logic.get("RateOfFire"))), "fireLogic", logic.get("FireLogicType"),
		"clientFireRateMultiplier", fxNum(b3Num(logic.get("ClientFireRateMultiplier"))),
		"traceFrequency", fxInt(ammo.get("TraceFrequency")), "looping", fxBool(f.get("LoopingFireSound")),
		"bulletsPerShot", fxInt(shot.get("NumberOfBulletsPerShot")))

	// FireEffects1p / 3p: every entry, the muzzle pair = the first entry under fx/weapons/muzzleflashes
	muzzle := om()
	var rows1, rows3 []any
	for _, side := range []struct{ field, label string }{{"FireEffects1p", "first"}, {"FireEffects3p", "third"}} {
		list := []any{}
		pick := any(nil)
		entries, _ := f.get(side.field).([]any)
		for _, e := range entries {
			eo := fxObj(e)
			ref := fxRefOf(eo.get("Effect"))
			if ref == "" {
				list = append(list, om("effect", nil))
				continue
			}
			lower := fxLower(ref)
			kind := "other"
			switch {
			case strings.Contains(lower, "/muzzleflashes/"):
				kind = "muzzle"
			case strings.Contains(lower, "/shells/"):
				kind = "shell"
			}
			entry := om("effect", r.canon(b3Dir(ref)), "kind", kind, "disableDuringZoom", fxBool(eo.get("DisableDuringZoom")),
				"useZoomOffset", fxBool(eo.get("UseZoomOffset")))
			if kind == "muzzle" {
				key, err := r.useEffect(ref)
				if err != nil {
					return nil, err
				}
				entry.set("key", key)
				if pick == nil {
					pick = key
				}
			}
			list = append(list, entry)
		}
		info.set("fireEffects"+side.field[len("FireEffects"):], list)
		rows, err := r.muzzleRows(fnPart, fnGuid, side.field)
		if err != nil {
			return nil, err
		}
		info.set("muzzle"+side.field[len("FireEffects"):], rows)
		if side.label == "first" {
			rows1 = rows
		} else {
			rows3 = rows
		}
		muzzle.set(side.label, pick)
	}
	status := "ok"
	reason := any(nil)
	first, _ := muzzle.get("first")
	third, _ := muzzle.get("third")
	if first == nil || third == nil {
		status = "none in data"
		reason = "FireEffects1p / FireEffects3p of the firing function hold no effect under fx/weapons/muzzleflashes (see the lists)"
		if first != nil || third != nil {
			status = "partial"
			reason = "only one of FireEffects1p / FireEffects3p holds a muzzle-flash effect"
		}
	}
	muzzle.set("status", status)
	muzzle.set("reason", reason)
	info.set("muzzle", muzzle)
	alts, err := r.firingAlternatives(p, mainPart, fpart, rows1, rows3)
	if err != nil {
		return nil, err
	}
	info.set("muzzleAlternatives", alts)

	// the bullet
	projRef := fxRefOf(shot.get("ProjectileData"))
	pin, ppart, _ := d.resolve(projRef, fpart)
	if pin == nil {
		info.set("bullet", om("none", "Shot.ProjectileData does not resolve ("+projRef+")"))
	} else {
		kind := pin.typ[strings.LastIndex(pin.typ, ".")+1:]
		bullet := om("type", kind, "dbx", r.canon(ppart))
		if pin.typ != "GameSharedResources.BulletEntityData" {
			bullet.set("note", "projectile is a "+kind+", not a BulletEntityData: the fields below are read by the same names where the type has them (null = absent); speed / time of flight of this type are not the muzzle speed of a bullet")
		}
		bf := pin.f
		mat, _ := bf.get("Material").(string)
		w.material = mat
		bullet.set("material", mat)
		// the key into relations.json (the dbx writes shotgun_pellet / sniper_bullet / bullet in lower case; the engine matches names without case)
		relKey := r.matName[fxLower(mat)]
		if relKey == "" && mat != "" {
			r.problem("%s: bullet material %q is no MaterialData name of the run level", id, mat)
		}
		bullet.set("relationsKey", relKey)
		bullet.set("initialSpeed", fxNum(b3Num(bf.get("InitialSpeed"))))
		bullet.set("timeToLive", fxNum(b3Num(bf.get("TimeToLive"))))
		bullet.set("gravity", fxNum(b3Num(bf.get("Gravity"))))
		// the push of a hit on a ragdoll / dynamic prop (per bullet; a shotgun shell's pellets each carry it)
		bullet.set("impactImpulse", fxNum(b3Num(bf.get("ImpactImpulse"))))
		bullet.set("visualConvergeDistance", fxNum(b3Num(bf.get("VisualConvergeDistance"))))
		bullet.set("instantHit", fxBool(bf.get("InstantHit")))
		trails := om()
		for _, t := range []struct{ field, scale, minDist, stop, label string }{
			{"TrailEffect", "TrailEffectVelocityScale", "TrailEffectMinDistanceToSpawn", "StopTrailEffectOnUnspawn", "trail"},
			{"AlternateTrailEffect", "", "", "", "alternateTrail"},
			{"AdditionalTrailEffect", "AdditionalTrailEffectVelocityScale", "AdditionalTrailEffectMinDistanceToSpawn", "StopAdditionalTrailEffectOnUnspawn", "additionalTrail"},
		} {
			ref := fxRefOf(bf.get(t.field))
			if ref == "" {
				trails.set(t.label, nil)
				continue
			}
			key, err := r.useEffect(ref)
			if err != nil {
				return nil, err
			}
			tr := om("effect", r.canon(b3Dir(ref)), "key", key)
			if t.scale != "" {
				tr.set("velocityScale", fxNum(b3Num(bf.get(t.scale))))
				tr.set("minDistanceToSpawn", fxNum(b3Num(bf.get(t.minDist))))
				tr.set("stopOnUnspawn", fxBool(bf.get(t.stop)))
			}
			trails.set(t.label, tr)
		}
		bullet.set("trails", trails)
		fly := om("sound", nil, "radius", fxNum(b3Num(bf.get("FlyBySoundRadius"))), "speed", fxNum(b3Num(bf.get("FlyBySoundSpeed"))))
		if ref := fxRefOf(bf.get("FlyBySound")); ref != "" {
			part := r.canon(b3Dir(ref))
			fly.set("sound", part)
			r.flybyRefs[part] = ref
		}
		bullet.set("flyBy", fly)
		info.set("bullet", bullet)
		if relKey != "" {
			r.bulletMats[relKey] = true
		}
	}
	firing, err := r.firingBlock(id, sw, mainPart, fi, fpart, fn, fnPart)
	if err != nil {
		return nil, err
	}
	info.set("firing", firing)
	w.info = info
	return w, nil
}

// soundInfo says where the fire sound of a weapon lives and which template it is. extra = the weapon's fire sound is in no
// existing pack, so it goes into fire-extra.json.
func (r *fxrustRun) soundInfo(w *fxrustWeapon) *omap {
	info := r.soundInfoBase(w)
	endName, endRef := r.endSoundOf(w)
	info.set("endTemplate", endName)
	info.set("endTemplateRef", endRef)
	return info
}

func (r *fxrustRun) soundInfoBase(w *fxrustWeapon) *omap {
	fd := r.d.fireData(w.row)
	var tmpl []b3Tmpl
	for _, t := range fd.templates {
		if !strings.Contains(t.ref, "eflection") {
			tmpl = append(tmpl, t)
		}
	}
	if len(tmpl) == 0 {
		effect := fxRefOf(w.row.function.f.get("FireSoundEffect"))
		reason := "FireSoundEffect is null"
		if effect != "" {
			reason = "no SoundTemplate reachable from FireSoundEffect " + effect
		}
		return om("key", w.name, "pack", "none", "template", nil, "reason", reason)
	}
	an, err := r.d.analyzeTemplate(tmpl[0].ref)
	if err != nil {
		r.problem("%s: %v", w.id, err)
		return om("key", w.name, "pack", "none", "template", nil, "reason", err.Error())
	}
	pack := "fire-extra.json"
	sel := wsSelections[r.a.mapID]
	for _, k := range sel.weapons {
		if k == w.name {
			pack = "sounds.json"
		}
	}
	for _, k := range b3ExtraKeys {
		if k == w.name {
			pack = "entries.json"
		}
	}
	if pack == "fire-extra.json" {
		if _, dup := r.extraSoundBy[w.name]; !dup {
			r.extraSoundBy[w.name] = w.row
		}
	}
	templates := []any{}
	for _, t := range tmpl {
		templates = append(templates, t.ref)
	}
	layers, other := 0, []any{}
	for _, s := range an.samplers {
		if s.role == "close" || s.role == "far" || s.role == "lfe" {
			layers++
		} else if len(s.waves) > 0 {
			other = append(other, s.role+": "+s.waves[0].wave)
		}
	}
	return om("key", w.name, "pack", pack, "template", an.name, "templateRef", tmpl[0].ref, "loudness", an.loudness, "params", an.params,
		"layersInPack", layers, "droppedLayers", other)
}

// ---- relations

type fxrustLevelOut struct {
	json    *omap
	entries int
}

// levelRelations reads Materials_Win32.dbx of one level (context ctx).
func (r *fxrustRun) levelRelations(ctx *audioCtx, level string, bulletOrder []string) (*fxrustLevelOut, error) {
	d := newB3Dbx(ctx)
	partName := "levels/" + level + "/Materials_Win32"
	p := d.load(partName)
	if p == nil {
		return nil, nil
	}
	names := map[string]string{}
	category := map[string]string{}
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ == "Entity.MaterialData" {
			n, _ := in.f.get("Name").(string)
			c, _ := in.f.get("Category").(string)
			names[g] = n
			category[n] = c
		}
	}
	isBullet := map[string]bool{}
	for _, b := range bulletOrder {
		isBullet[b] = true
	}
	table := map[string]*omap{} // "bullet|surface" -> entry
	surfaces := map[string]bool{}
	entries := 0
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Entity.MaterialRelationData" {
			continue
		}
		a := names[fxLower(fxRefOf(in.f.get("Material1")))]
		b := names[fxLower(fxRefOf(in.f.get("Material2")))]
		if a == "" || b == "" {
			continue // property rows (Material2 null)
		}
		var bullet, surface string
		switch {
		case isBullet[a] && !isBullet[b]:
			bullet, surface = a, b
		case isBullet[b] && !isBullet[a]:
			bullet, surface = b, a
		default:
			continue
		}
		entry := om()
		for _, rr := range b3RefsOf(in.f.get("Data")) {
			x := p.inst[fxLower(rr)]
			if x == nil {
				return nil, fmt.Errorf("%s: relation %s names a missing data row %s", level, g, rr)
			}
			if src := fxRefOf(x.f.get("SourceMaterial")); src != "" {
				return nil, fmt.Errorf("%s: relation %s: %s has a SourceMaterial (%s); the table has no field for it", level, g, x.typ, src)
			}
			var field, ref string
			var isNull bool
			switch x.typ {
			case "GameSharedResources.MaterialRelationEffectData":
				field, ref = "effect", fxRefOf(x.f.get("ImpactEffect"))
				isNull = x.f.get("ImpactEffect") == b3Ref("null")
			case "Decal.MaterialRelationDecalData":
				field, ref = "decal", fxRefOf(x.f.get("Decal"))
				isNull = x.f.get("Decal") == b3Ref("null")
			case "GameSharedResources.MaterialRelationSoundData":
				field, ref = "sound", fxRefOf(x.f.get("ImpactSound"))
				isNull = x.f.get("ImpactSound") == b3Ref("null")
			default:
				continue
			}
			var value any // nil = an explicit null ref
			if ref != "" {
				part := r.canon(b3Dir(ref))
				value = part
				switch field {
				case "effect":
					if _, err := r.useEffect(ref); err != nil {
						return nil, err
					}
				case "decal":
					r.decalParts[part] = true
				case "sound":
					r.soundRefs[part] = ref
				}
			} else if !isNull {
				continue
			}
			if entry.has(field) {
				return nil, fmt.Errorf("%s: relation %s: two %s rows", level, g, field)
			}
			entry.set(field, value)
		}
		if len(entry.keys) == 0 {
			continue
		}
		key := bullet + "|" + surface
		if old := table[key]; old != nil {
			// both orders of a pair may exist as two relation rows; they must not disagree
			for i, k := range entry.keys {
				if ov, ok := old.get(k); ok && fmt.Sprint(ov) != fmt.Sprint(entry.vals[i]) {
					return nil, fmt.Errorf("%s: pair %s x %s has two different %s values", level, bullet, surface, k)
				}
				old.set(k, entry.vals[i])
			}
			continue
		}
		table[key] = entry
		surfaces[surface] = true
		entries++
	}
	bullets := om()
	for _, b := range bulletOrder {
		var list []string
		for k := range table {
			if strings.HasPrefix(k, b+"|") {
				list = append(list, strings.TrimPrefix(k, b+"|"))
			}
		}
		if len(list) == 0 {
			continue
		}
		sort.Strings(list)
		row := om()
		for _, s := range list {
			row.set(s, table[b+"|"+s])
		}
		bullets.set(b, row)
	}
	surfList := make([]string, 0, len(surfaces))
	for s := range surfaces {
		surfList = append(surfList, s)
	}
	sort.Strings(surfList)
	cats := om()
	for _, s := range surfList {
		cats.set(s, category[s])
	}
	return &fxrustLevelOut{om("materialsDbx", "dbx/"+partName+".dbx.json", "surfaceCategory", cats, "bullets", bullets), entries}, nil
}

// ---- decals

type fxrustDecalTex struct {
	slot, path string
}

func (r *fxrustRun) shaderTextures() (map[string]*material, error) {
	a := r.a
	path := fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", a.sc.m.Level)
	rec := a.sc.store.index[fxLower(path)]
	if rec == nil {
		return nil, fmt.Errorf("shader db %s: missing", path)
	}
	data, err := rec.read()
	if err != nil {
		return nil, err
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		return nil, err
	}
	mats, err := compileMaterials(db, map[string]any{})
	if err != nil {
		return nil, err
	}
	out := map[string]*material{}
	for _, m := range mats {
		if strings.HasPrefix(strings.ToLower(m.Name), "shaders/decals/") {
			out[strings.ToLower(m.Name)] = m
		}
	}
	return out, nil
}

// buildDecals returns decals.json and the texture DDS files.
func (r *fxrustRun) buildDecals() (*omap, []fxrustFile, error) {
	shaders, err := r.shaderTextures()
	if err != nil {
		return nil, nil, err
	}
	parts := make([]string, 0, len(r.decalParts))
	for p := range r.decalParts {
		parts = append(parts, p)
	}
	sort.Strings(parts)
	decals := om()
	texNames := map[string]string{} // lower path -> canonical path
	var texOrder []string
	for _, part := range parts {
		_, doc, err := r.a.dbxFile(part + ".dbx")
		if err != nil {
			return nil, nil, err
		}
		by := newDbxView(doc)
		tpls := by.ofType("Decal.DecalTemplateData")
		if len(tpls) == 0 {
			return nil, nil, fmt.Errorf("dbx: %s has no DecalTemplateData", part)
		}
		tpl := tpls[0]
		f := sdFields(tpl)
		num := func(k string) any {
			v, ok := sdNum(f[k])
			if !ok {
				return nil
			}
			return fxRound(v)
		}
		shaderName := ""
		if refs := sdRefList(f["ShaderAssets"]); len(refs) > 0 {
			if sa := by.by[fxLower(refs[0])]; sa != nil {
				shaderName = sdText(sdFields(sa)["Name"])
			}
		}
		var texList any
		if m := shaders[fxLower(shaderName)]; m != nil {
			l := []any{}
			for _, slot := range m.TexOrder {
				path := m.Textures[slot]
				l = append(l, om("slot", slot, "texture", path))
				if _, ok := texNames[fxLower(path)]; !ok {
					texNames[fxLower(path)] = path
					texOrder = append(texOrder, fxLower(path))
				}
			}
			texList = l
		} else {
			r.problem("decal %s: shader %s not in the Dx9 shader db of the run's level", part, shaderName)
		}
		isStatic := any(nil)
		if f["IsStatic"] != nil && f["IsStatic"].BytesHex != nil {
			isStatic = *f["IsStatic"].BytesHex != "00"
		}
		decals.set(fxEffectKey(part), om("name", part, "size", num("Size"), "randomSize", num("RandomSize"), "rotation", num("Rotation"),
			"randomRotation", num("RandomRotation"), "timeToLive", num("TimeToLive"), "isStatic", isStatic, "shader", shaderName, "textures", texList))
	}
	var files []fxrustFile
	for _, k := range texOrder {
		path := texNames[k]
		dds, err := r.a.texDDS(path)
		if err != nil {
			r.problem("decal texture %s: %v", path, err)
			continue
		}
		files = append(files, fxrustFile{name: "decals/" + path[strings.LastIndex(path, "/")+1:] + ".dds", source: "textures/" + path + ".dds", data: dds})
	}
	return decals, files, nil
}

// ---- the pack

func buildFxRust(a *audioCtx) ([]audioFile, error) {
	r := &fxrustRun{a: a, d: newB3Dbx(a), effectParts: map[string]bool{}, effectKeys: map[string]string{}, decalParts: map[string]bool{},
		soundRefs: map[string]string{}, flybyRefs: map[string]string{}, bulletMats: map[string]bool{}, waveWanted: map[string]string{},
		waveUsedBy: map[string]string{}, extraSoundBy: map[string]b3WRow{}, matName: map[string]string{}}
	var files []fxrustFile

	// 0. the material names of the run level (for the case of the bullet materials)
	mp := r.d.load("levels/" + a.sc.m.Name + "/Materials_Win32")
	if mp == nil {
		return nil, fmt.Errorf("levels/%s/Materials_Win32.dbx: missing", a.sc.m.Name)
	}
	for _, g := range mp.order {
		if mp.inst[g].typ == "Entity.MaterialData" {
			n, _ := mp.inst[g].f.get("Name").(string)
			r.matName[fxLower(n)] = n
		}
	}
	for _, m := range fxrustBulletMats {
		if r.matName[fxLower(m)] != m {
			return nil, fmt.Errorf("bullet material %s is not a MaterialData name of %s", m, a.sc.m.Name)
		}
		r.bulletMats[m] = true
	}

	// 1. weapons (collects effects, bullet materials, fly-by templates, the missing fire sounds)
	raw, err := weaponsFile("", "weapon-manifest.json")
	if err != nil {
		return nil, err
	}
	var manifest fxrustManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, err
	}
	if len(manifest.Weapons) != 46 {
		return nil, fmt.Errorf("weapon-manifest.json has %d weapons, the port has 46", len(manifest.Weapons))
	}
	weapons := om()
	var walked []*fxrustWeapon
	var variantsOf = map[string][]*fxrustWeapon{}
	for _, wr := range manifest.Weapons {
		main := wr.DbxMain
		if main == "" {
			main = wr.DbxDir
		}
		base, err := r.walkWeapon(wr.ID, "", "Objects/Weapons/Handheld/"+wr.DbxDir+"/"+main)
		if err != nil {
			return nil, err
		}
		walked = append(walked, base)
		var vnames []string
		for v := range wr.Variants {
			vnames = append(vnames, v)
		}
		sort.Strings(vnames)
		for _, v := range vnames {
			vw, err := r.walkWeapon(wr.ID, v, "Objects/Weapons/Handheld/"+wr.DbxDir+"/"+wr.Variants[v].DbxMain)
			if err != nil {
				return nil, err
			}
			variantsOf[wr.ID] = append(variantsOf[wr.ID], vw)
		}
	}

	// 1b. the projectile kinds: their effects, fly-by and sound templates (projrust.go)
	if err := r.projRegister(); err != nil {
		return nil, err
	}
	// 1c. the effects of the gadgets (gadgetrust.go)
	if err := r.gadgetRegister(); err != nil {
		return nil, err
	}

	// 1d. the destruction effects of Arica (fxdestrust.go)
	if err := r.destructionRegister(); err != nil {
		return nil, err
	}

	// 2. relations per level
	bulletOrder := append([]string(nil), fxrustBulletMats...)
	var extraMats []string // the bullet materials of the 46 weapons that are not one of the four (the missile of the launchers)
	for m := range r.bulletMats {
		known := false
		for _, b := range bulletOrder {
			known = known || b == m
		}
		if !known {
			extraMats = append(extraMats, m)
		}
	}
	sort.Strings(extraMats)
	bulletOrder = append(bulletOrder, extraMats...)
	levels := om()
	relEntries, relLevels, explPairs := 0, 0, 0
	for _, level := range fxrustLevels {
		ctx := a
		if a.sc.m.Name != level {
			ctx, err = newAudioCtx(a.sc.game, level, a.out)
			if err != nil {
				r.problem("level %s: %v", level, err)
				continue
			}
		}
		out, err := r.levelRelations(ctx, level, bulletOrder)
		if err != nil {
			return nil, err
		}
		if out == nil {
			r.problem("level %s: no Materials_Win32.dbx", level)
			continue
		}
		explosions, nPairs, err := r.levelExplosions(ctx, level)
		if err != nil {
			return nil, err
		}
		out.json.set("explosions", explosions)
		explPairs += nPairs
		levels.set(level, out.json)
		relEntries += out.entries
		relLevels++
	}
	// the T01q note: Bullet x Concrete = FX_Impact_Concrete_XS + Decal_Concrete_S_01
	if err := r.checkConcrete(levels); err != nil {
		return nil, err
	}

	// 3. effects
	effects, nEmitters, err := r.buildEffects()
	if err != nil {
		return nil, err
	}

	// 4. impact sound templates and fly-by templates: sheets now, waves after the wave decode
	soundParts := make([]string, 0, len(r.soundRefs))
	for p := range r.soundRefs {
		soundParts = append(soundParts, p)
	}
	sort.Strings(soundParts)
	flybyParts := make([]string, 0, len(r.flybyRefs))
	for p := range r.flybyRefs {
		flybyParts = append(flybyParts, p)
	}
	sort.Strings(flybyParts)
	// pass 1 only to register the waves (templateDoc registers them as a side effect)
	for _, p := range soundParts {
		if _, err := r.templateDoc(r.soundRefs[p], nil, "waves/"); err != nil {
			return nil, err
		}
	}
	for _, p := range flybyParts {
		if _, err := r.templateDoc(r.flybyRefs[p], nil, "flyby/"); err != nil {
			return nil, err
		}
	}
	if err := r.projSoundPass1(); err != nil {
		return nil, err
	}
	// the sound graph pack: every template the packs name, the 46 weapons' fire sounds, the animation sounds, the sound states
	if err := r.graphCollect(walked, variantsOf); err != nil {
		return nil, err
	}
	if err := r.graphPass1(); err != nil {
		return nil, err
	}
	waveInfos, waveFiles, err := r.decodeWaves()
	if err != nil {
		return nil, err
	}
	files = append(files, waveFiles...)
	explSounds, err := r.projSoundFile(waveInfos)
	if err != nil {
		return nil, err
	}
	files = append(files, explSounds)
	graphFile, err := r.graphBuild(waveInfos)
	if err != nil {
		return nil, err
	}
	files = append(files, graphFile)
	files = append(files, r.gadgetSoundFile(waveInfos))
	files = append(files, r.soldierSoundFile())
	fmt.Printf("[fxpack] explosion relation pairs %d (all levels)\n", explPairs)
	soundDocs := om()
	for _, p := range soundParts {
		doc, err := r.templateDoc(r.soundRefs[p], waveInfos, "waves/")
		if err != nil {
			return nil, err
		}
		soundDocs.set(p, doc)
	}
	flyDocs := om()
	for _, p := range flybyParts {
		doc, err := r.templateDoc(r.flybyRefs[p], waveInfos, "waves/")
		if err != nil {
			return nil, err
		}
		flyDocs.set(p, doc)
	}

	// 5. decals
	decals, decalFiles, err := r.buildDecals()
	if err != nil {
		return nil, err
	}
	files = append(files, decalFiles...)

	// 6. fire sounds the other packs lack, and weapons.json
	nSound := 0
	var nMuzzle, nTracer int
	fireExtra, fireFiles, err := r.buildFireExtra(weapons, walked, variantsOf, &nSound, &nMuzzle, &nTracer)
	if err != nil {
		return nil, err
	}
	files = append(files, fireFiles...)
	gadgetFiring, specRows, err := r.gadgetFiringPack()
	if err != nil {
		return nil, err
	}

	atlas, err := a.texDDS(fxrustAtlas)
	if err != nil {
		return nil, err
	}
	files = append(files, fxrustFile{name: "emittertexturealpha.dds", source: "textures/" + fxrustAtlas + ".dds", data: atlas})

	// 7. the JSON files
	notesRel := "relations[level].bullets[bulletMaterial][surfaceMaterial] = {effect, decal, sound}: a key is present when the relation has that data row; a value null = the row names ref:null (no effect / no decal / no sound); a missing key = the relation has no such row. effect / decal / sound = partition names (effects.json key = lower-case last component; decals.json key likewise; sound = key of impact-sounds.json). The engine looks the pair up in either order; both orders of a pair that exist as two rows are merged (they must agree)."
	files = append(files, fxrustJSON("relations.json", "dbx/levels/<level>/Materials_Win32.dbx.json (MaterialRelationData -> MaterialRelationEffectData / Decal.MaterialRelationDecalData / MaterialRelationSoundData)",
		om("version", 1, "notes", notesRel, "explosionNotes", projExplosionNotes, "bulletMaterials", bulletOrder, "levels", levels)))
	files = append(files, fxrustJSON("effects.json", "derived from dbx/FX/**/*.dbx.json (impact, muzzle flash, tracer) + the emitters of dbx/levels/mp_006cq/fx/**",
		om("version", 1, "notes", "Same projection as common/fx/impacts.json (b2Emitter): values copied from the dbx. Emitters the projection cannot read (missing processor) are listed in skippedEmitters; flame arms (`*_FireArm_NN`, EmittableType Quad, flameArm = true, processors without SpawnSpeed) are in emitters. Every emitter has entity.transform (the Emitter.EmitterEntityData Transform: 12 floats = right, up, forward, position rows of the dbx 4x4, row-vector layout) and templateExtra (followSpawnSource, killParticlesWithEmitter, particleCullingFactor, lifetimeFrameCount); a flame arm also has processors.UpdateClipScale.lookup (raw floats, meaning unread); skippedComponents = component types of the effect that are not emitters (lights, sounds, ...). ParticleMesh emitters stay in emitters (template.emittableType). The emitter documents are those of levels/mp_006cq; one mp_006cq does not load (the Kornet's FX_Trail_TOW2 / FX_Muzz_ATLauncher emitters) comes from the fallback level mp_006 with its texture cells moved onto MP_006CQ's atlas (same texture, same cell size in px; a texture MP_006CQ's atlas lacks leaves the emitter in skippedEmitters); blend mode / shader are NOT in the data.",
			"effects", effects)))
	files = append(files, fxrustJSON("impact-sounds.json", "dbx Sound/MAOISM/Bullet_Impacts/* (the ImpactSound templates of relations.json)",
		om("version", 1, "notes", "Every sampler of the template (all roles); layer / path / emitter fields as world/sounds.json. file = opus under common/fx/.", "templates", soundDocs)))
	files = append(files, fxrustJSON("flyby.json", "dbx BulletEntityData.FlyBySound templates",
		om("version", 1, "notes", "The fly-by templates the bullets of the 46 weapons name (weapons.json bullet.flyBy.sound); samplers as impact-sounds.json.", "templates", flyDocs)))
	files = append(files, fxrustJSON("decals.json", "dbx Decals/**/*.dbx.json + Levels/<L>/Shaders/Dx9_Single.res (shader -> textures)",
		om("version", 1, "notes", "Decal.DecalTemplateData fields as in the dbx (units m / deg / s are probable, not confirmed); textures = the sampler slots of the decal's shader in the cooked shader db, as the materials step lists them; files under decals/.", "decals", decals)))
	files = append(files, fxrustJSON("weapons.json", "dbx Objects/Weapons/Handheld/<dbxDir>/<main>.dbx + _Firing.dbx + the BulletEntityData it names",
		om("version", 3, "notes", "gadgets.<id>.weapon.renderFov / zoomRenderFov = the gadget SoldierWeaponData.RenderFov (1P weapon pass FOV at the hip) / ZoomRenderFov (aimed), null when the dbx has none (file version 3). id = weapon-manifest.json id (the 46 port weapons). muzzle.first / third = effects.json key of the first FireEffects1p / 3p entry under fx/weapons/muzzleflashes, else null with status 'none in data'. bullet.material = key into relations.json bullets. sound.pack = where the fire sound template lives (sounds.json = arica world sounds, entries.json = common/weapon-sounds, fire-extra.json = this pack, none = the weapon has no fire sound template). clientFireRateMultiplier / traceFrequency / bullet.* are the dbx values. muzzle1p / muzzle3p = every FireEffects1p / 3p entry under fx/weapons/muzzleflashes of the main firing file (PrimaryFire), in dbx order, as {effect (effects.json key), offset, rotation (vec3, Euler as stored), zoomOffset, useZoomOffset, disableDuringZoom, zoomRotation, useZoomRotation}; a flash drawn while aiming uses zoomOffset / zoomRotation when its use flag is set. muzzleAlternatives = other SoldierWeaponData named by the weapon dbx (WeaponAsset: scope, launcher modes) whose WeaponFiring is another file: sameMuzzleAsMain, else their own muzzle rows. variants.<name> carry the same keys for the variant firing file.",
			"weapons", weapons, "gadgetNotes", gadgetNotes, "gadgets", gadgetFiring, "specializationWeapons", specRows)))
	files = append(files, fxrustJSON("fire-extra.json", "dbx FireSoundEffect chain of the weapons named in weapons.json sound.pack = fire-extra.json",
		om("version", 1, "notes", "Fire sound entries in the shape of world/sounds.json weapons[key] (layers close / far / lfe only; the other samplers are listed in weapons.json sound.droppedLayers). file = opus under common/fx/fire/.", "weapons", fireExtra)))

	// 8. write
	sort.Slice(files, func(i, j int) bool { return files[i].name < files[j].name })
	var out []audioFile
	var rows []string
	total := 0
	for _, f := range files {
		out = append(out, audioFile{"common/fx/" + f.name, f.data})
		total += len(f.data)
		sb, ss := "", ""
		if f.srcBytes != 0 {
			sb, ss = strconv.Itoa(f.srcBytes), f.srcSha
		}
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | %s | %s | %s |", f.name, len(f.data), sha256Hex(f.data), f.source, sb, ss))
	}
	prov := bt(fmt.Sprintf(`# data/common/fx provenance (shot-feel pack, fxrust)

Generated by §bc2export audio --only fxrust§ (bc2-exporter, fxrust.go; deterministic, no timestamps). Derived data; read from the game archives (dbx/**, sound/wav/**, textures/**, Levels/MP_006CQ/Shaders/Dx9_Single.res).
Why: the original bullet impact selection (bullet material x surface material per level), impact / muzzle / tracer effects, impact and fire sounds, decals and the per-weapon fire data for the Rust port (docs/shotfeel-design.md, wave A1).
Opus = %s; the effect emitters are the levels/mp_006cq documents (b2Emitter), the same for every level; an emitter mp_006cq does not load comes from levels/mp_006 (Arica Rush) with its texture cells moved onto MP_006CQ's atlas (fxrust.go fallbackAtlasRemap).

Arica glass break: §effect_glassbreakwindow_01§ and §fx_destruct_glasswindow_02§ each export four ParticleMesh emitters.
Their §template.mesh§ partition basenames resolve to the following entries from §bc2export destruction-chunks§ in §arica/destruction-chunks/chunks.json§.

| Emitter in both effects | Chunk mesh key |
|---|---|
| em_glass_housewindow_meshshards_01 | glassshard_s_01_mesh |
| em_glass_housewindow_meshshards_02 | glassshard_s_02_mesh |
| em_glass_housewindow_meshshards_03 | glassshard_s_03_mesh |
| em_glass_housewindow_meshsparkleshards_01 | glassshard_tiny_s_01_mesh |

Positions, normals, UV0 and indices come from the corresponding §Objects/Mesh_Particles/Generic/Glass§ GLBs.
The chunk entries retain the GLB shader names §GlassShard01§ and §GlassShard_Sparkle01§.
Their cooked Arica shader rows bind §Textures/MeshParticles/CrackedGlass_01_C§ as §sampler_Texture§, exported as §crackedglass_01_c.dds§ with the chunk reader's existing §plain§ albedo material.

Problems the run reported (not errors): %d, listed below.

%s

Total %d files, %d bytes (excluding this file).

| file | bytes | sha256 | source | source bytes | source sha256 |
|---|---|---|---|---|---|
%s
`, audioEnc, len(r.problems), fxrustProblemList(r.problems), len(out), total, strings.Join(rows, "\n")))
	out = append(out, audioFile{"common/fx/PROVENANCE-fxrust.md", []byte(prov)})
	nWaves := len(waveFiles)
	fmt.Printf("[fxpack] relations %d (levels %d) effects %d (emitters %d) waves %d decals %d (textures %d) weapons 46 (muzzle %d sound %d tracer %d) fire-extra %d files %d bytes %d\n",
		relEntries, relLevels, len(effects.keys), nEmitters, nWaves, len(decals.keys), len(decalFiles), nMuzzle, nSound, nTracer, len(fireExtra.keys), len(out), total)
	fmt.Printf("[fxpack] DefaultValues.x != 1 / total (per exported emitter): UpdateSize %d/%d UpdateTransparency %d/%d UpdateRotation %d/%d UpdateTextureCoords %d/%d\n",
		r.dvCount["UpdateSize"][0], r.dvCount["UpdateSize"][1], r.dvCount["UpdateTransparency"][0], r.dvCount["UpdateTransparency"][1],
		r.dvCount["UpdateRotation"][0], r.dvCount["UpdateRotation"][1], r.dvCount["UpdateTextureCoords"][0], r.dvCount["UpdateTextureCoords"][1])
	for _, p := range r.problems {
		fmt.Println("[fxpack] PROBLEM", p)
	}
	return out, nil
}

func fxrustProblemList(p []string) string {
	if len(p) == 0 {
		return "(none)"
	}
	var sb strings.Builder
	for _, x := range p {
		sb.WriteString("- " + x + "\n")
	}
	return sb.String()
}

func fxrustJSON(name, source string, v *omap) fxrustFile {
	return fxrustFile{name: name, source: source, data: append(pyDump(v, true), '\n')}
}

// checkConcrete is the T01q note: Bullet x Concrete -> FX_Impact_Concrete_XS + Decal_Concrete_S_01.
func (r *fxrustRun) checkConcrete(levels *omap) error {
	lv, ok := levels.get(fxrustLevels[0])
	if !ok {
		return fmt.Errorf("no relations for %s", fxrustLevels[0])
	}
	b, _ := lv.(*omap).get("bullets")
	bullet, _ := b.(*omap).get("Bullet")
	concrete, _ := bullet.(*omap).get("Concrete")
	if concrete == nil {
		return fmt.Errorf("relations: Bullet x Concrete missing")
	}
	e, _ := concrete.(*omap).get("effect")
	d, _ := concrete.(*omap).get("decal")
	if e != "FX/Impacts/Concrete/FX_Impact_Concrete_XS" || d != "Decals/Concrete/Decal_Concrete_S_01" {
		return fmt.Errorf("relations: Bullet x Concrete = %v / %v, T01q says FX_Impact_Concrete_XS / Decal_Concrete_S_01", e, d)
	}
	return nil
}

// decodeWaves decodes + encodes every registered wave. Returns the info by output name (without directory) and the files.
func (r *fxrustRun) decodeWaves() (map[string]*fxrustWaveInfo, []fxrustFile, error) {
	pins := make([]apin, 0, len(r.waveOrder))
	for _, k := range r.waveOrder {
		pins = append(pins, apin{rel: r.waveWanted[k] + ".wav"})
	}
	src, err := r.a.prepareOpus(pins)
	if err != nil {
		return nil, nil, err
	}
	infos := map[string]*fxrustWaveInfo{}
	var files []fxrustFile
	for i, k := range r.waveOrder {
		file := fxWaveFile(r.waveWanted[k])
		s := src[i]
		infos[file] = &fxrustWaveInfo{file: file, rate: s.info.Rate, ch: s.info.Channels, frames: s.info.Frames, loop: s.info.Loop}
		files = append(files, fxrustFile{name: "waves/" + file, source: "sound/wav/" + pins[i].rel, data: s.opus, srcBytes: s.srcBytes(), srcSha: s.srcSha()})
	}
	return infos, files, nil
}

// buildFireExtra fills weapons (weapons.json rows), counts, and writes fire-extra.json for the weapons without a fire sound elsewhere.
func (r *fxrustRun) buildFireExtra(weapons *omap, walked []*fxrustWeapon, variantsOf map[string][]*fxrustWeapon, nSound, nMuzzle, nTracer *int) (*omap, []fxrustFile, error) {
	for _, w := range walked {
		snd := r.soundInfo(w)
		w.info.set("sound", snd)
		if p, _ := snd.get("pack"); p != "none" {
			*nSound++
		}
		if st, _ := fxField(w.info, "muzzle", "status"); st == "ok" {
			*nMuzzle++
		}
		if tr, ok := fxField(w.info, "bullet", "trails"); ok && tr != nil {
			if t, _ := tr.(*omap).get("trail"); t != nil {
				*nTracer++
			}
		}
		vs := variantsOf[w.id]
		if len(vs) > 0 {
			vo := om()
			for _, v := range vs {
				v.info.set("sound", r.soundInfo(v))
				vo.set(v.variant, v.info)
			}
			w.info.set("variants", vo)
		}
		weapons.set(w.id, w.info)
	}

	// fire-extra.json
	names := make([]string, 0, len(r.extraSoundBy))
	for n := range r.extraSoundBy {
		names = append(names, n)
	}
	sort.Strings(names)
	wr := &wsRun{a: r.a, d: r.d, sel: wsMapSel{source: "fxrust"}, collecting: true, reqs: map[string]*wsReq{}, res: map[string]*wsRes{},
		files1: map[string]bool{}, files2: map[string]bool{}}
	build := func() (*omap, error) {
		out := om()
		for _, n := range names {
			row := r.extraSoundBy[n]
			e, err := r.fireEntry(wr, row)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", n, err)
			}
			out.set(n, e)
		}
		return out, nil
	}
	if _, err := build(); err != nil {
		return nil, nil, err
	}
	if err := wr.decodeAll(); err != nil {
		return nil, nil, err
	}
	wr.collecting = false
	final, err := build()
	if err != nil {
		return nil, nil, err
	}
	var used []string
	byName := map[string]*wsRes{}
	for _, res := range wr.res {
		if res.opus != nil && wr.files1[res.name] {
			if _, dup := byName[res.name]; !dup {
				byName[res.name] = res
				used = append(used, res.name)
			}
		}
	}
	sort.Strings(used)
	var files []fxrustFile
	for _, n := range used {
		res := byName[n]
		files = append(files, fxrustFile{name: "fire/" + n, source: "sound/wav/" + res.rel, data: res.opus})
	}
	return final, files, nil
}

func fxField(o *omap, path ...string) (any, bool) {
	var cur any = o
	for _, k := range path {
		m, ok := cur.(*omap)
		if !ok {
			return nil, false
		}
		cur, ok = m.get(k)
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// fireEntry is the world/sounds.json weapon entry (assemble() of audioworld.go) for one firing row.
func (r *fxrustRun) fireEntry(w *wsRun, row b3WRow) (*omap, error) {
	fd := r.d.fireData(row)
	var tmpl []b3Tmpl
	for _, t := range fd.templates {
		if !strings.Contains(t.ref, "eflection") {
			tmpl = append(tmpl, t)
		}
	}
	if len(tmpl) == 0 {
		return nil, fmt.Errorf("no fire sound template (%s)", row.file)
	}
	logic, _ := fd.logic.(string)
	rounds, _ := fd.rounds.(int64)
	mode := "single"
	switch {
	case logic == "fltAutomaticFire":
		mode = "auto"
	case rounds > 1:
		mode = "burst"
	case strings.Contains(logic, "Bolt"):
		mode = "bolt"
	}
	an, err := r.d.analyzeTemplate(tmpl[0].ref)
	if err != nil {
		return nil, err
	}
	layers := []any{}
	for _, s := range an.samplers {
		if s.role != "close" && s.role != "far" && s.role != "lfe" {
			continue
		}
		var waves []any
		for _, wv := range s.waves {
			e := w.wave1(wv.wave, wv.basePitch, wv.loopMode, s.offset)
			if e == nil {
				continue
			}
			waves = append(waves, e)
		}
		if len(waves) > 0 {
			layers = append(layers, sgGated(s.gate, om("role", s.role, "random", s.random, "pitch", s.pitch, "amp", s.amp, "delay", s.delay, "delay_ramp", s.delayRamp,
				"amp_ramp", s.ampRamp, "paths", s.paths, "waves", waves)))
		}
	}
	chain := tmpl[0].chain
	if len(chain) > 5 {
		chain = chain[len(chain)-5:]
	}
	return om("rof", fd.rof, "logic", fd.logic, "mode", mode, "rounds", fd.rounds, "looping", fd.looping, "chain", strings.Join(chain, " < "), "source", row.file,
		"template", an.name, "loudness", an.loudness, "max_instances", an.maxInst, "master_pitch", an.masterPitch, "doppler", an.doppler, "params", an.params, "layers", layers,
		"obstruction_radius", an.obstruction, "reverb_loudness", an.reverb, "skip_duplicate_spawns", an.skipDup, "duplicate_distance", an.dupDist, "duplicate_frames", an.dupFrames), nil
}

// fxDefaultValues is a processor's DefaultValues complex (processor +0x10, Vec4) as 4 plain floats; a junk (0xCDCDCDCD) lane is 0.
// nil when the field is absent.
func fxDefaultValues(n *sdNode) []any {
	if n == nil || len(n.Float32) == 0 {
		return nil
	}
	out := []any{}
	for i := 0; i < 4; i++ {
		var v any = float64(0)
		if i < len(n.Float32) {
			v = fxRoundAny(n.Float32[i])
		}
		if f, ok := v.(float64); ok && f == b2Junk {
			v = float64(0)
		}
		out = append(out, v)
	}
	return out
}

// countDefaultValues tallies, for the log, the processors of the four types whose DefaultValues.x != 1.
func (r *fxrustRun) countDefaultValues(ptName string, dv []any) {
	switch ptName {
	case "UpdateSize", "UpdateTransparency", "UpdateRotation", "UpdateTextureCoords":
	default:
		return
	}
	if r.dvCount == nil {
		r.dvCount = map[string][2]int{}
	}
	c := r.dvCount[ptName]
	c[1]++
	if x, ok := dv[0].(float64); !ok || x != 1 {
		c[0]++
	}
	r.dvCount[ptName] = c
}

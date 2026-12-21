package main

// The rocket pack (port of scripts/build-rocket-pack.js): data/common/rocket/ + data/common/PROVENANCE-rocket.md.
// Presentation data of the RU_at_RPG7 rocket as a manifest pack (served at /map/rocket/ by the generic pack loader). Every asset is
// the one REFERENCED by the RPG-7 dbx chain (the chain is walked here, nothing is picked by name; the chain is written to
// PROVENANCE-rocket.md): RU_at_RPG7_Firing -> PrimaryFire -> Shot.ProjectileData (MissileEntityData) -> Mesh / TrailEffect / Explosion /
// EngineEffect / FlyBySound, FireEffects1p / FireEffects3p / Shot.MuzzleExplosion / FireSoundEffect, trail -> SoundEntityData ->
// Sound/Weapons/Projectiles/Rocket_Projectile.
// Mesh: the GLB of Render.RigidMeshAsset RU_at_RPG7_Projectile_Mesh, made in memory by the mesh step's exportStem (a temporary folder
// receives the one GLB), -> float32 positions / normals / uv0 + uint16 indices.
// Effects: the E2 projection (b2Emitter of audiolauncher.go); the corona emitter has no PtSpawnSpeed, it goes through a local copy
// of the same projection (cross-checked against b2Emitter on a shared emitter).
// Deviation from the JS builder: materials.json (the shader dump) is not read; the sampler -> logical texture names it verified are
// the constants of the texture table below.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "rocket", dir: "common/rocket", build: buildRocket, extra: []string{"common/PROVENANCE-rocket.md"}})
}

func r6(v float64) float64 { return math.Floor(v*1e6+0.5) / 1e6 }

var (
	rkGuidTail = regexp.MustCompile(`([0-9a-f-]{36})$`)
	rkWaveTail = regexp.MustCompile(`([^/]+)/[0-9a-f-]{36}$`)
)

func rkStrip(ref string) string { return b2RefTail.ReplaceAllString(ref, "") }
func rkGuid(ref string) string {
	m := rkGuidTail.FindStringSubmatch(ref)
	if m == nil {
		panic(fmt.Errorf("no guid in %q", ref))
	}
	return m[1]
}

// rkFail panics with an error; buildRocket turns it into its return value.
func rkFail(format string, a ...any) { panic(fmt.Errorf(format, a...)) }

func rkNum(c *sdNode) float64 {
	v, ok := sdNum(c)
	if !ok {
		rkFail("dbx: missing number field")
	}
	return v
}

func rkInt(c *sdNode) int {
	if c == nil || len(c.Int32) == 0 {
		rkFail("dbx: missing int field")
	}
	return int(c.Int32[0])
}

func rkText(c *sdNode) string {
	if c == nil || c.Text == nil {
		rkFail("dbx: missing text field")
	}
	return *c.Text
}

func rkRef(c *sdNode) string {
	if c == nil || c.Attrs["ref"] == "" {
		rkFail("dbx: missing ref field")
	}
	return c.Attrs["ref"]
}

func rkBool(c *sdNode) bool {
	if c == nil || c.BytesHex == nil {
		rkFail("dbx: missing bool field")
	}
	return *c.BytesHex != "00"
}

func rkVec3(c *sdNode) []any {
	if c == nil || len(c.Float32) < 3 {
		rkFail("dbx: missing vec3 field")
	}
	out := make([]any, 3)
	for i := 0; i < 3; i++ {
		out[i] = r6(c.Float32[i].(float64))
	}
	return out
}

func rkFloats(c *sdNode, from int) []any {
	out := make([]any, 3)
	for i := range out {
		out[i] = r6(c.Float32[from+i].(float64))
	}
	return out
}

// rkLoad is the dbx partition as an instance view plus the bytes of its export JSON.
func (a *audioCtx) rkLoad(partition string) (*dbxView, []byte) {
	js, doc, err := a.dbxFile(partition)
	if err != nil {
		panic(err)
	}
	return newDbxView(doc), js
}

func (v *dbxView) must(ref string) *sdNode {
	n := v.by[strings.ToLower(ref)]
	if n == nil {
		rkFail("dbx: instance %s not found", ref)
	}
	return n
}

func (v *dbxView) first(t string) *sdNode {
	l := v.ofType(t)
	if len(l) == 0 {
		rkFail("dbx: no %s instance", t)
	}
	return l[0]
}

// emitterLocal is the local copy of the projection of build-rocket-pack.js (no PtSpawnSpeed needed, no mesh branch).
func (a *audioCtx) emitterLocal(entity *sdNode) (*omap, error) {
	f := sdFields(entity)
	m := b2EmRef.FindStringSubmatch(sdRefOf(f["Emitter"]))
	if m == nil {
		return nil, fmt.Errorf("dbx: bad emitter ref %s", sdRefOf(f["Emitter"]))
	}
	file := "dbx/levels/mp_006cq/" + m[1] + ".dbx.json"
	_, doc, err := a.dbxFile("levels/mp_006cq/" + m[1] + ".dbx")
	if err != nil {
		return nil, err
	}
	inst := newDbxView(doc)
	if n := inst.by[m[2]]; n == nil || n.Attrs["type"] != "Emitter.EmitterDocument" {
		return nil, fmt.Errorf("dbx: %s has no EmitterDocument %s", file, m[2])
	}
	template := inst.ofType("Emitter.EmitterTemplateData")[0]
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
	for _, k := range []string{"UpdateAge", "SpawnRate", "SpawnSize", "UpdateTextureCoords", "UpdateColor", "UpdateTransparency"} {
		if !processors.has(k) {
			return nil, fmt.Errorf("dbx: %s lacks processor Pt%s", file, k)
		}
	}
	parts := strings.Split(m[1], "/")
	return om("name", parts[len(parts)-1], "spawnProbability", rkNum(f["SpawnProbability"]), "maxInstanceCount", rkInt(f["MaxInstanceCount"]),
		"source", om("file", file, "emitterGuid", strings.ToUpper(m[2]), "entityGuid", entity.Attrs["guid"]),
		"template", b2Project(template, b2TemplateOnly), "processors", processors), nil
}

func (a *audioCtx) projectEmitter(entity *sdNode) *omap {
	em, err := a.b2Emitter(entity)
	if err == nil {
		return em
	}
	if !strings.Contains(err.Error(), "lacks processor PtSpawnSpeed") {
		panic(err)
	}
	em, err = a.emitterLocal(entity)
	if err != nil {
		panic(err)
	}
	em.set("note", "no PtSpawnSpeed processor in the dbx (static glow): projected like the other effect packs")
	return em
}

func rkTransform(e *sdNode) *omap {
	t := sdFields(e)["Transform"]
	if t == nil || len(t.Float32) < 15 {
		rkFail("dbx: entity without Transform")
	}
	return om("right", rkFloats(t, 0), "up", rkFloats(t, 4), "forward", rkFloats(t, 8), "translation", rkFloats(t, 12))
}

type rkEffect struct {
	o        *omap
	name     string
	guid     string
	source   string
	emitters []*omap
	sounds   []rkSound
}

type rkSound struct {
	template, guid string
	max            int
}

// effectOf is effectOf(file, key); the bytes of every dbx file read are added to the inputs.
func (a *audioCtx) effectOf(partition, key string, inputs *[]rkInput, out string) *rkEffect {
	file := "dbx/" + partition + ".json"
	by, js := a.rkLoad(partition)
	*inputs = append(*inputs, rkInput{file, len(js), sha256Hex(js), out, ""})
	asset := by.first("Entity.EffectAsset")
	root := by.must(rkRef(sdFields(asset)["Object"]))
	ef := &rkEffect{name: rkText(sdFields(asset)["Name"]), guid: asset.Attrs["guid"], source: file}
	emitters, sounds := []any{}, []any{}
	for _, cref := range sdRefList(sdFields(root)["Components"]) {
		e := by.must(cref)
		switch e.Attrs["type"] {
		case "Emitter.EmitterEntityData":
			em := a.projectEmitter(e)
			em.set("entityTransform", rkTransform(e))
			emitters = append(emitters, em)
			ef.emitters = append(ef.emitters, em)
			ejs, _, err := a.dbxFile(strings.TrimSuffix(strings.TrimPrefix(rkSourceFile(em), "dbx/"), ".json"))
			if err != nil {
				panic(err)
			}
			*inputs = append(*inputs, rkInput{rkSourceFile(em), len(ejs), sha256Hex(ejs), out, ""})
		case "Audio.SoundEntityData":
			f := sdFields(e)
			st := rkRef(f["SoundTemplate"])
			s := rkSound{rkStrip(st), rkGuid(st), rkInt(f["MaxInstanceCount"])}
			ef.sounds = append(ef.sounds, s)
			sounds = append(sounds, om("soundTemplate", s.template, "guid", s.guid, "maxInstanceCount", s.max))
		default:
			rkFail("dbx: unexpected component %s in %s", e.Attrs["type"], file)
		}
	}
	ef.o = om("key", key, "name", ef.name, "assetGuid", ef.guid, "source", file, "maxInstanceCount", rkInt(sdFields(root)["MaxInstanceCount"]), "emitters", emitters, "soundEntities", sounds)
	return ef
}

func rkSourceFile(em *omap) string {
	s, _ := em.get("source")
	f, _ := s.(*omap).get("file")
	return f.(string)
}

type rkInput struct {
	path  string
	bytes int
	sha   string
	out   string
	note  string
}

// rkAtlasNames: the sorted unique processors.UpdateTextureCoords.textureInfo1.texture of the emitters.
func rkAtlasNames(ef *rkEffect) []any {
	seen := map[string]bool{}
	var names []string
	for _, e := range ef.emitters {
		p, _ := e.get("processors")
		u, _ := p.(*omap).get("UpdateTextureCoords")
		ti, _ := u.(*omap).get("textureInfo1")
		t, _ := ti.(*omap).get("texture")
		s := t.(string)
		if !seen[s] {
			seen[s] = true
			names = append(names, s)
		}
	}
	sort.Strings(names)
	return anyStrings(names)
}

// ---- the mesh

type rkMesh struct {
	gamePath     string
	subset       string
	shader       string
	pos, nrm, uv []float32
	idx          []uint16
	glbBytes     int
	glbSha       string
}

type rkGlb struct {
	Asset struct {
		Extras map[string]any `json:"extras"`
	} `json:"asset"`
	Accessors []struct {
		BufferView    int    `json:"bufferView"`
		ByteOffset    int    `json:"byteOffset"`
		ComponentType int    `json:"componentType"`
		Count         int    `json:"count"`
		Type          string `json:"type"`
	} `json:"accessors"`
	BufferViews []struct {
		ByteOffset int `json:"byteOffset"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
	Meshes []struct {
		Primitives []struct {
			Attributes map[string]int `json:"attributes"`
			Indices    int            `json:"indices"`
			Extras     map[string]any `json:"extras"`
		} `json:"primitives"`
	} `json:"meshes"`
}

// meshGLB is the export GLB of a mesh stem (the mesh step's exportStem on one stem, into a temporary folder).
func (a *audioCtx) meshGLB(stem string) []byte {
	tmp, err := os.MkdirTemp("", "bc2export-mesh-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(tmp)
	s, err := openStore(a.sc.game, tmp, a.sc.m)
	if err != nil {
		panic(err)
	}
	job := &meshJob{lods: map[int]string{}}
	for _, e := range s.ofType("MeshData") {
		mt := lodFile.FindStringSubmatch(e.Name)
		if mt == nil || !strings.EqualFold(mt[1], stem) {
			continue
		}
		job.stem = mt[1]
		n, _ := strconv.Atoi(mt[2])
		job.lods[n] = e.Name
	}
	if len(job.lods) == 0 {
		rkFail("source meshes/%s.glb: no MeshData records", stem)
	}
	if set := s.info(strings.ToLower(job.stem) + ".res"); set != nil {
		job.kind, job.hasKind = set.Type, true
	}
	c := &meshCtx{out: tmp, w: &writer{root: tmp, dirs: map[string]bool{}}}
	res := c.exportStem(s, job)
	if res.status != "decoded" {
		rkFail("source meshes/%s.glb: mesh export status %s", stem, res.status)
	}
	data, err := os.ReadFile(filepath.Join(tmp, "meshes", filepath.FromSlash(treeRel(job.stem))+".glb"))
	if err != nil {
		panic(err)
	}
	return data
}

// glbMesh is glbMesh(buf) of the JS builder: the GLB's one LOD0, non-ZOnly primitive.
func glbMesh(buf []byte) *rkMesh {
	prims, nMesh := glbPrimitives(buf)
	if len(prims) != 1 || nMesh != 1 {
		var subsets []string
		for _, p := range prims {
			subsets = append(subsets, fmt.Sprintf("%s (shader %s)", p.subset, p.shader))
		}
		rkFail("glb: expected one LOD0 non-ZOnly primitive, got %d: %s", len(prims), strings.Join(subsets, ", "))
	}
	return prims[0]
}

// glbPrimitives reads every LOD0, non-ZOnly primitive of a GLB of the mesh step (one rkMesh each, in file order, gamePath set on each) and
// the number of glTF meshes.
func glbPrimitives(buf []byte) ([]*rkMesh, int) {
	if len(buf) < 28 || binary.LittleEndian.Uint32(buf) != 0x46546c67 {
		rkFail("not a GLB")
	}
	jl := int(binary.LittleEndian.Uint32(buf[12:]))
	var g rkGlb
	if err := json.Unmarshal(buf[20:20+jl], &g); err != nil {
		panic(err)
	}
	bin := buf[28+jl:]
	acc := func(i int, typ string, comp int) []byte {
		ac := g.Accessors[i]
		v := g.BufferViews[ac.BufferView]
		if ac.Type != typ || ac.ComponentType != comp || v.ByteStride != 0 {
			rkFail("glb accessor %d: unexpected layout", i)
		}
		n := map[string]int{"VEC3": 3, "VEC2": 2, "SCALAR": 1}[typ] * ac.Count
		size := 4
		if comp == 5123 {
			size = 2
		}
		off := v.ByteOffset + ac.ByteOffset
		return bin[off : off+n*size]
	}
	floats := func(b []byte) []float32 {
		out := make([]float32, len(b)/4)
		for k := range out {
			out[k] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*k:]))
		}
		return out
	}
	gamePath, _ := g.Asset.Extras["game_path"].(string)
	var out []*rkMesh
	for _, me := range g.Meshes {
		for _, p := range me.Primitives {
			if zo, _ := p.Extras["zonly"].(bool); zo {
				continue
			}
			if lod, ok := p.Extras["lod"].(float64); !ok || lod != 0 {
				continue
			}
			m := &rkMesh{gamePath: gamePath}
			m.subset, _ = p.Extras["subset"].(string)
			m.shader, _ = p.Extras["shader"].(string)
			m.pos = floats(acc(p.Attributes["POSITION"], "VEC3", 5126))
			m.nrm = floats(acc(p.Attributes["NORMAL"], "VEC3", 5126))
			m.uv = floats(acc(p.Attributes["TEXCOORD_0"], "VEC2", 5126))
			ib := acc(p.Indices, "SCALAR", 5123)
			m.idx = make([]uint16, len(ib)/2)
			for k := range m.idx {
				m.idx[k] = binary.LittleEndian.Uint16(ib[2*k:])
			}
			out = append(out, m)
		}
	}
	return out, len(g.Meshes)
}

// ---- the pack

var rkDistantPins = map[string]apin{
	"Rocket_Trail_Loop_Distant_01_Wave": apin{rel: "Sound/Weapons/Projectiles/Rocket_Trail_Loop_Distant_01_Wave.wav"},
	"Projectile_Loop_Distant_01_Wave":   apin{rel: "Sound/Weapons/Projectiles/Projectile_Loop_Distant_01_Wave.wav"},
	"Rocket_Trail_Loop_Close_01_Wave":   apin{rel: "Sound/Weapons/Projectiles/Rocket_Trail_Loop_Close_01_Wave.wav"},
	"Projectile_Loop_Close_01_Wave":     apin{rel: "Sound/Weapons/Projectiles/Projectile_Loop_Close_01_Wave.wav"},
}

// rkLess is localeCompare for the file names of the pack: case-insensitive, '_' < '-' < '.' < digits < letters, lower case first on a tie.
func rkLess(x, y string) bool {
	w := func(c byte) int {
		switch {
		case c == '_':
			return 1
		case c == '-':
			return 2
		case c == '.':
			return 3
		case c >= '0' && c <= '9':
			return 10 + int(c-'0')
		case c >= 'a' && c <= 'z':
			return 100 + int(c-'a')
		case c >= 'A' && c <= 'Z':
			return 100 + int(c-'A')
		}
		return 50 + int(c)
	}
	lx, ly := len(x), len(y)
	for i := 0; i < lx && i < ly; i++ {
		if wx, wy := w(x[i]), w(y[i]); wx != wy {
			return wx < wy
		}
	}
	if lx != ly {
		return lx < ly
	}
	for i := 0; i < lx; i++ {
		if x[i] != y[i] {
			return x[i] > y[i] // lower case first
		}
	}
	return false
}

func buildRocket(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	outputs := map[string][]byte{}
	var inputs []rkInput
	var chain [][3]string
	input := func(path string, data []byte, out, note string) {
		inputs = append(inputs, rkInput{path, len(data), sha256Hex(data), out, note})
	}
	link := func(from, field, to string) { chain = append(chain, [3]string{from, field, to}) }

	// --- firing chain ---
	fby, _ := a.rkLoad("Objects/Weapons/Handheld/RU_at_RPG7/RU_at_RPG7_Firing.dbx")
	firingData := fby.first("GameSharedResources.WeaponFiringData")
	fn := fby.must(rkRef(sdFields(firingData)["PrimaryFire"]))
	F := sdFields(fn)
	link("RU_at_RPG7_Firing (WeaponFiringData)", "PrimaryFire", fn.Attrs["type"]+" "+fn.Attrs["guid"])
	shot := sdFields(F["Shot"])
	missile := fby.must(rkRef(shot["ProjectileData"]))
	M := sdFields(missile)
	link("FiringFunctionData", "Shot.ProjectileData", fmt.Sprintf("%s %s (%s)", missile.Attrs["type"], missile.Attrs["guid"], rkText(M["Name"])))
	if missile.Attrs["type"] != "GameSharedResources.MissileEntityData" {
		rkFail("projectile is not a MissileEntityData")
	}
	meshRef, trailRef := rkRef(M["Mesh"]), rkRef(M["TrailEffect"])
	link("MissileEntityData", "Mesh", meshRef)
	link("MissileEntityData", "TrailEffect", trailRef)
	link("MissileEntityData", "EngineEffect", rkRef(M["EngineEffect"]))
	link("MissileEntityData", "FlyBySound", rkRef(M["FlyBySound"]))
	link("MissileEntityData", "Explosion", rkRef(M["Explosion"])+" (RU_at_RPG7_Explosion; its DetonationEffect = FX_SoundOnly_S, served by the grenade-audio pack, not repeated)")
	fireFx := func(which string) []any {
		var out []any
		for _, c := range F[which].Children {
			f := sdFields(c)
			ref := rkRef(f["Effect"])
			out = append(out, om("effect", rkStrip(ref), "effectGuid", rkGuid(ref), "offset", rkVec3(f["Offset"]), "rotation", rkVec3(f["Rotation"]),
				"zoomOffset", rkVec3(f["ZoomOffset"]), "useZoomOffset", rkBool(f["UseZoomOffset"]), "zoomRotation", rkVec3(f["ZoomRotation"]),
				"useZoomRotation", rkBool(f["UseZoomRotation"]), "disableDuringZoom", rkBool(f["DisableDuringZoom"])))
		}
		return out
	}
	fire1p, fire3p := fireFx("FireEffects1p"), fireFx("FireEffects3p")
	launchFiles := map[string]bool{}
	for _, l := range [][]any{fire1p, fire3p} {
		for _, e := range l {
			v, _ := e.(*omap).get("effect")
			launchFiles[v.(string)] = true
		}
	}
	if len(launchFiles) != 1 {
		rkFail("expected one launch effect, got %d", len(launchFiles))
	}
	var launchRef string
	for k := range launchFiles {
		launchRef = k
	}
	link("FiringFunctionData", "FireEffects1p[0..1].Effect / FireEffects3p[0..1].Effect", launchRef)
	fireSoundRef := rkRef(F["FireSoundEffect"])
	link("FiringFunctionData", "FireSoundEffect", fireSoundRef)
	link("FiringFunctionData", "Shot.MuzzleExplosion", rkRef(shot["MuzzleExplosion"])+" (ExplosionEntityData, no effect, shockwave only)")
	if rkStrip(meshRef) != "objects/weapons/projectiles/ru_at_rpg7/ru_at_rpg7_projectile_mesh" || rkStrip(trailRef) != "fx/weapons/trails/fx_trail_antitank" {
		rkFail("dbx chain: unexpected mesh / trail")
	}

	// --- mesh ---
	const meshStem = "Objects/Weapons/Projectiles/RU_at_RPG7/RU_at_RPG7_Projectile_Mesh"
	mby, _ := a.rkLoad(meshStem + ".dbx")
	meshAsset := mby.by[strings.ToLower(rkGuid(meshRef))]
	if meshAsset == nil || meshAsset.Attrs["type"] != "Render.RigidMeshAsset" || rkText(sdFields(meshAsset)["Name"]) != meshStem {
		rkFail("dbx: %s.dbx is not the referenced mesh", meshStem)
	}
	lodCount := rkInt(sdFields(meshAsset)["LodCount"])
	shaderSet := mby.first("Render.MeshShaderSetAsset")
	type shaderRef struct{ name, shader string }
	var shaderRefs []shaderRef
	var shaderTxt []string
	for _, c := range sdFields(shaderSet)["SurfaceShaders"].Children {
		f := sdFields(c)
		shaderRefs = append(shaderRefs, shaderRef{rkText(f["Name"]), rkStrip(rkRef(f["Shader"]))})
		shaderTxt = append(shaderTxt, shaderRefs[len(shaderRefs)-1].name+" -> "+shaderRefs[len(shaderRefs)-1].shader)
	}
	link("RigidMeshAsset", "ShaderSets[0] (MeshShaderSetAsset).SurfaceShaders", strings.Join(shaderTxt, "; "))
	glbData := a.meshGLB(meshStem)
	mesh := glbMesh(glbData)
	input("meshes/"+meshStem+".glb", glbData, "rocket.json / rocket.bin", "Render.RigidMeshAsset RU_at_RPG7_Projectile_Mesh")
	if mesh.gamePath != meshStem {
		rkFail("glb: wrong asset")
	}
	nv, ni := len(mesh.pos)/3, len(mesh.idx)
	for _, v := range mesh.idx {
		if int(v) >= nv {
			rkFail("glb: index out of range")
		}
	}
	if ni%3 != 0 || len(mesh.nrm) != nv*3 || len(mesh.uv) != nv*2 {
		rkFail("glb: inconsistent counts")
	}
	inf := math.Inf(1)
	bounds := [6]float64{inf, inf, inf, -inf, -inf, -inf}
	for i := 0; i < len(mesh.pos); i += 3 {
		for c := 0; c < 3; c++ {
			v := float64(mesh.pos[i+c])
			bounds[c], bounds[3+c] = math.Min(bounds[c], v), math.Max(bounds[3+c], v)
		}
	}
	uvb := [4]float64{inf, inf, -inf, -inf}
	for i := 0; i < len(mesh.uv); i += 2 {
		u, v := float64(mesh.uv[i]), float64(mesh.uv[i+1])
		uvb[0], uvb[1], uvb[2], uvb[3] = math.Min(uvb[0], u), math.Min(uvb[1], v), math.Max(uvb[2], u), math.Max(uvb[3], v)
	}
	radius := func(z0 float64) float64 {
		r := 0.0
		for i := 0; i < len(mesh.pos); i += 3 {
			if z := float64(mesh.pos[i+2]); z >= z0 && z < z0+0.05 {
				r = math.Max(r, math.Hypot(float64(mesh.pos[i]), float64(mesh.pos[i+1])))
			}
		}
		return r6(r)
	}
	finZ, bulgeZ := 0.0, 0.45
	for k := 0; k < 19; k++ {
		if z := float64(k) * 0.05; radius(z) > radius(finZ) {
			finZ = z
		}
	}
	for k := 0; k < 19; k++ {
		if z := float64(k) * 0.05; z > 0.4 && radius(z) > radius(bulgeZ) {
			bulgeZ = z
		}
	}
	var bin []byte
	for _, f := range [][]float32{mesh.pos, mesh.nrm, mesh.uv} {
		for _, v := range f {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
		}
	}
	for _, v := range mesh.idx {
		bin = binary.LittleEndian.AppendUint16(bin, v)
	}
	bnd, uvr := make([]any, 6), make([]any, 4)
	for i := range bnd {
		bnd[i] = r6(bounds[i])
	}
	for i := range uvr {
		uvr[i] = r6(uvb[i])
	}
	model := om("vertices", nv, "indices", ni, "triangles", ni/3, "positionOffset", 0, "normalOffset", nv*12, "uvOffset", nv*24, "indexOffset", nv*32, "bounds", bnd, "uvBounds", uvr)
	if len(bin) != nv*32+ni*2 {
		rkFail("bin layout")
	}
	type tex struct {
		name, sampler, logical, path string
		copy                         bool
		existing, note               string
	}
	texs := []tex{
		{"OcRGB_RPG7.dds", "sampler_Texture", "Textures/_Weapons/OcRGB_RPG7", "Textures/_Weapons/OcRGB_RPG7", true, "", ""},
		{"BrushedMetal.dds", "sampler_Texture7", "Textures/Metal/BrushedMetal", "Textures/Metal/BrushedMetal", true, "", ""},
		{"DirtMaskRGB.dds", "sampler_Texture6", "Textures/Vehicles/Dirt/DirtMaskRGB", "Textures/Vehicles/Dirt/DirtMaskRGB", true, "", ""},
		{"Nm_General_004.dds", "sampler_Texture15", "Textures/_GENERAL/Nm_General_004", "Textures/_GENERAL/Nm_General_004", false, "fpp/c4_detonator/Nm_General_004.dds", ""},
		{"EnvMap_Color01", "sampler_Texture4", "Textures/_ATLAS/EnvMap_Color01", "Textures/_ATLAS/EnvMap_Color01", false, "fpp-textures/EnvMap_Color01.bin", "cube, mip 1 decoded to RGBA8 by the fpp-textures step; not read here"},
	}
	texFiles, texRefs := []any{}, []any{}
	for _, t := range texs {
		d, err := a.texDDS(t.path)
		if err != nil {
			return nil, err
		}
		if t.copy {
			outputs[t.name] = d
			texFiles = append(texFiles, om("name", t.name, "bytes", len(d), "sha256", sha256Hex(d)))
			input("textures/"+t.path+".dds", d, t.name, "")
			texRefs = append(texRefs, om("sampler", t.sampler, "logical", t.logical, "file", t.name))
			continue
		}
		if strings.HasSuffix(t.existing, ".dds") {
			input("textures/"+t.path+".dds", d, "(reference) "+t.existing, "byte-identical to the served copy")
			if have, err := os.ReadFile(filepath.Join(a.out, "common", filepath.FromSlash(t.existing))); err == nil && string(have) != string(d) {
				rkFail("%s differs from the game texture %s", t.existing, t.logical)
			}
		}
		note := t.note
		if note == "" {
			note = "byte-identical to the export file; not copied (already served)"
		}
		texRefs = append(texRefs, om("sampler", t.sampler, "logical", t.logical, "existingPack", t.existing, "note", note))
	}
	_ = shaderSet
	rocketBin := bin
	outputs["rocket.bin"] = rocketBin
	rocketJSON := om("version", 1, "name", "RU_at_RPG7_Projectile_Mesh", "assetGuid", meshAsset.Attrs["guid"], "source", "meshes/"+meshStem+".glb",
		"coordinates", fmt.Sprintf("metres, Y up, game frame as exported (no recentring, no axis swap); origin = the original model origin; LOD0 only (the dbx LodCount is %d, the glb has one LOD), the ZOnly primitive is dropped", lodCount),
		"axis", om("forward", "+Z", "up", "+Y", "note", fmt.Sprintf("the rocket flies along +Z (also the Shot.InitialDirection of the weapon, +Z). Nose at the max-Z end (z %s, radius %s); warhead bulge around z %s (radius %s); motor tube radius %s; the fins are the widest part around z %s (radius %s); the tail / nozzle is at min Z (z %s). Rotationally symmetric about Z up to the fin pattern.",
			jsNum(bnd[5].(float64)), jsNum(radius(0.85)), jsNum(r6(bulgeZ)), jsNum(radius(bulgeZ)), jsNum(radius(0.3)), jsNum(r6(finZ)), jsNum(radius(finZ)), jsNum(bnd[2].(float64)))),
		"uv", "uv0 (TEXCOORD_0) exactly as exported (glTF top-left, v down); NOT flipped (same convention as data/common/gadgets); v exceeds 1 up to "+jsNum(uvr[3].(float64))+" (wrapping)",
		"layout", "bin = float32 positions (3/vertex), float32 normals (3/vertex, unit), float32 uv0 (2/vertex), uint16 indices, little endian, 4-byte aligned by construction",
		"model", model,
		"material", om("name", shaderRefs[0].name, "shader", shaderRefs[0].shader, "note", "one material, one surface shader (BrushedMetal2). It has NO diffuse / albedo texture: the colour comes from the shader program (not decoded here (unverified)) that samples the textures below.", "textures", texRefs),
		"subset", mesh.subset, "files", append([]any{om("name", "rocket.bin", "bytes", len(bin), "sha256", sha256Hex(bin))}, texFiles...))
	outputs["rocket.json"] = []byte(jsStringify(rocketJSON, 1) + "\n")

	// --- effects ---
	trailFx := a.effectOf("FX/Weapons/Trails/FX_Trail_AntiTank.dbx", "antiTankTrail", &inputs, "trail.json")
	if !strings.HasPrefix(strings.ToLower("FX/Weapons/Trails/FX_Trail_AntiTank"), rkStrip(trailRef)) || !strings.EqualFold(rkGuid(trailRef), trailFx.guid) {
		rkFail("trail effect mismatch")
	}
	launchFx := a.effectOf("FX/Weapons/MuzzleFlashes/Specific/FX_Muzz_RocketLauncher.dbx", "rocketLauncherMuzzle", &inputs, "launch.json")
	if launchRef != strings.ToLower(launchFx.name) || !strings.EqualFold(rkGuid(rkRef(sdFields(F["FireEffects1p"].Children[0])["Effect"])), launchFx.guid) {
		rkFail("launch effect mismatch")
	}
	// the dbx files of the two effects were added before their emitters; the JS order is effect file, then each emitter file
	// cross-check of the local projection copy against b2Emitter on an emitter both can do
	{
		by, _ := a.rkLoad("FX/Weapons/Trails/FX_Trail_AntiTank.dbx")
		e := by.first("Emitter.EmitterEntityData")
		l, err1 := a.emitterLocal(e)
		g, err2 := a.b2Emitter(e)
		if err1 != nil || err2 != nil || jsStringify(l, 1) != jsStringify(g, 1) {
			rkFail("local emitter projection drifted from b2Emitter")
		}
	}
	link("FX_Trail_AntiTank (EffectAsset)", "Object -> Components", rkEmitterNames(trailFx)+" + SoundEntityData -> "+rkSoundNames(trailFx))
	link("FX_Muzz_RocketLauncher (EffectAsset)", "Object -> Components", rkEmitterNames(launchFx))
	emitterNote := "Same projection as data/common/launcher-audio/trail.json: template + processors.<Name> scalars + evaluators; plus entityTransform (the component Transform of the emitter inside the effect: right / up / forward rows + translation, metres) and soundEntities. Particle textures are sub-regions (textureOrigin / animationStep) of data/common/fx/emittertexturealpha.dds (normal maps: fx/emittertexturenormals_rgba.dds), not copied here."
	effFile := func(ef *rkEffect, key string) []byte {
		return []byte(jsStringify(om("version", 1, "note", emitterNote, "atlas", "fx/emittertexturealpha.dds", "logicalTextures", rkAtlasNames(ef), "effects", om(key, ef.o)), 1) + "\n")
	}
	outputs["trail.json"] = effFile(trailFx, "antiTankTrail")
	outputs["launch.json"] = effFile(launchFx, "rocketLauncherMuzzle")

	// --- sound: Rocket_Projectile (the trail's SoundEntity) ---
	if len(trailFx.sounds) != 1 || trailFx.sounds[0].template != "sound/weapons/projectiles/rocket_projectile" {
		rkFail("trail sound entity")
	}
	snd := trailFx.sounds[0]
	sby, _ := a.rkLoad("Sound/Weapons/Projectiles/Rocket_Projectile.dbx")
	tmpl := sby.must(snd.guid)
	T := sdFields(tmpl)
	if tmpl.Attrs["type"] != "Audio.SoundTemplate" || rkText(T["Name"]) != "Sound/Weapons/Projectiles/Rocket_Projectile" {
		rkFail("sound template")
	}
	type sampler struct {
		name  string
		group map[string]*sdNode
	}
	var samplers []sampler
	for _, r := range sdRefList(T["Nodes"]) {
		n := sby.must(r)
		if n.Attrs["type"] != "Audio.SamplerNode" {
			continue
		}
		nf := sdFields(n)
		samplers = append(samplers, sampler{rkText(nf["Name"]), sdFields(sby.must(nf["Groups"].Children[0].Attrs["ref"]))})
	}
	type flightWave struct {
		wave, file, loop string
		basePitch        float64
		seconds          float64
		data             []byte
		info             waveInfo
	}
	flight := map[string][]*flightWave{}
	for _, s := range samplers {
		role := "close"
		if strings.Contains(strings.ToLower(s.name), "distant") {
			role = "distant"
		}
		for _, i := range s.group["WaveMap"].Children {
			e := sdFields(sby.must(i.Attrs["ref"]))
			wref := rkRef(e["Wave"])
			wave := rkWaveTail.FindStringSubmatch(wref)[1]
			link(fmt.Sprintf("Rocket_Projectile sampler %q", s.name), fmt.Sprintf("WaveMap[].Wave (loop %s, basePitch %s)", rkText(e["Loop"]), jsNum(rkNum(e["BasePitch"]))), wref)
			flight[role] = append(flight[role], &flightWave{wave: wave, loop: rkText(e["Loop"]), basePitch: rkNum(e["BasePitch"])})
		}
	}
	flightRel := map[string]string{}
	for _, role := range []string{"close", "distant"} {
		for _, w := range flight[role] {
			var pin apin
			found := false
			for base, p := range rkDistantPins {
				if strings.ToLower(base) == w.wave {
					pin, w.file, found = p, base+".wav", true
				}
			}
			if !found {
				rkFail("unexpected flight wave %s", w.wave)
			}
			data, winfo, err := a.decodeWaveToWav(pin.rel)
			if err != nil {
				return nil, err
			}
			sec, err := wavSeconds(data, w.file)
			if err != nil {
				return nil, err
			}
			w.seconds, w.data, w.info = sec.seconds, data, winfo
			flightRel[w.file] = pin.rel
			out := w.file
			if role == "close" {
				out = "(reference) launcher-audio/" + w.file
			}
			input("sound/wav/"+pin.rel, data, out, "")
			if role == "distant" {
				outputs[w.file] = data
			} else if have, err := os.ReadFile(filepath.Join(a.out, "common", "launcher-audio", w.file)); err == nil && string(have) != string(data) {
				rkFail("launcher-audio/%s differs from the game WAV", w.file)
			}
		}
	}
	// flight.json: the flight loop waves with the shared loop fields (sound stage S1; the pack has no manifest.json since the unread manifests were dropped)
	flightJSON := om("version", 1, "note", "RU_at_RPG7 projectile flight loops (Rocket_Projectile sampler groups Rocket trail close / Distant). The close waves are byte copies of common/launcher-audio; the distant ones are in this folder.")
	for _, role := range []string{"close", "distant"} {
		rows := []any{}
		for _, w := range flight[role] {
			o := om("file", w.file, "seconds", w.seconds, "basePitch", w.basePitch)
			if err := a.setLoopFields(o, flightRel[w.file], &w.info); err != nil {
				return nil, err
			}
			rows = append(rows, o)
		}
		flightJSON.set(role, rows)
	}
	outputs["flight.json"] = []byte(jsStringify(flightJSON, 1) + "\n")
	link("FX_Trail_AntiTank", "SoundEntityData.SoundTemplate", snd.template)

	// --- fire sound (FireSoundEffect of the firing function) ---
	fdoc, _ := a.rkLoad("Effects/Weapons/SoundEffects/RU_at_RPG7_Fire_Sound.dbx")
	fasset := fdoc.first("Entity.EffectAsset")
	if !strings.EqualFold(rkGuid(fireSoundRef), fasset.Attrs["guid"]) {
		rkFail("fire sound effect mismatch")
	}
	froot := fdoc.must(rkRef(sdFields(fasset)["Object"]))
	var fireSounds []rkSound
	for _, r := range sdRefList(sdFields(froot)["Components"]) {
		e := sdFields(fdoc.must(r))
		sr := rkRef(e["SoundTemplate"])
		s := rkSound{rkStrip(sr), rkGuid(sr), rkInt(e["MaxInstanceCount"])}
		fireSounds = append(fireSounds, s)
		link("RU_at_RPG7_Fire_Sound (EffectAsset)", "Components[].SoundTemplate", fmt.Sprintf("%s (maxInstanceCount %d)", s.template, s.max))
	}
	var fireT *rkSound
	for i := range fireSounds {
		if fireSounds[i].template == "sound/weapons/handheld/ru_at_rpg7/ru_at_rpg_fire" {
			fireT = &fireSounds[i]
		}
	}
	if fireT == nil {
		rkFail("RU_at_RPG_fire not referenced")
	}
	fby2, _ := a.rkLoad("Sound/Weapons/Handheld/RU_at_RPG7/RU_at_RPG_fire.dbx")
	FT := sdFields(fby2.must(fireT.guid))
	if rkText(FT["Name"]) != "Sound/Weapons/Handheld/RU_at_RPG7/RU_at_RPG_fire" {
		rkFail("fire template")
	}
	var waveRefs []string
	seenRef := map[string]bool{}
	for _, n := range fby2.ofType("Audio.SamplerWaveMapEntry") {
		r := sdRefOf(sdFields(n)["Wave"])
		if i := strings.Index(r, "sound/"); i >= 0 && !seenRef[r[i:]] {
			seenRef[r[i:]] = true
			waveRefs = append(waveRefs, rkStrip(r[i:]))
		}
	}
	for _, w := range waveRefs {
		link("RU_at_RPG_fire", "SamplerWaveMapEntry.Wave", w)
	}
	const closeRef = "sound/weapons/handheld/ru_at_rpg7/rpg-7_fire_close_1_wave"
	var other []string
	hasClose := false
	for _, w := range waveRefs {
		if w == closeRef {
			hasClose = true
		} else {
			other = append(other, w)
		}
	}
	if !hasClose {
		rkFail("RPG-7_fire_close_1_Wave not referenced")
	}
	const fireRel = "Sound/Weapons/Handheld/RU_at_RPG7/RPG-7_fire_close_1_Wave.wav"
	fsrc, err := a.prepare([]apin{{rel: fireRel}})
	if err != nil {
		return nil, err
	}
	fireName := opusOf(baseOf(fireRel))
	outputs[fireName] = fsrc[0].opus
	input("sound/wav/"+fireRel, fsrc[0].wav, fireName, "")
	if _, err := wavSeconds(fsrc[0].wav, fireName); err != nil {
		return nil, err
	}

	var missing []string
	if rkRef(M["EngineEffect"]) == "null" {
		missing = append(missing, "MissileEntityData.EngineEffect = null (no engine effect is referenced; the trail effect carries the visuals)")
	}
	if rkRef(M["FlyBySound"]) == "null" {
		missing = append(missing, "MissileEntityData.FlyBySound = null (no fly-by sound)")
	}
	if rkRef(F["ProjectileFireSound"]) == "null" {
		missing = append(missing, "FiringFunctionData.ProjectileFireSound = null")
	}
	missing = append(missing, "the mesh has no diffuse / albedo texture: the surface shader BrushedMetal2 composes the colour (textures listed in rocket.json material.textures); the shader program is not decoded here")

	var names []string
	for n := range outputs {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return rkLess(names[i], names[j]) })
	nFiles, total := 0, 0
	for _, n := range names {
		nFiles++
		total += len(outputs[n])
	}

	var chainRows, inRows, missRows []string
	for _, c := range chain {
		chainRows = append(chainRows, fmt.Sprintf("| %s | %s | %s |", c[0], c[1], c[2]))
	}
	for _, v := range inputs {
		n := ""
		if v.note != "" {
			n = " (" + v.note + ")"
		}
		inRows = append(inRows, fmt.Sprintf("| §%s§ | %d | §%s§ | %s%s |", v.path, v.bytes, v.sha, v.out, n))
	}
	for _, m := range missing {
		missRows = append(missRows, "- "+m)
	}
	prov := bt(fmt.Sprintf(`# rocket pack provenance (R6b)

Derived. Regenerate: §bc2export audio --only rocket§ (bc2-exporter). Reason: presentation of the RU_at_RPG7 rocket (mesh, trail, launch effect, flight loop, fire sound).
Served at /map/rocket/ by the generic pack loader. %d files, %d bytes. Sources: the game archives (paths below are those of the same files in the export tree; the mesh GLB is made in memory).

## Reference chain (field -> target), walked from the dbx; every baked asset comes from here

| from | field | target |
|---|---|---|
%s

## Inputs

| input (read-only) | bytes | sha256 | output |
|---|---|---|---|
%s

Projections (not byte copies): rocket.json / rocket.bin (glb geometry), trail.json, launch.json (dbx emitter projection).

## Not available / not extracted
%s
- fire sound: distant / LFE / reflection layers and crossfades are not baked.
- flight sound: close / distant mix curve (Crossfader2 / Physics wiring) not extracted.

`, nFiles, total, strings.Join(chainRows, "\n"), strings.Join(inRows, "\n"), strings.Join(missRows, "\n")))
	dir := audioDir("rocket")
	for _, n := range names {
		files = append(files, audioFile{dir + "/" + n, outputs[n]})
	}
	files = append(files, audioFile{"common/PROVENANCE-rocket.md", []byte(prov)})
	return files, nil
}

func rkEmitterNames(ef *rkEffect) string {
	var n []string
	for _, e := range ef.emitters {
		v, _ := e.get("name")
		n = append(n, v.(string))
	}
	return strings.Join(n, ", ")
}

func rkSoundNames(ef *rkEffect) string {
	var n []string
	for _, s := range ef.sounds {
		n = append(n, s.template)
	}
	return strings.Join(n, ", ")
}

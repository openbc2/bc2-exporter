package main

// bc2export collpack: the collision pack data/<map>/collision-pack.bin, a byte-identical port of the JS builder
// (the earlier browser prototype bvh.js, hull.js, shared/collision/pack.js). The report, provenance,
// the physics cross-check and the triangle truth gate stay in JS. Inputs: the export tree (level.json, dbx, raw Havok
// packfiles, terrain) under --fe (default <out>/fe/<map>). Output: <out>/<map>/collision-pack.bin.

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type cpMapSource struct {
	level, materialsDbx, heightfield string
	composites                       []int // placement source kinds that have a composite (informational)
}

var cpMapSources = map[string]cpMapSource{
	"arica":              {"MP_006CQ", "dbx/levels/mp_006cq/Materials_Win32.dbx.json", "MP_006.Heightfield-000.u16", []int{1, 2, 3, 4}},
	"oasis":              {"BC1_Oasis_CQ", "dbx/levels/bc1_oasis_cq/materials_win32.dbx.json", "BC1_Oasis.Heightfield-000.u16", []int{1, 2, 3, 4}},
	"mp_004":             {"MP_004", "dbx/levels/MP_004/Materials_Win32.dbx.json", "MP_004.Heightfield-000.u16", []int{1, 2, 3}},
	"nam_mp_002cq":       {"NAM_MP_002CQ", "dbx/levels/NAM_MP_002CQ/materials_win32.dbx.json", "NAM_MP_002R.Heightfield-000.u16", []int{1, 2, 3}},
	"mp_001":             {"MP_001", "dbx/levels/MP_001/Materials_Win32.dbx.json", "MP_001.Heightfield-000.u16", []int{1, 2, 3, 4}},
	"mp_007":             {"MP_007", "dbx/levels/MP_007/Materials_Win32.dbx.json", "MP_007.Heightfield-000.u16", []int{1, 2, 3, 4}},
	"mp_002":             {"MP_002", "dbx/levels/MP_002/Materials_Win32.dbx.json", "MP_002.Heightfield-000.u16", []int{1, 2, 3}},
	"mp_005":             {"MP_005", "dbx/levels/MP_005/Materials_Win32.dbx.json", "MP_005.Heightfield-000.u16", []int{1, 2, 3, 4}},
	"mp_003":             {"MP_003", "dbx/levels/MP_003/Materials_Win32.dbx.json", "MP_003.Heightfield-000.u16", []int{1, 2}},
	"mp_009cq":           {"MP_009CQ", "dbx/levels/mp_009cq/materials_win32.dbx.json", "MP_009.Heightfield-000.u16", []int{1, 2, 3}},
	"mp_012cq":           {"MP_012CQ", "dbx/levels/mp_012CQ/materials_win32.dbx.json", "MP_012.Heightfield-000.u16", []int{1, 2, 3, 4}},
	"mp_008":             {"MP_008", "dbx/levels/MP_008/materials_win32.dbx.json", "MP_008.Heightfield-000.u16", []int{1, 2, 3, 4}},
	"mp_sp_005cq":        {"MP_SP_005CQ", "dbx/levels/mp_sp_005cq/materials_win32.dbx.json", "SP_005.Heightfield-000.u16", []int{1, 2, 3}},
	"bc1_harvest_day_cq": {"BC1_Harvest_Day_CQ", "dbx/levels/bc1_harvest_day_cq/materials_win32.dbx.json", "BC1_Harvest_Day.Heightfield-000.u16", []int{1, 2, 3}},
	"nam_mp_003cq":       {"NAM_MP_003CQ", "dbx/levels/nam_mp_003cq/materials_win32.dbx.json", "NAM_MP_003.Heightfield-000.u16", []int{1, 2, 3}},
}

var cpSourceKind = map[string]int{"reference": 0, "StaticModelGroupEntityData": 1, "ForestEntityData": 2, "MiddlegrowthModelGroupEntityData": 3, "RigidModelGroupEntityData": 4}
var cpEntityKinds = []string{"Static", "Dynamic", "Ladder", "Fence", "Rigid", "Middlegrowth", "Banger"}

const (
	cpGarbage    = float64(float32(-431602080))
	cpBlk        = 16
	cpTlasLeaf   = 2
	cpBvhLeaf    = 4
	cpPackSchema = 2
)

func runCollPack(args []string) error {
	fs := flag.NewFlagSet("collpack", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id: arica, oasis, mp_004, nam_mp_002cq, mp_001, mp_007, mp_002")
	out := fs.String("out", "", "data root; writes <out>/<map>/collision-pack.bin")
	fe := fs.String("fe", "", "export tree root (default <out>/fe/<map>)")
	bullet := fs.String("bullet-set", "e", "e | e+h")
	soldier := fs.String("soldier-set", "h+c", "h+c | e+c")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	root := *fe
	if root == "" {
		root = filepath.Join(*out, "fe", *mapName)
	}
	t0 := time.Now()
	bytesOut, summary, err := cpBuildPack(*mapName, root, *bullet, *soldier)
	if err != nil {
		return fmt.Errorf("collision pack is not usable: %v", err)
	}
	dir := filepath.Join(*out, *mapName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f := filepath.Join(dir, "collision-pack.bin")
	tmp := fmt.Sprintf("%s.%d.tmp", f, os.Getpid())
	if err := os.WriteFile(tmp, bytesOut, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, f); err != nil {
		os.Remove(tmp)
		return err
	}
	fmt.Printf("wrote %s: %d bytes; %s; %d ms\n", f, len(bytesOut), summary, time.Since(t0).Milliseconds())
	return nil
}

// ---- JSON inputs ------------------------------------------------------------------------------------------------

type cpPlacement struct {
	Guid      string    `json:"guid"`
	Source    string    `json:"source"`
	Matrix    []float64 `json:"matrix"`
	Blueprint string    `json:"blueprint"`
	Label     string    `json:"label"`
}

type cpTile struct {
	File       string    `json:"file"`
	Resolution int       `json:"resolution"`
	WorldMin   []float64 `json:"world_min_m"`
	WorldMax   []float64 `json:"world_max_m"`
	CellM      []float64 `json:"cell_m"`
	SampleMin  int       `json:"sample_min"`
	SampleMax  int       `json:"sample_max"`
}

var cpGuidRe = regexp.MustCompile(`^([0-9A-Fa-f]{8})-([0-9A-Fa-f]{4})-([0-9A-Fa-f]{4})-([0-9A-Fa-f]{4})-([0-9A-Fa-f]{12})(?:-(\d{1,10}))?$`)

type cpGuid struct {
	hex       string
	suffix    int64 // -1 = none
	hasSuffix bool
}

func cpParseGuid(text string) cpGuid {
	m := cpGuidRe.FindStringSubmatch(text)
	if m == nil {
		cpFail("bad placement guid %s", text)
	}
	g := cpGuid{hex: strings.ToLower(m[1] + m[2] + m[3] + m[4] + m[5]), suffix: -1}
	if m[6] != "" {
		v, _ := strconv.ParseInt(m[6], 10, 64)
		if v > 0xffffffff {
			cpFail("guid suffix too large %s", text)
		}
		g.suffix, g.hasSuffix = v, true
	}
	return g
}

// ---- materials --------------------------------------------------------------------------------------------------

type cpMaterial struct {
	name, category                                                          string
	hash                                                                    uint32
	penetrable, clientDestructible, seeThrough, noCollision, noCollisionCmb bool
}

type cpMaterials struct {
	list   []cpMaterial
	byHash map[uint32]int
}

func cpLoadMaterials(src *cpSources, ms cpMapSource) *cpMaterials {
	idx := cpIndexPartition(src.need(ms.materialsDbx))
	grid := idx.primary
	items, ok := grid.items("Materials")
	if !ok {
		cpFail("no Materials array")
	}
	mats := &cpMaterials{byHash: map[uint32]int{}}
	for _, it := range items {
		g := strings.ToLower(it.attr("ref"))
		m := idx.byGuid[g]
		if m == nil || m.attr("type") != "Entity.MaterialData" {
			cpFail("material %s missing", g)
		}
		name := m.mustText("Name")
		hash := uint32(m.i32Of("Hash"))
		if cpNameHash(name) != hash {
			cpFail("material %s: Hash field is not the name hash", name)
		}
		mats.list = append(mats.list, cpMaterial{name: name, hash: hash, category: m.mustText("Category"), penetrable: m.boolOf("Penetrable"),
			clientDestructible: m.boolOf("ClientDestructible"), seeThrough: m.boolOf("SeeThrough"), noCollision: m.boolOf("NoCollisionResponse"), noCollisionCmb: m.boolOf("NoCollisionResponseCombined")})
	}
	for i, m := range mats.list {
		if _, dup := mats.byHash[m.hash]; dup {
			cpFail("two materials share hash %d", m.hash)
		}
		mats.byHash[m.hash] = i
	}
	// The Bullet x <material> damage rows (MaterialRelations) are a rule table: since 2026-11-24 they live in the game's code
	// (the earlier browser prototype), the pack carries only the materials.
	return mats
}

// ---- blueprints -------------------------------------------------------------------------------------------------

type cpComp struct {
	name   string
	states []cpState
}

type cpBlueprint struct {
	cls        string // ok, nophys, fail
	reason     string
	assetPath  string
	entityType string
	comps      []cpComp
}

var cpAssetGuidRe = regexp.MustCompile(`/[0-9a-fA-F-]{36}$`)

func cpResolveBlueprint(src *cpSources, bp string) *cpBlueprint {
	data, ok := src.find("dbx/" + bp + ".dbx.json")
	if !ok {
		return &cpBlueprint{cls: "fail", reason: "blueprint dbx missing: " + bp}
	}
	idx := cpIndexPartition(data)
	objRef, st := idx.primary.ref("Object")
	if st != 2 {
		return &cpBlueprint{cls: "fail", reason: "blueprint has no Object"}
	}
	obj := idx.byGuid[strings.ToLower(objRef)]
	if obj == nil {
		return &cpBlueprint{cls: "fail", reason: "blueprint Object not in its partition"}
	}
	pd, pst := obj.ref("PhysicsData")
	if pst == 0 && obj.attr("type") == "WorldRender.RigidMeshEntityData" {
		return &cpBlueprint{cls: "nophys", reason: "render-only entity"}
	}
	if pst == 0 {
		return &cpBlueprint{cls: "fail", reason: obj.attr("type") + " has no PhysicsData field"}
	}
	entityType := strings.TrimPrefix(obj.attr("type"), "GameSharedResources.")
	if pst == 1 {
		return &cpBlueprint{cls: "nophys", reason: entityType + ".PhysicsData = null", entityType: entityType}
	}
	pe := idx.byGuid[strings.ToLower(pd)]
	if pe == nil || pe.attr("type") != "Physics.PhysicsEntityData" {
		return &cpBlueprint{cls: "fail", reason: "PhysicsData does not resolve to a PhysicsEntityData in the partition"}
	}
	asset, ast := pe.ref("Asset")
	if ast != 2 {
		return &cpBlueprint{cls: "fail", reason: "PhysicsEntityData.Asset is null"}
	}
	assetPath := strings.ToLower(cpAssetGuidRe.ReplaceAllString(asset, ""))
	if assetPath == strings.ToLower(asset) {
		cpFail("asset ref without guid: %s", asset)
	}
	var comps []cpComp
	for _, inst := range idx.ordered {
		if inst.attr("type") != "GameSharedResources.PartComponentData" {
			continue
		}
		var states []cpState
		hs, _ := inst.items("HealthStates")
		for _, i := range hs {
			s := idx.byGuid[strings.ToLower(i.attr("ref"))]
			if s == nil || (s.attr("type") != "GameSharedResources.HealthStateData" && s.attr("type") != "GameSharedResources.TreeHealthStateData") {
				cpFail("%s: health state %s is not a (Tree)HealthStateData", bp, i.attr("ref"))
			}
			states = append(states, cpState{health: cpF32Short(s.f32Of("Health")), mesh: s.mustText("MeshName")})
		}
		comps = append(comps, cpComp{name: inst.mustText("Name"), states: states})
	}
	sort.SliceStable(comps, func(i, j int) bool { return cpCmp(comps[i].name, comps[j].name) < 0 })
	return &cpBlueprint{cls: "ok", assetPath: assetPath, entityType: entityType, comps: comps}
}

func cpCompsKey(comps []cpComp) string {
	arr := []any{}
	for _, c := range comps {
		st := []any{}
		for _, s := range c.states {
			st = append(st, map[string]any{"health": s.health, "mesh": s.mesh})
		}
		arr = append(arr, map[string]any{"name": c.name, "states": st})
	}
	return cpCanonical(arr)
}

// cpPartStates: initialOn and the states naming each part (deduped by comp/health/mesh, in order).
func cpPartStates(partNames []string, comps []cpComp) (initialOn []bool, states [][]cpState) {
	lower := make([]string, len(partNames))
	for i, n := range partNames {
		lower[i] = strings.ToLower(n)
	}
	indexOf := func(mesh string) int {
		l := strings.ToLower(mesh)
		for i, n := range lower {
			if n == l {
				return i
			}
		}
		return -1
	}
	refs := make([][]cpState, len(partNames))
	topNamed := map[int]bool{}
	for _, c := range comps {
		top := math.Inf(-1)
		for _, s := range c.states {
			if s.health > top {
				top = s.health
			}
		}
		for _, s := range c.states {
			if s.mesh == "" {
				continue
			}
			i := indexOf(s.mesh)
			if i < 0 {
				continue
			}
			if s.health == top {
				topNamed[i] = true
			}
		}
		for _, s := range c.states {
			i := -1
			if s.mesh != "" {
				i = indexOf(s.mesh)
			}
			if i >= 0 {
				for _, t := range c.states {
					refs[i] = append(refs[i], cpState{comp: c.name, health: t.health, mesh: t.mesh})
				}
			}
		}
	}
	initialOn = make([]bool, len(partNames))
	states = make([][]cpState, len(partNames))
	for i := range partNames {
		if len(refs[i]) == 0 {
			initialOn[i] = true
		} else {
			initialOn[i] = topNamed[i]
		}
		seen := map[cpState]bool{}
		for _, s := range refs[i] {
			if !seen[s] {
				seen[s] = true
				states[i] = append(states[i], s)
			}
		}
	}
	return
}

func cpEntityKind(entityType string) int {
	if !strings.HasSuffix(entityType, "EntityData") {
		return -1
	}
	base := strings.TrimSuffix(entityType, "EntityData")
	if strings.HasSuffix(base, "Model") && len(base) > len("Model") {
		base = strings.TrimSuffix(base, "Model")
	}
	if base == "" {
		return -1
	}
	for _, c := range base {
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
			return -1
		}
	}
	for i, k := range cpEntityKinds {
		if k == base {
			return i
		}
	}
	return -1
}

// ---- GLB water --------------------------------------------------------------------------------------------------

func cpReadWater(glb []byte) ([]float32, []uint32) {
	le := binary.LittleEndian
	if len(glb) < 20 || le.Uint32(glb[0:]) != 0x46546c67 {
		cpFail("not a GLB")
	}
	jl := int(le.Uint32(glb[12:]))
	if le.Uint32(glb[16:]) != 0x4e4f534a {
		cpFail("first chunk is not JSON")
	}
	var g struct {
		Scene  *int `json:"scene"`
		Scenes []struct {
			Nodes []int `json:"nodes"`
		} `json:"scenes"`
		Nodes []struct {
			Mesh     *int  `json:"mesh"`
			Children []int `json:"children"`
		} `json:"nodes"`
		Meshes []struct {
			Primitives []struct {
				Mode       *int           `json:"mode"`
				Indices    *int           `json:"indices"`
				Attributes map[string]int `json:"attributes"`
			} `json:"primitives"`
		} `json:"meshes"`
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
	}
	if err := json.Unmarshal(glb[20:20+jl], &g); err != nil {
		cpFail("glb json: %v", err)
	}
	binStart := 20 + jl + 8
	if le.Uint32(glb[20+jl+4:]) != 0x004e4942 {
		cpFail("second chunk is not BIN")
	}
	bin := glb[binStart:]
	acc := func(i int) (comp int, count int, off int, ct int) {
		a := g.Accessors[i]
		bv := g.BufferViews[a.BufferView]
		comps := 1
		if a.Type == "VEC3" {
			comps = 3
		} else if a.Type == "VEC2" {
			comps = 2
		}
		if bv.ByteStride != 0 && bv.ByteStride != comps*4 {
			cpFail("strided accessor")
		}
		return comps, a.Count, bv.ByteOffset + a.ByteOffset, a.ComponentType
	}
	scene := 0
	if g.Scene != nil {
		scene = *g.Scene
	}
	var leaves []int
	var walk func(i int)
	walk = func(i int) {
		n := g.Nodes[i]
		if n.Mesh != nil {
			leaves = append(leaves, *n.Mesh)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(g.Scenes[scene].Nodes[0])
	if len(leaves) != 1 {
		cpFail("water.glb: expected one indexed triangle mesh")
	}
	prims := g.Meshes[leaves[0]].Primitives
	if len(prims) != 1 {
		cpFail("multi-primitive mesh")
	}
	pr := prims[0]
	if pr.Mode == nil || *pr.Mode != 4 || pr.Indices == nil {
		cpFail("water.glb: expected one indexed triangle mesh")
	}
	comps, count, off, ct := acc(pr.Attributes["POSITION"])
	if ct != 5126 {
		cpFail("component type %d", ct)
	}
	pos := make([]float32, count*comps)
	for k := range pos {
		pos[k] = math.Float32frombits(le.Uint32(bin[off+4*k:]))
	}
	comps, count, off, ct = acc(*pr.Indices)
	if ct != 5125 {
		cpFail("component type %d", ct)
	}
	idx := make([]uint32, count*comps)
	for k := range idx {
		idx[k] = le.Uint32(bin[off+4*k:])
	}
	return pos, idx
}

// ---- build ------------------------------------------------------------------------------------------------------

func cpF32Down(x float64) float32 {
	r := float32(x)
	for float64(r) > x {
		r = math.Nextafter32(r, float32(math.Inf(-1)))
	}
	return r
}

func cpF32Up(x float64) float32 {
	r := float32(x)
	for float64(r) < x {
		r = math.Nextafter32(r, float32(math.Inf(1)))
	}
	return r
}

type cpResolved struct {
	p  *cpPlacement
	g  cpGuid
	bp *cpBlueprint
}

type cpInst struct {
	f        [12]float32
	asset    int
	kind     int
	ekind    int
	g        cpGuid
	partBase int
}

func cpSetRoles(bulletSet, soldierSet, set string, a *cpAsset) []string {
	has := func(r string) bool { return a.meshes[r] != nil }
	if set == "vehicle" {
		if has("h") {
			return []string{"h"}
		}
		return nil
	}
	if set == "bullet" {
		if bulletSet == "e" {
			if has("e") {
				return []string{"e"}
			}
			if has("h") {
				return []string{"h"}
			}
			return nil
		}
		var out []string
		if has("e") {
			out = append(out, "e")
		}
		if has("h") {
			out = append(out, "h")
		}
		return out
	}
	first := "h"
	if soldierSet == "e+c" {
		first = "e"
	}
	var out []string
	for _, r := range []string{first, "c"} {
		if has(r) {
			out = append(out, r)
		}
	}
	return out
}

func cpBuildPack(mapID, feRoot, bulletSet, soldierSet string) (out []byte, summary string, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
			} else {
				err = fmt.Errorf("%v", r)
			}
		}
	}()
	ms, ok := cpMapSources[mapID]
	if !ok {
		cpFail("no collision pack sources for map %q", mapID)
	}
	if bulletSet != "e" && bulletSet != "e+h" {
		cpFail("unknown --bullet-set %s", bulletSet)
	}
	if soldierSet != "h+c" && soldierSet != "e+c" {
		cpFail("unknown --soldier-set %s", soldierSet)
	}
	src := newCpSources(feRoot)

	// placements
	var level struct {
		Level      string        `json:"level"`
		Placements []cpPlacement `json:"placements"`
	}
	if e := json.Unmarshal(src.need("level.json"), &level); e != nil {
		cpFail("level.json: %v", e)
	}
	if level.Level != ms.level {
		cpFail("unexpected level %s (expected %s)", level.Level, ms.level)
	}
	seenGuids := map[string]bool{}
	bpCache := map[string]*cpBlueprint{}
	var resolved []cpResolved
	unresolved := 0
	for i := range level.Placements {
		p := &level.Placements[i]
		g := cpParseGuid(p.Guid)
		gk := fmt.Sprintf("%s-%d", g.hex, g.suffix)
		if seenGuids[gk] {
			cpFail("duplicate placement guid %s", p.Guid)
		}
		seenGuids[gk] = true
		if _, ok := cpSourceKind[p.Source]; !ok {
			cpFail("placement %s: unknown source %s", p.Guid, p.Source)
		}
		if len(p.Matrix) != 16 {
			cpFail("placement %s: matrix", p.Guid)
		}
		bp := bpCache[p.Blueprint]
		if bp == nil {
			bp = cpResolveBlueprint(src, p.Blueprint)
			bpCache[p.Blueprint] = bp
		}
		switch bp.cls {
		case "ok":
			resolved = append(resolved, cpResolved{p, g, bp})
		case "nophys":
			unresolved++
		default:
			cpFail("placement %s (%s) in class FAIL: %s", p.Label, p.Guid, bp.reason)
		}
	}

	// objects a capture point spawns (flag poles): appended after the placements (collpack_capture.go)
	spawned := cpCapturePointObjects(src, ms, bpCache)
	for _, x := range spawned {
		gk := fmt.Sprintf("%s-%d", x.g.hex, x.g.suffix)
		if seenGuids[gk] {
			cpFail("capture point object %s: guid %s is also a placement", x.p.Label, x.p.Guid)
		}
		seenGuids[gk] = true
	}
	withSpawned := append(append([]cpResolved{}, resolved...), spawned...)

	// assets
	mats := cpLoadMaterials(src, ms)
	assetPaths := []string{}
	pathSeen := map[string]bool{}
	for _, x := range withSpawned {
		if !pathSeen[x.bp.assetPath] {
			pathSeen[x.bp.assetPath] = true
			assetPaths = append(assetPaths, x.bp.assetPath)
		}
	}
	sort.Slice(assetPaths, func(i, j int) bool { return cpCmp(assetPaths[i], assetPaths[j]) < 0 })
	ctx := &cpCtx{shrunk: map[string]bool{}, planesBad: map[string]float64{}}
	var assets []*cpAsset
	assetIndex := map[string]int{}
	for _, path := range assetPaths {
		a := cpProcessAsset(src, path, mats.byHash, ctx)
		a.idx = len(assets)
		assetIndex[path] = a.idx
		bpSet := map[string]bool{}
		for _, x := range withSpawned {
			if x.bp.assetPath == path {
				bpSet[x.p.Blueprint] = true
			}
		}
		for b := range bpSet {
			a.blueprints = append(a.blueprints, b)
		}
		sort.Slice(a.blueprints, func(i, j int) bool { return cpCmp(a.blueprints[i], a.blueprints[j]) < 0 })
		first := bpCache[a.blueprints[0]]
		key := cpCompsKey(first.comps)
		etSet := map[string]bool{}
		for _, b := range a.blueprints {
			s := bpCache[b]
			if cpCompsKey(s.comps) != key {
				cpFail("%s: blueprints disagree about part health states", path)
			}
			etSet[s.entityType] = true
		}
		for e := range etSet {
			a.entityType = append(a.entityType, e)
		}
		sort.Slice(a.entityType, func(i, j int) bool { return cpCmp(a.entityType[i], a.entityType[j]) < 0 })
		a.initialOn, a.states = cpPartStates(a.partNames, first.comps)
		assets = append(assets, a)
	}

	// instances
	ordered := append([]cpResolved{}, resolved...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if c := strings.Compare(ordered[i].g.hex, ordered[j].g.hex); c != 0 {
			return c < 0
		}
		return ordered[i].g.suffix < ordered[j].g.suffix
	})
	ordered = append(ordered, spawned...) // after every placement: placement instance ids and part slots stay put
	inst := make([]cpInst, len(ordered))
	partBase := 0
	for i, x := range ordered {
		it := &inst[i]
		for k, s := range []int{0, 1, 2, 4, 5, 6, 8, 9, 10, 12, 13, 14} {
			it.f[k] = float32(x.p.Matrix[s])
		}
		for _, s := range []int{3, 7, 11, 15} {
			v := float64(float32(x.p.Matrix[s]))
			if !(v == 0 || v == cpGarbage || v == 1) {
				cpFail("placement %s: matrix column 4 element %d = %v", x.p.Guid, s, x.p.Matrix[s])
			}
		}
		it.asset = assetIndex[x.bp.assetPath]
		it.kind = cpSourceKind[x.p.Source]
		if x.p.Source == "CapturePoint" {
			it.kind = cpSourceCapturePoint
		}
		it.ekind = cpEntityKind(x.bp.entityType)
		if it.ekind < 0 {
			cpFail("placement %s: entity type %s has no kind code", x.p.Label, x.bp.entityType)
		}
		it.g = x.g
		it.partBase = partBase
		partBase += len(assets[it.asset].partNames)
	}

	// global mesh arrays
	type meshEntry struct {
		asset int
		role  string
		m     *cpMesh
	}
	var meshList []meshEntry
	for _, a := range assets {
		for _, role := range cpRoles {
			if a.meshes[role] != nil {
				meshList = append(meshList, meshEntry{a.idx, role, a.meshes[role]})
			}
		}
	}
	waterMat := -1
	for i, m := range mats.list {
		if m.name == "Water" {
			waterMat = i
			break
		}
	}
	if waterMat < 0 {
		cpFail("no Water material")
	}
	{
		wv, wi := cpReadWater(src.need("terrain/water.glb"))
		nt := len(wi) / 3
		for _, v := range wi {
			if int(v) >= len(wv)/3 {
				cpFail("water.glb: index out of range")
			}
		}
		tri := make([]int, len(wi))
		for i, v := range wi {
			tri[i] = int(v)
		}
		m := cpFinishMesh(wv, tri, nil, []cpSubpart{{part: 0, material: waterMat}})
		_ = nt
		meshList = append(meshList, meshEntry{-1, "water", m})
	}
	meshIndexOf := map[string]int{}
	nV, nT, nN, nS := 0, 0, 0, 0
	for k, m := range meshList {
		meshIndexOf[fmt.Sprintf("%d/%s", m.asset, m.role)] = k
		nV += len(m.m.vertices) / 3
		nT += len(m.m.indices) / 3
		nN += m.m.bvh.nodeCount
		nS += len(m.m.subparts)
	}
	recs := make([]uint32, len(meshList)*16)
	verts := make([]float32, 0, nV*3)
	idxs := make([]uint32, 0, nT*3)
	tsub := make([]uint16, 0, nT)
	subp := make([]uint32, 0, nS*2)
	nodes := make([]uint32, 0, nN*8)
	{
		v, t, n, s := 0, 0, 0, 0
		for k, m := range meshList {
			d := m.m
			nv, nt := len(d.vertices)/3, len(d.indices)/3
			copy(recs[k*16:], []uint32{uint32(v), uint32(nv), uint32(t), uint32(nt), uint32(n), uint32(d.bvh.nodeCount), uint32(s), uint32(len(d.subparts))})
			for c := 0; c < 6; c++ {
				recs[k*16+8+c] = math.Float32bits(d.aabb[c])
			}
			verts = append(verts, d.vertices...)
			idxs = append(idxs, d.indices...)
			tsub = append(tsub, d.triSub...)
			nodes = append(nodes, d.bvh.nodes...)
			for _, sp := range d.subparts {
				subp = append(subp, uint32(sp.part)|uint32(sp.material)<<16|sp.flags, math.Float32bits(sp.radius))
			}
			v += nv
			t += nt
			n += d.bvh.nodeCount
			s += len(d.subparts)
		}
	}

	// instance records
	instArr := make([]uint32, len(inst)*20)
	for i, it := range inst {
		o := i * 20
		for k := 0; k < 12; k++ {
			instArr[o+k] = math.Float32bits(it.f[k])
		}
		instArr[o+12] = uint32(it.asset)
		instArr[o+13] = uint32(it.partBase)
		fl := it.kind | it.ekind<<4
		var suf uint32
		if it.g.hasSuffix {
			fl |= 8
			suf = uint32(it.g.suffix)
		}
		instArr[o+14] = uint32(fl)
		instArr[o+15] = suf
		gb, _ := hex.DecodeString(it.g.hex)
		for k := 0; k < 4; k++ {
			instArr[o+16+k] = binary.LittleEndian.Uint32(gb[k*4:])
		}
	}

	// TLAS
	type tlasT struct {
		nodes, items []uint32
		aabb         []float32
	}
	tlas := map[string]*tlasT{}
	sets := []string{"bullet", "soldier", "vehicle"}
	itemCount := map[string]int{}
	for _, set := range sets {
		type item struct {
			inst, mesh int
			box        [6]float32
		}
		var items []item
		for i, it := range inst {
			a := assets[it.asset]
			for _, role := range cpSetRoles(bulletSet, soldierSet, set, a) {
				mi := meshIndexOf[fmt.Sprintf("%d/%s", it.asset, role)]
				vv := meshList[mi].m.vertices
				inf := math.Inf(1)
				lo, hi := [3]float64{inf, inf, inf}, [3]float64{-inf, -inf, -inf}
				var f [12]float64
				for k := range f {
					f[k] = float64(it.f[k])
				}
				for v := 0; v < len(vv); v += 3 {
					x, y, z := float64(vv[v]), float64(vv[v+1]), float64(vv[v+2])
					for c := 0; c < 3; c++ {
						q := float64(x*f[c]) + float64(y*f[3+c]) + float64(z*f[6+c]) + f[9+c]
						if q < lo[c] {
							lo[c] = q
						}
						if q > hi[c] {
							hi[c] = q
						}
					}
				}
				items = append(items, item{i, mi, [6]float32{cpF32Down(lo[0]), cpF32Down(lo[1]), cpF32Down(lo[2]), cpF32Up(hi[0]), cpF32Up(hi[1]), cpF32Up(hi[2])}})
			}
		}
		if len(items) == 0 {
			cpFail("tlas %s is empty", set)
		}
		boxes := make([]float64, len(items)*6)
		for k, x := range items {
			for c := 0; c < 6; c++ {
				boxes[k*6+c] = float64(x.box[c])
			}
		}
		bvh := cpBuildBvh(boxes, len(items), cpTlasLeaf)
		t := &tlasT{nodes: bvh.nodes, items: make([]uint32, len(items)*2), aabb: make([]float32, len(items)*6)}
		for k := range items {
			s := items[bvh.order[k]]
			t.items[k*2], t.items[k*2+1] = uint32(s.inst), uint32(s.mesh)
			copy(t.aabb[k*6:], s.box[:])
		}
		tlas[set] = t
		itemCount[set] = len(items)
	}

	// panes
	glassMat := -1
	for i, m := range mats.list {
		if m.name == "Glass_breakable" {
			glassMat = i
			break
		}
	}
	glassOf := make([][]int, len(assets))
	glassUnique := 0
	for ai, a := range assets {
		for p, m := range a.partMat {
			if m != glassMat {
				continue
			}
			for _, s := range a.states[p] {
				if s.mesh == "" {
					glassOf[ai] = append(glassOf[ai], p)
					break
				}
			}
		}
		glassUnique += len(glassOf[ai])
	}
	panes := []uint32{}
	for i, it := range inst {
		for _, p := range glassOf[it.asset] {
			panes = append(panes, uint32(i), uint32(p))
		}
	}

	// terrain
	var tj struct {
		Tiles []cpTile `json:"tiles"`
	}
	if e := json.Unmarshal(src.need("terrain/terrain.json"), &tj); e != nil {
		cpFail("terrain.json: %v", e)
	}
	tile := tj.Tiles[0]
	if !strings.HasSuffix(strings.ToLower(tile.File), "/"+strings.ToLower(ms.heightfield)) {
		cpFail("terrain.json tile 0 is %s, expected %s", tile.File, ms.heightfield)
	}
	hf := src.need("terrain/" + tile.File)
	TN := tile.Resolution
	if TN%16 != 0 || tile.WorldMin[0] != tile.WorldMin[2] || tile.WorldMin[0] != -float64(TN)/2 || tile.CellM[0] != 1 || tile.CellM[1] != 1 {
		cpFail("terrain.json tile 0 is not a centred square 1 m heightfield")
	}
	if len(hf) != TN*TN*2 {
		cpFail("heightfield size %d", len(hf))
	}
	yScale := tile.WorldMax[1] / 65535
	height := make([]uint16, TN*TN)
	hmin, hmax := 65535, 0
	for i := range height {
		v := binary.LittleEndian.Uint16(hf[i*2:])
		height[i] = v
		if int(v) < hmin {
			hmin = int(v)
		}
		if int(v) > hmax {
			hmax = int(v)
		}
	}
	if hmin != tile.SampleMin || hmax != tile.SampleMax {
		cpFail("heightfield sample range %d..%d differs from terrain.json %d..%d", hmin, hmax, tile.SampleMin, tile.SampleMax)
	}
	NB := TN / cpBlk
	minmax := make([]uint16, NB*NB*2)
	for j := 0; j < NB; j++ {
		for i := 0; i < NB; i++ {
			lo, hi := uint16(65535), uint16(0)
			zEnd, xEnd := min(j*cpBlk+cpBlk, TN-1), min(i*cpBlk+cpBlk, TN-1)
			for z := j * cpBlk; z <= zEnd; z++ {
				for x := i * cpBlk; x <= xEnd; x++ {
					v := height[z*TN+x]
					if v < lo {
						lo = v
					}
					if v > hi {
						hi = v
					}
				}
			}
			minmax[(j*NB+i)*2], minmax[(j*NB+i)*2+1] = lo, hi
		}
	}

	// sections and header
	type section struct {
		name, typ string
		count     int
		data      []byte
	}
	var secs []section
	addU32 := func(name string, d []uint32) {
		b := make([]byte, len(d)*4)
		for i, v := range d {
			binary.LittleEndian.PutUint32(b[i*4:], v)
		}
		secs = append(secs, section{name, "u32", len(d), b})
	}
	addF32 := func(name string, d []float32) {
		b := make([]byte, len(d)*4)
		for i, v := range d {
			binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
		}
		secs = append(secs, section{name, "f32", len(d), b})
	}
	addU16 := func(name string, d []uint16) {
		b := make([]byte, len(d)*2)
		for i, v := range d {
			binary.LittleEndian.PutUint16(b[i*2:], v)
		}
		secs = append(secs, section{name, "u16", len(d), b})
	}
	addU32("mesh.records", recs)
	addF32("mesh.vertices", verts)
	addU32("mesh.indices", idxs)
	addU16("mesh.triSubpart", tsub)
	addU32("mesh.subparts", subp)
	addU32("mesh.nodes", nodes)
	addU32("inst.records", instArr)
	for _, s := range sets {
		addU32("tlas."+s+".nodes", tlas[s].nodes)
		addU32("tlas."+s+".items", tlas[s].items)
		addF32("tlas."+s+".aabb", tlas[s].aabb)
	}
	addU32("pane.records", panes)
	addU16("terrain.height", height)
	addU16("terrain.minmax", minmax)
	pad8 := func(n int) int { return (n + 7) &^ 7 }
	off := 0
	sectionRows := []any{}
	for _, s := range secs {
		sum := sha256.Sum256(s.data)
		sectionRows = append(sectionRows, map[string]any{"name": s.name, "type": s.typ, "offset": off, "count": s.count, "sha256": hex.EncodeToString(sum[:])})
		off += pad8(len(s.data))
	}

	matRows := []any{}
	for _, m := range mats.list {
		matRows = append(matRows, map[string]any{"name": m.name, "hash": m.hash, "category": m.category, "penetrable": m.penetrable, "clientDestructible": m.clientDestructible,
			"seeThrough": m.seeThrough, "noCollisionResponse": m.noCollision, "noCollisionResponseCombined": m.noCollisionCmb})
	}
	assetRows := []any{}
	strs := func(s []string) []any {
		o := []any{}
		for _, x := range s {
			o = append(o, x)
		}
		return o
	}
	meshOf := func(a *cpAsset, role string) int {
		if k, ok := meshIndexOf[fmt.Sprintf("%d/%s", a.idx, role)]; ok {
			return k
		}
		return -1
	}
	for _, a := range assets {
		parts := []any{}
		for i, n := range a.partNames {
			st := []any{}
			for _, s := range a.states[i] {
				st = append(st, map[string]any{"comp": s.comp, "health": s.health, "mesh": s.mesh})
			}
			parts = append(parts, map[string]any{"name": n, "id": a.partIDs[i], "material": a.partMat[i], "initialOn": a.initialOn[i], "states": st})
		}
		assetRows = append(assetRows, map[string]any{"path": a.path, "blueprints": strs(a.blueprints), "entityTypes": strs(a.entityType), "parts": parts,
			"mesh": map[string]any{"h": meshOf(a, "h"), "c": meshOf(a, "c"), "e": meshOf(a, "e")}})
	}
	byRole := map[string]int{"h": 0, "c": 0, "e": 0, "water": 0}
	for _, m := range meshList {
		byRole[m.role] += len(m.m.indices) / 3
	}
	hasType := func(a *cpAsset, t string) bool {
		for _, e := range a.entityType {
			if e == t {
				return true
			}
		}
		return false
	}
	var dyn, movable []string
	for _, a := range assets {
		if hasType(a, "DynamicModelEntityData") {
			dyn = append(dyn, a.path)
		}
		if hasType(a, "DynamicModelEntityData") || hasType(a, "BangerEntityData") {
			movable = append(movable, a.path)
		}
	}
	shr := []string{}
	for p := range ctx.shrunk {
		shr = append(shr, p)
	}
	sort.Slice(shr, func(i, j int) bool { return cpCmp(shr[i], shr[j]) < 0 })
	var dynNotShrunk []string
	for _, x := range dyn {
		if !ctx.shrunk[x] {
			dynNotShrunk = append(dynNotShrunk, x)
		}
	}
	mshr := []string{}
	for _, x := range movable {
		if ctx.shrunk[x] {
			mshr = append(mshr, x)
		}
	}
	if cpCanonical(strs(mshr)) != cpCanonical(strs(shr)) {
		cpFail("hulls shrunk by the convex radius (%d) are not exactly the DynamicModelEntityData / BangerEntityData assets (%d)", len(shr), len(movable))
	}
	counts := map[string]any{
		"assets": len(assets), "meshes": len(meshList), "instances": len(inst), "partsUnique": func() int {
			n := 0
			for _, a := range assets {
				n += len(a.partNames)
			}
			return n
		}(), "partSlots": partBase, "glassPartsUnique": glassUnique, "panes": len(panes) / 2,
		"trianglesByRole": map[string]any{"h": byRole["h"], "c": byRole["c"], "e": byRole["e"], "water": byRole["water"]},
		"vertices":        nV, "triangles": nT, "subparts": nS, "nodes": nN,
		"tlasItems":  map[string]any{"bullet": itemCount["bullet"], "soldier": itemCount["soldier"], "vehicle": itemCount["vehicle"]},
		"placements": len(level.Placements), "placementsResolved": len(resolved), "placementsWithoutPhysics": unresolved,
	}
	if len(spawned) > 0 {
		counts["capturePointObjects"] = len(spawned)
	}
	openItems := []any{}
	if glassMat < 0 {
		openItems = append(openItems, map[string]any{"id": "no-breakable-glass-material", "note": "materials table has no Glass_breakable: no panes"})
	}
	if len(tj.Tiles) > 1 && TN < 2048 {
		tiles := []any{}
		for _, t := range tj.Tiles[1:] {
			tiles = append(tiles, map[string]any{"file": t.File, "resolution": t.Resolution, "cellMetres": t.CellM[0], "worldMin": []any{t.WorldMin[0], t.WorldMin[2]}})
		}
		openItems = append(openItems, map[string]any{"id": "terrain-outside-tile-0", "note": "only terrain tile 0 is packed; the other tiles have no collision", "tiles": tiles})
	}
	if len(shr) > 0 {
		openItems = append(openItems, map[string]any{"id": "stop-hull-gap-explained-by-convex-radius", "assets": strs(shr)})
	}
	if len(dynNotShrunk) > 0 {
		openItems = append(openItems, map[string]any{"id": "dynamic-asset-hull-not-shrunk", "assets": strs(dynNotShrunk)})
	}
	if len(ctx.planesBad) > 0 {
		keys := append([]string{}, ctx.planesBadOrd...)
		sort.Slice(keys, func(i, j int) bool { return cpCmp(keys[i], keys[j]) < 0 })
		mx := math.Inf(-1)
		for _, v := range ctx.planesBad {
			mx = math.Max(mx, v)
		}
		openItems = append(openItems, map[string]any{"id": "stop-hull-planes-do-not-bound-points", "assets": strs(keys), "maxViolationMetres": cpF32Short(float64(float32(mx)))})
	}
	header := map[string]any{
		"schema": cpPackSchema, "map": mapID,
		"tool":     map[string]any{"name": "build-collision-pack", "version": 1},
		"policy":   map[string]any{"bulletSet": bulletSet, "soldierSet": soldierSet, "vehicleSet": "h", "convexRadius": "ignore"},
		"sections": sectionRows, "materials": matRows,
		"assets":  assetRows,
		"water":   map[string]any{"mesh": len(meshList) - 1, "material": waterMat},
		"terrain": map[string]any{"x0": -float64(TN) / 2, "z0": -float64(TN) / 2, "cell": 1, "nx": TN, "nz": TN, "block": cpBlk, "yScale": yScale, "interpolation": "bilinear"},
		"counts":  counts, "openItems": openItems,
	}
	hdr := []byte(cpCanonical(header))
	dataStart := 64 + pad8(len(hdr))
	file := make([]byte, dataStart+off)
	copy(file, "BC2COLPK")
	binary.LittleEndian.PutUint32(file[8:], cpPackSchema)
	binary.LittleEndian.PutUint32(file[12:], uint32(len(hdr)))
	binary.LittleEndian.PutUint32(file[16:], uint32(len(secs)))
	copy(file[64:], hdr)
	hs := sha256.Sum256(hdr)
	copy(file[32:], hs[:])
	o := 0
	for _, s := range secs {
		copy(file[dataStart+o:], s.data)
		o += pad8(len(s.data))
	}
	summary = fmt.Sprintf("%d assets, %d meshes, %d/%d placements + %d capture point objects, %d triangles, %d panes", len(assets), len(meshList), len(resolved), len(level.Placements), len(spawned), nT, len(panes)/2)
	return file, summary, nil
}

package main

// Go port of scripts/build-destruction-pack.js (Go-only plan step 4): derived destruction presentation pack of one map,
// data/<map>/destruction/{parts.json,edges.json,edges.bin,collapse.json,collapse.bin,parts-index.json,parts.bin,manifest.json}.
// (PROVENANCE.md of the JS builder is not written.)
//   bc2export destruction-pack --map <id|all> --out <data root> [--in <data root of the inputs, default --out>] [--fe <export tree>]
// Inputs: <in>/<map>/collision-pack.bin, <in>/<map>/world/{destruction.json,destruction.bin,world.json,world.bin}, the export tree (default <in>/fe/<map>).

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func init() { registerPort("destruction-pack", runDestrPack) }

var dpAllMaps = []string{"arica", "oasis", "mp_004", "nam_mp_002cq", "mp_001", "mp_007", "mp_002", "mp_005", "mp_003", "mp_009cq", "mp_012cq", "mp_008", "mp_sp_005cq", "bc1_harvest_day_cq", "nam_mp_003cq"}

var dpWreckMeshAssets = []string{"scrapcontainer", "dumpster_01", "storesign02", "boxpallet_large", "boxpallet_large_tarp", "cabinetlarge_metal", "constructionfence_01", "constructionfence_01_end", "fencerickety_01", "fencerickety_01_x4", "fencericketypole_01", "propanetank"}

func dpPartMeshAssets() []string {
	return append([]string{"house_07_12x12", "ind_factory", "barrack", "barrack_top", "ind_warehouse", "loadingcrane", "storeroom", "ind_vehicleshed"}, dpWreckMeshAssets...)
}

const dpMatchM = 0.05
const dpGeoPaneM = 0.15

type dpFile struct {
	name string
	data []byte
}

func runDestrPack(args []string) error {
	fs := flag.NewFlagSet("destruction-pack", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id or all: "+strings.Join(dpAllMaps, ", "))
	out := fs.String("out", "", "data root; writes <out>/<map>/destruction/")
	in := fs.String("in", "", "data root of the inputs (default --out)")
	fe := fs.String("fe", "", "export tree root (default <in>/fe/<map>)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("destruction-pack: --out <data root> is required")
	}
	inRoot := *in
	if inRoot == "" {
		inRoot = *out
	}
	maps := []string{*mapName}
	if *mapName == "all" {
		maps = dpAllMaps
	}
	for _, m := range maps {
		t0 := time.Now()
		feRoot := *fe
		if feRoot == "" || len(maps) > 1 {
			feRoot = filepath.Join(inRoot, "fe", m)
		}
		files, summary, err := dpBuildSafe(m, inRoot, feRoot)
		if err != nil {
			return fmt.Errorf("destruction pack not usable (%s): %v", m, err)
		}
		dir := filepath.Join(*out, m, "destruction")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		for _, f := range files {
			p := filepath.Join(dir, f.name)
			tmp := fmt.Sprintf("%s.%d.tmp", p, os.Getpid())
			if err := os.WriteFile(tmp, f.data, 0o644); err != nil {
				return err
			}
			if err := os.Rename(tmp, p); err != nil {
				os.Remove(tmp)
				return err
			}
		}
		fmt.Printf("%s: wrote %d files to %s (%s; %d ms)\n", m, len(files), dir, summary, time.Since(t0).Milliseconds())
	}
	return nil
}

func dpBuildSafe(mapID, in, fe string) (files []dpFile, summary string, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ce, ok := r.(cpErr); ok {
				err = ce
				return
			}
			panic(r)
		}
	}()
	files, summary = dpBuild(mapID, in, fe)
	return
}

func dpSha(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func dpReadFile(p string) []byte {
	b, err := os.ReadFile(p)
	if err != nil {
		cpFail("read %s: %v", p, err)
	}
	return b
}

func dpPad8(b []byte) []byte {
	for len(b)%8 != 0 {
		b = append(b, 0)
	}
	return b
}

// ---- viewer blueprints (destruction.json) ----------------------------------------------------------------------------

type dpVPart struct {
	states []any
	def    any
}

type dpVLink struct {
	parts         []int
	first, count  any
}

type dpVEdges struct {
	mesh           []int
	links          []dpVLink
	matricesOffset int
}

type dpViewer struct {
	idx       int
	blueprint string
	parts     []dpVPart
	always    []any
	meshes    any
	edges     *dpVEdges
	rubble    *dpObj
}

func (v *dpViewer) meshOf(vp dpVPart) any {
	f, ok := vp.def.(float64)
	if !ok || f != math.Trunc(f) || f < 0 || int(f) >= len(vp.states) {
		return dpUndefined
	}
	return vp.states[int(f)]
}

func dpConvViewer(i int, o *dpObj) *dpViewer {
	v := &dpViewer{idx: i, blueprint: dpMustString(o.get("blueprint"), "viewer blueprint"), meshes: o.get("meshes")}
	for _, pv := range dpArr(o.get("parts"), "viewer parts") {
		po := dpObjOf(pv, "viewer part")
		v.parts = append(v.parts, dpVPart{states: dpArr(po.get("states"), "viewer states"), def: po.get("default")})
	}
	if a, ok := o.get("always").([]any); ok {
		v.always = a
	}
	if e, ok := o.get("edges").(*dpObj); ok {
		ve := &dpVEdges{matricesOffset: dpInt(e.get("matrices_offset"), "matrices_offset")}
		for _, m := range dpArr(e.get("mesh"), "edges mesh") {
			ve.mesh = append(ve.mesh, dpInt(m, "edge mesh"))
		}
		for _, lv := range dpArr(e.get("links"), "edges links") {
			lo := dpObjOf(lv, "edge link")
			l := dpVLink{first: lo.get("first"), count: lo.get("count")}
			for _, p := range dpArr(lo.get("parts"), "edge link parts") {
				l.parts = append(l.parts, dpInt(p, "edge link part"))
			}
			ve.links = append(ve.links, l)
		}
		v.edges = ve
	}
	if r, ok := o.get("rubble").(*dpObj); ok {
		v.rubble = r
	}
	return v
}

// ---- helpers over batches ---------------------------------------------------------------------------------------------

func dpOffsets(b *dpObj, withBones bool) []float64 {
	var offs []float64
	add := func(v any) {
		if f, ok := v.(float64); ok {
			offs = append(offs, f)
		}
	}
	if withBones {
		add(b.get("bones_offset"))
	}
	add(b.get("uv0_offset"))
	add(b.get("uv1_offset"))
	if s, ok := b.get("slots").(*dpObj); ok {
		for _, k := range s.order() {
			add(s.vals[k])
		}
	}
	add(b.get("positions_offset"))
	add(b.get("normals_offset"))
	add(b.get("indices_offset"))
	return offs
}

func dpIncreasing(offs []float64) bool {
	for i := 1; i < len(offs); i++ {
		if offs[i] <= offs[i-1] {
			return false
		}
	}
	return true
}

// dpSpread is {...b, ...over}: the keys of b in JS order, overridden in place, new keys appended in over's order.
func dpSpread(b *dpObj, over *dpObj) *dpObj {
	o := dpNewObj()
	for _, k := range b.order() {
		o.set(k, b.vals[k])
	}
	for _, k := range over.keys {
		o.set(k, over.vals[k])
	}
	return o
}

func dpRebaseSlots(slots any, re func(any) any) any {
	s := dpObjOf(slots, "batch slots")
	o := dpNewObj()
	for _, k := range s.order() {
		o.set(k, re(s.vals[k]))
	}
	return o
}

func dpBatchEnd(b *dpObj) int {
	return dpInt(b.get("indices_offset"), "indices_offset") + dpInt(b.get("indices"), "indices")*4
}

// dpAddTextures records the textures of the subsets' map / ao slots.
func dpAddTextures(b *dpObj, W any, into *dpObj) {
	for _, sv := range dpArr(b.get("subsets"), "subsets") {
		s := dpObjOf(sv, "subset")
		for _, k := range []string{"map", "ao"} {
			t := s.get(k)
			if dpIsNull(t) {
				continue
			}
			tex := dpAt(dpGet(W, "textures"), t)
			if _, u := tex.(dpUndef); u || tex == nil {
				cpFail("texture %v missing", dpJsString(t))
			}
			into.set(dpJsString(t), dpO("file", dpGet(tex, "file"), "path", dpGet(tex, "path"), "format", dpGet(tex, "format")))
		}
	}
}

// ---- main build -------------------------------------------------------------------------------------------------------

type dpAPart struct {
	index       int
	name        any
	material    any
	inTable     bool
	flags       [5]bool
	translation [3]float64
	links       []int
	adjacent    []string
	states      []dpState
}

type dpAsset struct {
	path  string
	bp    *dpBP
	parts []dpAPart
	obj   *dpObj
}

type dpDep struct {
	instance int
	asset    string
	kind     string
	entry    int // -1 = undefined
	panes    []int
	x, y, z  float64
}

func (d dpDep) fields() []any {
	var entry, panes any = dpUndefined, dpUndefined
	if d.entry >= 0 {
		entry = d.entry
	}
	if d.panes != nil {
		panes = d.panes
	}
	return []any{"instance", d.instance, "asset", d.asset, "kind", d.kind, "entry", entry, "panes", panes, "x", d.x, "y", d.y, "z", d.z}
}

type dpRow struct {
	i, instance  int
	asset, part  string
	dbxPart      int
	effects      []string
	effectOffset [3]float64
	localCentre  *[3]float64
	links        []int
	adjacent     []string
	panes        []int
	dependents   []dpDep
}

type dpAttach struct {
	building, child int
	buildingAsset   string
	part            any
	childAsset      string
	kind            string
	entry           int
	panes           []int
	x, y, z         float64
}

func dpLocaleCmp(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	w := func(r rune) int {
		r = unicode.ToLower(r)
		switch {
		case r == ' ':
			return 0
		case r == '_':
			return 1
		case r == '-':
			return 2
		case r >= '0' && r <= '9':
			return 100 + int(r-'0')
		case r >= 'a' && r <= 'z':
			return 200 + int(r-'a')
		}
		return 1000 + int(r)
	}
	for i := 0; i < len(ra) && i < len(rb); i++ {
		if x, y := w(ra[i]), w(rb[i]); x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	if len(ra) != len(rb) {
		if len(ra) < len(rb) {
			return -1
		}
		return 1
	}
	for i := range ra {
		if ra[i] != rb[i] {
			if unicode.IsLower(ra[i]) {
				return -1
			}
			return 1
		}
	}
	return 0
}

func dpSortedKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

func dpListDir(p string) []string {
	ents, err := os.ReadDir(p)
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Slice(out, func(i, j int) bool { return cpCmp(out[i], out[j]) < 0 })
	return out
}

func dpBuild(mapID, in, fe string) ([]dpFile, string) {
	pack := dpOpenPack(dpReadFile(filepath.Join(in, mapID, "collision-pack.bin")))
	packBytes := pack.raw
	h := &pack.h
	inst, f := pack.u32("inst.records"), pack.f32("inst.records")
	n := len(inst) / dpInstWords
	paneRec := pack.u32("pane.records")
	T := dpBreakableParts(pack)
	worldDir := filepath.Join(in, mapID, "world")
	destrBytes, binBytes, worldBytes := dpReadFile(filepath.Join(worldDir, "destruction.json")), dpReadFile(filepath.Join(worldDir, "destruction.bin")), dpReadFile(filepath.Join(worldDir, "world.json"))
	D, W := dpObjOf(dpParse(destrBytes), "destruction.json"), dpObjOf(dpParse(worldBytes), "world.json")
	bin := binBytes
	inputs := dpO("data/"+mapID+"/collision-pack.bin", dpO("size", len(packBytes), "sha256", dpSha(packBytes)),
		"world/destruction.json", dpO("size", len(destrBytes), "sha256", dpSha(destrBytes)),
		"world/destruction.bin", dpO("size", len(binBytes), "sha256", dpSha(binBytes)),
		"world/world.json", dpO("size", len(worldBytes), "sha256", dpSha(worldBytes)))
	Dbatches, DedgeMeshes := dpArr(D.get("batches"), "batches"), D.get("edge_meshes")

	// ---- which assets
	wallAssets := map[int]bool{}
	for _, e := range T.list {
		if e.material == "Brick" {
			wallAssets[e.asset] = true
		}
	}
	type pmAsset struct {
		name string
		ai   int
	}
	var partMeshAsset []pmAsset
	for _, nm := range dpPartMeshAssets() {
		ai := -1
		for i, a := range h.Assets {
			if strings.HasSuffix(a.Path, "/"+nm+"_havok") {
				ai = i
				break
			}
		}
		if ai < 0 && mapID != "arica" {
			continue
		}
		if ai < 0 {
			cpFail("part mesh asset %s not in the pack", nm)
		}
		partMeshAsset = append(partMeshAsset, pmAsset{nm, ai})
		wallAssets[ai] = true
	}
	sortedWall := dpSortedKeys(wallAssets)
	instsOf := map[int][]int{}
	for i := 0; i < n; i++ {
		ai := int(inst[i*dpInstWords+12])
		instsOf[ai] = append(instsOf[ai], i)
	}
	// Explosive props need part metadata even when they have no wall or wreck meshes.
	metadataAssets := append([]int(nil), sortedWall...)
	inMetadata := map[int]bool{}
	for _, ai := range sortedWall {
		inMetadata[ai] = true
	}
	for ai, asset := range h.Assets {
		if !inMetadata[ai] && len(instsOf[ai]) != 0 && explosivePropAsset(asset.Path) {
			inMetadata[ai] = true
			metadataAssets = append(metadataAssets, ai)
		}
	}
	byBp := map[string]int{}
	for i, a := range h.Assets {
		for _, b := range a.Blueprints {
			byBp[strings.ToLower(b)] = i
		}
	}

	// ---- blueprint dbx per metadata asset + the effects they name
	dbxInputs := dpNewObj()
	src := newCpSources(fe + "/dbx")
	loadDbx := func(rel string) *dpInstances {
		p := src.resolve(rel + ".dbx.json")
		if p == "" {
			return nil
		}
		b := dpReadFile(p)
		dbxInputs.set("dbx/"+rel+".dbx.json", dpO("size", len(b), "sha256", dpSha(b)))
		return dpLoadInstances(b)
	}
	// Every other placed asset with a part that changes state (windows, signs, doors, fences, ...) gets its metadata too when the DBX
	// names effects on its health states (shop-front windows: effect_glassbreakwindow_01 at health 0). Assets without a DBX or without
	// state effects stay out. The DBX is only peeked here, so the manifest lists the DBX files of the kept assets only.
	byStateEffects := map[int]bool{}
	for ai, asset := range h.Assets {
		// trees keep their own fall look (Level / Branch parts): no state effects for them yet
		if inMetadata[ai] || len(instsOf[ai]) == 0 || len(asset.Blueprints) == 0 || strings.Contains(asset.Path, "/vegetation/") {
			continue
		}
		changes := false
		for _, part := range asset.Parts {
			if part.InitialOn && len(part.States) >= 2 {
				changes = true
			}
		}
		if !changes {
			continue
		}
		p := src.resolve(asset.Blueprints[0] + ".dbx.json")
		if p == "" {
			continue
		}
		bp := dpExtractBlueprint(dpLoadInstances(dpReadFile(p)))
		if bp == nil {
			continue
		}
		named := false
		for _, part := range bp.parts {
			for _, s := range part.states {
				if len(s.effects) != 0 {
					named = true
				}
			}
		}
		if named {
			inMetadata[ai] = true
			byStateEffects[ai] = true
			metadataAssets = append(metadataAssets, ai)
		}
	}
	sort.Ints(metadataAssets)
	bps := map[int]*dpBP{}
	for _, ai := range metadataAssets {
		var bp *dpBP
		if I := loadDbx(h.Assets[ai].Blueprints[0]); I != nil {
			bp = dpExtractBlueprint(I)
		}
		if bp == nil {
			cpFail("no model entity for %s", h.Assets[ai].Path)
		}
		bps[ai] = bp
	}
	wantEffects := map[string]bool{}
	for _, ai := range metadataAssets {
		bp := bps[ai]
		for _, p := range bp.parts {
			for _, s := range p.states {
				for i, r := range s.effectRefs {
					wantEffects[s.effects[i]+"|"+r] = true
				}
			}
		}
		for _, e := range bp.effComps {
			for i, r := range e.effectRefs {
				wantEffects[e.effects[i]+"|"+r] = true
			}
		}
	}
	wantKeys := make([]string, 0, len(wantEffects))
	for k := range wantEffects {
		wantKeys = append(wantKeys, k)
	}
	sort.Slice(wantKeys, func(i, j int) bool { return cpCmp(wantKeys[i], wantKeys[j]) < 0 })
	effectCache := map[string]*dpObj{}
	var effectOrder []string
	for _, key := range wantKeys {
		sp := strings.Split(key, "|")
		name, path := sp[0], sp[1]
		var val *dpObj
		if I := loadDbx(path); I != nil {
			em, so, ot := dpEffectRefs(I)
			val = dpO("dbx", path, "emitters", em, "sounds", so, "others", ot)
		} else {
			val = dpO("dbx", path, "missing", true)
		}
		if _, ok := effectCache[name]; !ok {
			effectOrder = append(effectOrder, name)
		}
		effectCache[name] = val
	}

	// ---- viewer blueprints
	viewerOf := map[string]*dpViewer{}
	for i, bv := range dpArr(D.get("blueprints"), "blueprints") {
		v := dpConvViewer(i, dpObjOf(bv, "viewer blueprint"))
		viewerOf[strings.ToLower(v.blueprint)] = v
	}
	var reordered []string
	for _, ai := range sortedWall {
		bp := bps[ai]
		v, to := viewerOf[strings.ToLower(bp.blueprint)], bp.viewerOrder
		if v == nil || len(v.parts) != len(to) {
			continue
		}
		ident := true
		for k, x := range to {
			if x != k {
				ident = false
			}
		}
		if ident {
			continue
		}
		seen := map[int]bool{}
		for _, x := range to {
			if x < 0 || x >= len(to) || seen[x] {
				cpFail("%s: dbx part file order is not a permutation of the viewer parts", h.Assets[ai].Path)
			}
			seen[x] = true
		}
		inv := make([]int, len(to))
		for k, vi := range to {
			inv[vi] = k
		}
		np := make([]dpVPart, len(to))
		for k, vi := range to {
			np[k] = v.parts[vi]
		}
		v.parts = np
		if v.edges != nil {
			for li := range v.edges.links {
				ps := make([]int, len(v.edges.links[li].parts))
				for pi, p := range v.edges.links[li].parts {
					ps[pi] = inv[p]
				}
				v.edges.links[li].parts = ps
			}
		}
		reordered = append(reordered, h.Assets[ai].Path)
	}

	// ---- edge meshes
	textures := dpNewObj()
	var edgesBuf []byte
	edgeMeshes := []any{}
	usedEdge := map[int]bool{}
	for _, ai := range sortedWall {
		if v := viewerOf[strings.ToLower(bps[ai].blueprint)]; v != nil && v.edges != nil {
			for _, m := range v.edges.mesh {
				usedEdge[m] = true
			}
		}
	}
	edgeIndex := map[int]int{}
	for _, m := range dpSortedKeys(usedEdge) {
		e := dpObjOf(dpAt(DedgeMeshes, m), "edge mesh")
		b := dpObjOf(dpAt(Dbatches, e.get("batch")), "edge batch")
		start, end := dpInt(b.get("uv0_offset"), "uv0_offset"), dpBatchEnd(b)
		if !dpIncreasing(dpOffsets(b, false)) {
			cpFail("edge batch %v: attribute order changed", dpJsString(e.get("batch")))
		}
		base := len(edgesBuf)
		re := func(x any) any { return float64(dpInt(x, "offset") - start + base) }
		edgesBuf = dpPad8(append(edgesBuf, bin[start:end]...))
		dpAddTextures(b, W, textures)
		edgeIndex[m] = len(edgeMeshes)
		batch := dpSpread(b, dpO("instances", dpUndefined, "uv0_offset", re(b.get("uv0_offset")), "uv1_offset", re(b.get("uv1_offset")), "slots", dpRebaseSlots(b.get("slots"), re),
			"positions_offset", re(b.get("positions_offset")), "normals_offset", re(b.get("normals_offset")), "indices_offset", re(b.get("indices_offset"))))
		edgeMeshes = append(edgeMeshes, dpO("number", m, "stem", e.get("stem"), "batch", batch, "bytes", []int{base, end - start}))
	}

	// ---- BD-S3b collapse
	collapseAssets := dpNewObj()
	var cbuf []byte
	ctextures := dpNewObj()
	takeBatch := func(bi int) *dpObj {
		b := dpObjOf(dpAt(Dbatches, bi), "collapse batch")
		start := dpInt(b.get("uv0_offset"), "uv0_offset")
		if bo, ok := b.get("bones_offset").(float64); ok && int(bo) < start {
			start = int(bo)
		}
		end := dpBatchEnd(b)
		if !dpIncreasing(dpOffsets(b, true)) || start%4 != 0 {
			cpFail("collapse batch %d: attribute order / alignment changed", bi)
		}
		base := len(cbuf)
		re := func(x any) any { return float64(dpInt(x, "offset") - start + base) }
		cbuf = dpPad8(append(cbuf, bin[start:end]...))
		dpAddTextures(b, W, ctextures)
		bones := any(dpUndefined)
		if b.get("bones_offset") != dpUndefined {
			bones = re(b.get("bones_offset"))
		}
		return dpSpread(b, dpO("instances", dpUndefined, "bones_offset", bones, "uv0_offset", re(b.get("uv0_offset")), "uv1_offset", re(b.get("uv1_offset")), "slots", dpRebaseSlots(b.get("slots"), re),
			"positions_offset", re(b.get("positions_offset")), "normals_offset", re(b.get("normals_offset")), "indices_offset", re(b.get("indices_offset")),
			"source", dpO("batch", bi, "bytes", []int{start, end})))
	}
	for _, ai := range sortedWall {
		v := viewerOf[strings.ToLower(bps[ai].blueprint)]
		if v == nil || v.rubble == nil {
			continue
		}
		r := v.rubble
		c, ok := r.get("clip").(*dpObj)
		if !ok {
			continue
		}
		rubble, clipBatch := takeBatch(dpInt(r.get("batch"), "rubble batch")), takeBatch(dpInt(c.get("batch"), "clip batch"))
		cnt := dpInt(c.get("frames"), "frames") * dpInt(c.get("bones"), "bones") * 7
		base := len(cbuf)
		po := dpInt(c.get("poses_offset"), "poses_offset")
		cbuf = dpPad8(append(cbuf, bin[po:po+cnt*4]...))
		collapseAssets.set(h.Assets[ai].Path, dpO("blueprint", bps[ai].blueprint, "when", r.get("when"), "rubble", dpO("batch", rubble),
			"clip", dpO("batch", clipBatch, "frames", c.get("frames"), "bones", c.get("bones"), "duration", c.get("duration"), "centre", c.get("centre"), "radius", c.get("radius"), "posesOffset", base)))
	}

	// ---- per asset viewer info, edges
	edgeBlueprints := dpNewObj()
	type ebInfo struct {
		mesh  []int
		links []dpVLink
	}
	ebOf := map[string]*ebInfo{}
	assetRubble := map[string]any{}
	for _, ai := range sortedWall {
		bp, path := bps[ai], h.Assets[ai].Path
		v := viewerOf[strings.ToLower(bp.blueprint)]
		if v == nil {
			continue
		}
		if len(v.parts) != len(bp.parts) {
			cpFail("%s: viewer parts %d != dbx parts %d", path, len(v.parts), len(bp.parts))
		}
		for i, p := range bp.parts {
			vs := v.parts[i].states
			if !(len(p.states) == 0 && len(vs) == 1 && vs[0] == nil) && len(vs) != len(p.states) {
				cpFail("%s: part %s state count differs from the viewer", path, dpJsString(p.name))
			}
		}
		if v.rubble != nil {
			var clip any
			if c, ok := v.rubble.get("clip").(*dpObj); ok {
				clip = dpO("frames", c.get("frames"), "bones", c.get("bones"), "duration", c.get("duration"))
			}
			assetRubble[path] = dpO("when", v.rubble.get("when"), "clip", clip)
		}
		if v.edges == nil {
			continue
		}
		base := len(edgesBuf)
		mo, cnt := v.edges.matricesOffset, len(v.edges.mesh)*16
		edgesBuf = dpPad8(append(edgesBuf, bin[mo:mo+cnt*4]...))
		if !bp.hasEdge {
			cpFail("%s: viewer has edges, dbx has none", path)
		}
		if bp.edgeTotal != len(v.edges.mesh) {
			cpFail("%s: dbx edge instances %d != viewer %d", path, bp.edgeTotal, len(v.edges.mesh))
		}
		meshIdx := make([]int, len(v.edges.mesh))
		for i, m := range v.edges.mesh {
			meshIdx[i] = edgeIndex[m]
		}
		links := make([]any, len(v.edges.links))
		for i, l := range v.edges.links {
			links[i] = dpO("parts", l.parts, "first", l.first, "count", l.count)
		}
		edgeBlueprints.set(path, dpO("matricesOffset", base, "instances", len(v.edges.mesh), "mesh", meshIdx, "links", links))
		ebOf[path] = &ebInfo{meshIdx, v.edges.links}
	}

	// ---- per asset description
	matOf := func(ai int, name any) any {
		want := strings.ToLower(dpNN(name))
		for _, q := range h.Assets[ai].Parts {
			if strings.ToLower(dpPartName(q)) == want {
				return h.Materials[q.Material].Name
			}
		}
		return nil
	}
	packPartOf := func(ai int, name any) int {
		want := strings.ToLower(dpJsString(name))
		for i, q := range h.Assets[ai].Parts {
			if strings.ToLower(dpPartName(q)) == want {
				return i
			}
		}
		return -1
	}
	nameStr := func(v any) string {
		s, ok := v.(string)
		if !ok {
			cpFail("part name %v is not a string", dpJsString(v))
		}
		return s
	}
	assets := map[string]*dpAsset{}
	assetsObj := dpNewObj()
	for _, ai := range metadataAssets {
		bp, path := bps[ai], h.Assets[ai].Path
		eb := ebOf[path]
		linkIdx := make([][]int, len(bp.parts))
		for i := range linkIdx {
			linkIdx[i] = []int{}
		}
		if eb != nil {
			for li, l := range eb.links {
				for _, pi := range l.parts {
					linkIdx[pi] = append(linkIdx[pi], li)
				}
			}
		}
		adj := make([][]string, len(bp.parts))
		addAdj := func(i int, name string) {
			for _, x := range adj[i] {
				if x == name {
					return
				}
			}
			adj[i] = append(adj[i], name)
		}
		for _, l := range bp.partLinks {
			a, b := -1, -1
			for i, p := range bp.parts {
				if p.name == l[0] && a < 0 {
					a = i
				}
				if p.name == l[1] && b < 0 {
					b = i
				}
			}
			if a >= 0 && b >= 0 {
				addAdj(a, nameStr(bp.parts[b].name))
				addAdj(b, nameStr(bp.parts[a].name))
			}
		}
		inTable := map[string]bool{}
		for _, e := range T.list {
			if e.asset == ai {
				inTable[strings.ToLower(dpPartName(h.Assets[ai].Parts[e.part]))] = true
			}
		}
		A := &dpAsset{path: path, bp: bp}
		var rubble any
		if r, ok := assetRubble[path]; ok {
			rubble = r
		}
		parts := make([]any, len(bp.parts))
		for i, p := range bp.parts {
			sort.Slice(adj[i], func(x, y int) bool { return cpCmp(adj[i][x], adj[i][y]) < 0 })
			ap := dpAPart{index: i, name: p.name, material: matOf(ai, p.name), flags: p.flags, translation: p.translation, links: linkIdx[i], adjacent: adj[i], states: p.states}
			if ap.adjacent == nil {
				ap.adjacent = []string{}
			}
			ap.inTable = inTable[strings.ToLower(dpNN(p.name))]
			A.parts = append(A.parts, ap)
			states := make([]any, len(p.states))
			for si, s := range p.states {
				states[si] = dpO("health", s.health, "mesh", s.mesh, "effects", s.effects, "explosion", s.explosion, "spawnedBanger", s.spawnedBanger, "loosePart", s.loosePart, "loosePartArray", s.loosePartArray)
			}
			parts[i] = dpO("index", i, "name", p.name, "material", ap.material, "inTable", ap.inTable,
				"flags", dpO("supported", p.flags[0], "fragile", p.flags[1], "loadBearing", p.flags[2], "canTriggerCollapse", p.flags[3], "canCollapse", p.flags[4]),
				"translation", p.translation[:], "links", linkIdx[i], "adjacent", ap.adjacent, "states", states)
		}
		edgeMeshesOf := []int{}
		var linksOut []any = []any{}
		if eb != nil {
			set := map[int]bool{}
			for _, m := range eb.mesh {
				set[m] = true
			}
			edgeMeshesOf = dpSortedKeys(set)
			linksOut = make([]any, len(eb.links))
			for i, l := range eb.links {
				names := make([]string, len(l.parts))
				for k, pi := range l.parts {
					names[k] = nameStr(bp.parts[pi].name)
				}
				linksOut[i] = dpO("parts", names, "first", l.first, "count", l.count)
			}
		}
		effComps := make([]any, len(bp.effComps))
		for i, e := range bp.effComps {
			effComps[i] = dpO("name", e.name, "linkToHealthState", e.linkToHealth, "offset", e.offset[:], "probability", e.probability, "effects", e.effects)
		}
		children := make([]any, len(bp.children))
		for i, c := range bp.children {
			if len(c.transform) < 15 {
				cpFail("child object transform of %s is not a matrix", path)
			}
			lt := make([]float64, 3)
			for k := 0; k < 3; k++ {
				lt[k] = dpR3(dpNum(c.transform[12+k], "child transform"))
			}
			children[i] = dpO("blueprint", c.blueprint, "part", c.part, "localTranslation", lt)
		}
		// Assets added only for their state effects are no buildings: no collapse entry (the reader then never makes them a collapse building).
		var collapse any
		if !byStateEffects[ai] {
			collapse = dpO("destroyRuinPartPercentage", bp.destroyRuin, "manyPartsDestroyedPercentage", bp.manyParts, "aboutToBeDestroyedTime", bp.aboutToBe, "animation", bp.animation, "rubble", rubble)
		}
		A.obj = dpO("blueprint", bp.blueprint, "collapse", collapse,
			"viewerIndexOrder", "parts are in the blueprint Components order (= viewer part index = PartLink / edge part index)",
			"edgeMeshes", edgeMeshesOf, "links", linksOut, "parts", parts, "effectComponents", effComps, "childObjects", children)
		assets[path] = A
		assetsObj.set(path, A.obj)
	}

	// ---- entries
	paneOf := map[[2]uint32]int{}
	for p := 0; p < len(paneRec)/2; p++ {
		paneOf[[2]uint32{paneRec[2*p], paneRec[2*p+1]}] = p
	}
	var entries []*dpRow
	rows := map[int]*dpRow{}
	for i, e := range T.list {
		if e.material != "Brick" {
			continue
		}
		a := h.Assets[e.asset]
		pName := a.Parts[e.part].Name
		bp := bps[e.asset]
		if pName == nil {
			cpFail("table entry %d: part without a name", i)
		}
		want := strings.ToLower(*pName)
		var part *dpBPPart
		for k := range bp.parts {
			if strings.ToLower(dpNN(bp.parts[k].name)) == want {
				part = &bp.parts[k]
				break
			}
		}
		row := &dpRow{i: i, instance: e.instance, asset: a.Path, part: *pName, dbxPart: -1, panes: []int{}}
		var dead []string
		seen := map[string]bool{}
		if part != nil {
			for _, s := range part.states {
				if hf, ok := s.health.(float64); ok && hf == 0 {
					for _, ef := range s.effects {
						if !seen[ef] {
							seen[ef] = true
							dead = append(dead, ef)
						}
					}
				}
			}
			row.dbxPart = part.index
			row.effectOffset = part.translation
			row.links = assets[a.Path].parts[part.index].links
			row.adjacent = assets[a.Path].parts[part.index].adjacent
		} else {
			row.links, row.adjacent = []int{}, []string{}
		}
		row.effects = dead
		if row.effects == nil {
			row.effects = []string{}
		}
		if e.box != nil {
			lc := [3]float64{dpR3((e.box[0] + e.box[3]) / 2), dpR3((e.box[1] + e.box[4]) / 2), dpR3((e.box[2] + e.box[5]) / 2)}
			row.localCentre = &lc
		}
		rows[i] = row
		entries = append(entries, row)
	}
	// ObjectSets: child object -> part
	var attach []dpAttach
	for _, ai := range sortedWall {
		bp := bps[ai]
		for _, B := range instsOf[ai] {
			o := B * dpInstWords
			var R [9]float64
			for k := range R {
				R[k] = float64(f[o+k])
			}
			t := [3]float64{float64(f[o+9]), float64(f[o+10]), float64(f[o+11])}
			for _, c := range bp.children {
				cai, ok := byBp[strings.ToLower(c.blueprint)]
				if !ok {
					continue
				}
				if len(c.transform) < 15 {
					cpFail("child transform too short")
				}
				l := func(k int) float64 { return dpNum(c.transform[k], "child transform") }
				p := [3]float64{
					float64(l(12)*R[0]) + float64(l(13)*R[3]) + float64(l(14)*R[6]) + t[0],
					float64(l(12)*R[1]) + float64(l(13)*R[4]) + float64(l(14)*R[7]) + t[1],
					float64(l(12)*R[2]) + float64(l(13)*R[5]) + float64(l(14)*R[8]) + t[2]}
				best, bi := math.Inf(1), -1
				for _, ci := range instsOf[cai] {
					q := ci * dpInstWords
					if d := dpHypot(float64(f[q+9])-p[0], float64(f[q+10])-p[1], float64(f[q+11])-p[2]); d < best {
						best, bi = d, ci
					}
				}
				if best > dpMatchM {
					continue
				}
				q := bi * dpInstWords
				parts := h.Assets[cai].Parts
				entry := -1
				if len(parts) == 1 {
					entry = T.index(bi, 0)
				}
				var pane []int
				for k := range parts {
					if pid, ok := paneOf[[2]uint32{uint32(bi), uint32(k)}]; ok {
						pane = append(pane, pid)
					}
				}
				row := dpAttach{building: B, buildingAsset: h.Assets[ai].Path, part: c.part, child: bi, childAsset: h.Assets[cai].Path, entry: -1, x: dpR3(float64(f[q+9])), y: dpR3(float64(f[q+10])), z: dpR3(float64(f[q+11]))}
				switch {
				case entry >= 0:
					row.kind, row.entry = "entry", entry
				case len(pane) > 0:
					row.kind = "pane"
				default:
					row.kind = "static"
				}
				if len(pane) > 0 {
					row.panes = pane
				}
				attach = append(attach, row)
			}
		}
	}
	sort.SliceStable(attach, func(a, b int) bool {
		if attach[a].building != attach[b].building {
			return attach[a].building < attach[b].building
		}
		return attach[a].child < attach[b].child
	})
	byPart := map[string]*dpRow{}
	for _, r := range entries {
		byPart[fmt.Sprintf("%d/%s", r.instance, strings.ToLower(r.part))] = r
	}
	var orphans []any
	for _, a := range attach {
		pn := nameStr(a.part)
		dep := dpDep{instance: a.child, asset: a.childAsset, kind: a.kind, entry: a.entry, panes: a.panes, x: a.x, y: a.y, z: a.z}
		if r := byPart[fmt.Sprintf("%d/%s", a.building, strings.ToLower(pn))]; r != nil {
			r.dependents = append(r.dependents, dep)
		} else {
			orphans = append(orphans, dpO(append([]any{"building", a.building, "part", pn}, dep.fields()...)...))
		}
	}
	// glass panes
	paneLinks := dpNewObj()
	boxCache := map[int][][]float64{}
	geoWalls := func(ai, pi int, A *dpAsset) []string {
		boxes, ok := boxCache[ai]
		if !ok {
			boxes = dpPartBoxes(pack, ai)
			boxCache[ai] = boxes
		}
		b := boxes[pi]
		if b == nil {
			return nil
		}
		c := [3]float64{(b[0] + b[3]) / 2, (b[1] + b[4]) / 2, (b[2] + b[5]) / 2}
		m := dpGeoPaneM
		var inside, overlap []string
		for _, w := range A.parts {
			if w.material != "Brick" || !w.inTable {
				continue
			}
			wi := packPartOf(ai, w.name)
			if wi < 0 || boxes[wi] == nil {
				continue
			}
			wb := boxes[wi]
			if c[0] >= wb[0]-m && c[0] <= wb[3]+m && c[1] >= wb[1]-m && c[1] <= wb[4]+m && c[2] >= wb[2]-m && c[2] <= wb[5]+m {
				inside = append(inside, nameStr(w.name))
			}
			if b[0] <= wb[3]+m && b[3] >= wb[0]-m && b[1] <= wb[4]+m && b[4] >= wb[1]-m && b[2] <= wb[5]+m && b[5] >= wb[2]-m {
				overlap = append(overlap, nameStr(w.name))
			}
		}
		if len(inside) > 0 {
			return inside
		}
		return overlap
	}
	partByName := func(A *dpAsset, nm string) *dpAPart {
		for i := range A.parts {
			if A.parts[i].name == any(nm) {
				return &A.parts[i]
			}
		}
		return nil
	}
	for _, ai := range sortedWall {
		A := assets[h.Assets[ai].Path]
		for _, B := range instsOf[ai] {
			for _, gp := range A.parts {
				if gp.material != "Glass_breakable" {
					continue
				}
				pi := packPartOf(ai, gp.name)
				if pi < 0 {
					continue
				}
				pid, ok := paneOf[[2]uint32{uint32(B), uint32(pi)}]
				if !ok {
					continue
				}
				var walls []string
				via := "partlink"
				for _, nm := range gp.adjacent {
					if p := partByName(A, nm); p != nil && p.material == "Brick" {
						walls = append(walls, nm)
					}
				}
				if len(walls) == 0 {
					if g := geoWalls(ai, pi, A); len(g) > 0 {
						walls, via = g, "geometry"
					} else {
						via = "none"
					}
				}
				ents := make([]int, len(walls))
				for k, nm := range walls {
					ents[k] = -1
					if r := byPart[fmt.Sprintf("%d/%s", B, strings.ToLower(nm))]; r != nil {
						ents[k] = r.i
					}
				}
				if walls == nil {
					walls = []string{}
				}
				paneLinks.set(strconv.Itoa(pid), dpO("instance", B, "part", gp.name, "walls", walls, "via", via, "entries", ents))
				for _, e := range ents {
					if e >= 0 {
						rows[e].panes = append(rows[e].panes, pid)
					}
				}
			}
		}
	}
	for _, r := range entries {
		sort.Ints(r.panes)
	}
	// attached parts
	for i, e := range T.list {
		path := h.Assets[e.asset].Path
		if e.material == "Brick" || !dpIn(dpBrAttMats, e.material) || !dpAnyContains(path, dpBrAttAssets) {
			continue
		}
		A := assets[path]
		name := h.Assets[e.asset].Parts[e.part].Name
		var walls []*dpRow
		if A != nil {
			want := "undefined"
			if name != nil {
				want = strings.ToLower(*name)
			}
			var bpPart *dpAPart
			for k := range A.parts {
				if strings.ToLower(dpNN(A.parts[k].name)) == want {
					bpPart = &A.parts[k]
					break
				}
			}
			if bpPart != nil {
				for _, nm := range bpPart.adjacent {
					if p := partByName(A, nm); p != nil && p.material == "Brick" {
						if r := byPart[fmt.Sprintf("%d/%s", e.instance, strings.ToLower(nm))]; r != nil {
							walls = append(walls, r)
						}
					}
				}
			}
		}
		if len(walls) != 1 {
			cpFail("attached part %s (instance %d): %d linked table walls, expected 1", path, e.instance, len(walls))
		}
		walls[0].dependents = append(walls[0].dependents, dpDep{instance: e.instance, asset: path, kind: "entry", entry: i, x: dpR3(e.x), y: dpR3(e.y), z: dpR3(e.z)})
	}

	// ---- sounds
	soundBase := fe + "/sound/wav/"
	sounds := dpNewObj()
	sounds.set("Sound/Explosions/Pre_Rendered_Destruction", dpStrs(dpListDir(soundBase+"Sound/Explosions/Pre_Rendered_Destruction")))
	for _, d := range dpListDir(soundBase + "Sound/Explosions/Particle_Tails_2") {
		sounds.set("Sound/Explosions/Particle_Tails_2/"+d, dpStrs(dpListDir(soundBase+"Sound/Explosions/Particle_Tails_2/"+d)))
	}

	// ---- BD-S4a standing per-part meshes
	worldBin := dpReadFile(filepath.Join(worldDir, "world.bin"))
	inputs.set("world/world.bin", dpO("size", len(worldBin), "sha256", dpSha(worldBin)))
	placeAt := map[int][3]float64{}
	for _, wbv := range dpArr(W.get("batches"), "world batches") {
		wb := dpObjOf(wbv, "world batch")
		mo := dpInt(wb.get("matrices_offset"), "matrices_offset")
		for slot, pnv := range dpArr(wb.get("instances"), "world batch instances") {
			pn := dpInt(pnv, "placement")
			if _, ok := placeAt[pn]; ok {
				continue
			}
			o := mo + slot*64
			rd := func(k int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(worldBin[o+k:]))) }
			placeAt[pn] = [3]float64{rd(48), rd(52), rd(56)}
		}
	}
	var pbuf []byte
	pdedupe := map[string]int{}
	ptextures := dpNewObj()
	takePartBatch := func(bi int) *dpObj {
		b := dpObjOf(dpAt(Dbatches, bi), "part batch")
		var start int
		if u, ok := b.get("uv0_offset").(float64); ok {
			start = int(u)
		} else {
			start = dpInt(b.get("positions_offset"), "positions_offset")
		}
		end := dpBatchEnd(b)
		offs := dpOffsets(b, false)
		if !dpIncreasing(offs) || start%4 != 0 {
			cpFail("part batch %d: attribute order / alignment changed", bi)
		}
		data := bin[start:end]
		var kb strings.Builder
		kb.WriteString(dpSha(data))
		for _, x := range offs {
			kb.WriteString("," + strconv.Itoa(int(x)-start))
		}
		key := kb.String()
		base, ok := pdedupe[key]
		if !ok {
			base = len(pbuf)
			pbuf = dpPad8(append(pbuf, data...))
			pdedupe[key] = base
		}
		re := func(x any) any {
			if f, ok := x.(float64); ok {
				return f - float64(start) + float64(base)
			}
			return dpUndefined
		}
		dpAddTextures(b, W, ptextures)
		over := dpO("instances", dpUndefined, "uv0_offset", re(b.get("uv0_offset")), "uv1_offset", re(b.get("uv1_offset")))
		if b.get("slots") != dpUndefined && b.get("slots") != nil {
			over.set("slots", dpRebaseSlots(b.get("slots"), re))
		}
		over.set("positions_offset", re(b.get("positions_offset")))
		over.set("normals_offset", re(b.get("normals_offset")))
		over.set("indices_offset", re(b.get("indices_offset")))
		return dpSpread(b, over)
	}
	partMeshes := dpNewObj()
	isWreck := func(nm string) bool { return dpIn(dpWreckMeshAssets, nm) }
	placements := dpObjOf(D.get("placements"), "placements")
	for _, pm := range partMeshAsset {
		nm, ai := pm.name, pm.ai
		bp := bps[ai]
		v := viewerOf[strings.ToLower(bp.blueprint)]
		if v == nil {
			cpFail("%s: no viewer blueprint", nm)
		}
		type plc struct {
			placement int
			set       any
			at        [3]float64
		}
		var plist []plc
		for _, k := range placements.order() {
			r := dpObjOf(placements.vals[k], "placement")
			if bv, ok := r.get("blueprint").(float64); !ok || int(bv) != v.idx {
				continue
			}
			pn, _ := strconv.Atoi(k)
			if at, ok := placeAt[pn]; ok {
				plist = append(plist, plc{pn, r.get("set"), at})
			}
		}
		instances := dpNewObj()
		setsUsed := map[int]bool{}
		for _, i := range instsOf[ai] {
			o := i * dpInstWords
			best := math.Inf(1)
			hit := -1
			for qi, q := range plist {
				if d := dpHypot(q.at[0]-float64(f[o+9]), q.at[1]-float64(f[o+10]), q.at[2]-float64(f[o+11])); d < best {
					best, hit = d, qi
				}
			}
			if hit < 0 || best > dpMatchM {
				continue
			}
			instances.set(strconv.Itoa(i), dpO("placement", plist[hit].placement, "set", plist[hit].set))
			setsUsed[dpInt(plist[hit].set, "set")] = true
		}
		names := make([]string, len(bp.parts))
		for i, p := range bp.parts {
			names[i] = strings.ToLower(dpNN(p.name))
		}
		indexOf := func(s string) int {
			for i, x := range names {
				if x == s {
					return i
				}
			}
			return -1
		}
		packParts := h.Assets[ai].Parts
		packToViewer := make([]int, len(packParts))
		for i, q := range packParts {
			packToViewer[i] = indexOf(strings.ToLower(dpPartName(q)))
		}
		if isWreck(nm) {
			var free []int
			for i, q := range packParts {
				if packToViewer[i] < 0 && q.InitialOn {
					free = append(free, i)
				}
			}
			for vi, name := range names {
				has := false
				for _, x := range packToViewer {
					if x == vi {
						has = true
					}
				}
				if name == "" && !has && len(free) > 0 {
					packToViewer[free[0]] = vi
					free = free[1:]
				}
			}
		}
		meshBatches := func(mesh any, set int) []any {
			out := []any{}
			if dpIsNull(mesh) {
				return out
			}
			list := dpAt(dpGet(dpAt(v.meshes, mesh), "batches"), set)
			if dpIsNull(list) {
				cpFail("%s: mesh %s has no batch for set %d", nm, dpJsString(mesh), set)
			}
			for _, bv := range dpArr(list, "batch list") {
				if g, _ := dpObjOf(dpAt(Dbatches, bv), "batch").get("glass").(bool); !g {
					out = append(out, takePartBatch(dpInt(bv, "batch")))
				}
			}
			return out
		}
		wreck := isWreck(nm)
		wreckOf := func(vp dpVPart, i int) any {
			di := -1
			for k, st := range bp.parts[i].states {
				if hf, ok := st.health.(float64); ok && hf == 0 {
					di = k
					break
				}
			}
			var mesh any = nil
			if di >= 0 {
				mesh = dpAt(vp.states, di)
			}
			if dpIsNull(mesh) || mesh == v.meshOf(vp) {
				return nil
			}
			return mesh
		}
		sets := dpNewObj()
		for _, set := range dpSortedKeys(setsUsed) {
			parts := make([]any, len(v.parts))
			for i, vp := range v.parts {
				parts[i] = meshBatches(v.meshOf(vp), set)
			}
			always := []any{}
			for _, mesh := range v.always {
				always = append(always, meshBatches(mesh, set)...)
			}
			so := dpO("parts", parts, "always", always)
			if wreck {
				wr := make([]any, len(v.parts))
				for i, vp := range v.parts {
					if m := wreckOf(vp, i); m == nil {
						wr[i] = []any{}
					} else {
						wr[i] = meshBatches(m, set)
					}
				}
				so.set("wreck", wr)
			}
			sets.set(strconv.Itoa(set), so)
		}
		partNames := make([]any, len(bp.parts))
		for i, p := range bp.parts {
			partNames[i] = p.name
		}
		partMeshes.set(h.Assets[ai].Path, dpO("name", nm, "blueprint", bp.blueprint, "parts", len(v.parts), "partNames", partNames, "packToViewer", packToViewer, "instances", instances, "sets", sets))
	}

	// ---- files
	effectsObj := dpNewObj()
	sort.SliceStable(effectOrder, func(i, j int) bool { return dpLocaleCmp(effectOrder[i], effectOrder[j]) < 0 })
	for _, k := range effectOrder {
		effectsObj.set(k, effectCache[k])
	}
	entriesOut := make([]any, len(entries))
	for i, r := range entries {
		var lc any
		if r.localCentre != nil {
			lc = r.localCentre[:]
		}
		deps := make([]any, len(r.dependents))
		for k, d := range r.dependents {
			deps[k] = dpO(d.fields()...)
		}
		entriesOut[i] = dpO("i", r.i, "instance", r.instance, "asset", r.asset, "part", r.part, "dbxPart", r.dbxPart, "effects", r.effects, "effectOffset", r.effectOffset[:],
			"localCentre", lc, "links", r.links, "adjacent", r.adjacent, "panes", r.panes, "dependents", deps)
	}
	if orphans == nil {
		orphans = []any{}
	}
	partsDoc := dpO("schema", 1, "tool", dpO("name", "build-destruction-pack", "version", 1, "by", "scripts/build-destruction-pack.js"), "tableSize", len(T.list), "matchMetres", dpMatchM,
		"effects", effectsObj, "assets", assetsObj, "entries", entriesOut, "orphans", orphans, "paneLinks", paneLinks, "sounds", sounds)
	edgesDoc := dpO("schema", 1, "binary", "edges.bin", "binaryBytes", len(edgesBuf), "note", "meshes[].batch is the destruction.json batch entry with every offset rebased to edges.bin (uv0, uv1, slots, positions f32x3, normals i8x3, indices u32); blueprints[asset].matricesOffset = 16 floats per edge instance (placement-local column-major, as destruction.bin); links[].parts are blueprint part indices (see parts.json assets[asset].parts[].index)",
		"textures", textures, "meshes", edgeMeshes, "blueprints", edgeBlueprints)
	collapseDoc := dpO("schema", 1, "binary", "collapse.bin", "binaryBytes", len(cbuf), "note", "assets[path]: rubble.batch / clip.batch are destruction.json batch entries with every offset (incl. bones_offset of the skinned clip mesh) rebased to collapse.bin; clip poses = frames x bones x (px py pz qx qy qz qw) f32 at posesOffset; duration in seconds; when = part index of the ruin_downed state (BD0 section 2).",
		"textures", ctextures, "assets", collapseAssets)
	partsIndexDoc := dpO("schema", 1, "binary", "parts.bin", "binaryBytes", len(pbuf), "note", "assets[packAssetPath]: instances{packInstance -> {placement = world placement number, set}}; sets[set].parts[viewerPart] = non-glass batch descriptors (destruction.json batch entries, offsets rebased to parts.bin, geometry shared between sets); always = meshes of the blueprint that never go; wreck[viewerPart] (WRECK_MESH_ASSETS only) = batches of the health-0 state mesh of the part, drawn when the part breaks; packToViewer[packPartIndex] = viewer part index or -1",
		"textures", ptextures, "assets", partMeshes)
	js := func(v any) []byte { return []byte(dpStringify(v, "") + "\n") }
	files := []dpFile{{"collapse.json", js(collapseDoc)}, {"collapse.bin", cbuf}, {"parts.json", js(partsDoc)}, {"edges.json", js(edgesDoc)}, {"edges.bin", edgesBuf}, {"parts-index.json", js(partsIndexDoc)}, {"parts.bin", pbuf}}
	mf := dpNewObj()
	for _, fl := range files {
		mf.set(fl.name, dpO("size", len(fl.data), "sha256", dpSha(fl.data)))
	}
	manifest := dpO("schema", 1, "files", mf, "inputs", inputs, "dbxInputs", dpO("count", len(dbxInputs.keys), "sha256", dpSha([]byte(dpStringify(dbxInputs, "")))))
	files = append(files, dpFile{"manifest.json", []byte(dpStringify(manifest, " ") + "\n")})
	_ = reordered
	return files, fmt.Sprintf("%d entries, %d assets, %d edge meshes, %d attach, %d orphans, %d paneLinks, %d effects", len(entries), len(assets), len(edgeMeshes), len(attach), len(orphans), len(paneLinks.keys), len(effectOrder))
}

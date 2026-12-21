package main

// build_weapons.py main(): the part `weapons` of `bc2export world`.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"bc2export/internal/shsurvey"
)

var wNotDiffuseName = regexp.MustCompile(`(?i)^(oc(rgb)?_|envmap)`)

// shaderTextures is the textures of materials.json shaders[name] in register order (the order build_materials wrote them: a register's
// path first, then its other paths), nil when there is no such shader.
func (e *wExport) shaderTextures(name string) ([]string, bool) {
	sh := asMap(e.shaders[name])
	if sh == nil {
		return nil, false
	}
	by := asMap(sh["textures_by_register"])
	regs := make([]int, 0, len(by))
	byInt := map[int]map[string]any{}
	for k, v := range by {
		n := 0
		fmt.Sscan(k, &n)
		regs = append(regs, n)
		byInt[n] = asMap(v)
	}
	sort.Ints(regs)
	var out []string
	for _, r := range regs {
		out = append(out, asStr(byInt[r]["path"]))
		for _, o := range wlList(byInt[r]["other_paths"]) {
			out = append(out, asStr(o))
		}
	}
	return out, true
}

// choosePaths is choose_paths: the colour texture by name roles ("" for None).
func choosePaths(lib *wLib, textures []string) (string, error) {
	var paths []string
	seen := map[string]bool{}
	for _, p := range textures {
		if seen[p] {
			continue
		}
		seen[p] = true
		ok, err := lib.loadable(p)
		if err != nil {
			return "", err
		}
		if ok {
			paths = append(paths, p)
		}
	}
	base := func(p string) string { return p[strings.LastIndex(p, "/")+1:] }
	var plain, detail, grime []string
	for _, p := range paths {
		n := base(p)
		if wNotColour.MatchString(n) {
			continue
		}
		dt := strings.HasPrefix(strings.ToLower(n), "dt_")
		switch {
		case !dt:
			plain = append(plain, p)
		case !wGrime.MatchString(n):
			detail = append(detail, p)
		}
		if wGrime.MatchString(n) {
			grime = append(grime, p)
		}
	}
	for _, l := range [][]string{plain, detail, grime} {
		if len(l) > 0 {
			return l[0], nil
		}
	}
	return "", nil
}

type wPlanned struct {
	number int
	plan   *wPlan
	prim   *wPrim
}

func worldWeapons(c *worldCtx) error {
	// the replays' kill keys (embedded: frozen/replay_keys_*.json)
	keySet, err := frozenReplayKeys()
	if err != nil {
		return err
	}
	// the exports (parallel: each unpacks the dbx, anim and materials steps of its map)
	exports := make([]*wExport, len(weaponMaps))
	errs := make([]error, len(weaponMaps))
	var wg sync.WaitGroup
	for i, name := range weaponMaps {
		if mapFolder(name) == mapFolder(c.mapName) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			exports[i], errs[i] = c.weaponExport(name)
		}()
	}
	for i, name := range weaponMaps {
		if mapFolder(name) == mapFolder(c.mapName) {
			exports[i], errs[i] = c.weaponExport(name) // the shared scratch export of the context
		}
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			return fmt.Errorf("export %s: %w", weaponMaps[i], e)
		}
	}
	instancesOf := map[*wExport]map[string][]wInstance{}
	for _, e := range exports {
		inst, err := e.readInstances()
		if err != nil {
			return err
		}
		instancesOf[e] = inst
		for k := range inst {
			keySet[k] = true
		}
	}
	keys := make([]string, 0, len(keySet))
	for k := range keySet {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	mappingOf := map[*wExport]map[string]*wEntry{}
	for _, e := range exports {
		paths := map[string]string{}
		for _, stem := range e.stems {
			paths[strings.ToLower(stem)] = stem
		}
		mappingOf[e] = wMapKeys(keys, instancesOf[e], paths)
	}
	mapping := map[string]*wEntry{}
	owner := map[string]*wExport{}
	for _, key := range keys {
		owner[key] = exports[0]
		for _, e := range exports {
			if mappingOf[e][key].mesh != "" {
				owner[key] = e
				break
			}
		}
		mapping[key] = mappingOf[owner[key]][key]
	}
	source := map[string]*wExport{}
	for _, key := range keys {
		if m := mapping[key].mesh; m != "" {
			if _, ok := source[m]; !ok {
				source[m] = owner[key]
			}
		}
	}
	for _, h := range wHandMeshes {
		for _, e := range exports {
			if _, ok := e.stems[strings.ToLower(h.mesh)]; ok {
				if _, done := source[h.mesh]; !done {
					source[h.mesh] = e
				}
				break
			}
		}
		if source[h.mesh] == nil {
			return fmt.Errorf("hand mesh %s in no export", h.mesh)
		}
	}

	// skeleton from the first export
	skelDoc, err := readPyJSON(foldPath(exports[0].dir, wSkeleton1))
	if err != nil {
		return err
	}
	skeleton := wSkeleton(skelDoc)
	names := make([]string, len(skeleton))
	for i, b := range skeleton {
		names[i] = b.name
	}
	attach := wIndexOf(names, wAttachBone)

	// shader dump keys
	dumpKeys := map[string]string{}
	addKey := func(k string) {
		if _, ok := dumpKeys[strings.ToLower(k)]; !ok {
			dumpKeys[strings.ToLower(k)] = k
		}
	}
	{ // in process: every material of the arica and oasis shader databases
		for i, name := range weaponMaps {
			if name != "arica" && name != "oasis" {
				continue
			}
			m, err := loadMap(c.game, name)
			if err != nil {
				return err
			}
			names, err := shaderDumpMaterials(exports[i].st, m)
			if err != nil {
				return fmt.Errorf("shader db %s: %w", name, err)
			}
			for _, n := range names {
				addKey(n)
			}
		}
	}

	lib := newWLib(exports)
	var wm []byte
	{
		// built in process. The materials need the models of weapons.json (name + mesh), which depend only on the mesh set of the
		// key mapping and the hand meshes, not on materials: computed here first, the materials next, the rest of the part after.
		var models []t2wModel
		set := map[string]bool{}
		for _, e := range mapping {
			if e.mesh != "" {
				set[e.mesh] = true
			}
		}
		for _, mesh := range wSortedKeysBool(set) {
			models = append(models, t2wModel{wModelName(mesh), mesh})
		}
		for _, h := range wHandMeshes {
			models = append(models, t2wModel{h.name, h.mesh})
		}
		var inputs []t2wInput
		for i, name := range weaponMaps {
			if name != "arica" && name != "oasis" {
				continue
			}
			dumpDir := filepath.Join(c.tmp, "t2dump") // shared with the objects / soldiers parts when it is this run's map
			if mapFolder(name) != mapFolder(c.mapName) {
				dumpDir = filepath.Join(c.tmp, "t2dump-"+mapFolder(name))
			}
			if ents, derr := os.ReadDir(dumpDir); derr != nil || len(ents) == 0 {
				if err := runShaderDump([]string{"--game", c.game, "--map", name, "--out", dumpDir, "--material", "/"}); err != nil {
					return err
				}
			}
			inputs = append(inputs, t2wInput{name, exports[i], shsurvey.NewSurvey(shsurvey.NewDump(os.DirFS(dumpDir)))})
		}
		res, err := t2WeaponsBuild(inputs, models, 12)
		if err != nil {
			return fmt.Errorf("weaponmat: %w", err)
		}
		wm = res.MatJSON
	}
	matDoc, err := parseOrdered(wm)
	if err != nil {
		return err
	}
	programs := &wMaterials{doc: matDoc, keyOf: matKeyIndex(ojMap(oGet(matDoc, "keys"))), lib: lib, programs: map[string]int{}, materials: map[string]int{}}
	// original DX9 draws (Rust port): rows of this run's level (its material_programs.json), textures into common/weapon_layers
	outDir := filepath.Join(filepath.Dir(filepath.Dir(c.root)), "common")
	orig, err := newOrigDraws(c.game, c.mapName, filepath.Join(c.tmp, "t2dump"), c.st)
	if err != nil {
		return err
	}
	olib, err := newSolTextures(c.st, filepath.Join(outDir, "weapon_layers"))
	if err != nil {
		return err
	}

	blob := &wBlob{}
	models := newOmap()
	modelParts := newOmap() // weapon_parts.json (worldweaponparts.go)
	handName := map[string]wHandMesh{}
	var meshList []string
	{
		set := map[string]bool{}
		for _, e := range mapping {
			if e.mesh != "" {
				set[e.mesh] = true
			}
		}
		meshList = wSortedKeysBool(set)
		for _, h := range wHandMeshes {
			handName[h.mesh] = h
			meshList = append(meshList, h.mesh)
		}
	}
	for _, mesh := range meshList {
		hand, isHand := handName[mesh]
		e := source[mesh]
		stem := e.stems[strings.ToLower(mesh)]
		g, err := e.glb(stem)
		if err != nil {
			return err
		}
		prims := wLoadMesh(g)
		usedBones := newOmap()
		for _, p := range prims {
			for i, b := range p.bones {
				if p.weights[i] > 0.01 {
					n, _ := usedBones.get(names[b])
					k, _ := n.(int)
					usedBones.set(names[b], k+1)
				}
			}
		}
		name := hand.name
		if !isHand {
			name = wModelName(mesh)
		}
		var posePath string
		var havePose bool
		var animSet, animBase string
		if isHand {
			posePath, havePose = e.poses[hand.folder]
			animSet = hand.clipSet
		} else {
			var files, bases []string
			for _, en := range mapping {
				if en.mesh == mesh {
					files = append(files, en.files...)
					bases = append(bases, en.animBases...)
				}
			}
			posePath, havePose = e.poseOf(wSortedSet(files))
			bases = wSortedSet(bases)
			if len(bases) != 1 {
				return fmt.Errorf("%s: AnimBaseSet %v", name, bases)
			}
			animBase = bases[0]
			if v, ok := wAnimChosen[name]; ok {
				animSet = v
			} else {
				animSet = wAnimSets[bases[0]]
			}
		}
		restMuzzle, restBounds := wMuzzleOf(wUsedPositions(prims))
		usage := map[string]*wUsage{}
		var assembled any
		var flash any
		var poseDoc any
		var posed *wAssembly
		if havePose {
			pb, err := os.ReadFile(posePath)
			if err != nil {
				return err
			}
			if poseDoc, err = decodePy(pb); err != nil {
				return err
			}
			pose, odd := wReadPose(poseDoc)
			asm := newWAssembly(skeleton, attach, pose)
			posed = asm
			if len(odd) > 0 {
				fmt.Printf("  WARNING %s: %v\n", name, odd)
			}
			if asm.moves() {
				for _, p := range prims {
					asm.apply(p, names, usage)
				}
				assembled = true
			} else {
				assembled = false
			}
			if pp := pose["jntWpn_Flash"]; len(pp[0]) > 0 {
				if f := asm.where("jntWpn_Flash"); f != nil {
					flash = f
				}
			}
		}
		var planned []wPlanned
		for _, p := range prims {
			if len(p.triangles) == 0 {
				continue
			}
			shaderName := "None"
			if s := p.extra("shader"); s != nil {
				shaderName = oStr(s)
			}
			dbKey, hasKey := dumpKeys[strings.ToLower(mesh+"/"+shaderName)]
			number, program := -1, (*omap)(nil)
			if hasKey {
				offs := make([]int, 0, len(p.uvs))
				for o := range p.uvs {
					offs = append(offs, o)
				}
				number, program, err = programs.of(dbKey, offs, oInt(p.extra("attribute_map", "NORMAL", "offset")))
				if err != nil {
					return err
				}
			}
			var plan *wPlan
			if program != nil && len(program.keys) > 0 {
				var slots []int
				for _, s := range wlList(oGet(program, "slots")) {
					slots = append(slots, oInt(s))
				}
				plan = &wPlan{slots: slots, mapTex: -1}
			} else {
				number = -1
				if textures, ok := e.shaderTextures(mesh + "/" + shaderName); ok {
					var kept []string
					for _, t := range textures {
						if !wNotDiffuseName.MatchString(t[strings.LastIndex(t, "/")+1:]) {
							kept = append(kept, t)
						}
					}
					colour, err := choosePaths(lib, kept)
					if err == errWKey {
						plan = nil
					} else if err != nil {
						return err
					} else {
						plan = &wPlan{mapTex: -1}
						if colour != "" {
							if plan.mapTex, err = lib.use(colour); err != nil {
								return err
							}
						}
					}
				}
			}
			planned = append(planned, wPlanned{number, plan, p})
		}
		sort.SliceStable(planned, func(i, j int) bool {
			a, b := planned[i], planned[j]
			ka := [4]int{b2i(a.number < 0), max(a.number, 0), b2i(a.plan == nil || a.plan.mapTex < 0), 0}
			kb := [4]int{b2i(b.number < 0), max(b.number, 0), b2i(b.plan == nil || b.plan.mapTex < 0), 0}
			if a.plan != nil && a.plan.mapTex >= 0 {
				ka[3] = a.plan.mapTex
			}
			if b.plan != nil && b.plan.mapTex >= 0 {
				kb[3] = b.plan.mapTex
			}
			for k := range ka {
				if ka[k] != kb[k] {
					return ka[k] < kb[k]
				}
			}
			return false
		})
		batch := newWBatch()
		for _, pl := range planned {
			batch.add(pl.prim, pl.plan)
		}
		batch.finishUVs()
		if len(batch.indices) == 0 {
			continue
		}
		subPrims := make([]*wPrim, len(planned))
		for i, pl := range planned {
			subPrims[i] = pl.prim
		}
		draws, elems, err := wOrigDraws(orig, olib, mesh, batch, subPrims)
		if err != nil {
			return err
		}
		pos64 := make([]float64, len(batch.positions))
		for i, v := range batch.positions {
			pos64[i] = float64(v)
		}
		muzzle, bounds := wMuzzleOf(pos64)
		other := newOmap()
		for i, k := range usedBones.keys {
			if !strings.HasPrefix(k, "jntWpn") || k == "jntWpn_0" {
				other.set(k, usedBones.vals[i])
			}
		}
		// merged_groups
		type group struct{ first, count, mat, mapTex, key0, key1 int }
		var groups []group
		for i, s := range batch.subsets {
			num := planned[i].number
			key1 := -1
			if num < 0 {
				key1 = s.mapTex
			}
			if n := len(groups); n > 0 && groups[n-1].key0 == num && groups[n-1].key1 == key1 && groups[n-1].first+groups[n-1].count == s.first {
				groups[n-1].count += s.count
			} else {
				groups = append(groups, group{s.first, s.count, num, key1, num, key1})
			}
		}
		subsets := []any{}
		for _, gr := range groups {
			var mat, mp any
			if gr.mat >= 0 {
				mat = gr.mat
			}
			if gr.mapTex >= 0 {
				mp = gr.mapTex
			}
			subsets = append(subsets, om("first", gr.first, "count", gr.count, "mat", mat, "map", mp))
		}
		var grip any
		if havePose {
			if gp := wGrip(poseDoc, skeleton, names, attach); gp != nil {
				gp.set("ik", wGripSets[animSet])
				if wElbowFromClip[animSet] {
					gp.set("elbow_from_clip", true)
					asMap2 := oGet(gp, "right_arm").(*omap)
					asMap2.set("elbow_from_clip", true)
				}
				grip = gp
			}
		}
		parts := newOmap()
		for _, k := range wSortedKeys(usage) {
			u := usage[k]
			parts.set(k, om("vertices", u.n, "mean_moved", pyRound(u.sum/float64(u.n), 4), "max_moved", pyRound(u.biggest, 4)))
		}
		round4 := func(b [][2]float64) []any {
			out := []any{}
			for _, p := range b {
				out = append(out, []float64{pyRound(p[0], 4), pyRound(p[1], 4)})
			}
			return out
		}
		var pose any
		if havePose {
			rel, _ := filepath.Rel(e.dir, posePath)
			pose = filepath.ToSlash(rel)
		}
		m := om("mesh", mesh, "vertices", batch.vertexCount(), "indices", len(batch.indices), "triangles", len(batch.indices)/3,
			"bounds", round4(bounds), "muzzle", muzzle, "pose", pose, "assembled", assembled,
			"rest_bounds", round4(restBounds), "rest_muzzle", restMuzzle, "flash_joint", flash, "parts_moved", parts,
			"skin_not_on_weapon_joints", other, "subsets", subsets)
		m.set("positions_offset", blob.floats(batch.positions))
		m.set("normals_offset", blob.int8s(batch.normals))
		m.set("uv_offset", blob.floats(batch.uv0))
		m.set("indices_offset", blob.uints(batch.indices))
		m.set("anim_set", animSet)
		if animBase != "" {
			m.set("anim_base_set", animBase) // the dbx AnimBaseSet as is (anim_set = the JS clip set chosen from it)
		}
		slots := newOmap()
		offs := make([]int, 0, len(batch.slots))
		for o := range batch.slots {
			offs = append(offs, o)
		}
		sort.Ints(offs)
		for _, o := range offs {
			slots.set(fmt.Sprint(o), blob.halves(batch.slots[o]))
		}
		m.set("slots", slots)
		m.set("grip", grip)
		if draws != nil {
			m.set("elements_offset", blob.floats(elems)) // solElemSlots float4 per vertex (the original vertex records, see the draws above)
			m.set("draws", draws)
		}
		models.set(name, m)
		if parts := wModelParts(posed, skeleton, names, batch, subPrims); len(parts) > 0 {
			modelParts.set(name, parts)
		}
	}

	keysOut := newOmap()
	for _, key := range keys {
		en := mapping[key]
		var model any
		if en.mesh != "" {
			n := wModelName(en.mesh)
			if models.has(n) {
				model = n
			}
		}
		var class, reason any
		if en.hasClass {
			class = en.class
		}
		if en.reason != "" {
			reason = en.reason
		}
		k := om("model", model, "weapon_class", class, "held", model != nil, "reason", reason)
		if len(en.files) > 0 {
			// main weapon dbx files under Objects/Weapons (no sight / ammo variants, first 3): a port names its weapons by file
			k.set("dbx", en.files)
			k.set("anim_base_set", en.animBases)
		}
		keysOut.set(key, k)
	}
	hands := newOmap()
	for _, h := range wHandMeshes {
		if models.has(h.name) {
			hands.set(fmt.Sprint(h.slot), h.name)
		}
	}
	meta := om("version", 3, "attach_bone", attach, "attach_bone_name", wAttachBone, "textures", lib.listed, "keys", keysOut, "models", models,
		"hands", hands, "prelude", oGet(matDoc, "prelude"), "programs", programs.programOut, "materials", programs.materialOut)
	layers := olib.listed
	if layers == nil {
		layers = []any{}
	}
	meta.set("orig_textures", layers) // files in weapon_layers/ (.dds, or .png for L8 / BGRA8) with the .res sRGB bit
	meta.set("slots", solElemSlots)   // w104: float4 element slots per vertex of elements_offset
	meta.set("skipped", orig.skippedList())
	fmt.Printf("weapons: %d primitives without an original draw\n", len(orig.skipped))
	os.RemoveAll(filepath.Join(outDir, "weapon_textures"))
	for i, d := range lib.files {
		if err := writeFileMk(filepath.Join(outDir, "weapon_textures", fmt.Sprintf("%d.dds", i)), d); err != nil {
			return err
		}
	}
	if err := writeFileMk(filepath.Join(outDir, "weapons.bin"), blob.b); err != nil {
		return err
	}
	if err := writeFileMk(filepath.Join(outDir, "weapons.json"), weaponsJSONDump(meta)); err != nil {
		return err
	}
	if err := writeFileMk(filepath.Join(outDir, "weapon_parts.json"), weaponsJSONDump(om("version", 1, "models", modelParts))); err != nil {
		return err
	}
	fmt.Printf("weapons: %d keys, %d models, %d textures, %d programs, %d materials, bin %d bytes\n", len(keys), len(models.keys), len(lib.listed),
		len(programs.programOut), len(programs.materialOut), len(blob.b))
	return nil
}

// wOrigDraws are the original DX9 draws of a batch (Rust port): `prims[i]` is the source primitive of `batch.subsets[i]`. The records in
// batch order with the composed position (element at offset 0) and normal (element at the NORMAL offset) over xyz; tangent frames of
// pose-moved parts stay as stored. Returns the draw rows {first, count, db_key, vs} (nil = none resolved), the solElemSlots float4 per
// vertex element stream, and puts the rows' textures into olib. Used by the weapons part and the hand-models part.
func wOrigDraws(orig *origDraws, olib *solTextures, mesh string, batch *wBatch, prims []*wPrim) ([]any, []float32, error) {
	var draws []any
	elems := make([]float32, batch.vertexCount()*solElemSlots*4)
	for i, s := range batch.subsets {
		p := prims[i]
		shaderName := "None"
		if v := p.extra("shader"); v != nil {
			shaderName = oStr(v)
		}
		geo := t2sGeoOf(mesh, p.extras)
		skip := func(why string) {
			fmt.Printf("  orig: no draw for %s/%s (%s): %s\n", mesh, shaderName, geo.subsetKey, why)
			orig.skipped = append(orig.skipped, om("model", mesh, "subset", geo.subsetKey, "shader", mesh+"/"+shaderName, "why", why))
		}
		if p.raw == nil {
			skip("no source vertex records")
			continue
		}
		uv := make([]int, 0, len(p.uvs))
		for o := range p.uvs {
			uv = append(uv, o)
		}
		normal := oGet(p.extra("attribute_map", "NORMAL"), "offset")
		dbKey, row, decl, why := orig.rowWhy(mesh, shaderName, uv, oInt(normal), geo)
		if row == nil {
			skip(why)
			continue
		}
		if normal == nil {
			skip("no NORMAL offset in the attribute map")
			continue
		}
		recs := make([]byte, 0, len(s.order)*p.rawStride)
		for _, v := range s.order {
			recs = append(recs, p.raw[v*p.rawStride:(v+1)*p.rawStride]...)
		}
		el, ok := origElements(recs, p.rawStride, decl, solElemSlots)
		if !ok {
			skip("the vertex records do not decode by the row's declaration")
			continue
		}
		for _, d := range decl {
			for k := range s.order {
				at, bv := (k*solElemSlots+d.index)*4, s.base+k
				switch d.offset {
				case 0:
					copy(el[at:at+3], batch.positions[bv*3:bv*3+3])
				case oInt(normal):
					for a := 0; a < 3; a++ {
						el[at+a] = float32(batch.normals[bv*3+a]) / 127
					}
				}
			}
		}
		copy(elems[s.base*solElemSlots*4:], el)
		if err := origTextures(olib, row); err != nil {
			return nil, nil, err
		}
		d := om("first", s.first, "count", s.count, "db_key", dbKey, "vs", row.vsDB)
		if row.state != nil {
			d.set("state", stateJSON(row.state))
		}
		draws = append(draws, d)
	}
	return draws, elems, nil
}

func wSortedKeysBool(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

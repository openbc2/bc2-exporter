package main

// bangers: <map>/bangers/{bangers.json, bangers.bin, textures/}, the loose bodies a break makes (OpenBC2 w149): lamp posts, signs,
// fences, the gate (every SpawnedBanger of every pack asset, as dynamic-props.json `bangers` lists them) and the felled trees (TreeBanger of
// the pack's tree blueprints), with the blocks of the dbx whole (every instance, every field), the Havok shapes and the drawn meshes.
// The file is also a fx-meshes.json (binary, element_slots, meshes, texture_dir, textures: levelfx.go levelFxMeshes, reader bc2-data
// fx_meshes.rs): one mesh per part of a banger mesh, key "<banger>#<part>" lower case, so a tree draws only the parts above the cut.
// Run after the collision pack: bc2export audio --only bangers --map arica --out <data root> (reads <map>/collision-pack.bin).

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bc2export/internal/havok"
)

func init() {
	registerAudioPack(audioPack{name: "bangers", dir: "<map>/bangers", build: buildBangers})
}

type bangersRun struct {
	a        *audioCtx
	px       *projDbx
	dump     *projDump
	c        *worldCtx
	dbs      []ovDB
	olib     *solTextures
	bin      []byte
	meshes   *omap
	skipped  []any
	keep     map[string]map[string]bool // fallback level -> lower-case shader database keys
	problems []any
}

func (r *bangersRun) problem(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	fmt.Println("[bangers] PROBLEM", s)
	r.problems = append(r.problems, s)
}

// block is one partition whole: every instance in file order with its type and all its fields (local refs "<partition>#<GUID>").
func (r *bangersRun) block(partition string) []any {
	out := []any{}
	part := r.px.load(partition)
	if part == nil {
		return out
	}
	cur := projCanon(r.a, partition)
	for _, g := range part.order {
		in := part.inst[g]
		out = append(out, om("guid", strings.ToUpper(g), "type", in.typ, "id", in.id, "fields", r.dump.obj(in.f, cur, nil)))
	}
	return out
}

// components: the part components of one entity with their health states, in the entity's Components order.
func (r *bangersRun) components(partition string, entity *b3Inst) []any {
	out := []any{}
	cur := projCanon(r.a, partition)
	comps, _ := entity.f.get("Components").([]any)
	for _, x := range comps {
		cref, _ := x.(b3Ref)
		comp, _ := r.px.resolve(string(cref), partition)
		if comp == nil || comp.typ != "GameSharedResources.PartComponentData" {
			continue
		}
		states := []any{}
		list, _ := comp.f.get("HealthStates").([]any)
		for _, s := range list {
			ref, _ := s.(b3Ref)
			st, _ := r.px.resolve(string(ref), partition)
			if st == nil {
				r.problem("%s: health state %s does not resolve", partition, ref)
				continue
			}
			states = append(states, om("type", st.typ, "fields", r.dump.obj(st.f, cur, nil)))
		}
		name, _ := comp.f.get("Name").(string)
		out = append(out, om("part", name, "fields", r.dump.obj(comp.f, cur, map[string]bool{"HealthStates": true, "Name": true, "Components": true}), "states", states))
	}
	return out
}

func (r *bangersRun) f32s(v []float64) []any {
	out := []any{}
	for _, x := range v {
		out = append(out, cpF32Short(x))
	}
	return out
}

func (r *bangersRun) points(v [][3]float64) []any {
	out := []any{}
	for _, p := range v {
		out = append(out, r.f32s(p[:]))
	}
	return out
}

// shape appends the leaves under a shape: kind, the part (user data & 0xff: the part index of the instance, re:S1432), the numbers of
// its class, with the translation of a ConvexTranslate above it.
func (r *bangersRun) shape(p *havok.Packfile, o int, move [3]float64, user *uint32, leaves *[]any) {
	s := p.ParseShape(o)
	ud := s.UserData
	if user != nil {
		ud = *user
	}
	leaf := func(kind string, kv ...any) {
		row := om("kind", kind, "user_data", ud, "part", int(ud&0xff), "radius", cpF32Short(s.Radius), "translation", r.f32s(move[:]))
		for i := 0; i < len(kv); i += 2 {
			row.set(kv[i].(string), kv[i+1])
		}
		*leaves = append(*leaves, row)
	}
	switch s.Cls {
	case "hkpMoppBvTreeShape":
		r.shape(p, s.Child, move, user, leaves)
	case "hkpListShape":
		for _, k := range s.Children {
			r.shape(p, k, move, nil, leaves)
		}
	case "hkpConvexTranslateShape":
		t := [3]float64{move[0] + s.Translation[0], move[1] + s.Translation[1], move[2] + s.Translation[2]}
		r.shape(p, s.Child, t, &ud, leaves)
	case "hkpBoxShape":
		leaf("box", "half", r.f32s(s.HalfExtents[:]))
	case "hkpConvexVerticesShape":
		planes := []any{}
		for _, pl := range s.Planes {
			planes = append(planes, r.f32s(pl[:]))
		}
		leaf("convex", "aabb_center", r.f32s(s.AabbCenter[:]), "aabb_half", r.f32s(s.AabbHalf[:]), "vertices", r.points(s.Vertices), "planes", planes)
	case "hkpCylinderShape":
		leaf("cylinder", "a", r.f32s(s.A[:]), "b", r.f32s(s.B[:]), "cyl_radius", cpF32Short(s.CylRadius))
	case "hkpCapsuleShape":
		leaf("capsule", "a", r.f32s(s.A[:]), "b", r.f32s(s.B[:]))
	case "hkpStorageExtendedMeshShape":
		for _, m := range s.MeshStorage {
			st := p.ParseStorage(m)
			tris := []any{}
			for i := 0; i+3 < len(st.Indices16); i += 4 {
				tris = append(tris, st.Indices16[i], st.Indices16[i+1], st.Indices16[i+2])
			}
			leaf("triangles", "vertices", r.points(st.Vertices), "triangles", tris)
		}
		for _, sub := range s.ShapeSubparts {
			// hkpExtendedMeshShape::ShapesSubpart: child shapes under one rotation (xyzw) and translation
			for _, k := range sub.Children {
				before := len(*leaves)
				r.shape(p, k, move, nil, leaves)
				for _, l := range (*leaves)[before:] {
					l.(*omap).set("subpart_rotation", r.f32s(sub.Quat[:]))
					l.(*omap).set("subpart_translation", r.f32s(sub.Trans[:3]))
				}
			}
		}
	default:
		r.problem("shape class %s not written", s.Cls)
	}
}

// havok reads the Havok asset of a PhysicsEntityData: the rigid bodies (motion block + shape leaves), the wrapper's part list and boxes and
// the part rows (name, material) of the asset's dbx.
func (r *bangersRun) havok(ref b3Ref) (out any) {
	if ref == "" || ref == "null" {
		return nil
	}
	i := strings.LastIndex(string(ref), "/")
	partition := projCanon(r.a, string(ref)[:i])
	defer func() {
		if x := recover(); x != nil {
			r.problem("%s: %v", partition, x)
			out = nil
		}
	}()
	d, err := r.c.st.read(partition + ".res")
	if err != nil {
		r.problem("%s: %v", partition, err)
		return nil
	}
	base := bytes.Index(d, []byte(havok.Magic))
	if base < 0 {
		r.problem("%s: no packfile", partition)
		return nil
	}
	p, err := havok.Open(d, base)
	if err != nil {
		r.problem("%s: %v", partition, err)
		return nil
	}
	bodies := []any{}
	for _, o := range p.OfClass("hkpRigidBody") {
		info, mo := p.BodyInfo(o), p.Motion(o)
		leaves := []any{}
		r.shape(p, info.Shape, [3]float64{}, nil, &leaves)
		name := ""
		if info.Name != nil {
			name = *info.Name
		}
		var mass any
		if mo.InvMass > 0 {
			mass = cpF32Short(float64(float32(1 / mo.InvMass)))
		}
		inertia := []any{}
		for _, v := range mo.InvInertia {
			if v > 0 {
				inertia = append(inertia, cpF32Short(float64(float32(1/v))))
			}
		}
		bodies = append(bodies, om("name", name, "motion_type", int(mo.MotionType), "mass", mass, "unit_inertia", inertia, "center_of_mass", r.f32s(mo.CenterOfMass[:]),
			"friction", cpF32Short(mo.Friction), "restitution", cpF32Short(mo.Restitution), "linear_damping", cpF32Short(mo.LinearDamping),
			"angular_damping", cpF32Short(mo.AngularDamping), "matrix", r.f32s(info.Matrix[:]), "shapes", leaves))
	}
	row := om("partition", partition, "bodies", bodies)
	if base != 0 {
		w := pxParseWrapper(d, base, len(p.OfClass("HavokMaterial")))
		boxes, pivots := []any{}, []any{}
		for _, b := range w.aabbs {
			boxes = append(boxes, r.f32s(b[:]))
		}
		for _, v := range w.vec3 {
			pivots = append(pivots, r.f32s(v[:]))
		}
		row.set("part_boxes", boxes)
		row.set("part_pivots", pivots)
	}
	infos := []any{}
	if part := r.px.load(partition); part != nil {
		for _, g := range part.order {
			list, ok := part.inst[g].f.get("PartInfoDatas").([]any)
			if !ok {
				continue
			}
			for _, x := range list {
				if o, ok := x.(*b3Obj); ok {
					infos = append(infos, r.dump.obj(o, partition, nil))
				}
			}
		}
	}
	row.set("part_infos", infos)
	return row
}

// mesh writes one mesh per part (lod0 node with draws) of a mesh GLB; returns the part rows {part, mesh (key), initial, min, max}.
func (r *bangersRun) mesh(key, stem, blueprint string) []any {
	rows := []any{}
	skip := func(part, why string) {
		fmt.Printf("[bangers] %s %s: %s\n", stem, part, why)
		r.skipped = append(r.skipped, om("banger", key, "mesh", stem, "part", part, "why", why))
	}
	data, err := r.c.glbMeshFile(stem)
	var g *vhGlb
	if err == nil {
		g, err = vhParseGlb(stem, data)
	}
	var nodes []int
	if err == nil {
		nodes, err = g.lod0()
	}
	if err != nil {
		skip("", err.Error())
		return rows
	}
	for _, ni := range nodes {
		n := g.doc.Nodes[ni]
		if n.Mesh == nil {
			continue
		}
		part := vhPartName(n.Name)
		var elems []float32
		var indices []uint32
		draws := []any{}
		lo, hi := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}, [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
		db := ""
		nv := 0
		for pi, p := range g.doc.Meshes[*n.Mesh].Primitives {
			ex := ovExtras(p.Extras)
			if ex.zonly || strings.Contains(strings.ToLower(ex.subset), "zonly") {
				continue
			}
			el, idx, row, dbKey, name, why := r.primitive(g, p.Attributes, p.Indices, ex, stem, n.Matrix, db, pi == 0)
			if row == nil {
				skip(part, fmt.Sprintf("primitive %d: %s", pi, why))
				continue
			}
			if len(draws) == 0 {
				db = name
			}
			first := len(indices)
			for _, v := range idx {
				indices = append(indices, v+uint32(nv))
			}
			count := len(el) / (ooSlots * 4)
			pos, _, _ := ovF32s(g, p.Attributes["POSITION"])
			for i := 0; i < count; i++ {
				for k := 0; k < 3; k++ {
					x := float64(pos[i*3+k])
					if len(n.Matrix) == 16 {
						x += n.Matrix[12+k]
					}
					lo[k], hi[k] = math.Min(lo[k], x), math.Max(hi[k], x)
				}
			}
			elems = append(elems, el...)
			nv += count
			draws = append(draws, om("first", first, "count", len(idx), "db_key", dbKey, "vs", row.vsDB, "subset", ex.subset))
		}
		if len(draws) == 0 {
			continue
		}
		eoff := len(r.bin)
		for _, f := range elems {
			r.bin = binary.LittleEndian.AppendUint32(r.bin, math.Float32bits(f))
		}
		ioff := len(r.bin)
		for _, v := range indices {
			r.bin = binary.LittleEndian.AppendUint32(r.bin, v)
		}
		mk := strings.ToLower(key + "#" + part)
		if _, seen := r.meshes.get(mk); seen {
			r.problem("%s: mesh key %s twice", stem, mk)
			continue
		}
		row := om("mesh", stem, "vertices", nv, "elements_offset", eoff, "indices", len(indices), "indices_offset", ioff, "draws", draws)
		if db != "" {
			row.set("db", db)
		}
		r.meshes.set(mk, row)
		var initial any
		if st, ok := vhMap(n.Extras["initial_state_by_blueprint"])[blueprint].(bool); ok {
			initial = st
		}
		rows = append(rows, om("part", part, "mesh", mk, "initial", initial, "min", r.f32s(lo[:]), "max", r.f32s(hi[:])))
	}
	return rows
}

// primitive: the elements (ooSlots float4 per vertex, the node's translation added to the position), indices, program row and database of
// one primitive; a nil row and why when it has none.
func (r *bangersRun) primitive(g *vhGlb, attributes map[string]int, indices *int, ex ovPrimExtras, stem string, matrix []float64, db string, first bool) ([]float32, []uint32, *t2sRow, string, string, string) {
	fail := func(format string, args ...any) ([]float32, []uint32, *t2sRow, string, string, string) {
		return nil, nil, nil, "", "", fmt.Sprintf(format, args...)
	}
	at, ok := attributes["POSITION"]
	if !ok || indices == nil || ex.rawIndex < 0 || ex.rawStride <= 0 || ex.shader == "" {
		return fail("no POSITION, indices, raw records or shader")
	}
	if len(matrix) == 16 && !ooTranslationOnly(matrix) {
		return fail("node matrix %v is not a translation", matrix)
	}
	pos, comps, err := ovF32s(g, at)
	if err != nil || comps != 3 {
		return fail("POSITION: %v (%d components)", err, comps)
	}
	verts := len(pos) / 3
	raw, kind, _, count, err := g.raw(ex.rawIndex)
	if err != nil || kind != "u8" || count != verts*ex.rawStride {
		return fail("raw records: %v", err)
	}
	var row *t2sRow
	var decl []t2Decl
	var form ooRowForm
	var dbKey, name string
	why := ""
search:
	for i := range r.dbs {
		d := &r.dbs[i]
		if (!first && d.name != db) || (d.name != "" && !d.open(r.c)) {
			continue
		}
		for _, k := range []string{stem + "/" + ex.shader, stem + "/" + ex.shader + "_Desert"} {
			dbKey, row, decl, form, why = d.orig.objectRow(k, ex.rawStride, ex.attrs)
			if row != nil || why != "not in the shader database" {
				name = d.name
				break search
			}
		}
	}
	if row == nil {
		return fail("%s (stride %d): %s", ex.shader, ex.rawStride, why)
	}
	el, ok := origElements(raw, ex.rawStride, decl, ooSlots)
	if !ok {
		return fail("records do not decode by the declaration")
	}
	used := make([]int, verts)
	for i := range used {
		used[i] = i
	}
	if w := ooPartsInRange(el, used, decl, form); w != "" {
		return fail("%s", w)
	}
	slot := -1
	for _, d := range decl {
		if d.offset == 0 {
			slot = d.index
		}
	}
	if slot < 0 {
		return fail("the declaration reads no position at offset 0")
	}
	for i := 0; i < verts; i++ {
		for k := 0; k < 3; k++ {
			e := &el[(i*ooSlots+slot)*4+k]
			if math.Abs(float64(*e-pos[i*3+k])) > 1e-3 {
				return fail("record %d differs from POSITION", i)
			}
			if len(matrix) == 16 {
				*e = float32(float64(*e) + matrix[12+k])
			}
		}
	}
	ib, kind, _, n, err := g.raw(*indices)
	if err != nil {
		return fail("%v", err)
	}
	var idx []uint32
	for i := 0; i < n; i++ {
		v := uint32(0)
		switch kind {
		case "u16":
			v = uint32(binary.LittleEndian.Uint16(ib[i*2:]))
		case "u32":
			v = binary.LittleEndian.Uint32(ib[i*4:])
		default:
			return fail("indices are %s", kind)
		}
		if int(v) >= verts {
			return fail("index %d of %d vertices", v, verts)
		}
		idx = append(idx, v)
	}
	r.olib.prefer = nil
	if name != "" {
		for i := range r.dbs {
			if r.dbs[i].name == name {
				r.olib.prefer = r.dbs[i].st
			}
		}
		if r.keep[name] == nil {
			r.keep[name] = map[string]bool{}
		}
		r.keep[name][strings.ToLower(dbKey)] = true
	}
	for _, reg := range origRegs(row) {
		if p := row.tex[reg].Path; p != "" && !r.olib.loadable(p) {
			return fail("texture %s not in the archives", p)
		}
	}
	if err := origTextures(r.olib, row); err != nil {
		return fail("%v", err)
	}
	return el, idx, row, dbKey, name, ""
}

// banger writes the banger `entity` of a partition (a partition may hold other entities: the fence and the body it breaks into): its block,
// Havok asset, part rows and mesh.
func (r *bangersRun) banger(entity *b3Inst, partition string) any {
	canon := projCanon(r.a, partition)
	physicsRef, _ := entity.f.get("PhysicsData").(b3Ref)
	physics, _ := r.px.resolve(string(physicsRef), partition)
	var hk, physicsOut any
	if physics != nil {
		physicsOut = r.dump.obj(physics.f, canon, nil)
		asset, _ := physics.f.get("Asset").(b3Ref)
		hk = r.havok(asset)
	}
	meshRows := []any{}
	stem := ""
	if m, _ := entity.f.get("Mesh").(b3Ref); m != "" && m != "null" {
		stem = projCanon(r.a, string(m)[:strings.LastIndex(string(m), "/")])
		meshRows = r.mesh(dpBase(canon), stem, canon)
	}
	return om("partition", canon, "type", strings.TrimPrefix(entity.typ, "GameSharedResources."), "entity", r.dump.obj(entity.f, canon, map[string]bool{"Components": true}),
		"physics", physicsOut, "havok", hk, "mesh", stem, "meshParts", meshRows, "parts", r.components(partition, entity), "block", r.block(partition))
}

func dpBase(p string) string { return p[strings.LastIndex(p, "/")+1:] }

func buildBangers(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("bangers: %v", x)
		}
	}()
	raw, err := os.ReadFile(filepath.Join(a.out, a.mapID, "collision-pack.bin"))
	if err != nil {
		return nil, err
	}
	pack := dpOpenPack(raw)
	tmp, err := os.MkdirTemp("", "bc2bangers")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	game, m := a.sc.game, a.sc.m
	st, err := openStore(game, tmp, m)
	if err != nil {
		return nil, err
	}
	r := &bangersRun{a: a, px: newProjDbx(newB3Dbx(a)), dump: &projDump{a}, meshes: om(), skipped: []any{}, problems: []any{}, keep: map[string]map[string]bool{},
		c: &worldCtx{game: game, mapName: m.Name, root: tmp, st: st, tmp: tmp}}
	orig, err := newOrigDraws(game, m.Name, filepath.Join(tmp, "t2dump"), st)
	if err != nil {
		return nil, err
	}
	if r.olib, err = newSolTextures(st, filepath.Join(tmp, "textures")); err != nil {
		return nil, err
	}
	r.dbs = []ovDB{{name: "", orig: orig, st: st, opened: true}}
	fallbacks, err := ovFallbackLevels(game, m.Name)
	if err != nil {
		return nil, err
	}
	for _, name := range fallbacks {
		r.dbs = append(r.dbs, ovDB{name: mapFolder(name)})
	}

	records := pack.u32("inst.records")
	placed := map[uint32]int{}
	for o := 0; o+dpInstWords <= len(records); o += dpInstWords {
		placed[records[o+12]]++
	}
	bangers, sources, trees, bushes := om(), []any{}, []any{}, []any{}
	addBanger := func(ref b3Ref, from string) any {
		if ref == "" || ref == "null" {
			return nil
		}
		entity, part := r.px.resolve(string(ref), from)
		if entity == nil {
			r.problem("%s: banger ref %s does not resolve", from, ref)
			return nil
		}
		canon := projCanon(a, part)
		key := strings.ToLower(dpBase(canon))
		if have, seen := bangers.get(key); seen {
			if p, _ := have.(*omap).get("partition"); p != canon {
				r.problem("banger key %s: %s and %v", key, canon, p)
			}
			return key
		}
		bangers.set(key, r.banger(entity, part))
		return key
	}
	for ai, asset := range pack.h.Assets {
		for _, bp := range asset.Blueprints {
			part := r.px.load(bp)
			if part == nil {
				continue
			}
			canon := projCanon(a, bp)
			for _, g := range part.order {
				in := part.inst[g]
				switch {
				case in.typ == "GameSharedResources.PartComponentData":
					name, _ := in.f.get("Name").(string)
					states, _ := in.f.get("HealthStates").([]any)
					for _, s := range states {
						ref, _ := s.(b3Ref)
						hs, _ := r.px.resolve(string(ref), bp)
						if hs == nil {
							continue
						}
						br, _ := hs.f.get("SpawnedBanger").(b3Ref)
						key := addBanger(br, bp)
						if key == nil {
							continue
						}
						var impulse any
						if pr, _ := hs.f.get("SpawnedBangerImpulseParams").(b3Ref); pr != "" && pr != "null" {
							if ip, ipPart := r.px.resolve(string(pr), bp); ip != nil {
								impulse = om("type", ip.typ, "fields", r.dump.obj(ip.f, projCanon(a, ipPart), nil))
							} else {
								r.problem("%s: impulse params %s do not resolve", bp, pr)
							}
						}
						sources = append(sources, om("asset", asset.Path, "assetIndex", ai, "placed", placed[uint32(ai)], "blueprint", canon, "part", name,
							"state", r.dump.obj(hs.f, canon, nil), "banger", key, "impulse", impulse))
					}
				default:
					tb, isTree := in.f.get("TreeBanger").(b3Ref)
					if isTree && tb != "" && tb != "null" {
						var hk any
						if pd, _ := in.f.get("PhysicsData").(b3Ref); pd != "" {
							if ph, _ := r.px.resolve(string(pd), bp); ph != nil {
								as, _ := ph.f.get("Asset").(b3Ref)
								hk = r.havok(as)
							}
						}
						trees = append(trees, om("asset", asset.Path, "assetIndex", ai, "placed", placed[uint32(ai)], "blueprint", canon, "type", in.typ,
							"banger", addBanger(tb, bp), "entity", r.dump.obj(in.f, canon, map[string]bool{"Components": true}), "parts", r.components(bp, in), "havok", hk))
					}
					if in.typ == "GameSharedResources.MiddlegrowthModelEntityData" {
						var hk any
						if pd, _ := in.f.get("PhysicsData").(b3Ref); pd != "" {
							if ph, _ := r.px.resolve(string(pd), bp); ph != nil {
								as, _ := ph.f.get("Asset").(b3Ref)
								hk = r.havok(as)
							}
						}
						bushes = append(bushes, om("asset", asset.Path, "assetIndex", ai, "placed", placed[uint32(ai)], "blueprint", canon, "type", in.typ,
							"entity", r.dump.obj(in.f, canon, nil), "havok", hk))
					}
				}
			}
		}
	}
	// the gun and tank hulls that mow bushes: WorldInteractionComponentData whole, per vehicle the exporter writes
	vehicles := []any{}
	for _, v := range vhSpecs {
		bp := v.dir + "/" + v.blueprint
		part := r.px.load(bp)
		if part == nil {
			r.problem("vehicle %s: blueprint %s missing in the level archives", v.id, bp)
			continue
		}
		for _, g := range part.order {
			if in := part.inst[g]; in.typ == "GameSharedResources.WorldInteractionComponentData" || in.f.get("MiddlegrowthSpeedThreshold") != nil {
				vehicles = append(vehicles, om("vehicle", v.id, "blueprint", projCanon(a, bp), "type", in.typ, "fields", r.dump.obj(in.f, projCanon(a, bp), map[string]bool{"Transform": true})))
			}
		}
	}

	dir := a.mapID + "/bangers/"
	levels := []string{}
	for level := range r.keep {
		levels = append(levels, level)
	}
	sort.Strings(levels)
	for _, level := range levels {
		dis, err := newDisassembler()
		if err != nil {
			return nil, err
		}
		mdoc, _, _, err := buildMaterialPrograms(game, level, "", dis, r.keep[level])
		if err != nil {
			return nil, fmt.Errorf("fallback database %s: %w", level, err)
		}
		files = append(files, audioFile{dir + "fx-material-programs-" + level + ".json", pyDump(mdoc, false)})
	}
	textures := r.olib.listed
	if textures == nil {
		textures = []any{}
	}
	names, err := os.ReadDir(filepath.Join(tmp, "textures"))
	if err != nil {
		return nil, err
	}
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(tmp, "textures", n.Name()))
		if err != nil {
			return nil, err
		}
		files = append(files, audioFile{dir + "textures/" + n.Name(), data})
	}
	doc := om("version", 1, "notes", bangersNotes, "map", a.mapID, "binary", "bangers.bin", "element_slots", ooSlots, "texture_dir", "textures", "textures", textures,
		"meshes", r.meshes, "bangers", bangers, "sources", sources, "trees", trees, "bushes", bushes, "vehicles", vehicles, "skipped", r.skipped, "problems", r.problems)
	js := append(pyDump(doc, true), '\n')
	prov := fmt.Sprintf("# Bangers provenance\n\nGenerated by bc2export audio --only bangers --map %s (bc2-exporter go/cmd/bc2export/bangersrust.go) from the map's collision-pack.bin (sha256 %s) and the game archives. Deterministic, no timestamps.\n\n| file | bytes | sha256 |\n|---|---|---|\n| bangers.json | %d | %s |\n| bangers.bin | %d | %s |\n",
		a.mapID, dpSha(raw), len(js), sha256Hex(js), len(r.bin), sha256Hex(r.bin))
	fmt.Printf("[bangers] %d bangers, %d sources, %d trees, %d bushes, %d vehicle rows, %d meshes, %d textures, skipped %d, problems %d\n",
		len(bangers.keys), len(sources), len(trees), len(bushes), len(vehicles), len(r.meshes.keys), len(textures), len(r.skipped), len(r.problems))
	return append(files, audioFile{dir + "bangers.json", js}, audioFile{dir + "bangers.bin", r.bin}, audioFile{dir + "PROVENANCE-bangers.md", []byte(prov)}), nil
}

const bangersNotes = "Loose bodies of broken parts. bangers.<key> (key = last component of the partition, lower case): entity / physics / block = every field of the dbx; " +
	"havok.bodies = the rigid bodies of the asset (body \"h\" carries the mass, mass null = fixed; unit_inertia = the tensor of 1 kg, times the mass; a dbx physics.Mass > 0 replaces the body's; shapes: part = user data & 0xff, an index into part_infos); meshParts = one row per part of the drawn mesh, " +
	"-431602080 in a block = unset padding (0xCDCDCDCD). `mesh` = key in meshes, min / max = its box in the banger's space, initial = drawn in the blueprint's initial state (null: not said). sources = which part state spawns which banger (asset / part / Health as in destruction/dynamic-props.json). " +
	"trees: parts with all states, havok = the standing tree, banger = key of the felled one. meshes / binary / textures = the shape of common/fx/fx-meshes.json (element_slots 9)."

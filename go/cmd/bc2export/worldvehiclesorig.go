package main

// objects-orig format 5: `vehicles`, the original DX9 draws of the live vehicles' meshes (vhSpecs: the composite part mesh and, for the
// tanks, the skinned track mesh), for the Rust port's vehicle draw on the original programs (OpenBC2 bc2-data soldiers.rs
// `vehicles`, render vehicles.rs). One entry per lod0 primitive (ZOnly primitives and the parts that are not in the live blueprint's
// initial state left out, as vhMesh / vhTracks write mesh.json), in the same order as mesh.json: `part` = the node's part name and
// `primitive` = its index among that part's primitives (tracks: `part` "" and the index in tracks.primitives). Its source vertex records
// (glbMeshFile with raw records: the same meshes-step vertex order as the export tree's GLB that mesh.json was cut from) expanded by the
// row's declaration into ooSlots float4 per vertex at `elements_offset` in objects_orig.bin; `position_slot` = the element slot of the
// declaration's offset-0 element (the Rust side checks it against mesh.json POSITION vertex by vertex); `draw` {first 0, count = the
// primitive's index count, db_key, vs}.
// The row: objectRow over the level database key <mesh stem>/<shader>, or <mesh stem>/<shader>_Desert (Arica's database stores the
// level's variation under that name, as vhMaterials.resolve). Every vehicle vertex shader of the level is the palette form (viewProjMatrix
// x boneMatrices[3 i + r], 60 entries) or, for the UAV station, the placed form with boneMatrices as part visibility.
// The index i the palette form reads: parts = the record's part byte, which must equal the primitive's _PART_ID (the mesh part index; a
// subset whose palette has one part stores no part field, its byte is rewritten to that part, counted in the log); tracks = the four
// bone bytes, the subset-local bone numbers mesh.json `_BONE_INDEX_0` carries. Every index must be below the 60 entries.
// `vehicles_skipped` lists the primitives left out with a `kind` (per-kind coverage lines).
// Format 6: the stands (stSpecs: mount mesh + gun) and the vehicles' roof guns (vhGuns) join, the gun primitives as `mesh` "gun" (part
// <gun>:<node>, one rigid part: the Rust side gives it a palette layer of its own); a row missing from the map's database is looked up in
// its fallback level's (ovFallbackDBs, Arica Rush), the draw then names it in `db` and objects_orig.json `databases` names that level's
// material_programs file (only the materials the draws use).
// Format 9: the skinned mesh of vhSkinnedMesh (the antenna) as `mesh` "skinned", part = its file name, bone bytes as the tracks.
// Format 10: the first-person sight meshes (vhSpec.huds, what hud.json holds) as `mesh` "hud", part = the mesh name, `primitive` = its
// index in hud.json's primitives. Their vertex shaders are the placed form without boneMatrices; the mesh hangs on the camera.

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ovPrimExtras: the primitive extras this step reads (meshes.go writePrimitive / addRawVertices).
type ovPrimExtras struct {
	zonly     bool
	subset    string
	shader    string
	rawIndex  int // -1: none
	rawStride int
	attrs     []maAttr
}

func ovExtras(e map[string]any) ovPrimExtras {
	out := ovPrimExtras{rawIndex: -1}
	out.zonly, _ = e["zonly"].(bool)
	out.subset, _ = e["subset"].(string)
	out.shader, _ = e["shader"].(string)
	if v, ok := e["raw_vertices"].(float64); ok {
		out.rawIndex = int(v)
	}
	if v, ok := e["raw_stride"].(float64); ok {
		out.rawStride = int(v)
	}
	if am, ok := e["attribute_map"].(map[string]any); ok {
		for name, v := range am {
			info, _ := v.(map[string]any)
			off := -1
			if o, ok := info["offset"].(float64); ok {
				off = int(o)
			}
			src, _ := info["source"].(string)
			out.attrs = append(out.attrs, maAttr{name, off, src})
		}
	}
	return out
}

// ovF32s: the float values of a float accessor (tight).
func ovF32s(g *vhGlb, accessor int) ([]float32, int, error) {
	d, kind, comps, count, err := g.raw(accessor)
	if err != nil {
		return nil, 0, err
	}
	if kind != "f32" {
		return nil, 0, fmt.Errorf("accessor %d is %s, not f32", accessor, kind)
	}
	out := make([]float32, count*comps)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(d[i*4:]))
	}
	return out, comps, nil
}

// ovSkip is one primitive left out.
type ovSkip struct {
	vehicle, mesh, part string
	primitive           int
	kind, why           string
}

// ovDB is one level shader database the vehicle rows are looked up in (format 6): the map's own first (name ""), then the fallbacks of
// ovFallbackDBs, asked only for a key the databases before it do not hold ("not in the shader database"): a key both hold takes the first.
type ovDB struct {
	name string // "" = the map's own level; else the map folder written as the draw's `db`
	orig *origDraws
	st   *store // the level's archives (textures of its rows)
	// a fallback level is opened (store + shader dump + database) the first time a key reaches it; failed = it could not be opened
	opened, failed bool
}

// ovFallbackDBs: the second level databases a map's vehicles fall back to first. Arica Conquest (MP_006CQ) loads no Humvee, Kornet,
// XM312 / XM307 gun or stand mounts other than the KORD shield stand; Arica Rush (MP_006) does (user 12-09: the port's map data extends
// to Rush). fxrust takes its emitter fallback from the same list.
var ovFallbackDBs = map[string][]string{"mp_006cq": {"mp_006", "mp_003"}}

// ovFallbackLevels: every level database of the game as a fallback for a key the map's own lacks (w104, user 12-09 "export
// everything"): ovFallbackDBs first (MP_006 keeps every key it held, MP_003 = Laguna Alta holds every M3A3 / BMD3 / GMG ground mount
// key, w103 E1), then every other level bundle of package.mft in name order.
func ovFallbackLevels(game, mapName string) ([]string, error) {
	own := mapFolder(mapName)
	out := append([]string(nil), ovFallbackDBs[own]...)
	seen := map[string]bool{own: true}
	for _, n := range out {
		seen[n] = true
	}
	mb, err := os.ReadFile(filepath.Join(game, "Dist", "win32", "package.mft"))
	if err != nil {
		return nil, err
	}
	var rest []string
	for src := range parseManifest(mb) {
		if !strings.HasPrefix(src, "levels/") {
			continue
		}
		level, _, ok := strings.Cut(strings.TrimPrefix(src, "levels/"), "/")
		if !ok || seen[level] || level == "mp_common" {
			continue
		}
		seen[level] = true
		rest = append(rest, level)
	}
	sort.Strings(rest)
	return append(out, rest...), nil
}

// open opens a fallback level the first time it is asked; a level that cannot be opened (no level DBX, no DX9 database) is logged
// once and skipped.
func (d *ovDB) open(c *worldCtx) bool {
	if d.opened {
		return !d.failed
	}
	d.opened = true
	fail := func(err error) bool {
		d.failed = true
		fmt.Printf("objects-orig: fallback database %s not opened: %v\n", d.name, err)
		return false
	}
	m, err := loadMap(c.game, d.name)
	if err != nil {
		return fail(err)
	}
	st, err := openStore(c.game, c.tmp, m)
	if err != nil {
		return fail(err)
	}
	o, err := newOrigDraws(c.game, d.name, filepath.Join(c.tmp, "t2dump-"+d.name), st)
	if err != nil {
		return fail(err)
	}
	d.orig, d.st = o, st
	fmt.Printf("objects-orig: fallback database %s opened\n", d.name)
	return true
}

// ovMesh is one GLB of a vehicle's mesh.json: `kind` parts (part = node name, part bytes = _PART_ID), tracks (part "", bone bytes),
// hud (a first-person sight mesh of hud.json: one rigid mesh, part = the mesh name), gun (the roof / stand gun WeaponMesh stGun appends: part = <gun>:<node name>, one rigid part, its records skinned bytes or none).
type ovMesh struct {
	kind, stem, prefix string
	live               string // blueprint path of the initial-state filter ("" = none)
	aliasSet           int    // vhShaderSets: the mesh dbx's shader set the level draws (0 = the mesh's own shaders)
}

// ovVehicles: the meshes of every live vehicle (vhSpecs + their vhGuns) and stand (stSpecs: the mount + the gun), as vhMesh / vhTracks /
// stGun write mesh.json.
func ovVehicles() []struct {
	id     string
	meshes []ovMesh
} {
	type veh = struct {
		id     string
		meshes []ovMesh
	}
	var out []veh
	for _, v := range vhSpecs {
		ms := []ovMesh{{kind: "parts", stem: v.dir + "/" + v.mesh, live: v.dir + "/" + v.blueprint, aliasSet: vhShaderSets[v.id]}}
		if v.tracksMesh != "" {
			ms = append(ms, ovMesh{kind: "tracks", stem: v.dir + "/" + v.tracksMesh})
		}
		if gun, ok := vhGuns[v.id]; ok {
			ms = append(ms, ovMesh{kind: "gun", stem: gun.gunDir + "/" + gun.gun, prefix: gun.gun + ":"})
		}
		if vhSkinnedVehicles[v.id] {
			ms = append(ms, ovMesh{kind: "skinned", stem: vhSkinnedMesh})
		}
		for _, hud := range v.huds {
			ms = append(ms, ovMesh{kind: "hud", stem: vhCockpits + "/" + hud})
		}
		out = append(out, veh{v.id, ms})
	}
	for _, s := range stSpecs {
		ms := []ovMesh{
			{kind: "parts", stem: stMounts + "/" + s.mount, live: stMounts + "/" + s.blueprint},
			{kind: "gun", stem: s.gunDir + "/" + s.gun, prefix: s.gun + ":"},
		}
		out = append(out, veh{s.id, ms})
	}
	return out
}

// worldVehiclesOrig writes the vehicle entries' elements into bin; returns the entries, the skipped primitives and the db keys each
// fallback database's draws use (lower case, per database name).
func worldVehiclesOrig(c *worldCtx, dbs []ovDB, olib *solTextures, bin *[]byte) ([]any, []any, map[string]map[string]bool, error) {
	entries := []any{}
	var skips []ovSkip
	rewritten, prims := 0, 0
	used := map[string]map[string]bool{}
	// coverage: rows per vehicle per database
	rows := newCounterMap()
	for _, v := range ovVehicles() {
		for _, m := range v.meshes {
			stem := m.stem
			aliases := map[string]string{}
			if m.aliasSet > 0 {
				d, err := vhDbxFromStore(c.st, stem)
				if err == nil {
					aliases, err = vhShaderSetAliases(d, stem, m.aliasSet)
				}
				if err != nil {
					skips = append(skips, ovSkip{v.id, m.kind, "", -1, "shader set", err.Error()})
					continue
				}
			}
			data, err := c.glbMeshFile(stem)
			if err != nil {
				skips = append(skips, ovSkip{v.id, m.kind, "", -1, "mesh GLB", err.Error()})
				continue
			}
			g, err := vhParseGlb(stem, data)
			if err != nil {
				skips = append(skips, ovSkip{v.id, m.kind, "", -1, "mesh GLB", err.Error()})
				continue
			}
			nodes, err := g.lod0()
			if err != nil {
				skips = append(skips, ovSkip{v.id, m.kind, "", -1, "mesh GLB", err.Error()})
				continue
			}
			trackIndex := 0
			for _, ni := range nodes {
				n := g.doc.Nodes[ni]
				part := m.prefix + vhPartName(n.Name)
				// the parts vhMesh leaves out of mesh.json
				if m.live != "" {
					if st, ok := vhMap(n.Extras["initial_state_by_blueprint"])[m.live].(bool); ok && !st {
						continue
					}
				}
				if n.Mesh == nil {
					continue
				}
				partIndex := 0
				for _, p := range g.doc.Meshes[*n.Mesh].Primitives {
					ex := ovExtras(p.Extras)
					if ex.zonly {
						continue
					}
					index := partIndex
					name := part
					if m.kind == "tracks" {
						index = trackIndex
						name = ""
					}
					if m.kind == "skinned" {
						index = trackIndex
						name = vhSkinnedMesh[strings.LastIndex(vhSkinnedMesh, "/")+1:]
					}
					if m.kind == "hud" {
						index = trackIndex
						name = m.stem[strings.LastIndex(m.stem, "/")+1:]
					}
					partIndex++
					trackIndex++
					prims++
					skip := func(kind, why string) {
						skips = append(skips, ovSkip{v.id, m.kind, name, index, kind, why})
					}
					entry, rw, db, kind, why := ovPrimitive(c, g, p.Attributes, p.Indices, ex, stem, m.kind, aliases, dbs, olib, bin)
					if entry == nil {
						skip(kind, why)
						continue
					}
					rewritten += rw
					entry.set("vehicle", v.id)
					entry.set("mesh", m.kind)
					entry.set("part", name)
					entry.set("primitive", index)
					entries = append(entries, entry)
					label := db
					if label == "" {
						label = c.mapName
					}
					rows.add(v.id + " " + label)
				}
			}
		}
	}
	kinds := newCounterMap()
	var skipped []any
	for _, s := range skips {
		fmt.Printf("  objects-orig: vehicle %s %s %s #%d: %s\n", s.vehicle, s.mesh, s.part, s.primitive, s.why)
		kinds.add(s.vehicle + ": " + s.kind)
		skipped = append(skipped, om("vehicle", s.vehicle, "mesh", s.mesh, "part", s.part, "primitive", s.primitive, "kind", s.kind, "why", s.why))
	}
	fmt.Printf("objects-orig: vehicles: %d of %d primitives exported (%d part / gun bone bytes rewritten: single-part palettes, rigid guns)\n", len(entries), prims, rewritten)
	for _, k := range rows.keys {
		fmt.Printf("objects-orig: vehicle rows (%s): %d primitives\n", k, rows.n[k])
	}
	for _, k := range kinds.keys {
		fmt.Printf("objects-orig: vehicles skipped (%s): %d primitives\n", k, kinds.n[k])
	}
	if skipped == nil {
		skipped = []any{}
	}
	for _, e := range entries {
		o, _ := e.(*omap)
		if o == nil {
			continue
		}
		d, _ := o.mustGet("draw").(*omap)
		if d == nil {
			continue
		}
		db, _ := d.mustGet("db").(string)
		key, _ := d.mustGet("db_key").(string)
		if db == "" {
			continue
		}
		if used[db] == nil {
			used[db] = map[string]bool{}
		}
		used[db][strings.ToLower(key)] = true
	}
	return entries, skipped, used, nil
}

// ovPrimitive: one primitive's entry (elements appended to bin), the count of part bytes rewritten and the name of the database its row
// came from ("" = the map's own), or nil with the skip kind and why.
func ovPrimitive(c *worldCtx, g *vhGlb, attributes map[string]int, indices *int, ex ovPrimExtras, stem, meshKind string, aliases map[string]string, dbs []ovDB, olib *solTextures, bin *[]byte) (*omap, int, string, string, string) {
	tracks := meshKind == "tracks" || meshKind == "skinned"
	gun := meshKind == "gun"
	hud := meshKind == "hud"
	pos, ok := attributes["POSITION"]
	if !ok {
		return nil, 0, "", "no POSITION", "primitive without POSITION"
	}
	if indices == nil {
		return nil, 0, "", "no indices", "primitive without indices"
	}
	positions, comps, err := ovF32s(g, pos)
	if err != nil || comps != 3 {
		return nil, 0, "", "no POSITION", fmt.Sprintf("POSITION: %v (%d components)", err, comps)
	}
	verts := len(positions) / 3
	if ex.rawIndex < 0 || ex.rawStride <= 0 {
		return nil, 0, "", "no raw records", "no raw records"
	}
	raw, kind, _, count, err := g.raw(ex.rawIndex)
	if err != nil || kind != "u8" || count != verts*ex.rawStride {
		return nil, 0, "", "no raw records", fmt.Sprintf("raw records %v (%s, %d bytes for %d x %d)", err, kind, count, verts, ex.rawStride)
	}
	// the level database key: the mesh's shader, its level variation <shader>_Desert, or the shader of the same surface in the shader
	// set the level draws (vhShaderSets); the map's own database first, a fallback database only for a key no database before it holds
	keys := []string{stem + "/" + ex.shader, stem + "/" + ex.shader + "_Desert"}
	if other, ok := aliases[strings.ToLower(stem+"/"+ex.shader)]; ok {
		keys = append(keys, stem+"/"+other)
	}
	var dbKey, db string
	var row *t2sRow
	var decl []t2Decl
	var form ooRowForm
	why := "no shader"
	for i := range dbs {
		d := &dbs[i]
		if ex.shader == "" {
			break
		}
		if d.name != "" && !d.open(c) {
			continue
		}
		for _, key := range keys {
			dbKey, row, decl, form, why = d.orig.objectRow(key, ex.rawStride, ex.attrs)
			if row != nil || why != "not in the shader database" {
				break
			}
		}
		if row != nil || why != "not in the shader database" {
			db = d.name
			break
		}
	}
	if row == nil {
		return nil, 0, "", "no row: " + ooDigits.ReplaceAllString(why, "N"), fmt.Sprintf("%s (stride %d): %s", ex.shader, ex.rawStride, why)
	}
	// a gun may take the placed form without boneMatrices (the XM312: worldMatrix = the gun's own palette block slot 0); a sight mesh
	// always does (worldMatrix = the camera's)
	if hud && (form.palette || form.bones != 0) {
		return nil, 0, "", "sight mesh with bones", fmt.Sprintf("db vs %d reads boneMatrices", row.vsDB)
	}
	if form.bones == 0 && !((gun || hud) && !form.palette) {
		return nil, 0, "", "no boneMatrices", fmt.Sprintf("db vs %d reads no boneMatrices", row.vsDB)
	}
	el, ok := origElements(raw, ex.rawStride, decl, ooSlots)
	if !ok {
		return nil, 0, "", "records do not decode", "records do not decode by the declaration"
	}
	posSlot := -1
	for _, d := range decl {
		if d.offset == 0 {
			posSlot = d.index
		}
	}
	if posSlot < 0 {
		return nil, 0, "", "no position at offset 0", "the declaration reads no position at offset 0"
	}
	for i := 0; i < verts; i++ {
		for k := 0; k < 3; k++ {
			if math.Abs(float64(el[(i*ooSlots+posSlot)*4+k]-positions[i*3+k])) > 1e-3 {
				return nil, 0, "", "positions differ", fmt.Sprintf("record %d position differs from POSITION", i)
			}
		}
	}
	// the byte elements the palette form indexes by
	limit := form.parts()
	rewritten := 0
	if gun {
		// the gun is one rigid part (stGun: drawn in its bind pose): its records carry the bone numbers of the weapon skeleton
		// (_BONE_INDEX_0, the KORD; its vertex shader reads one bone, no weight) or no byte element (the XM312, placed form). Rigid in the
		// bind pose every bone matrix is the gun's matrix, so the bone numbers are rewritten to 0 (counted) and the Rust side gives the gun
		// a palette block of its own (slot 0 and every entry = the gun's matrix).
		for _, d := range decl {
			if d.typ != "UBYTE4" && d.typ != "UBYTE4N" && d.typ != "D3DCOLOR" {
				continue
			}
			name := ""
			for _, a := range ex.attrs {
				if a.offset == d.offset {
					name = a.name
				}
			}
			if name == "_BONE_WEIGHT_0" {
				continue
			}
			if name != "_BONE_INDEX_0" {
				return nil, 0, "", "gun byte element off the skin", fmt.Sprintf("byte element %s at %d is not the gun's bone numbers (%q)", d.typ, d.offset, name)
			}
			for i := 0; i < verts; i++ {
				for k := 0; k < 4; k++ {
					at := (i*ooSlots+d.index)*4 + k
					if el[at] != 0 {
						el[at] = 0
						rewritten++
					}
				}
			}
		}
	}
	if tracks {
		// the four bone numbers of a skinned vertex (_BONE_INDEX_0) where its weight (_BONE_WEIGHT_0) is not 0: an unused lane holds 255,
		// a register past boneMatrices that the vertex shader multiplies by its weight 0
		indexSlot, weightSlot := -1, -1
		for _, a := range ex.attrs {
			for _, d := range decl {
				if d.offset != a.offset {
					continue
				}
				if a.name == "_BONE_INDEX_0" {
					indexSlot = d.index
				}
				if a.name == "_BONE_WEIGHT_0" {
					weightSlot = d.index
				}
			}
		}
		if indexSlot < 0 || weightSlot < 0 {
			return nil, 0, "", "no bone elements", fmt.Sprintf("the declaration reads no _BONE_INDEX_0 / _BONE_WEIGHT_0 field (slots %d / %d)", indexSlot, weightSlot)
		}
		for i := 0; i < verts; i++ {
			for k := 0; k < 4; k++ {
				b := el[(i*ooSlots+indexSlot)*4+k]
				w := el[(i*ooSlots+weightSlot)*4+k]
				if w != 0 && (b < 0 || int(b+0.5) >= limit) {
					return nil, 0, "", "bone index past boneMatrices", fmt.Sprintf("record %d bone %v (weight %v), the vertex shader holds %d", i, b, w, limit)
				}
			}
		}
	}
	for _, d := range decl {
		if tracks || gun || hud || (d.typ != "UBYTE4" && d.typ != "D3DCOLOR") {
			continue
		}
		pid, ok := attributes["_PART_ID"]
		if !ok {
			return nil, 0, "", "no _PART_ID", "a part byte element without _PART_ID"
		}
		parts, _, err := ovF32s(g, pid)
		if err != nil || len(parts) != verts {
			return nil, 0, "", "no _PART_ID", fmt.Sprintf("_PART_ID: %v", err)
		}
		for i := 0; i < verts; i++ {
			at := (i*ooSlots + d.index) * 4
			if el[at] != parts[i] {
				el[at] = parts[i]
				rewritten++
			}
			if parts[i] < 0 || int(parts[i]+0.5) >= limit {
				return nil, 0, "", "part index past boneMatrices", fmt.Sprintf("record %d part %v, the vertex shader holds %d", i, parts[i], limit)
			}
		}
	}
	_, _, _, indexCount, err := g.raw(*indices)
	if err != nil {
		return nil, 0, "", "no indices", err.Error()
	}
	// a fallback database's row: every texture it names must come from the archives (the level's, then the row's own level's, then
	// the other opened fallback levels', olib.prefer / alts)
	olib.prefer = nil
	if db != "" {
		for i := range dbs {
			if dbs[i].name == db {
				olib.prefer = dbs[i].st
			}
		}
		for _, r := range origRegs(row) {
			if p := row.tex[r].Path; p != "" && !olib.loadable(p) {
				return nil, 0, "", "texture not loadable", fmt.Sprintf("%s: texture %s not in the archives", dbKey, p)
			}
		}
	}
	if err := origTextures(olib, row); err != nil {
		return nil, 0, "", "textures", err.Error()
	}
	offset := len(*bin)
	for _, f := range el {
		*bin = binary.LittleEndian.AppendUint32(*bin, math.Float32bits(f))
	}
	draw := om("first", 0, "count", indexCount, "db_key", dbKey, "vs", row.vsDB)
	if db != "" {
		draw.set("db", db)
	}
	entry := om("subset", ex.subset, "shader", strings.ToLower(ex.shader), "vertices", verts, "elements_offset", offset, "position_slot", posSlot,
		"draw", draw)
	return entry, rewritten, db, "", ""
}

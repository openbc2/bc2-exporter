package main

// The level effects pack of the Rust port (OpenBC2 w105-fxexport): every effect Arica Conquest names that common/fx/effects.json
// lacks, with the whole emitter data, and the table of who names which effect.
//   common/fx/effects-level.json   the FxPack shape of effects.json (version 1, effects.<key>), so the Rust `load_pack` reads it as it is.
//                                  A file of its own: effects.json keeps its bytes, and the reader refuses a pack above 256 effects.
//   common/fx/effect-refs.json     refs: one row per field of the data that names an effect, per owner (vehicle, stand, weapon, gadget,
//                                  soldier, materials, level); instances: the fields of the dbx instances the rows name; effects: every
//                                  named effect with the file that carries its emitters and its sounds.
// Roots: the vehicles and stands the exporter writes (vhSpecs, stSpecs) and everything the instances of Levels/MP_006CQ reach by reference.
// Run after fxrust: bc2export audio --only levelfx --out <data root> (reads <data root>/common/fx/effects.json for the keys that pack has).

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "levelfx", dir: "common/fx", build: buildLevelFx})
}

// The reader's limits (OpenBC2 crates/bc2-data/src/fx.rs MAX_EFFECTS / MAX_EMITTERS / MAX_EVALUATORS).
const (
	levelFxMaxEffects    = 256
	levelFxMaxEmitters   = 32
	levelFxMaxEvaluators = 16
)

const levelFxTracerMesh = "objects/mesh_particles/generic/meshparticle_tracer_01_mesh"

const levelFxMaterials ="levels/mp_006cq/materials_win32"

// levelFxUnowned: effects the game has for this level that no dbx field names (re:S2611).
var levelFxUnowned = []string{"fx/impacts/character/fx_impact_character_throatstab_01"}

// fxChild is the emitter a PtEmitter processor names.
type fxChild struct {
	ref     string
	maxInst int64
}

// ---- the additions of a full projection (fxrustRun.full)

// fullFields projects the fields of a node: numbers (an integer stored in the float slot as an integer), bools, texts, vectors without the
// 0xCDCDCDCD padding, nested complex fields, lists of values, refs into other partitions as the partition. Null and local refs are left out.
func fullFields(n *sdNode, skip map[string]bool) *omap {
	out := om()
	order, by := b2Named(n)
	for _, name := range order {
		if skip[name] {
			continue
		}
		v, ok := fullValue(by[name])
		if name == "CompositeMeshPartNames" {
			v = fullHashes(by[name])
		}
		if name == "Transform" && len(by[name].Float32) == 16 {
			v = levelFxTransform(n)
		}
		if ok {
			out.set(b2Camel(name), v)
		}
	}
	return out
}

// fullHashes is an array of name hashes (u32): h = 5381, then for every byte of the lower-case name h = h * 33 ^ byte (checked on
// Emitter_M1A2_PartHeavy_01: ArmourLeft1 = 0x924fdd19, ArmourRight1 = 0x8e21ab82, Barrel = 0x5999db6f of M1A2_Mesh's part names).
func fullHashes(c *sdNode) []any {
	out := []any{}
	for _, v := range c.Int32 {
		out = append(out, int64(uint32(v)))
	}
	return out
}

func fullValue(c *sdNode) (any, bool) {
	switch c.Tag {
	case "complex":
		if len(c.Children) > 0 {
			return fullFields(c, nil), true
		}
		return fullFloats(c), true
	case "array":
		if len(c.Float32) > 0 {
			return fullNumbers(c), true
		}
		list := []any{}
		for _, x := range c.Children {
			if v, ok := fullValue(x); ok {
				list = append(list, v)
			}
		}
		return list, len(list) > 0
	}
	if ref, ok := c.Attrs["ref"]; ok {
		if !strings.Contains(ref, "/") {
			return nil, false
		}
		return b2RefTail.ReplaceAllString(ref, ""), true
	}
	if c.BytesHex != nil {
		return *c.BytesHex != "00", true
	}
	if len(c.Float32) > 1 {
		return fullFloats(c), true
	}
	if len(c.Float32) == 1 {
		if len(c.Int32) == 1 {
			f, _ := c.Float32[0].(float64)
			v := projNum(b3FI{f: f, i: c.Int32[0]})
			if v == "NaN" { // a NaN bit pattern is a negative integer (CompositeMeshPartIndex -1)
				return int(int32(c.Int32[0])), true
			}
			return v, true
		}
		return fxRoundAny(c.Float32[0]), true
	}
	if c.Text != nil && *c.Text != "" {
		return *c.Text, true
	}
	return nil, false
}

// fullNumbers is a list of numbers: floats, or integers when a value's bits are no plausible float (a denormal or a NaN: an index, -1).
func fullNumbers(c *sdNode) []any {
	ints := false
	for _, v := range c.Int32 {
		bits := uint32(v)
		exponent, mantissa := bits&0x7f800000, bits&0x007fffff
		if mantissa != 0 && (exponent == 0 || exponent == 0x7f800000) {
			ints = true
		}
	}
	if !ints || len(c.Int32) != len(c.Float32) {
		return fullFloats(c)
	}
	out := []any{}
	for _, v := range c.Int32 {
		out = append(out, int(int32(v)))
	}
	return out
}

func fullFloats(c *sdNode) []any {
	out := []any{}
	for _, x := range c.Float32 {
		f, ok := x.(float64)
		if ok && f == b2Junk {
			continue
		}
		out = append(out, fxRoundAny(x))
	}
	return out
}

// fullProcessor adds what b2Project skips of a processor: evaluatorInput when it is not the normalised age (EfNormTime).
func (r *fxrustRun) fullProcessor(n *sdNode, entry *omap) {
	if in := sdText(sdFields(n)["EvaluatorInput"]); in != "" && in != "EfNormTime" {
		entry.set("evaluatorInput", in)
	}
}

// fullEmitter adds the rest of the emitter: every field of the EmitterEntityData (entity.fields), the template fields no other key has
// (templateExtra), the processor order (chains: from the template's RootProcessor and from the document's) and the child / base emitter.
func (r *fxrustRun) fullEmitter(em *omap, entity, template, doc *sdNode, inst *dbxView) {
	ent, _ := em.get("entity")
	ent.(*omap).set("fields", fullFields(entity, map[string]bool{"Transform": true, "Emitter": true, "Components": true}))
	tplAny, _ := em.get("template")
	exAny, _ := em.get("templateExtra")
	tpl, extra := tplAny.(*omap), exAny.(*omap)
	rest := fullFields(template, map[string]bool{"RootProcessor": true, "Name": true, "ZOcclusionLookup": true})
	for i, k := range rest.keys {
		if !tpl.has(k) && !extra.has(k) {
			extra.set(k, rest.vals[i])
		}
	}
	chain := func(n *sdNode) []any {
		list := []any{}
		ref := sdRefOf(sdFields(n)["RootProcessor"])
		for ref != "" && ref != "null" && len(list) < 64 {
			p := inst.by[strings.ToLower(ref)]
			if p == nil {
				break
			}
			list = append(list, strings.TrimPrefix(sdText(sdFields(p)["ProcessorType"]), "Pt"))
			ref = sdRefOf(sdFields(p)["NextProcessor"])
		}
		return list
	}
	em.set("chains", om("template", chain(template), "document", chain(doc)))
	for _, n := range inst.all {
		// PtEmitter = the emitter each particle carries; an enabled PtBaseEmitter = the emitter this one is based on (what the engine takes
		// from it is not known, so it is kept apart: base)
		field, link := "", ""
		switch n.Attrs["type"] {
		case "Emitter.EmitterData":
			field, link = "Emitter", "child"
		case "Emitter.BaseEmitterData":
			if en := sdFields(n)["Enable"]; en != nil && en.BytesHex != nil && *en.BytesHex != "00" {
				field, link = "EmitterAsset", "base"
			}
		}
		if field == "" {
			continue
		}
		ref := sdRefOf(sdFields(n)[field])
		if ref == "" || ref == "null" {
			continue
		}
		key := fxEffectKey(b3Dir(ref))
		em.set(link, key)
		if _, seen := r.children[key]; !seen {
			maxInst := int64(1)
			if mi := sdFields(entity)["MaxInstanceCount"]; mi != nil && len(mi.Int32) > 0 {
				maxInst = mi.Int32[0]
			}
			r.children[key] = fxChild{ref: ref, maxInst: maxInst}
		}
	}
}

// fullEffect adds the effect's own fields and its sound components.
func (r *fxrustRun) fullEffect(out *omap, root *sdNode, by *dbxView) {
	out.set("entity", fullFields(root, map[string]bool{"Components": true, "Transform": true}))
	sounds := []any{}
	for _, ref := range sdRefList(sdFields(root)["Components"]) {
		e := by.by[fxLower(ref)]
		if e == nil || e.Attrs["type"] != "Audio.SoundEntityData" {
			continue
		}
		tref := sdRefOf(sdFields(e)["SoundTemplate"])
		if tref == "" || tref == "null" {
			continue
		}
		sounds = append(sounds, om("template", r.canon(b3Dir(tref)), "transform", levelFxTransform(e),
			"fields", fullFields(e, map[string]bool{"Components": true, "Transform": true, "SoundTemplate": true})))
	}
	out.set("sounds", sounds)
}

// levelFxTransform is an instance's Transform as 12 floats (right, up, forward, position rows), nil without one.
func levelFxTransform(n *sdNode) any {
	t := sdFields(n)["Transform"]
	if t == nil || len(t.Float32) != 16 {
		return nil
	}
	out := []any{}
	for row := 0; row < 4; row++ {
		for col := 0; col < 3; col++ {
			out = append(out, fxRoundAny(t.Float32[row*4+col]))
		}
	}
	return out
}

// levelFxMeshes exports the particle meshes as the original draws them (cpoMesh: the LOD0 records by the vertex declaration, 10 float4 slots
// per vertex, one draw per subset with its shader database key and vertex shader), with their textures. A vehicle's own mesh (the part debris
// of SpawnCompositeMeshParts) is left out: the vehicle packs carry it.
func (r *fxrustRun) levelFxMeshes(stems []string) (doc *omap, bin []byte, programs map[string][]byte, err error) {
	defer func() {
		if x := recover(); x != nil {
			err = fmt.Errorf("particle meshes: %v", x)
		}
	}()
	tmp, err := os.MkdirTemp("", "bc2levelfx")
	if err != nil {
		return nil, nil, nil, err
	}
	defer os.RemoveAll(tmp)
	m := r.a.sc.m
	st, err := openStore(r.a.sc.game, tmp, m)
	if err != nil {
		return nil, nil, nil, err
	}
	c := &worldCtx{game: r.a.sc.game, mapName: m.Name, root: tmp, st: st, tmp: tmp}
	orig, err := newOrigDraws(c.game, c.mapName, filepath.Join(tmp, "t2dump"), st)
	if err != nil {
		return nil, nil, nil, err
	}
	olib, err := newSolTextures(st, filepath.Join(r.a.out, "common", "fx", "mesh-textures"))
	if err != nil {
		return nil, nil, nil, err
	}
	var fallback []ovDB
	for _, level := range ovFallbackDBs["mp_006cq"] {
		fallback = append(fallback, ovDB{name: level})
	}
	list := om()
	keep := map[string]map[string]bool{} // fallback level -> lower-case shader database keys its meshes draw with
	for _, stem := range stems {
		if strings.HasPrefix(fxLower(stem), "objects/vehicles/") {
			continue
		}
		row, _, err := cpoMesh(c, orig, olib, stem, &bin)
		if err != nil {
			// a mesh only a fallback level draws (the Kornet's): its db_key is a row of that level's material_programs_<db>.json
			for i := range fallback {
				d := &fallback[i]
				if !d.open(c) {
					continue
				}
				olib.prefer = d.st
				dbRow, _, dbErr := cpoMesh(&worldCtx{game: c.game, mapName: d.name, root: tmp, st: d.st, tmp: tmp}, d.orig, olib, stem, &bin)
				olib.prefer = nil
				if dbErr == nil {
					dbRow.(*omap).set("db", d.name)
					row, err = dbRow, nil
					break
				}
			}
		}
		if err != nil {
			r.problem("particle mesh %s: %v", stem, err)
			continue
		}
		list.set(fxEffectKey(stem), row)
		// a mesh of a fallback level (`db` set): its draw keys are rows of that level's shader database, written below
		rowMap, _ := row.(*omap)
		if rowMap == nil {
			continue
		}
		dbName, _ := rowMap.get("db")
		level, _ := dbName.(string)
		if level == "" {
			continue
		}
		drawList, _ := rowMap.get("draws")
		draws, _ := drawList.([]any)
		for _, d := range draws {
			draw, _ := d.(*omap)
			if draw == nil {
				continue
			}
			key, _ := draw.get("db_key")
			name, _ := key.(string)
			if name == "" {
				continue
			}
			if keep[level] == nil {
				keep[level] = map[string]bool{}
			}
			keep[level][strings.ToLower(name)] = true
		}
	}
	// the fallback levels' program rows of those draws: the shape and ids of the world pack's material_programs_<level>.json, only the rows
	// these meshes name (common/fx/fx-material-programs-<level>.json)
	programs = map[string][]byte{}
	for level, keys := range keep {
		dis, err := newDisassembler()
		if err != nil {
			return nil, nil, nil, err
		}
		mdoc, _, _, err := buildMaterialPrograms(c.game, level, "", dis, keys)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("fallback database %s: %w", level, err)
		}
		programs[level] = pyDump(mdoc, false)
	}
	textures := olib.listed
	if textures == nil {
		textures = []any{}
	}
	return om("version", 1, "notes", levelFxMeshNotes, "binary", "fx-meshes.bin", "element_slots", solElemSlots, "meshes", list, "texture_dir", "mesh-textures", "textures", textures), bin, programs, nil
}

const levelFxMeshNotes = "The particle meshes of effects-level.json (key = the last component of the emitter's template.mesh, lower case). meshes.<key>: elements_offset = vertices x element_slots x float4 (slot = the TEXCOORD index of the " +
	"vertex declaration), indices_offset = u32 indices, draws = [{first, count, db_key, vs, subset}]: db_key into material_programs.json (MP_006CQ's shader database; a mesh with `db` = a fallback level: that level's database, rows in fx-material-programs-<db>.json, same ids as the world pack's material_programs_<db>.json), vs = the row's vertex shader. textures = the ITextures those rows sample (path -> <texture_dir>/<file>)."

// childEmitter projects the emitter a PtEmitter processor names: the entity is a stand-in (probability 1, identity transform, the parent's
// instance cap), as vfxChild (vehiclefx.go).
func (r *fxrustRun) childEmitter(c fxChild) (*omap, error) {
	if !lfxGuidTail.MatchString(c.ref) {
		return nil, fmt.Errorf("bad emitter ref %s", c.ref)
	}
	identity := []any{1.0, 0.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 0.0, 0.0}
	entity := &sdNode{Tag: "instance", Attrs: map[string]string{"guid": ""}, Children: []*sdNode{
		{Tag: "field", Attrs: map[string]string{"name": "Emitter", "ref": c.ref}},
		{Tag: "field", Attrs: map[string]string{"name": "SpawnProbability"}, Float32: []any{1.0}},
		{Tag: "field", Attrs: map[string]string{"name": "MaxInstanceCount"}, Float32: []any{float64(0)}, Int32: []int64{c.maxInst}},
		{Tag: "complex", Attrs: map[string]string{"name": "Transform"}, Float32: identity},
	}}
	return r.emitter(entity, false)
}

var lfxGuidTail = regexp.MustCompile(`/([0-9A-Fa-f-]{36})$`)

// ---- the references

// lfxWalk follows the refs of dbx instances and collects the fields that name an effect.
type lfxWalk struct {
	r        *fxrustRun
	cache    map[string]*dbxView // lower-case partition -> its instances (nil = in no archive)
	fallback []*audioCtx         // the archives of other levels, asked for a vehicle / stand partition the level's own lack
	tried    bool
	owners   map[string]bool // partitions that are owners of their own: a walk from another owner stops there
}

// lfxNode is one instance (lower-case partition and guid).
type lfxNode struct{ part, guid string }

// lfxRef is one field that names an effect.
type lfxRef struct {
	owner  lfxNode
	field  string  // path inside the instance: FireEffects1p[0].Effect
	entry  *sdNode // the innermost complex field that holds it (its offset / rotation / flags), nil = the instance itself
	effect string  // partition of the effect, as the ref spells it
}

// lfxFallbackLevels: ovFallbackDBs, then the level of a stand whose blueprint only another level carries (stSpecs.tree).
func lfxFallbackLevels() []string {
	out := append([]string(nil), ovFallbackDBs["mp_006cq"]...)
	for _, s := range stSpecs {
		if s.tree != "" {
			out = append(out, s.tree)
		}
	}
	return out
}

func (w *lfxWalk) load(part string) *dbxView {
	key := fxLower(part)
	if v, ok := w.cache[key]; ok {
		return v
	}
	var view *dbxView
	if _, doc, err := w.r.a.dbxFile(key + ".dbx"); err == nil {
		view = newDbxView(doc)
	} else if strings.HasPrefix(key, "objects/vehicles/") || strings.HasPrefix(key, "objects/weapons/stationary/") {
		w.openFallback()
		for _, ctx := range w.fallback {
			if _, doc, err := ctx.dbxFile(key + ".dbx"); err == nil {
				view = newDbxView(doc)
				break
			}
		}
	}
	w.cache[key] = view
	return view
}

func (w *lfxWalk) openFallback() {
	if w.tried {
		return
	}
	w.tried = true
	for _, level := range lfxFallbackLevels() {
		ctx, err := newAudioCtx(w.r.a.sc.game, level, w.r.a.out)
		if err != nil {
			w.r.problem("fallback level %s: %v", level, err)
			continue
		}
		w.fallback = append(w.fallback, ctx)
	}
}

// lfxSkip: partitions without entities (waves, clips, textures): not followed.
func lfxSkip(part string) bool {
	for _, p := range []string{"sound/", "animations/", "characters/animations/", "textures/"} {
		if strings.HasPrefix(part, p) {
			return true
		}
	}
	return false
}

// lfxVisit calls f for every ref below a node, with the field's path and the innermost complex field that holds it.
func lfxVisit(n *sdNode, path string, entry *sdNode, f func(ref, path string, entry *sdNode)) {
	index := 0
	for _, c := range n.Children {
		name := c.Attrs["name"]
		p := path + "." + name
		if path == "" {
			p = name
		}
		if name == "" || n.Tag == "array" {
			p = fmt.Sprintf("%s[%d]", path, index)
			index++
		}
		if ref := c.Attrs["ref"]; ref != "" && ref != "null" {
			f(ref, p, entry)
		}
		inner := entry
		if c.Tag == "complex" {
			inner = c
		}
		lfxVisit(c, p, inner, f)
	}
}

// run walks from every instance of partition root. It returns the effect refs in walk order, the instance each instance was first reached
// from, and the partitions reached.
func (w *lfxWalk) run(root string) ([]lfxRef, map[lfxNode]lfxNode, map[string]bool) {
	var refs []lfxRef
	root = fxLower(root)
	from := map[lfxNode]lfxNode{}
	seen := map[lfxNode]bool{}
	parts := map[string]bool{root: true}
	var queue, rest []lfxNode
	// the asset first (the blueprint entity it names), so `via` starts at the top; then every instance nothing named
	for _, n := range w.load(root).list() {
		node := lfxNode{root, fxLower(n.Attrs["guid"])}
		t := n.Attrs["type"]
		if strings.HasSuffix(t, "VehicleAsset") || strings.HasSuffix(t, "SoldierWeaponData") || strings.HasSuffix(t, "SoldierAsset") {
			queue = append(queue, node)
			seen[node] = true
		} else {
			rest = append(rest, node)
		}
	}
	for len(queue) > 0 || len(rest) > 0 {
		if len(queue) == 0 {
			node := rest[0]
			rest = rest[1:]
			if !seen[node] {
				seen[node] = true
				queue = append(queue, node)
			}
			continue
		}
		node := queue[0]
		queue = queue[1:]
		view := w.load(node.part)
		if view == nil {
			continue
		}
		n := view.by[node.guid]
		if n == nil {
			continue
		}
		lfxVisit(n, "", nil, func(ref, path string, entry *sdNode) {
			to := lfxNode{node.part, fxLower(ref)}
			if strings.Contains(ref, "/") {
				to = lfxNode{fxLower(b3Dir(ref)), fxLower(ref[strings.LastIndex(ref, "/")+1:])}
			}
			if to.part != node.part && w.isEffect(to.part) {
				refs = append(refs, lfxRef{owner: node, field: path, entry: entry, effect: b3Dir(ref)})
				return
			}
			if seen[to] || lfxSkip(to.part) || (to.part != root && w.owners[to.part]) {
				return
			}
			seen[to] = true
			from[to] = node
			parts[to.part] = true
			queue = append(queue, to)
		})
	}
	return refs, from, parts
}

func (w *lfxWalk) isEffect(part string) bool {
	v := w.load(part)
	return v != nil && len(v.ofType("Entity.EffectAsset")) > 0
}

// list is every instance of the view (none when the partition is missing).
func (v *dbxView) list() []*sdNode {
	if v == nil {
		return nil
	}
	return v.all
}

func lfxShortType(n *sdNode) string {
	t := n.Attrs["type"]
	return t[strings.LastIndex(t, ".")+1:]
}

// lfxOwner is one owner of the table.
type lfxOwner struct{ id, kind, part string }

// ownersOf: the vehicles and stands, then the weapons of the manifest and every weapon and soldier the level reaches, then its materials.
func (w *lfxWalk) ownersOf(level map[string]bool) ([]lfxOwner, error) {
	var out []lfxOwner
	for _, s := range vhSpecs {
		out = append(out, lfxOwner{s.id, "vehicle", fxLower(s.dir + "/" + s.blueprint)})
	}
	for _, s := range stSpecs {
		out = append(out, lfxOwner{s.id, "stand", fxLower(s.dir + "/" + s.blueprint)})
	}
	raw, err := weaponsFile("", "weapon-manifest.json")
	if err != nil {
		return nil, err
	}
	var manifest fxrustManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for _, wr := range manifest.Weapons {
		main := wr.DbxMain
		if main == "" {
			main = wr.DbxDir
		}
		ids[fxLower("objects/weapons/handheld/"+wr.DbxDir+"/"+main)] = wr.ID
		for v, vr := range wr.Variants {
			ids[fxLower("objects/weapons/handheld/"+wr.DbxDir+"/"+vr.DbxMain)] = wr.ID + "/" + v
		}
	}
	all := map[string]bool{}
	for p := range level {
		all[p] = true
	}
	for p := range ids {
		all[p] = true
	}
	for _, g := range gadgetRows {
		all[fxLower(g.main)] = true
	}
	for _, p := range lfxKeys(all) {
		view := w.load(p)
		if view == nil {
			continue
		}
		if len(view.ofType("GameSharedResources.SoldierWeaponData")) > 0 {
			kind, id := "weapon", ids[p]
			for _, g := range gadgetRows {
				if id == "" && fxLower(g.main) == p {
					kind, id = "gadget", g.id
				}
			}
			if id == "" {
				id = fxEffectKey(p)
			}
			out = append(out, lfxOwner{id, kind, p})
		} else if len(view.ofType("GameSharedResources.SoldierEntityData")) > 0 {
			out = append(out, lfxOwner{strings.TrimPrefix(p, "objects/soldiers/"), "soldier", p})
		}
	}
	return append(out, lfxOwner{"materials", "materials", levelFxMaterials}), nil
}

// lfxPairs: data row guid -> the [material, material] pairs of the relations that name it.
func lfxPairs(view *dbxView) map[string][]any {
	name := map[string]string{}
	for _, n := range view.ofType("Entity.MaterialData") {
		name[fxLower(n.Attrs["guid"])] = sdText(sdFields(n)["Name"])
	}
	out := map[string][]any{}
	for _, n := range view.ofType("Entity.MaterialRelationData") {
		f := sdFields(n)
		pair := []any{name[fxLower(sdRefOf(f["Material1"]))], name[fxLower(sdRefOf(f["Material2"]))]}
		for _, ref := range sdRefList(f["Data"]) {
			out[fxLower(ref)] = append(out[fxLower(ref)], pair)
		}
	}
	return out
}

// lfxTable is effect-refs.json while it is built.
type lfxTable struct {
	w         *lfxWalk
	instances map[string]*omap
	where     map[string]string // instance guid -> its partition
	rows      []any
	effects   map[string]string // effect key -> canonical partition
	home      map[string]string // effects.json: effect key -> partition (lower case)
	perKind   map[string]int
}

// lfxBigTypes: instances whose fields say nothing about an effect and are large (7.5 MB of weapon data the weapon packs carry).
var lfxBigTypes = map[string]bool{"SoldierWeaponData": true, "SoldierEntityData": true, "LevelData": true}

// addInstance keeps the fields of an instance and returns its key (the guid; with the partition when two partitions share a guid).
func (t *lfxTable) addInstance(node lfxNode) string {
	key := node.guid
	if p, ok := t.where[key]; ok && p != node.part {
		key = node.part + "/" + node.guid
	}
	if t.instances[key] == nil {
		n := t.w.load(node.part).by[node.guid]
		t.where[key] = node.part
		t.instances[key] = om("type", lfxShortType(n), "partition", t.w.r.canon(node.part))
		if !lfxBigTypes[lfxShortType(n)] {
			t.instances[key].set("fields", fullFields(n, nil))
		}
	}
	return key
}

// effectKey is the key of an effect: the last path component, or the whole partition (lower case) when another effect has that name
// (Effect_MetalPlates_M_01 exists for houses and for objects; effects.json's one keeps the short key).
func (t *lfxTable) effectKey(part string) string {
	key := fxEffectKey(part)
	home, atHome := t.home[key]
	old, taken := t.effects[key]
	if (atHome && home != fxLower(part)) || (taken && old != part) {
		key = fxLower(part)
	}
	t.effects[key] = part
	return key
}

func (t *lfxTable) add(o lfxOwner, ref lfxRef, from map[lfxNode]lfxNode, pairs map[string][]any) {
	key := t.effectKey(t.w.r.canon(ref.effect))
	n := t.w.load(ref.owner.part).by[ref.owner.guid]
	row := om("kind", o.kind, "owner", o.id, "type", lfxShortType(n), "field", ref.field, "effect", key, "instance", t.addInstance(ref.owner))
	if ref.entry != nil {
		fields := fullFields(ref.entry, map[string]bool{"Effect": true}) // the effect itself is the row's `effect`
		if len(fields.keys) > 0 {
			row.set("entry", fields)
		}
	}
	if p := pairs[ref.owner.guid]; p != nil {
		row.set("materials", p)
	}
	via := []any{}
	for at, ok := from[ref.owner]; ok && len(via) < 32; at, ok = from[at] {
		via = append([]any{t.addInstance(at)}, via...)
	}
	if len(via) > 0 {
		row.set("via", via)
	}
	t.rows = append(t.rows, row)
	t.perKind[o.kind]++
}

// lfxKindOf is the kind of a row no owner has, by the folder of the naming partition.
func lfxKindOf(part string) string {
	switch {
	case strings.HasPrefix(part, "levels/"):
		return "level"
	case strings.Contains(part, "vegetation"):
		return "vegetation"
	case strings.HasPrefix(part, "objects/"):
		return "object"
	}
	return "other"
}

// lfxKeys is the sorted keys of a set.
func lfxKeys(set map[string]bool) []string {
	var keys []string
	for k := range set {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

const levelFxRefNotes = "refs[]: kind (vehicle / stand / weapon / gadget / soldier / materials / level / vegetation / object / other), owner (vehicle or weapon id of the port's packs, else the " +
	"partition's last name), type + field = the dbx class and the field path that names the effect, effect = the key (lower-case last path component), instance = key into instances, " +
	"entry = the fields next to the effect inside a list entry (FireEffects1p / 3p: offset, rotation, zoom and their flags), via = the instances from the owner's top " +
	"entity down to it (keys into instances; a component's transform is its fields.transform, 12 floats right / up / forward / position), materials = the [material, material] pairs of a material relation. " +
	"instances[].fields: every value field as in the dbx (vectors without padding, refs into other partitions as the partition; null and local refs left out). " +
	"effects.<key>: file = the pack file that carries its emitters (effects.json, effects-level.json; null = only sounds), sounds = its SoundEntityData (template, transform 12 floats in the effect's frame), emitters (an effect of effects.json only) = what that file does not say about its emitters, " +
	"in the data's order; effects.json lacks the last two of fx_muzz_atlauncher_3p (child = the key in effects-level.json, fields, templateExtra, chains, evaluatorInput per processor)."

const levelFxNotes = "The effects Levels/MP_006CQ, the vehicles and the stands name (effect-refs.json) that effects.json lacks, in the shape of effects.json. Extra keys per effect: entity = the EffectEntityData fields, sounds = its SoundEntityData, " +
	"childOf = the row is the emitter that the particles of those effects' emitters (their `child`) carry. Per emitter: entity.fields = the EmitterEntityData fields, templateExtra = every template field template lacks " +
	"(actAsPointLight + pointLight*, physics, compositeMeshPartNames = hashes of the mesh's part names: h = 5381, h = h * 33 ^ byte over the lower-case name, u32), chains.template / document = the processor order from that instance's RootProcessor (NextProcessor; the template's has every processor, spawn ones first), base = the effect key of an enabled BaseEmitter's emitter (its row has baseOf), " +
	"processors.<Name>.evaluatorInput when it is not EfNormTime. An emitter with SpawnCompositeMeshParts has no SpawnRate. Emitters MP_006CQ does not load come from " +
	"Levels/MP_006 or MP_003 with their texture cells moved onto MP_006CQ's atlas. meshes = the ParticleMesh partitions and the effects that use them."

func buildLevelFx(a *audioCtx) ([]audioFile, error) {
	home := filepath.Join(a.out, "common", "fx", "effects.json")
	data, err := os.ReadFile(home)
	if err != nil {
		return nil, fmt.Errorf("levelfx needs the fxrust pack's effects.json in the data root: %w", err)
	}
	var have struct {
		Effects map[string]struct {
			Name     string            `json:"name"`
			Emitters []json.RawMessage `json:"emitters"`
		} `json:"effects"`
	}
	if err := json.Unmarshal(data, &have); err != nil {
		return nil, fmt.Errorf("%s: %w", home, err)
	}
	r := &fxrustRun{a: a, d: newB3Dbx(a), effectParts: map[string]bool{}, effectKeys: map[string]string{}, full: true, children: map[string]fxChild{}}
	w := &lfxWalk{r: r, cache: map[string]*dbxView{}, owners: map[string]bool{}}
	homeParts := map[string]string{}
	for k, e := range have.Effects {
		homeParts[k] = fxLower(e.Name)
	}
	t, err := w.table(homeParts)
	if err != nil {
		return nil, err
	}

	docs := map[string]*omap{}
	table := om()
	nSounds, inHome, soundOnly := 0, 0, 0
	parents := map[string]map[string]bool{}
	names := map[string]bool{}
	for k := range t.effects {
		names[k] = true
	}
	for _, k := range lfxKeys(names) {
		doc, err := r.effectDoc(t.effects[k])
		if err != nil {
			r.problem("effect %s: %v", k, err)
			table.set(k, om("partition", t.effects[k], "file", nil, "sounds", []any{}, "why", err.Error()))
			continue
		}
		soundsAny, _ := doc.get("sounds")
		emAny, _ := doc.get("emitters")
		skAny, _ := doc.get("skippedEmitters")
		sounds, emitters, skipped := soundsAny.([]any), emAny.([]any), skAny.([]any)
		for _, s := range skipped {
			r.problem("effect %s: emitter left out: %v", k, s)
		}
		nSounds += len(sounds)
		_, atHome := have.Effects[k]
		// a sound wrapper (Sound/**, Effects/Weapons/SoundEffects/**) has nothing but sounds: the table carries them. An effect without
		// emitters below FX/ (FX_SoundOnly_L) stays a row of the pack, as fx_soundonly_s / _m are in effects.json
		wrapper := len(emitters) == 0 && len(skipped) == 0 && !strings.HasPrefix(fxLower(t.effects[k]), "fx/")
		var file any
		switch {
		case atHome:
			file = "effects.json"
			inHome++
		case wrapper:
			soundOnly++
		default:
			file = "effects-level.json"
			docs[k] = doc
		}
		ent, _ := doc.get("entity")
		row := om("partition", t.effects[k], "file", file, "entity", ent, "sounds", sounds)
		if atHome {
			row.set("emitters", lfxHomeEmitters(emitters))
			for _, x := range emitters {
				if c, ok := x.(*omap).get("child"); ok {
					lfxPut(parents, c.(string), k)
				}
			}
			if len(emitters) != len(have.Effects[k].Emitters) {
				r.problem("effect %s: effects.json has %d of its %d emitters", k, len(have.Effects[k].Emitters), len(emitters))
			}
		}
		table.set(k, row)
	}
	r.addChildren(docs, homeParts)
	effects, meshDoc, nEmitters, err := lfxEffects(docs, parents)
	if err != nil {
		return nil, err
	}

	// the weapons' tracer needle: its effects (FX_Tracer_Generic_S, FX_Tracer_Sniper) live in effects.json, so no level effect names its mesh
	stems := append([]string(nil), meshDoc.keys...)
	if !slices.Contains(stems, levelFxTracerMesh) {
		stems = append(stems, levelFxTracerMesh)
	}
	// the particle meshes of the effects in effects.json (the break debris: metal fence, sandbags, wood splinters): their emitters are not
	// in this file, so no mesh of theirs is in meshDoc
	for _, k := range slices.Sorted(maps.Keys(have.Effects)) {
		for _, raw := range have.Effects[k].Emitters {
			var e struct {
				Template struct {
					EmittableType string `json:"emittableType"`
					Mesh          string `json:"mesh"`
				} `json:"template"`
			}
			if json.Unmarshal(raw, &e) == nil && e.Template.EmittableType == "ParticleMesh" && e.Template.Mesh != "" && !slices.Contains(stems, e.Template.Mesh) {
				stems = append(stems, e.Template.Mesh)
			}
		}
	}
	meshFile, meshBin, meshPrograms, err := r.levelFxMeshes(stems)
	if err != nil {
		return nil, err
	}
	meshJSON := append(pyDump(meshFile, true), '\n')

	ids := map[string]bool{}
	for k := range t.instances {
		ids[k] = true
	}
	instances := om()
	for _, k := range lfxKeys(ids) {
		instances.set(k, t.instances[k])
	}
	probs := []any{}
	for _, p := range r.problems {
		probs = append(probs, p)
		fmt.Println("[levelfx] PROBLEM", p)
	}
	fxFile := append(pyDump(om("version", 1, "notes", levelFxNotes, "problems", probs, "meshes", meshDoc, "effects", effects), true), '\n')
	refFile := append(pyDump(om("version", 1, "level", levelAmbientLevel, "notes", levelFxRefNotes, "refs", t.rows, "effects", table, "instances", instances), true), '\n')
	kinds := map[string]bool{}
	for k := range t.perKind {
		kinds[k] = true
	}
	counts := []string{}
	for _, k := range lfxKeys(kinds) {
		counts = append(counts, fmt.Sprintf("%s %d", k, t.perKind[k]))
	}
	fmt.Printf("[levelfx] effects named %d (in effects.json %d, sound wrappers %d) | effects-level.json %d effects, %d emitters, %d meshes, %d bytes | refs %d (%s), instances %d, effect sounds %d, %d bytes | problems %d\n",
		len(names), inHome, soundOnly, len(docs), nEmitters, len(meshDoc.keys), len(fxFile), len(t.rows), strings.Join(counts, ", "), len(ids), nSounds, len(refFile), len(r.problems))
	prov := bt(fmt.Sprintf(`# data/common/fx provenance (level effects, levelfx)

Generated by §bc2export audio --only levelfx§ (bc2-exporter levelfx.go; deterministic) from the game archives' dbx; needs the fxrust pack's effects.json.

| file | bytes | sha256 |
|---|---|---|
| effects-level.json | %d | %s |
| effect-refs.json | %d | %s |
| fx-meshes.json | %d | %s |
| fx-meshes.bin | %d | %s |
`, len(fxFile), sha256Hex(fxFile), len(refFile), sha256Hex(refFile), len(meshJSON), sha256Hex(meshJSON), len(meshBin), sha256Hex(meshBin)))
	files := []audioFile{{"common/fx/effects-level.json", fxFile}, {"common/fx/effect-refs.json", refFile},
		{"common/fx/fx-meshes.json", meshJSON}, {"common/fx/fx-meshes.bin", meshBin}, {"common/fx/PROVENANCE-levelfx.md", []byte(prov)}}
	levels := []string{}
	for level := range meshPrograms {
		levels = append(levels, level)
	}
	sort.Strings(levels)
	for _, level := range levels {
		files = append(files, audioFile{"common/fx/fx-material-programs-" + level + ".json", meshPrograms[level]})
	}
	return files, nil
}

// table walks the level and every owner and collects the rows: the owners' own first, then what only the level reaches.
func (w *lfxWalk) table(home map[string]string) (*lfxTable, error) {
	levelRefs, levelFrom, reached := w.run(levelAmbientLevel)
	owners, err := w.ownersOf(reached)
	if err != nil {
		return nil, err
	}
	for _, o := range owners {
		w.owners[o.part] = true
		if w.load(o.part) == nil {
			w.r.problem("%s %s: partition %s not found", o.kind, o.id, o.part)
		}
	}
	t := &lfxTable{w: w, instances: map[string]*omap{}, where: map[string]string{}, effects: map[string]string{}, home: home, perKind: map[string]int{}}
	pairs := map[string][]any{}
	if mv := w.load(levelFxMaterials); mv != nil {
		pairs = lfxPairs(mv)
	}
	owned := map[string]bool{}
	for _, o := range owners {
		refs, from, _ := w.run(o.part)
		for _, ref := range refs {
			owned[ref.owner.part+"#"+ref.owner.guid+"#"+ref.field] = true
			t.add(o, ref, from, pairs)
		}
	}
	for _, ref := range levelRefs {
		if owned[ref.owner.part+"#"+ref.owner.guid+"#"+ref.field] {
			continue
		}
		o := lfxOwner{fxEffectKey(ref.owner.part), lfxKindOf(ref.owner.part), ref.owner.part}
		t.add(o, ref, levelFrom, nil)
	}
	for _, part := range levelFxUnowned {
		t.effectKey(w.r.canon(part))
	}
	return t, nil
}

// lfxHomeEmitters is what effects.json does not say about its emitters (it keeps its bytes), in its emitter order.
func lfxHomeEmitters(emitters []any) []any {
	out := []any{}
	for _, x := range emitters {
		e := x.(*omap)
		name, _ := e.get("name")
		ent, _ := e.get("entity")
		fields, _ := ent.(*omap).get("fields")
		extra, _ := e.get("templateExtra")
		chains, _ := e.get("chains")
		row := om("name", name, "fields", fields, "templateExtra", extra, "chains", chains)
		for _, link := range []string{"child", "base"} {
			if key, ok := e.get(link); ok {
				row.set(link, key)
			}
		}
		procs, _ := e.get("processors")
		inputs := om()
		for i, k := range procs.(*omap).keys {
			if in, ok := procs.(*omap).vals[i].(*omap).get("evaluatorInput"); ok {
				inputs.set(k, in)
			}
		}
		if len(inputs.keys) > 0 {
			row.set("evaluatorInput", inputs)
		}
		out = append(out, row)
	}
	return out
}

// addChildren adds the child emitters, each an effect of its own; a child's own child joins the queue.
func (r *fxrustRun) addChildren(docs map[string]*omap, home map[string]string) {
	done := map[string]bool{}
	for {
		waiting := map[string]bool{}
		for k := range r.children {
			if !done[k] {
				waiting[k] = true
			}
		}
		if len(waiting) == 0 {
			return
		}
		for _, k := range lfxKeys(waiting) {
			done[k] = true
			if home[k] != "" || docs[k] != nil {
				continue
			}
			em, err := r.childEmitter(r.children[k])
			if err != nil {
				r.problem("child emitter %s: %v", k, err)
				continue
			}
			docs[k] = om("name", k, "assetGuid", nil, "source", nil, "maxInstanceCount", 1, "skippedEmitters", []any{}, "emitters", []any{em})
		}
	}
}

// lfxEffects orders the effects, sets childOf, checks the reader's limits and lists the particle meshes.
// `parents`: child key -> the effects.json effects that carry it.
func lfxEffects(docs map[string]*omap, parents map[string]map[string]bool) (*omap, *omap, int, error) {
	names := map[string]bool{}
	for k := range docs {
		names[k] = true
	}
	if len(docs) > levelFxMaxEffects {
		return nil, nil, 0, fmt.Errorf("%d effects, the reader takes %d", len(docs), levelFxMaxEffects)
	}
	bases := map[string]map[string]bool{}
	meshes := map[string]map[string]bool{}
	nEmitters := 0
	for _, k := range lfxKeys(names) {
		emAny, _ := docs[k].get("emitters")
		emitters := emAny.([]any)
		nEmitters += len(emitters)
		if len(emitters) > levelFxMaxEmitters {
			return nil, nil, 0, fmt.Errorf("effect %s has %d emitters, the reader takes %d", k, len(emitters), levelFxMaxEmitters)
		}
		for _, x := range emitters {
			e := x.(*omap)
			if c, ok := e.get("child"); ok {
				lfxPut(parents, c.(string), k)
			}
			if c, ok := e.get("base"); ok {
				lfxPut(bases, c.(string), k)
			}
			tpl, _ := e.get("template")
			kind, _ := tpl.(*omap).get("emittableType")
			mesh, _ := tpl.(*omap).get("mesh")
			if name, ok := mesh.(string); ok && kind == "ParticleMesh" {
				lfxPut(meshes, name, k)
			}
			procs, _ := e.get("processors")
			for _, pv := range procs.(*omap).vals {
				ev, _ := pv.(*omap).get("evaluators")
				if list, ok := ev.([]any); ok && len(list) > levelFxMaxEvaluators {
					return nil, nil, 0, fmt.Errorf("effect %s: %d evaluators, the reader takes %d", k, len(list), levelFxMaxEvaluators)
				}
			}
		}
	}
	effects := om()
	for _, k := range lfxKeys(names) {
		if p := parents[k]; p != nil {
			docs[k].set("childOf", lfxList(p))
		}
		if p := bases[k]; p != nil {
			docs[k].set("baseOf", lfxList(p))
		}
		effects.set(k, docs[k])
	}
	meshNames := map[string]bool{}
	for m := range meshes {
		meshNames[m] = true
	}
	meshDoc := om()
	for _, m := range lfxKeys(meshNames) {
		meshDoc.set(m, lfxList(meshes[m]))
	}
	return effects, meshDoc, nEmitters, nil
}

func lfxPut(m map[string]map[string]bool, key, value string) {
	if m[key] == nil {
		m[key] = map[string]bool{}
	}
	m[key][value] = true
}

func lfxList(set map[string]bool) []any {
	out := []any{}
	for _, k := range lfxKeys(set) {
		out = append(out, k)
	}
	return out
}

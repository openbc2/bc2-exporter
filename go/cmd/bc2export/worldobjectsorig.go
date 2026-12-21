package main

// bc2export world --only objects-orig --world-pack <folder with world.json / world.bin> --out <bc2-rust-data>: the original DX9 draws of
// every drawn world object subset with a shader db index (world.json subset `db`, with or without a translated `mat`; glass and invisible
// batches excluded), for the Rust port's original-program path (OpenBC2 bc2-data soldiers.rs `objects`, render objects_orig.rs).
// Export all, the Rust consumer chooses (the translated world programs stay its fallback). `skipped` lists the subsets left out with a
// `kind` (the coverage lines group by it) and the detail `why`.
// Per world.json batch: the source vertex records of its mesh (the meshes step with raw records, glbMeshFile) expanded by each subset's DX9
// declaration (objectRow: the row's own db.vs declaration) into ooSlots float4 per vertex by TEXCOORD usage index (origElements, as the
// weapons / hand-models / soldiers steps with their solElemSlots), in world.bin vertex order (each world subset paired with its lod0 primitive as world-lod does,
// its vertices = the primitive's records in first-use order, + the node translation), checked vertex by vertex against world.bin's
// positions; the draw rows {first, count, db_key, vs} (first / count = the world.json subset, db_key = world.json `db_keys[subset.db]`, i.e.
// the placed shader, vs = the chosen row's db.vs) and the textures of the Rust resolver's row (the first colour-pass row of that vs, sightRowEligible) with the
// .res sRGB bit (solTextures). Output <out>/<map>/world/objects_orig.json + objects_orig.bin (f32 elements) + objects_orig_textures/.
// Format 2 adds `capture_points` (worldcapturepoints.go: the Conquest flag pole + cloths the capture points spawn, own u32 indices in the
// same binary after the batches; reads the level dbx, so a run without --fe exports the map first).
// Format 3: the batches' elements have `slots` = ooSlots float4 per vertex; the capture points keep their own `capture_points.slots`
// (solElemSlots, the soldiers' layout their skinned draws use).
// Format 4: `env_probes` (worldenvcube.go: the level's StaticEnvmap cubes, `texture` indexes orig_textures); the rows also take the
// boneMatrices palette form when a db key has no placed form (objectRow), a row's byte elements must sit on the record's byte fields, and
// a subset whose part index is past the form's boneMatrices registers is skipped (ooPartsInRange).
// Format 5: `vehicles` / `vehicles_skipped` (worldvehiclesorig.go: the live vehicles' meshes on their own rows, their elements after the
// capture points in the binary).
// Format 6: stands, guns and the fallback level's shader database (`databases`, draw `db`).
// Format 7: `part_batches` / `part_batches_skipped` (worldobjectsorigparts.go: the destruction pack's swap part, always, wreck, clip and
// rubble batches, keyed by kind / asset / set / part / index, their elements after the vehicles in the binary).
// Format 9: `water` (worldwaterorig.go: the VisualWater sheets on their own rows, elements and u32 indices after the part batches).
// Format 10: the first-person sight meshes in `vehicles` (`mesh` "hud", worldvehiclesorig.go).
// Format 11: `soot` (worldsootorig.go: every SootMesh of the level, its own vertex records and u32 indices after the water, and the
// two soot textures in orig_textures).

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
)

// ooSlots: element slots of the world objects (usage indices 0..8: the acacia's declaration reads TEXCOORD8, vs_0087 db 87 FLOAT4 @60).
const ooSlots = 9

// ooDigits: numbers in a skip reason, folded for the per-kind coverage lines.
var ooDigits = regexp.MustCompile(`\d+`)

type ooSubset struct {
	First int  `json:"first"`
	Count int  `json:"count"`
	Db    *int `json:"db"`
	Mat   *int `json:"mat"`
}

type ooBatch struct {
	Mesh            string     `json:"mesh"`
	Category        string     `json:"category"`
	Glass           any        `json:"glass"`
	Vertices        int        `json:"vertices"`
	Indices         int        `json:"indices"`
	PositionsOffset int        `json:"positions_offset"`
	IndicesOffset   int        `json:"indices_offset"`
	Subsets         []ooSubset `json:"subsets"`
	Draw            []int      `json:"draw"`
	Instances       []int      `json:"instances"`
}

type ooWorld struct {
	DbKeys  []string  `json:"db_keys"`
	Batches []ooBatch `json:"batches"`
}

// ooPrim is one lod0 primitive of the raw GLB: its subset name and source vertex records.
type ooPrim struct {
	subset string
	raw    []byte
	stride int
	// the record's fields (extras.attribute_map: offset + stored format), for the declaration check of objectRow
	attrs []maAttr
}

func ooPrims(g *maGlb) ([]ooPrim, error) {
	var out []ooPrim
	for _, p := range g.lod0Primitives() {
		pos, ok := p.p.Attributes["POSITION"]
		if !ok {
			return nil, fmt.Errorf("primitive %s without POSITION", p.p.Extras.Subset)
		}
		count := g.doc.Accessors[pos].Count
		pr := ooPrim{subset: p.p.Extras.Subset, attrs: p.attrs}
		if ri := p.p.Extras.RawVertices; ri != nil && p.p.Extras.RawStride > 0 {
			a := g.doc.Accessors[*ri]
			if a.ComponentType != 5121 || a.Count != count*p.p.Extras.RawStride {
				return nil, fmt.Errorf("primitive %s: raw_vertices accessor %d is not %d x %d bytes", p.p.Extras.Subset, *ri, count, p.p.Extras.RawStride)
			}
			start := g.doc.BufferViews[a.BufferView].ByteOffset + a.ByteOffset
			if start+a.Count > len(g.bin) {
				return nil, fmt.Errorf("primitive %s: raw_vertices past the buffer", p.p.Extras.Subset)
			}
			pr.raw, pr.stride = g.bin[start:start+a.Count], p.p.Extras.RawStride
		}
		out = append(out, pr)
	}
	return out, nil
}

// ooGlb is one mesh GLB in both readers: the raw records (maGlb) and the world build's primitive order / renumbering (wlGlb, world-lod).
type ooGlb struct {
	ma *maGlb
	wl *wlGlb
}

// ooPair is the lod0 primitive of a world subset (-1: none) and the subset's first world vertex.
type ooPair struct {
	prim, base int
}

// ooPairSubsets pairs every subset of a world batch with an unused lod0 primitive, in subset order (the world-lod join, worldlod.go).
func ooPairSubsets(w *wlWorldArrays, subsets []wlSubset, lod0 []*wlPrim) []ooPair {
	var stats wlStats
	unused := make([]bool, len(lod0))
	for i := range unused {
		unused[i] = true
	}
	pairs := make([]ooPair, len(subsets))
	for si := range subsets {
		pairs[si] = ooPair{-1, -1}
		for pi := range lod0 {
			if !unused[pi] {
				continue
			}
			if base := wlSameSubset(w, &subsets[si], lod0[pi], &stats); base >= 0 {
				pairs[si] = ooPair{pi, base}
				unused[pi] = false
				break
			}
		}
	}
	return pairs
}

// ooPartsInRange is "" when the x lane of the declaration's byte element (the part index the boneMatrices forms read: vs824 `rnd(v5.x)`,
// vs1070 `rnd(3 * v4.x)`) is below form.parts() on every used record, else why not. Nothing to check without boneMatrices or a byte element.
func ooPartsInRange(el []float32, used []int, decl []t2Decl, form ooRowForm) string {
	if form.bones == 0 {
		return ""
	}
	slot := -1
	for _, d := range decl {
		if d.typ == "UBYTE4" || d.typ == "UBYTE4N" || d.typ == "D3DCOLOR" {
			slot = d.index
		}
	}
	if slot < 0 {
		return ""
	}
	limit := form.parts()
	for _, v := range used {
		part := el[(v*ooSlots+slot)*4]
		if part < 0 || int(part+0.5) >= limit {
			return fmt.Sprintf("record %d reads part %v, the vertex shader holds %d", v, part, limit)
		}
	}
	return ""
}

// ooTranslationOnly: the glTF node matrix (column major) has the identity 3x3 part.
func ooTranslationOnly(m []float64) bool {
	if len(m) != 16 {
		return false
	}
	for i := 0; i < 12; i++ {
		if m[i] != wlIdentity[i] {
			return false
		}
	}
	return m[15] == 1
}

func worldObjectsOrig(c *worldCtx) error {
	if c.pack == "" {
		return fmt.Errorf("objects-orig needs --world-pack (the folder with world.json / world.bin the game reads)")
	}
	wj, err := os.ReadFile(filepath.Join(c.pack, "world.json"))
	if err != nil {
		return err
	}
	wb, err := os.ReadFile(filepath.Join(c.pack, "world.bin"))
	if err != nil {
		return err
	}
	var world ooWorld
	if err := json.Unmarshal(wj, &world); err != nil {
		return fmt.Errorf("world.json: %v", err)
	}
	var wlw wlWorld // the same batches as world-lod reads them (subset names / shaders, normals offset)
	if err := json.Unmarshal(wj, &wlw); err != nil || len(wlw.Batches) != len(world.Batches) {
		return fmt.Errorf("world.json batches: %v", err)
	}
	orig, err := newOrigDraws(c.game, c.mapName, filepath.Join(c.tmp, "t2dump"), c.st)
	if err != nil {
		return err
	}
	const texDir = "objects_orig_textures"
	olib, err := newSolTextures(c.st, filepath.Join(c.root, texDir))
	if err != nil {
		return err
	}
	glbs := map[string]*ooGlb{}
	var bin []byte
	batches := []any{}
	skipped := []any{}
	// coverage per skip kind: batches, subsets, instances (the placements of the batches it hits, each batch once)
	type ooKind struct {
		batches            map[int]bool
		subsets, instances int
	}
	kinds := map[string]*ooKind{}
	var kindOrder []string
	skip := func(bi int, mesh, kind, why string, subsets int) {
		fmt.Printf("  objects-orig: batch %d %s: %s\n", bi, mesh, why)
		skipped = append(skipped, om("batch", bi, "mesh", mesh, "kind", kind, "why", why, "subsets", subsets, "instances", len(world.Batches[bi].Instances)))
		k := kinds[kind]
		if k == nil {
			k = &ooKind{batches: map[int]bool{}}
			kinds[kind] = k
			kindOrder = append(kindOrder, kind)
		}
		if !k.batches[bi] {
			k.batches[bi] = true
			k.instances += len(world.Batches[bi].Instances)
		}
		k.subsets += subsets
	}
	nDraws, nVerts, nDrawn, nBatches := 0, 0, 0, 0
	for bi := range world.Batches {
		b := &world.Batches[bi]
		if b.Category == "invisible" || wlTruthy(b.Glass) {
			continue
		}
		// every drawn subset with a shader db index (export all: the Rust side chooses, and the translated world programs stay its fallback)
		var want []int
		noDb := 0
		for si, s := range b.Subsets {
			drawn := b.Draw == nil
			for _, d := range b.Draw {
				drawn = drawn || d == si
			}
			if !drawn {
				continue
			}
			if s.Db == nil {
				noDb++
				continue
			}
			want = append(want, si)
		}
		if len(want)+noDb == 0 {
			continue
		}
		nBatches++
		nDrawn += len(want) + noDb
		if noDb > 0 {
			skip(bi, b.Mesh, "no shader db index", fmt.Sprintf("%d drawn subsets without a db index", noDb), noDb)
		}
		if len(want) == 0 {
			continue
		}
		ex, err := ooExpand(c, glbs, orig, olib, world.DbKeys, b, &wlw.Batches[bi], wb, "world.bin", nil, want, nil)
		if err != nil {
			return fmt.Errorf("batch %d %s: %v", bi, b.Mesh, err)
		}
		if ex.batchKind != "" {
			skip(bi, b.Mesh, ex.batchKind, ex.batchWhy, len(want))
			continue
		}
		elems, draws, why := ex.elems, ex.draws, ex.why
		for _, w := range why {
			skip(bi, b.Mesh, w.kind, w.text, 1)
		}
		if len(draws) == 0 {
			continue
		}
		offset := len(bin)
		for _, f := range elems {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
		}
		instances := []any{}
		for _, p := range b.Instances {
			instances = append(instances, p)
		}
		batches = append(batches, om("batch", bi, "mesh", b.Mesh, "category", b.Category, "placements", instances, "vertices", b.Vertices,
			"elements_offset", offset, "draws", draws))
		nDraws += len(draws)
		nVerts += b.Vertices
	}
	// the capture points' spawned objects (flag pole + cloths, worldcapturepoints.go): their own indices, after the batches in the binary
	capture, err := worldCapturePointsOrig(c, orig, olib, &bin)
	if err != nil {
		return err
	}
	// the live vehicles' meshes (worldvehiclesorig.go): their elements after the capture points in the binary
	// ...looked up in the map's own shader database, then its fallback levels' (ovFallbackDBs: Arica Rush for Arica Conquest), whose
	// textures come from that level's archives (olib.alt) and whose rows are written to material_programs_<level>.json next to this file
	dbs := []ovDB{{name: "", orig: orig, st: c.st, opened: true}}
	fallbacks, err := ovFallbackLevels(c.game, c.mapName)
	if err != nil {
		return err
	}
	for _, name := range fallbacks {
		dbs = append(dbs, ovDB{name: mapFolder(name)})
	}
	vehicles, vehiclesSkipped, usedKeys, err := worldVehiclesOrig(c, dbs, olib, &bin)
	if err != nil {
		return err
	}
	olib.prefer = nil
	opened := []string{}
	for _, d := range dbs[1:] {
		if d.opened && !d.failed {
			opened = append(opened, d.name)
		}
	}
	fmt.Printf("objects-orig: %d fallback level databases, opened %v\n", len(fallbacks), opened)
	// the destruction pack's part, wreck, rubble and clip batches (worldobjectsorigparts.go): their elements after the vehicles
	partBatches, partsSkipped, err := worldObjectsOrigParts(c, glbs, orig, olib, world.DbKeys, &bin)
	if err != nil {
		return err
	}
	// the VisualWater sheets (worldwaterorig.go): their elements and indices after the part batches
	water, err := worldWaterOrig(c, orig, olib, &bin)
	if err != nil {
		return err
	}
	// the SootMesh overlays (worldsootorig.go): their vertices and indices after the water
	soot, err := worldSootOrig(c, olib, &bin)
	if err != nil {
		return err
	}
	databases := []any{}
	for _, d := range dbs[1:] {
		keep := usedKeys[d.name]
		if len(keep) == 0 {
			continue
		}
		dis, err := newDisassembler()
		if err != nil {
			return err
		}
		mdoc, counts, _, err := buildMaterialPrograms(c.game, d.name, "", dis, keep)
		if err != nil {
			return err
		}
		file := "material_programs_" + d.name + ".json"
		if err := writeFileMk(filepath.Join(c.root, file), pyDump(mdoc, false)); err != nil {
			return err
		}
		fmt.Printf("objects-orig: database %s: %d materials of %d draw keys, %d programs, %d unsupported -> %s\n", d.name, counts[0], len(keep), counts[1], counts[2], file)
		databases = append(databases, om("db", d.name, "programs", file, "materials", counts[0]))
	}
	// the level's env probes (worldenvcube.go): the cube texture joins orig_textures
	probes, err := worldEnvProbes(c, olib)
	if err != nil {
		return err
	}
	textures := olib.listed
	if textures == nil {
		textures = []any{}
	}
	doc := om("format", "bc2-objects-orig-12", "slots", ooSlots, "binary", "objects_orig.bin",
		"world", om("bytes", len(wb), "sha256", sha256Of(wb)), "texture_dir", texDir, "orig_textures", textures, "batches", batches, "skipped", skipped,
		"capture_points", capture, "env_probes", probes, "vehicles", vehicles, "vehicles_skipped", vehiclesSkipped, "databases", databases,
		"part_batches", partBatches, "part_batches_skipped", partsSkipped, "water", water, "soot", soot)
	if err := writeFileMk(filepath.Join(c.root, "objects_orig.bin"), bin); err != nil {
		return err
	}
	if err := writeFileMk(filepath.Join(c.root, "objects_orig.json"), pyDump(doc, true)); err != nil {
		return err
	}
	fmt.Printf("objects-orig: %d drawn batches with %d drawn subsets; exported %d batches, %d draws, %d vertices, %d textures; bin %d bytes\n",
		nBatches, nDrawn, len(batches), nDraws, nVerts, len(textures), len(bin))
	for _, kind := range kindOrder {
		k := kinds[kind]
		fmt.Printf("objects-orig: skipped (%s): %d batches, %d subsets, %d instances\n", kind, len(k.batches), k.subsets, k.instances)
	}
	return nil
}

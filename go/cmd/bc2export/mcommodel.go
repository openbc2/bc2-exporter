package main

// mcom-model: the Rush M-COM crate (Objects/Objects/MPobjective) as a pack of its own: its meshes with their original DX9 draws, its Havok
// shapes and the crates the level places. Read from the archives of Arica's own Rush level (MP_006), never from an export tree or a world pack
// (Arica's world pack is the Conquest level's and places no crate), so it costs seconds and belongs to every user export.
// Output <out>/common/mcom/crate/:
//   world.json + world.bin + textures/   one batch per mesh part (Objective = intact, ObjectiveDestroyed = damaged) in the world pack's shape
//                                        (worldobjects.go), one instance per placed crate with the level's whole matrix
//   objects_orig.json + objects_orig.bin the same batches' original draws in the objects-orig shape (worldobjectsorig.go), rows in
//   material_programs_mp_006.json        the draws' materials of the MP_006 shader database, under the name `mcomModelDB` (Arica's own
//                                        objects_orig.json has a database mp_006 with other materials)
//   crate.json                           the placements, the blueprint's health states (which mesh part stands from which health down) and
//                                        the shapes of the Havok bodies ("h": the boxes, "e": the detailed mesh) per mesh part and material
// The other files of common/mcom (sounds, effects) are the audio pack's (audiomcom.go).

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bc2export/internal/dbx"
)

func init() { registerPort("mcom-model", runMcomModel) }

const (
	mcomModelLevel     = "mp_006"
	mcomModelDB        = "mp_006_mcom"
	mcomModelMesh      = "objects/objects/mpobjective/objective_mesh"
	mcomModelBlueprint = "objects/objects/mpobjective/mpobjective"
)

// mcomModelParts are the mesh parts the blueprint's health states name, in the order of the batches.
var mcomModelParts = []string{"Objective", "ObjectiveDestroyed"}

func runMcomModel(args []string) error {
	fs := flag.NewFlagSet("mcom-model", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	out := fs.String("out", "", "data root (receives common/mcom/crate/)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("mcom-model: need --out <data root>")
	}
	start := time.Now()
	m, err := loadMap(*game, mcomModelLevel)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "bc2mcom")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	st, err := openStore(*game, tmp, m)
	if err != nil {
		return err
	}
	placements, err := mcomPlacements(st, m.Level)
	if err != nil {
		return err
	}
	collision, err := mcomCollision(st, tmp, m.Level)
	if err != nil {
		return err
	}
	folder := filepath.Join(*out, "common", "mcom", "crate")
	c := &worldCtx{game: *game, mapName: mcomModelLevel, root: folder, st: st, tmp: tmp}
	orig, err := newOrigDraws(*game, mcomModelLevel, filepath.Join(tmp, "t2dump"), st)
	if err != nil {
		return err
	}
	// one texture folder for both files
	lib, err := newSolTextures(st, filepath.Join(folder, "textures"))
	if err != nil {
		return err
	}

	// 1. the world batches (the lod0 primitives of each part, as worldObjects adds them)
	w, err := newBinWriter(filepath.Join(folder, "world.bin"))
	if err != nil {
		return err
	}
	if _, err := c.glbMeshFile(mcomModelMesh); err != nil {
		return err
	}
	prims, err := loadMesh(filepath.Join(tmp, "meshes", filepath.FromSlash(treeRel(mcomModelMesh))+".glb"), false)
	if err != nil {
		return err
	}
	instances := []any{}
	matrices := []float64{}
	for i, p := range placements {
		instances = append(instances, i)
		matrices = append(matrices, p.matrix...)
	}
	matricesAt := w.write(bytesF32From64(matrices))
	dbKeys := []any{}
	batches := []any{}
	for _, part := range mcomModelParts {
		b := newBatch()
		subsets := []any{}
		for _, p := range prims {
			if ojStr(ojGet(p.extras, "part_name")) != "lod0|"+part || len(p.triangles) == 0 {
				continue
			}
			shader := ojStr(ojGet(p.extras, "shader"))
			// no `map`: every subset has an original draw, or the step fails below
			b.add(p, &plan{mapScale: 1.0})
			s := b.subsets[len(b.subsets)-1]
			subsets = append(subsets, om("name", s.name, "shader", s.shader, "first", s.first, "count", s.count, "key", s.key, "map", nil, "ao", nil, "placed", shader, "db", len(dbKeys)))
			dbKeys = append(dbKeys, mcomModelMesh+"/"+shader)
		}
		if len(subsets) == 0 {
			return fmt.Errorf("mcom-model: %s has no part %s", mcomModelMesh, part)
		}
		b.finishUVs()
		row := om("mesh", mcomModelMesh, "part", part, "glass", false, "category", "objects", "subsets", subsets, "instances", instances)
		objAppendFields(row, geomFields(b, w))
		row.set("matrices_offset", matricesAt)
		batches = append(batches, row)
		fmt.Printf("[mcom-model] %s: %d vertices, %d triangles, %d subsets\n", part, b.vertexCount(), len(b.indices)/3, len(subsets))
	}
	if err := w.close(); err != nil {
		return err
	}

	// 2. the original draws of those batches
	wj := pyDump(om("version", 3, "db_keys", dbKeys, "batches", batches), false)
	wb, err := os.ReadFile(filepath.Join(folder, "world.bin"))
	if err != nil {
		return err
	}
	var world ooWorld
	if err := json.Unmarshal(wj, &world); err != nil {
		return err
	}
	var wlw wlWorld
	if err := json.Unmarshal(wj, &wlw); err != nil {
		return err
	}
	glbs := map[string]*ooGlb{}
	keep := map[string]bool{}
	var bin []byte
	drawn := []any{}
	for bi := range world.Batches {
		b := &world.Batches[bi]
		part := mcomModelParts[bi]
		var want []int
		for si := range b.Subsets {
			want = append(want, si)
		}
		ex, err := ooExpand(c, glbs, orig, lib, world.DbKeys, b, &wlw.Batches[bi], wb, "world.bin", nil, want, nil)
		if err != nil {
			return fmt.Errorf("mcom-model: %s: %v", part, err)
		}
		if ex.batchKind != "" {
			return fmt.Errorf("mcom-model: %s: %s: %s", part, ex.batchKind, ex.batchWhy)
		}
		for _, why := range ex.why {
			return fmt.Errorf("mcom-model: %s: %s: %s", part, why.kind, why.text)
		}
		for _, d := range ex.draws {
			d := d.(*omap)
			d.set("db", mcomModelDB)
			key, _ := d.get("db_key")
			keep[strings.ToLower(key.(string))] = true
		}
		offset := len(bin)
		for _, f := range ex.elems {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
		}
		drawn = append(drawn, om("batch", bi, "mesh", b.Mesh, "category", b.Category, "placements", instances, "vertices", b.Vertices, "elements_offset", offset, "draws", ex.draws))
	}
	dis, err := newDisassembler()
	if err != nil {
		return err
	}
	programs, counts, _, err := buildMaterialPrograms(*game, mcomModelLevel, "", dis, keep)
	if err != nil {
		return err
	}
	if counts[0] != len(keep) || counts[2] != 0 {
		return fmt.Errorf("mcom-model: %d of %d materials, %d programs not translated", counts[0], len(keep), counts[2])
	}
	programFile := "material_programs_" + mcomModelLevel + ".json"

	// 3. the files
	notes := "The Rush M-COM crate of MP_006 (bc2export mcom-model): world.json shape, one batch per mesh part (`part`), one instance per crate of the level. " +
		"The looks are the original draws in objects_orig.json; which part stands at which health, and the collision shapes, are in crate.json."
	meta := om("version", 3, "notes", notes, "level", m.Level, "textures", lib.listed, "db_keys", dbKeys, "batches", batches)
	doc := om("format", "bc2-objects-orig-12", "slots", ooSlots, "binary", "objects_orig.bin", "texture_dir", "textures", "orig_textures", lib.listed, "batches", drawn,
		"databases", []any{om("db", mcomModelDB, "programs", programFile, "materials", counts[0])})
	placed := []any{}
	for _, p := range placements {
		placed = append(placed, om("guid", p.guid, "matrix", lClean(p.matrix)))
	}
	crate := om("format", "bc2-mcom-crate-1", "level", "Levels/"+m.Level, "blueprint", mcomModelBlueprint, "placements", placed,
		"states", collision.states, "asset", collision.asset, "bodies", collision.bodies)
	files := []struct {
		name string
		data []byte
	}{{"world.json", pyDump(meta, false)}, {"objects_orig.json", pyDump(doc, true)}, {"objects_orig.bin", bin}, {programFile, pyDump(programs, false)}, {"crate.json", pyDump(crate, false)}}
	for _, f := range files {
		if err := writeFileMk(filepath.Join(folder, f.name), f.data); err != nil {
			return err
		}
	}
	fmt.Printf("[mcom-model] %d crates, %d materials, %d programs, %d textures, %.1fs -> %s\n", len(placements), counts[0], counts[1], len(lib.listed), time.Since(start).Seconds(), folder)
	return nil
}

type mcomPlacement struct {
	guid   string
	matrix []float64
}

// mcomPlacements are the crates the level's object list places (Entity.ReferenceObjectData of the crate's blueprint), in its order.
func mcomPlacements(st *store, level string) ([]mcomPlacement, error) {
	raw, err := mcomDbxJSON(st, "Levels/"+level)
	if err != nil {
		return nil, err
	}
	d := &ldoc{}
	if err := json.Unmarshal(raw, d); err != nil {
		return nil, fmt.Errorf("%s: %v", level, err)
	}
	var out []mcomPlacement
	for _, part := range d.Tree {
		for _, inst := range part.Children {
			if inst.Tag != "instance" || inst.Attrs["type"] != "Entity.ReferenceObjectData" {
				continue
			}
			target, ok := lRef(inst, "ReferencedObject")
			if !ok {
				continue
			}
			partition, _ := lSplitRef(target)
			if strings.ToLower(partition) != mcomModelBlueprint {
				continue
			}
			matrix := lMatrix(inst)
			if matrix == nil {
				return nil, fmt.Errorf("mcom-model: crate %s has no transform", inst.Attrs["guid"])
			}
			// the unused fourth column holds garbage in the game's data (cpGarbage)
			matrix[3], matrix[7], matrix[11], matrix[15] = 0, 0, 0, 1
			out = append(out, mcomPlacement{inst.Attrs["guid"], matrix})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("mcom-model: %s places no crate", level)
	}
	return out, nil
}

// mcomDbxJSON is a partition of the archives in the JSON form of the export tree (dbx/<name>.dbx.json).
func mcomDbxJSON(st *store, partition string) ([]byte, error) {
	name := partition + ".dbx"
	data, err := st.read(name)
	if err != nil {
		return nil, err
	}
	root, err := dbx.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	e := st.info(name)
	return dbx.AppendJSON(nil, root, e.Name, e.Archive), nil
}

type mcomShapes struct {
	asset  string
	states []any
	bodies []any
}

// mcomCollision reads the crate's Havok asset as the collision pack does (cpProcessAsset, which reads an export tree: the three partitions
// and the resource it needs are written to tmp first).
func mcomCollision(st *store, tmp, level string) (out *mcomShapes, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mcom-model: %v", r)
		}
	}()
	materials := "levels/" + strings.ToLower(level) + "/materials_win32"
	putDbx := func(partition string) error {
		b, err := mcomDbxJSON(st, partition)
		if err != nil {
			return err
		}
		return writeFileMk(filepath.Join(tmp, "dbx", filepath.FromSlash(partition)+".dbx.json"), b)
	}
	for _, partition := range []string{materials, mcomModelBlueprint} {
		if err := putDbx(partition); err != nil {
			return nil, err
		}
	}
	bp := cpResolveBlueprint(newCpSources(tmp), mcomModelBlueprint)
	if bp.cls != "ok" || len(bp.comps) != 1 {
		return nil, fmt.Errorf("mcom-model: blueprint %s: %s %s, %d part components", mcomModelBlueprint, bp.cls, bp.reason, len(bp.comps))
	}
	if err := putDbx(bp.assetPath); err != nil {
		return nil, err
	}
	res, err := st.read(bp.assetPath + ".res")
	if err != nil {
		return nil, err
	}
	if err := writeFileMk(filepath.Join(tmp, "raw", filepath.FromSlash(bp.assetPath)+".res"), res); err != nil {
		return nil, err
	}
	src := newCpSources(tmp) // a new listing: it is cached at the first read
	mats := cpLoadMaterials(src, cpMapSource{materialsDbx: "dbx/" + materials + ".dbx.json"})
	a := cpProcessAsset(src, bp.assetPath, mats.byHash, &cpCtx{shrunk: map[string]bool{}, planesBad: map[string]float64{}})
	out = &mcomShapes{asset: bp.assetPath}
	for _, s := range bp.comps[0].states {
		out.states = append(out.states, om("health", s.health, "mesh", s.mesh))
	}
	for _, role := range cpRoles {
		mesh := a.meshes[role]
		if mesh == nil {
			continue
		}
		shapes := []any{}
		for si, sub := range mesh.subparts {
			// the vertices this shape uses, renumbered in first-use order
			number := map[uint32]int{}
			vertices, indices := []any{}, []any{}
			for t, owner := range mesh.triSub {
				if int(owner) != si {
					continue
				}
				for _, v := range mesh.indices[t*3 : t*3+3] {
					n, ok := number[v]
					if !ok {
						n = len(number)
						number[v] = n
						for k := uint32(0); k < 3; k++ {
							vertices = append(vertices, cpF32Short(float64(mesh.vertices[v*3+k])))
						}
					}
					indices = append(indices, n)
				}
			}
			shapes = append(shapes, om("part", a.partNames[sub.part], "material", mats.list[sub.material].name, "radius", cpF32Short(float64(sub.radius)), "vertices", vertices, "indices", indices))
		}
		out.bodies = append(out.bodies, om("body", role, "shapes", shapes))
	}
	return out, nil
}

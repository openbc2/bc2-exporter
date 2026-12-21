package main

// XMAS-1: the snowy firs of MP_007 (White Pass) as assets of their own, for the winter rounds of a map that has none (Arica): the meshes with
// their lod0 geometry, their textures and their original DX9 draws. Read from the mp_007 level archives, never from an export tree, so it costs
// seconds and belongs to every user export.
// Output <out>/weather/trees/, two files the Rust port already has readers for:
//   world.json + world.bin + textures/   one batch per tree in the world pack's shape (worldobjects.go; no placements, an identity matrix)
//   objects_orig.json + objects_orig.bin the same batches' original draws in the objects-orig shape (worldobjectsorig.go), rows in
//   material_programs_mp_007.json        the draws' materials of the MP_007 shader database (`databases`, every draw names it in `db`)
// Space: the mesh's own (metres, Y up, the trunk on the axis, y 0 = the ground of its placements: the roots reach below it).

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
)

func init() { registerPort("winter-trees", runWinterTrees) }

// winterTreeMeshes are the trees (mesh resource paths, lower case) in the order of the batches.
var winterTreeMeshes = []string{
	"objects/vegetation/trees/firtree/firtree_01_mesh",
	"objects/vegetation/trees/firtreesmall_01/firtreesmall_01_mesh",
}

const winterTreeLevel = "mp_007"

func runWinterTrees(args []string) error {
	fs := flag.NewFlagSet("winter-trees", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	out := fs.String("out", "", "data root of set B (receives weather/trees/)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("winter-trees: need --out <rust data root>")
	}
	start := time.Now()
	m, err := loadMap(*game, winterTreeLevel)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "bc2trees")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	st, err := openStore(*game, tmp, m)
	if err != nil {
		return err
	}
	folder := filepath.Join(*out, "weather", "trees")
	c := &worldCtx{game: *game, mapName: winterTreeLevel, root: folder, st: st, tmp: tmp}
	orig, err := newOrigDraws(*game, winterTreeLevel, filepath.Join(tmp, "t2dump"), st)
	if err != nil {
		return err
	}
	// one texture folder for both files
	lib, err := newSolTextures(st, filepath.Join(folder, "textures"))
	if err != nil {
		return err
	}

	// 1. the world batches (the lod0 primitives of the intact tree, as worldObjects adds them)
	w, err := newBinWriter(filepath.Join(folder, "world.bin"))
	if err != nil {
		return err
	}
	dbKeys := []string{}
	dbList := []any{}
	batches := []any{}
	for _, stem := range winterTreeMeshes {
		if _, err := c.glbMeshFile(stem); err != nil {
			return err
		}
		prims, err := loadMesh(filepath.Join(tmp, "meshes", filepath.FromSlash(treeRel(stem))+".glb"), false)
		if err != nil {
			return err
		}
		b := newBatch()
		var subsets []any
		for _, p := range prims {
			if len(p.triangles) == 0 {
				continue
			}
			shader := ojStr(ojGet(p.extras, "shader"))
			mapTex, err := winterTreeMap(orig, lib, stem+"/"+shader)
			if err != nil {
				return err
			}
			b.add(p, &plan{mapScale: 1.0, mapTex: mapTex})
			s := b.subsets[len(b.subsets)-1]
			subsets = append(subsets, om("name", s.name, "shader", s.shader, "first", s.first, "count", s.count, "key", s.key, "map", mapTex, "ao", nil, "placed", shader, "db", len(dbKeys)))
			dbKeys = append(dbKeys, stem+"/"+shader)
			dbList = append(dbList, stem+"/"+shader)
		}
		b.finishUVs()
		row := om("mesh", stem, "glass", false, "category", "vegetation", "subsets", subsets, "instances", []any{0})
		objAppendFields(row, geomFields(b, w))
		identity := []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
		row.set("matrices_offset", w.write(bytesF32From64(identity)))
		batches = append(batches, row)
		fmt.Printf("[winter-trees] %s: %d vertices, %d triangles, %d subsets\n", stem, b.vertexCount(), len(b.indices)/3, len(subsets))
	}
	if err := w.close(); err != nil {
		return err
	}

	// 2. the original draws of those batches
	wj := pyDump(om("version", 3, "db_keys", dbList, "batches", batches), false)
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
		var want []int
		for si := range b.Subsets {
			want = append(want, si)
		}
		ex, err := ooExpand(c, glbs, orig, lib, world.DbKeys, b, &wlw.Batches[bi], wb, "world.bin", nil, want, nil)
		if err != nil {
			return fmt.Errorf("%s: %v", b.Mesh, err)
		}
		if ex.batchKind != "" {
			return fmt.Errorf("%s: %s: %s", b.Mesh, ex.batchKind, ex.batchWhy)
		}
		for _, why := range ex.why {
			return fmt.Errorf("%s: %s: %s", b.Mesh, why.kind, why.text)
		}
		for _, d := range ex.draws {
			d := d.(*omap)
			d.set("db", winterTreeLevel)
			key, _ := d.get("db_key")
			keep[strings.ToLower(key.(string))] = true
		}
		offset := len(bin)
		for _, f := range ex.elems {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
		}
		drawn = append(drawn, om("batch", bi, "mesh", b.Mesh, "category", b.Category, "placements", []any{0}, "vertices", b.Vertices, "elements_offset", offset, "draws", ex.draws))
	}
	dis, err := newDisassembler()
	if err != nil {
		return err
	}
	programs, counts, _, err := buildMaterialPrograms(*game, winterTreeLevel, "", dis, keep)
	if err != nil {
		return err
	}
	if counts[0] != len(keep) || counts[2] != 0 {
		return fmt.Errorf("winter-trees: %d of %d materials, %d programs not translated", counts[0], len(keep), counts[2])
	}
	programFile := "material_programs_" + winterTreeLevel + ".json"

	// 3. the files
	notes := "The snowy firs of MP_007 (bc2export winter-trees): world.json shape, one batch per tree, one placeholder instance (identity); the mesh's own space, y 0 = the ground, the roots reach below. " +
		"`map` of a subset = its colour texture (the stand-in look); the original draws are in objects_orig.json."
	meta := om("version", 3, "notes", notes, "level", m.Name, "textures", lib.listed, "db_keys", dbList, "batches", batches)
	doc := om("format", "bc2-objects-orig-12", "slots", ooSlots, "binary", "objects_orig.bin", "texture_dir", "textures", "orig_textures", lib.listed, "batches", drawn,
		"databases", []any{om("db", winterTreeLevel, "programs", programFile, "materials", counts[0])})
	files := []struct {
		name string
		data []byte
	}{{"world.json", pyDump(meta, false)}, {"objects_orig.json", pyDump(doc, true)}, {"objects_orig.bin", bin}, {programFile, pyDump(programs, false)}}
	for _, f := range files {
		if err := writeFileMk(filepath.Join(folder, f.name), f.data); err != nil {
			return err
		}
	}
	fmt.Printf("[winter-trees] %d trees, %d materials, %d programs, %d textures, %.1fs\n", len(winterTreeMeshes), counts[0], counts[1], len(lib.listed), time.Since(start).Seconds())
	return nil
}

// winterTreeMap is the number in `lib` of a material's colour texture: the first texture of its row, by register, that is named as a colour
// (objNotColour, the rule of the world pack's choosePaths).
func winterTreeMap(orig *origDraws, lib *solTextures, dbKey string) (any, error) {
	ent, ok := orig.c.index[strings.ToLower(dbKey)]
	if !ok {
		return nil, fmt.Errorf("winter-trees: %s is not in the %s shader database", dbKey, winterTreeLevel)
	}
	rows, err := orig.c.standardRows(ent.Material)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if !sightRowEligible(rows[i].flags) {
			continue
		}
		for _, r := range origRegs(&rows[i]) {
			path := rows[i].tex[r].Path
			if objNotColour.MatchString(path[strings.LastIndex(path, "/")+1:]) || !lib.loadable(path) {
				continue
			}
			return lib.use(path)
		}
	}
	return nil, fmt.Errorf("winter-trees: %s has no colour texture", dbKey)
}

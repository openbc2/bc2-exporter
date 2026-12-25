package main

// mcom-model: the Rush M-COM crate (Objects/Objects/MPobjective/Objective_Mesh, LOD0 intact mesh "lod0|Objective") as a small model pack.
// Read from the archives of Arica's own Rush level (MP_006), never from an export tree or a world pack (Arica's world is the Conquest level's
// and has no crate), so it costs seconds and belongs to every user export:
//   geometry   the mesh step's GLB of the crate (LOD0, non-ZOnly primitives of mesh "lod0|Objective")
//   materials  per subset the Lambert-fallback fields (map, ao, tint, colour) of the world pack's rule (objBuild.planSubset), from the crate's
//              rows of the level's DX9 shader database; the textures' DDS as the textures step writes them
// Writes <out>/common/mcom/model.{json,bin} and the DDS files (tex_<n>.dds). Vertex streams per primitive: position, normal (float32 x3),
// uv0 = TEXCOORD_0, uv1 = TEXCOORD_1, uvs = the half2 at vertex byte 36 (the screen shader's TEXCOORD4.zw; the glb names it TEXCOORD_2 on the
// screen primitive), index uint32. The other files of common/mcom (sounds, effects, screen textures) are the audio pack's (audiomcom.go).

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"bc2export/internal/itexture"
	"bc2export/internal/shaderdb"
	"bc2export/internal/shsurvey"
)

func init() { registerPort("mcom-model", gmRunMcomModel) }

const (
	mcomModelLevel = "mp_006"
	mcomModelMesh  = "objects/objects/mpobjective/objective_mesh"
)

// mcomLooks plans the crate's subsets by the world pack's rule.
type mcomLooks struct {
	ob    *objBuild
	entry *omap // the crate's materials.json entry
}

// newMcomLooks builds what worldObjects reads from an export tree (materials.json, objmat.json, the texture library), for the crate only.
func newMcomLooks(c *worldCtx, srcs *[]gmSrc) (*mcomLooks, error) {
	st := c.st
	m, err := loadMap(c.game, c.mapName)
	if err != nil {
		return nil, err
	}
	// 1. the crate's materials.json entry
	dbPath := "Levels/" + m.Level + "/Shaders/Dx9_Single.res"
	data, err := st.read(dbPath)
	if err != nil {
		return nil, err
	}
	*srcs = append(*srcs, gmSrc{dbPath, len(data), gmSha(data)})
	db, err := shaderdb.Parse(data)
	if err != nil {
		return nil, err
	}
	mats, err := compileMaterials(db, map[string]any{})
	if err != nil {
		return nil, err
	}
	byName, folded := map[string]*material{}, map[string]string{}
	for _, mt := range mats {
		byName[mt.Name] = mt
		folded[strings.ToLower(mt.Name)] = mt.Name
	}
	unmatched := []any{}
	mc := &ctxT{st: st, m: m, root: c.tmp}
	// one placement without a shader set reference: the stations use the mesh's default set
	res, err := mc.oneMesh(mcomModelMesh, []*prow{{mesh: mcomModelMesh}}, db, byName, folded, map[string][16]byte{}, stats{}, newCounter(), map[string]bool{}, &unmatched)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(map[string]any{"meshes": map[string]any{mcomModelMesh: res.json}})
	if err != nil {
		return nil, err
	}
	doc, err := ojParse(b)
	if err != nil {
		return nil, err
	}
	meshes := ojMap(ojGet(doc, "meshes"))
	objFixTextureOrder(meshes, newOmap())
	entry := ojMap(ojGet(meshes, mcomModelMesh))

	// 2. the shader programs of its rows: the fallback hints
	keys := map[string]string{}
	paths := map[string]bool{}
	for _, s := range ojMap(ojGet(entry, "subsets")).vals {
		if key := ojStr(ojGet(s, "db_key")); key != "" {
			keys[key] = shsurvey.Casefold(ojStr(ojGet(s, "shader")))
		}
		for _, v := range ojMap(ojGet(s, "textures")).vals {
			paths[ojStr(v)] = true
		}
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s has no material of %s", dbPath, mcomModelMesh)
	}
	dump := filepath.Join(c.tmp, "t2dump")
	args := []string{"--game", c.game, "--map", c.mapName, "--out", dump}
	for key := range keys {
		args = append(args, "--material", key)
	}
	if err := runShaderDump(args); err != nil {
		return nil, err
	}
	survey := shsurvey.NewSurvey(shsurvey.NewDump(os.DirFS(dump)))
	t2, err := t2Build(survey, keys, map[string]bool{}, newT2Averages(st))
	if err != nil {
		return nil, err
	}
	if err := t2Validate(survey, t2, 12, ""); err != nil {
		return nil, err
	}
	for _, m := range ojMap(ojGet(t2.doc, "materials")).vals {
		for _, v := range ojMap(ojGet(m, "textures")).vals {
			paths[ojStr(v)] = true
		}
	}

	// 3. the texture library: the textures those rows name
	lib := &texLib{rows: map[string]texRow{}, export: filepath.Join(c.tmp, "dds"), out: filepath.Join(c.tmp, "textures"), used: map[string]int{}}
	if err := os.MkdirAll(lib.out, 0o755); err != nil {
		return nil, err
	}
	for path := range paths {
		data, err := st.read(path + ".res")
		if err != nil {
			return nil, err
		}
		info, err := itexture.ReadHeader(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", path, err)
		}
		dds := itexture.ToDDS(data, info)
		if len(dds) != itexture.ExpectedDDSSize(info) {
			return nil, fmt.Errorf("%s: DDS size %d, expected %d", path, len(dds), itexture.ExpectedDDSSize(info))
		}
		rel := treeRel(path) + ".dds"
		if err := writeFileMk(filepath.Join(lib.export, filepath.FromSlash(rel)), dds); err != nil {
			return nil, err
		}
		lib.rows[strings.ToLower(path)] = texRow{rel, itexture.Formats[info.Format].Kind}
	}
	obj, err := newObjMaterials(t2Escape(pyDump(t2.doc, false)), lib)
	if err != nil {
		return nil, err
	}
	return &mcomLooks{ob: &objBuild{lib: lib, obj: obj}, entry: entry}, nil
}

// plan is the world pack's plan of one subset (nil: no map, no ao, no colour).
func (l *mcomLooks) plan(subset string, slot any) (p *plan, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: %v", subset, r)
		}
	}()
	si := objLookupSubset(l.entry, subset, slot)
	if si == nil {
		return nil, fmt.Errorf("%s has no material entry for subset %s", mcomModelMesh, subset)
	}
	return l.ob.planSubset(si, "objects"), nil
}

func gmRunMcomModel(args []string) error {
	fs := flag.NewFlagSet("mcom-model", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	out := fs.String("out", "", "data root (receives common/mcom/)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("mcom-model: need --out <data root>")
	}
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
	c := &worldCtx{game: *game, mapName: mcomModelLevel, root: tmp, st: st, tmp: tmp}
	glbBytes, err := c.glbMeshFile(mcomModelMesh)
	if err != nil {
		return err
	}
	srcs := []gmSrc{{"meshes/" + mcomModelMesh + ".glb", len(glbBytes), gmSha(glbBytes)}}
	looks, err := newMcomLooks(c, &srcs)
	if err != nil {
		return err
	}
	g, err := gmReadGlb(glbBytes)
	if err != nil {
		return err
	}
	var bin []byte
	f32 := func(v []float32) int { o := len(bin); bin = append(bin, gmF32Bytes(v)...); return o }
	texNames := map[int]string{}
	var outs []gmOut
	texFile := func(v any) (any, error) {
		i, ok := v.(int)
		if !ok {
			return nil, nil
		}
		if n, ok := texNames[i]; ok {
			return n, nil
		}
		row := looks.ob.lib.listed[i]
		path := ojStr(ojGet(row, "path"))
		d, err := os.ReadFile(filepath.Join(looks.ob.lib.out, ojStr(ojGet(row, "file"))))
		if err != nil {
			return nil, err
		}
		srcs = append(srcs, gmSrc{path + ".dds", len(d), gmSha(d)})
		n := "tex_" + path[strings.LastIndex(path, "/")+1:] + ".dds"
		texNames[i] = n
		outs = append(outs, gmOut{"mcom/" + n, d})
		return n, nil
	}
	var subsets []any
	for _, m := range g.doc.Meshes {
		for pi := range m.Primitives {
			p := &m.Primitives[pi]
			lod, ok := gmExtraNum(p.Extras, "lod")
			if !ok || lod != 0 || gmExtraBool(p.Extras, "zonly") {
				continue
			}
			if pn, _ := p.Extras["part_name"].(string); pn != "lod0|Objective" {
				continue
			}
			name, _ := p.Extras["subset"].(string)
			shader, _ := p.Extras["shader"].(string)
			pos, err := g.floats(p.Attributes["POSITION"])
			if err != nil {
				return err
			}
			nv := len(pos) / 3
			nor, err := g.floats(p.Attributes["NORMAL"])
			if err != nil {
				return err
			}
			stream := func(k string) ([]float32, error) {
				i, ok := p.Attributes[k]
				if !ok {
					return make([]float32, nv*2), nil
				}
				return g.floats(i)
			}
			uv0, err := stream("TEXCOORD_0")
			if err != nil {
				return err
			}
			uv1, err := stream("TEXCOORD_1")
			if err != nil {
				return err
			}
			// the stream at vertex byte 36 (attribute_map of the primitive's extras)
			uvsKey := ""
			if am, ok := p.Extras["attribute_map"].(map[string]any); ok {
				for k, v := range am {
					if e, ok := v.(map[string]any); ok {
						if o, ok := e["offset"].(float64); ok && o == 36 {
							uvsKey = k
						}
					}
				}
			}
			uvs := make([]float32, nv*2)
			if uvsKey != "" {
				if uvs, err = stream(uvsKey); err != nil {
					return err
				}
			}
			if len(nor) != nv*3 || len(uv0) != nv*2 || len(uv1) != nv*2 || len(uvs) != nv*2 || p.Indices == nil {
				return fmt.Errorf("%s: attribute counts differ", name)
			}
			ia, err := g.acc(*p.Indices)
			if err != nil {
				return err
			}
			idx := make([]byte, 4*len(ia.u))
			for i, v := range ia.u {
				if int(v) >= nv {
					return fmt.Errorf("%s: index out of range", name)
				}
				binary.LittleEndian.PutUint32(idx[4*i:], v)
			}
			o := gmO("name", name, "shader", shader, "vertices", nv, "position", f32(pos), "normal", f32(nor), "uv0", f32(uv0), "uv1", f32(uv1), "uvs", f32(uvs))
			io := len(bin)
			bin = append(bin, idx...)
			o.set("index", io)
			o.set("indices", len(ia.u))
			pl, err := looks.plan(name, p.Extras["subset_index"])
			if err != nil {
				return err
			}
			if pl == nil {
				pl = &plan{}
			}
			mapFile, err := texFile(pl.mapTex)
			if err != nil {
				return err
			}
			aoFile, err := texFile(pl.aoTex)
			if err != nil {
				return err
			}
			o.set("map", mapFile)
			o.set("ao", aoFile)
			o.set("tint", pl.tint)
			o.set("colour", pl.colour)
			subsets = append(subsets, o)
		}
	}
	if len(subsets) == 0 {
		return fmt.Errorf("objective_mesh: no LOD0 primitive of lod0|Objective")
	}
	js := gmO("version", 1, "mesh", mcomModelMesh, "part", "lod0|Objective",
		"note", "LOD0 intact crate; per subset the Lambert-fallback fields of the world pack's rule (map = colour texture on uv0, ao on uv1, tint), read from the MP_006 archives; uvs = vertex byte 36 (screen uv)",
		"subsets", subsets, "source", gmSrcJSON(srcs))
	outs = append([]gmOut{{"mcom/model.json", gmJSON(js)}, {"mcom/model.bin", bin}}, outs...)
	return gmWriteAll(gmArgs{out: *out}, "mcom-model", outs)
}

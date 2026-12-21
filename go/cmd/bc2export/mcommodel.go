package main

// mcom-model: the Rush M-COM crate (Objects/Objects/MPobjective/Objective_Mesh, LOD0 intact mesh "lod0|Objective") as a small model pack for worlds
// whose export has no crate at the station positions (MP_007 White Pass: its Rush stations live in the MP_007GR sub-level, the world is the
// Conquest level's). Reads the export tree and the world pack of a map that has the crate (default mp_004):
//   <fe>/meshes/Objects/Objects/MPobjective/objective_mesh.glb   geometry (LOD0, non-ZOnly primitives of mesh "lod0|Objective")
//   <world>/world.json + textures/                               per subset the world's Lambert-fallback fields (map, ao, tint, colour) and their DDS
// Writes <out>/common/mcom/model.{json,bin} and the DDS files (tex_<n>.dds). Vertex streams per primitive: position, normal (float32 x3),
// uv0 = TEXCOORD_0, uv1 = TEXCOORD_1, uvs = the half2 at vertex byte 36 (the screen shader's TEXCOORD4.zw; the glb names it TEXCOORD_2 on the
// screen primitive), index uint32. Presentation only (client/render/mcom-model.js).

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

func init() { registerPort("mcom-model", gmRunMcomModel) }

func gmRunMcomModel(args []string) error {
	a, err := gmParse("mcom-model", args)
	if err != nil {
		return err
	}
	var srcs []gmSrc
	glbBytes, err := gmReadSrc(a.fe, "meshes/Objects/Objects/MPobjective/objective_mesh.glb", &srcs)
	if err != nil {
		return err
	}
	wjBytes, err := gmReadSrc(a.world, "world.json", &srcs)
	if err != nil {
		return err
	}
	var wj struct {
		Textures []struct {
			File string `json:"file"`
			Path string `json:"path"`
		} `json:"textures"`
		Batches []struct {
			Mesh    string           `json:"mesh"`
			Subsets []map[string]any `json:"subsets"`
		} `json:"batches"`
	}
	if err := json.Unmarshal(wjBytes, &wj); err != nil {
		return fmt.Errorf("world.json: %v", err)
	}
	var wsub []map[string]any
	for _, b := range wj.Batches {
		if strings.EqualFold(b.Mesh, "objects/objects/mpobjective/objective_mesh") {
			wsub = b.Subsets
			break
		}
	}
	if wsub == nil {
		return fmt.Errorf("world.json has no objective_mesh batch (use the world of a map with the crate: mp_004)")
	}
	g, err := gmReadGlb(glbBytes)
	if err != nil {
		return err
	}
	var bin []byte
	f32 := func(v []float32) int { o := len(bin); bin = append(bin, gmF32Bytes(v)...); return o }
	texIndex := map[int]string{}
	var outs []gmOut
	texFile := func(v any) (any, error) {
		f, ok := v.(float64)
		if !ok {
			return nil, nil
		}
		i := int(f)
		if i < 0 || i >= len(wj.Textures) {
			return nil, fmt.Errorf("texture %d out of range", i)
		}
		if n, ok := texIndex[i]; ok {
			return n, nil
		}
		d, err := gmReadSrc(a.world, "textures/"+wj.Textures[i].File, &srcs)
		if err != nil {
			return nil, err
		}
		n := "tex_" + strings.TrimSuffix(filepath.Base(wj.Textures[i].Path), filepath.Ext(wj.Textures[i].Path)) + ".dds"
		texIndex[i] = n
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
			// the world's subset of the same name: its fallback fields
			short := strings.TrimPrefix(name, "lod0|")
			var ws map[string]any
			for _, s := range wsub {
				if s["name"] == short {
					ws = s
				}
			}
			if ws == nil {
				return fmt.Errorf("world.json objective_mesh has no subset %s", short)
			}
			for _, k := range []string{"map", "ao"} {
				n, err := texFile(ws[k])
				if err != nil {
					return err
				}
				o.set(k, n)
			}
			for _, k := range []string{"tint", "colour"} {
				if v, ok := ws[k].([]any); ok {
					o.set(k, v)
				} else {
					o.set(k, nil)
				}
			}
			subsets = append(subsets, o)
		}
	}
	if len(subsets) == 0 {
		return fmt.Errorf("objective_mesh.glb: no LOD0 primitive of lod0|Objective")
	}
	js := gmO("version", 1, "mesh", "objects/objects/mpobjective/objective_mesh", "part", "lod0|Objective",
		"note", "LOD0 intact crate; per subset the world pack's Lambert-fallback fields (map = colour texture on uv0, ao on uv1, tint) of the source map; uvs = vertex byte 36 (screen uv)",
		"subsets", subsets, "source", gmSrcJSON(srcs))
	outs = append([]gmOut{{"mcom/model.json", gmJSON(js)}, {"mcom/model.bin", bin}}, outs...)
	return gmWriteAll(a, "mcom-model", outs)
}

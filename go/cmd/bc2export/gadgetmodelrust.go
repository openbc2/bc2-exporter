package main

// The placed gadget models of the Rust port (OpenBC2 docs/PLAN-gadgets.md task 0F, E3; format note docs/formats-gadgets.md section 5):
//   <out>/common/gadgets/gadgets.bin          the meshes of the gadget entities (ammo box, medkit, C4 brick, AT mine, motion sensor, mortar shell,
//                                             tracer dart), one container like common/projectiles/meshes.bin (header + blob, offsets in the header)
//   <out>/common/gadgets/gadget-models.json   per gadget: mesh key, bounds, restLift, parts (shader, index range, textures) and the texture files
//   <out>/common/gadgets/textures/*.dds       the textures the shaders of the parts sample (DDS decode of the game ITexture, byte copies)
// Run: bc2export audio --only gadgetmodelrust --out <data root>.
// Nothing is chosen by file name except the nine gadget main partitions of gadgetrust.go: the mesh is the Mesh ref of the projectile entity
// (Shot.ProjectileData), the textures are the sampler slots of the surface shader of each mesh part in the cooked shader db (the same read as
// the decals of fxrust.go buildDecals). The mesh is the GLB of the mesh step (a.meshGLB), LOD0, ZOnly primitives dropped, as projMeshBin.
// Unlike meshes.bin a model may have several primitives (parts): they are concatenated into one vertex / index run, the parts name index ranges.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"sort"
	"strings"

	"bc2export/internal/shaderdb"
)

func init() {
	registerAudioPack(audioPack{name: "gadgetmodelrust", dir: "common/gadgets", build: buildGadgetModelRust})
}

// gmrPart is one LOD0, non-ZOnly primitive of the mesh.
type gmrPart struct {
	subset, shader      string
	triangles           int
	indexStart, indexNo int
	vertexStart         int
	vertices            int
}

// gmrMesh is the merged mesh of one gadget.
type gmrMesh struct {
	id, stem, guid string
	pos, nrm       []float32
	uv0, uv1       []float32
	idx            []uint16
	parts          []gmrPart
	glbBytes       int
	glbSha         string
}

// gmrAttr reads the vertex attribute `name` of a primitive as float32 with `comps` components per vertex. A missing required attribute
// is an error (no default accessor), and so is an accessor that is not float32 or has another shape. An optional one returns nil.
func gmrAttr(g *gmGlb, attrs map[string]int, stem, name string, comps int, required bool) ([]float32, error) {
	ai, ok := attrs[name]
	if !ok {
		if required {
			return nil, fmt.Errorf("mesh %s: primitive has no %s", stem, name)
		}
		return nil, nil
	}
	a, err := g.acc(ai)
	if err != nil {
		return nil, fmt.Errorf("mesh %s: %s: %v", stem, name, err)
	}
	if a.ct != 5126 || a.comps != comps {
		return nil, fmt.Errorf("mesh %s: %s: accessor %d is not float32 x %d", stem, name, ai, comps)
	}
	return a.f, nil
}

// gmrReadMesh reads every LOD0 non-ZOnly primitive of the GLB of stem (meshGLB panics on a bad mesh: turned into an error).
func gmrReadMesh(a *audioCtx, id, stem, guid string) (m *gmrMesh, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mesh %s: %v", stem, r)
		}
	}()
	glb := a.meshGLB(stem)
	g, err := gmReadGlb(glb)
	if err != nil {
		return nil, err
	}
	// the asset block of the glb names the game asset (checked: the glb is the mesh asked for)
	jl := int(binary.LittleEndian.Uint32(glb[12:]))
	var head struct {
		Asset struct {
			Extras map[string]any `json:"extras"`
		} `json:"asset"`
	}
	if err := json.Unmarshal(glb[20:20+jl], &head); err != nil {
		return nil, err
	}
	if gp, _ := head.Asset.Extras["game_path"].(string); !strings.EqualFold(gp, stem) {
		return nil, fmt.Errorf("mesh %s: the glb is the asset %s", stem, gp)
	}
	m = &gmrMesh{id: id, stem: stem, guid: guid, glbBytes: len(glb), glbSha: sha256Hex(glb)}
	haveUV1 := -1
	for mi := range g.doc.Meshes {
		for pi := range g.doc.Meshes[mi].Primitives {
			p := &g.doc.Meshes[mi].Primitives[pi]
			lod, ok := gmExtraNum(p.Extras, "lod")
			if !ok || lod != 0 || gmExtraBool(p.Extras, "zonly") {
				continue
			}
			pos, err := gmrAttr(g, p.Attributes, stem, "POSITION", 3, true)
			if err != nil {
				return nil, err
			}
			nrm, err := gmrAttr(g, p.Attributes, stem, "NORMAL", 3, true)
			if err != nil {
				return nil, err
			}
			uv0, err := gmrAttr(g, p.Attributes, stem, "TEXCOORD_0", 2, true)
			if err != nil {
				return nil, err
			}
			nv := len(pos) / 3
			if len(nrm) != nv*3 || len(uv0) != nv*2 || p.Indices == nil {
				return nil, fmt.Errorf("mesh %s: inconsistent attribute counts", stem)
			}
			uv1, err := gmrAttr(g, p.Attributes, stem, "TEXCOORD_1", 2, false)
			if err != nil {
				return nil, err
			}
			if uv1 != nil {
				if len(uv1) != nv*2 {
					return nil, fmt.Errorf("mesh %s: TEXCOORD_1 count", stem)
				}
			}
			if haveUV1 == -1 {
				haveUV1 = 0
				if uv1 != nil {
					haveUV1 = 1
				}
			} else if (haveUV1 == 1) != (uv1 != nil) {
				return nil, fmt.Errorf("mesh %s: TEXCOORD_1 on some parts only", stem)
			}
			ia, err := g.acc(*p.Indices)
			if err != nil {
				return nil, err
			}
			if ia.ct != 5123 || len(ia.u)%3 != 0 {
				return nil, fmt.Errorf("mesh %s: uint16 triangle indices expected", stem)
			}
			base := len(m.pos) / 3
			for _, v := range ia.u {
				if int(v) >= nv {
					return nil, fmt.Errorf("mesh %s: index out of range", stem)
				}
				if base+int(v) > 65535 {
					return nil, fmt.Errorf("mesh %s: more than 65536 vertices", stem)
				}
			}
			part := gmrPart{triangles: len(ia.u) / 3, indexStart: len(m.idx), indexNo: len(ia.u), vertexStart: base, vertices: nv}
			part.subset, _ = p.Extras["subset"].(string)
			part.shader, _ = p.Extras["shader"].(string)
			for _, v := range ia.u {
				m.idx = append(m.idx, uint16(base+int(v)))
			}
			m.pos = append(m.pos, pos...)
			m.nrm = append(m.nrm, nrm...)
			m.uv0 = append(m.uv0, uv0...)
			m.uv1 = append(m.uv1, uv1...)
			m.parts = append(m.parts, part)
		}
	}
	if len(m.parts) == 0 {
		return nil, fmt.Errorf("mesh %s: no LOD0 non-ZOnly primitive", stem)
	}
	return m, nil
}

func gmrRange(f []float32, stride int) []any {
	lo := make([]float64, stride)
	hi := make([]float64, stride)
	for c := range lo {
		lo[c], hi[c] = math.Inf(1), math.Inf(-1)
	}
	for i := 0; i+stride <= len(f); i += stride {
		for c := 0; c < stride; c++ {
			v := float64(f[i+c])
			lo[c], hi[c] = math.Min(lo[c], v), math.Max(hi[c], v)
		}
	}
	out := make([]any, 0, 2*stride)
	for _, v := range lo {
		out = append(out, r6(v))
	}
	for _, v := range hi {
		out = append(out, r6(v))
	}
	return out
}

func gmrAppendF32(b []byte, f []float32) []byte {
	for _, v := range f {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

// gmrBin is gadgets.bin: "BC2PMSH1" (the magic of meshes.bin: same container), u32 LE header length H, JSON header padded to H, blob.
func gmrBin(meshes []*gmrMesh) ([]byte, *omap) {
	var blob []byte
	list := om()
	table := om()
	for _, m := range meshes {
		nv, ni := len(m.pos)/3, len(m.idx)
		bounds := gmrRange(m.pos, 3)
		posOff := len(blob)
		blob = gmrAppendF32(blob, m.pos)
		nrmOff := len(blob)
		blob = gmrAppendF32(blob, m.nrm)
		uvOff := len(blob)
		blob = gmrAppendF32(blob, m.uv0)
		var uv1Off, uv1B any
		if len(m.uv1) > 0 {
			uv1Off = len(blob)
			blob = gmrAppendF32(blob, m.uv1)
			uv1B = gmrRange(m.uv1, 2)
		}
		idxOff := len(blob)
		for _, v := range m.idx {
			blob = binary.LittleEndian.AppendUint16(blob, v)
		}
		blob = pad4(blob)
		parts := []any{}
		for _, p := range m.parts {
			parts = append(parts, om("subset", p.subset, "shader", p.shader, "indexStart", p.indexStart, "indexCount", p.indexNo, "triangles", p.triangles,
				"vertexStart", p.vertexStart, "vertexCount", p.vertices))
		}
		list.set(m.id, om("partition", m.stem, "assetGuid", m.guid, "source", "meshes/"+m.stem+".glb", "vertices", nv, "indices", ni, "triangles", ni/3,
			"positionOffset", posOff, "normalOffset", nrmOff, "uvOffset", uvOff, "uv1Offset", uv1Off, "indexOffset", idxOff,
			"bounds", bounds, "uvBounds", gmrRange(m.uv0, 2), "uv1Bounds", uv1B, "parts", parts))
		table.set(m.id, bounds)
	}
	header := om("version", 1,
		"coordinates", "metres, Y up, game frame as exported (no recentring, no axis swap); LOD0 only, the ZOnly primitives are dropped; origin = the model origin of the game asset (the C4 brick is not centred)",
		"layout", "per mesh: float32 positions (3 per vertex), float32 normals (3 per vertex, unit), float32 uv0 (2 per vertex), float32 uv1 (2 per vertex, only when uv1Offset is not null), uint16 indices (triangle list, all parts in one run: parts[i] = indexStart / indexCount into it, vertices of a part from vertexStart), little endian; every offset is a byte offset into the blob that follows the header; the blob of a mesh ends 4-byte aligned. Same container as common/projectiles/meshes.bin",
		"uv", "uv0 (TEXCOORD_0) and uv1 exactly as exported (glTF top-left origin, v down), NOT flipped",
		"meshes", list)
	h := pyDump(header, false)
	for len(h)%4 != 0 {
		h = append(h, ' ')
	}
	out := []byte("BC2PMSH1")
	out = binary.LittleEndian.AppendUint32(out, uint32(len(h)))
	out = append(out, h...)
	return append(out, blob...), table
}

// gmrShaders is the cooked shader db of the run's level: lower-case shader name -> material (slot -> texture path).
func gmrShaders(a *audioCtx) (map[string]*material, error) {
	p := fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", a.sc.m.Level)
	rec := a.sc.store.index[fxLower(p)]
	if rec == nil {
		return nil, fmt.Errorf("shader db %s: missing", p)
	}
	data, err := rec.read()
	if err != nil {
		return nil, err
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		return nil, err
	}
	mats, err := compileMaterials(db, map[string]any{})
	if err != nil {
		return nil, err
	}
	out := map[string]*material{}
	for _, m := range mats {
		out[fxLower(m.Name)] = m
	}
	return out, nil
}

func buildGadgetModelRust(a *audioCtx) ([]audioFile, error) {
	d := newB3Dbx(a)
	px := newProjDbx(d)
	shaders, err := gmrShaders(a)
	if err != nil {
		return nil, err
	}
	var meshes []*gmrMesh
	var noModel []any
	for _, row := range gadgetRows {
		g, err := gadgetLoad(a, px, row)
		if err != nil {
			return nil, err
		}
		ref := ""
		if g.proj != nil {
			ref = fxRefOf(g.proj.f.get("Mesh"))
		}
		if ref == "" {
			noModel = append(noModel, row.id)
			continue
		}
		stem := projCanon(a, b3Dir(ref))
		guid := ref[strings.LastIndex(ref, "/")+1:]
		m, err := gmrReadMesh(a, row.id, stem, guid)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", row.id, err)
		}
		meshes = append(meshes, m)
	}
	bin, _ := gmrBin(meshes)

	// textures: the sampler slots of the shader of every part
	texFiles := map[string][]byte{} // lower path -> dds
	texName := map[string]string{}  // lower path -> file name
	texPath := map[string]string{}  // lower path -> canonical path
	var texOrder []string
	var files []audioFile
	models := om()
	var texMissing []any
	for _, m := range meshes {
		bounds := gmrRange(m.pos, 3)
		parts := []any{}
		for _, p := range m.parts {
			tex := []any{}
			var shaderFound any = false
			if mt := shaders[fxLower(m.stem+"/"+p.shader)]; mt != nil {
				shaderFound = true
				for _, slot := range mt.TexOrder {
					tp := mt.Textures[slot]
					k := fxLower(tp)
					if _, done := texFiles[k]; !done {
						dds, err := a.texDDS(tp)
						if err != nil {
							texFiles[k] = nil
							texMissing = append(texMissing, om("texture", tp, "reason", err.Error()))
						} else {
							texFiles[k] = dds
							texName[k] = path.Base(tp) + ".dds"
							texPath[k] = tp
							texOrder = append(texOrder, k)
						}
					}
					if texFiles[k] == nil {
						tex = append(tex, om("slot", slot, "texture", tp, "file", nil))
						continue
					}
					tex = append(tex, om("slot", slot, "texture", tp, "file", "textures/"+texName[k]))
				}
			}
			parts = append(parts, om("subset", p.subset, "shader", p.shader, "shaderInDb", shaderFound, "textures", tex))
		}
		restLift := 0.0
		if len(bounds) >= 3 {
			restLift = r6(-(bounds[1].(float64)))
		}
		models.set(m.id, om("mesh", m.id, "partition", m.stem, "vertices", len(m.pos)/3, "triangles", len(m.idx)/3, "partCount", len(m.parts),
			"bounds", bounds, "restLift", restLift, "hasUv1", len(m.uv1) > 0, "parts", parts))
	}
	// texture name clashes (two paths with one base name) would overwrite each other: refuse
	// (Windows file names are case-insensitive: compare the lower-cased names)
	seen := map[string]string{}
	for _, k := range texOrder {
		low := fxLower(texName[k])
		if o, dup := seen[low]; dup {
			return nil, fmt.Errorf("texture file name %s from %s and %s", texName[k], o, texPath[k])
		}
		seen[low] = texPath[k]
	}
	sort.Strings(texOrder)
	texRows := []any{}
	for _, k := range texOrder {
		files = append(files, audioFile{"common/gadgets/textures/" + texName[k], texFiles[k]})
		texRows = append(texRows, om("file", "textures/"+texName[k], "texture", texPath[k], "bytes", len(texFiles[k]), "sha256", sha256Hex(texFiles[k])))
	}
	notes := "One entry per gadget whose projectile entity names a Mesh (ammobox, medkit, c4, at_mine, motionsensor, mortarstrike (the shell is the RPG-7 rocket mesh), tracerdartgun); defibrillator and powertool are bullets without a mesh (noModel). " +
		"mesh = key into gadgets.bin (its header holds the offsets, the vertex layout and the parts' index ranges); partition = the mesh asset; bounds = [minx, miny, minz, maxx, maxy, maxz] m, game frame, Y up, origin = the asset origin (not recentred: the C4 brick is off centre); " +
		"restLift = -bounds.miny (add it to the rest position so the lowest vertex touches the ground; negative for the C4 brick whose lowest vertex is above the origin). " +
		"parts = the LOD0 primitives (subset = the mesh subset name, shader = the surface shader, textures = the sampler slots of that shader in the cooked shader db of the run's level, file = under textures/ next to this file, null when the texture could not be read; shaderInDb false = the shader name is not in the db). " +
		"The colour of a surface comes from the shader program (not decoded here): the slot names (sampler_Texture, ...) are the shader's. textures = the distinct files."
	doc := om("version", 1, "notes", notes, "noModel", noModel, "models", models, "textures", texRows, "unreadableTextures", texMissing)
	js := append(pyDump(doc, true), '\n')
	files = append(files, audioFile{"common/gadgets/gadgets.bin", bin}, audioFile{"common/gadgets/gadget-models.json", js})
	var prov strings.Builder
	prov.WriteString(bt(fmt.Sprintf(`# data/common/gadgets provenance (placed gadget models, gadgetmodelrust)

Generated by §bc2export audio --only gadgetmodelrust§ (bc2-exporter, gadgetmodelrust.go; deterministic, no timestamps). Derived data; read from the game archives (the MeshData of the projectile meshes through the mesh step, dbx Objects/Weapons/Handheld/<gadget>/*, Levels/%s/Shaders/Dx9_Single.res for the sampler slots, textures/** for the DDS decode).
Why: the placed models of the infantry gadgets for the Rust port (docs/PLAN-gadgets.md task 0F, E3). Entity data is in gadgets.json (task 0E).
Format: docs/formats-gadgets.md of OpenBC2, section 5.

| file | bytes | sha256 | source |
|---|---|---|---|
| gadgets.bin | %d | %s | meshes: `, a.sc.m.Level, len(bin), sha256Hex(bin))))
	for i, m := range meshes {
		if i > 0 {
			prov.WriteString(", ")
		}
		prov.WriteString(fmt.Sprintf("%s (glb %d bytes, sha256 %s)", m.stem, m.glbBytes, m.glbSha))
	}
	prov.WriteString(fmt.Sprintf("\n| gadget-models.json | %d | %s | the mesh parts above + the shader db |\n", len(js), sha256Hex(js)))
	for _, k := range texOrder {
		prov.WriteString(fmt.Sprintf("| textures/%s | %d | %s | textures/%s.dds |\n", texName[k], len(texFiles[k]), sha256Hex(texFiles[k]), texPath[k]))
	}
	files = append(files, audioFile{"common/gadgets/PROVENANCE-gadgetmodelrust.md", []byte(prov.String())})
	tris, parts := 0, 0
	for _, m := range meshes {
		tris += len(m.idx) / 3
		parts += len(m.parts)
	}
	fmt.Printf("[gadgetmodels] meshes %d parts %d triangles %d textures %d unreadable %d bin %d bytes\n", len(meshes), parts, tris, len(texOrder), len(texMissing), len(bin))
	for _, m := range meshes {
		fmt.Printf("[gadgetmodels] %s: vertices %d triangles %d parts %d uv1 %v\n", m.id, len(m.pos)/3, len(m.idx)/3, len(m.parts), len(m.uv1) > 0)
	}
	return files, nil
}

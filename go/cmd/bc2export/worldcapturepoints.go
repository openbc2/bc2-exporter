package main

// objects-orig, part 2: the objects a Conquest capture point spawns (not level placements, so not in world.json): the flag pole with its
// sandbag ring and the three flag cloths (neutral / US / RU), as original DX9 draws for the Rust port (OpenBC2 bc2-data soldiers.rs
// `capture_points`, render flags.rs). Written into objects_orig.json `capture_points` and appended to objects_orig.bin.
//
// Data [C]: every GameSharedResources.CapturePointEntityData of the level dbx (dbx/levels/<level>.dbx.json) with a non-null `CapturePoint`
// (Arica A / B / C; the two bases have null): `CapturePoint` names the pole blueprint's Object (StaticModelEntityData MP_Flagpole, field
// `Mesh`), `FlagTemplates` the three cloth blueprints in the order neutral / US / RU (each Object a StaticModelEntityData with `Mesh`).
// Placement: the Object's own Transform composed with the capture point's Transform (row-vector, as the collision pack's capture point
// objects, collpack_capture.go cpCapturePointObjects); written row-major as the dbx rows right / up / forward / translation.
// Per mesh: lod0 primitives (ZOnly dropped) back to back; per primitive its raw vertex records expanded by the DX9 declaration of the row
// offsetRow picks for <mesh stem>/<shader> (the record offsets it may read: UV sets, `_PART_ID`, bone indices / weights), the primitive's
// own indices (u32, rebased onto the mesh's vertex range), the GLB `bone_palette` (vertex bone index -> skeleton bone) of skinned meshes.

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strings"
)

// cpoStem: the mesh stem of a dbx Mesh ref (".../<name>_mesh/<guid>").
func cpoStem(ref string) (string, bool) {
	m := cpAssetGuidRe.FindStringIndex(ref)
	if m == nil {
		return "", false
	}
	return ref[:m[0]], true
}

// cpoObject: the Object of the blueprint a ref names (".../<blueprint>/<object guid>"), checked to be that blueprint's Object.
func cpoObject(src *cpSources, ref string) (*cpNode, string, error) {
	m := cpAssetGuidRe.FindStringIndex(ref)
	if m == nil {
		return nil, "", fmt.Errorf("ref without guid: %s", ref)
	}
	bpPath, objGuid := ref[:m[0]], strings.ToLower(ref[m[0]+1:])
	data, ok := src.find("dbx/" + bpPath + ".dbx.json")
	if !ok {
		return nil, "", fmt.Errorf("blueprint dbx missing: %s", bpPath)
	}
	idx := cpIndexPartition(data)
	objRef, st := idx.primary.ref("Object")
	if st != 2 || strings.ToLower(objRef) != objGuid {
		return nil, "", fmt.Errorf("%s is not the Object of blueprint %s", objGuid, bpPath)
	}
	obj := idx.byGuid[objGuid]
	if obj == nil {
		return nil, "", fmt.Errorf("Object %s not in its partition", objGuid)
	}
	return obj, bpPath, nil
}

// cpoMeshOf: the mesh stem of a StaticModelEntityData's `Mesh` ref.
func cpoMeshOf(obj *cpNode, what string) (string, error) {
	ref, st := obj.ref("Mesh")
	if st != 2 {
		return "", fmt.Errorf("%s: no Mesh", what)
	}
	stem, ok := cpoStem(ref)
	if !ok {
		return "", fmt.Errorf("%s: Mesh ref without guid: %s", what, ref)
	}
	return stem, nil
}

// cpoIndices: the u32 values of a GLB index accessor (u16 or u32).
func cpoIndices(g *maGlb, index int) ([]uint32, error) {
	if index < 0 || index >= len(g.doc.Accessors) {
		return nil, fmt.Errorf("index accessor %d", index)
	}
	a := g.doc.Accessors[index]
	size := map[int]int{5123: 2, 5125: 4}[a.ComponentType]
	if size == 0 || a.Type != "SCALAR" {
		return nil, fmt.Errorf("index accessor %d: component type %d %s", index, a.ComponentType, a.Type)
	}
	view := g.doc.BufferViews[a.BufferView]
	start := view.ByteOffset + a.ByteOffset
	if start+a.Count*size > len(g.bin) {
		return nil, fmt.Errorf("index accessor %d past the buffer", index)
	}
	out := make([]uint32, a.Count)
	for i := range out {
		if size == 2 {
			out[i] = uint32(binary.LittleEndian.Uint16(g.bin[start+i*2:]))
		} else {
			out[i] = binary.LittleEndian.Uint32(g.bin[start+i*4:])
		}
	}
	return out, nil
}

// cpoMesh exports one mesh: its elements + indices appended to bin, the JSON row. Every lod0 primitive must resolve a row.
func cpoMesh(c *worldCtx, orig *origDraws, olib *solTextures, stem string, bin *[]byte) (any, int, error) {
	data, err := c.glbMeshFile(stem)
	if err != nil {
		return nil, 0, err
	}
	g, err := maReadGlb(data)
	if err != nil {
		return nil, 0, err
	}
	var elems []float32
	var indices []uint32
	var draws []any
	var palette []int
	nv := 0
	for _, p := range g.lod0Primitives() {
		pos, ok := p.p.Attributes["POSITION"]
		if !ok || p.p.Indices == nil {
			return nil, 0, fmt.Errorf("%s: primitive %s without POSITION / indices", stem, p.p.Extras.Subset)
		}
		count := g.doc.Accessors[pos].Count
		if p.p.Extras.Shader == nil {
			return nil, 0, fmt.Errorf("%s: primitive %s without shader", stem, p.p.Extras.Subset)
		}
		ri := p.p.Extras.RawVertices
		if ri == nil || p.p.Extras.RawStride <= 0 {
			return nil, 0, fmt.Errorf("%s: primitive %s without raw records", stem, p.p.Extras.Subset)
		}
		a := g.doc.Accessors[*ri]
		stride := p.p.Extras.RawStride
		if a.ComponentType != 5121 || a.Count != count*stride {
			return nil, 0, fmt.Errorf("%s: raw_vertices accessor %d is not %d x %d bytes", stem, *ri, count, stride)
		}
		start := g.doc.BufferViews[a.BufferView].ByteOffset + a.ByteOffset
		if start+a.Count > len(g.bin) {
			return nil, 0, fmt.Errorf("%s: raw_vertices past the buffer", stem)
		}
		raw := g.bin[start : start+a.Count]
		// every field of the record (attribute_map offsets, position at 0): the chosen declaration reads only fields the record has
		// (the skinned cloth keeps its bone indices / weights at 8 / 12, between position and normal)
		var offs []int
		for _, at := range p.attrs {
			if at.offset >= 0 {
				offs = append(offs, at.offset)
			}
		}
		sort.Ints(offs)
		key := stem + "/" + *p.p.Extras.Shader
		dbKey, row, decl, why := orig.offsetRow(key, offs)
		if row == nil {
			return nil, 0, fmt.Errorf("%s (offsets %v): %s", key, offs, why)
		}
		el, ok := origElements(raw, stride, decl, solElemSlots)
		if !ok {
			return nil, 0, fmt.Errorf("%s: records do not decode by the declaration", key)
		}
		if err := origTextures(olib, row); err != nil {
			return nil, 0, err
		}
		idx, err := cpoIndices(g, *p.p.Indices)
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %v", key, err)
		}
		first := len(indices)
		for _, v := range idx {
			if int(v) >= count {
				return nil, 0, fmt.Errorf("%s: index %d of %d vertices", key, v, count)
			}
			indices = append(indices, uint32(nv)+v)
		}
		if len(p.p.Extras.BonePalette) > 0 {
			if palette != nil && fmt.Sprint(palette) != fmt.Sprint(p.p.Extras.BonePalette) {
				return nil, 0, fmt.Errorf("%s: primitives with different bone palettes", stem)
			}
			palette = p.p.Extras.BonePalette
		}
		elems = append(elems, el...)
		draws = append(draws, om("first", first, "count", len(idx), "db_key", dbKey, "vs", row.vsDB, "subset", p.p.Extras.Subset))
		nv += count
	}
	if nv == 0 {
		return nil, 0, fmt.Errorf("%s: no lod0 primitives", stem)
	}
	eoff := len(*bin)
	for _, f := range elems {
		*bin = binary.LittleEndian.AppendUint32(*bin, math.Float32bits(f))
	}
	ioff := len(*bin)
	for _, v := range indices {
		*bin = binary.LittleEndian.AppendUint32(*bin, v)
	}
	pal := []any{}
	for _, b := range palette {
		pal = append(pal, b)
	}
	return om("mesh", stem, "vertices", nv, "elements_offset", eoff, "indices", len(indices), "indices_offset", ioff, "bone_palette", pal, "draws", draws), len(draws), nil
}

// worldCapturePointsOrig: objects_orig.json `capture_points` (nil when the map has no level dbx source or no capture point objects).
func worldCapturePointsOrig(c *worldCtx, orig *origDraws, olib *solTextures, bin *[]byte) (out any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("capture points: %v", r)
		}
	}()
	ms, ok := cpMapSources[strings.ToLower(c.mapName)]
	if !ok {
		fmt.Printf("  objects-orig: no level source for %s, no capture point objects\n", c.mapName)
		return nil, nil
	}
	exp, err := c.ensureExport(false)
	if err != nil {
		return nil, err
	}
	src := newCpSources(exp)
	data, ok := src.find("dbx/levels/" + ms.level + ".dbx.json")
	if !ok {
		return nil, fmt.Errorf("level dbx %s missing in %s", ms.level, exp)
	}
	idx := cpIndexPartition(data)
	meshes := []any{}
	meshAt := map[string]int{}
	nDraws := 0
	mesh := func(stem string) (int, error) {
		key := strings.ToLower(stem)
		if i, ok := meshAt[key]; ok {
			return i, nil
		}
		row, n, err := cpoMesh(c, orig, olib, stem, bin)
		if err != nil {
			return 0, err
		}
		meshes = append(meshes, row)
		meshAt[key] = len(meshes) - 1
		nDraws += n
		return len(meshes) - 1, nil
	}
	points := []any{}
	for _, cp := range idx.ordered {
		if cp.attr("type") != "GameSharedResources.CapturePointEntityData" {
			continue
		}
		ref, st := cp.ref("CapturePoint")
		if st != 2 {
			continue
		}
		name, _ := cp.text("Name")
		obj, bpPath, err := cpoObject(src, ref)
		if err != nil {
			return nil, fmt.Errorf("capture point %s: %v", name, err)
		}
		poleStem, err := cpoMeshOf(obj, bpPath)
		if err != nil {
			return nil, err
		}
		pole, err := mesh(poleStem)
		if err != nil {
			return nil, err
		}
		matrix := cpCompose(cpTransform16(obj, bpPath), cpTransform16(cp, "capture point "+name))
		flags := []any{}
		items, _ := cp.items("FlagTemplates")
		for _, it := range items {
			fref := it.attr("ref")
			fobj, fpath, err := cpoObject(src, fref)
			if err != nil {
				return nil, fmt.Errorf("capture point %s flag template: %v", name, err)
			}
			stem, err := cpoMeshOf(fobj, fpath)
			if err != nil {
				return nil, err
			}
			fi, err := mesh(stem)
			if err != nil {
				return nil, err
			}
			flags = append(flags, om("blueprint", fpath, "mesh", fi))
		}
		mat := []any{}
		for _, v := range matrix {
			mat = append(mat, v)
		}
		points = append(points, om("name", name, "blueprint", bpPath, "matrix", mat, "pole", pole, "flags", flags))
	}
	if len(points) == 0 {
		return nil, nil
	}
	fmt.Printf("objects-orig: capture points %d, meshes %d, draws %d\n", len(points), len(meshes), nDraws)
	return om("level", ms.level, "matrix_layout", "row-major 4x4, row-vector (p' = p * M): rows right / up / forward / translation",
		"slots", solElemSlots, "points", points, "meshes", meshes), nil
}

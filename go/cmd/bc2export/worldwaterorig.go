package main

// objects-orig, the water: objects_orig.json `water` (format 9), the level's VisualWater sheets as original DX9 draws for the Rust port
// (OpenBC2 bc2-data soldiers.rs `water`, render water.rs). Not a level placement and not a MeshData: the terrain's
// `<terrain>.Water.res` (resource type VisualWater) holds the drawn vertices (36-byte half-float records), the u32 indices, the shader
// names and one submesh per shader (parseVisualWater; Arica: `wakes` 1320 indices at y 60.6875, `Water` 8469 indices at y 60.59375).
// Per submesh one draw {first, count, db_key, vs}: db_key = the submesh's shader name (a material of the level's shader database), vs =
// the db.vs of its row (waterRow). The records are expanded by the union of the rows' declarations into ooSlots float4 per vertex by
// TEXCOORD usage index (Water: 0 position, 1 normal, 2 tangent; wakes: 0 position, 3 uv), one element stream for all draws, then the
// indices, both appended to objects_orig.bin. The rows' textures join orig_textures.

import (
	"encoding/binary"
	"fmt"
	"math"
)

// visualWater is a parsed VisualWater resource (`<terrain>.Water.res`).
type visualWater struct {
	first   int    // u32 at 0 (10 on Arica; meaning unknown)
	stride  int    // bytes per vertex record
	verts   []byte // the vertex records
	indices []uint32
	shaders [][2]string // (shader, second string) per shader
	subs    []visualWaterSub
	tail    float32 // the f32 after the submeshes (8192 on Arica)
	end     int     // bytes read (== len(raw) when the layout holds)
}

// visualWaterSub is one submesh: `shader` indexes `shaders`, indices first .. first + count.
type visualWaterSub struct {
	shader, triangles, first, count int
}

// parseVisualWater reads the layout: u32 first, u32 stride, u32 vertex bytes, the records, u32 index bytes, u32 indices, u32 shader
// count, two C strings per shader, u32 submesh count, per submesh 4 u32 (shader index, triangles, first index, index count), f32.
func parseVisualWater(raw []byte) (*visualWater, error) {
	pos := 0
	short := fmt.Errorf("VisualWater: short data (%d bytes)", len(raw))
	u32 := func() (int, bool) {
		if pos+4 > len(raw) {
			return 0, false
		}
		v := int(binary.LittleEndian.Uint32(raw[pos:]))
		pos += 4
		return v, true
	}
	cstr := func() (string, bool) {
		for end := pos; end < len(raw); end++ {
			if raw[end] == 0 {
				s := string(raw[pos:end])
				pos = end + 1
				return s, true
			}
		}
		return "", false
	}
	w := &visualWater{}
	var ok bool
	if w.first, ok = u32(); !ok {
		return nil, short
	}
	if w.stride, ok = u32(); !ok {
		return nil, short
	}
	vbytes, ok := u32()
	if !ok || w.stride <= 0 || vbytes%w.stride != 0 || pos+vbytes > len(raw) {
		return nil, fmt.Errorf("VisualWater: %d vertex bytes of stride %d in %d bytes", vbytes, w.stride, len(raw))
	}
	w.verts = raw[pos : pos+vbytes]
	pos += vbytes
	ibytes, ok := u32()
	if !ok || ibytes%4 != 0 || pos+ibytes > len(raw) {
		return nil, short
	}
	for i := 0; i < ibytes/4; i++ {
		w.indices = append(w.indices, binary.LittleEndian.Uint32(raw[pos+4*i:]))
	}
	pos += ibytes
	shaderCount, ok := u32()
	if !ok || shaderCount > len(raw) {
		return nil, short
	}
	for i := 0; i < shaderCount; i++ {
		a, ok1 := cstr()
		b, ok2 := cstr()
		if !ok1 || !ok2 {
			return nil, short
		}
		w.shaders = append(w.shaders, [2]string{a, b})
	}
	subCount, ok := u32()
	if !ok || subCount > len(raw) {
		return nil, short
	}
	for i := 0; i < subCount; i++ {
		var s visualWaterSub
		var ok [4]bool
		s.shader, ok[0] = u32()
		s.triangles, ok[1] = u32()
		s.first, ok[2] = u32()
		s.count, ok[3] = u32()
		if !(ok[0] && ok[1] && ok[2] && ok[3]) || s.first < 0 || s.count < 0 || s.first+s.count > len(w.indices) {
			return nil, fmt.Errorf("VisualWater: submesh %d outside the %d indices", i, len(w.indices))
		}
		w.subs = append(w.subs, s)
	}
	if pos+4 > len(raw) {
		return nil, short
	}
	w.tail = math.Float32frombits(binary.LittleEndian.Uint32(raw[pos:]))
	w.end = pos + 4
	return w, nil
}

// waterRow is the row a VisualWater submesh is drawn with: the material's rows of geometry `Water` in the colour pass with hardware
// shadow filter and no point light (sightRowEligible: flags40 bytes 0 / 8 / 14 = 00, byte 39 = 02), and of those the one with flag byte
// 7 = 00. Byte 7 [P: its meaning is not decoded]: of the two `Water` rows left on Arica, 00 = vs1022 + ps3435 (reads the scene depth:
// the shore fade) and 01 = vs1399 + ps1384 (no depth read, alpha 1). The HIGH captures draw the depth twin [C: arica-2026-11-28 frame
// 29763 event 1907, PS 6e632fb20e with texture_DepthBuffer at t4], the LOW ones the other (capture-facts 3.7). `wakes` has the same
// program pair in both.
func waterRow(orig *origDraws, shader string) (*t2sRow, []t2Decl, string) {
	rows, err := orig.c.parseRows(shader)
	if err != nil {
		return nil, nil, "not in the shader database"
	}
	for i := range rows {
		r := &rows[i]
		if r.variant != "Water" || !sightRowEligible(r.flags) || len(r.flags) < 16 || r.flags[14:16] != "00" || r.ps == "" || r.vs == "" {
			continue
		}
		decl, err := orig.declBlockOf(r.vs, r.vsDB)
		if err != nil || len(decl) == 0 {
			return nil, nil, fmt.Sprintf("row %d: no declaration of db.vs[%d]", r.row, r.vsDB)
		}
		return r, decl, ""
	}
	return nil, nil, "no colour-pass row of geometry Water"
}

// worldWaterOrig: objects_orig.json `water` (nil when the level has no VisualWater resource or none of its submeshes has a row).
func worldWaterOrig(c *worldCtx, orig *origDraws, olib *solTextures, bin *[]byte) (any, error) {
	entries := c.st.ofType("VisualWater")
	if len(entries) == 0 {
		fmt.Printf("objects-orig: no VisualWater resource, no water\n")
		return nil, nil
	}
	if len(entries) > 1 {
		fmt.Printf("objects-orig: %d VisualWater resources, the first is exported\n", len(entries))
	}
	name := entries[0].Name
	raw, err := c.st.read(name)
	if err != nil {
		return nil, err
	}
	vw, err := parseVisualWater(raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	nv := len(vw.verts) / vw.stride
	for _, ix := range vw.indices {
		if int(ix) >= nv {
			return nil, fmt.Errorf("%s: index %d of %d vertices", name, ix, nv)
		}
	}
	// one element stream: the union of the rows' declarations (the same usage index must name the same field)
	union := map[int]t2Decl{}
	draws := []any{}
	skipped := []any{}
	for si, s := range vw.subs {
		if s.shader < 0 || s.shader >= len(vw.shaders) {
			return nil, fmt.Errorf("%s: submesh %d names shader %d of %d", name, si, s.shader, len(vw.shaders))
		}
		shader := vw.shaders[s.shader][0]
		row, decl, why := waterRow(orig, shader)
		if row == nil {
			fmt.Printf("  objects-orig: water submesh %d %s: %s\n", si, shader, why)
			skipped = append(skipped, om("submesh", si, "shader", shader, "why", why))
			continue
		}
		for _, d := range decl {
			if have, ok := union[d.index]; ok && have != d {
				return nil, fmt.Errorf("%s: TEXCOORD%d is %s @%d and %s @%d in two rows", name, d.index, have.typ, have.offset, d.typ, d.offset)
			}
			union[d.index] = d
		}
		if err := origTextures(olib, row); err != nil {
			return nil, err
		}
		fmt.Printf("  objects-orig: water submesh %d %s -> row %d %s %s (db vs %d), %d indices\n", si, shader, row.row, row.ps, row.vs, row.vsDB, s.count)
		draws = append(draws, om("first", s.first, "count", s.count, "db_key", shader, "vs", row.vsDB))
	}
	if len(draws) == 0 {
		return nil, nil
	}
	var decl []t2Decl
	for _, d := range union {
		decl = append(decl, d)
	}
	el, ok := origElements(vw.verts, vw.stride, decl, ooSlots)
	if !ok {
		return nil, fmt.Errorf("%s: records do not decode by the declarations", name)
	}
	eoff := len(*bin)
	for _, f := range el {
		*bin = binary.LittleEndian.AppendUint32(*bin, math.Float32bits(f))
	}
	ioff := len(*bin)
	for _, v := range vw.indices {
		*bin = binary.LittleEndian.AppendUint32(*bin, v)
	}
	fmt.Printf("objects-orig: water %s: %d vertices, %d indices, %d draws, %d submeshes skipped\n", name, nv, len(vw.indices), len(draws), len(skipped))
	return om("resource", name, "geometry", "Water", "vertices", nv, "elements_offset", eoff, "indices", len(vw.indices), "indices_offset", ioff,
		"draws", draws, "skipped", skipped), nil
}

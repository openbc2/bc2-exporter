package main

// objects-orig, the soot: objects_orig.json `soot` (format 12), every SootMesh resource of the level for the Rust port's soot pass
// (OpenBC2 bc2-data soldiers.rs `soot`, render soot.rs). A SootMesh is the overlay geometry the original draws over a building
// with Shaders/SootPerPixel or Shaders/SootPerVertex (re:S2634); parseSootMesh is
// the one reader of the resource (the misc step's GLB / JSON dump reads through it too).
// Export all, the Rust consumer chooses (it draws lod0 [C: the captures' index counts]). Per resource: the building mesh it belongs to
// (`mesh` = the resource name without `_lod<k>_Soot.res`), the form (`per_pixel`), the chart boxes, the part id of every part slot, the
// building mesh's part names (`parts`: a part id is an index into them; the order is the CompositeMeshSet's own, not the blueprint's or
// the collision pack's; empty for a mesh without parts), and
// in objects_orig.bin its vertices (16 bytes: f32 x, y, z in mesh space, u16 part slot, u16 chart index) and its indices (u32).
// The two textures of the programs' states join orig_textures: `cube` = Textures/Decals/SootCube (state 4116 of SootPerPixel, a DXT1
// sRGB cube with its mips), `noise` = Textures/TestNoise2 (state 1116 of SootPerVertex; L8, so the list has level 0 as a PNG and the
// binary its `noise_mips` levels of `noise_size` px at `noise_mips_offset`, one byte per texel).

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"sort"
)

// sootMesh is a parsed SootMesh resource (`<mesh>_lod<k>_Soot.res`).
type sootMesh struct {
	header [4]int       // 18, 12 (vertex stride), 1 = per pixel / 0 = per vertex, 1
	charts [][6]float32 // per chart: min xyz, max xyz in mesh space
	block  [4]int       // 1, vertex bytes, index bytes, 0
	verts  []byte       // 12-byte records: half4 position, ubyte4 (part slot, chart high, chart low, unused)
	idx    []uint16
	table  []uint32 // the rest as u32: chart offset, chart count, triangles, slot capacity, then one part id per slot
}

// sootVertexBytes: one SootMesh vertex record [C: the SootPerPixel_Half declaration FLOAT16_4 @0 + UBYTE4 @8, stride 12].
const sootVertexBytes = 12

// sootNoPart: the slot table's value for "no part" (the slot is always visible).
const sootNoPart = 0xffffffff

// parseSootMesh reads the layout: u32[4] header, u32 chart count, 6 f32 per chart, u32[4] block (1, vertex bytes, index bytes, 0),
// the vertex records, the u16 indices, then the table to the end of the resource.
func parseSootMesh(d []byte) (*sootMesh, error) {
	if len(d) < 20 {
		return nil, fmt.Errorf("SootMesh: short data (%d bytes)", len(d))
	}
	m := &sootMesh{}
	for i := range m.header {
		m.header[i] = int(binary.LittleEndian.Uint32(d[4*i:]))
	}
	charts := int(binary.LittleEndian.Uint32(d[16:]))
	if charts == 0 {
		return nil, fmt.Errorf("min() iterable argument is empty")
	}
	p := 20 + 24*charts
	if charts < 0 || charts > len(d) || p+16 > len(d) {
		return nil, fmt.Errorf("SootMesh: %d charts in %d bytes", charts, len(d))
	}
	for i := 0; i < charts; i++ {
		var box [6]float32
		for k := range box {
			box[k] = math.Float32frombits(binary.LittleEndian.Uint32(d[20+24*i+4*k:]))
		}
		m.charts = append(m.charts, box)
	}
	for i := range m.block {
		m.block[i] = int(binary.LittleEndian.Uint32(d[p+4*i:]))
	}
	vbytes, ibytes := m.block[1], m.block[2]
	if vbytes < 0 || ibytes < 0 || vbytes%sootVertexBytes != 0 || ibytes%2 != 0 || p+16+vbytes+ibytes > len(d) {
		return nil, fmt.Errorf("soot blocks do not fit")
	}
	m.verts = d[p+16 : p+16+vbytes]
	records := vbytes / sootVertexBytes
	at := p + 16 + vbytes
	for i := 0; i < ibytes/2; i++ {
		v := binary.LittleEndian.Uint16(d[at+2*i:])
		if int(v) >= records {
			return nil, fmt.Errorf("soot indices out of range")
		}
		m.idx = append(m.idx, v)
	}
	if len(m.idx)%3 != 0 || len(m.idx) == 0 {
		return nil, fmt.Errorf("soot indices out of range")
	}
	at += ibytes
	for ; at+4 <= len(d); at += 4 {
		m.table = append(m.table, binary.LittleEndian.Uint32(d[at:]))
	}
	return m, nil
}

// position is vertex i in mesh space (the half floats at 0, 2, 4; the fourth is 1).
func (m *sootMesh) position(i int) [3]float64 {
	o := i * sootVertexBytes
	return [3]float64{lHalf(binary.LittleEndian.Uint16(m.verts[o:])), lHalf(binary.LittleEndian.Uint16(m.verts[o+2:])), lHalf(binary.LittleEndian.Uint16(m.verts[o+4:]))}
}

// slotAndChart of vertex i: byte 8 = the part slot, bytes 9 and 10 = the chart index (high, low) [C: vs902 `(v1.y*256)+v1.z` picks
// the chart's sphere list, `3*v1.x` the part slot's register].
func (m *sootMesh) slotAndChart(i int) (int, int) {
	o := i * sootVertexBytes
	return int(m.verts[o+8]), int(m.verts[o+9])*256 + int(m.verts[o+10])
}

// slots is the table's part id per part slot (the 4 u32 before it: chart offset, chart count, triangles, slot capacity), nil when the
// table is shorter than its capacity says.
func (m *sootMesh) slots() []uint32 {
	if len(m.table) < 4 {
		return nil
	}
	capacity := int(m.table[3])
	if capacity < 0 || 4+capacity > len(m.table) {
		return nil
	}
	return m.table[4 : 4+capacity]
}

// sootName splits `<mesh>_lod<k>_Soot.res`.
var sootName = regexp.MustCompile(`(?i)^(.*)_lod(\d+)_Soot\.res$`)

// sootTextures: the textures of the two soot materials' pixel states (material_programs.json states 4116 / 1116 on MP_006CQ).
const (
	sootCubeTexture  = "Textures/Decals/SootCube"
	sootNoiseTexture = "Textures/TestNoise2"
)

// worldSootOrig: objects_orig.json `soot` (nil when the level has no SootMesh resource).
func worldSootOrig(c *worldCtx, olib *solTextures, bin *[]byte) (any, error) {
	entries := c.st.ofType("SootMesh")
	if len(entries) == 0 {
		fmt.Printf("objects-orig: no SootMesh resource, no soot\n")
		return nil, nil
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].Name < entries[b].Name })
	meshes := []any{}
	skipped := []any{}
	perPixel, perVertex := 0, 0
	for _, e := range entries {
		skip := func(why string) {
			fmt.Printf("  objects-orig: soot %s: %s\n", e.Name, why)
			skipped = append(skipped, om("resource", e.Name, "why", why))
		}
		parts := sootName.FindStringSubmatch(e.Name)
		if parts == nil {
			skip("name is not <mesh>_lod<k>_Soot.res")
			continue
		}
		lod := 0
		fmt.Sscanf(parts[2], "%d", &lod)
		raw, err := c.st.read(e.Name)
		if err != nil {
			return nil, err
		}
		m, err := parseSootMesh(raw)
		if err != nil {
			skip(err.Error())
			continue
		}
		// the part ids of the slots count the parts of the building's own CompositeMeshSet
		names := []string{}
		if c.st.has(parts[1] + ".res") {
			set, err := c.st.read(parts[1] + ".res")
			if err != nil {
				return nil, err
			}
			list, err := lCompositeParts(set)
			if err != nil {
				return nil, err
			}
			for _, p := range list {
				names = append(names, p.name)
			}
		}
		slots := m.slots()
		if slots == nil || len(m.table) < 4 || int(m.table[1]) != len(m.charts) || int(m.table[2]) != len(m.idx)/3 {
			skip(fmt.Sprintf("table of %d u32 does not match %d charts / %d triangles", len(m.table), len(m.charts), len(m.idx)/3))
			continue
		}
		nv := len(m.verts) / sootVertexBytes
		bad := ""
		voff := len(*bin)
		for i := 0; i < nv; i++ {
			slot, chart := m.slotAndChart(i)
			if slot >= len(slots) || chart < int(m.table[0]) || chart-int(m.table[0]) >= len(m.charts) {
				bad = fmt.Sprintf("vertex %d reads slot %d / chart %d of %d slots / %d charts", i, slot, chart, len(slots), len(m.charts))
				break
			}
			pos := m.position(i)
			for k := 0; k < 3; k++ {
				*bin = binary.LittleEndian.AppendUint32(*bin, math.Float32bits(float32(pos[k])))
			}
			*bin = binary.LittleEndian.AppendUint16(*bin, uint16(slot))
			*bin = binary.LittleEndian.AppendUint16(*bin, uint16(chart-int(m.table[0])))
		}
		if bad != "" {
			*bin = (*bin)[:voff]
			skip(bad)
			continue
		}
		ioff := len(*bin)
		for _, v := range m.idx {
			*bin = binary.LittleEndian.AppendUint32(*bin, uint32(v))
		}
		charts := []any{}
		for _, box := range m.charts {
			charts = append(charts, []float64{float64(box[0]), float64(box[1]), float64(box[2]), float64(box[3]), float64(box[4]), float64(box[5])})
		}
		ids := []int{}
		for _, s := range slots {
			if s == sootNoPart {
				ids = append(ids, -1)
			} else {
				ids = append(ids, int(s))
			}
		}
		if m.header[2] == 1 {
			perPixel++
		} else {
			perVertex++
		}
		meshes = append(meshes, om("resource", e.Name, "mesh", parts[1], "lod", lod, "per_pixel", m.header[2] == 1, "header", m.header[:],
			"charts", charts, "slots", ids, "parts", names, "vertices", nv, "vertices_offset", voff, "indices", len(m.idx), "indices_offset", ioff))
	}
	if len(meshes) == 0 {
		return nil, nil
	}
	cube, err := olib.use(sootCubeTexture)
	if err != nil {
		return nil, err
	}
	if row := olib.row(sootCubeTexture); len(row.dds) < 128 || binary.LittleEndian.Uint32(row.dds[112:])&ddsCaps2Cubemap == 0 {
		return nil, fmt.Errorf("soot: %s is not a cube map", sootCubeTexture)
	}
	noise, err := olib.use(sootNoiseTexture)
	if err != nil {
		return nil, err
	}
	for _, path := range []string{sootCubeTexture, sootNoiseTexture} {
		row := olib.row(path)
		fmt.Printf("objects-orig: soot texture %s: %s, %d px, %d mips, srgb %v\n", path, row.kind, binary.LittleEndian.Uint32(row.dds[16:]),
			binary.LittleEndian.Uint32(row.dds[28:]), row.srgb)
	}
	// TestNoise2 is L8: the texture list holds level 0 as a PNG (solTextures.use), so its whole mip chain goes into the binary, level
	// after level, each level's rows without padding (the DDS payload after the 128-byte header; pitch = width for 8-bit data)
	nrow := olib.row(sootNoiseTexture)
	size := int(binary.LittleEndian.Uint32(nrow.dds[16:]))
	height := int(binary.LittleEndian.Uint32(nrow.dds[12:]))
	mips := int(binary.LittleEndian.Uint32(nrow.dds[28:]))
	if mips < 1 {
		mips = 1
	}
	need := 0
	for level := 0; level < mips; level++ {
		side := max(size>>level, 1)
		need += side * side
	}
	if nrow.kind != "L8" || size != height || 128+need > len(nrow.dds) {
		return nil, fmt.Errorf("soot: %s is %s %d x %d with %d mips in %d bytes, expected a square L8 chain", sootNoiseTexture, nrow.kind, size, height, mips, len(nrow.dds))
	}
	noiseOff := len(*bin)
	*bin = append(*bin, nrow.dds[128:128+need]...)
	for len(*bin)%4 != 0 {
		*bin = append(*bin, 0)
	}
	fmt.Printf("objects-orig: soot: %d SootMesh resources (%d per pixel, %d per vertex), %d skipped\n", len(meshes), perPixel, perVertex, len(skipped))
	return om("vertex_bytes", 16, "cube", cube, "noise", noise, "noise_size", size, "noise_mips", mips, "noise_mips_offset", noiseOff, "meshes", meshes, "skipped", skipped), nil
}

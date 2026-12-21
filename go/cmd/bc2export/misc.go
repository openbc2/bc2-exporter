package main

// Step 5: misc/ (export_misc.py): irradiance volumes, occluder and soot meshes (GLB + JSON), Bink videos (copy + JSON),
// SWF (BIGF) archives unpacked, the weather system words, the localisation tables, database.dbmanifest, misc/index.json.
// The Bink "ffprobe" block of the sidecar is rebuilt from the Bink header (no ffprobe at run time).

import (
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"bc2export/internal/glb"
)

// ---- test counters (collections.defaultdict(int) with insertion order)

type tmap struct {
	keys []string
	v    map[string]any
}

func newTmap() *tmap { return &tmap{v: map[string]any{}} }

// inc is t[k] += n (the key is created even when n is 0).
func (t *tmap) inc(k string, n int) {
	cur, ok := t.v[k]
	if !ok {
		t.keys = append(t.keys, k)
		cur = 0
	}
	t.v[k] = cur.(int) + n
}

func b2n(b bool) int {
	if b {
		return 1
	}
	return 0
}

type fcount struct { // collections.Counter of numbers, insertion order
	keys []float64
	n    map[float64]int
}

func newFcount() *fcount { return &fcount{n: map[float64]int{}} }

func (c *fcount) add(k float64) {
	if _, ok := c.n[k]; !ok {
		c.keys = append(c.keys, k)
	}
	c.n[k]++
}

type scored struct {
	v    float64
	name string
}

type miscCtx struct {
	st      *store
	root    string
	t       *tmap
	occW    *fcount
	sootRem *fcount
	swfExt  *counterMap
	occErr  []float64
	occOut  []scored
	sootAB  []scored
	sootOut []scored
	sootNV  []scored
}

type miscResult struct {
	status  string
	outs    []string
	reason  string
	desc    string
	failure error
}

func (c *miscCtx) writeFile(rel string, data []byte) {
	if err := os.WriteFile(filepath.Join(c.root, filepath.FromSlash(rel)), data, 0o644); err != nil {
		panic(err)
	}
}

// out creates the folder of an output path (given relative to misc/) and returns its export-relative path.
func (c *miscCtx) out(parts ...string) string {
	rel := "misc/" + strings.Join(parts, "/")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(c.root, filepath.FromSlash(rel))), 0o755); err != nil {
		panic(err)
	}
	return rel
}

func relNoext(name string) string { return treeRel(strings.TrimSuffix(name, ".res")) }

func f32s(d []byte, off, n int) []float64 {
	need(d, off, 4*n)
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(math.Float32frombits(le.Uint32(d[off+4*i:])))
	}
	return out
}

func u32s(d []byte, off, n int) []int {
	need(d, off, 4*n)
	out := make([]int, n)
	for i := range out {
		out[i] = int(le.Uint32(d[off+4*i:]))
	}
	return out
}

func u16s(d []byte, off, n int) []int {
	need(d, off, 2*n)
	out := make([]int, n)
	for i := range out {
		out[i] = int(le.Uint16(d[off+2*i:]))
	}
	return out
}

func need(d []byte, off, n int) {
	if off < 0 || n < 0 || off+n > len(d) {
		lFail("struct: unpack_from requires %d bytes at offset %d (buffer length %d)", n, off, len(d))
	}
}

// pyDist is math.dist for 3 coordinates: sqrt of the sum of squares in double-double arithmetic, the correctly rounded
// result in practice (CPython's vector_norm does the same).
func pyDist(a, b [3]float64) float64 {
	hi, lo := 0.0, 0.0
	for i := 0; i < 3; i++ {
		x := a[i] - b[i]
		p := x * x
		e := math.FMA(x, x, -p)
		s := hi + p
		bb := s - hi
		err := (hi - (s - bb)) + (p - bb)
		hi = s
		lo += err + e
	}
	s := hi + lo
	lo = lo - (s - hi)
	hi = s
	if hi == 0 {
		return 0
	}
	r := math.Sqrt(hi)
	res := math.FMA(-r, r, hi) + lo
	return r + res/(2*r)
}

func dist3(a, b []float64) float64 {
	return pyDist([3]float64{a[0], a[1], a[2]}, [3]float64{b[0], b[1], b[2]})
}

func maxF(xs ...float64) float64 {
	m := xs[0]
	for _, x := range xs[1:] {
		if x > m {
			m = x
		}
	}
	return m
}

func minF(xs ...float64) float64 {
	m := xs[0]
	for _, x := range xs[1:] {
		if x < m {
			m = x
		}
	}
	return m
}

// pyStem is PurePosixPath(name).stem.
func pyStem(name string) string {
	base := name[strings.LastIndex(name, "/")+1:]
	if i := strings.LastIndex(base, "."); i > 0 {
		return base[:i]
	}
	return base
}

// ---- irradiance

func (c *miscCtx) irradiance(name string, d []byte) *miscResult {
	bounds, dims, v, err := parseIrradiance(d)
	if err != nil {
		c.t.inc("irr_size_fail", 1)
		lFail("%v", err)
	}
	c.t.inc("irr_size_ok", 1)
	size := [3]float64{bounds[3] - bounds[0], bounds[4] - bounds[1], bounds[5] - bounds[2]}
	cell := []float64{size[0] / float64(dims[0]), size[1] / float64(dims[1]), size[2] / float64(dims[2])}
	if _, ok := c.t.v["irr_cell_ratio_max"]; !ok {
		c.t.keys = append(c.t.keys, "irr_cell_ratio_max")
		c.t.v["irr_cell_ratio_max"] = 0.0
	}
	c.t.v["irr_cell_ratio_max"] = math.Max(c.t.v["irr_cell_ratio_max"].(float64), maxF(cell...)/minF(cell...))
	step := func(stride int) (sum, n int) {
		for i := 0; i < len(v)-stride; i += 7 {
			if v[i] != 255 && v[i+stride] != 255 {
				x := int(v[i]) - int(v[i+stride])
				if x < 0 {
					x = -x
				}
				sum += x
				n++
			}
		}
		return
	}
	xs, nstep := step(1)
	ys, ny := step(dims[0])
	zs, nzn := step(dims[2])
	rough := newOmap()
	if nstep > 0 && ny > 0 && nzn > 0 {
		rough = om("step_plus_1", float64(xs)/float64(nstep), "step_plus_dim0", float64(ys)/float64(ny), "step_plus_dim2", float64(zs)/float64(nzn))
		c.t.inc("irr_dim0_stride_smoother", b2n(float64(ys)/float64(ny) < float64(zs)/float64(nzn)))
		c.t.inc("irr_stride_tested", 1)
	}
	n255, vmin := 0, 255
	for _, b := range v {
		if b == 255 {
			n255++
		}
		if int(b) < vmin {
			vmin = int(b)
		}
	}
	doc := om("game_path", name, "type", "IrradianceVolume", "bounds_min", bounds[:3], "bounds_max", bounds[3:], "dims", dims, "cell_size", cell,
		"cell_format", "u8 per cell after a 36-byte header, x fastest, then y, then z; cell x receiver scale / 255 = the ambient factor (worldirradiance.go)",
		"value_255_fraction", float64(n255)/float64(len(v)), "value_min", vmin, "neighbour_step", rough)
	rel := c.out("irradiance", relNoext(name)+".json")
	c.writeFile(rel, pyDump(doc, false))
	return &miscResult{status: "decoded", outs: []string{rel}, desc: fmt.Sprintf("grid %dx%dx%d, 1 byte per cell, bounds in header", dims[0], dims[1], dims[2])}
}

// ---- occluder meshes

func meshExtent(m *lMesh) (lo, hi []float64) {
	for _, s := range m.subsets {
		for _, p := range s.positions {
			if lo == nil {
				lo, hi = []float64{p[0], p[1], p[2]}, []float64{p[0], p[1], p[2]}
				continue
			}
			for k := 0; k < 3; k++ {
				if p[k] < lo[k] {
					lo[k] = p[k]
				}
				if p[k] > hi[k] {
					hi[k] = p[k]
				}
			}
		}
	}
	return
}

func packF32(vals []float64) []byte {
	b := make([]byte, 4*len(vals))
	for i, v := range vals {
		le.PutUint32(b[4*i:], math.Float32bits(float32(v)))
	}
	return b
}

func packU32(vals []int) []byte {
	b := make([]byte, 4*len(vals))
	for i, v := range vals {
		le.PutUint32(b[4*i:], uint32(v))
	}
	return b
}

func packU16(vals []int) []byte {
	b := make([]byte, 2*len(vals))
	for i, v := range vals {
		le.PutUint16(b[2*i:], uint16(v))
	}
	return b
}

func (c *miscCtx) occluder(name string, d []byte) *miscResult {
	bounds := f32s(d, 0, 6)
	need(d, 24, 16)
	rest := int(le.Uint32(d[24:]))
	if rest != len(d)-28 {
		lFail("size field %d vs %d", rest, len(d)-28)
	}
	c.t.inc("occ_size_ok", 1)
	nv, ni := int(le.Uint16(d[28:])), int(le.Uint16(d[30:]))
	offV, offI := int(le.Uint32(d[32:])), int(le.Uint32(d[36:]))
	const base = 28
	if nv == 0 {
		c.t.inc("occ_empty", 1)
		rel := c.out("occluder", relNoext(name)+".json")
		c.writeFile(rel, pyDump(om("game_path", name, "type", "OccluderMesh", "empty", true, "bounds", bounds, "vertices", 0, "indices", 0), false))
		return &miscResult{status: "decoded", outs: []string{rel}, desc: "empty occluder"}
	}
	if offI-offV != nv*16 || offI+2*ni != rest {
		lFail("vertex/index blocks do not fill the payload")
	}
	c.t.inc("occ_blocks_fill", 1)
	need(d, base+offV, nv*16)
	verts := make([][4]float64, nv)
	for i := range verts {
		f := f32s(d, base+offV+i*16, 4)
		verts[i] = [4]float64{f[0], f[1], f[2], f[3]}
	}
	idx := u16s(d, base+offI, ni)
	mx := 0
	for _, v := range idx {
		if v > mx {
			mx = v
		}
	}
	if ni%3 != 0 || (len(idx) > 0 && mx >= nv) {
		c.t.inc("occ_index_fail", 1)
		lFail("bad occluder indices")
	}
	c.t.inc("occ_index_ok", 1)
	var vmin, vmax [3]float64
	for k := 0; k < 3; k++ {
		vmin[k], vmax[k] = verts[0][k], verts[0][k]
		for _, v := range verts {
			if v[k] < vmin[k] {
				vmin[k] = v[k]
			}
			if v[k] > vmax[k] {
				vmax[k] = v[k]
			}
		}
	}
	errs := make([]float64, 3)
	for k := 0; k < 3; k++ {
		errs[k] = math.Max(math.Abs(vmin[k]-bounds[k]), math.Abs(vmax[k]-bounds[3+k]))
	}
	c.occErr = append(c.occErr, maxF(errs...))
	n64 := len(verts)
	if n64 > 64 {
		n64 = 64
	}
	var ws []float64
	for _, v := range verts[:n64] {
		ws = append(ws, v[3])
	}
	for _, v := range pySetOrder(ws) {
		c.occW.add(v)
	}
	stem := strings.TrimSuffix(name, "_occluderMesh.res")
	func() {
		defer func() {
			if r := recover(); r != nil {
				c.t.inc("occ_mesh_read_fail", 1)
			}
		}()
		if !c.st.has(stem + "_lod0_data.res") {
			return
		}
		data, err := c.st.read(stem + "_lod0_data.res")
		if err != nil {
			panic(err)
		}
		m, err := lParseMeshdata(data)
		if err != nil {
			panic(err)
		}
		mlo, mhi := meshExtent(m)
		if mlo == nil {
			return
		}
		diag := dist3(mlo, mhi)
		if diag == 0 {
			diag = 1.0
		}
		var ins []float64
		for k := 0; k < 3; k++ {
			ins = append(ins, math.Max(mlo[k]-bounds[k], bounds[3+k]-mhi[k]))
		}
		c.occOut = append(c.occOut, scored{maxF(ins...) / diag, name})
	}()
	flat := make([]float64, 0, 3*nv)
	for _, v := range verts {
		flat = append(flat, v[0], v[1], v[2])
	}
	b := glb.New(glb.NewObj("source", "OccluderMesh", "note", "vertex w dropped; block before the vertices not decoded"))
	pos := b.Accessor(packF32(flat), glb.FLOAT, "VEC3", nv, vmin[:], vmax[:], glb.ARRAY_BUFFER)
	ind := b.Accessor(packU32(idx), glb.UINT32, "SCALAR", ni, nil, nil, glb.ELEMENT_ARRAY_BUFFER)
	stemName := pyStem(name)
	mesh := b.Mesh(stemName, []any{glb.NewObj("attributes", glb.NewObj("POSITION", pos), "indices", ind, "mode", 4)})
	b.Scene([]int{b.Node(stemName, mesh, nil, nil, nil)})
	glbRel := c.out("occluder", relNoext(name)+".glb")
	c.writeFile(glbRel, b.Bytes())
	need(d, base+12, 4)
	firstBlock := int(le.Uint32(d[base+12:]))
	c.t.inc("occ_first_block_at_16", b2n(firstBlock == 16))
	blockSize := offV - firstBlock
	c.t.inc("occ_block_mod16", b2n(blockSize%16 == 0))
	c.t.inc("occ_block_records_eq_vertices", b2n(blockSize == nv*16))
	side := c.out("occluder", relNoext(name)+".json")
	seen := map[float64]bool{}
	wvals := []float64{}
	for _, v := range verts {
		if !seen[v[3]] {
			seen[v[3]] = true
			wvals = append(wvals, v[3])
		}
	}
	sort.Float64s(wvals)
	c.writeFile(side, pyDump(om("game_path", name, "type", "OccluderMesh", "bounds", bounds, "vertices", nv, "indices", ni, "triangles", ni/3,
		"vertex_w_values", wvals, "undecoded_block", om("offset", base+firstBlock, "size", blockSize)), false))
	return &miscResult{status: "raw", outs: []string{glbRel, side}, reason: "partial: vertices and indices decoded to GLB, block before the vertices not decoded",
		desc: fmt.Sprintf("occluder, %d vertices, %d triangles", nv, ni/3)}
}

// ---- soot meshes

func (c *miscCtx) soot(name string, d []byte) *miscResult {
	// the one reader of the resource: parseSootMesh (worldsootorig.go)
	sm, err := parseSootMesh(d)
	if err != nil {
		lFail("%v", err)
	}
	hdr := []int{sm.header[0], sm.header[1], sm.header[2], sm.header[3], len(sm.charts)}
	boxes := len(sm.charts)
	aabbs := make([][]float64, boxes)
	for i, box := range sm.charts {
		for _, v := range box {
			aabbs[i] = append(aabbs[i], float64(v))
		}
	}
	blk := sm.block[:]
	rem := 4 * len(sm.table)
	c.sootRem.add(float64(rem))
	records := len(sm.verts) / sootVertexBytes
	idx := make([]int, len(sm.idx))
	for i, v := range sm.idx {
		idx[i] = int(v)
	}
	// a, b: the record's bytes 8..11 as two u16 (the dump's `_SOOT_PAIR`); their meaning is slotAndChart
	type row struct {
		w    float64
		a, b int
	}
	rows := make([]row, records)
	positions := make([][3]float64, records)
	for i := range rows {
		o := i * sootVertexBytes
		positions[i] = sm.position(i)
		rows[i] = row{lHalf(le.Uint16(sm.verts[o+6:])), int(le.Uint16(sm.verts[o+8:])), int(le.Uint16(sm.verts[o+10:]))}
	}
	c.t.inc("soot_index_ok", 1)
	all1 := true
	for _, r := range rows {
		if r.w != 1.0 {
			all1 = false
		}
	}
	c.t.inc("soot_w_all_1", b2n(all1))
	lo, hi := make([]float64, 3), make([]float64, 3)
	for k := 0; k < 3; k++ {
		lo[k], hi[k] = positions[0][k], positions[0][k]
		for _, q := range positions {
			if q[k] < lo[k] {
				lo[k] = q[k]
			}
			if q[k] > hi[k] {
				hi[k] = q[k]
			}
		}
	}
	boxLo, boxHi := make([]float64, 3), make([]float64, 3)
	for k := 0; k < 3; k++ {
		boxLo[k], boxHi[k] = aabbs[0][k], aabbs[0][3+k]
		for _, x := range aabbs {
			if x[k] < boxLo[k] {
				boxLo[k] = x[k]
			}
			if x[3+k] > boxHi[k] {
				boxHi[k] = x[3+k]
			}
		}
	}
	diag := dist3(lo, hi)
	if diag == 0 {
		diag = 1.0
	}
	var errs []float64
	for k := 0; k < 3; k++ {
		errs = append(errs, math.Max(math.Abs(lo[k]-boxLo[k]), math.Abs(hi[k]-boxHi[k])))
	}
	c.sootAB = append(c.sootAB, scored{maxF(errs...) / diag, name})
	table := make([]int, len(sm.table))
	for i, v := range sm.table {
		table[i] = int(v)
	}
	if len(table) < 3 {
		lFail("tuple index out of range")
	}
	c.t.inc("soot_table_count_eq_aabbs", b2n(table[1] == boxes))
	c.t.inc("soot_table_tris_eq_indices", b2n(table[2] == len(idx)/3))
	var meshTest any
	stem := strings.TrimSuffix(name, "_Soot.res")
	if c.st.has(stem + "_data.res") {
		data, err := c.st.read(stem + "_data.res")
		if err != nil {
			lFail("%v", err)
		}
		mesh, err := lParseMeshdata(data)
		if err != nil {
			lFail("%v", err)
		}
		var pts [][3]float64
		for _, s := range mesh.subsets {
			pts = append(pts, s.positions...)
		}
		if len(pts) > 0 {
			mlo, mhi := meshExtent(mesh)
			mdiag := dist3(mlo, mhi)
			if mdiag == 0 {
				mdiag = 1.0
			}
			var outs []float64
			for k := 0; k < 3; k++ {
				outs = append(outs, math.Max(mlo[k]-lo[k], hi[k]-mhi[k]))
			}
			outside := maxF(outs...) / mdiag
			c.sootOut = append(c.sootOut, scored{outside, name})
			step := max(1, records/30)
			pstep := max(1, len(pts)/8000)
			var near []float64
			for i := 0; i < records; i += step {
				best := math.Inf(1)
				for j := 0; j < len(pts); j += pstep {
					if dd := pyDist(positions[i], pts[j]); dd < best {
						best = dd
					}
				}
				near = append(near, best/mdiag)
			}
			sort.Float64s(near)
			med := near[len(near)/2]
			c.sootNV = append(c.sootNV, scored{med, name})
			meshTest = om("mesh_type", mesh.typ, "outside_over_diag", outside, "median_nearest_vertex_over_diag", med)
		}
	}
	b := glb.New(glb.NewObj("source", "SootMesh", "note", "positions from half floats; 256-byte table and the u16 pair stored in _SOOT_PAIR not interpreted"))
	flat := make([]float64, 0, 3*records)
	var pairs []int
	for _, q := range positions {
		flat = append(flat, q[0], q[1], q[2])
	}
	for _, r := range rows {
		pairs = append(pairs, r.a, r.b)
	}
	pos := b.Accessor(packF32(flat), glb.FLOAT, "VEC3", records, lo, hi, glb.ARRAY_BUFFER)
	pair := b.Accessor(packU16(pairs), glb.USHORT, "VEC2", records, nil, nil, glb.ARRAY_BUFFER)
	ind := b.Accessor(packU32(idx), glb.UINT32, "SCALAR", len(idx), nil, nil, glb.ELEMENT_ARRAY_BUFFER)
	label := pyStem(name)
	mesh := b.Mesh(label, []any{glb.NewObj("attributes", glb.NewObj("POSITION", pos, "_SOOT_PAIR", pair), "indices", ind, "mode", 4)})
	b.Scene([]int{b.Node(label, mesh, nil, nil, nil)})
	glbRel := c.out("soot", relNoext(name)+".glb")
	c.writeFile(glbRel, b.Bytes())
	sub := make([]any, len(aabbs))
	for i, x := range aabbs {
		sub[i] = x
	}
	firsts, seconds := map[int]bool{}, map[int]bool{}
	for _, r := range rows {
		firsts[r.a], seconds[r.b] = true, true
	}
	head32 := func(m map[int]bool) []int {
		out := []int{}
		for k := range m {
			out = append(out, k)
		}
		sort.Ints(out)
		if len(out) > 32 {
			out = out[:32]
		}
		return out
	}
	doc := om("game_path", name, "type", "SootMesh", "header", hdr[:4], "subset_aabbs", sub, "block_header", blk, "record_count", records, "triangles", len(idx)/3,
		"pair_first_values", head32(firsts), "pair_second_values", head32(seconds), "table", table, "parent_mesh_test", meshTest,
		"unresolved", "meaning of the u16 pair and of the 256-byte table (fields 1 and 2 are the AABB and triangle counts) not established")
	rel := c.out("soot", relNoext(name)+".json")
	c.writeFile(rel, pyDump(doc, false))
	return &miscResult{status: "raw", outs: []string{glbRel, rel}, reason: "partial: positions and triangles decoded to GLB, u16 pair and 256-byte table not interpreted",
		desc: fmt.Sprintf("soot mesh: %d vertices, %d triangles, %d AABBs", records, len(idx)/3, boxes)}
}

// ---- Bink

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func (c *miscCtx) bink(name string, d []byte) *miscResult {
	f := u32s(d, 4, 10)
	size, frames, largest, w, h, num, den, flags, audio := f[0], f[1], f[2], f[4], f[5], f[6], f[7], f[8], f[9]
	c.t.inc("bink_size_ok", b2n(size == len(d)-8))
	rel := c.out("bink", relNoext(name)+".bik")
	c.writeFile(rel, d)
	// What ffprobe printed for this file, rebuilt from the header (video stream only; audio tracks are not described).
	dur := "0.000000"
	if num > 0 {
		dur = fmt.Sprintf("%.6f", float64(frames)*float64(den)/float64(num))
	}
	g := max(1, gcd(num, den))
	probe := om("returncode", 0, "stdout", om("programs", []any{}, "stream_groups", []any{},
		"streams", []any{om("codec_name", "binkvideo", "codec_type", "video", "width", w, "height", h, "r_frame_rate", fmt.Sprintf("%d/%d", num/g, den/g), "duration", dur)},
		"format", om("format_name", "bink", "duration", dur)), "stderr", "")
	doc := om("game_path", name, "type", "BinkMemory", "magic", latin1Bytes(d[:4]), "size_field", size, "frames", frames, "largest_frame", largest,
		"width", w, "height", h, "fps_num", num, "fps_den", den, "flags", flags, "audio_tracks", audio, "ffprobe", probe)
	side := c.out("bink", relNoext(name)+".json")
	c.writeFile(side, pyDump(doc, false))
	return &miscResult{status: "decoded", outs: []string{rel, side}, desc: fmt.Sprintf("Bink video BIKi %dx%d, %d frames at %d/%d fps, %d audio tracks; stored file copied unchanged", w, h, frames, num, den, audio)}
}

// ---- SWF (BIGF)

type bigfRow struct {
	off, n int
	name   string
}

func (c *miscCtx) swf(name string, d []byte) *miscResult {
	if len(d) < 4 || string(d[:4]) != "BIGF" {
		lFail("no BIGF magic")
	}
	need(d, 4, 12)
	size := int(le.Uint32(d[4:]))
	count, first := int(binary.BigEndian.Uint32(d[8:])), int(binary.BigEndian.Uint32(d[12:]))
	if size != len(d) {
		lFail("BIGF size field")
	}
	c.t.inc("swf_size_ok", 1)
	p := 16
	var rows []bigfRow
	for i := 0; i < count; i++ {
		need(d, p, 8)
		off, n := int(binary.BigEndian.Uint32(d[p:])), int(binary.BigEndian.Uint32(d[p+4:]))
		e := -1
		for j := p + 8; j < len(d); j++ {
			if d[j] == 0 {
				e = j
				break
			}
		}
		if e < 0 {
			lFail("substring not found")
		}
		rows = append(rows, bigfRow{off, n, latin1Bytes(d[p+8 : e])})
		p = e + 1
	}
	if p > first {
		lFail("entry table runs past first offset")
	}
	pos, gaps := first, 0
	var outs []string
	folder := relNoext(name)
	sorted := append([]bigfRow(nil), rows...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.off != b.off {
			return a.off < b.off
		}
		if a.n != b.n {
			return a.n < b.n
		}
		return a.name < b.name
	})
	for _, r := range sorted {
		if r.off < pos {
			lFail("overlap")
		}
		gaps += r.off - pos
		if r.off+r.n > len(d) {
			lFail("entry past end")
		}
		rel := c.out("swf", folder, treeRel(r.name))
		c.writeFile(rel, d[r.off:r.off+r.n])
		outs = append(outs, rel)
		pos = r.off + r.n
		ext := ""
		if b := r.name[strings.LastIndex(r.name, "/")+1:]; strings.LastIndex(b, ".") > 0 {
			ext = b[strings.LastIndex(b, "."):]
		}
		c.swfExt.add(ext)
	}
	trailing := len(d) - pos
	c.t.inc("swf_gap_bytes", gaps)
	c.t.inc("swf_trailing_bytes", trailing)
	c.t.inc("swf_table_slack", first-p)
	if trailing != 0 {
		lFail("%d bytes after the last BIGF entry", trailing)
	}
	for i := 0; i+1 < len(sorted); i++ {
		a, b := sorted[i], sorted[i+1]
		for _, x := range d[a.off+a.n : b.off] {
			if x != 0 {
				lFail("non-zero bytes between BIGF entries")
			}
		}
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.name)
	}
	return &miscResult{status: "decoded", outs: outs, desc: fmt.Sprintf("BIGF archive with %d files, unpacked; %s. Contents (.apt/.const/.geo) not decoded further", count, strings.Join(names, ", "))}
}

// ---- the step

func utf8Replace(b []byte) string {
	var sb strings.Builder
	for i := 0; i < len(b); {
		r, w := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && w == 1 {
			sb.WriteString("�")
		} else {
			sb.Write(b[i : i+w])
		}
		i += w
	}
	return sb.String()
}

func asciiReplace(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r < 128 {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('?')
		}
	}
	return sb.String()
}

func hexOf(b []byte) string {
	const h = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, h[c>>4], h[c&15])
	}
	return string(out)
}

func head(b []byte, n int) []byte {
	if len(b) > n {
		return b[:n]
	}
	return b
}

func stat(values []scored, plain bool) *omap {
	v := append([]scored(nil), values...)
	sort.SliceStable(v, func(i, j int) bool { return v[i].v < v[j].v })
	if len(v) == 0 {
		return om("n", 0)
	}
	item := func(s scored) any {
		if plain {
			return s.v
		}
		return []any{s.v, s.name}
	}
	return om("n", len(v), "median", item(v[len(v)/2]), "p95", item(v[int(float64(len(v))*0.95)]), "max", item(v[len(v)-1]))
}

func runMisc(game, mapName, out string) error {
	start := time.Now()
	nc, err := newCtx(game, mapName, out)
	if err != nil {
		return err
	}
	c := &miscCtx{st: nc.st, root: nc.root, t: newTmap(), occW: newFcount(), sootRem: newFcount(), swfExt: newCounterMap()}
	if err := os.RemoveAll(filepath.Join(c.root, "misc")); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(c.root, "misc"), 0o755); err != nil {
		return err
	}
	var index []any
	failed := 0
	run := func(kind string, fn func(name string, d []byte) *miscResult) {
		entries := c.st.ofType(kind)
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
		for _, e := range entries {
			var res *miscResult
			func() {
				defer func() {
					if r := recover(); r != nil {
						if le, ok := r.(lErr); ok {
							res = &miscResult{failure: le}
							return
						}
						panic(r)
					}
				}()
				d, err := c.st.read(e.Name)
				if err != nil {
					res = &miscResult{failure: err}
					return
				}
				res = fn(e.Name, d)
			}()
			if res.failure != nil {
				failed++
				index = append(index, om("game_path", e.Name, "type", kind, "status", "failed", "error", res.failure.Error()))
				continue
			}
			outs := res.outs
			if outs == nil {
				outs = []string{}
			}
			index = append(index, om("game_path", e.Name, "type", kind, "status", res.status, "outputs", outs, "description", res.desc))
		}
	}
	run("IrradianceVolume", c.irradiance)
	run("OccluderMesh", c.occluder)
	run("SootMesh", c.soot)
	run("BinkMemory", c.bink)
	run("SwfMovie", c.swf)
	run("WeatherSystem", func(n string, d []byte) *miscResult {
		need(d, 0, 4)
		return &miscResult{status: "raw", reason: "4-byte payload, meaning not established", desc: fmt.Sprintf("u32 value %d", le.Uint32(d))}
	})

	loc := []any{}
	other := newOmap()
	for _, e := range c.st.all {
		name := e.Name
		switch {
		case strings.HasSuffix(name, ".bin"):
			d, err := c.st.read(name)
			if err != nil {
				return err
			}
			var hd any
			if len(d) >= 16 {
				hd = u32s(d, 0, 4)
			}
			base := pyStem(name)
			kind := base[strings.LastIndex(base, "_")+1:]
			var prev []byte
			if len(d) > 32 {
				prev = head(d[32:], 64)
			}
			loc = append(loc, om("game_path", name, "size", len(d), "kind", kind, "header_u32", hd, "header_hex", hexOf(head(d, 32)),
				"ascii_preview", asciiReplace(latin1Bytes(prev))))
		case strings.HasSuffix(name, ".dbmanifest"):
			d, err := c.st.read(name)
			if err != nil {
				return err
			}
			rel := c.out("database.dbmanifest")
			c.writeFile(rel, d)
			rootTag, attrs, children, err := parseXMLRoot(d)
			if err != nil {
				return err
			}
			other.set("database.dbmanifest", om("root", rootTag, "children", children, "attributes", attrs, "text", utf8Replace(d)))
		case strings.EqualFold(name, "fonts/font_pattern.res"):
			d, err := c.st.read(name)
			if err != nil {
				return err
			}
			other.set("Fonts/font_pattern.res", om("type", e.Type, "size", len(d), "header_hex", hexOf(head(d, 64))))
		}
	}
	if err := os.WriteFile(filepath.Join(c.root, "misc", "localization.json"), pyDump(loc, true), 0o644); err != nil {
		return err
	}

	tests := newOmap()
	// the counter-valued keys come first: t.update() created them before any test ran
	occW := newOmap()
	for _, kv := range mostCommon(c.occW, 8) {
		occW.set(glb.PyFloat(kv.k), kv.n)
	}
	tests.set("occ_w_values", occW)
	rem := newOmap()
	for _, k := range c.sootRem.keys {
		rem.set(strconv.Itoa(int(k)), c.sootRem.n[k])
	}
	tests.set("soot_remainder", rem)
	tests.set("swf_ext", c.swfExt.omap())
	for _, k := range c.t.keys {
		tests.set(k, c.t.v[k])
	}
	plainErr := make([]scored, len(c.occErr))
	for i, v := range c.occErr {
		plainErr[i] = scored{v: v}
	}
	tests.set("occ_bounds_err", stat(plainErr, true))
	tests.set("occ_outside_mesh_over_diag", stat(c.occOut, false))
	tests.set("soot_points_vs_header_aabbs_err", stat(c.sootAB, false))
	tests.set("soot_points_outside_mesh_over_diag", stat(c.sootOut, false))
	tests.set("soot_nearest_vertex_over_diag", stat(c.sootNV, false))
	doc := om("tests", tests, "other", other, "entries", index)
	if err := os.WriteFile(filepath.Join(c.root, "misc", "index.json"), pyDump(doc, true), 0o644); err != nil {
		return err
	}
	count := 0
	filepath.Walk(filepath.Join(c.root, "misc"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			count++
		}
		return nil
	})
	fmt.Printf("misc: %d files, %d entries, %d failed; %.1fs\n", count, len(index), failed, time.Since(start).Seconds())
	return nil
}

type kvN struct {
	k float64
	n int
}

// mostCommon is Counter.most_common(n): count descending, ties in insertion order.
func mostCommon(c *fcount, n int) []kvN {
	var out []kvN
	for _, k := range c.keys {
		out = append(out, kvN{k, c.n[k]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].n > out[j].n })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// parseXMLRoot is ElementTree's root tag, attributes (in file order) and the number of child elements.
func parseXMLRoot(d []byte) (string, *omap, int, error) {
	dec := xml.NewDecoder(strings.NewReader(utf8Replace(d)))
	dec.Strict = false
	depth, children := 0, 0
	root := ""
	attrs := newOmap()
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", nil, 0, fmt.Errorf("manifest XML: %v", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				root = t.Name.Local
				for _, a := range t.Attr {
					attrs.set(a.Name.Local, a.Value)
				}
			} else if depth == 1 {
				children++
			}
			depth++
		case xml.EndElement:
			depth--
			if depth == 0 {
				return root, attrs, children, nil
			}
		}
	}
}

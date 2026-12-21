package main

// Step 6: HavokPhysicsData and RagdollResource -> physics/<game path>.json + .glb and physics/index.json.
// A port of export_tools/export_physics.py (the packfile reader is internal/havok). Output is byte for byte the Python
// export. _status/physics.json is not written.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"bc2export/internal/glb"
	"bc2export/internal/havok"
)

const pxEpsAabb = 0.06 // shape AABBs may include one convex radius (0.05)

// errVal is one test value: a plain float, or (value, asset name) when tuple.
type errVal struct {
	e     float64
	name  string
	tuple bool
}

type pxTests struct {
	listAabb, convexViol, convexAabb, gap, extAabb, ortho []errVal
	convexTotal, flat, collinear, offHull                 []int
	extMatch, idxOOR, nonzero4                            []int
}

type pxWrapper struct {
	partIDs        []uint32
	vec3           [][3]float64
	aabbs          [][6]float64
	middle         []byte
	materialHashes []uint32
}

func pxParseWrapper(d []byte, base, nmat int) *pxWrapper {
	le := func(o int) uint32 { return uint32(d[o]) | uint32(d[o+1])<<8 | uint32(d[o+2])<<16 | uint32(d[o+3])<<24 }
	f32 := func(o int) float64 { return float64(math.Float32frombits(le(o))) }
	u16 := func(o int) int { return int(d[o]) | int(d[o+1])<<8 }
	a, a2 := le(0), le(4)
	if a != a2 {
		panic("wrapper counts differ")
	}
	w := &pxWrapper{}
	for i := 0; i < int(a); i++ {
		w.partIDs = append(w.partIDs, le(8+4*i))
	}
	q := 8 + 4*int(a)
	k1 := u16(q)
	for i := 0; i < k1; i++ {
		o := q + 2 + 12*i
		w.vec3 = append(w.vec3, [3]float64{f32(o), f32(o + 4), f32(o + 8)})
	}
	q += 2 + 12*k1
	k2 := u16(q)
	for i := 0; i < k2; i++ {
		o := q + 2 + 24*i
		var b [6]float64
		for k := range b {
			b[k] = f32(o + 4*k)
		}
		w.aabbs = append(w.aabbs, b)
	}
	q += 2 + 24*k2
	tail := base - 4*nmat - 8
	one, n := le(tail), le(tail+4)
	if one != 1 || int(n) != nmat {
		panic(fmt.Sprintf("material hash table not found (%d, %d, expected %d)", one, n, nmat))
	}
	for i := 0; i < nmat; i++ {
		w.materialHashes = append(w.materialHashes, le(tail+8+4*i))
	}
	if q <= tail {
		w.middle = d[q:tail]
	}
	return w
}

// pxDjbLower is djb_lower: h = h*33 ^ c from 5381 over the lower-cased name.
func pxDjbLower(text string) uint32 {
	h := uint32(5381)
	for _, r := range strings.ToLower(text) {
		h = (h * 33) ^ uint32(byte(r))
	}
	return h
}

func cf(v float64) any {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "Inf"
	}
	if math.IsInf(v, -1) {
		return "-Inf"
	}
	return cleanFloat9(v)
}

func cfList(v []float64) []any {
	out := make([]any, len(v))
	for i, x := range v {
		out[i] = cf(x)
	}
	return out
}

func f3s(v [3]float64) []float64 { return []float64{v[0], v[1], v[2]} }

// pxExporter walks one packfile's bodies and builds the GLB and the shape descriptions.
type pxExporter struct {
	p           *havok.Packfile
	t           *pxTests
	name        string
	b           *pxGlb
	meshCache   map[int]int
	hasGeometry bool
	triangles   int
}

func (e *pxExporter) mesh(key int, name string, positions []pt, tris [][3]int, hasTris bool, mode int, extras *glb.Obj) int {
	if m, ok := e.meshCache[key]; ok {
		return m
	}
	flat := make([]float64, 0, 3*len(positions))
	for _, p := range positions {
		flat = append(flat, p[0], p[1], p[2])
	}
	lo, hi := pxAabb(positions)
	pos := e.b.accessor(pxF32s(flat), glb.FLOAT, "VEC3", len(positions), lo, hi, glb.ARRAY_BUFFER)
	prim := glb.NewObj("attributes", glb.NewObj("POSITION", pos), "mode", mode)
	if hasTris {
		idx := make([]byte, 0, 12*len(tris))
		for _, t := range tris {
			for _, i := range t {
				idx = append(idx, byte(i), byte(i>>8), byte(i>>16), byte(i>>24))
			}
		}
		prim.Set("indices", e.b.accessor(idx, glb.UINT32, "SCALAR", 3*len(tris), nil, nil, glb.ELEMENT_ARRAY_BUFFER))
		e.triangles += len(tris)
	}
	m := e.b.mesh(name, []any{prim}, extras)
	e.meshCache[key] = m
	e.hasGeometry = true
	return m
}

func (e *pxExporter) checkAabb(dst *[]errVal, points []pt, center, half [3]float64) {
	lo, hi := pxAabb(points)
	err := 0.0
	for k := 0; k < 3; k++ {
		a := math.Abs(lo[k] - (center[k] - half[k]))
		b := math.Abs(hi[k] - (center[k] + half[k]))
		m := a
		if b > a {
			m = b
		}
		if k == 0 || m > err {
			err = m
		}
	}
	*dst = append(*dst, errVal{err, e.name, true})
}

func pxMat(m [16]float64) []float64 { return m[:] }

// shape returns (node index, json description, points in this shape's space).
func (e *pxExporter) shape(o int) (int, *omap, []pt) {
	p := e.p
	s := p.ParseShape(o)
	c := s.Cls
	short := strings.TrimPrefix(c, "hkp")
	switch c {
	case "hkpMoppBvTreeShape":
		node, desc, pts := e.shape(s.Child)
		return node, om("cls", c, "mopp_bytes", s.MoppBytes, "mopp_origin", s.MoppOrigin, "child", desc), pts
	case "hkpListShape":
		var kids []int
		var descs []any
		var pts []pt
		for _, child := range s.Children {
			node, desc, cp := e.shape(child)
			kids = append(kids, node)
			descs = append(descs, desc)
			pts = append(pts, cp...)
		}
		if len(pts) > 0 {
			e.checkAabb(&e.t.listAabb, pts, s.AabbCenter, s.AabbHalf)
		}
		if descs == nil {
			descs = []any{}
		}
		return e.b.node(short, -1, nil, kids, nil),
			om("cls", c, "children", descs, "aabb_center", f3s(s.AabbCenter), "aabb_half", f3s(s.AabbHalf)), pts
	case "hkpConvexTranslateShape":
		node, desc, cp := e.shape(s.Child)
		t := s.Translation
		m := []any{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, t[0], t[1], t[2], 1}
		pts := make([]pt, len(cp))
		for i, q := range cp {
			pts[i] = pt{q[0] + t[0], q[1] + t[1], q[2] + t[2]}
		}
		return e.b.node(short, -1, m, []int{node}, nil),
			om("cls", c, "translation", f3s(t), "radius", s.Radius, "child", desc), pts
	case "hkpBoxShape":
		h := s.HalfExtents
		var pts []pt
		for _, x := range []float64{-1, 1} {
			for _, y := range []float64{-1, 1} {
				for _, z := range []float64{-1, 1} {
					pts = append(pts, pt{x * h[0], y * h[1], z * h[2]})
				}
			}
		}
		quads := [][4]int{{0, 1, 3, 2}, {4, 6, 7, 5}, {0, 4, 5, 1}, {2, 3, 7, 6}, {0, 2, 6, 4}, {1, 5, 7, 3}}
		var tris [][3]int
		for _, q := range quads {
			tris = append(tris, [3]int{q[0], q[1], q[2]}, [3]int{q[0], q[2], q[3]})
		}
		mesh := e.mesh(o, short, pts, tris, true, 4, glb.NewObj("convex_radius", s.Radius))
		return e.b.node(short, mesh, nil, nil, glb.NewObj("convex_radius", s.Radius)),
			om("cls", c, "half_extents", f3s(h), "radius", s.Radius), pts
	case "hkpCylinderShape":
		pts := cylinderPoints(s.A, s.B, s.Perp1, s.Perp2, s.CylRadius)
		x := glb.NewObj("convex_radius", s.Radius, "cylinder_radius", s.CylRadius)
		mesh := e.mesh(o, short, pts, cylinderTriangles(), true, 4, x)
		return e.b.node(short, mesh, nil, nil, x),
			om("cls", c, "a", f3s(s.A), "b", f3s(s.B), "cyl_radius", s.CylRadius, "radius", s.Radius), pts
	case "hkpCapsuleShape":
		pts := []pt{s.A, s.B}
		mesh := e.mesh(o, short, pts, nil, false, 1, glb.NewObj("capsule_radius", s.Radius))
		return e.b.node(short, mesh, nil, nil, glb.NewObj("capsule_radius", s.Radius)),
			om("cls", c, "a", f3s(s.A), "b", f3s(s.B), "radius", s.Radius), pts
	case "hkpConvexVerticesShape":
		verts := s.Vertices
		viol, first := 0.0, true
		for _, n := range s.Planes {
			for _, v := range verts {
				x := n[0]*v[0] + n[1]*v[1] + n[2]*v[2] + n[3]
				if first || x > viol {
					viol, first = x, false
				}
			}
		}
		e.t.convexViol = append(e.t.convexViol, errVal{viol, e.name, true})
		e.checkAabb(&e.t.convexAabb, verts, s.AabbCenter, s.AabbHalf)
		tris, off, ok := pxHull(verts)
		e.t.convexTotal = append(e.t.convexTotal, 1)
		var mesh int
		if !ok {
			e.t.flat = append(e.t.flat, 1)
			var ft [][3]int
			if len(verts) >= 3 {
				ft = pxFlatPolygon(verts)
			}
			if ft == nil {
				e.t.collinear = append(e.t.collinear, 1)
			}
			mode := 0
			if ft != nil {
				mode = 4
			}
			mesh = e.mesh(o, short, verts, ft, ft != nil, mode, glb.NewObj("convex_radius", s.Radius, "user_data", s.UserData, "flat", true))
		} else {
			e.t.offHull = append(e.t.offHull, len(off))
			used := map[int]bool{}
			for _, f := range tris {
				for _, j := range f {
					used[j] = true
				}
			}
			gap, gfirst := 0.0, true
			for _, n := range s.Planes {
				mn, mfirst := 0.0, true
				for i := range used {
					v := math.Abs(n[0]*verts[i][0] + n[1]*verts[i][1] + n[2]*verts[i][2] + n[3])
					if mfirst || v < mn {
						mn, mfirst = v, false
					}
				}
				if gfirst || mn > gap {
					gap, gfirst = mn, false
				}
			}
			e.t.gap = append(e.t.gap, errVal{gap, e.name, true})
			mesh = e.mesh(o, short, verts, tris, true, 4, glb.NewObj("convex_radius", s.Radius, "user_data", s.UserData))
		}
		planes := make([]any, len(s.Planes))
		for i, q := range s.Planes {
			planes[i] = cfList(q[:])
		}
		vs := make([]any, len(verts))
		for i, q := range verts {
			vs[i] = cfList(q[:])
		}
		desc := om("cls", c, "radius", s.Radius, "user_data", s.UserData, "num_vertices", len(verts), "planes", planes,
			"vertices", vs, "aabb_center", f3s(s.AabbCenter), "aabb_half", f3s(s.AabbHalf))
		return e.b.node(short, mesh, nil, nil, glb.NewObj("convex_radius", s.Radius)), desc, append([]pt{}, verts...)
	case "hkpExtendedMeshShape", "hkpStorageExtendedMeshShape":
		return e.extended(s)
	}
	panic(fmt.Sprintf("unhandled %s", c))
}

func (e *pxExporter) extended(s *havok.Shape) (int, *omap, []pt) {
	p, c := e.p, s.Cls
	short := strings.TrimPrefix(c, "hkp")
	var kids []int
	var pts []pt
	type tc struct{ a, b int }
	var nonzero []tc
	for _, t := range s.TriSubparts {
		if t.NumTriangles != 0 {
			nonzero = append(nonzero, tc{int(t.NumTriangles), int(t.NumVertices)})
		}
	}
	var storages []havok.Storage
	for _, m := range s.MeshStorage {
		storages = append(storages, p.ParseStorage(m))
	}
	match := len(nonzero) == len(storages)
	if match {
		for i, m := range storages {
			if nonzero[i] != (tc{len(m.Indices16) / 4, len(m.Vertices)}) {
				match = false
			}
		}
	}
	if match {
		e.t.extMatch = append(e.t.extMatch, 1)
	} else {
		e.t.extMatch = append(e.t.extMatch, 0)
	}
	meshRows := []any{}
	for i, m := range storages {
		idx := m.Indices16
		var tris [][3]int
		for k := 0; k < len(idx); k += 4 {
			tris = append(tris, [3]int{idx[k], idx[k+1], idx[k+2]})
		}
		oor := 0
		for _, t := range tris {
			mx := t[0]
			for _, v := range t {
				if v > mx {
					mx = v
				}
			}
			if mx >= len(m.Vertices) {
				oor = 1
			}
		}
		e.t.idxOOR = append(e.t.idxOOR, oor)
		nz := 0
		for k := 0; k < len(idx); k += 4 {
			if idx[k+3] != 0 {
				nz = 1
			}
		}
		e.t.nonzero4 = append(e.t.nonzero4, nz)
		if len(tris) > 0 {
			mesh := e.mesh(m.Offset, fmt.Sprintf("subpart_%d", i), m.Vertices, tris, true, 4, nil)
			kids = append(kids, e.b.node(fmt.Sprintf("subpart_%d", i), mesh, nil, nil, nil))
			pts = append(pts, m.Vertices...)
		}
		var matIdx any
		if m.ArraySizes[4] != 0 {
			at, _ := p.StorageArrays(m.Offset)
			matIdx = p.U32(at[4])
		}
		meshRows = append(meshRows, om("vertices", len(m.Vertices), "triangles", len(tris), "array_sizes", m.ArraySizes[:], "material_index", matIdx))
	}
	instances := []any{}
	for i, sub := range s.ShapeSubparts {
		m := havok.QuatMatrix(sub.Quat, [3]float64{sub.Trans[0], sub.Trans[1], sub.Trans[2]})
		if len(sub.Children) == 0 {
			instances = append(instances, om("index", i, "children", []any{}, "quat", sub.Quat[:], "trans", sub.Trans[:]))
			continue
		}
		var nodeKids []int
		childRows := []any{}
		for _, child := range sub.Children {
			node, desc, cp := e.shape(child)
			nodeKids = append(nodeKids, node)
			ud, _ := desc.get("user_data")
			cls, _ := desc.get("cls")
			childRows = append(childRows, om("cls", cls, "offset", child, "user_data", ud))
			for _, q := range cp {
				pts = append(pts, havok.Apply(&m, q))
			}
		}
		kids = append(kids, e.b.node(fmt.Sprintf("instance_%d", i), -1, pxMat(m), nodeKids, nil))
		instances = append(instances, om("index", i, "children", childRows, "quat", sub.Quat[:], "trans", sub.Trans[:], "first_key", sub.FirstKey))
	}
	if len(pts) > 0 {
		e.checkAabb(&e.t.extAabb, pts, s.AabbCenter, s.AabbHalf)
	}
	desc := om("cls", c, "aabb_center", f3s(s.AabbCenter), "aabb_half", f3s(s.AabbHalf), "num_child_shapes", s.NumChildren,
		"mesh_subparts", meshRows, "shape_instances", instances)
	return e.b.node(short, -1, nil, kids, nil), desc, pts
}

// pxLeafAabbs is leaf_aabbs: stored or computed boxes of a shape's leaves.
func pxLeafAabbs(p *havok.Packfile, o int, out *[][2][3]float64) {
	s := p.ParseShape(o)
	switch s.Cls {
	case "hkpMoppBvTreeShape":
		pxLeafAabbs(p, s.Child, out)
	case "hkpListShape":
		for _, child := range s.Children {
			pxLeafAabbs(p, child, out)
		}
	case "hkpConvexTranslateShape":
		var inner [][2][3]float64
		pxLeafAabbs(p, s.Child, &inner)
		t := s.Translation
		for _, b := range inner {
			var r [2][3]float64
			for k := 0; k < 3; k++ {
				r[0][k], r[1][k] = b[0][k]+t[k], b[1][k]+t[k]
			}
			*out = append(*out, r)
		}
	case "hkpConvexVerticesShape":
		ce, ha, r := s.AabbCenter, s.AabbHalf, s.Radius
		for _, grow := range []float64{0.0, r} {
			var b [2][3]float64
			for k := 0; k < 3; k++ {
				b[0][k], b[1][k] = ce[k]-ha[k]-grow, ce[k]+ha[k]+grow
			}
			*out = append(*out, b)
		}
	case "hkpCylinderShape":
		pts := cylinderPoints(s.A, s.B, s.Perp1, s.Perp2, s.CylRadius)
		lo, hi := pxAabb(pts)
		var b [2][3]float64
		for k := 0; k < 3; k++ {
			b[0][k], b[1][k] = lo[k]-s.Radius, hi[k]+s.Radius
		}
		*out = append(*out, b)
	case "hkpBoxShape":
		ha, r := s.HalfExtents, s.Radius
		for _, grow := range []float64{0.0, r} {
			var b [2][3]float64
			for k := 0; k < 3; k++ {
				b[0][k], b[1][k] = -ha[k]-grow, ha[k]+grow
			}
			*out = append(*out, b)
		}
	case "hkpExtendedMeshShape", "hkpStorageExtendedMeshShape":
		ce, ha := s.AabbCenter, s.AabbHalf
		var b [2][3]float64
		for k := 0; k < 3; k++ {
			b[0][k], b[1][k] = ce[k]-ha[k], ce[k]+ha[k]
		}
		*out = append(*out, b)
		for _, m := range s.MeshStorage {
			v := p.ParseStorage(m).Vertices
			if len(v) > 0 {
				lo, hi := pxAabb(v)
				*out = append(*out, [2][3]float64{{lo[0], lo[1], lo[2]}, {hi[0], hi[1], hi[2]}})
			}
		}
	}
}

// ---- DBX JSON (written by step 1)

type pxNode struct {
	Attrs    map[string]string `json:"attrs"`
	Children []*pxNode         `json:"children"`
	Text     *string           `json:"text"`
	Float32  []float64         `json:"float32"`
	Int32    []int             `json:"int32"`
}

type pxDoc struct {
	Tree []*pxNode `json:"tree"`
}

func pxLoadDbx(root, gamePath string) *pxDoc {
	path := filepath.Join(root, "dbx", filepath.FromSlash(treeRel(strings.TrimSuffix(gamePath, ".res"))+".dbx.json"))
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var d pxDoc
	if err := json.Unmarshal(b, &d); err != nil {
		panic(err)
	}
	return &d
}

func pxFields(inst *pxNode) map[string]*pxNode {
	out := map[string]*pxNode{}
	for _, c := range inst.Children {
		if n, ok := c.Attrs["name"]; ok {
			out[n] = c
		}
	}
	return out
}

func pxReadPartInfo(root, gamePath string) (names, mapping []*string, ok bool) {
	doc := pxLoadDbx(root, gamePath)
	if doc == nil {
		return nil, nil, false
	}
	inst := doc.Tree[0].Children[0]
	fields := pxFields(inst)
	pi, has := fields["PartInfoDatas"]
	if !has {
		return nil, nil, false
	}
	names = []*string{}
	for _, row := range pi.Children {
		var t *string
		for _, f := range row.Children {
			if f.Attrs["name"] == "Name" {
				t = f.Text
				break
			}
		}
		names = append(names, t)
	}
	mapping = []*string{}
	if mm, has := fields["MaterialMappings"]; has {
		for _, c := range mm.Children {
			mapping = append(mapping, c.Text)
		}
	}
	return names, mapping, true
}

type pxComposite struct {
	transforms [][]float64
	enums      []int
	assets     []string
}

func pxReadComposite(root, gamePath string) *pxComposite {
	doc := pxLoadDbx(root, gamePath)
	if doc == nil {
		return nil
	}
	inst := doc.Tree[0].Children[0]
	if inst.Attrs["type"] != "Physics.CompositeHavokAsset" {
		return nil
	}
	fields := pxFields(inst)
	tr, enums, assets := fields["Transforms"], fields["Enums"], fields["Assets"]
	if tr == nil || enums == nil || assets == nil {
		panic("composite fields missing")
	}
	c := &pxComposite{enums: enums.Int32}
	for i := 0; i < len(tr.Float32); i += 16 {
		end := i + 16
		if end > len(tr.Float32) {
			end = len(tr.Float32)
		}
		c.transforms = append(c.transforms, tr.Float32[i:end])
	}
	for _, a := range assets.Children {
		ref := a.Attrs["ref"]
		if i := strings.LastIndex(ref, "/"); i >= 0 {
			ref = ref[:i]
		} else {
			ref = ""
		}
		c.assets = append(c.assets, ref)
	}
	return c
}

// pxStorageCounts is storage_counts: (vertices, triangles) of the triangle meshes under a body's shape, or ok false.
func pxStorageCounts(p *havok.Packfile, shape int) (v, t int, ok bool) {
	s := p.ParseShape(shape)
	for s.Cls == "hkpMoppBvTreeShape" {
		s = p.ParseShape(s.Child)
	}
	if s.Cls != "hkpStorageExtendedMeshShape" {
		return 0, 0, false
	}
	for _, m := range s.MeshStorage {
		r := p.ParseStorage(m)
		v += len(r.Vertices)
		t += len(r.Indices16) / 4
	}
	return v, t, true
}

func pxBodyName(info havok.BodyInfo) string {
	if info.Name == nil {
		return "\x00none"
	}
	return *info.Name
}

func pxTestComposite(st *store, p *havok.Packfile, comp *pxComposite, w *pxWrapper, name string) *omap {
	var body = -1
	for _, o := range p.OfClass("hkpRigidBody") {
		if pxBodyName(p.BodyInfo(o)) == "collisionBody" {
			body = o
			break
		}
	}
	if body < 0 {
		panic("StopIteration")
	}
	top := p.ParseShape(p.BodyInfo(body).Shape)
	ext := p.ParseShape(top.Child)
	subs := ext.ShapeSubparts
	var full []int
	for i, s := range subs {
		if len(s.Children) > 0 {
			full = append(full, i)
		}
	}
	var details []int
	for _, o := range p.OfClass("hkpRigidBody") {
		if pxBodyName(p.BodyInfo(o)) == "detail" {
			details = append(details, o)
		}
	}
	distinct := []string{}
	seen := map[string]bool{}
	for _, a := range comp.assets {
		if !seen[a] {
			seen[a] = true
			distinct = append(distinct, a)
		}
	}
	if w == nil {
		panic("'NoneType' object is not subscriptable")
	}
	partSet := map[uint32]bool{}
	for _, h := range w.partIDs {
		partSet[h] = true
	}
	containsAll := true
	for _, e := range comp.enums {
		if !partSet[uint32(e)] {
			containsAll = false
		}
	}
	var firstEnum, firstPart any
	if len(comp.enums) > 0 {
		firstEnum = comp.enums[0]
	}
	if len(w.partIDs) > 0 {
		firstPart = w.partIDs[0]
	}
	res := om("asset", name, "instances_dbx", len(comp.transforms), "shape_subparts", len(subs), "non_empty_subparts", len(full),
		"detail_bodies", len(details), "distinct_assets", len(distinct), "wrapper_part_ids", len(w.partIDs), "wrapper_aabbs", len(w.aabbs),
		"first_enum", firstEnum, "first_part_id", firstPart, "part_ids_contain_all_enums", containsAll)
	links := []any{}
	matched := 0
	if len(distinct) == len(details) {
		for i, asset := range distinct {
			ov, ot, ook := pxStorageCounts(p, p.BodyInfo(details[i]).Shape)
			var hit any
			key := asset + ".res"
			if st.has(key) {
				d, err := st.read(key)
				if err != nil {
					panic(err)
				}
				q, err := havok.Open(d, bytes.Index(d, []byte(havok.Magic)))
				if err != nil {
					panic(err)
				}
				for _, b := range q.OfClass("hkpRigidBody") {
					info := q.BodyInfo(b)
					v, t, ok := pxStorageCounts(q, info.Shape)
					if ok == ook && v == ov && t == ot {
						if info.Name != nil {
							hit = *info.Name
							matched++
						}
						break
					}
				}
			}
			var counts any
			if ook {
				counts = []int{ov, ot}
			}
			links = append(links, om("asset", asset, "detail_counts", counts, "same_counts_as_asset_body", hit))
		}
	}
	res.set("detail_bodies_matching_asset_body_counts", matched)
	res.set("detail_links", links)
	if len(full) == len(comp.transforms) {
		var errs, errsT []float64
		for n, i := range full {
			m := comp.transforms[n]
			q := havok.QuatMatrix(subs[i].Quat, [3]float64{subs[i].Trans[0], subs[i].Trans[1], subs[i].Trans[2]})
			errsT = append(errsT, pxDist(q[12:15], m[12:15]))
			mx := 0.0
			for k, idx := range []int{0, 1, 2, 4, 5, 6, 8, 9, 10} {
				if v := math.Abs(q[idx] - m[idx]); k == 0 || v > mx {
					mx = v
				}
			}
			errs = append(errs, mx)
		}
		mx := func(v []float64) float64 {
			r := v[0]
			for _, x := range v {
				if x > r {
					r = x
				}
			}
			return r
		}
		res.set("subpart_vs_dbx_translation_err_max", mx(errsT))
		res.set("subpart_vs_dbx_rotation_err_max", mx(errs))
		lo, hi := 0.0, 0.0
		for i, m := range comp.transforms {
			sc := math.Sqrt(0 + m[0]*m[0] + m[1]*m[1] + m[2]*m[2])
			if i == 0 || sc < lo {
				lo = sc
			}
			if i == 0 || sc > hi {
				hi = sc
			}
		}
		res.set("dbx_axis0_length_range", []float64{lo, hi})
	}
	return res
}

func pxSummary(vals []errVal) *omap {
	if len(vals) == 0 {
		return om("n", 0)
	}
	v := append([]errVal{}, vals...)
	sort.SliceStable(v, func(i, j int) bool {
		if v[i].e != v[j].e {
			return v[i].e < v[j].e
		}
		return v[i].name < v[j].name
	})
	n := len(v)
	worst := []any{}
	from := n - 5
	if from < 0 {
		from = 0
	}
	for i := n - 1; i >= from; i-- {
		if v[i].tuple {
			worst = append(worst, []any{v[i].e, v[i].name})
		}
	}
	return om("n", n, "median", v[n/2].e, "p95", v[int(float64(n)*0.95)].e, "max", v[n-1].e, "worst", worst)
}

func pxIntSummary(v []int) *omap {
	s := 0
	for _, x := range v {
		s += x
	}
	return om("n", len(v), "sum", s)
}

type pxMeshCmp struct {
	e    float64
	name string
}

// pxScanPayloads is scan_all_payloads: the packfile magic in every winning entry, counted by type.
func pxScanPayloads(st *store) (*omap, error) {
	n := len(st.all)
	hit := make([]bool, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	next := make(chan int, 64)
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			magic := []byte(havok.Magic)
			for i := range next {
				d, err := st.read(st.all[i].Name)
				if err != nil {
					errs[i] = err
					continue
				}
				hit[i] = bytes.Contains(d, magic)
			}
		}()
	}
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
	byType := newCounterMap()
	for i, e := range st.all {
		if errs[i] != nil {
			return nil, errs[i]
		}
		if hit[i] {
			byType.add(e.Type)
		}
	}
	return om("entries_scanned", n, "entries_with_magic_by_type", byType.omap()), nil
}

func runPhysics(game, mapName, out string) error {
	start := time.Now()
	nc, err := newCtx(game, mapName, out)
	if err != nil {
		return err
	}
	st, root := nc.st, nc.root
	dir := filepath.Join(root, "physics")
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	t := &pxTests{}
	var index []any
	var matOrder []uint32
	matNames := map[uint32][]*string{}
	var composites []any
	ws := struct {
		pass                                                            int
		fail                                                            []any
		aabbBody, aabbTotal, idsEq, entries, partCountEq, partHashOK    int
		partHashTotal, mappingEq, mappingTotal, matHashOK, matHashTotal int
		aabbSub, aabbLeaf                                               int
	}{fail: []any{}}
	meshCmpOrder := []string{}
	meshCmp := map[string][]pxMeshCmp{}
	classes := newCounterMap()

	entries := st.ofType("HavokPhysicsData", "RagdollResource")
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	for _, entry := range entries {
		name := entry.Name
		func() {
			defer func() {
				if r := recover(); r != nil {
					msg := fmt.Sprint(r)
					ws.fail = append(ws.fail, name+": "+msg)
					fmt.Fprintf(os.Stderr, "physics: %s failed: %s\n", name, msg)
				}
			}()
			d, err := st.read(name)
			if err != nil {
				panic(err)
			}
			magic := []byte(havok.Magic)
			base := bytes.Index(d, magic)
			if base < 0 {
				panic("no packfile magic")
			}
			if bytes.Index(d[base+8:], magic) >= 0 {
				panic("second packfile")
			}
			p, err := havok.Open(d, base)
			if err != nil {
				panic(err)
			}
			if p.End != len(d) {
				panic("packfile does not end at end of payload")
			}
			objCounts := newCounterMap()
			for _, o := range p.VirtOrder {
				classes.add(p.Virt[o])
				objCounts.add(p.Virt[o])
			}
			type mat struct {
				name    *string
				id      uint32
				hash    uint32
				hasHash bool
			}
			var mats []*mat
			for _, o := range p.OfClass("HavokMaterial") {
				m := &mat{id: p.U32(o + 4)}
				if at := p.Ptr(o); at >= 0 {
					s := p.Cstr(at)
					m.name = &s
				}
				mats = append(mats, m)
			}
			var wrapper *pxWrapper
			if base != 0 {
				wrapper = pxParseWrapper(d, base, len(mats))
				ws.entries++
				if len(wrapper.partIDs) == len(wrapper.aabbs) {
					ws.idsEq++
				}
				for i, h := range wrapper.materialHashes {
					if i >= len(mats) {
						break
					}
					mats[i].hash, mats[i].hasHash = h, true
					if _, ok := matNames[h]; !ok {
						matOrder = append(matOrder, h)
					}
					found := false
					for _, x := range matNames[h] {
						if (x == nil && mats[i].name == nil) || (x != nil && mats[i].name != nil && *x == *mats[i].name) {
							found = true
						}
					}
					if !found {
						matNames[h] = append(matNames[h], mats[i].name)
					}
				}
				ws.pass++
			}
			ex := &pxExporter{p: p, t: t, name: name, b: newPxGlb(glb.NewObj("source", "Havok packfile collision", "units", "game units, as stored")), meshCache: map[int]int{}}
			var roots []int
			var bodies []any
			type box struct {
				name   *string
				lo, hi []float64
			}
			var allBoxes []box
			for _, o := range p.OfClass("hkpRigidBody") {
				info := p.BodyInfo(o)
				m := info.Matrix
				m[3], m[7], m[11], m[15] = 0.0, 0.0, 0.0, 1.0
				axes := [3][3]float64{{m[0], m[1], m[2]}, {m[4], m[5], m[6]}, {m[8], m[9], m[10]}}
				ov, ofirst := 0.0, true
				for i := 0; i < 3; i++ {
					for j := 0; j < 3; j++ {
						s := 0.0
						for k := 0; k < 3; k++ {
							s += axes[i][k] * axes[j][k]
						}
						eye := 0.0
						if i == j {
							eye = 1.0
						}
						if v := math.Abs(s - eye); ofirst || v > ov {
							ov, ofirst = v, false
						}
					}
				}
				t.ortho = append(t.ortho, errVal{e: ov})
				node, desc, pts := ex.shape(info.Shape)
				bn := "None"
				if info.Name != nil {
					bn = *info.Name
				}
				wrap := ex.b.node(fmt.Sprintf("body_%d_%s", len(bodies), bn), -1, pxMat(m), []int{node}, glb.NewObj("body", nameOrNil(info.Name)))
				roots = append(roots, wrap)
				cm := make([]any, 16)
				for i, v := range m {
					cm[i] = cf(v)
				}
				row := om("name", nameOrNil(info.Name), "offset", o, "matrix", cm, "shape", desc)
				if len(pts) > 0 {
					world := make([]pt, len(pts))
					for i, q := range pts {
						world[i] = havok.Apply(&m, q)
					}
					lo, hi := pxAabb(world)
					row.set("points_aabb", om("min", lo, "max", hi))
					allBoxes = append(allBoxes, box{info.Name, lo, hi})
				}
				bodies = append(bodies, row)
			}
			stem := strings.TrimSuffix(name, ".res")
			var outputs []any
			jsonRel := "physics/" + treeRel(stem) + ".json"
			if ex.hasGeometry {
				ex.b.scene(roots)
				glbRel := "physics/" + treeRel(stem) + ".glb"
				if err := writeFileMk(filepath.Join(root, filepath.FromSlash(glbRel)), ex.b.bytes()); err != nil {
					panic(err)
				}
				outputs = append(outputs, glbRel)
			}
			secNames := make([]string, len(p.Sections))
			for i, s := range p.Sections {
				secNames[i] = s.Name
			}
			matRows := make([]any, len(mats))
			for i, m := range mats {
				r := om("name", nameOrNil(m.name), "id", m.id)
				if m.hasHash {
					r.set("hash", m.hash)
				}
				matRows[i] = r
			}
			doc := om("game_path", name, "type", entry.Type,
				"packfile", om("offset", base, "version", p.Version, "sections", secNames, "object_counts", objCounts.omap()),
				"materials", matRows, "bodies", bodies)
			if bodies == nil {
				doc.set("bodies", []any{})
			}
			var wdoc *omap
			if wrapper != nil {
				vec3 := make([]any, len(wrapper.vec3))
				for i, q := range wrapper.vec3 {
					vec3[i] = cfList(q[:])
				}
				aabbs := make([]any, len(wrapper.aabbs))
				for i, q := range wrapper.aabbs {
					aabbs[i] = cfList(q[:])
				}
				var hex any
				if len(wrapper.middle) < 8192 {
					hex = fmt.Sprintf("%x", wrapper.middle)
				}
				wdoc = om("part_ids", wrapper.partIDs, "vec3", vec3, "aabbs", aabbs, "material_hashes", wrapper.materialHashes,
					"middle_uninterpreted_hex", hex, "middle_length", len(wrapper.middle))
				doc.set("wrapper", wdoc)
				var subBoxes [][2][3]float64
				for _, o := range p.OfClass("hkpStorageExtendedMeshShapeMeshSubpartStorage") {
					if v := p.ParseStorage(o).Vertices; len(v) > 0 {
						lo, hi := pxAabb(v)
						subBoxes = append(subBoxes, [2][3]float64{{lo[0], lo[1], lo[2]}, {hi[0], hi[1], hi[2]}})
					}
				}
				var leafBoxes [][2][3]float64
				for _, o := range p.OfClass("hkpConvexVerticesShape") {
					pxLeafAabbs(p, o, &leafBoxes)
				}
				for _, o := range p.OfClass("hkpRigidBody") {
					pxLeafAabbs(p, p.BodyInfo(o).Shape, &leafBoxes)
				}
				near := func(box [6]float64, b [2][3]float64, tol float64) bool {
					m := 0.0
					for k := 0; k < 3; k++ {
						a, c := math.Abs(box[k]-b[0][k]), math.Abs(box[3+k]-b[1][k])
						if c > a {
							a = c
						}
						if k == 0 || a > m {
							m = a
						}
					}
					return m < tol
				}
				for _, bx := range wrapper.aabbs {
					ws.aabbTotal++
					for _, b := range subBoxes {
						if near(bx, b, 1e-3) {
							ws.aabbSub++
							break
						}
					}
					for _, b := range leafBoxes {
						if near(bx, b, 2e-3) {
							ws.aabbLeaf++
							break
						}
					}
					for _, bb := range allBoxes {
						ma, mb := 0.0, 0.0
						for k := 0; k < 3; k++ {
							if v := math.Abs(bx[k] - bb.lo[k]); v > ma {
								ma = v
							}
							if v := math.Abs(bx[3+k] - bb.hi[k]); v > mb {
								mb = v
							}
						}
						m := ma
						if mb > m {
							m = mb
						}
						if m < pxEpsAabb {
							ws.aabbBody++
							break
						}
					}
				}
			}
			if names, mapping, ok := pxReadPartInfo(root, name); ok && wrapper != nil {
				pn := make([]any, len(names))
				for i, n := range names {
					pn[i] = nameOrNil(n)
				}
				wdoc.set("part_names", pn)
				if len(names) == len(wrapper.partIDs) {
					ws.partCountEq++
					for i, n := range names {
						if n == nil {
							panic("'NoneType' object has no attribute 'lower'")
						}
						if pxDjbLower(*n) == wrapper.partIDs[i] {
							ws.partHashOK++
						}
					}
					ws.partHashTotal += len(names)
				}
				eq := len(mapping) == len(mats)
				if eq {
					for i := range mapping {
						if (mapping[i] == nil) != (mats[i].name == nil) || (mapping[i] != nil && *mapping[i] != *mats[i].name) {
							eq = false
						}
					}
				}
				if eq {
					ws.mappingEq++
				}
				ws.mappingTotal++
			}
			for _, m := range mats {
				if m.hasHash {
					ws.matHashTotal++
				}
				nm := ""
				if m.name != nil {
					nm = *m.name
				}
				if m.hasHash && m.hash == pxDjbLower(nm) {
					ws.matHashOK++
				}
			}
			comp := pxReadComposite(root, name)
			if comp != nil {
				res := pxTestComposite(st, p, comp, wrapper, name)
				composites = append(composites, res)
				insts := make([]any, len(comp.enums))
				for i := range comp.enums {
					insts[i] = om("enum", comp.enums[i], "asset", comp.assets[i], "transform", cfList(comp.transforms[i]))
				}
				if len(comp.enums) != len(comp.assets) || len(comp.enums) != len(comp.transforms) {
					n := len(comp.enums)
					if len(comp.assets) < n {
						n = len(comp.assets)
					}
					if len(comp.transforms) < n {
						n = len(comp.transforms)
					}
					insts = insts[:0]
					for i := 0; i < n; i++ {
						insts = append(insts, om("enum", comp.enums[i], "asset", comp.assets[i], "transform", cfList(comp.transforms[i])))
					}
				}
				doc.set("composite", om("instances", insts, "test", res))
			}
			if err := writeFileMk(filepath.Join(root, filepath.FromSlash(jsonRel)), pyDump(doc, false)); err != nil {
				panic(err)
			}
			outputs = append(outputs, jsonRel)
			if comp == nil && entry.Type == "HavokPhysicsData" && len(allBoxes) > 0 {
				func() {
					defer func() {
						if r := recover(); r != nil {
							k := "<mesh read failed>"
							if _, ok := meshCmp[k]; !ok {
								meshCmpOrder = append(meshCmpOrder, k)
							}
							meshCmp[k] = append(meshCmp[k], pxMeshCmp{0.0, fmt.Sprintf("%s: %v", name, r)})
						}
					}()
					blo, bhi, ok := lod0Bounds(st, stem)
					if !ok {
						return
					}
					for _, bx := range allBoxes {
						diag := pxDist(blo, bhi)
						if diag == 0 {
							diag = 1.0
						}
						mx := 0.0
						for k := 0; k < 3; k++ {
							a, c := math.Abs(bx.lo[k]-blo[k]), math.Abs(bx.hi[k]-bhi[k])
							if c > a {
								a = c
							}
							if k == 0 || a > mx {
								mx = a
							}
						}
						key := "null"
						if bx.name != nil {
							key = *bx.name
						}
						if _, ok := meshCmp[key]; !ok {
							meshCmpOrder = append(meshCmpOrder, key)
						}
						meshCmp[key] = append(meshCmp[key], pxMeshCmp{mx / diag, name})
					}
				}()
			}
			matNamesOut := make([]any, len(mats))
			for i, m := range mats {
				matNamesOut[i] = nameOrNil(m.name)
			}
			if outputs == nil {
				outputs = []any{}
			}
			index = append(index, om("game_path", name, "type", entry.Type, "bodies", len(bodies), "triangles", ex.triangles,
				"materials", matNamesOut, "outputs", outputs))
		}()
	}

	tests := newOmap()
	errTests := []struct {
		key  string
		vals []errVal
	}{{"list_aabb_err", t.listAabb}, {"convex_plane_violation", t.convexViol}, {"convex_aabb_err", t.convexAabb}}
	for _, e := range errTests {
		tests.set(e.key, pxSummary(e.vals))
	}
	tests.set("convex_total", pxIntSummary(t.convexTotal))
	tests.set("convex_flat_no_hull", pxIntSummary(t.flat))
	tests.set("convex_collinear_points_only", pxIntSummary(t.collinear))
	tests.set("convex_vertices_off_hull", pxIntSummary(t.offHull))
	tests.set("convex_plane_to_hull_gap_err", pxSummary(t.gap))
	tests.set("ext_subparts_match_storage", pxIntSummary(t.extMatch))
	tests.set("mesh_index_out_of_range", pxIntSummary(t.idxOOR))
	tests.set("mesh_4th_index_nonzero", pxIntSummary(t.nonzero4))
	tests.set("ext_aabb_err", pxSummary(t.extAabb))
	tests.set("orthonormal_err", pxSummary(t.ortho))
	tests.set("wrapper", om("wrapper_pass", ws.pass, "wrapper_fail", ws.fail, "aabb_equal_to_any_body", ws.aabbBody, "aabb_total", ws.aabbTotal,
		"ids_equal_aabb_count", ws.idsEq, "entries", ws.entries, "part_count_equal", ws.partCountEq, "part_hash_ok", ws.partHashOK,
		"part_hash_total", ws.partHashTotal, "mapping_equal", ws.mappingEq, "mapping_total", ws.mappingTotal, "material_hash_ok", ws.matHashOK,
		"material_hash_total", ws.matHashTotal, "aabb_equal_to_any_subpart", ws.aabbSub, "aabb_equal_to_any_leaf", ws.aabbLeaf))
	scan, err := pxScanPayloads(st)
	if err != nil {
		return err
	}
	tests.set("packfile_magic_scan", scan)
	if composites == nil {
		composites = []any{}
	}
	tests.set("composites", composites)
	single := true
	for _, v := range matNames {
		if len(v) != 1 {
			single = false
		}
	}
	tests.set("material_hash_to_single_name", single)
	tests.set("materials_distinct", len(matOrder))
	tests.set("object_counts_all_files", classes.omap())
	meshSummary := newOmap()
	for _, k := range meshCmpOrder {
		v := meshCmp[k]
		sort.SliceStable(v, func(i, j int) bool {
			if v[i].e != v[j].e {
				return v[i].e < v[j].e
			}
			return v[i].name < v[j].name
		})
		n := len(v)
		under := 0
		for _, x := range v {
			if x.e < 0.05 {
				under++
			}
		}
		meshSummary.set(k, om("n", n, "median", v[n/2].e, "p90", v[int(float64(n)*0.9)].e, "max", v[n-1].e, "worst", v[n-1].name, "under_5pct", under))
	}
	tests.set("body_aabb_vs_lod0_mesh_aabb_err_over_diagonal", meshSummary)
	hashes := newOmap()
	for _, h := range matOrder {
		var names []string
		for _, n := range matNames[h] {
			if n == nil {
				names = append(names, "None")
			} else {
				names = append(names, *n)
			}
		}
		sort.Strings(names)
		hashes.set(fmt.Sprintf("%08x", h), names[0])
	}
	if index == nil {
		index = []any{}
	}
	idx := om("tests", tests, "material_hashes", hashes, "entries", index)
	if err := writeFileMk(filepath.Join(dir, "index.json"), pyDump(idx, true)); err != nil {
		return err
	}
	fmt.Printf("physics: %d entries, %d failed, %.1fs\n", len(entries), len(ws.fail), time.Since(start).Seconds())
	if len(ws.fail) > 0 {
		return fmt.Errorf("%d entries failed", len(ws.fail))
	}
	return nil
}

func nameOrNil(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

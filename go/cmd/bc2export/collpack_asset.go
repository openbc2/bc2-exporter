package main

// One physics asset of the collision pack: raw Havok packfile (internal/havok) + dbx part table -> up to three bodies
// h / c / e as triangle meshes with a BVH (port of processAsset / convexHull / flatPolygon / boxGeometry of scripts/lib).
// Every product is wrapped in float64() so that no fused multiply-add can change a result on any architecture.

import (
	"bytes"
	"math"
	"sort"
	"strings"

	"bc2export/internal/havok"
)

const (
	cpFlagHull   = 1 << 24
	cpFlagBox    = 1 << 25
	cpFlagShrunk = 1 << 26
	cpFlagFlat   = 1 << 27
	cpFlagNoPart = 1 << 28
	cpHullGap    = 0.01
)

var cpRoles = []string{"h", "c", "e"}

// cpNameHash: h = h * 33 ^ c from 5381 over the lower-cased latin-1 name.
func cpNameHash(text string) uint32 {
	h := uint32(5381)
	for _, r := range strings.ToLower(text) {
		h = (h * 33) ^ uint32(r&0xff)
	}
	return h
}

type cpSubpart struct {
	part, material int
	flags          uint32
	radius         float32
}

type cpMesh struct {
	vertices []float32
	indices  []uint32
	triSub   []uint16
	subparts []cpSubpart
	bvh      *cpBvh
	aabb     [6]float32
}

type cpLeaf struct {
	kind           string // mesh, convex, box, capsule, shape-instances
	vertices       []float32
	indices        []uint32
	material, part int
	points         [][3]float64
	planes         [][4]float64
	halfExtents    [3]float64
	radius         float64
	userData       uint32
	translated     bool
}

type cpBody struct {
	name   string
	matrix [16]float64
	leaves []cpLeaf
}

type cpRaw struct {
	nMaterials     int
	partIDs        []uint32
	aabbs          [][6]float64
	materialHashes []uint32
	hasWrapper     bool
	bodies         []cpBody
}

// cpReadAssetRes decodes a raw *_Havok.res payload; errors panic.
func cpReadAssetRes(d []byte) *cpRaw {
	magic := []byte(havok.Magic)
	base := bytes.Index(d, magic)
	if base < 0 {
		cpFail("no packfile magic")
	}
	if bytes.Index(d[base+8:], magic) >= 0 {
		cpFail("second packfile")
	}
	p, err := havok.Open(d, base)
	if err != nil {
		panic(err)
	}
	if p.End != len(d) {
		cpFail("packfile does not end at end of payload")
	}
	r := &cpRaw{nMaterials: len(p.OfClass("HavokMaterial"))}
	if base != 0 {
		w := pxParseWrapper(d, base, r.nMaterials)
		r.hasWrapper = true
		r.partIDs, r.aabbs, r.materialHashes = w.partIDs, w.aabbs, w.materialHashes
	}
	for _, o := range p.OfClass("hkpRigidBody") {
		info := p.BodyInfo(o)
		b := cpBody{matrix: info.Matrix, name: "\x00null"}
		if info.Name != nil {
			b.name = *info.Name
		}
		b.leaves = cpDecodeBody(p, info.Shape)
		r.bodies = append(r.bodies, b)
	}
	return r
}

func cpDecodeBody(p *havok.Packfile, shape int) []cpLeaf {
	var leaves []cpLeaf
	seen := map[int]bool{}
	var walk func(o int, translated bool)
	walk = func(o int, translated bool) {
		if seen[o] && !translated {
			cpFail("shape 0x%x reached twice", o)
		}
		seen[o] = true
		s := p.ParseShape(o)
		switch s.Cls {
		case "hkpMoppBvTreeShape":
			walk(s.Child, translated)
		case "hkpListShape":
			for _, ch := range s.Children {
				walk(ch, translated)
			}
		case "hkpConvexTranslateShape":
			if translated {
				cpFail("nested ConvexTranslate")
			}
			walk(s.Child, true)
		case "hkpBoxShape":
			leaves = append(leaves, cpLeaf{kind: "box", halfExtents: s.HalfExtents, radius: s.Radius, userData: s.UserData, translated: translated})
		case "hkpConvexVerticesShape":
			pts := make([][3]float64, len(s.Vertices))
			copy(pts, s.Vertices)
			leaves = append(leaves, cpLeaf{kind: "convex", points: pts, planes: s.Planes, radius: s.Radius, userData: s.UserData, translated: translated})
		case "hkpCylinderShape":
			// a convex hull of the cylinder core (two rings) with the shape's convex radius, no stored planes
			leaves = append(leaves, cpLeaf{kind: "convex", points: cylinderPoints(s.A, s.B, s.Perp1, s.Perp2, s.CylRadius), radius: s.Radius, userData: s.UserData, translated: translated})
		case "hkpCapsuleShape":
			leaves = append(leaves, cpLeaf{kind: "capsule"})
		case "hkpStorageExtendedMeshShape", "hkpExtendedMeshShape":
			if translated {
				cpFail("translated mesh")
			}
			if s.Cls != "hkpStorageExtendedMeshShape" {
				cpFail("hkpExtendedMeshShape without storage")
			}
			// raw triangle subpart records: the part index at +0x20 exists only in the raw packfile
			triAt := p.Ptr(o + 0x50)
			var parts []int
			for i, t := range s.TriSubparts {
				if t.NumTriangles > 0 {
					parts = append(parts, int(p.U32(triAt+i*64+0x20)))
				}
			}
			if len(parts) != len(s.MeshStorage) {
				cpFail("subparts %d != storages %d", len(parts), len(s.MeshStorage))
			}
			k := 0
			for i, t := range s.TriSubparts {
				if t.NumTriangles == 0 {
					continue
				}
				st := p.ParseStorage(s.MeshStorage[k])
				at, n := p.StorageArrays(s.MeshStorage[k])
				if n[1]%4 != 0 {
					cpFail("index array length %d is not a multiple of 4", n[1])
				}
				nt := n[1] / 4
				if nt != int(t.NumTriangles) || len(st.Vertices) != int(t.NumVertices) {
					cpFail("subpart %d: storage counts differ from the subpart record", i)
				}
				if n[4] != 1 {
					cpFail("subpart %d: no single material entry", i)
				}
				lf := cpLeaf{kind: "mesh", material: int(p.U32(at[4])), part: parts[k]}
				lf.vertices = make([]float32, 0, len(st.Vertices)*3)
				for _, v := range st.Vertices {
					lf.vertices = append(lf.vertices, float32(v[0]), float32(v[1]), float32(v[2]))
				}
				lf.indices = make([]uint32, nt*3)
				for ti := 0; ti < nt; ti++ {
					for c := 0; c < 3; c++ {
						lf.indices[ti*3+c] = uint32(st.Indices16[ti*4+c])
					}
				}
				leaves = append(leaves, lf)
				k++
			}
			for _, ss := range s.ShapeSubparts {
				if len(ss.Children) > 0 {
					leaves = append(leaves, cpLeaf{kind: "shape-instances"})
					break
				}
			}
		default:
			cpFail("unhandled shape class %s", s.Cls)
		}
	}
	walk(shape, false)
	return leaves
}

// ---- hull (hull.js) -------------------------------------------------------------------------------------------

type cpV = [3]float64

func cpSubV(a, b cpV) cpV { return cpV{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func cpCrossV(a, b cpV) cpV {
	return cpV{float64(a[1]*b[2]) - float64(a[2]*b[1]), float64(a[2]*b[0]) - float64(a[0]*b[2]), float64(a[0]*b[1]) - float64(a[1]*b[0])}
}
func cpDotV(a, b cpV) float64 {
	return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2])
}

func cpConvexHull(verts []cpV) (faces [][3]int, ok bool) {
	const eps = 1e-6
	n := len(verts)
	side := func(t [3]int, p cpV) float64 {
		return cpDotV(cpCrossV(cpSubV(verts[t[1]], verts[t[0]]), cpSubV(verts[t[2]], verts[t[0]])), cpSubV(p, verts[t[0]]))
	}
	if n < 4 {
		return nil, false
	}
	span := 0.0
	for k := 0; k < 3; k++ {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, v := range verts {
			if v[k] < lo {
				lo = v[k]
			}
			if v[k] > hi {
				hi = v[k]
			}
		}
		if hi-lo > span {
			span = hi - lo
		}
	}
	if span == 0 {
		span = 1
	}
	tol := eps * span * span * span
	argmax := func(f func(i int) float64) int {
		best, bv := 0, math.Inf(-1)
		for i := 0; i < n; i++ {
			if v := f(i); v > bv {
				bv, best = v, i
			}
		}
		return best
	}
	a := 0
	b := argmax(func(i int) float64 { d := cpSubV(verts[i], verts[a]); return cpDotV(d, d) })
	ab := cpSubV(verts[b], verts[a])
	c := argmax(func(i int) float64 { x := cpCrossV(ab, cpSubV(verts[i], verts[a])); return cpDotV(x, x) })
	d := argmax(func(i int) float64 { return math.Abs(side([3]int{a, b, c}, verts[i])) })
	sd := side([3]int{a, b, c}, verts[d])
	if math.Abs(sd) <= tol {
		return nil, false
	}
	if sd > 0 {
		faces = [][3]int{{a, c, b}, {a, b, d}, {b, c, d}, {c, a, d}}
	} else {
		faces = [][3]int{{a, b, c}, {a, d, b}, {b, d, c}, {c, d, a}}
	}
	for i := 0; i < n; i++ {
		if i == a || i == b || i == c || i == d {
			continue
		}
		visible := make([]bool, len(faces))
		anyVis := false
		for fi, f := range faces {
			if side(f, verts[i]) > tol {
				visible[fi] = true
				anyVis = true
			}
		}
		if !anyVis {
			continue
		}
		var keys [][2]int
		have := map[[2]int]bool{}
		for fi, f := range faces {
			if !visible[fi] {
				continue
			}
			for _, e := range [][2]int{{f[0], f[1]}, {f[1], f[2]}, {f[2], f[0]}} {
				if !have[e] {
					have[e] = true
					keys = append(keys, e)
				}
			}
		}
		kept := faces[:0:0]
		for fi, f := range faces {
			if !visible[fi] {
				kept = append(kept, f)
			}
		}
		faces = kept
		for _, e := range keys {
			if !have[[2]int{e[1], e[0]}] {
				faces = append(faces, [3]int{e[0], e[1], i})
			}
		}
	}
	return faces, true
}

// cpFlatPolygon: fan over the 2D hull, one winding; nil if collinear.
func cpFlatPolygon(verts []cpV) [][3]int {
	var span [3]float64
	for k := 0; k < 3; k++ {
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, v := range verts {
			lo, hi = math.Min(lo, v[k]), math.Max(hi, v[k])
		}
		span[k] = hi - lo
	}
	drop := 0
	for k := 1; k < 3; k++ {
		if span[k] < span[drop] {
			drop = k
		}
	}
	var uv []int
	for k := 0; k < 3; k++ {
		if k != drop {
			uv = append(uv, k)
		}
	}
	u, v := uv[0], uv[1]
	order := make([]int, len(verts))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(x, y int) bool {
		i, j := order[x], order[y]
		if verts[i][u] != verts[j][u] {
			return verts[i][u] < verts[j][u]
		}
		if verts[i][v] != verts[j][v] {
			return verts[i][v] < verts[j][v]
		}
		return i < j
	})
	turn := func(a, b, c int) float64 {
		return float64((verts[b][u]-verts[a][u])*(verts[c][v]-verts[a][v])) - float64((verts[b][v]-verts[a][v])*(verts[c][u]-verts[a][u]))
	}
	var lower, upper []int
	for _, i := range order {
		for len(lower) >= 2 && turn(lower[len(lower)-2], lower[len(lower)-1], i) <= 0 {
			lower = lower[:len(lower)-1]
		}
		lower = append(lower, i)
	}
	for k := len(order) - 1; k >= 0; k-- {
		i := order[k]
		for len(upper) >= 2 && turn(upper[len(upper)-2], upper[len(upper)-1], i) <= 0 {
			upper = upper[:len(upper)-1]
		}
		upper = append(upper, i)
	}
	ring := append(append([]int{}, lower[:len(lower)-1]...), upper[:len(upper)-1]...)
	if len(ring) < 3 {
		return nil
	}
	var tris [][3]int
	for k := 1; k < len(ring)-1; k++ {
		tris = append(tris, [3]int{ring[0], ring[k], ring[k+1]})
	}
	return tris
}

func cpBoxGeometry(h [3]float64) ([]cpV, [][3]int) {
	var pts []cpV
	for _, x := range []float64{-1, 1} {
		for _, y := range []float64{-1, 1} {
			for _, z := range []float64{-1, 1} {
				pts = append(pts, cpV{x * h[0], y * h[1], z * h[2]})
			}
		}
	}
	quads := [][4]int{{0, 1, 3, 2}, {4, 6, 7, 5}, {0, 4, 5, 1}, {2, 3, 7, 6}, {0, 2, 6, 4}, {1, 5, 7, 3}}
	var tris [][3]int
	for _, q := range quads {
		tris = append(tris, [3]int{q[0], q[1], q[2]}, [3]int{q[0], q[2], q[3]})
	}
	return pts, tris
}

// cpConvexGeometry: triangles, flat, gap, violation.
func cpConvexGeometry(points []cpV, planes [][4]float64) (tris [][3]int, flat bool, gap, violation float64) {
	violation = math.Inf(-1)
	for _, n := range planes {
		for _, v := range points {
			s := float64(n[0]*v[0]) + float64(n[1]*v[1]) + float64(n[2]*v[2]) + n[3]
			if s > violation {
				violation = s
			}
		}
	}
	if len(planes) == 0 {
		violation = 0
	}
	if faces, ok := cpConvexHull(points); ok {
		used := map[int]bool{}
		for _, f := range faces {
			for _, i := range f {
				used[i] = true
			}
		}
		for _, n := range planes {
			m := math.Inf(1)
			for i := range used {
				v := points[i]
				s := math.Abs(float64(n[0]*v[0]) + float64(n[1]*v[1]) + float64(n[2]*v[2]) + n[3])
				if s < m {
					m = s
				}
			}
			if m > gap {
				gap = m
			}
		}
		return faces, false, gap, violation
	}
	if len(points) >= 3 {
		tris = cpFlatPolygon(points)
	}
	return tris, true, 0, violation
}

// ---- asset ----------------------------------------------------------------------------------------------------

type cpState struct {
	comp   string
	health float64
	mesh   string
}

type cpAsset struct {
	path       string
	idx        int
	partNames  []string
	partMat    []int
	partIDs    []uint32
	meshes     map[string]*cpMesh
	blueprints []string
	entityType []string
	initialOn  []bool
	states     [][]cpState
}

type cpCtx struct {
	shrunk       map[string]bool
	planesBad    map[string]float64
	planesBadOrd []string
}

func cpApplyMatrix(m *[16]float64, x, y, z float64) [3]float64 {
	return [3]float64{
		float64(m[0]*x) + float64(m[4]*y) + float64(m[8]*z) + m[12],
		float64(m[1]*x) + float64(m[5]*y) + float64(m[9]*z) + m[13],
		float64(m[2]*x) + float64(m[6]*y) + float64(m[10]*z) + m[14],
	}
}

func cpProcessAsset(src *cpSources, path string, byHash map[uint32]int, ctx *cpCtx) *cpAsset {
	rawB, ok := src.find("raw/" + path + ".res")
	if !ok {
		cpFail("%s: raw .res missing", path)
	}
	r := cpReadAssetRes(rawB)
	if !r.hasWrapper {
		cpFail("%s: no wrapper header", path)
	}
	dbxB, ok := src.find("dbx/" + path + ".dbx.json")
	if !ok {
		cpFail("%s: Havok dbx missing", path)
	}
	hv := cpIndexPartition(dbxB)
	if hv.primary.attr("type") != "Physics.HavokAsset" {
		cpFail("%s: dbx is not a HavokAsset", path)
	}
	infos, _ := hv.primary.items("PartInfoDatas")
	a := &cpAsset{path: path, meshes: map[string]*cpMesh{}}
	var partMatNames []string
	for _, c := range infos {
		a.partNames = append(a.partNames, c.mustText("Name"))
		partMatNames = append(partMatNames, c.mustText("MaterialName"))
	}
	if len(a.partNames) < 1 || len(r.partIDs) != len(a.partNames) {
		cpFail("%s: %d wrapper parts vs %d dbx parts", path, len(r.partIDs), len(a.partNames))
	}
	for i, n := range a.partNames {
		if cpNameHash(n) != r.partIDs[i] {
			cpFail("%s: part %s id differs from the name hash", path, n)
		}
	}
	a.partIDs = r.partIDs
	if len(r.aabbs) != len(a.partNames) {
		cpFail("%s: %d part boxes vs %d parts", path, len(r.aabbs), len(a.partNames))
	}
	matIndex := make([]int, r.nMaterials)
	for i := range matIndex {
		gi, ok := byHash[r.materialHashes[i]]
		if !ok {
			cpFail("%s: material %d does not resolve to a Materials_Win32 row", path, i)
		}
		matIndex[i] = gi
	}
	for i, n := range partMatNames {
		gi, ok := byHash[cpNameHash(n)]
		if !ok {
			cpFail("%s: part %s material %s does not resolve", path, a.partNames[i], n)
		}
		a.partMat = append(a.partMat, gi)
	}
	seenRole := map[string]bool{}
	for _, b := range r.bodies {
		if seenRole[b.name] {
			cpFail("%s: duplicate body names", path)
		}
		seenRole[b.name] = true
		known := false
		for _, ro := range cpRoles {
			known = known || ro == b.name
		}
		if !known {
			cpFail("%s: unknown body role %q", path, b.name)
		}
	}
	for _, body := range r.bodies {
		role := body.name
		if len(body.leaves) == 0 {
			cpFail("%s: body %s has no shapes", path, role)
		}
		m := body.matrix
		m[3], m[7], m[11], m[15] = 0, 0, 0, 1
		identity := true
		for i, v := range m {
			want := 0.0
			if i%5 == 0 {
				want = 1
			}
			if v != want {
				identity = false
			}
		}
		if !identity {
			for i := 0; i < 3; i++ {
				for j := i; j < 3; j++ {
					dp := float64(m[i*4]*m[j*4]) + float64(m[i*4+1]*m[j*4+1]) + float64(m[i*4+2]*m[j*4+2])
					want := 0.0
					if i == j {
						want = 1
					}
					if math.Abs(dp-want) > 1e-5 {
						cpFail("%s: body %s matrix is not orthonormal", path, role)
					}
				}
			}
		}
		var pos []float32
		var tri, tsub []int
		var subs []cpSubpart
		vcount := 0
		pushPoint := func(x, y, z float64) {
			if identity {
				pos = append(pos, float32(x), float32(y), float32(z))
			} else {
				q := cpApplyMatrix(&m, x, y, z)
				pos = append(pos, float32(q[0]), float32(q[1]), float32(q[2]))
			}
		}
		for _, lf := range body.leaves {
			if lf.kind == "shape-instances" || lf.kind == "capsule" {
				cpFail("%s: body %s contains %s (not supported)", path, role, lf.kind)
			}
			sIdx := len(subs)
			if sIdx > 0xfffe {
				cpFail("%s: too many subparts", path)
			}
			if lf.kind == "mesh" {
				if lf.part >= len(a.partNames) {
					cpFail("%s: body %s: part index %d >= %d", path, role, lf.part, len(a.partNames))
				}
				if lf.material >= r.nMaterials {
					cpFail("%s: body %s: material index %d >= %d", path, role, lf.material, r.nMaterials)
				}
				part := lf.part
				var flags uint32
				if role == "c" {
					part = 0
					flags = cpFlagNoPart
				}
				nv := len(lf.vertices) / 3
				for i := 0; i < nv; i++ {
					pushPoint(float64(lf.vertices[i*3]), float64(lf.vertices[i*3+1]), float64(lf.vertices[i*3+2]))
				}
				nt := len(lf.indices) / 3
				for t := 0; t < nt; t++ {
					for k := 0; k < 3; k++ {
						v := int(lf.indices[t*3+k])
						if v >= nv {
							cpFail("%s: body %s: vertex index %d >= %d", path, role, v, nv)
						}
						tri = append(tri, vcount+v)
					}
					tsub = append(tsub, sIdx)
				}
				subs = append(subs, cpSubpart{part: part, material: matIndex[lf.material], flags: flags})
				vcount += nv
				continue
			}
			if lf.translated {
				cpFail("%s: translated convex shape not supported", path)
			}
			if lf.userData>>28 != 0 || int(lf.userData) >= len(a.partNames) {
				cpFail("%s: body %s convex user_data %x is not a part index", path, role, lf.userData)
			}
			part := int(lf.userData)
			var pts []cpV
			var tris [][3]int
			var flags uint32
			if lf.kind == "box" {
				pts, tris = cpBoxGeometry(lf.halfExtents)
				flags = cpFlagBox
			} else {
				pts = lf.points
				var flat bool
				var gap, violation float64
				tris, flat, gap, violation = cpConvexGeometry(lf.points, lf.planes)
				if len(tris) == 0 {
					cpFail("%s: body %s convex shape has no triangulation", path, role)
				}
				if gap > cpHullGap {
					if violation <= -(lf.radius - 1e-3) {
						flags |= cpFlagShrunk
						ctx.shrunk[path] = true
					} else {
						cpFail("%s: body %s convex hull gap %v m above limit and not explained by the convex radius (violation %v)", path, role, gap, violation)
					}
				} else if violation > 1e-4 {
					bx := r.aabbs[part]
					for k := 0; k < 3; k++ {
						lo, hi := math.Inf(1), math.Inf(-1)
						for _, q := range lf.points {
							lo, hi = math.Min(lo, q[k]), math.Max(hi, q[k])
						}
						if math.Abs(lo-lf.radius-bx[k]) > 1e-4 || math.Abs(hi+lf.radius-bx[k+3]) > 1e-4 {
							cpFail("%s: body %s convex points lie outside a stored plane by %v m", path, role, violation)
						}
					}
					old, had := ctx.planesBad[path]
					if !had {
						ctx.planesBadOrd = append(ctx.planesBadOrd, path)
					}
					ctx.planesBad[path] = math.Max(old, violation)
				}
				if flat {
					flags |= cpFlagFlat
				}
				flags |= cpFlagHull
			}
			for _, q := range pts {
				pushPoint(q[0], q[1], q[2])
			}
			for _, t := range tris {
				for _, v := range t {
					tri = append(tri, vcount+v)
				}
				tsub = append(tsub, sIdx)
			}
			subs = append(subs, cpSubpart{part: part, material: a.partMat[part], flags: flags, radius: float32(lf.radius)})
			vcount += len(pts)
		}
		if len(tri)/3 < 1 {
			cpFail("%s: body %s has no triangles", path, role)
		}
		a.meshes[role] = cpFinishMesh(pos, tri, tsub, subs)
	}
	return a
}

// cpFinishMesh builds the BVH over the triangles and stores them in leaf order.
func cpFinishMesh(verts []float32, tri, tsub []int, subs []cpSubpart) *cpMesh {
	nt := len(tri) / 3
	boxes := make([]float64, nt*6)
	for t := 0; t < nt; t++ {
		for k := 0; k < 3; k++ {
			a, b, c := float64(verts[tri[t*3]*3+k]), float64(verts[tri[t*3+1]*3+k]), float64(verts[tri[t*3+2]*3+k])
			boxes[t*6+k] = math.Min(a, math.Min(b, c))
			boxes[t*6+3+k] = math.Max(a, math.Max(b, c))
		}
	}
	bvh := cpBuildBvh(boxes, nt, 4)
	m := &cpMesh{vertices: verts, subparts: subs, bvh: bvh, indices: make([]uint32, nt*3), triSub: make([]uint16, nt)}
	for i := 0; i < nt; i++ {
		t := int(bvh.order[i])
		for k := 0; k < 3; k++ {
			m.indices[i*3+k] = uint32(tri[t*3+k])
		}
		if tsub != nil {
			m.triSub[i] = uint16(tsub[t])
		}
	}
	m.aabb = cpVertexBounds(verts)
	return m
}

func cpVertexBounds(verts []float32) [6]float32 {
	inf := float32(math.Inf(1))
	lo, hi := [3]float32{inf, inf, inf}, [3]float32{-inf, -inf, -inf}
	for i := 0; i+2 < len(verts); i += 3 {
		for k := 0; k < 3; k++ {
			if verts[i+k] < lo[k] {
				lo[k] = verts[i+k]
			}
			if verts[i+k] > hi[k] {
				hi[k] = verts[i+k]
			}
		}
	}
	return [6]float32{lo[0], lo[1], lo[2], hi[0], hi[1], hi[2]}
}

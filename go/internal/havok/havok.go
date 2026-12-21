// Package havok reads Havok 5.5.0 binary packfiles (32-bit little endian) and walks the collision shapes of BC2's
// HavokPhysicsData payloads. It follows export_tools/havok_pf.py. The files carry no reflection data, so
// the class offsets were read off this game's files. Malformed data panics (the Python reader raised); callers recover.
package havok

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

// Magic starts every packfile.
const Magic = "W\xe0\xe0W\x10\xc0\xc0\x10"

var le = binary.LittleEndian

// Error is a malformed-file error (a ValueError of the Python reader).
type Error string

func (e Error) Error() string { return string(e) }

func fail(format string, a ...any) { panic(Error(fmt.Sprintf(format, a...))) }

// Section is one section header: name and the seven u32 values after it.
type Section struct {
	Name string
	V    [7]uint32
}

// Packfile is one parsed packfile inside a payload.
type Packfile struct {
	D        []byte
	Base     int
	Version  string
	Sections []Section
	End      int // payload offset where the packfile ends
	start    int // absolute offset of the data section
	local    map[int]int
	glob     map[int]int
	// Virt maps data offset -> class name; VirtOrder lists the offsets in the order of the file's fixup rows.
	Virt      map[int]string
	VirtOrder []int
}

func readTable(d []byte, start, end, width int) [][]uint32 {
	var rows [][]uint32
	for o := start; o < end-width*4+1; o += width * 4 {
		row := make([]uint32, width)
		for i := range row {
			row[i] = le.Uint32(d[o+4*i:])
		}
		if row[0] == 0xFFFFFFFF {
			break
		}
		rows = append(rows, row)
	}
	return rows
}

func nul(d []byte, from int) int {
	i := bytes.IndexByte(d[from:], 0)
	if i < 0 {
		fail("substring not found")
	}
	return from + i
}

// Open parses the packfile that starts at base.
func Open(d []byte, base int) (p *Packfile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(Error); ok {
				err = e
				return
			}
			err = fmt.Errorf("%v", r)
		}
	}()
	p = &Packfile{D: d, Base: base}
	if base < 0 || base+8 > len(d) || string(d[base:base+8]) != Magic {
		fail("no packfile magic")
	}
	lay := d[base+16 : base+20]
	if lay[0] != 4 || lay[1] != 1 || lay[2] != 0 || lay[3] != 1 {
		fail("layout rules %v", lay)
	}
	numSections := int(le.Uint32(d[base+20:]))
	contents := int(le.Uint32(d[base+24:]))
	p.Version = cstrLatin1(d[base+40 : base+56])
	pos := base + 64
	for i := 0; i < numSections; i++ {
		s := Section{Name: cstrLatin1(d[pos : pos+20])}
		for k := range s.V {
			s.V[k] = le.Uint32(d[pos+20+4*k:])
		}
		p.Sections = append(p.Sections, s)
		pos += 48
	}
	cnIdx := -1
	for i, s := range p.Sections {
		if s.Name == "__classnames__" {
			cnIdx = i
		}
	}
	if cnIdx < 0 {
		fail("no __classnames__")
	}
	cnStart := base + int(p.Sections[cnIdx].V[0])
	end := 0
	for _, s := range p.Sections {
		if e := int(s.V[0]) + int(s.V[6]); e > end {
			end = e
		}
	}
	p.End = base + end
	if contents >= len(p.Sections) {
		fail("contents section out of range")
	}
	data := p.Sections[contents]
	if data.Name != "__data__" {
		fail("contents section is %s", data.Name)
	}
	p.start = base + int(data.V[0])
	local, glob, virt, exports := int(data.V[1]), int(data.V[2]), int(data.V[3]), int(data.V[4])
	s := p.start
	p.local = map[int]int{}
	for _, r := range readTable(d, s+local, s+glob, 2) {
		p.local[int(r[0])] = int(r[1])
	}
	p.glob = map[int]int{}
	for _, r := range readTable(d, s+glob, s+virt, 3) {
		if int(r[1]) != contents {
			fail("global fixup to another section")
		}
		p.glob[int(r[0])] = int(r[2])
	}
	p.Virt = map[int]string{}
	for _, r := range readTable(d, s+virt, s+exports, 3) {
		at := cnStart + int(r[2])
		name := Latin1(d[at:nul(d, at)])
		a := int(r[0])
		if _, ok := p.Virt[a]; !ok {
			p.VirtOrder = append(p.VirtOrder, a)
		}
		p.Virt[a] = name
	}
	return p, nil
}

func cstrLatin1(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return Latin1(b)
}

// Latin1 decodes bytes as latin-1.
func Latin1(b []byte) string {
	for _, c := range b {
		if c >= 0x80 {
			r := make([]rune, len(b))
			for i, c := range b {
				r[i] = rune(c)
			}
			return string(r)
		}
	}
	return string(b)
}

func (p *Packfile) U32(o int) uint32 { return le.Uint32(p.D[p.start+o:]) }

func (p *Packfile) U16s(o, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = int(le.Uint16(p.D[p.start+o+2*i:]))
	}
	return out
}

// F reads n little-endian float32 values as float64.
func (p *Packfile) F(o, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = float64(math.Float32frombits(le.Uint32(p.D[p.start+o+4*i:])))
	}
	return out
}

// F1 reads one float32.
func (p *Packfile) F1(o int) float64 {
	return float64(math.Float32frombits(le.Uint32(p.D[p.start+o:])))
}

func (p *Packfile) f3(o int) [3]float64 { return [3]float64{p.F1(o), p.F1(o + 4), p.F1(o + 8)} }

// Ptr is the target of a pointer slot, or -1 when the slot has no fixup.
func (p *Packfile) Ptr(o int) int {
	if v, ok := p.glob[o]; ok {
		return v
	}
	if v, ok := p.local[o]; ok {
		return v
	}
	return -1
}

func (p *Packfile) mustPtr(o int) int {
	v := p.Ptr(o)
	if v < 0 {
		fail("no pointer at %#x", o)
	}
	return v
}

// Array is an hkArray: pointer (or -1) and size.
func (p *Packfile) Array(o int) (int, int) { return p.Ptr(o), int(p.U32(o + 4)) }

// Cstr is the zero-terminated latin-1 string at a data offset.
func (p *Packfile) Cstr(o int) string {
	a := p.start + o
	return Latin1(p.D[a:nul(p.D, a)])
}

// OfClass lists the sorted data offsets of objects of these classes.
func (p *Packfile) OfClass(names ...string) []int {
	var out []int
	for o, c := range p.Virt {
		for _, n := range names {
			if c == n {
				out = append(out, o)
				break
			}
		}
	}
	sort.Ints(out)
	return out
}

// QuatMatrix is the column-major 4x4 of a quaternion (xyzw) and a translation.
func QuatMatrix(q [4]float64, t [3]float64) [16]float64 {
	x, y, z, w := q[0], q[1], q[2], q[3]
	return [16]float64{
		(1 - 2*(y*y+z*z)), 2 * (x*y + z*w), 2 * (x*z - y*w), 0.0,
		2 * (x*y - z*w), (1 - 2*(x*x+z*z)), 2 * (y*z + x*w), 0.0,
		2 * (x*z + y*w), 2 * (y*z - x*w), (1 - 2*(x*x+y*y)), 0.0,
		t[0], t[1], t[2], 1.0}
}

// Apply transforms a point by a column-major matrix.
func Apply(m *[16]float64, p [3]float64) [3]float64 {
	return [3]float64{
		float64(p[0]*m[0]) + float64(p[1]*m[4]) + float64(p[2]*m[8]) + m[12],
		float64(p[0]*m[1]) + float64(p[1]*m[5]) + float64(p[2]*m[9]) + m[13],
		float64(p[0]*m[2]) + float64(p[1]*m[6]) + float64(p[2]*m[10]) + m[14]}
}

// BodyInfo is one hkpRigidBody. Mass and UnitInertia are populated for a vehicle hull
// with finite mass properties. Fixed hulls have zero inverse mass and inertia.
type BodyInfo struct {
	Offset      int
	Name        *string
	Shape       int
	Matrix      [16]float64
	Mass        float64
	UnitInertia [3]float64
}

func (p *Packfile) BodyInfo(o int) BodyInfo {
	b := BodyInfo{Offset: o, Shape: p.Ptr(o + 0x10)}
	if at := p.Ptr(o + 0x70); at >= 0 {
		s := p.Cstr(at)
		b.Name = &s
	}
	copy(b.Matrix[:], p.F(o+0xE0, 16))
	if b.Name != nil && *b.Name == "h" && p.Version == "Havok-5.5.0-r1" {
		// hkpRigidBody::inertiaAndMassInv is float32 XYZ at +0x190/+0x194/+0x198,
		// with inverse mass at +0x19C. BC2 stores the unit-mass tensor in its hull
		// assets and scales it at runtime (re:S2641).
		invInertia := p.f3(o + 0x190)
		invMass := p.F1(o + 0x19C)
		if invMass == 0 && invInertia == ([3]float64{}) {
			return b
		}
		for _, inv := range [4]float64{invInertia[0], invInertia[1], invInertia[2], invMass} {
			if !(inv > 0) || math.IsInf(inv, 1) {
				fail("invalid inverse mass or inertia on hull body at %#x", o)
			}
		}
		b.Mass = 1 / invMass
		for i, inv := range invInertia {
			b.UnitInertia[i] = 1 / inv
		}
	}
	return b
}

// StorageArrays are the six hkArrays of a mesh subpart storage: slots at +0x08, +0x14, ...
func (p *Packfile) StorageArrays(o int) (at [6]int, n [6]int) {
	for i := 0; i < 6; i++ {
		at[i], n[i] = p.Array(o + 0x08 + 12*i)
	}
	return
}

// Storage is one parsed hkpStorageExtendedMeshShapeMeshSubpartStorage.
type Storage struct {
	Offset     int
	Vertices   [][3]float64
	Indices16  []int
	ArraySizes [6]int
}

func (p *Packfile) ParseStorage(o int) Storage {
	at, n := p.StorageArrays(o)
	s := Storage{Offset: o, ArraySizes: n}
	for i := 0; i < n[0]; i++ {
		s.Vertices = append(s.Vertices, p.f3(at[0]+i*16))
	}
	if n[1] != 0 {
		s.Indices16 = p.U16s(at[1], n[1])
	}
	return s
}

// TriSub is a triangle subpart of an extended mesh.
type TriSub struct{ NumTriangles, VertexStride, NumVertices uint32 }

// ShapeSub is a shape subpart: child shapes with a placement.
type ShapeSub struct {
	Children []int
	FirstKey uint32
	Quat     [4]float64
	Trans    [4]float64
}

// Shape is one collision shape; only the fields of its class are set. Children are data offsets.
type Shape struct {
	Cls      string
	Offset   int
	UserData uint32
	// hkpMoppBvTreeShape
	Child      int
	MoppOrigin []float64
	MoppBytes  uint32
	// extended mesh shapes
	NumChildren   uint32
	TriSubparts   []TriSub
	ShapeSubparts []ShapeSub
	MeshStorage   []int
	// list shape
	Children []int
	// bounds (list, extended, convex vertices)
	AabbHalf, AabbCenter [3]float64
	// box, capsule, translate, convex
	Radius      float64
	HalfExtents [3]float64
	A, B        [3]float64
	Translation [3]float64
	Vertices    [][3]float64
	Planes      [][4]float64
	// cylinder (A, B = axis end points; Radius = convex radius, CylRadius = cylinder radius)
	CylRadius, CylBaseFactor float64
	Perp1, Perp2             [3]float64
}

// FourVectors turns transposed point blocks (x[4], y[4], z[4], 48 bytes each) into xyz points.
func (p *Packfile) fourVectors(target, blocks, count int) [][3]float64 {
	var pts [][3]float64
	for i := 0; i < blocks; i++ {
		v := p.F(target+i*48, 12)
		for k := 0; k < 4; k++ {
			pts = append(pts, [3]float64{v[k], v[4+k], v[8+k]})
		}
	}
	if count < len(pts) {
		pts = pts[:count]
	}
	return pts
}

// ParseShape reads one shape object.
func (p *Packfile) ParseShape(o int) *Shape {
	c, ok := p.Virt[o]
	if o < 0 || !ok {
		// Python: virt.get -> None, then the class chain raises "unhandled shape class None"
		if o < 0 {
			fail("unsupported operand type(s) for +: 'NoneType' and 'int'")
		}
		fail("unhandled shape class None at %#x", o)
	}
	s := &Shape{Cls: c, Offset: o, UserData: p.U32(o + 8)}
	switch c {
	case "hkpMoppBvTreeShape":
		code := p.mustPtr(o + 0x10)
		s.Child = p.Ptr(o + 0x34)
		s.MoppOrigin = p.F(code+0x10, 4)
		s.MoppBytes = p.U32(code + 0x24)
	case "hkpExtendedMeshShape", "hkpStorageExtendedMeshShape":
		s.AabbHalf = p.f3(o + 0x30)
		s.AabbCenter = p.f3(o + 0x40)
		s.NumChildren = p.U32(o + 0x18)
		triAt, triN := p.Ptr(o+0x50), int(p.U32(o+0x54))
		shapeAt, shapeN := p.Ptr(o+0x58), int(p.U32(o+0x5C))
		for i := 0; i < triN; i++ {
			q := triAt + i*64
			s.TriSubparts = append(s.TriSubparts, TriSub{p.U32(q + 0x10), p.U32(q + 0x18), p.U32(q + 0x1C)})
		}
		for i := 0; i < shapeN; i++ {
			q := shapeAt + i*64
			table, n := p.Ptr(q+0x10), int(p.U32(q+0x14))
			sub := ShapeSub{FirstKey: p.U32(q + 0x1C)}
			if n != 0 {
				sub.Children = make([]int, 0, n)
				for k := 0; k < n; k++ {
					sub.Children = append(sub.Children, p.Ptr(table+k*4))
				}
			}
			copy(sub.Quat[:], p.F(q+0x20, 4))
			copy(sub.Trans[:], p.F(q+0x30, 4))
			s.ShapeSubparts = append(s.ShapeSubparts, sub)
		}
		if c == "hkpStorageExtendedMeshShape" {
			at, n := p.Array(o + 0xC0)
			for i := 0; i < n; i++ {
				s.MeshStorage = append(s.MeshStorage, p.Ptr(at+i*4))
			}
		}
	case "hkpListShape":
		at, n := p.Array(o + 0x18)
		for i := 0; i < n; i++ {
			s.Children = append(s.Children, p.Ptr(at+i*16))
		}
		s.AabbHalf = p.f3(o + 0x30)
		s.AabbCenter = p.f3(o + 0x40)
	case "hkpBoxShape":
		s.Radius = p.F1(o + 0x10)
		s.HalfExtents = p.f3(o + 0x20)
	case "hkpCapsuleShape":
		s.Radius = p.F1(o + 0x10)
		s.A = p.f3(o + 0x20)
		s.B = p.f3(o + 0x30)
	case "hkpCylinderShape":
		// Havok 5.5 layout (confirmed on NAM_TirePile_Single_01: vertexA/B .w == cylRadius + convex radius):
		// hkpConvexShape.radius +0x10, cylRadius +0x14, baseRadiusFactorForHeightFieldCollisions +0x18,
		// vertexA +0x20, vertexB +0x30, perpendicular1 +0x40, perpendicular2 +0x50
		s.Radius = p.F1(o + 0x10)
		s.CylRadius = p.F1(o + 0x14)
		s.CylBaseFactor = p.F1(o + 0x18)
		s.A = p.f3(o + 0x20)
		s.B = p.f3(o + 0x30)
		s.Perp1 = p.f3(o + 0x40)
		s.Perp2 = p.f3(o + 0x50)
	case "hkpConvexTranslateShape":
		s.Radius = p.F1(o + 0x10)
		s.Child = p.Ptr(o + 0x18)
		s.Translation = p.f3(o + 0x20)
	case "hkpConvexVerticesShape":
		at, blocks := p.Array(o + 0x40)
		count := int(p.U32(o + 0x4C))
		planeAt, planes := p.Array(o + 0x50)
		s.Radius = p.F1(o + 0x10)
		s.AabbHalf = p.f3(o + 0x20)
		s.AabbCenter = p.f3(o + 0x30)
		s.Vertices = p.fourVectors(at, blocks, count)
		for i := 0; i < planes; i++ {
			f := p.F(planeAt+i*16, 4)
			s.Planes = append(s.Planes, [4]float64{f[0], f[1], f[2], f[3]})
		}
	default:
		fail("unhandled shape class %s at %#x", c, o)
	}
	return s
}

// Motion is the motion block of one hkpRigidBody as stored (Havok 5.5.0-r1 offsets, read off this game's files, re:S2642): what BodyInfo leaves out for bodies other than a vehicle hull.
type Motion struct {
	MotionType            uint8      // +0xd8
	InvInertia            [3]float64 // +0x190
	InvMass               float64    // +0x19c (0 = fixed)
	CenterOfMass          [3]float64 // centerOfMassLocal +0x160
	Friction, Restitution float64    // +0x84, +0x88
	LinearDamping         float64    // +0x184
	AngularDamping        float64    // +0x188
}

// Motion reads the motion block of the rigid body at o.
func (p *Packfile) Motion(o int) Motion {
	return Motion{MotionType: p.u8(o + 0xd8), InvInertia: p.f3(o + 0x190), InvMass: p.F1(o + 0x19c), CenterOfMass: p.f3(o + 0x160),
		Friction: p.F1(o + 0x84), Restitution: p.F1(o + 0x88), LinearDamping: p.F1(o + 0x184), AngularDamping: p.F1(o + 0x188)}
}

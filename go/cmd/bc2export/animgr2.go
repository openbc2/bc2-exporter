package main

// Granny2 (GR2 v7, 32-bit LE, uncompressed sections) reader: a port of export_tools/gr2.py for the anim step.
//
// The game's GrannyModel, GrannyAnimation and DeltaAnimation payloads are:
//   u32 10, [type-specific prefix, see g2SplitPrefix], u32 string count, count * (u16 length, bytes), u32 gr2 size, gr2 file.
// Strings in the GR2 (member names and string values) are indices into the prefix table.
//
// Tree values: *omap (dict), []any (list), g2Numeric (numeric array), g2Transform, string, int64, float64, nil.
// Errors are panics (Python raised exceptions); the caller recovers one per file.

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

var g2Magic = []byte{0x29, 0xde, 0x6c, 0xc0, 0xba, 0xa4, 0x53, 0x2b, 0x25, 0xf5, 0xb7, 0xa5, 0xf6, 0x66, 0xe2, 0xee}

const (
	g2Inline         = 1
	g2Reference      = 2
	g2RefToArray     = 3
	g2ArrayOfRefs    = 4
	g2VariantRef     = 5
	g2RefToVarArray  = 7
	g2String         = 8
	g2Transform_     = 9
	g2EmptyReference = 22
)

// g2Scalar: element code and width for the scalar member types 10..21.
var g2Scalars = map[int]struct {
	code byte
	w    int
}{10: {'f', 4}, 11: {'b', 1}, 12: {'B', 1}, 13: {'b', 1}, 14: {'B', 1}, 15: {'h', 2}, 16: {'H', 2}, 17: {'h', 2}, 18: {'H', 2}, 19: {'i', 4}, 20: {'I', 4}, 21: {'H', 2}}

var g2TypeNames = map[int]string{1: "Inline", 2: "Reference", 3: "ReferenceToArray", 4: "ArrayOfReferences", 5: "VariantReference", 7: "ReferenceToVariantArray", 8: "String", 9: "Transform",
	10: "Real32", 11: "Int8", 12: "UInt8", 13: "BinormalInt8", 14: "NormalUInt8", 15: "Int16", 16: "UInt16", 17: "BinormalInt16", 18: "NormalUInt16",
	19: "Int32", 20: "UInt32", 21: "Real16", 22: "EmptyReference"}

// g2Numeric is a numeric array with its Granny element type; float arrays (Real32) in f, integer arrays in i.
type g2Numeric struct {
	kind string
	f    []float64
	i    []int64
}

func (n g2Numeric) isFloat() bool { return n.kind == "Real32" }
func (n g2Numeric) length() int {
	if n.isFloat() {
		return len(n.f)
	}
	return len(n.i)
}
func (n g2Numeric) at(k int) float64 {
	if n.isFloat() {
		return n.f[k]
	}
	return float64(n.i[k])
}

type g2Transform struct {
	flags       int64
	position    [3]float64
	orientation [4]float64
	scaleShear  [9]float64
}

type g2Prefix struct {
	joints    []int
	intervals []g2Interval
	strings   []string
	gr2At     int
}

type g2Interval struct {
	id    int
	pairs [][2]float64
}

func le32(d []byte, o int) uint32 { return binary.LittleEndian.Uint32(d[o : o+4]) }
func le16(d []byte, o int) uint16 { return binary.LittleEndian.Uint16(d[o : o+2]) }
func lef(d []byte, o int) float64 { return float64(math.Float32frombits(le32(d, o))) }

// g2SplitPrefix: after u32 10: GrannyModel nothing; GrannyAnimation u32 m, m*(u32 id, u32 n, n*(f32,f32));
// DeltaAnimation u32 k, k*u32, then the same m table; then the string table and the GR2 size field.
func g2SplitPrefix(d []byte, resType string) *g2Prefix {
	if le32(d, 0) != 10 {
		panic("first u32 is not 10")
	}
	magicAt := bytes.Index(d, g2Magic)
	if magicAt < 0 {
		panic("no GR2 magic")
	}
	p := 4
	pre := &g2Prefix{}
	if resType == "DeltaAnimation" {
		k := int(le32(d, p))
		for i := 0; i < k; i++ {
			pre.joints = append(pre.joints, int(le32(d, p+4+4*i)))
		}
		p += 4 + 4*k
	}
	if resType == "GrannyAnimation" || resType == "DeltaAnimation" {
		m := int(le32(d, p))
		p += 4
		for i := 0; i < m; i++ {
			id, n := int(le32(d, p)), int(le32(d, p+4))
			row := g2Interval{id: id}
			for j := 0; j < n; j++ {
				row.pairs = append(row.pairs, [2]float64{lef(d, p+8+8*j), lef(d, p+12+8*j)})
			}
			pre.intervals = append(pre.intervals, row)
			p += 8 + 8*n
		}
	}
	count := int(le32(d, p))
	p += 4
	for i := 0; i < count; i++ {
		n := int(le16(d, p))
		b := d[p+2 : p+2+n]
		r := make([]rune, len(b))
		for k, c := range b { // latin-1
			r[k] = rune(c)
		}
		pre.strings = append(pre.strings, string(r))
		p += 2 + n
	}
	if p+4 != magicAt {
		panic(fmt.Sprintf("string table ends at %d, GR2 size field expected at %d", p, magicAt-4))
	}
	size := int(le32(d, p))
	if magicAt+size != len(d) {
		panic("GR2 size does not reach end of payload")
	}
	pre.gr2At = magicAt
	return pre
}

type g2Section struct {
	compression, offset, size, unpacked, align, first16, first8, relocOff, relocN, marshalOff, marshalN uint32
}

type g2Member struct {
	kind    int
	name    string
	child   int // file offset of the child type, or -1
	array   int
	extra   [3]int
	unknown uint32
}

type gr2File struct {
	d                      []byte
	strings                []string
	headersSize            uint32
	version, fileSize, crc uint32
	numSections            int
	rootType, root         [2]uint32
	tag                    uint32
	extraTags              [4]uint32
	stringCRC              uint32
	sections               []g2Section
	relocs                 map[int]int
	memberCache            map[int][]g2Member
	sizeCache              map[int]int
	covered                map[int]int
}

func newGr2(data []byte, strs []string) *gr2File {
	g := &gr2File{d: data, strings: strs}
	if !bytes.Equal(data[:16], g2Magic) {
		panic("bad magic")
	}
	g.headersSize = le32(data, 16)
	var info [16]uint32
	for i := range info {
		info[i] = le32(data, 32+4*i)
	}
	g.version, g.fileSize, g.crc = info[0], info[1], info[2]
	secOff := int(info[3])
	g.numSections = int(info[4])
	g.rootType = [2]uint32{info[5], info[6]}
	g.root = [2]uint32{info[7], info[8]}
	g.tag = info[9]
	copy(g.extraTags[:], info[10:14])
	g.stringCRC = info[14]
	if g.version != 7 || int(g.fileSize) != len(data) {
		panic(fmt.Sprintf("version %d size %d", g.version, g.fileSize))
	}
	for i := 0; i < g.numSections; i++ {
		o := 32 + secOff + i*44
		var row [11]uint32
		for k := range row {
			row[k] = le32(data, o+4*k)
		}
		s := g2Section{row[0], row[1], row[2], row[3], row[4], row[5], row[6], row[7], row[8], row[9], row[10]}
		if s.compression != 0 || s.size != s.unpacked {
			panic(fmt.Sprintf("section %d compression %d", i, s.compression))
		}
		g.sections = append(g.sections, s)
	}
	g.relocs = map[int]int{}
	for _, s := range g.sections {
		for k := 0; k < int(s.relocN); k++ {
			o := int(s.relocOff) + k*12
			src, sec, off := le32(data, o), le32(data, o+4), le32(data, o+8)
			g.relocs[int(s.offset)+int(src)] = int(g.sections[sec].offset) + int(off)
		}
	}
	g.memberCache = map[int][]g2Member{}
	g.sizeCache = map[int]int{}
	g.covered = map[int]int{}
	return g
}

func (g *gr2File) addr(ref [2]uint32) int {
	return int(g.sections[ref[0]].offset) + int(ref[1])
}

func (g *gr2File) cover(at, size int) {
	if g.covered[at] < size {
		g.covered[at] = size
	}
}

func (g *gr2File) str(index uint32) string {
	if int(index) < len(g.strings) {
		return g.strings[index]
	}
	panic(fmt.Sprintf("string index %d out of range %d", index, len(g.strings)))
}

// members is the type definition array at a file offset (32 bytes per member).
func (g *gr2File) members(at int) []g2Member {
	if at < 0 {
		panic("type offset missing")
	}
	if m, ok := g.memberCache[at]; ok {
		return m
	}
	start := at
	out := []g2Member{}
	for {
		kind := int(le32(g.d, at))
		g.cover(at, 32)
		if kind == 0 {
			g.memberCache[start] = out
			return out
		}
		name := g.str(le32(g.d, at+4))
		child := -1
		if c, ok := g.relocs[at+8]; ok {
			child = c
		}
		m := g2Member{kind: kind, name: name, child: child, array: int(int32(le32(g.d, at+12))),
			extra: [3]int{int(int32(le32(g.d, at+16))), int(int32(le32(g.d, at+20))), int(int32(le32(g.d, at+24)))}, unknown: le32(g.d, at+28)}
		out = append(out, m)
		at += 32
	}
}

// coverAllTypes marks every member array reachable through type pointers, also those of empty arrays the walk never entered.
func (g *gr2File) coverAllTypes() {
	todo := []int{g.addr(g.rootType)}
	seen := map[int]bool{}
	for len(todo) > 0 {
		at := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[at] {
			continue
		}
		seen[at] = true
		for _, m := range g.members(at) {
			if m.child >= 0 {
				todo = append(todo, m.child)
			}
		}
	}
}

// unexplained: all bytes and non-zero bytes outside the file header, section table, reloc/marshal tables and what the walk read.
func (g *gr2File) unexplained() (total, nonzero int) {
	g.coverAllTypes()
	type span struct{ a, b int }
	spans := []span{{0, int(g.headersSize)}}
	for _, s := range g.sections {
		spans = append(spans, span{int(s.relocOff), int(s.relocOff) + 12*int(s.relocN)})
		spans = append(spans, span{int(s.marshalOff), int(s.marshalOff) + 16*int(s.marshalN)})
	}
	for a, n := range g.covered {
		spans = append(spans, span{a, a + n})
	}
	sort.Slice(spans, func(i, j int) bool {
		if spans[i].a != spans[j].a {
			return spans[i].a < spans[j].a
		}
		return spans[i].b < spans[j].b
	})
	spans = append(spans, span{len(g.d), len(g.d)})
	pos := 0
	for _, s := range spans {
		if s.a > pos {
			total += s.a - pos
			hi := s.a
			if hi > len(g.d) {
				hi = len(g.d)
			}
			for k := pos; k < hi; k++ {
				if g.d[k] != 0 {
					nonzero++
				}
			}
		}
		if s.b > pos {
			pos = s.b
		}
	}
	return
}

func (g *gr2File) memberSize(m g2Member) int {
	k := m.kind
	n := m.array
	if n < 1 {
		n = 1
	}
	if k == g2Inline {
		return g.structSize(m.child) * n
	}
	var size int
	switch k {
	case g2Reference, g2String, g2EmptyReference:
		size = 4
	case g2RefToArray, g2ArrayOfRefs, g2VariantRef:
		size = 8
	case g2RefToVarArray:
		size = 12
	case g2Transform_:
		size = 68
	default:
		sc, ok := g2Scalars[k]
		if !ok {
			panic(fmt.Sprintf("KeyError %d", k))
		}
		size = sc.w
	}
	return size * n
}

func (g *gr2File) structSize(at int) int {
	if v, ok := g.sizeCache[at]; ok {
		return v
	}
	s := 0
	for _, m := range g.members(at) {
		s += g.memberSize(m)
	}
	g.sizeCache[at] = s
	return s
}

func (g *gr2File) readStruct(typeAt, at, depth int) *omap {
	if depth > 64 {
		panic("tree too deep")
	}
	out := newOmap()
	p := at
	for _, m := range g.members(typeAt) {
		value, size := g.readMember(m, p, depth)
		g.cover(p, size)
		name := m.name
		suffix := 1
		for out.has(name) {
			suffix++
			name = fmt.Sprintf("%s#%d", m.name, suffix)
		}
		out.set(name, value)
		p += size
	}
	return out
}

func (g *gr2File) numericAt(kind int, count, t int) g2Numeric {
	sc := g2Scalars[kind]
	n := g2Numeric{kind: g2TypeNames[kind]}
	d := g.d
	if kind == 10 {
		n.f = make([]float64, count)
	} else {
		n.i = make([]int64, count)
	}
	for k := 0; k < count; k++ {
		o := t + k*sc.w
		switch sc.code {
		case 'f':
			n.f[k] = lef(d, o)
		case 'b':
			n.i[k] = int64(int8(d[o]))
		case 'B':
			n.i[k] = int64(d[o])
		case 'h':
			n.i[k] = int64(int16(le16(d, o)))
		case 'H':
			n.i[k] = int64(le16(d, o))
		case 'i':
			n.i[k] = int64(int32(le32(d, o)))
		case 'I':
			n.i[k] = int64(le32(d, o))
		}
	}
	return n
}

func (g *gr2File) scalarAt(kind, p int) any {
	sc := g2Scalars[kind]
	d := g.d
	switch sc.code {
	case 'f':
		return lef(d, p)
	case 'b':
		return int64(int8(d[p]))
	case 'B':
		return int64(d[p])
	case 'h':
		return int64(int16(le16(d, p)))
	case 'H':
		return int64(le16(d, p))
	case 'i':
		return int64(int32(le32(d, p)))
	}
	return int64(le32(d, p))
}

func (g *gr2File) oneScalarKid(child int) (int, bool) {
	kids := g.members(child)
	if len(kids) == 1 {
		if _, ok := g2Scalars[kids[0].kind]; ok && kids[0].array == 0 {
			return kids[0].kind, true
		}
	}
	return 0, false
}

func (g *gr2File) readMember(m g2Member, p, depth int) (any, int) {
	k, n := m.kind, m.array
	d := g.d
	switch k {
	case g2Inline:
		sz := g.structSize(m.child)
		if n != 0 {
			list := make([]any, 0, n)
			for i := 0; i < n; i++ {
				list = append(list, g.readStruct(m.child, p+i*sz, depth+1))
			}
			return list, sz * n
		}
		return g.readStruct(m.child, p, depth+1), sz
	case g2Reference:
		if t, ok := g.relocs[p]; ok {
			return g.readStruct(m.child, t, depth+1), 4
		}
		return nil, 4
	case g2RefToArray:
		count := int(le32(d, p))
		t, ok := g.relocs[p+4]
		if !ok || count == 0 {
			return []any{}, 8
		}
		sz := g.structSize(m.child)
		g.cover(t, sz*count)
		if kind, one := g.oneScalarKid(m.child); one {
			return g.numericAt(kind, count, t), 8
		}
		list := make([]any, 0, count)
		for i := 0; i < count; i++ {
			list = append(list, g.readStruct(m.child, t+i*sz, depth+1))
		}
		return list, 8
	case g2ArrayOfRefs:
		count := int(le32(d, p))
		t, ok := g.relocs[p+4]
		out := []any{}
		if ok {
			g.cover(t, 4*count)
			for i := 0; i < count; i++ {
				if q, ok := g.relocs[t+4*i]; ok {
					out = append(out, g.readStruct(m.child, q, depth+1))
				} else {
					out = append(out, nil)
				}
			}
		}
		return out, 8
	case g2VariantRef:
		ty, ok1 := g.relocs[p]
		t, ok2 := g.relocs[p+4]
		if !ok1 || !ok2 {
			return nil, 8
		}
		return g.readStruct(ty, t, depth+1), 8
	case g2RefToVarArray:
		ty, ok1 := g.relocs[p]
		count := int(le32(d, p+4))
		t, ok2 := g.relocs[p+8]
		if !ok1 || !ok2 || count == 0 {
			return []any{}, 12
		}
		sz := g.structSize(ty)
		g.cover(t, sz*count)
		if kind, one := g.oneScalarKid(ty); one {
			return g.numericAt(kind, count, t), 12
		}
		list := make([]any, 0, count)
		for i := 0; i < count; i++ {
			list = append(list, g.readStruct(ty, t+i*sz, depth+1))
		}
		return list, 12
	case g2String:
		idx := le32(d, p)
		return g.stringValue(idx), 4
	case g2Transform_:
		var t g2Transform
		t.flags = int64(le32(d, p))
		for i := 0; i < 3; i++ {
			t.position[i] = lef(d, p+4+4*i)
		}
		for i := 0; i < 4; i++ {
			t.orientation[i] = lef(d, p+16+4*i)
		}
		for i := 0; i < 9; i++ {
			t.scaleShear[i] = lef(d, p+32+4*i)
		}
		return t, 68
	}
	if sc, ok := g2Scalars[k]; ok {
		if n != 0 {
			nu := g.numericAt(k, n, p)
			return nu, sc.w * n
		}
		return g.scalarAt(k, p), sc.w
	}
	if k == g2EmptyReference {
		return nil, 4
	}
	panic(fmt.Sprintf("member type %d", k))
}

func (g *gr2File) stringValue(idx uint32) string {
	if int(idx) < len(g.strings) {
		return g.strings[idx]
	}
	return fmt.Sprintf("<string %d>", idx)
}

func (g *gr2File) rootTree() *omap {
	return g.readStruct(g.addr(g.rootType), g.addr(g.root), 0)
}

// ---- curves

var g2ScaleTable = [16]float64{1.4142135, 0.70710677, 0.35355338, 0.35355338, 0.35355338, 0.17677669, 0.17677669, 0.17677669,
	-1.4142135, -0.70710677, -0.35355338, -0.35355338, -0.35355338, -0.17677669, -0.17677669, -0.17677669}
var g2OffsetTable = [16]float64{-0.70710677, -0.35355338, -0.53033006, -0.17677669, 0.17677669, -0.17677669, -0.088388346, 0.0,
	0.70710677, 0.35355338, 0.53033006, 0.17677669, -0.17677669, 0.17677669, 0.088388346, -0.0}

// g2Quat is _quat: smallest-three quaternion; returns q, rest, largest.
func g2Quat(a, b, c int64, scales, offsets *[4]float64, top int64) ([4]float64, float64, bool) {
	mask := top - 1
	swizzle := (b2i(b&top != 0) << 1) | b2i(c&top != 0)
	s2 := (swizzle + 1) & 3
	s3 := (s2 + 1) & 3
	s4 := (s3 + 1) & 3
	x := float64(float64(a&mask)*scales[s2]) + offsets[s2]
	y := float64(float64(b&mask)*scales[s3]) + offsets[s3]
	z := float64(float64(c&mask)*scales[s4]) + offsets[s4]
	rest := 1.0 - float64(float64(float64(x*x)+float64(y*y))+float64(z*z))
	w := 0.0
	if rest > 0 {
		w = math.Sqrt(rest)
	}
	if a&top != 0 {
		w = -w
	}
	var q [4]float64
	q[s2], q[s3], q[s4], q[swizzle] = x, y, z, w
	mx := math.Abs(x)
	if v := math.Abs(y); v > mx {
		mx = v
	}
	if v := math.Abs(z); v > mx {
		mx = v
	}
	largest := math.Abs(w) >= mx-float64(2.0/float64(top))*2
	return q, rest, largest
}

func g2TruncScale(v int64) float64 {
	return float64(math.Float32frombits(uint32(v) << 16))
}

// g2Get is curve_data[key] (KeyError when missing).
func g2Get(o *omap, key string) any {
	v, ok := o.get(key)
	if !ok {
		panic("KeyError " + key)
	}
	return v
}

func g2Nums(v any) g2Numeric {
	switch x := v.(type) {
	case g2Numeric:
		return x
	case []any:
		if len(x) == 0 {
			return g2Numeric{kind: "Int8"}
		}
	}
	panic(fmt.Sprintf("not a numeric array: %T", v))
}

func g2Float(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int64:
		return float64(x)
	}
	panic(fmt.Sprintf("not a number: %T", v))
}

func g2Int(v any) int64 {
	if x, ok := v.(int64); ok {
		return x
	}
	panic(fmt.Sprintf("not an int: %T", v))
}

type g2Curve struct {
	format    string
	degree    any
	formatID  any
	dimension int64
	knots     []float64
	controls  []float64
}

func g2Div(a, b float64) float64 {
	if b == 0 {
		panic("float division by zero")
	}
	return a / b
}

// g2DecodeCurve is decode_curve. stats receives the quaternion counters.
func g2DecodeCurve(cd *omap, stats *ordCounter) g2Curve {
	var headerName string
	for _, k := range cd.keys {
		if len(k) >= 16 && k[:16] == "CurveDataHeader_" {
			headerName = k
			break
		}
	}
	format := headerName[16:]
	head := g2Get(cd, headerName).(*omap)
	out := g2Curve{format: format, degree: g2Get(head, "Degree"), formatID: g2Get(head, "Format")}
	switch format {
	case "DaIdentity":
		out.dimension = g2Int(g2Get(cd, "Dimension"))
	case "D3Constant32f", "D4Constant32f", "DaConstant32f":
		c := g2Nums(g2Get(cd, "Controls"))
		out.dimension = int64(c.length())
		out.controls = floatsOf(c)
	case "DaK32fC32f":
		k, c := g2Nums(g2Get(cd, "Knots")), g2Nums(g2Get(cd, "Controls"))
		if k.length() == 0 || c.length()%k.length() != 0 {
			panic("DaK32fC32f controls are not a multiple of knots")
		}
		out.dimension = int64(c.length() / k.length())
		out.knots, out.controls = floatsOf(k), floatsOf(c)
	case "D4nK16uC15u", "D4nK8uC7u":
		entries := g2Int(g2Get(cd, "ScaleOffsetTableEntries"))
		kc := g2Nums(g2Get(cd, "KnotsControls"))
		n := kc.length() / 4
		if kc.length() != n*4 {
			panic("knot/control length")
		}
		top, unit := int64(0x8000), 1.0/32767
		if format == "D4nK8uC7u" {
			top, unit = 0x80, 1.0/127
		}
		var scales, offsets [4]float64
		for i := 0; i < 4; i++ {
			sel := (entries >> (4 * i)) & 15
			scales[i] = g2ScaleTable[sel] * unit
			offsets[i] = g2OffsetTable[sel]
		}
		over := g2Float(g2Get(cd, "OneOverKnotScale"))
		controls := make([]float64, 0, 4*n)
		for i := 0; i < n; i++ {
			q, rest, largest := g2Quat(int64(kc.i[n+3*i]), kc.i[n+3*i+1], kc.i[n+3*i+2], &scales, &offsets, top)
			controls = append(controls, q[:]...)
			stats.addN("quats", 1)
			stats.addN("quat_rest_negative", b2i(rest < -1e-3))
			stats.addN("quat_dropped_not_largest", b2i(!largest))
		}
		out.dimension = 4
		out.knots = make([]float64, n)
		for i := 0; i < n; i++ {
			out.knots[i] = g2Div(float64(kc.i[i]), over)
		}
		out.controls = controls
	case "D3K16uC16u", "D3K8uC8u":
		kc := g2Nums(g2Get(cd, "KnotsControls"))
		n := kc.length() / 4
		if kc.length() != n*4 {
			panic("knot/control length")
		}
		over := g2TruncScale(g2Int(g2Get(cd, "OneOverKnotScaleTrunc")))
		sc, of := g2Nums(g2Get(cd, "ControlScales")), g2Nums(g2Get(cd, "ControlOffsets"))
		controls := make([]float64, 0, 3*n)
		for i := 0; i < n; i++ {
			for k := 0; k < 3; k++ {
				controls = append(controls, float64(kc.at(n+3*i+k)*sc.at(k))+of.at(k))
			}
		}
		out.dimension = 3
		out.knots = make([]float64, n)
		for i := 0; i < n; i++ {
			out.knots[i] = g2Div(kc.at(i), over)
		}
		out.controls = controls
	case "D3I1K16uC16u", "D3I1K8uC8u":
		kc := g2Nums(g2Get(cd, "KnotsControls"))
		n := kc.length() / 2
		if kc.length() != n*2 {
			panic("knot/control length")
		}
		over := g2TruncScale(g2Int(g2Get(cd, "OneOverKnotScaleTrunc")))
		sc, of := g2Nums(g2Get(cd, "ControlScales")), g2Nums(g2Get(cd, "ControlOffsets"))
		controls := make([]float64, 0, 3*n)
		for i := 0; i < n; i++ {
			for k := 0; k < 3; k++ {
				controls = append(controls, float64(kc.at(n+i)*sc.at(k))+of.at(k))
			}
		}
		out.dimension = 3
		out.knots = make([]float64, n)
		for i := 0; i < n; i++ {
			out.knots[i] = g2Div(kc.at(i), over)
		}
		out.controls = controls
	case "D3I1K32fC32f":
		kc := g2Nums(g2Get(cd, "KnotsControls"))
		n := kc.length() / 2
		sc, of := g2Nums(g2Get(cd, "ControlScales")), g2Nums(g2Get(cd, "ControlOffsets"))
		controls := make([]float64, 0, 3*n)
		for i := 0; i < n; i++ {
			for k := 0; k < 3; k++ {
				controls = append(controls, float64(kc.at(n+i)*sc.at(k))+of.at(k))
			}
		}
		out.dimension = 3
		out.knots = make([]float64, n)
		for i := 0; i < n; i++ {
			out.knots[i] = kc.at(i)
		}
		out.controls = controls
	case "D9I1K8uC8u":
		kc := g2Nums(g2Get(cd, "KnotsControls"))
		n := kc.length() / 2
		over := g2TruncScale(g2Int(g2Get(cd, "OneOverKnotScaleTrunc")))
		sc, of := g2Float(g2Get(cd, "ControlScale")), g2Float(g2Get(cd, "ControlOffset"))
		controls := make([]float64, 0, 9*n)
		for i := 0; i < n; i++ {
			v := float64(kc.at(n+i)*sc) + of
			controls = append(controls, v, 0, 0, 0, v, 0, 0, 0, v)
		}
		out.dimension = 9
		out.knots = make([]float64, n)
		for i := 0; i < n; i++ {
			out.knots[i] = g2Div(kc.at(i), over)
		}
		out.controls = controls
	default:
		panic("curve format " + format)
	}
	if out.knots == nil {
		out.knots = []float64{}
	}
	if out.controls == nil {
		out.controls = []float64{}
	}
	return out
}

func floatsOf(n g2Numeric) []float64 {
	if n.isFloat() {
		return append([]float64{}, n.f...)
	}
	out := make([]float64, len(n.i))
	for i, v := range n.i {
		out[i] = float64(v)
	}
	return out
}

// ordCounter is a Counter: keys in order of first appearance, addN creates a key even for 0.
type ordCounter struct {
	keys []string
	n    map[string]int
}

func newOrdCounter() *ordCounter { return &ordCounter{n: map[string]int{}} }

func (c *ordCounter) addN(k string, v int) {
	if _, ok := c.n[k]; !ok {
		c.keys = append(c.keys, k)
	}
	c.n[k] += v
}

func (c *ordCounter) omap() *omap {
	o := newOmap()
	for _, k := range c.keys {
		o.set(k, c.n[k])
	}
	return o
}

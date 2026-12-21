// Package shaderdb parses the level shader databases (Dx9/Dx10/Dx11ShaderDatabase resources).
// Port of export_tools/shaderdb.py; the walk must end exactly at end of file.
package shaderdb

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"bc2export/internal/fbrb"
)

type TexBind struct {
	Index uint32
	Path  string
}

type Const struct {
	Name     string
	Hash     uint32
	Register uint8
	Width    uint8
	Pad      uint16
	Raw      [16]byte
}

type Dyn struct {
	Reg  uint32
	Name string
}

type State struct {
	Textures  []TexBind
	Constants []Const
	Dynamic   []Dyn
	// Head: record bytes 0x18 / 0x19 = one past the last / the first float-constant register of the record's constant block (the client passes [1] as
	// StartRegister to Set{Vertex,Pixel}ShaderConstantF; re:S2643). Not render state.
	Head     [2]byte
	Samplers [][8]byte // sampler state records
}

// Elem is one D3DVERTEXELEMENT9 of a vertex shader's stored declaration (the END element left out). The client passes the stored
// array unchanged to CreateVertexDeclaration and sets it per draw from the row's VS (re:S2644):
// the declaration belongs to the database VS entry, not to the mesh.
type Elem struct {
	Stream, Offset                  uint16
	Type, Method, Usage, UsageIndex uint8
}

type Shader struct {
	Hash [16]byte
	Code []byte
	// DX9 vertex shaders only: the tail after the bytecode (re:S2645): state index (+0), engine-constant list index (+4), the
	// declaration (+12 count incl. END, +16 k x 8 bytes).
	State, ConstList uint32
	Decl             []Elem
}

// Solution is one row's 48-byte solution record (re:S2646). Flags (+0x10) is the render-state flag word the client reads
// (DecodeState), AlphaRef (+0x14) the D3DRS_ALPHAREF 0..255; H (+0x18) is overwritten at load with a checksum of the row's key, so the
// file value is unused.
type Solution struct {
	Vs, Ps, VsState, PsState int
	Hash                     [16]byte
	Flags, AlphaRef, H       uint32
}

// GeoElem is one element of a geometry record: format (1..4 float1..4, 5..8 half1..4, 12 ubyte4, 15 short2, 19 short2n, 21 short4n),
// usage (0 generic, 1 position, 2 bone indices, 3 bone weights, 4 normal, 5 tangent, 6 binormal, 7 binormal sign, 8..10 instance rows:
// names [P]), byte offset, stream.
type GeoElem struct {
	Format, Usage, Offset, Stream uint8
}

// GeoRec is a decoded 73-byte geometry record (shaderdb geometry table, re:S2647): the mesh subset's own layout.
type GeoRec struct {
	Elements  []GeoElem
	StreamIDs [4]byte // 0xFF = unused
	Strides   [4]byte
}

type Key struct {
	Material, Fragment, Geometry [16]byte
	Flags                        [40]byte
}

type NameHash struct {
	Name string
	Hash [16]byte
}

type DB struct {
	States                        []State
	Vs, Ps                        []Shader
	Solutions                     []Solution
	Keys                          []Key
	Materials, Fragments, Subsets []NameHash
	Lists                         map[[16]byte][]uint16
	Dx9                           bool
	LayoutEnd                     int                   // file offset where the VS table starts
	Geometry                      map[[16]byte][73]byte // geometry records (raw bytes, as the dump prints them)
	Geometries                    map[[16]byte]GeoRec   // the same records decoded (DecodeGeometry)
}

// DecodeGeometry decodes a 73-byte geometry record: 16 x {format, usage, offset, stream}, count at 64, stream ids at 65, strides at
// 69 (re:S2648, layout [C] by bytes over all 120 records of MP_006CQ).
func DecodeGeometry(rec [73]byte) (GeoRec, error) {
	var g GeoRec
	n := int(rec[64])
	if n < 1 || n > 16 {
		return g, fmt.Errorf("geometry record: element count %d", n)
	}
	for i := 0; i < n; i++ {
		g.Elements = append(g.Elements, GeoElem{rec[4*i], rec[4*i+1], rec[4*i+2], rec[4*i+3]})
	}
	copy(g.StreamIDs[:], rec[65:69])
	copy(g.Strides[:], rec[69:73])
	return g, nil
}

// GeoFormatBytes is the byte size of a geometry element format (0 = unknown).
var GeoFormatBytes = map[uint8]int{1: 4, 2: 8, 3: 12, 4: 16, 5: 2, 6: 4, 7: 6, 8: 8, 12: 4, 15: 4, 19: 4, 21: 8}

// RenderState is the DX9 render state of one row, decoded from Solution.Flags / AlphaRef as the client sets it
// (re:S2649). Blend factors and ops name the D3DBLEND / D3DBLENDOP values in lower case.
type RenderState struct {
	Flags, AlphaRef                            uint32
	Blend                                      bool
	BlendOp, SrcBlend, DstBlend                string
	SeparateAlpha                              bool
	BlendOpAlpha, SrcBlendAlpha, DstBlendAlpha string
	AlphaTest                                  bool
	AlphaRefUsed                               uint32
	CullNone, DepthTest                        bool
	DepthWrite                                 string // "on", "off", "pass" (bit 0x4: the pass decides)
	Transparent, Decal                         bool
}

type blendMode struct{ op, src, dst string }

// stateModes: mode 0..7 (op, src, dst), identical in the DX9 code and the DX11 tables of the client (re:S2650). Mode 5's alpha
// channel uses DESTALPHA where the colour uses DESTCOLOR.
var stateModes = [8]blendMode{
	{"add", "one", "zero"}, {"add", "one", "invsrcalpha"}, {"add", "one", "one"}, {"subtract", "one", "one"},
	{"revsubtract", "one", "one"}, {"add", "destcolor", "zero"}, {"min", "one", "one"}, {"max", "one", "one"},
}

// DecodeState decodes a row's flag word and alpha ref as the client applies them (re:S2651). It fails on a bit the client code does not read
// (0x8, 0x200, >= 0x1000000) so a new database cannot slip through unread.
func DecodeState(flags, alphaRef uint32) (RenderState, error) {
	s := RenderState{Flags: flags, AlphaRef: alphaRef}
	if flags&0x8 != 0 || flags&0x200 != 0 || flags >= 0x1000000 {
		return s, fmt.Errorf("render-state flags %#x: unknown bit", flags)
	}
	colour := 0
	for m := 1; m <= 7; m++ {
		if flags&(uint32(0x400)<<(m-1)) != 0 {
			colour = m
			break
		}
	}
	alpha := 0
	for m := 1; m <= 7; m++ {
		// the binary tests the colour bits for alpha modes 5..7 (re:S2652)
		bit := uint32(0x20000) << (m - 1)
		if m >= 5 {
			bit = uint32(0x400) << (m - 1)
		}
		if flags&bit != 0 {
			alpha = m
			break
		}
	}
	alphaTest := flags&0x10 != 0
	// colour mode 0 with alpha mode 1, alpha test on, 0x100 set, 0x4 clear: colour takes mode 1 (DX9 only: Hmg_AGL_Stand_Glass 0x020191)
	if colour == 0 && alpha == 1 && alphaTest && flags&0x100 != 0 && flags&0x4 == 0 {
		colour = 1
	}
	s.Blend = flags&0xfffc00 != 0
	c := stateModes[colour]
	s.BlendOp, s.SrcBlend, s.DstBlend = c.op, c.src, c.dst
	s.SeparateAlpha = colour != alpha
	a := stateModes[alpha]
	s.BlendOpAlpha, s.SrcBlendAlpha, s.DstBlendAlpha = a.op, a.src, a.dst
	if alpha == 5 {
		s.SrcBlendAlpha = "destalpha"
	}
	s.AlphaTest = alphaTest
	if !s.Blend {
		s.AlphaRefUsed = alphaRef
	}
	s.CullNone = flags&0x40 != 0
	s.DepthTest = flags&0x80 != 0
	switch {
	case flags&0x4 != 0:
		s.DepthWrite = "pass"
	case flags&0x1 == 0 && flags&0x100 != 0:
		s.DepthWrite = "on"
	default:
		s.DepthWrite = "off"
	}
	s.Transparent = flags&0x1 != 0
	s.Decal = flags&0x2 != 0
	return s, nil
}

var le = binary.LittleEndian

func u32(d []byte, p int) uint32 { return le.Uint32(d[p:]) }

func cstr(raw []byte) string {
	if i := bytes.IndexByte(raw, 0); i >= 0 {
		raw = raw[:i]
	}
	return fbrb.Latin1(raw)
}

func fail(format string, a ...any) { panic(fmt.Errorf(format, a...)) }

func states(data []byte, pos int) ([]State, int) {
	count := int(u32(data, pos))
	pos += 4
	out := make([]State, 0, count)
	for index := 0; index < count; index++ {
		size, offA, offTex, offPar, offDyn, offSmp := int(u32(data, pos)), int(u32(data, pos+4)), int(u32(data, pos+8)), int(u32(data, pos+12)), int(u32(data, pos+16)), int(u32(data, pos+20))
		c := data[pos+24 : pos+32]
		if !(offA == 0x20 && offTex == 0x20 && offPar == offTex+140*int(c[3]) && offDyn == offPar+56*int(c[4]) &&
			offSmp == offDyn+40*int(c[5]) && size >= offSmp+8*int(c[6]) && c[2] == 0 && c[7] == 0) {
			fail("state %d at %#x: layout invariant failed", index, pos)
		}
		var st State
		for j := 0; j < int(c[3]); j++ {
			at := pos + offTex + 140*j
			st.Textures = append(st.Textures, TexBind{u32(data, at), cstr(data[at+4 : at+140])})
		}
		for j := 0; j < int(c[4]); j++ {
			at := pos + offPar + 56*j
			k := Const{Name: cstr(data[at : at+32]), Hash: u32(data, at+32), Register: data[at+36], Width: data[at+37], Pad: le.Uint16(data[at+38:])}
			copy(k.Raw[:], data[at+40:at+56])
			st.Constants = append(st.Constants, k)
		}
		for j := 0; j < int(c[5]); j++ {
			at := pos + offDyn + 40*j
			st.Dynamic = append(st.Dynamic, Dyn{u32(data, at+36), cstr(data[at : at+32])})
		}
		st.Head = [2]byte{c[0], c[1]}
		for j := 0; j < int(c[6]); j++ {
			var sm [8]byte
			copy(sm[:], data[pos+offSmp+8*j:])
			st.Samplers = append(st.Samplers, sm)
		}
		out = append(out, st)
		pos += size
	}
	return out, pos
}

func names(data []byte, pos int) ([]NameHash, int) {
	count := int(u32(data, pos))
	pos += 4
	out := make([]NameHash, 0, count)
	for i := 0; i < count; i++ {
		end := bytes.IndexByte(data[pos:min(len(data), pos+1024)], 0)
		if end < 0 {
			fail("unterminated name at %#x", pos)
		}
		end += pos
		var nh NameHash
		nh.Name = fbrb.Latin1(data[pos:end])
		copy(nh.Hash[:], data[end+1:end+17])
		out = append(out, nh)
		pos = end + 17
	}
	return out, pos
}

// CTabEntry is one constant of a DX9 constant table.
type CTabEntry struct {
	Name  string
	Count int
}

// CTab returns the constant table of DX9 shader bytecode: [set, register] -> entry.
// set: 0 bool, 1 int, 2 float4, 3 sampler.
func CTab(code []byte) map[[2]int]CTabEntry {
	out := map[[2]int]CTabEntry{}
	at := 4
	for at+8 <= len(code) {
		token := u32(code, at)
		if token&0xFFFF != 0xFFFE {
			break
		}
		length := int(token>>16) * 4
		if string(code[at+4:at+8]) == "CTAB" {
			base := at + 8
			n := int(u32(code, base+12))
			info := int(u32(code, base+16))
			for i := 0; i < n; i++ {
				p := base + info + 20*i
				nameOff := int(u32(code, p))
				regSet := int(le.Uint16(code[p+4:]))
				reg := int(le.Uint16(code[p+6:]))
				regCount := int(le.Uint16(code[p+8:]))
				end := min(len(code), base+nameOff+256)
				out[[2]int{regSet, reg}] = CTabEntry{cstr(code[base+nameOff : end]), regCount}
			}
			return out
		}
		at += 4 + length
	}
	return out
}

// Binding is one resource binding of a DXBC container.
type Binding struct {
	Name string
	Kind uint32
	Bind uint32
}

// RDef lists the resource bindings of a DXBC container.
func RDef(code []byte) []Binding {
	n := int(u32(code, 28))
	for i := 0; i < n; i++ {
		off := int(u32(code, 32+4*i))
		if string(code[off:off+4]) != "RDEF" {
			continue
		}
		base := off + 8
		resN := int(u32(code, base+8))
		resOff := int(u32(code, base+12))
		var out []Binding
		for r := 0; r < resN; r++ {
			p := base + resOff + 32*r
			nameOff := int(u32(code, p))
			end := min(len(code), base+nameOff+256)
			out = append(out, Binding{cstr(code[base+nameOff : end]), u32(code, p+4), u32(code, p+20)})
		}
		return out
	}
	return nil
}

func dx9Shaders(data []byte, pos int, vertex bool) ([]Shader, int) {
	count := int(u32(data, pos))
	pos += 4
	out := make([]Shader, 0, count)
	want := []byte{0xfe, 0xff}
	if !vertex {
		want = []byte{0xff, 0xff}
	}
	for i := 0; i < count; i++ {
		size := int(u32(data, pos+16))
		code := data[pos+21 : pos+20+size]
		if len(code) < 4 || !bytes.Equal(code[2:4], want) || !bytes.Equal(code[len(code)-4:], []byte{0xff, 0xff, 0, 0}) {
			fail("shader %d at %#x is not DX9 bytecode", i, pos)
		}
		end := pos + 20 + size
		var next int
		var s Shader
		if vertex {
			zero, k := u32(data, end+8), int(u32(data, end+12))
			if zero != 0 || k < 1 || !bytes.Equal(data[end+16+8*k-8:end+16+8*k], []byte{0xff, 0, 0, 0, 0x11, 0, 0, 0}) {
				fail("vertex shader %d: declaration end marker missing", i)
			}
			s.State, s.ConstList = u32(data, end), u32(data, end+4)
			for j := 0; j < k-1; j++ {
				at := end + 16 + 8*j
				s.Decl = append(s.Decl, Elem{le.Uint16(data[at:]), le.Uint16(data[at+2:]), data[at+4], data[at+5], data[at+6], data[at+7]})
			}
			next = end + 16 + 8*k
		} else {
			next = end + 12
		}
		copy(s.Hash[:], data[pos:pos+16])
		s.Code = code
		out = append(out, s)
		pos = next
	}
	return out, pos
}

func indexFrom(data []byte, s string, from int) int {
	if from > len(data) {
		return -1
	}
	j := bytes.Index(data[from:], []byte(s))
	if j < 0 {
		return -1
	}
	return from + j
}

func dxbcTables(data []byte, pos int) ([]Shader, []Shader, int) {
	vsN := int(u32(data, pos))
	type found struct{ at, length int }
	var fs []found
	at := indexFrom(data, "DXBC", pos)
	for at >= 0 {
		length := int(u32(data, at+24))
		fs = append(fs, found{at, length})
		at = indexFrom(data, "DXBC", at+length)
	}
	code := make([]Shader, len(fs))
	for i, f := range fs {
		copy(code[i].Hash[:], data[f.at-20:f.at-4])
		code[i].Code = data[f.at : f.at+f.length]
	}
	var vs []Shader
	for i := 0; i < 2*vsN && i < len(code); i += 2 {
		vs = append(vs, code[i])
	}
	head := fs[2*vsN].at - 24
	psN := int(u32(data, head))
	if psN != len(fs)-2*vsN {
		fail("pixel shader count %d does not match %d containers", psN, len(fs)-2*vsN)
	}
	ps := code[2*vsN:]
	last := fs[len(fs)-1].at + fs[len(fs)-1].length
	for cand := last; cand < min(last+4096, len(data)-8); cand++ {
		n := int(u32(data, cand))
		if n > 0 && n < 1<<20 && cand+8+48*n < len(data) && int(u32(data, cand+4+48*n)) == n {
			return vs, ps, cand
		}
	}
	fail("solutions table not found after the last container")
	return nil, nil, 0
}

// Parse walks a whole database; a wrong assumption returns an error.
func Parse(data []byte) (db *DB, err error) {
	defer func() {
		if r := recover(); r != nil {
			db, err = nil, fmt.Errorf("shaderdb: %v", r)
		}
	}()
	db = &DB{}
	if u32(data, 0) != 0x78 || data[4] != 0 {
		fail("unexpected header")
	}
	var pos int
	db.States, pos = states(data, 5)
	n := int(u32(data, pos))
	pos += 4
	for i := 0; i < n; i++ {
		pos += 4 + 4*int(le.Uint16(data[pos:]))
	}
	n = int(u32(data, pos))
	pos += 4
	for i := 0; i < n; i++ {
		pos += 4 + 4*int(u32(data, pos))
	}
	o := pos + 4 + 16 + 4 + 1 + 2
	db.LayoutEnd = pos
	db.Dx9 = bytes.Equal(data[o:o+2], []byte{0xfe, 0xff})
	if db.Dx9 {
		db.Vs, pos = dx9Shaders(data, pos, true)
		db.Ps, pos = dx9Shaders(data, pos, false)
	} else {
		db.Vs, db.Ps, pos = dxbcTables(data, pos)
	}
	tail(db, data, pos)
	return db, nil
}

func tail(db *DB, data []byte, pos int) {
	count := int(u32(data, pos))
	pos += 4
	for i := 0; i < count; i++ {
		vs, ps, vsState, psState := int(u32(data, pos+32)), int(u32(data, pos+36)), int(u32(data, pos+40)), int(u32(data, pos+44))
		if u32(data, pos+28) != 0 || vs >= len(db.Vs) || ps >= len(db.Ps) || vsState >= len(db.States) || psState >= len(db.States) {
			fail("solution %d: index out of range", i)
		}
		sol := Solution{Vs: vs, Ps: ps, VsState: vsState, PsState: psState, Flags: u32(data, pos+16), AlphaRef: u32(data, pos+20), H: u32(data, pos+24)}
		copy(sol.Hash[:], data[pos:pos+16])
		db.Solutions = append(db.Solutions, sol)
		pos += 48
	}
	if int(u32(data, pos)) != count {
		fail("key table count differs from solutions")
	}
	pos += 4
	for i := 0; i < count; i++ {
		var k Key
		copy(k.Material[:], data[pos:pos+16])
		copy(k.Fragment[:], data[pos+16:pos+32])
		copy(k.Geometry[:], data[pos+32:pos+48])
		copy(k.Flags[:], data[pos+48:pos+88])
		db.Keys = append(db.Keys, k)
		pos += 88
	}
	n := int(u32(data, pos))
	pos += 4
	db.Geometry = make(map[[16]byte][73]byte, n)
	for i := 0; i < n; i++ {
		var g [16]byte
		var rec [73]byte
		copy(g[:], data[pos+89*i:])
		copy(rec[:], data[pos+89*i+16:pos+89*i+89])
		db.Geometry[g] = rec
	}
	db.Geometries = make(map[[16]byte]GeoRec, n)
	for g, rec := range db.Geometry {
		dec, err := DecodeGeometry(rec)
		if err != nil {
			fail("geometry %x: %v", g, err)
		}
		db.Geometries[g] = dec
	}
	pos += 89 * n
	db.Materials, pos = names(data, pos)
	db.Fragments, pos = names(data, pos)
	db.Subsets, pos = names(data, pos)
	n = int(u32(data, pos))
	pos += 4
	db.Lists = map[[16]byte][]uint16{}
	for i := 0; i < n; i++ {
		k := int(u32(data, pos+16))
		var h [16]byte
		copy(h[:], data[pos:pos+16])
		l := make([]uint16, k)
		for j := range l {
			l[j] = le.Uint16(data[pos+20+2*j:])
		}
		db.Lists[h] = l
		pos += 20 + 2*k
	}
	if pos != len(data) {
		fail("walk ended at %#x of %#x", pos, len(data))
	}
}

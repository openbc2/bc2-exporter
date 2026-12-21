package d3d9asm

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// Synthetic token streams built by hand from the documented token format
// (no game bytes). defi, rep / endrep, texldb and oDepth were checked against
// the DLL by the Windows oracle test (shaderdump_oracle_windows_test.go); loop,
// aL and predication follow the docs and occur in no game shader.

// Register types used by the tests.
const (
	tTemp     = regTemp
	tInput    = regInput
	tConst    = regConst
	tAddr     = regAddr
	tOutput   = regOutput
	tConstInt = regConstInt
	tColorOut = regColorOut
	tSampler  = regSampler
	tLoop     = regLoop
	tMisc     = regMisc
)

const (
	maskAll  = 0xF
	swzXYZW  = 0xE4
	modPP    = 2
	modSat   = 1
	relative = 1 << 13
)

// swz builds a swizzle byte from four component indices (0=x .. 3=w).
func swz(x, y, z, w uint32) uint32 { return x | y<<2 | z<<4 | w<<6 }

// regBits puts a register type and number into a parameter token.
func regBits(regType, number uint32) uint32 {
	return 1<<31 | (regType&7)<<28 | (regType&0x18)<<8 | number
}

func dst(regType, number, mask, mods uint32) uint32 {
	return regBits(regType, number) | mask<<16 | mods<<20
}

func src(regType, number, swizzle, mod uint32) uint32 {
	return regBits(regType, number) | swizzle<<16 | mod<<24
}

// ins builds an instruction token: opcode, control bits, operand length.
func ins(opcode, control uint32, operands ...uint32) []uint32 {
	head := opcode | control<<16 | uint32(len(operands))<<24
	return append([]uint32{head}, operands...)
}

func f32(value float32) uint32 { return math.Float32bits(value) }

// stream joins token groups into bytecode.
func stream(groups ...[]uint32) []byte {
	var code []byte
	for _, group := range groups {
		for _, token := range group {
			code = binary.LittleEndian.AppendUint32(code, token)
		}
	}
	return code
}

var (
	psVersion = []uint32{0xFFFF0300}
	vsVersion = []uint32{0xFFFE0300}
	endToken  = []uint32{0x0000FFFF}
)

// pixelStream covers dcl forms, def floats, texldp, texkill, source
// modifiers, swizzles and nested ifc / else / endif.
func pixelStream() []byte {
	usageTexcoord := uint32(1<<31) | 5
	sampler2D := uint32(1<<31) | 2<<27
	samplerCube := uint32(1<<31) | 3<<27
	return stream(
		psVersion,
		[]uint32{0xFFFE | 2<<16, 0x42415443, 0}, // comment block "CTAB" + 1 token, skipped
		ins(81, 0, dst(tConst, 3, maskAll, 0), f32(float32(math.Copysign(0, -1))), f32(1e-6), f32(2), f32(1e20)),
		ins(31, 0, usageTexcoord|1<<16, dst(tInput, 0, 0x3, 0)),
		ins(31, 0, usageTexcoord, dst(tInput, 1, maskAll, 0)),
		ins(31, 0, 1<<31, dst(tMisc, 1, maskAll, 0)),
		ins(31, 0, 1<<31, dst(tMisc, 0, 0x3, 0)),
		ins(31, 0, sampler2D, dst(tSampler, 0, maskAll, 0)),
		ins(31, 0, samplerCube, dst(tSampler, 1, maskAll, 0)),
		ins(66, 1, dst(tTemp, 0, maskAll, modPP), src(tInput, 1, swzXYZW, 0), src(tSampler, 0, swzXYZW, 0)),
		ins(65, 0, dst(tTemp, 0, maskAll, 0)),
		ins(2, 0, dst(tTemp, 1, 0x6, modSat|modPP), src(tTemp, 0, swz(0, 0, 0, 0), 12), src(tConst, 3, swz(1, 2, 2, 3), 0)),
		ins(41, 4, src(tTemp, 1, swz(1, 1, 1, 1), 1), src(tConst, 3, swz(3, 3, 3, 3), 0)),
		ins(41, 5, src(tMisc, 1, swzXYZW, 0), src(tConst, 3, swz(0, 0, 0, 0), 11)),
		ins(1, 0, dst(tTemp, 2, 0x8, 0), src(tTemp, 1, swz(2, 1, 0, 3), 0)),
		ins(42, 0),
		ins(1, 0, dst(tTemp, 2, 0x8, 0), src(tConst, 3, swz(0, 0, 0, 0), 0)),
		ins(43, 0),
		ins(42, 0),
		ins(36, 0, dst(tTemp, 2, 0x7, 0), src(tTemp, 1, swzXYZW, 0)),
		ins(43, 0),
		ins(88, 0, dst(tColorOut, 0, maskAll, modPP), src(tTemp, 2, swzXYZW, 0), src(tTemp, 1, swzXYZW, 0), src(tTemp, 0, swzXYZW, 1)),
		endToken,
	)
}

func TestPixelShader(t *testing.T) {
	code := pixelStream()
	want := strings.Join([]string{
		"    ps_3_0",
		"    def c3, -0, 9.99999997e-007, 2, 1.00000002e+020",
		"    dcl_texcoord1 v0.xy",
		"    dcl_texcoord v1",
		"    dcl vFace",
		"    dcl vPos.xy",
		"    dcl_2d s0",
		"    dcl_cube s1",
		"    texldp_pp r0, v1, s0",
		"    texkill r0",
		"    add_sat_pp r1.yz, -r0_abs.x, c3.yzzw",
		"    if_lt -r1.y, c3.w",
		"      if_ne vFace, c3_abs.x",
		"        mov r2.w, r1.zyxw",
		"      else",
		"        mov r2.w, c3.x",
		"      endif",
		"    else",
		"      nrm r2.xyz, r1",
		"    endif",
		"    cmp_pp oC0, r2, r1, -r0",
		"",
		"// approximately 19 instruction slots used (1 texture, 18 arithmetic)",
		"",
	}, "\n")
	got, err := Disassemble(code)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// vertexStream covers vs dcl forms, mova, relative constants, sincos and
// the unverified defi / rep / loop forms.
func vertexStream() []byte {
	usagePosition := uint32(1 << 31)
	usageTexcoord := uint32(1<<31) | 5
	addrY := src(tAddr, 0, swz(1, 1, 1, 1), 0)
	return stream(
		vsVersion,
		ins(48, 0, dst(tConstInt, 0, maskAll, 0), 4, 0, 1, 0xFFFFFFFF),
		ins(31, 0, usageTexcoord|1<<16, dst(tInput, 1, maskAll, 0)),
		ins(31, 0, usagePosition, dst(tOutput, 0, maskAll, 0)),
		ins(31, 0, usageTexcoord|2<<16, dst(tOutput, 1, 0x3, 0)),
		ins(46, 0, dst(tAddr, 0, 0x1, 0), src(tInput, 1, swz(3, 3, 3, 3), 0)),
		ins(4, 0, dst(tOutput, 0, maskAll, 0), src(tInput, 1, swzXYZW, 0), src(tConst, 9, swzXYZW, 0)|relative, addrY, src(tConst, 2, swz(3, 3, 3, 3), 1)|relative, addrY),
		ins(37, 0, dst(tTemp, 0, 0x3, 0), src(tTemp, 0, swz(0, 0, 0, 0), 0)),
		ins(38, 0, src(tConstInt, 0, swzXYZW, 0)),
		ins(2, 0, dst(tTemp, 0, maskAll, 0), src(tTemp, 0, swzXYZW, 0), src(tConst, 0, swzXYZW, 0)),
		ins(39, 0),
		ins(27, 0, src(tLoop, 0, swzXYZW, 0), src(tConstInt, 0, swzXYZW, 0)),
		ins(2, 0, dst(tTemp, 0, maskAll, 0), src(tTemp, 0, swzXYZW, 0), src(tConst, 4, swzXYZW, 0)|relative, src(tLoop, 0, swzXYZW, 0)),
		ins(29, 0),
		ins(1, 0, dst(tOutput, 1, 0x3, 0), src(tTemp, 0, swzXYZW, 0)),
		endToken,
	)
}

func TestVertexShader(t *testing.T) {
	code := vertexStream()
	want := strings.Join([]string{
		"    vs_3_0",
		"    defi i0, 4, 0, 1, -1",
		"    dcl_texcoord1 v1",
		"    dcl_position o0",
		"    dcl_texcoord2 o1.xy",
		"    mova a0.x, v1.w",
		"    mad o0, v1, c9[a0.y], -c2[a0.y].w",
		"    sincos r0.xy, r0.x",
		"    rep i0",
		"      add r0, r0, c0",
		"    endrep",
		"    loop aL, i0",
		"      add r0, r0, c4[aL]",
		"    endloop",
		"    mov o1.xy, r0",
		"",
		"// approximately 23 instruction slots used",
		"",
	}, "\n")
	got, err := Disassemble(code)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatFloat(t *testing.T) {
	cases := []struct {
		value float32
		want  string
	}{
		{0, "0"},
		{float32(math.Copysign(0, -1)), "-0"},
		{0.7, "0.699999988"},
		{37.630249, "37.630249"},
		{1e-6, "9.99999997e-007"},
		{1e20, "1.00000002e+020"},
		{123456789, "123456792"},
		{-0.0001, "-9.99999975e-005"},
	}
	for _, c := range cases {
		if got := formatFloat(c.value); got != c.want {
			t.Errorf("formatFloat(%v) = %q, want %q", c.value, got, c.want)
		}
	}
}

// TestErrors checks that broken input gives an error, never a panic.
func TestErrors(t *testing.T) {
	mov := ins(1, 0, dst(tTemp, 0, maskAll, 0), src(tTemp, 1, swzXYZW, 0))
	cases := map[string][]byte{
		"empty":                 nil,
		"odd length":            {0x00, 0x03, 0xFF},
		"pixel shader 2.0":      stream([]uint32{0xFFFF0200}, endToken),
		"not a shader":          stream([]uint32{0x12340300}, endToken),
		"no end token":          stream(psVersion, mov),
		"instruction past end":  stream(psVersion, []uint32{1 | 3<<24, dst(tTemp, 0, maskAll, 0)}),
		"comment past end":      stream(psVersion, []uint32{0xFFFE | 5<<16, 0}),
		"unknown opcode":        stream(psVersion, ins(80, 0, dst(tTemp, 0, maskAll, 0)), endToken),
		"unknown register type": stream(psVersion, ins(1, 0, dst(16, 0, maskAll, 0), src(tTemp, 1, swzXYZW, 0)), endToken),
		"too few sources":       stream(psVersion, ins(2, 0, dst(tTemp, 0, maskAll, 0), src(tTemp, 1, swzXYZW, 0)), endToken),
		"missing address token": stream(psVersion, ins(1, 0, dst(tTemp, 0, maskAll, 0), src(tConst, 1, swzXYZW, 0)|relative), endToken),
		"SM1 source modifier":   stream(psVersion, ins(1, 0, dst(tTemp, 0, maskAll, 0), src(tTemp, 1, swzXYZW, 4)), endToken),
		"result shift":          stream(psVersion, ins(1, 0, dst(tTemp, 0, maskAll, 0)|1<<24, src(tTemp, 1, swzXYZW, 0)), endToken),
		"unknown comparison":    stream(psVersion, ins(41, 7, src(tTemp, 0, 0, 0), src(tTemp, 1, 0, 0)), ins(43, 0), endToken),
		"endif without if":      stream(psVersion, ins(43, 0), endToken),
		"dcl with one token":    stream(psVersion, ins(31, 0, dst(tInput, 0, maskAll, 0)), endToken),
		"def with three values": stream(psVersion, ins(81, 0, dst(tConst, 0, maskAll, 0), 0, 0, 0), endToken),
		"unknown dcl usage":     stream(psVersion, ins(31, 0, 1<<31|20, dst(tInput, 0, maskAll, 0)), endToken),
		"unknown sampler type":  stream(psVersion, ins(31, 0, 1<<31|7<<27, dst(tSampler, 0, maskAll, 0)), endToken),
		"unknown misc register": stream(psVersion, ins(31, 0, 1<<31, dst(tMisc, 5, maskAll, 0)), endToken),
	}
	for name, code := range cases {
		_, err := Disassemble(code)
		t.Logf("%s: %v", name, err)
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// TestTruncated cuts the valid streams at every token and flips each byte:
// every result must be text or an error, never a panic.
func TestTruncated(t *testing.T) {
	for _, code := range [][]byte{pixelStream(), vertexStream(), headerStream()} {
		for end := 0; end <= len(code); end += 4 {
			_, _ = Disassemble(code[:end])
			_ = ParseConstantTable(code[:end])
		}
		for i := range code {
			damaged := append([]byte(nil), code...)
			damaged[i] ^= 0xFF
			_, _ = Disassemble(damaged)
			_ = ParseConstantTable(damaged)
		}
	}
}

// FuzzDisassemble looks for panics on arbitrary input (go test -fuzz).
func FuzzDisassemble(f *testing.F) {
	f.Add(pixelStream())
	f.Add(vertexStream())
	f.Add(headerStream())
	f.Fuzz(func(t *testing.T, code []byte) {
		_, _ = Disassemble(code)
		_ = ParseConstantTable(code)
	})
}

// ctabConst is one constant of a synthetic CTAB block.
type ctabConst struct {
	name                    string
	set, register, count    uint16
	class, baseType         uint16
	rows, columns, elements uint16
}

// ctabBlock builds a comment block "CTAB" with the documented layout: a
// 28-byte header, 20-byte constant rows, 16-byte type records, then the
// strings. Offsets are relative to the byte after the FourCC.
func ctabBlock(creator string, constants []ctabConst) []uint32 {
	le := binary.LittleEndian
	rowsAt := 28
	typesAt := rowsAt + 20*len(constants)
	stringsAt := typesAt + 16*len(constants)
	block := make([]byte, stringsAt)
	addString := func(text string) uint32 {
		at := len(block)
		block = append(block, text...)
		block = append(block, 0)
		return uint32(at)
	}
	le.PutUint32(block[0:], 28)
	creatorAt := addString(creator)
	targetAt := addString("ps_3_0")
	le.PutUint32(block[4:], creatorAt)
	le.PutUint32(block[8:], 0xFFFF0300)
	le.PutUint32(block[12:], uint32(len(constants)))
	le.PutUint32(block[16:], uint32(rowsAt))
	le.PutUint32(block[24:], targetAt)
	for i, c := range constants {
		row := rowsAt + 20*i
		typeAt := typesAt + 16*i
		nameAt := addString(c.name)
		le.PutUint32(block[row:], nameAt)
		le.PutUint16(block[row+4:], c.set)
		le.PutUint16(block[row+6:], c.register)
		le.PutUint16(block[row+8:], c.count)
		le.PutUint32(block[row+12:], uint32(typeAt))
		for j, half := range []uint16{c.class, c.baseType, c.rows, c.columns, c.elements} {
			le.PutUint16(block[typeAt+2*j:], half)
		}
	}
	for len(block)%4 != 0 {
		block = append(block, 0)
	}
	tokens := []uint32{0xFFFE | uint32(1+len(block)/4)<<16, 0x42415443}
	for i := 0; i < len(block); i += 4 {
		tokens = append(tokens, le.Uint32(block[i:]))
	}
	return tokens
}

// headerStream is a pixel shader with a CTAB block of five constants.
func headerStream() []byte {
	constants := []ctabConst{
		{name: "worldViewProjection", set: 2, register: 4, count: 4, class: classMatrixColumns, baseType: 3, rows: 4, columns: 4, elements: 1},
		{name: "albedo", set: 3, register: 0, count: 1, class: classObject, baseType: 12, rows: 1, columns: 1, elements: 1},
		{name: "lights", set: 2, register: 0, count: 2, class: classVector, baseType: 3, rows: 1, columns: 3, elements: 2},
		{name: "env", set: 3, register: 1, count: 1, class: classObject, baseType: 14, rows: 1, columns: 1, elements: 1},
		{name: "fade", set: 2, register: 2, count: 1, class: classScalar, baseType: 3, rows: 1, columns: 1, elements: 1},
	}
	sampler2D := uint32(1<<31) | 2<<27
	return stream(
		psVersion,
		ctabBlock("Synthetic Compiler 1.0", constants),
		ins(31, 0, sampler2D, dst(tSampler, 0, maskAll, 0)),
		ins(66, 0, dst(tTemp, 0, maskAll, 0), src(tInput, 0, swzXYZW, 0), src(tSampler, 0, swzXYZW, 0)),
		ins(32, 0, dst(tColorOut, 0, maskAll, 0), src(tTemp, 0, swzXYZW, 0), src(tConst, 2, 0, 0)),
		endToken,
	)
}

// TestHeaderFooter checks the comment header (Parameters sorted by name,
// Registers sorted by set and register, Name column at least 12 wide or as
// wide as the longest name) and the slot footer with the texture bracket.
func TestHeaderFooter(t *testing.T) {
	code := headerStream()
	want := strings.Join([]string{
		"//",
		"// Generated by Synthetic Compiler 1.0",
		"//",
		"// Parameters:",
		"//",
		"//   sampler2D albedo;",
		"//   samplerCUBE env;",
		"//   float fade;",
		"//   float3 lights[2];",
		"//   float4x4 worldViewProjection;",
		"//",
		"//",
		"// Registers:",
		"//",
		"//   Name                Reg   Size",
		"//   ------------------- ----- ----",
		"//   lights              c0       2",
		"//   fade                c2       1",
		"//   worldViewProjection c4       4",
		"//   albedo              s0       1",
		"//   env                 s1       1",
		"//",
		"",
		"    ps_3_0",
		"    dcl_2d s0",
		"    texld r0, v0, s0",
		"    pow oC0, r0, c2.x",
		"",
		"// approximately 4 instruction slots used (1 texture, 3 arithmetic)",
		"",
	}, "\n")
	got, err := Disassemble(code)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	// One slot prints "slot" without the s; no texture instruction, no bracket.
	single := stream(psVersion, ins(1, 0, dst(tColorOut, 0, maskAll, 0), src(tConst, 0, swzXYZW, 0)), endToken)
	got, err = Disassemble(single)
	if err != nil {
		t.Fatal(err)
	}
	if want := "    ps_3_0\n    mov oC0, c0\n\n// approximately 1 instruction slot used\n"; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

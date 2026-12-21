package d3d9asm

import (
	"encoding/binary"
	"strings"
	"testing"
	"time"
)

// rawCtab wraps CTAB block bytes (padded to DWORDs) into comment tokens.
func rawCtab(block []byte) []uint32 {
	for len(block)%4 != 0 {
		block = append(block, 0)
	}
	tokens := []uint32{0xFFFE | uint32(1+len(block)/4)<<16, 0x42415443}
	for i := 0; i < len(block); i += 4 {
		tokens = append(tokens, binary.LittleEndian.Uint32(block[i:]))
	}
	return tokens
}

// oneConstantBlock is a CTAB with one constant row at 28 and its type record
// at 48; extra bytes (member tables) follow at 64. Fields are set by the caller.
func oneConstantBlock(extra int) []byte {
	block := make([]byte, 64+extra)
	le := binary.LittleEndian
	le.PutUint32(block[0:], 28)
	le.PutUint32(block[12:], 1)  // one constant
	le.PutUint32(block[16:], 28) // rows at 28
	le.PutUint32(block[28+12:], 48)
	return block
}

func putType(block []byte, at, class, baseType, rows, columns, elements, members int, memberInfo uint32) {
	le := binary.LittleEndian
	for i, half := range []int{class, baseType, rows, columns, elements, members} {
		le.PutUint16(block[at+2*i:], uint16(half))
	}
	le.PutUint32(block[at+12:], memberInfo)
}

func ctabStream(block []byte) []byte {
	return stream(psVersion, rawCtab(block), ins(1, 0, dst(tTemp, 0, maskAll, 0), src(tConst, 0, swzXYZW, 0)), endToken)
}

// A struct whose members all point back at the struct itself expands to
// members^depth records without a total-work cap.
func TestCtabSelfReferenceFanOut(t *testing.T) {
	const members = 200
	block := oneConstantBlock(members * 8)
	putType(block, 48, classStruct, 0, 1, 1, 1, members, 64)
	for m := 0; m < members; m++ {
		binary.LittleEndian.PutUint32(block[64+8*m+4:], 48) // member type = the struct
	}
	code := ctabStream(block)
	start := time.Now()
	table := ParseConstantTable(code)
	if table.Err == nil {
		t.Fatal("fan-out table: want Err")
	}
	if _, err := Disassemble(code); err == nil {
		t.Fatal("Disassemble of a fan-out table: want error")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("took %v", time.Since(start))
	}
}

// Offsets near the top of the 32-bit range must not wrap in offset + size.
func TestCtabOffsetOverflow(t *testing.T) {
	for _, huge := range []uint32{0xFFFFFFFF, 0xFFFFFFF0, 0xFFFFFFFC, 0x7FFFFFFF, 0x7FFFFFF8, 0x80000000} {
		block := oneConstantBlock(64)
		le := binary.LittleEndian
		putType(block, 48, classStruct, 0, 1, 1, 1, 3, huge) // member table at huge
		le.PutUint32(block[28+16:], huge)                     // default at huge
		le.PutUint32(block[28:], huge)                        // name at huge
		table := ParseConstantTable(ctabStream(block))
		if table.Err != nil || len(table.Constants) != 1 {
			t.Fatalf("huge %#x: err %v, %d constants", huge, table.Err, len(table.Constants))
		}
		// the member table and the constant row at huge offsets
		block = oneConstantBlock(0)
		le.PutUint32(block[16:], huge)
		table = ParseConstantTable(ctabStream(block))
		if len(table.Constants) != 0 {
			t.Fatalf("huge row offset %#x: got %d constants", huge, len(table.Constants))
		}
		block = oneConstantBlock(0)
		le.PutUint32(block[28+12:], huge) // type record at huge
		table = ParseConstantTable(ctabStream(block))
		if len(table.Constants) != 1 || table.Constants[0].Type != nil {
			t.Fatalf("huge type offset %#x", huge)
		}
	}
}

// A struct-class constant keeps the program: the instruction text is whole,
// only the comment header is dropped.
func TestStructConstantKeepsProgram(t *testing.T) {
	block := oneConstantBlock(0)
	putType(block, 48, classStruct, 0, 1, 1, 1, 0, 0)
	text, err := Disassemble(ctabStream(block))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(text, "    ps_3_0\n") || !strings.Contains(text, "mov r0, c0") {
		t.Fatalf("unexpected text:\n%s", text)
	}
	if _, err := Parse(ctabStream(block)); err != nil {
		t.Fatal(err)
	}
}

// Bit 31 of a comment token is not part of the length: both readers refuse it.
// A comment that runs past the end is an error in both.
func TestCommentRule(t *testing.T) {
	good := rawCtab(oneConstantBlock(0))
	bit31 := append([]uint32(nil), good...)
	bit31[0] |= 0x80000000
	truncated := append([]uint32(nil), good[:len(good)-3]...)
	for name, tokens := range map[string][]uint32{"bit31": bit31, "truncated": truncated} {
		code := stream(psVersion, tokens, ins(1, 0, dst(tTemp, 0, maskAll, 0), src(tConst, 0, swzXYZW, 0)), endToken)
		if name == "truncated" {
			code = stream(psVersion, tokens)
		}
		if _, err := Parse(code); err == nil {
			t.Errorf("%s: Parse accepted it", name)
		}
		if table := ParseConstantTable(code); table.Err == nil {
			t.Errorf("%s: ParseConstantTable accepted it", name)
		}
	}
	if table := ParseConstantTable(stream(psVersion, good, endToken)); table.Err != nil || !table.Found {
		t.Errorf("good comment: err %v found %v", table.Err, table.Found)
	}
}

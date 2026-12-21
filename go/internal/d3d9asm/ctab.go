package d3d9asm

import (
	"encoding/binary"
	"fmt"
	"math"
)

// The constant table is the comment block with FourCC "CTAB" at the start of
// a shader (d3dx9shader.h D3DXSHADER_CONSTANTTABLE): a 28-byte header
// (Size, Creator, Version, Constants, ConstantInfo, Flags, Target; offsets
// are relative to the block after the FourCC), 20-byte D3DXSHADER_CONSTANTINFO
// rows and 16-byte D3DXSHADER_TYPEINFO records. This is the only reader of
// that format in the exporter (shaderdump.go sdParseCtab wraps it).

// ConstantTable is the parsed CTAB block. Strings keep their raw bytes.
type ConstantTable struct {
	Found           bool     // a CTAB block was among the leading comments
	CommentTags     []string // FourCC of every leading comment block, in order
	Size            uint32   // header Size field
	Version, Flags  uint32
	Creator, Target string
	Count           int // Constants field of the header
	Constants       []Constant
	Err             error // set when the table is malformed; Constants holds what was read before
}

// Constant is one D3DXSHADER_CONSTANTINFO row.
type Constant struct {
	Index      int // row number in the table
	Name       string
	Set        int // register set: 0 bool, 1 int4, 2 float4, 3 sampler
	Register   int
	Count      int // number of registers
	Reserved   int
	Type       *TypeInfo // nil when the type record lies outside the block
	Default    []byte    // default value bytes when HasDefault
	HasDefault bool
}

// TypeInfo is one D3DXSHADER_TYPEINFO record.
type TypeInfo struct {
	Class, Type, Rows, Columns, Elements int
	Members                              []Member
}

// Member is one struct member of a TypeInfo.
type Member struct {
	Name string
	Type *TypeInfo
}

// Header layout of the CTAB block.
const (
	ctabHeaderSize = 28
	ctabRowSize    = 20
	ctabTypeSize   = 16
	ctabMemberSize = 8
	ctabMaxDepth   = 6    // struct nesting followed at most this deep
	ctabMaxTypes   = 4096 // type records expanded per table, shared by all constants
	ctabMaxDefault = 64   // dwords kept of a default value
)

// commentLength is the one comment rule for both readers. A comment token
// holds D3DSIO_COMMENT in bits 0-15 and the length in DWORDs in bits 16-30
// (d3d9types.h D3DSI_COMMENTSIZE_MASK 0x7FFF0000, D3DSI_COMMENTSIZE_SHIFT 16);
// bit 31 is not part of the length and must be 0 (WDK "Comment Token").
func commentLength(token uint32) (int, error) {
	if token&0x80000000 != 0 {
		return 0, fmt.Errorf("comment token 0x%08x has bit 31 set", token)
	}
	return int((token >> 16) & 0x7FFF), nil
}

// ParseConstantTable walks the comment blocks that directly follow the
// version token and reads the CTAB block among them. Offsets that point
// outside the block give empty strings, a nil type or a short default (the
// rows are clamped to the block), never a panic. A malformed comment token,
// a truncated comment or a type table that expands past ctabMaxTypes records
// sets table.Err; what was read before it stays.
func ParseConstantTable(code []byte) *ConstantTable {
	table := &ConstantTable{}
	at := 4
	for at+4 <= len(code) {
		token := binary.LittleEndian.Uint32(code[at:])
		if token&0xFFFF != opComment {
			break
		}
		words, err := commentLength(token)
		if err != nil {
			table.Err = err
			break
		}
		length := words * 4
		if at+4+length > len(code) {
			table.Err = fmt.Errorf("comment at byte %d runs past the end", at)
			break
		}
		if length < 4 {
			at += 4 + length // no room for a FourCC: nothing to read
			continue
		}
		fourcc := string(code[at+4 : at+8])
		block := code[at+8 : at+4+length]
		at += 4 + length
		table.CommentTags = append(table.CommentTags, fourcc)
		if fourcc != "CTAB" || len(block) < ctabHeaderSize {
			continue
		}
		readTable(table, block)
	}
	return table
}

// fits reports whether size bytes at offset at lie inside the block; the
// sum is done in uint64, so it cannot wrap on any platform.
func fits(block []byte, at uint32, size uint64) bool {
	return uint64(at)+size <= uint64(len(block))
}

// readTable reads the header and the constant rows of one CTAB block of at
// least ctabHeaderSize bytes. Rows past the end of the block are dropped.
func readTable(table *ConstantTable, block []byte) {
	le := binary.LittleEndian
	table.Size = le.Uint32(block[0:])
	table.Version = le.Uint32(block[8:])
	table.Flags = le.Uint32(block[20:])
	table.Creator = cString(block, le.Uint32(block[4:]))
	table.Target = cString(block, le.Uint32(block[24:]))
	count := le.Uint32(block[12:])
	info := le.Uint32(block[16:])
	table.Found = true
	table.Count = int(min(count, math.MaxInt32))
	budget := ctabMaxTypes
	for i := uint32(0); i < count; i++ {
		rowAt := uint64(info) + ctabRowSize*uint64(i)
		if rowAt+ctabRowSize > uint64(len(block)) {
			break
		}
		row := int(rowAt) // below len(block), so it fits an int
		c := Constant{
			Index:    int(i),
			Name:     cString(block, le.Uint32(block[row:])),
			Set:      int(le.Uint16(block[row+4:])),
			Register: int(le.Uint16(block[row+6:])),
			Count:    int(le.Uint16(block[row+8:])),
			Reserved: int(le.Uint16(block[row+10:])),
		}
		typ, err := readType(block, le.Uint32(block[row+12:]), 0, &budget)
		if err != nil {
			table.Err = err
			return
		}
		c.Type = typ
		defaultAt := le.Uint32(block[row+16:])
		if defaultAt != 0 {
			// A default holds Count float4 registers, or the type's own
			// size for a non-struct type; at most ctabMaxDefault dwords are kept.
			dwords := c.Count * 4
			if c.Type != nil && len(c.Type.Members) == 0 {
				dwords = c.Type.Rows * c.Type.Columns * max(c.Type.Elements, 1)
			}
			dwords = max(1, min(dwords, ctabMaxDefault))
			c.Default = clampSlice(block, uint64(defaultAt), uint64(defaultAt)+4*uint64(dwords))
			c.HasDefault = true
		}
		table.Constants = append(table.Constants, c)
	}
}

// readType reads a type record and its struct members (followed up to
// ctabMaxDepth levels). A record outside the block gives nil. Every record
// read, shared or not, spends one unit of budget, so a table whose members
// point back at their parent or fan out over the same records returns an
// error instead of expanding without bound.
func readType(block []byte, at uint32, depth int, budget *int) (*TypeInfo, error) {
	if !fits(block, at, ctabTypeSize) {
		return nil, nil
	}
	if *budget <= 0 {
		return nil, fmt.Errorf("constant table expands more than %d type records", ctabMaxTypes)
	}
	*budget--
	le := binary.LittleEndian
	base := int(at)
	half := func(i int) int { return int(le.Uint16(block[base+2*i:])) }
	t := &TypeInfo{Class: half(0), Type: half(1), Rows: half(2), Columns: half(3), Elements: half(4)}
	members := half(5)
	memberInfo := le.Uint32(block[base+12:])
	if members == 0 || depth >= ctabMaxDepth || !fits(block, memberInfo, ctabMemberSize*uint64(members)) {
		return t, nil
	}
	for m := 0; m < members; m++ {
		entry := int(memberInfo) + ctabMemberSize*m // inside the block: checked above
		name := cString(block, le.Uint32(block[entry:]))
		typ, err := readType(block, le.Uint32(block[entry+4:]), depth+1, budget)
		if err != nil {
			return nil, err
		}
		t.Members = append(t.Members, Member{Name: name, Type: typ})
	}
	return t, nil
}

// cString reads a NUL-terminated string at offset at; offset 0 or one
// outside the block gives "".
func cString(block []byte, at uint32) string {
	if at == 0 || uint64(at) >= uint64(len(block)) {
		return ""
	}
	start := int(at)
	end := len(block)
	for i := start; i < len(block); i++ {
		if block[i] == 0 {
			end = i
			break
		}
	}
	return string(block[start:end])
}

// clampSlice is block[from:to] with both ends clamped into the slice.
func clampSlice(block []byte, from, to uint64) []byte {
	n := uint64(len(block))
	from = min(from, n)
	to = max(min(to, n), from)
	return block[from:to]
}

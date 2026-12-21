// Package d3d9asm turns a Direct3D 9 Shader Model 3 token stream (vs_3_0 /
// ps_3_0, as stored in the game's shader databases) into assembly text with
// the same instruction lines as D3DCompiler_47 D3DDisassemble (flags 0).
//
// The format is described in the WDK "Direct3D shader codes" pages and the
// d3d9types.h enums. Parse walks the tokens into a Program; Disassemble
// prints it. Every token read is bounds-checked: bad input gives an error,
// never a panic.
package d3d9asm

import (
	"encoding/binary"
	"fmt"
)

// Program is a parsed shader.
type Program struct {
	Pixel        bool     // ps_3_0 when true, vs_3_0 when false
	Major, Minor uint32   // shader model from the version token
	Comments     [][]byte // payloads of the comment blocks (the CTAB table among them)
	Instructions []Instruction
}

// Instruction is one instruction token with its operands.
type Instruction struct {
	Opcode    uint32   // D3DSIO_* number, bits 0-15 of the instruction token
	Control   uint32   // bits 16-23: comparison or texld variant
	Predicate *Operand // set when bit 28 says the instruction is predicated
	Dest      *Operand // nil for instructions without a destination
	Sources   []Operand
	Usage     uint32    // dcl only: the usage / sampler-type token
	Values    [4]uint32 // def, defi, defb only: the raw constant values
}

// Operand is one parameter token, with its relative-address token if any.
type Operand struct {
	Token    uint32
	Type     uint32 // register type, bits 28-30 plus bits 11-12 as bits 3-4
	Number   uint32 // register number, bits 0-10
	Relative bool   // bit 13: an address token follows
	Address  uint32 // the address token when Relative
}

// Version tokens: high word 0xFFFF for pixel, 0xFFFE for vertex shaders.
const (
	versionPixel  = 0xFFFF
	versionVertex = 0xFFFE
)

// Parse walks a token stream: version token, then comment blocks and
// instructions, up to the end token. Bytes after the end token are ignored.
func Parse(code []byte) (*Program, error) {
	tokens, err := readTokens(code)
	if err != nil {
		return nil, err
	}
	prog, err := parseVersion(tokens)
	if err != nil {
		return nil, err
	}
	pos := 1
	for {
		if pos >= len(tokens) {
			return nil, fmt.Errorf("no end token")
		}
		token := tokens[pos]
		opcode := token & 0xFFFF
		if opcode == opEnd {
			return prog, nil
		}
		if opcode == opComment {
			next, err := readComment(prog, tokens, pos)
			if err != nil {
				return nil, err
			}
			pos = next
			continue
		}
		next, err := readInstruction(prog, tokens, pos)
		if err != nil {
			return nil, fmt.Errorf("token %d: %w", pos, err)
		}
		pos = next
	}
}

// readTokens splits the bytes into little-endian 32-bit tokens.
func readTokens(code []byte) ([]uint32, error) {
	if len(code) == 0 || len(code)%4 != 0 {
		return nil, fmt.Errorf("bytecode length %d is not a positive multiple of 4", len(code))
	}
	tokens := make([]uint32, len(code)/4)
	for i := range tokens {
		tokens[i] = binary.LittleEndian.Uint32(code[i*4:])
	}
	return tokens, nil
}

// parseVersion reads the first token; only shader model 3.0 is supported.
func parseVersion(tokens []uint32) (*Program, error) {
	version := tokens[0]
	kind := version >> 16
	major := (version >> 8) & 0xFF
	minor := version & 0xFF
	if kind != versionPixel && kind != versionVertex {
		return nil, fmt.Errorf("version token 0x%08x is not a vertex or pixel shader", version)
	}
	if major != 3 || minor != 0 {
		return nil, fmt.Errorf("shader model %d.%d is not supported (only 3.0)", major, minor)
	}
	prog := &Program{Pixel: kind == versionPixel, Major: major, Minor: minor}
	return prog, nil
}

// readComment keeps a comment block: its length in tokens is in bits 16-30.
func readComment(prog *Program, tokens []uint32, pos int) (int, error) {
	length, err := commentLength(tokens[pos])
	if err != nil {
		return 0, fmt.Errorf("token %d: %w", pos, err)
	}
	end := pos + 1 + length
	if end > len(tokens) {
		return 0, fmt.Errorf("comment at token %d runs past the end", pos)
	}
	payload := make([]byte, 0, length*4)
	for _, token := range tokens[pos+1 : end] {
		payload = binary.LittleEndian.AppendUint32(payload, token)
	}
	prog.Comments = append(prog.Comments, payload)
	return end, nil
}

// readInstruction decodes one instruction; its operand count in tokens is in
// bits 24-27, and the operands must use exactly that many tokens.
func readInstruction(prog *Program, tokens []uint32, pos int) (int, error) {
	token := tokens[pos]
	opcode := token & 0xFFFF
	info, known := opcodes[opcode]
	if !known {
		return 0, fmt.Errorf("unknown opcode %d", opcode)
	}
	length := int((token >> 24) & 0xF)
	end := pos + 1 + length
	if end > len(tokens) {
		return 0, fmt.Errorf("%s runs past the end", info.name)
	}
	body := tokens[pos+1 : end]
	inst := Instruction{Opcode: opcode, Control: (token >> 16) & 0xFF}
	predicated := token&(1<<28) != 0
	var err error
	switch info.kind {
	case kindDcl:
		err = readDcl(&inst, body)
	case kindDef, kindDefI:
		err = readDef(&inst, body, 4)
	case kindDefB:
		err = readDef(&inst, body, 1)
	default:
		err = readOperands(&inst, info, predicated, body)
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", info.name, err)
	}
	prog.Instructions = append(prog.Instructions, inst)
	return end, nil
}

// readDcl reads the usage token and the declared register.
func readDcl(inst *Instruction, body []uint32) error {
	if len(body) != 2 {
		return fmt.Errorf("dcl has %d tokens, want 2", len(body))
	}
	inst.Usage = body[0]
	dest := decodeOperand(body[1])
	if dest.Relative {
		return fmt.Errorf("relative register in dcl")
	}
	inst.Dest = &dest
	return nil
}

// readDef reads the defined register and its raw values (4 for def / defi,
// 1 for defb).
func readDef(inst *Instruction, body []uint32, values int) error {
	if len(body) != 1+values {
		return fmt.Errorf("has %d tokens, want %d", len(body), 1+values)
	}
	dest := decodeOperand(body[0])
	if dest.Relative {
		return fmt.Errorf("relative register in a constant definition")
	}
	inst.Dest = &dest
	copy(inst.Values[:], body[1:])
	return nil
}

// readOperands reads destination, predicate and sources in that order. Each
// operand is one token, plus one address token when its bit 13 is set.
func readOperands(inst *Instruction, info opInfo, predicated bool, body []uint32) error {
	pos := 0
	if info.hasDest {
		dest, next, err := takeOperand(body, pos)
		if err != nil {
			return err
		}
		inst.Dest = &dest
		pos = next
	}
	if predicated {
		pred, next, err := takeOperand(body, pos)
		if err != nil {
			return err
		}
		inst.Predicate = &pred
		pos = next
	}
	for pos < len(body) {
		src, next, err := takeOperand(body, pos)
		if err != nil {
			return err
		}
		inst.Sources = append(inst.Sources, src)
		pos = next
	}
	if len(inst.Sources) != info.srcs {
		return fmt.Errorf("has %d source operands, want %d", len(inst.Sources), info.srcs)
	}
	return nil
}

// takeOperand reads the operand at pos and returns the position after it.
func takeOperand(body []uint32, pos int) (Operand, int, error) {
	if pos >= len(body) {
		return Operand{}, 0, fmt.Errorf("missing operand")
	}
	op := decodeOperand(body[pos])
	pos++
	if op.Relative {
		if pos >= len(body) {
			return Operand{}, 0, fmt.Errorf("missing address token")
		}
		op.Address = body[pos]
		pos++
	}
	return op, pos, nil
}

// decodeOperand splits a parameter token into register type, number and the
// relative-addressing flag.
func decodeOperand(token uint32) Operand {
	regType := ((token >> 28) & 0x7) | ((token >> 8) & 0x18)
	return Operand{
		Token:    token,
		Type:     regType,
		Number:   token & 0x7FF,
		Relative: token&(1<<13) != 0,
	}
}

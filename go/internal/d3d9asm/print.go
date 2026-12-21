package d3d9asm

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Disassemble parses a token stream and prints the whole D3DDisassemble
// (flags 0) text: the comment header from the constant table, the version
// line ("    ps_3_0"), one line per instruction, and the slot footer. Every
// line ends in "\n". The DLL blob also ends in one NUL byte, which is not
// part of this text.
func Disassemble(code []byte) (string, error) {
	prog, err := Parse(code)
	if err != nil {
		return "", err
	}
	table := ParseConstantTable(code)
	if table.Err != nil {
		return "", table.Err
	}
	header, err := headerText(table)
	if errors.Is(err, errStructConstant) {
		// D3DCompiler's text for a struct constant is not settled (no
		// Microsoft doc gives it), so this shader keeps its valid
		// instruction text and loses only the comment header.
		header = ""
	} else if err != nil {
		return "", err
	}
	body, err := prog.InstructionText()
	if err != nil {
		return "", err
	}
	return header + body + prog.footerText(), nil
}

// baseIndent is the indent of every line outside flow control; each open
// if / loop / rep adds indentStep.
const (
	baseIndent = 4
	indentStep = 2
)

// InstructionText prints the version line and the instruction lines.
func (prog *Program) InstructionText() (string, error) {
	var out strings.Builder
	shaderKind := "vs"
	if prog.Pixel {
		shaderKind = "ps"
	}
	fmt.Fprintf(&out, "%s%s_%d_%d\n", strings.Repeat(" ", baseIndent), shaderKind, prog.Major, prog.Minor)
	depth := 0
	for i := range prog.Instructions {
		inst := &prog.Instructions[i]
		text, err := prog.instructionLine(inst)
		if err != nil {
			return "", fmt.Errorf("instruction %d: %w", i, err)
		}
		flow := opcodes[inst.Opcode].flow
		lineDepth := depth
		switch flow {
		case flowOpen:
			depth++
		case flowMid:
			lineDepth = depth - 1
		case flowClose:
			depth--
			lineDepth = depth
		}
		if lineDepth < 0 {
			return "", fmt.Errorf("instruction %d: %s without an open block", i, text)
		}
		out.WriteString(strings.Repeat(" ", baseIndent+indentStep*lineDepth))
		out.WriteString(text)
		out.WriteString("\n")
	}
	return out.String(), nil
}

// instructionLine prints one instruction without indent.
func (prog *Program) instructionLine(inst *Instruction) (string, error) {
	info := opcodes[inst.Opcode]
	switch info.kind {
	case kindDcl:
		return prog.dclLine(inst)
	case kindDef, kindDefI, kindDefB:
		return prog.defLine(inst, info)
	}
	name, err := opcodeName(inst, info)
	if err != nil {
		return "", err
	}
	var operands []string
	if inst.Dest != nil {
		suffix, err := destModifiers(inst.Dest.Token)
		if err != nil {
			return "", err
		}
		name += suffix
		dest, err := prog.destText(inst.Dest)
		if err != nil {
			return "", err
		}
		operands = append(operands, dest)
	}
	for i := range inst.Sources {
		src, err := prog.sourceText(&inst.Sources[i])
		if err != nil {
			return "", err
		}
		operands = append(operands, src)
	}
	line := name
	if len(operands) > 0 {
		line += " " + strings.Join(operands, ", ")
	}
	if inst.Predicate != nil {
		pred, err := prog.sourceText(inst.Predicate)
		if err != nil {
			return "", err
		}
		line = "(" + pred + ") " + line
	}
	return line, nil
}

// opcodeName is the mnemonic with the control suffix: if_lt / break_ge /
// setp_eq for comparisons, texldp / texldb for texld variants.
func opcodeName(inst *Instruction, info opInfo) (string, error) {
	switch info.control {
	case ctrlCompare:
		suffix, ok := compareSuffix[inst.Control]
		if !ok {
			return "", fmt.Errorf("%s: unknown comparison %d", info.name, inst.Control)
		}
		return info.name + suffix, nil
	case ctrlTexld:
		suffix, ok := texldSuffix[inst.Control]
		if !ok {
			return "", fmt.Errorf("texld: unknown variant %d", inst.Control)
		}
		return info.name + suffix, nil
	}
	return info.name, nil
}

// destModifiers is the suffix for the destination modifier bits 20-23 in the
// order _sat, _pp, _centroid. A result shift (bits 24-27) is SM1 only and is
// an error here.
func destModifiers(token uint32) (string, error) {
	shift := (token >> 24) & 0xF
	if shift != 0 {
		return "", fmt.Errorf("result shift %d is not valid in shader model 3", shift)
	}
	mods := (token >> 20) & 0xF
	suffix := ""
	if mods&1 != 0 {
		suffix += "_sat"
	}
	if mods&2 != 0 {
		suffix += "_pp"
	}
	if mods&4 != 0 {
		suffix += "_centroid"
	}
	if mods&8 != 0 {
		return "", fmt.Errorf("unknown destination modifier bits 0x%x", mods)
	}
	return suffix, nil
}

// dclLine prints a declaration: "dcl_2d s0" for samplers, "dcl vFace" for
// misc registers, "dcl_texcoord1 v1.xy" (usage, index when not 0, register
// with its write mask) for everything else.
func (prog *Program) dclLine(inst *Instruction) (string, error) {
	dest := inst.Dest
	suffix, err := destModifiers(dest.Token)
	if err != nil {
		return "", err
	}
	reg, err := prog.destText(dest)
	if err != nil {
		return "", err
	}
	switch dest.Type {
	case regSampler:
		textureType := (inst.Usage >> 27) & 0xF
		name, ok := samplerNames[textureType]
		if !ok {
			return "", fmt.Errorf("dcl: unknown sampler type %d", textureType)
		}
		return "dcl_" + name + suffix + " " + reg, nil
	case regMisc:
		return "dcl" + suffix + " " + reg, nil
	}
	usage := inst.Usage & 0x1F
	usageIndex := (inst.Usage >> 16) & 0xF
	name, ok := usageNames[usage]
	if !ok {
		return "", fmt.Errorf("dcl: unknown usage %d", usage)
	}
	if usageIndex != 0 {
		name += strconv.FormatUint(uint64(usageIndex), 10)
	}
	return "dcl_" + name + suffix + " " + reg, nil
}

// defLine prints a constant definition: def with 4 floats, defi with 4
// signed integers, defb with true / false.
func (prog *Program) defLine(inst *Instruction, info opInfo) (string, error) {
	reg, err := prog.registerName(inst.Dest)
	if err != nil {
		return "", err
	}
	var values []string
	switch info.kind {
	case kindDef:
		for _, bits := range inst.Values {
			values = append(values, formatFloat(math.Float32frombits(bits)))
		}
	case kindDefI:
		for _, bits := range inst.Values {
			values = append(values, strconv.FormatInt(int64(int32(bits)), 10))
		}
	case kindDefB:
		if inst.Values[0] != 0 {
			values = append(values, "true")
		} else {
			values = append(values, "false")
		}
	}
	return info.name + " " + reg + ", " + strings.Join(values, ", "), nil
}

// destText is the register followed by its write mask (bits 16-19); a full
// mask .xyzw is not printed.
func (prog *Program) destText(dest *Operand) (string, error) {
	reg, err := prog.registerName(dest)
	if err != nil {
		return "", err
	}
	if dest.Relative {
		addr, err := prog.addressText(dest.Address)
		if err != nil {
			return "", err
		}
		reg += "[" + addr + "]"
	}
	mask := (dest.Token >> 16) & 0xF
	if mask == 0xF {
		return reg, nil
	}
	letters := ""
	for i := 0; i < 4; i++ {
		if mask&(1<<i) != 0 {
			letters += componentLetters[i : i+1]
		}
	}
	return reg + "." + letters, nil
}

// Source modifiers (D3DSPSM_*) legal in shader model 3.
const (
	srcModNone   = 0
	srcModNeg    = 1
	srcModAbs    = 11
	srcModAbsNeg = 12
	srcModNot    = 13
)

// sourceText prints a source operand: modifier prefix (-, !), register,
// relative address in brackets, _abs, then the swizzle.
func (prog *Program) sourceText(src *Operand) (string, error) {
	reg, err := prog.registerName(src)
	if err != nil {
		return "", err
	}
	prefix := ""
	suffix := ""
	modifier := (src.Token >> 24) & 0xF
	switch modifier {
	case srcModNone:
	case srcModNeg:
		prefix = "-"
	case srcModAbs:
		suffix = "_abs"
	case srcModAbsNeg:
		prefix = "-"
		suffix = "_abs"
	case srcModNot:
		prefix = "!"
	default:
		return "", fmt.Errorf("source modifier %d is not valid in shader model 3", modifier)
	}
	text := prefix + reg
	if src.Relative {
		addr, err := prog.addressText(src.Address)
		if err != nil {
			return "", err
		}
		text += "[" + addr + "]"
	}
	text += suffix
	text += swizzleText((src.Token >> 16) & 0xFF)
	return text, nil
}

// swizzleText prints a source swizzle (2 bits per component, x first): the
// identity .xyzw is not printed, four equal components print as one letter,
// anything else prints all four.
func swizzleText(swizzle uint32) string {
	const identity = 0xE4 // x=0, y=1, z=2, w=3
	if swizzle == identity {
		return ""
	}
	first := swizzle & 3
	replicate := true
	letters := ""
	for i := 0; i < 4; i++ {
		component := (swizzle >> (2 * i)) & 3
		if component != first {
			replicate = false
		}
		letters += componentLetters[component : component+1]
	}
	if replicate {
		return "." + letters[:1]
	}
	return "." + letters
}

// addressText prints the register of a relative-address token: "a0.x"
// (the component is the first swizzle selector) or "aL".
func (prog *Program) addressText(token uint32) (string, error) {
	addr := decodeOperand(token)
	reg, err := prog.registerName(&addr)
	if err != nil {
		return "", err
	}
	if addr.Type == regLoop {
		return reg, nil
	}
	component := (token >> 16) & 3
	return reg + "." + componentLetters[component:component+1], nil
}

// registerName prints the register type and number: r0, c12, oC0, s3, and
// the fixed names aL, oDepth, vPos, vFace, oPos, oFog, oPts.
func (prog *Program) registerName(op *Operand) (string, error) {
	switch op.Type {
	case regAddr:
		if prog.Pixel {
			return "t" + strconv.FormatUint(uint64(op.Number), 10), nil
		}
		return "a" + strconv.FormatUint(uint64(op.Number), 10), nil
	case regLoop:
		return "aL", nil
	case regDepthOut:
		return "oDepth", nil
	case regRastOut:
		name, ok := rastOutNames[op.Number]
		if !ok {
			return "", fmt.Errorf("unknown rasterizer output %d", op.Number)
		}
		return name, nil
	case regMisc:
		name, ok := miscNames[op.Number]
		if !ok {
			return "", fmt.Errorf("unknown misc register %d", op.Number)
		}
		return name, nil
	}
	prefix, ok := registerPrefix[op.Type]
	if !ok {
		return "", fmt.Errorf("unknown register type %d", op.Type)
	}
	number := op.Number + constBankOffset[op.Type]
	return prefix + strconv.FormatUint(uint64(number), 10), nil
}

// formatFloat prints a float like the C runtime's "%.9g" on Windows: 9
// significant digits, trailing zeros dropped, exponent with at least 3
// digits (9.99999997e-007), -0 kept as "-0".
func formatFloat(value float32) string {
	text := strconv.FormatFloat(float64(value), 'g', 9, 64)
	ePos := strings.IndexByte(text, 'e')
	if ePos < 0 {
		return text
	}
	mantissa := text[:ePos]
	sign := text[ePos+1 : ePos+2]
	digits := text[ePos+2:]
	for len(digits) < 3 {
		digits = "0" + digits
	}
	return mantissa + "e" + sign + digits
}

package d3d9asm

// Tables of the D3D9 shader token format (values of the d3d9types.h enums
// D3DSHADER_INSTRUCTION_OPCODE_TYPE, D3DSHADER_PARAM_REGISTER_TYPE,
// D3DDECLUSAGE and D3DSAMPLER_TEXTURE_TYPE). Only the Shader Model 3 subset is
// listed: an opcode or register type missing here is an error, the same
// contract as a failed D3DDisassemble call.

// opKind says how the operand tokens of an instruction are laid out.
type opKind int

const (
	kindNormal opKind = iota // optional destination, then sources
	kindDcl                  // usage token + destination
	kindDef                  // destination + 4 float32 values
	kindDefI                 // destination + 4 int32 values
	kindDefB                 // destination + 1 bool value
)

// flowKind says how an instruction moves the indent of the listing.
type flowKind int

const (
	flowNone  flowKind = iota
	flowOpen           // if, ifc, loop, rep: lines after it are indented 2 more
	flowMid            // else: printed one level out, lines after it stay in
	flowClose          // endif, endloop, endrep: printed one level out
)

// cmpKind says whether the control bits 16-23 carry a comparison (ifc,
// breakc, setp) or a texld variant.
type cmpKind int

const (
	ctrlNone cmpKind = iota
	ctrlCompare
	ctrlTexld
)

// opInfo is one row of the opcode table.
type opInfo struct {
	name    string
	kind    opKind
	hasDest bool
	srcs    int // number of source operands for kindNormal
	flow    flowKind
	control cmpKind
}

// Opcode numbers used outside the table.
const (
	opComment = 0xFFFE
	opEnd     = 0xFFFF
)

// opcodes maps a D3DSIO_* opcode number to its row. SM1-only opcodes
// (tex*, cnd, bem, phase, ...) are left out on purpose.
var opcodes = map[uint32]opInfo{
	0:  {name: "nop"},
	1:  {name: "mov", hasDest: true, srcs: 1},
	2:  {name: "add", hasDest: true, srcs: 2},
	3:  {name: "sub", hasDest: true, srcs: 2},
	4:  {name: "mad", hasDest: true, srcs: 3},
	5:  {name: "mul", hasDest: true, srcs: 2},
	6:  {name: "rcp", hasDest: true, srcs: 1},
	7:  {name: "rsq", hasDest: true, srcs: 1},
	8:  {name: "dp3", hasDest: true, srcs: 2},
	9:  {name: "dp4", hasDest: true, srcs: 2},
	10: {name: "min", hasDest: true, srcs: 2},
	11: {name: "max", hasDest: true, srcs: 2},
	12: {name: "slt", hasDest: true, srcs: 2},
	13: {name: "sge", hasDest: true, srcs: 2},
	14: {name: "exp", hasDest: true, srcs: 1},
	15: {name: "log", hasDest: true, srcs: 1},
	16: {name: "lit", hasDest: true, srcs: 1},
	17: {name: "dst", hasDest: true, srcs: 2},
	18: {name: "lrp", hasDest: true, srcs: 3},
	19: {name: "frc", hasDest: true, srcs: 1},
	20: {name: "m4x4", hasDest: true, srcs: 2},
	21: {name: "m4x3", hasDest: true, srcs: 2},
	22: {name: "m3x4", hasDest: true, srcs: 2},
	23: {name: "m3x3", hasDest: true, srcs: 2},
	24: {name: "m3x2", hasDest: true, srcs: 2},
	25: {name: "call", srcs: 1},
	26: {name: "callnz", srcs: 2},
	27: {name: "loop", srcs: 2, flow: flowOpen},
	28: {name: "ret"},
	29: {name: "endloop", flow: flowClose},
	30: {name: "label", srcs: 1},
	31: {name: "dcl", kind: kindDcl},
	32: {name: "pow", hasDest: true, srcs: 2},
	33: {name: "crs", hasDest: true, srcs: 2},
	34: {name: "sgn", hasDest: true, srcs: 3},
	35: {name: "abs", hasDest: true, srcs: 1},
	36: {name: "nrm", hasDest: true, srcs: 1},
	37: {name: "sincos", hasDest: true, srcs: 1}, // SM3 form: no helper constants
	38: {name: "rep", srcs: 1, flow: flowOpen},
	39: {name: "endrep", flow: flowClose},
	40: {name: "if", srcs: 1, flow: flowOpen},
	41: {name: "if", srcs: 2, flow: flowOpen, control: ctrlCompare}, // ifc prints as if_gt, if_lt, ...
	42: {name: "else", flow: flowMid},
	43: {name: "endif", flow: flowClose},
	44: {name: "break"},
	45: {name: "break", srcs: 2, control: ctrlCompare}, // breakc prints as break_gt, ...
	46: {name: "mova", hasDest: true, srcs: 1},
	47: {name: "defb", kind: kindDefB},
	48: {name: "defi", kind: kindDefI},
	65: {name: "texkill", hasDest: true}, // its one register is coded as a destination token
	66: {name: "texld", hasDest: true, srcs: 2, control: ctrlTexld},
	78: {name: "expp", hasDest: true, srcs: 1},
	79: {name: "logp", hasDest: true, srcs: 1},
	81: {name: "def", kind: kindDef},
	88: {name: "cmp", hasDest: true, srcs: 3},
	90: {name: "dp2add", hasDest: true, srcs: 3},
	91: {name: "dsx", hasDest: true, srcs: 1},
	92: {name: "dsy", hasDest: true, srcs: 1},
	93: {name: "texldd", hasDest: true, srcs: 4},
	94: {name: "setp", hasDest: true, srcs: 2, control: ctrlCompare},
	95: {name: "texldl", hasDest: true, srcs: 2},
	96: {name: "breakp", srcs: 1},
}

// compareSuffix is the text of the comparison in control bits 16-23
// (D3DSHADER_COMPARISON: 1 gt, 2 eq, 3 ge, 4 lt, 5 ne, 6 le).
var compareSuffix = map[uint32]string{
	1: "_gt",
	2: "_eq",
	3: "_ge",
	4: "_lt",
	5: "_ne",
	6: "_le",
}

// texldSuffix is the texld variant in control bits 16-23 (0 plain,
// 1 projected, 2 biased).
var texldSuffix = map[uint32]string{
	0: "",
	1: "p",
	2: "b",
}

// Register types (D3DSPR_*) that need a rule of their own.
const (
	regTemp      = 0
	regInput     = 1
	regConst     = 2
	regAddr      = 3 // a# in a vertex shader, t# in a pixel shader
	regRastOut   = 4
	regAttrOut   = 5
	regOutput    = 6
	regConstInt  = 7
	regColorOut  = 8
	regDepthOut  = 9
	regSampler   = 10
	regConst2    = 11
	regConst3    = 12
	regConst4    = 13
	regConstBool = 14
	regLoop      = 15
	regMisc      = 17
	regLabel     = 18
	regPredicate = 19
)

// registerPrefix is the printed name of each register type that is followed
// by its number. Types without a number (aL, oDepth, vPos, vFace, rastout)
// are handled in registerName.
var registerPrefix = map[uint32]string{
	regTemp:      "r",
	regInput:     "v",
	regConst:     "c",
	regAttrOut:   "oD",
	regOutput:    "o",
	regConstInt:  "i",
	regColorOut:  "oC",
	regSampler:   "s",
	regConst2:    "c",
	regConst3:    "c",
	regConst4:    "c",
	regConstBool: "b",
	regLabel:     "l",
	regPredicate: "p",
}

// constBankOffset is the first register number of the four float constant
// banks (D3DSPR_CONST, CONST2, CONST3, CONST4 each hold 2048 registers).
var constBankOffset = map[uint32]uint32{
	regConst2: 2048,
	regConst3: 4096,
	regConst4: 6144,
}

// rastOutNames are the rasterizer outputs by register number.
var rastOutNames = map[uint32]string{
	0: "oPos",
	1: "oFog",
	2: "oPts",
}

// miscNames are the misc registers by number (D3DSMO_POSITION, D3DSMO_FACE).
var miscNames = map[uint32]string{
	0: "vPos",
	1: "vFace",
}

// usageNames is D3DDECLUSAGE, the name after "dcl_".
var usageNames = map[uint32]string{
	0:  "position",
	1:  "blendweight",
	2:  "blendindices",
	3:  "normal",
	4:  "psize",
	5:  "texcoord",
	6:  "tangent",
	7:  "binormal",
	8:  "tessfactor",
	9:  "positiont",
	10: "color",
	11: "fog",
	12: "depth",
	13: "sample",
}

// samplerNames is D3DSAMPLER_TEXTURE_TYPE, the name after "dcl_" on s#.
var samplerNames = map[uint32]string{
	2: "2d",
	3: "cube",
	4: "volume",
}

// componentLetters are the four components in swizzle / mask order.
const componentLetters = "xyzw"

// slotCosts are the instruction slots of the opcodes that do not cost 1
// (the footer "approximately N instruction slots used"). dcl / def / defi /
// defb cost nothing. nrm, pow, sincos, dp2add, ifc and texldl were measured
// on the Arica dump; the others are the documented shader model 3 slot
// counts, checked by the Windows oracle test where they occur.
var slotCosts = map[uint32]int{
	16: 3, // lit
	20: 4, // m4x4
	21: 3, // m4x3
	22: 4, // m3x4
	23: 3, // m3x3
	24: 2, // m3x2
	25: 2, // call
	26: 3, // callnz
	27: 3, // loop
	29: 2, // endloop
	30: 0, // label
	31: 0, // dcl
	32: 3, // pow
	33: 2, // crs
	34: 3, // sgn
	36: 3, // nrm
	37: 8, // sincos
	38: 3, // rep
	39: 2, // endrep
	40: 3, // if (bool)
	41: 3, // ifc
	45: 3, // breakc
	47: 0, // defb
	48: 0, // defi
	81: 0, // def
	90: 2, // dp2add
	91: 2, // dsx
	92: 2, // dsy
	93: 3, // texldd
	95: 2, // texldl
	96: 3, // breakp
}

// textureOps are the opcodes whose slots count as texture slots (texkill
// counts as arithmetic).
var textureOps = map[uint32]bool{
	66: true, // texld, texldp, texldb
	93: true, // texldd
	95: true, // texldl
}

// slotCost is the slot cost of one instruction and whether it is a texture
// instruction.
func slotCost(opcode uint32) (int, bool) {
	cost, listed := slotCosts[opcode]
	if !listed {
		cost = 1
	}
	return cost, textureOps[opcode]
}

package shsurvey

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// emu.py: the numeric interpreter of D3DDisassemble text.

// CtabEntry is one constant of a Prog's constant table: set ('float4', 'sampler', ...), register and count.
type CtabEntry struct {
	Name  string
	Set   string
	Reg   int
	Count int
}

// Instr is one instruction of a Prog: (op, args, line).
type Instr struct {
	Op   string
	Args []string
	Line string

	base  string
	sat   bool
	parts []string
	src   []srcOperand // parsed lazily, one per Args entry
	done  []bool
}

// DclEntry is one declared input / output register and its texcoord index.
type DclEntry struct {
	Reg string
	Idx int
}

// Prog is emu.Prog. Ctab, Dcl and Defs keep Python's dict insertion order.
type Prog struct {
	Ctab     []CtabEntry // insertion order; a repeated name replaces its entry in place
	Dcl      []DclEntry
	Defs     map[string][]float64
	DefOrder []string
	Ins      []*Instr
}

// CtabByName is Prog.ctab[name].
func (p *Prog) CtabByName(name string) (CtabEntry, bool) {
	for _, e := range p.Ctab {
		if e.Name == name {
			return e, true
		}
	}
	return CtabEntry{}, false
}

// DclIndex is Prog.dcl.get(reg).
func (p *Prog) DclIndex(reg string) (int, bool) {
	for _, e := range p.Dcl {
		if e.Reg == reg {
			return e.Idx, true
		}
	}
	return 0, false
}

var (
	emuCtabRe = regexp.MustCompile(`(?m)^  (\w+)\s+set=(\w+)\s+reg=(\d+) count=(\d+)`)
	emuDclRe  = regexp.MustCompile(`^dcl_texcoord(\d*) ([vo]\d+)`)
)

// NewProgFile is emu.Prog(path).
func NewProgFile(path string) (*Prog, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return NewProg(string(b))
}

// NewProg is emu.Prog on the file's text.
func NewProg(text string) (p *Prog, err error) {
	err = catch(func() {
		p = &Prog{Defs: map[string][]float64{}}
		for _, m := range emuCtabRe.FindAllStringSubmatch(text, -1) {
			reg, _ := strconv.Atoi(m[3])
			cnt, _ := strconv.Atoi(m[4])
			e := CtabEntry{Name: m[1], Set: m[2], Reg: reg, Count: cnt}
			replaced := false
			for i := range p.Ctab {
				if p.Ctab[i].Name == e.Name {
					p.Ctab[i] = e
					replaced = true
					break
				}
			}
			if !replaced {
				p.Ctab = append(p.Ctab, e)
			}
		}
		parts := strings.Split(text, "---- disassembly ----")
		if len(parts) < 2 {
			raise("IndexError: list index out of range")
		}
		for _, line := range pySplitLines(parts[1]) {
			line = pyStrip(line)
			if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "ps_3_0") || strings.HasPrefix(line, "vs_3_0") {
				continue
			}
			op, rest := partition(line, ' ')
			if strings.HasPrefix(op, "dcl") {
				if m := emuDclRe.FindStringSubmatch(line); m != nil {
					idx := dclIndex(m[1])
					set := false
					for i := range p.Dcl {
						if p.Dcl[i].Reg == m[2] {
							p.Dcl[i].Idx = idx
							set = true
						}
					}
					if !set {
						p.Dcl = append(p.Dcl, DclEntry{m[2], idx})
					}
				}
				continue
			}
			rawArgs := strings.Split(rest, ",")
			args := make([]string, len(rawArgs))
			for i, a := range rawArgs {
				args[i] = pyStrip(a)
			}
			if op == "def" {
				vals := make([]float64, 0, 4)
				for _, x := range args[1:] {
					vals = append(vals, pyFloat(x))
				}
				if _, ok := p.Defs[args[0]]; !ok {
					p.DefOrder = append(p.DefOrder, args[0])
				}
				p.Defs[args[0]] = vals
				continue
			}
			p.Ins = append(p.Ins, newInstr(op, args, line))
		}
	})
	return
}

func newInstr(op string, args []string, line string) *Instr {
	parts := strings.Split(op, "_")
	in := &Instr{Op: op, Args: args, Line: line, base: parts[0], parts: parts}
	for _, x := range parts {
		if x == "sat" {
			in.sat = true
		}
	}
	in.src = make([]srcOperand, len(args))
	in.done = make([]bool, len(args))
	return in
}

// srcOperand is a parsed source operand of emu.source.
type srcOperand struct {
	ok       bool
	negate   bool
	face     bool
	file     byte
	number   int
	indexed  bool
	indexCmp int
	abs      bool
	swizzle  string
}

func parseSrc(arg string) srcOperand {
	var o srcOperand
	if strings.HasPrefix(arg, "-") {
		o.negate = true
		arg = arg[1:]
	}
	if strings.HasPrefix(arg, "vFace") {
		rest := arg[5:]
		if strings.HasPrefix(rest, "_abs") {
			o.abs = true
			rest = rest[4:]
		}
		sw := ""
		if rest != "" {
			if rest[0] != '.' || len(rest) < 2 || !allIn(rest[1:], "xyzw") {
				return o
			}
			sw = rest[1:]
		}
		o.face, o.ok = true, true
		o.swizzle = sw
		return o
	}
	if len(arg) < 2 || !strings.ContainsRune("rcvs", rune(arg[0])) || !isDigit(arg[1]) {
		return o
	}
	o.file = arg[0]
	i := 1
	for i < len(arg) && isDigit(arg[i]) {
		i++
	}
	o.number, _ = strconv.Atoi(arg[1:i])
	rest := arg[i:]
	if strings.HasPrefix(rest, "[a0.") {
		if len(rest) < 6 || rest[5] != ']' || !strings.ContainsRune("xyzw", rune(rest[4])) {
			return o
		}
		o.indexed = true
		o.indexCmp = swIndex[rest[4]]
		rest = rest[6:]
	}
	if strings.HasPrefix(rest, "_abs") {
		o.abs = true
		rest = rest[4:]
	}
	if rest != "" {
		if rest[0] != '.' || len(rest) < 2 || !allIn(rest[1:], "xyzw") {
			return o
		}
		o.swizzle = rest[1:]
	}
	o.ok = true
	return o
}

func allIn(s, set string) bool {
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune(set, rune(s[i])) {
			return false
		}
	}
	return true
}

// Regs is the register file of a run (a defaultdict of four zeros).
type Regs map[string][4]float64

// Get is regs[name].
func (r Regs) Get(name string) [4]float64 { return r[name] }

func (in *Instr) source(i int, regs Regs) [4]float64 {
	if !in.done[i] {
		in.src[i] = parseSrc(in.Args[i])
		in.done[i] = true
	}
	return evalSrc(in.src[i], in.Args[i], regs)
}

func evalSrc(o srcOperand, arg string, regs Regs) [4]float64 {
	if !o.ok {
		raise("AssertionError: %s", arg)
	}
	var value [4]float64
	var swizzle string
	if o.face {
		value, swizzle = regs["vFace"], o.swizzle
	} else {
		number := o.number
		if o.indexed {
			a0 := regs["a0"][o.indexCmp]
			if math.IsNaN(a0) || math.IsInf(a0, 0) {
				raiseErr(fmt.Errorf("%w: cannot convert to int", ErrValue))
			}
			number += int(a0)
		}
		value, swizzle = regs[string(o.file)+strconv.Itoa(number)], o.swizzle
	}
	if swizzle == "" {
		swizzle = "xyzw"
	}
	if len(swizzle) < 4 {
		swizzle += strings.Repeat(swizzle[len(swizzle)-1:], 4-len(swizzle))
	}
	var out [4]float64
	for i := 0; i < 4; i++ {
		out[i] = value[swIndex[swizzle[i]]]
	}
	if o.abs {
		for i := range out {
			out[i] = math.Abs(out[i])
		}
	}
	if o.negate {
		for i := range out {
			out[i] = -out[i]
		}
	}
	return out
}

// TexFunc is the texture callback of emu.run: (sampler register name such as "s1", coordinate source, load op).
type TexFunc func(sampler string, coordinate [4]float64, kind string) [4]float64

var destRe = regexp.MustCompile(`^(\w+?)(?:\.([xyzw]+))?$`)

func sat01(x float64) float64 { return PyMin(1.0, PyMax(0.0, x)) }

// Run is emu.run. inputs are copied; tex may be nil (the vertex shaders). A Python exception becomes the error
// (wrapping ErrZeroDivision, ErrOverflow or ErrValue where Python raises those).
func (p *Prog) Run(inputs map[string][4]float64, tex TexFunc) (regs Regs, err error) {
	err = catch(func() { regs = p.run(inputs, tex) })
	return
}

func (p *Prog) run(inputs map[string][4]float64, tex TexFunc) Regs {
	regs := Regs{}
	regs["vFace"] = [4]float64{1, 1, 1, 1}
	for k, v := range inputs {
		regs[k] = v
	}
	for k, v := range p.Defs {
		var r [4]float64
		copy(r[:], v)
		regs[k] = r
	}
	var branches []bool
	allOn := func() bool {
		for _, b := range branches {
			if !b {
				return false
			}
		}
		return true
	}
	for _, in := range p.Ins {
		base := in.base
		args := in.Args
		if base == "if" {
			a, b := in.source(0, regs)[0], in.source(1, regs)[0]
			var test bool
			switch in.parts[1] {
			case "lt":
				test = a < b
			case "gt":
				test = a > b
			case "ge":
				test = a >= b
			case "le":
				test = a <= b
			case "eq":
				test = a == b
			case "ne":
				test = a != b
			default:
				raise("KeyError: %s", in.parts[1])
			}
			branches = append(branches, test)
			continue
		}
		if base == "else" {
			branches[len(branches)-1] = !branches[len(branches)-1]
			continue
		}
		if base == "endif" {
			branches = branches[:len(branches)-1]
			continue
		}
		if !allOn() {
			continue
		}
		if base == "mova" {
			am := regexp.MustCompile(`^a0(?:\.([xyzw]+))?$`).FindStringSubmatch(args[0])
			if am == nil {
				raise("AttributeError: bad mova destination")
			}
			mask := am[1]
			if mask == "" {
				mask = "xyzw"
			}
			values := in.source(1, regs)
			current := regs["a0"]
			for i := 0; i < len(mask); i++ {
				c := swIndex[mask[i]]
				current[c] = PyRoundInt(values[c])
			}
			regs["a0"] = current
			continue
		}
		dm := destRe.FindStringSubmatch(args[0])
		if dm == nil {
			raise("AttributeError: bad destination %q", args[0])
		}
		dest, mask := dm[1], dm[2]
		if mask == "" {
			mask = "xyzw"
		}
		if base == "texkill" {
			continue
		}
		var result [4]float64
		if strings.HasPrefix(base, "texld") {
			var coord [4]float64
			coord = in.source(1, regs)
			if tex == nil {
				raise("TypeError: 'NoneType' object is not callable")
			}
			result = tex(args[2], coord, base)
		} else {
			s := make([][4]float64, len(args)-1)
			for i := 1; i < len(args); i++ {
				s[i-1] = in.source(i, regs)
			}
			need := func(n int) {
				if len(s) < n {
					raise("IndexError: list index out of range")
				}
			}
			switch base {
			case "mov":
				need(1)
				result = s[0]
			case "mul":
				need(2)
				for i := range result {
					result[i] = s[0][i] * s[1][i]
				}
			case "add":
				need(2)
				for i := range result {
					result[i] = s[0][i] + s[1][i]
				}
			case "mad":
				need(3)
				for i := range result {
					result[i] = float64(s[0][i]*s[1][i]) + s[2][i]
				}
			case "lrp":
				need(3)
				for i := range result {
					a, b, c := s[0][i], s[1][i], s[2][i]
					result[i] = float64(a*b) + float64((1-a)*c)
				}
			case "cmp":
				need(3)
				for i := range result {
					if s[0][i] >= 0 {
						result[i] = s[1][i]
					} else {
						result[i] = s[2][i]
					}
				}
			case "max":
				need(2)
				for i := range result {
					result[i] = PyMax(s[0][i], s[1][i])
				}
			case "min":
				need(2)
				for i := range result {
					result[i] = PyMin(s[0][i], s[1][i])
				}
			case "abs":
				need(1)
				for i := range result {
					result[i] = math.Abs(s[0][i])
				}
			case "frc":
				need(1)
				for i := range result {
					result[i] = s[0][i] - PyFloor(s[0][i])
				}
			case "exp":
				need(1)
				for i := range result {
					result[i] = PyPow(2.0, s[0][i])
				}
			case "log":
				need(1)
				for i := range result {
					a := s[0][i]
					if a != 0 {
						result[i] = PyLog2(math.Abs(a))
					} else {
						result[i] = math.Inf(-1)
					}
				}
			case "slt":
				need(2)
				for i := range result {
					if s[0][i] < s[1][i] {
						result[i] = 1
					}
				}
			case "sge":
				need(2)
				for i := range result {
					if s[0][i] >= s[1][i] {
						result[i] = 1
					}
				}
			case "dp3":
				need(2)
				v := PySum(s[0][0]*s[1][0], s[0][1]*s[1][1], s[0][2]*s[1][2])
				result = [4]float64{v, v, v, v}
			case "dp4":
				need(2)
				v := PySum(s[0][0]*s[1][0], s[0][1]*s[1][1], s[0][2]*s[1][2], s[0][3]*s[1][3])
				result = [4]float64{v, v, v, v}
			case "dp2add":
				need(3)
				v := float64(s[0][0]*s[1][0]) + float64(s[0][1]*s[1][1]) + s[2][0]
				result = [4]float64{v, v, v, v}
			case "rsq":
				need(1)
				a := math.Abs(s[0][0])
				v := math.Inf(1)
				if a > 0 {
					v = 1 / math.Sqrt(a)
				}
				result = [4]float64{v, v, v, v}
			case "rcp":
				need(1)
				a := s[0][0]
				v := math.Inf(1)
				if a != 0 {
					v = 1 / a
				}
				result = [4]float64{v, v, v, v}
			case "nrm":
				need(1)
				length := PySqrt(PySum(s[0][0]*s[0][0], s[0][1]*s[0][1], s[0][2]*s[0][2]))
				result = [4]float64{PyDiv(s[0][0], length), PyDiv(s[0][1], length), PyDiv(s[0][2], length), PyDiv(s[0][3], length)}
			case "pow":
				need(2)
				v := PyPow(math.Abs(s[0][0]), s[1][0])
				result = [4]float64{v, v, v, v}
			case "sincos":
				need(1)
				for i := 0; i < len(mask); i++ {
					if mask[i] != 'x' && mask[i] != 'y' {
						raise("AssertionError: %s", in.Line)
					}
				}
				cur := regs[dest]
				result = [4]float64{PyCos(s[0][0]), PySin(s[0][0]), cur[2], cur[3]}
			default:
				raise("NotImplementedError: %s", in.Line)
			}
		}
		if in.sat {
			for i := range result {
				result[i] = sat01(result[i])
			}
		}
		current := regs[dest]
		for i := 0; i < len(mask); i++ {
			c := swIndex[mask[i]]
			current[c] = result[c]
		}
		regs[dest] = current
	}
	return regs
}

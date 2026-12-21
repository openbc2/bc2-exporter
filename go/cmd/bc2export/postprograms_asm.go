package main

// Translator of one straight-line ps_3_0 / vs_3_0 program (D3DDisassemble text) into the scalar "program" statement language of
// world.json `programs[]` (docs: OpenBC2/docs/post-programs.md). Unlike the material translator (shsurvey, which decomposes a
// pixel program into albedo / ao / sky terms), this one translates EVERY instruction lane by lane, so the whole shader (tone map,
// downsample, blur, sky, fog) survives. One statement per computed lane:
//
//	float nK = <expr>;                      expr: + - * ( ) numbers, names nK / tK.x, inputs vN.x, constants cN.x,
//	                                        calls abs clamp max min mix rcp rsq cmp dpow slt sge exp2 log2 fract sin cos
//	vec4 tK = tx(uTS,u,v);                  texld   (2D sampler register S)
//	vec4 tK = txl(uTS,u,v,lod);             texldl  (new)
//
//	vec4 tK = txc(uTS,x,y,z);  txcl(uTS,x,y,z,lod);  txs(uTS,x,y,z,w)   cube texld / texldl, shadow-map texldp (material programs)
//
//	float nK = crx(i);  rnd(x)                    relative constant read c[i].x (mova a0 = rnd(src); cB[a0.x] -> crx(B + a0.x))
//
// Loops (rep / loop), integer and boolean constants are NOT translated:
// the program is reported as unsupported with the reason.

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// ppVal is one scalar: a literal, an atom (a name or a reference with an optional modifier) or a compound expression text.
type ppVal struct {
	s      string
	lit    bool
	f      float32 // the value when lit
	atom   bool    // usable as an operand without a statement
	negOf  string  // when atom is "(-x)": the text of x
	absLit bool
}

type ppErr struct{ msg string }

func (e *ppErr) Error() string { return e.msg }

func ppFail(format string, a ...any) { panic(&ppErr{fmt.Sprintf(format, a...)}) }

// ppNum formats a float32 literal in the statement language (always a decimal point or exponent; negatives in parentheses).
func ppNum(f float32) string {
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
		ppFail("non-finite literal")
	}
	if f == 0 {
		return "0.0"
	}
	s := strconv.FormatFloat(float64(f), 'g', -1, 32)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	if f < 0 {
		return "(" + s + ")"
	}
	return s
}

func ppLit(f float32) *ppVal { return &ppVal{s: ppNum(f), lit: true, f: f, atom: true} }

// ---- parsed operands

type ppSrc struct {
	neg, abs bool
	kind     string // r c v o ...
	idx      int
	rel      int // c only: a0 lane of cN[a0.l], -1 = direct
	reg      string
	swz      [4]int
}

var (
	ppSrcRe   = regexp.MustCompile(`^(-)?([a-zA-Z]+)(\d*)(\[.*\])?(_abs)?(?:\.([xyzw]{1,4}))?(_abs)?$`)
	ppDestRe  = regexp.MustCompile(`^([a-zA-Z]+)(\d*)(?:\.([xyzw]{1,4}))?$`)
	ppDclRe   = regexp.MustCompile(`^dcl_(\w+?)(\d*)\s+([a-zA-Z]+\d*)(?:\.([xyzw]+))?$`)
	ppDefRe   = regexp.MustCompile(`^def\s+c(\d+),\s*(.*)$`)
	ppLaneIdx = map[byte]int{'x': 0, 'y': 1, 'z': 2, 'w': 3}
)

const ppLanes = "xyzw"

type ppDecl struct {
	reg, semantic, mask string
}

type ppTr struct {
	isPS      bool
	imm       map[int][4]float32
	immOrder  []int
	regs      map[string]*[4]*ppVal
	stmts     []string
	nN, nT    int
	usedC     map[int]bool
	usedV     map[string]map[int]bool
	inputs    []ppDecl
	outDecls  []ppDecl
	samplers  map[int]string // register -> dim (2d, cube)
	samplerOr []int
	usedS     map[int]bool
	ops       map[string]int
	written   map[string]bool // output registers written
	cse       map[string]*ppVal // expression text -> the name already computed (every statement is pure and single assignment)
	outOrder  []string
	sampName  map[int]string // CTAB sampler name per register (shadow samplers: texldp -> txs)
	kill      []string       // texkill lanes: the pixel is discarded when any is < 0
	ifs       []ppIf
	ctab      *sdCtab
}

// ppIf is one open if: both sides are translated (statements are pure) and every register lane they leave different is merged with cmp.
type ppIf struct {
	cond     *ppVal // >= 0 selects the then side
	before   map[string][4]*ppVal
	then     map[string][4]*ppVal
	elseSeen bool
}

func (t *ppTr) snapRegs() map[string][4]*ppVal {
	m := map[string][4]*ppVal{}
	for k, v := range t.regs {
		m[k] = *v
	}
	return m
}

func (t *ppTr) setRegs(m map[string][4]*ppVal) {
	t.regs = map[string]*[4]*ppVal{}
	for k, v := range m {
		c := v
		t.regs[k] = &c
	}
}

// branch handles if_xx / else / endif.
func (t *ppTr) branch(op string, args []string) {
	switch op {
	case "else":
		if len(t.ifs) == 0 || t.ifs[len(t.ifs)-1].elseSeen {
			ppFail("else without if")
		}
		f := &t.ifs[len(t.ifs)-1]
		f.then, f.elseSeen = t.snapRegs(), true
		t.setRegs(f.before)
	case "endif":
		if len(t.ifs) == 0 {
			ppFail("endif without if")
		}
		f := t.ifs[len(t.ifs)-1]
		t.ifs = t.ifs[:len(t.ifs)-1]
		th, el := f.then, t.snapRegs()
		if !f.elseSeen {
			th, el = el, f.before
		}
		out := map[string][4]*ppVal{}
		for _, m := range []map[string][4]*ppVal{th, el} {
			for k := range m {
				out[k] = [4]*ppVal{}
			}
		}
		// sorted: the emitted cmp temps must not depend on map order
		keys := []string{}
		for k := range out {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			var v [4]*ppVal
			a, b := th[k], el[k]
			for j := 0; j < 4; j++ {
				switch {
				case a[j] == nil:
					v[j] = b[j]
				case b[j] == nil || a[j].s == b[j].s:
					v[j] = a[j]
				default:
					v[j] = t.emit(t.call("cmp", f.cond, a[j], b[j]))
				}
			}
			out[k] = v
		}
		t.setRegs(out)
	default:
		cmpOp := strings.TrimPrefix(op, "if_")
		if len(args) != 2 || cmpOp == op {
			ppFail("cannot parse %q", op)
		}
		a, b := t.comp(t.parseSrc(args[0]), 0), t.comp(t.parseSrc(args[1]), 0)
		var c *ppVal
		switch cmpOp {
		case "ge":
			c = t.addV(a, t.negV(b))
		case "le":
			c = t.addV(b, t.negV(a))
		case "lt": // a < b  <=>  !(a - b >= 0): then / else swap below
			c = t.addV(a, t.negV(b))
		case "gt":
			c = t.addV(b, t.negV(a))
		case "eq":
			c = t.negV(t.absV(t.addV(a, t.negV(b))))
		case "ne":
			c = t.negV(t.absV(t.addV(a, t.negV(b))))
		default:
			ppFail("unsupported comparison %q", op)
		}
		c = t.emit(c)
		if cmpOp == "lt" || cmpOp == "gt" || cmpOp == "ne" {
			c = t.emit(t.call("cmp", c, ppLit(-1), ppLit(1))) // >= 0 <=> the then side
		}
		t.ifs = append(t.ifs, ppIf{cond: c, before: t.snapRegs()})
	}
}

func newPPTr(isPS bool) *ppTr {
	return &ppTr{isPS: isPS, imm: map[int][4]float32{}, regs: map[string]*[4]*ppVal{}, usedC: map[int]bool{}, usedV: map[string]map[int]bool{},
		samplers: map[int]string{}, usedS: map[int]bool{}, ops: map[string]int{}, written: map[string]bool{}, cse: map[string]*ppVal{}}
}

func (t *ppTr) parseSrc(text string) ppSrc {
	m := ppSrcRe.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		ppFail("cannot parse source operand %q", text)
	}
	s := ppSrc{neg: m[1] == "-", abs: m[5] != "" || m[7] != "", kind: m[2], reg: m[2] + m[3], rel: -1}
	if m[4] != "" {
		l := strings.TrimPrefix(strings.TrimSuffix(m[4][1:], "]"), "a0.")
		if s.kind != "c" || len(l) != 1 || !strings.Contains(ppLanes, l) {
			ppFail("relative addressing in %q", text)
		}
		s.rel = ppLaneIdx[l[0]]
	}
	s.idx, _ = strconv.Atoi(m[3])
	swz := m[6]
	if swz == "" {
		swz = "xyzw"
	}
	for i := 0; i < 4; i++ {
		c := swz[len(swz)-1]
		if i < len(swz) {
			c = swz[i]
		}
		s.swz[i] = ppLaneIdx[c]
	}
	return s
}

// comp is the value of swizzle position k of the source, modifiers applied.
func (t *ppTr) comp(s ppSrc, k int) *ppVal {
	lane := s.swz[k]
	var v *ppVal
	switch s.kind {
	case "r", "o", "oC", "oDepth":
		r := t.regs[s.reg]
		if r == nil || r[lane] == nil {
			ppFail("read of unwritten %s.%c", s.reg, ppLanes[lane])
		}
		v = r[lane]
	case "c":
		if s.rel >= 0 {
			v = t.relConst(s, lane)
			break
		}
		if im, ok := t.imm[s.idx]; ok {
			v = ppLit(im[lane])
		} else {
			t.usedC[s.idx] = true
			v = &ppVal{s: fmt.Sprintf("c%d.%c", s.idx, ppLanes[lane]), atom: true}
		}
	case "v", "vPos", "vFace":
		if s.kind == "vFace" {
			lane = 0 // scalar register
		}
		if t.usedV[s.reg] == nil {
			t.usedV[s.reg] = map[int]bool{}
		}
		t.usedV[s.reg][lane] = true
		v = &ppVal{s: fmt.Sprintf("%s.%c", s.reg, ppLanes[lane]), atom: true}
	default:
		ppFail("unsupported source register %s", s.reg)
	}
	if s.abs {
		v = t.absV(v)
	}
	if s.neg {
		v = t.negV(v)
	}
	return v
}

func (t *ppTr) absV(a *ppVal) *ppVal {
	if a.lit {
		return ppLit(float32(math.Abs(float64(a.f))))
	}
	return &ppVal{s: "abs(" + a.s + ")", atom: true}
}

func (t *ppTr) negV(a *ppVal) *ppVal {
	if a.lit {
		return ppLit(-a.f)
	}
	if a.negOf != "" {
		return &ppVal{s: a.negOf, atom: true}
	}
	return &ppVal{s: "(-" + a.s + ")", atom: true, negOf: a.s}
}

// emit turns a compound value into a named statement (atoms and literals pass through).
func (t *ppTr) emit(v *ppVal) *ppVal {
	if v.atom {
		return v
	}
	if prev, ok := t.cse[v.s]; ok {
		return prev
	}
	name := fmt.Sprintf("n%d", t.nN)
	t.nN++
	t.stmts = append(t.stmts, fmt.Sprintf("float %s = %s;", name, v.s))
	r := &ppVal{s: name, atom: true}
	t.cse[v.s] = r
	return r
}

func cmpd(s string) *ppVal { return &ppVal{s: s} }

func (t *ppTr) mulV(a, b *ppVal) *ppVal {
	switch {
	case a.lit && b.lit:
		return ppLit(float32(a.f * b.f))
	case a.lit && a.f == 1:
		return b
	case b.lit && b.f == 1:
		return a
	}
	return cmpd("(" + a.s + "*" + b.s + ")")
}

func (t *ppTr) addV(a, b *ppVal) *ppVal {
	switch {
	case a.lit && b.lit:
		return ppLit(float32(a.f + b.f))
	case a.lit && a.f == 0:
		return b
	case b.lit && b.f == 0:
		return a
	case b.lit && b.f < 0:
		return cmpd("(" + a.s + "-" + ppNum(-b.f) + ")")
	case b.negOf != "":
		return cmpd("(" + a.s + "-" + b.negOf + ")")
	}
	return cmpd("(" + a.s + "+" + b.s + ")")
}

func (t *ppTr) call(fn string, args ...*ppVal) *ppVal {
	p := make([]string, len(args))
	for i, a := range args {
		p[i] = a.s
	}
	return cmpd(fn + "(" + strings.Join(p, ",") + ")")
}

func (t *ppTr) satV(a *ppVal) *ppVal {
	if a.lit {
		return ppLit(float32(math.Min(1, math.Max(0, float64(a.f)))))
	}
	return cmpd("clamp(" + a.s + ",0.0,1.0)")
}

func (t *ppTr) dot(a, b []*ppVal) *ppVal {
	var acc *ppVal
	for i := range a {
		p := t.mulV(a[i], b[i])
		if acc == nil {
			acc = p
		} else {
			acc = t.addV(acc, p)
		}
	}
	return acc
}

// ---- program text

// ppTranslate translates the disassembly text. It returns an error (never panics) for anything it cannot translate exactly.
func ppTranslate(text string, ctab *sdCtab) (res *ppTr, err error) {
	defer func() {
		if r := recover(); r != nil {
			if pe, ok := r.(*ppErr); ok {
				res, err = nil, pe
				return
			}
			panic(r)
		}
	}()
	t := newPPTr(true)
	t.ctab = ctab
	t.sampName = map[int]string{}
	if ctab != nil {
		for _, c := range ctab.constants {
			if c.set == 3 {
				t.sampName[c.reg] = c.name
			}
		}
	}
	started := false
	for _, raw := range strings.Split(strings.ReplaceAll(strings.TrimRight(text, "\x00"), "\r", ""), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		if !started {
			switch line {
			case "ps_3_0":
				started = true
			case "vs_3_0":
				t.isPS, started = false, true
			default:
				ppFail("unsupported shader model line %q", line)
			}
			continue
		}
		t.line(line)
	}
	if !started {
		ppFail("no shader model line")
	}
	return t, nil
}

func (t *ppTr) line(line string) {
	op, rest, _ := strings.Cut(line, " ")
	rest = strings.TrimSpace(rest)
	if op == "dcl" {
		m := regexp.MustCompile(`^(vPos|vFace)(?:\.([xyzw]+))?$`).FindStringSubmatch(rest)
		if m == nil {
			ppFail("cannot parse %q", line)
		}
		mask := m[2]
		if mask == "" {
			mask = "xyzw"
		}
		t.inputs = append(t.inputs, ppDecl{reg: m[1], semantic: strings.ToLower(m[1]), mask: mask})
		return
	}
	if strings.HasPrefix(op, "dcl") {
		m := ppDclRe.FindStringSubmatch(line)
		if m == nil {
			ppFail("cannot parse %q", line)
		}
		switch m[1] {
		case "2d", "cube", "volume":
			idx, _ := strconv.Atoi(strings.TrimPrefix(m[3], "s"))
			if !t.usedSamplerDecl(idx) {
				t.samplerOr = append(t.samplerOr, idx)
			}
			t.samplers[idx] = m[1]
		default:
			sem := m[1]
			if m[2] == "" {
				sem += "0"
			} else {
				sem += m[2]
			}
			mask := m[4]
			if mask == "" {
				mask = "xyzw"
			}
			d := ppDecl{reg: m[3], semantic: sem, mask: mask}
			if strings.HasPrefix(m[3], "v") {
				t.inputs = append(t.inputs, d)
			} else {
				t.outDecls = append(t.outDecls, d)
			}
		}
		return
	}
	if op == "def" {
		m := ppDefRe.FindStringSubmatch(line)
		if m == nil {
			ppFail("cannot parse %q", line)
		}
		var v [4]float32
		parts := strings.Split(m[2], ",")
		if len(parts) != 4 {
			ppFail("cannot parse %q", line)
		}
		for i, p := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
			if err != nil {
				ppFail("cannot parse %q", line)
			}
			v[i] = float32(f)
		}
		idx, _ := strconv.Atoi(m[1])
		t.imm[idx] = v
		t.immOrder = append(t.immOrder, idx)
		return
	}
	if op == "else" || op == "endif" || strings.HasPrefix(op, "if_") {
		args := strings.Split(rest, ",")
		for i := range args {
			args[i] = strings.TrimSpace(args[i])
		}
		t.ops["if"]++
		t.branch(op, args)
		return
	}
	if op == "mova" {
		t.ops["mova"]++
		t.mova(rest)
		return
	}
	parts := strings.Split(op, "_")
	base := parts[0]
	sat := false
	for _, p := range parts[1:] {
		switch p {
		case "sat":
			sat = true
		case "pp":
		default:
			ppFail("unsupported instruction form %q", op)
		}
	}
	args := strings.Split(rest, ",")
	for i := range args {
		args[i] = strings.TrimSpace(args[i])
	}
	t.ops[base]++
	switch base {
	case "mov", "add", "mul", "mad", "lrp", "cmp", "max", "min", "frc", "slt", "sge", "dp2add", "dp3", "dp4", "rcp", "rsq", "log", "exp", "pow", "nrm", "sincos", "texld", "texldl", "texldp", "abs":
	case "texkill":
		t.texkill(args)
		return
	default:
		ppFail("unsupported instruction %s", op)
	}
	t.exec(base, sat, args)
}

func (t *ppTr) usedSamplerDecl(idx int) bool {
	for _, i := range t.samplerOr {
		if i == idx {
			return true
		}
	}
	return false
}

func (t *ppTr) exec(base string, sat bool, args []string) {
	dm := ppDestRe.FindStringSubmatch(args[0])
	if dm == nil {
		ppFail("cannot parse destination %q", args[0])
	}
	dkind, dreg := dm[1], dm[1]+dm[2]
	switch dkind {
	case "r", "o", "oC", "oDepth":
	default:
		ppFail("unsupported destination %s", dreg)
	}
	mask := dm[3]
	if mask == "" {
		mask = "xyzw"
	}
	src := func(i int) ppSrc {
		if i >= len(args) {
			ppFail("missing operand %d of %s", i, base)
		}
		return t.parseSrc(args[i])
	}
	write := func(j int, v *ppVal) {
		if sat {
			v = t.satV(v)
		}
		v = t.emit(v)
		r := t.regs[dreg]
		if r == nil {
			r = &[4]*ppVal{}
			t.regs[dreg] = r
		}
		r[j] = v
		if dkind != "r" && !t.written[dreg] {
			t.written[dreg] = true
			t.outOrder = append(t.outOrder, dreg)
		}
	}
	lanes := make([]int, 0, 4)
	for i := 0; i < len(mask); i++ {
		lanes = append(lanes, ppLaneIdx[mask[i]])
	}
	// componentwise ops: lane j uses swizzle position j of every source
	each := func(n int, f func(c []*ppVal) *ppVal) {
		ss := make([]ppSrc, n)
		for i := range ss {
			ss[i] = src(i + 1)
		}
		// all lanes read the sources before any write (the destination may be a source)
		out := make([]*ppVal, len(lanes))
		for k, j := range lanes {
			c := make([]*ppVal, n)
			for i := range ss {
				c[i] = t.comp(ss[i], j)
			}
			out[k] = f(c)
		}
		for k, j := range lanes {
			write(j, out[k])
		}
	}
	// scalar-result ops: the result goes to every written lane
	scalar := func(f func() *ppVal) {
		v := t.emit(f())
		for _, j := range lanes {
			write(j, v)
		}
	}
	vec := func(s ppSrc, n int) []*ppVal {
		v := make([]*ppVal, n)
		for i := range v {
			v[i] = t.comp(s, i)
		}
		return v
	}
	switch base {
	case "mov":
		each(1, func(c []*ppVal) *ppVal { return c[0] })
	case "add":
		each(2, func(c []*ppVal) *ppVal { return t.addV(c[0], c[1]) })
	case "mul":
		each(2, func(c []*ppVal) *ppVal { return t.mulV(c[0], c[1]) })
	case "mad":
		each(3, func(c []*ppVal) *ppVal { return t.addV(t.mulV(c[0], c[1]), c[2]) })
	case "lrp":
		each(3, func(c []*ppVal) *ppVal { return t.call("mix", c[2], c[1], c[0]) })
	case "cmp":
		each(3, func(c []*ppVal) *ppVal { return t.call("cmp", c[0], c[1], c[2]) })
	case "max":
		each(2, func(c []*ppVal) *ppVal { return t.call("max", c[0], c[1]) })
	case "min":
		each(2, func(c []*ppVal) *ppVal { return t.call("min", c[0], c[1]) })
	case "frc":
		each(1, func(c []*ppVal) *ppVal { return t.call("fract", c[0]) })
	case "abs":
		each(1, func(c []*ppVal) *ppVal { return t.absV(c[0]) })
	case "slt":
		each(2, func(c []*ppVal) *ppVal { return t.call("slt", c[0], c[1]) })
	case "sge":
		each(2, func(c []*ppVal) *ppVal { return t.call("sge", c[0], c[1]) })
	case "dp2add":
		s0, s1, s2 := src(1), src(2), src(3)
		scalar(func() *ppVal { return t.addV(t.dot(vec(s0, 2), vec(s1, 2)), t.comp(s2, 0)) })
	case "dp3":
		s0, s1 := src(1), src(2)
		scalar(func() *ppVal { return t.dot(vec(s0, 3), vec(s1, 3)) })
	case "dp4":
		s0, s1 := src(1), src(2)
		scalar(func() *ppVal { return t.dot(vec(s0, 4), vec(s1, 4)) })
	case "rcp":
		s0 := src(1)
		scalar(func() *ppVal { return t.call("rcp", t.comp(s0, 0)) })
	case "rsq":
		s0 := src(1)
		scalar(func() *ppVal { return t.call("rsq", t.comp(s0, 0)) })
	case "log":
		s0 := src(1)
		scalar(func() *ppVal { return t.call("log2", t.absV(t.comp(s0, 0))) })
	case "exp":
		s0 := src(1)
		scalar(func() *ppVal { return t.call("exp2", t.comp(s0, 0)) })
	case "pow":
		s0, s1 := src(1), src(2)
		scalar(func() *ppVal { return t.call("dpow", t.comp(s0, 0), t.comp(s1, 0)) })
	case "nrm":
		s0 := src(1)
		v := vec(s0, 3)
		inv := t.emit(t.call("rsq", t.dot(v, v))) // the w lane too: w / |xyz|
		out := make([]*ppVal, len(lanes))
		for k, j := range lanes {
			out[k] = t.mulV(t.comp(s0, j), inv)
		}
		for k, j := range lanes {
			write(j, out[k])
		}
	case "sincos":
		s0 := src(1)
		x := t.comp(s0, 0)
		res := map[int]*ppVal{}
		for _, j := range lanes {
			switch j {
			case 0:
				res[0] = t.call("cos", x)
			case 1:
				res[1] = t.call("sin", x)
			default:
				ppFail("sincos writing lane %c", ppLanes[j])
			}
		}
		for _, j := range lanes {
			write(j, res[j])
		}
	case "texld", "texldl", "texldp":
		s1 := src(1)
		sm := src(2)
		if sm.kind != "s" {
			ppFail("texture source %q is not a sampler", args[2])
		}
		dim := t.samplers[sm.idx]
		t.usedS[sm.idx] = true
		c := func(k int) string { return t.comp(s1, k).s }
		var call string
		switch {
		case dim == "2d" && base == "texld":
			call = fmt.Sprintf("tx(uT%d,%s,%s)", sm.idx, c(0), c(1))
		case dim == "2d" && base == "texldl":
			call = fmt.Sprintf("txl(uT%d,%s,%s,%s)", sm.idx, c(0), c(1), c(3))
		case dim == "2d" && base == "texldp" && strings.Contains(t.sampName[sm.idx], "Shadowmap"):
			call = fmt.Sprintf("txs(uT%d,%s,%s,%s,%s)", sm.idx, c(0), c(1), c(2), c(3))
		case dim == "2d" && base == "texldp":
			w := t.emit(t.call("rcp", t.comp(s1, 3)))
			u := t.emit(t.mulV(t.comp(s1, 0), w))
			v := t.emit(t.mulV(t.comp(s1, 1), w))
			call = fmt.Sprintf("tx(uT%d,%s,%s)", sm.idx, u.s, v.s)
		case dim == "cube" && base == "texld":
			call = fmt.Sprintf("txc(uT%d,%s,%s,%s)", sm.idx, c(0), c(1), c(2))
		case dim == "cube" && base == "texldl":
			call = fmt.Sprintf("txcl(uT%d,%s,%s,%s,%s)", sm.idx, c(0), c(1), c(2), c(3))
		default:
			ppFail("%s on sampler s%d of dim %q is not translated", base, sm.idx, dim)
		}
		name := fmt.Sprintf("t%d", t.nT)
		t.nT++
		t.stmts = append(t.stmts, fmt.Sprintf("vec4 %s = %s;", name, call))
		for _, j := range lanes {
			write(j, &ppVal{s: fmt.Sprintf("%s.%c", name, ppLanes[j]), atom: true})
		}
	}
}

// texkill: every selected lane of the register joins the discard test (any < 0 discards; ps_3_0 tests the written-mask lanes).
func (t *ppTr) texkill(args []string) {
	if len(args) != 1 {
		ppFail("texkill with %d operands", len(args))
	}
	dm := ppDestRe.FindStringSubmatch(args[0])
	if dm == nil {
		ppFail("cannot parse texkill operand %q", args[0])
	}
	mask := dm[3]
	if mask == "" {
		mask = "xyzw"
	}
	reg := dm[1] + dm[2]
	for i := 0; i < len(mask); i++ {
		s := ppSrc{kind: dm[1], reg: reg, rel: -1}
		s.idx, _ = strconv.Atoi(dm[2])
		for k := range s.swz {
			s.swz[k] = ppLaneIdx[mask[i]]
		}
		t.kill = append(t.kill, t.comp(s, 0).s)
	}
}

// outputLane is the expression of lane j of an output register ("0.0" when the program never writes it).
func (t *ppTr) outputLane(reg string, j int) string {
	if r := t.regs[reg]; r != nil && r[j] != nil {
		return r[j].s
	}
	return "0.0"
}

// relConst is lane `lane` of cB[a0.l]: crx..crw(B + a0.l), a read of the whole constant register file (CTAB values, def immediates on top).
// B must lie in a CTAB constant (marked used) or a def register (lookup tables).
func (t *ppTr) relConst(s ppSrc, lane int) *ppVal {
	a := t.regs["a0"]
	if a == nil || a[s.rel] == nil {
		ppFail("read of unwritten a0.%c", ppLanes[s.rel])
	}
	_, found := t.imm[s.idx]
	if t.ctab != nil {
		for _, c := range t.ctab.constants {
			found = found || (c.set == 2 && c.reg <= s.idx && s.idx < c.reg+max(c.count, 1))
		}
	}
	if !found {
		ppFail("relative read of c%d outside the CTAB constants and immediates", s.idx)
	}
	t.usedC[s.idx] = true
	return t.call("cr"+string(ppLanes[lane]), t.emit(t.addV(a[s.rel], ppLit(float32(s.idx)))))
}

// mova a0[.mask], src: a0 lane = round to nearest even of the source lane (rnd).
func (t *ppTr) mova(rest string) {
	args := strings.Split(rest, ",")
	if len(args) != 2 {
		ppFail("cannot parse mova %q", rest)
	}
	dm := regexp.MustCompile(`^a0(?:\.([xyzw]{1,4}))?$`).FindStringSubmatch(strings.TrimSpace(args[0]))
	if dm == nil {
		ppFail("cannot parse mova destination %q", args[0])
	}
	mask := dm[1]
	if mask == "" {
		mask = "xyzw"
	}
	s := t.parseSrc(args[1])
	out := map[int]*ppVal{}
	for i := 0; i < len(mask); i++ {
		j := ppLaneIdx[mask[i]]
		out[j] = t.emit(t.call("rnd", t.comp(s, j)))
	}
	r := t.regs["a0"]
	if r == nil {
		r = &[4]*ppVal{}
		t.regs["a0"] = r
	}
	for j, v := range out {
		r[j] = v
	}
}

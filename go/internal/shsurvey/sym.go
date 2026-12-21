package shsurvey

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Sem is the first field of an 'in' node: the texcoord index when the register was declared, else the register name.
type Sem struct {
	IsInt bool
	N     int
	S     string
}

func (s Sem) String() string {
	if s.IsInt {
		return strconv.Itoa(s.N)
	}
	return s.S
}

// Node is one entry of the symbolic graph (a Python tuple of sym.LIST).
//
//	lit: F                      in: Sem, Comp          cst: Name, Comp (register name, component)
//	tex: Name (load kind), Sampler, A (4 coordinates), Comp          unk
//	every other kind: A (the operands)
type Node struct {
	Kind    string
	F       float64
	Name    string
	Sem     Sem
	Comp    int
	Sampler int
	A       []int
}

// PyInts lists what Python's `for c in t[1:] if isinstance(c, int)` visits: besides the operands that are node
// numbers, the sampler and component integers of tex nodes and the component of in / cst nodes, which that code
// reads as node numbers too (a quirk the callers' output depends on, so it is reproduced).
func (n Node) PyInts() []int {
	switch n.Kind {
	case "lit", "unk":
		return nil
	case "in":
		if n.Sem.IsInt {
			return []int{n.Sem.N, n.Comp}
		}
		return []int{n.Comp}
	case "cst":
		return []int{n.Comp}
	case "tex":
		return []int{n.Sampler, n.A[0], n.A[1], n.A[2], n.A[3], n.Comp}
	}
	return n.A
}

// Graph is sym.NODES / sym.LIST plus ZERO, ONE, UNK and SYSTEM_SAMPLERS. A new Graph is the state after
// `sym.NODES.clear(); sym.LIST.clear(); ZERO, ONE, UNK = lit(0), lit(1), mk('unk')`.
type Graph struct {
	nodes          map[string]int
	List           []Node
	Zero, One, Unk int
	SystemSamplers map[int]bool
	nanCount       int
}

func NewGraph() *Graph {
	g := &Graph{nodes: map[string]int{}, SystemSamplers: map[int]bool{}}
	g.Zero = g.Lit(0)
	g.One = g.Lit(1)
	g.Unk = g.mk(Node{Kind: "unk"})
	return g
}

func (g *Graph) key(n Node) string {
	var b strings.Builder
	b.WriteString(n.Kind)
	switch n.Kind {
	case "lit":
		if math.IsNaN(n.F) {
			g.nanCount++
			fmt.Fprintf(&b, "|nan%d", g.nanCount)
		} else {
			fmt.Fprintf(&b, "|%x", math.Float64bits(n.F))
		}
	case "unk":
	case "in":
		if n.Sem.IsInt {
			fmt.Fprintf(&b, "|i%d|%d", n.Sem.N, n.Comp)
		} else {
			fmt.Fprintf(&b, "|s%s|%d", n.Sem.S, n.Comp)
		}
	case "cst":
		fmt.Fprintf(&b, "|%s|%d", n.Name, n.Comp)
	case "tex":
		fmt.Fprintf(&b, "|%s|%d|%d,%d,%d,%d|%d", n.Name, n.Sampler, n.A[0], n.A[1], n.A[2], n.A[3], n.Comp)
	default:
		for _, a := range n.A {
			fmt.Fprintf(&b, "|%d", a)
		}
	}
	return b.String()
}

func (g *Graph) mk(n Node) int {
	k := g.key(n)
	if id, ok := g.nodes[k]; ok {
		return id
	}
	id := len(g.List)
	g.nodes[k] = id
	g.List = append(g.List, n)
	return id
}

// Mk builds an operator node (kind with operands).
func (g *Graph) Mk(kind string, a ...int) int { return g.mk(Node{Kind: kind, A: a}) }

// MkIn, MkCst, MkTex build leaf nodes.
func (g *Graph) MkIn(sem Sem, comp int) int { return g.mk(Node{Kind: "in", Sem: sem, Comp: comp}) }

func (g *Graph) MkCst(name string, i int) int { return g.mk(Node{Kind: "cst", Name: name, Comp: i}) }

func (g *Graph) MkTex(kind string, sampler int, c [4]int, comp int) int {
	return g.mk(Node{Kind: "tex", Name: kind, Sampler: sampler, A: []int{c[0], c[1], c[2], c[3]}, Comp: comp})
}

// Lit is sym.lit: float32 constants are kept to 12 decimals.
func (g *Graph) Lit(v float64) int {
	return g.mk(Node{Kind: "lit", F: PyRound(v, 12) + 0.0})
}

func (g *Graph) IsL(n int) bool { return g.List[n].Kind == "lit" }

func (g *Graph) LV(n int) float64 { return g.List[n].F }

func (g *Graph) Neg(a int) int {
	t := g.List[a]
	if t.Kind == "lit" {
		return g.Lit(-t.F)
	}
	if t.Kind == "neg" {
		return t.A[0]
	}
	return g.Mk("neg", a)
}

func minI(a, b int) int {
	if b < a {
		return b
	}
	return a
}

func maxI(a, b int) int {
	if b > a {
		return b
	}
	return a
}

func (g *Graph) Add(a, b int) int {
	if g.IsL(a) && g.IsL(b) {
		return g.Lit(g.LV(a) + g.LV(b))
	}
	if g.IsL(a) && g.LV(a) == 0 {
		return b
	}
	if g.IsL(b) && g.LV(b) == 0 {
		return a
	}
	return g.Mk("add", minI(a, b), maxI(a, b))
}

func (g *Graph) Mul(a, b int) int {
	if g.IsL(a) && g.IsL(b) {
		return g.Lit(g.LV(a) * g.LV(b))
	}
	for _, p := range [2][2]int{{a, b}, {b, a}} {
		x, y := p[0], p[1]
		if g.IsL(x) {
			switch g.LV(x) {
			case 0:
				return g.Zero
			case 1:
				return y
			case -1:
				return g.Neg(y)
			}
		}
	}
	return g.Mk("mul", minI(a, b), maxI(a, b))
}

// Un is sym.un.
func (g *Graph) Un(op string, a int) int {
	if g.IsL(a) && op == "abs" {
		return g.Lit(math.Abs(g.LV(a)))
	}
	if op == "sat" && g.IsL(a) {
		return g.Lit(PyMin(1, PyMax(0, g.LV(a))))
	}
	return g.Mk(op, a)
}

// Bin is sym.bin_.
func (g *Graph) Bin(op string, a, b int) int {
	if op == "max" || op == "min" {
		return g.Mk(op, minI(a, b), maxI(a, b))
	}
	return g.Mk(op, a, b)
}

// ---------------------------------------------------------------- parsing

var swIndex = map[byte]int{'x': 0, 'y': 1, 'z': 2, 'w': 3}

// Machine is sym.Machine.
type Machine struct {
	G    *Graph
	Kind string
	Reg  map[string][4]int
	Dcl  map[string]int // register name -> texcoord index
	Defs map[string][]float64
	Ctab map[string]string // c register -> constant name
}

func NewMachine(g *Graph, kind string, ctab map[string]string) *Machine {
	if ctab == nil {
		ctab = map[string]string{}
	}
	return &Machine{G: g, Kind: kind, Reg: map[string][4]int{}, Dcl: map[string]int{}, Defs: map[string][]float64{}, Ctab: ctab}
}

func (m *Machine) unk4() [4]int { return [4]int{m.G.Unk, m.G.Unk, m.G.Unk, m.G.Unk} }

// Get is Machine.get.
func (m *Machine) Get(name string) [4]int {
	if v, ok := m.Reg[name]; ok {
		return v
	}
	if d, ok := m.Defs[name]; ok {
		var r [4]int
		for i := range r {
			r[i] = m.G.Lit(d[i])
		}
		return r
	}
	switch name[0] {
	case 'c':
		nm, ok := m.Ctab[name]
		if !ok {
			nm = name
		}
		var r [4]int
		for i := range r {
			r[i] = m.G.MkCst(nm, i)
		}
		return r
	case 'v':
		sem := Sem{S: name}
		if n, ok := m.Dcl[name]; ok {
			sem = Sem{IsInt: true, N: n}
		}
		var r [4]int
		for i := range r {
			r[i] = m.G.MkIn(sem, i)
		}
		return r
	}
	return m.unk4()
}

type operand struct {
	neg, idx, abs bool
	reg           string
	sw            string
}

var operandRe = regexp.MustCompile(`^(-)?([a-zA-Z]+\d*)(\[[^\]]*\])?(_abs)?(\.[xyzw]+)?$`)

func parseOperand(text string) (operand, bool) {
	m := operandRe.FindStringSubmatch(text)
	if m == nil {
		return operand{}, false
	}
	return operand{neg: m[1] != "", reg: m[2], idx: m[3] != "", abs: m[4] != "", sw: m[5]}, true
}

// Src is Machine.src.
func (m *Machine) Src(text string) [4]int {
	o, ok := parseOperand(pyStrip(text))
	if !ok {
		return m.unk4()
	}
	var vals [4]int
	if o.idx {
		vals = m.unk4()
	} else {
		vals = m.Get(o.reg)
	}
	if o.sw != "" {
		sw := o.sw[1:]
		sw = (sw + strings.Repeat(sw[len(sw)-1:], 4))[:4]
		var nv [4]int
		for i := 0; i < 4; i++ {
			nv[i] = vals[swIndex[sw[i]]]
		}
		vals = nv
	}
	if o.abs {
		for i := range vals {
			vals[i] = m.G.Un("abs", vals[i])
		}
	}
	if o.neg {
		for i := range vals {
			vals[i] = m.G.Neg(vals[i])
		}
	}
	return vals
}

// splitArgs is [a.strip() for a in re.split(r',\s*(?![^\[]*\])', rest)]: a comma separates unless the text after it
// reaches a ']' before any '['.
func splitArgs(rest string) []string {
	var out []string
	start := 0
	for i := 0; i < len(rest); i++ {
		if rest[i] != ',' {
			continue
		}
		j := i + 1
		for j < len(rest) && isPySpaceByte(rest[j]) {
			j++
		}
		inside := false
		for k := j; k < len(rest) && rest[k] != '['; k++ {
			if rest[k] == ']' {
				inside = true
				break
			}
		}
		if inside {
			continue
		}
		out = append(out, rest[start:i])
		start = j
		i = j - 1
	}
	out = append(out, rest[start:])
	for i := range out {
		out[i] = pyStrip(out[i])
	}
	return out
}

func isPySpaceByte(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

// Run is Machine.run. A malformed line returns the error Python would have raised.
func (m *Machine) Run(lines []string) error {
	return catch(func() { m.run(lines) })
}

func partition(s string, sep byte) (string, string) {
	if i := strings.IndexByte(s, sep); i >= 0 {
		return s[:i], s[i+1:]
	}
	return s, ""
}

func (m *Machine) run(lines []string) {
	skipping := 0
	for _, line := range lines {
		line = pyStrip(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		op, rest := partition(line, ' ')
		if skipping > 0 {
			if op == "if_lt" || strings.HasPrefix(op, "if_") {
				skipping++
			} else if op == "endif" {
				skipping--
			}
			continue
		}
		if op == "else" {
			skipping = 1
			continue
		}
		if op == "endif" || strings.HasPrefix(op, "if_") || op == "ps_3_0" || op == "vs_3_0" {
			continue
		}
		parts := strings.Split(op, "_")
		base := parts[0]
		mods := parts[1:]
		var args []string
		if rest != "" {
			args = splitArgs(rest)
		}
		if base == "def" {
			vals := make([]float64, 0, 4)
			for k := 1; k < len(args) && k < 5; k++ {
				vals = append(vals, pyFloat(args[k]))
			}
			m.Defs[arg(args, 0)] = vals
			continue
		}
		if strings.HasPrefix(base, "dcl") {
			continue
		}
		m.exec(base, mods, args)
	}
}

var dstRe = regexp.MustCompile(`^([a-zA-Z]+\d*)(\.[xyzw]+)?$`)

func (m *Machine) write(dst string, vals [4]int, mods []string) {
	mm := dstRe.FindStringSubmatch(dst)
	if mm == nil {
		raise("AttributeError: 'NoneType' object has no attribute 'group' (%q)", dst)
	}
	reg, mask := mm[1], mm[2]
	cur, ok := m.Reg[reg]
	if !ok {
		cur = m.unk4()
	}
	if mask != "" {
		mask = mask[1:]
	} else {
		mask = "xyzw"
	}
	sat := false
	for _, x := range mods {
		if x == "sat" {
			sat = true
		}
	}
	for i := 0; i < len(mask); i++ {
		v := vals[swIndex[mask[i]]]
		if sat {
			v = m.G.Un("sat", v)
		}
		cur[swIndex[mask[i]]] = v
	}
	m.Reg[reg] = cur
}

var texSamplerRe = regexp.MustCompile(`^s(\d+)$`)

func arg(a []string, i int) string {
	if i >= len(a) {
		raise("IndexError: list index out of range")
	}
	return a[i]
}

func (m *Machine) exec(base string, mods []string, a []string) {
	g := m.G
	S := m.Src
	d := arg(a, 0)
	var r [4]int
	switch base {
	case "mov":
		r = S(arg(a, 1))
	case "mova":
		return
	case "add":
		x, y := S(arg(a, 1)), S(arg(a, 2))
		for i := range r {
			r[i] = g.Add(x[i], y[i])
		}
	case "mul":
		x, y := S(arg(a, 1)), S(arg(a, 2))
		for i := range r {
			r[i] = g.Mul(x[i], y[i])
		}
	case "mad":
		x, y, z := S(arg(a, 1)), S(arg(a, 2)), S(arg(a, 3))
		for i := range r {
			r[i] = g.Add(g.Mul(x[i], y[i]), z[i])
		}
	case "lrp":
		s, x, y := S(arg(a, 1)), S(arg(a, 2)), S(arg(a, 3))
		for i := range r {
			r[i] = g.Mk("lrp", s[i], x[i], y[i])
		}
	case "dp3", "dp4", "dp2add":
		x, y := S(arg(a, 1)), S(arg(a, 2))
		n := map[string]int{"dp3": 3, "dp4": 4, "dp2add": 2}[base]
		acc := g.Zero
		for i := 0; i < n; i++ {
			acc = g.Add(acc, g.Mul(x[i], y[i]))
		}
		if base == "dp2add" {
			acc = g.Add(acc, S(arg(a, 3))[0])
		}
		r = [4]int{acc, acc, acc, acc}
	case "rcp":
		v := g.Un("rcp", S(arg(a, 1))[0])
		r = [4]int{v, v, v, v}
	case "rsq":
		v := g.Un("rsq", S(arg(a, 1))[0])
		r = [4]int{v, v, v, v}
	case "nrm":
		x := S(arg(a, 1))
		acc := g.Zero
		for i := 0; i < 3; i++ {
			acc = g.Add(acc, g.Mul(x[i], x[i]))
		}
		q := g.Un("rsq", acc)
		r = [4]int{g.Mul(x[0], q), g.Mul(x[1], q), g.Mul(x[2], q), g.Unk}
	case "max", "min", "pow":
		x, y := S(arg(a, 1)), S(arg(a, 2))
		for i := range r {
			r[i] = g.Bin(base, x[i], y[i])
		}
	case "cmp":
		x, y, z := S(arg(a, 1)), S(arg(a, 2)), S(arg(a, 3))
		for i := range r {
			r[i] = g.Mk("cmp", x[i], y[i], z[i])
		}
	case "frc", "exp", "log", "abs":
		x := S(arg(a, 1))
		for i := range r {
			r[i] = g.Un(base, x[i])
		}
	case "sincos":
		x := S(arg(a, 1))[0]
		r = [4]int{g.Un("cos", x), g.Un("sin", x), g.Unk, g.Unk}
	case "slt", "sge":
		x, y := S(arg(a, 1)), S(arg(a, 2))
		for i := range r {
			r[i] = g.Bin(base, x[i], y[i])
		}
	case "texld", "texldp", "texldl":
		c := S(arg(a, 1))
		sm := texSamplerRe.FindStringSubmatch(arg(a, 2))
		if sm == nil {
			raise("AttributeError: 'NoneType' object has no attribute 'group'")
		}
		sn, _ := strconv.Atoi(sm[1])
		co := [4]int{c[0], c[1], c[2], c[3]}
		if base == "texld" {
			co[3] = g.Zero
		}
		for i := range r {
			r[i] = g.MkTex(base, sn, co, i)
		}
	case "texkill":
		return
	default:
		r = m.unk4()
	}
	m.write(d, r, mods)
}

var (
	ctabRe   = regexp.MustCompile(`(?m)^  (\w+)\s+set=(float4|sampler)\s+reg=(\d+) count=(\d+)`)
	dclTcRe  = regexp.MustCompile(`^dcl_texcoord(\d*) (v\d+)`)
	dclOutRe = regexp.MustCompile(`^dcl_texcoord(\d*) (o\d+)`)
	declRe   = regexp.MustCompile(`\[(\d+)\] stream=(\d+) offset=(\d+) type=(\w+)\((\d+)\) method=\w+\(\d+\) usage=(\w+)\(\d+\) usageIndex=(\d+)`)
)

// ParseCtabRegs is sym.parse_ctab_regs: c register -> constant name, sampler register -> name.
func ParseCtabRegs(text string) (regs map[string]string, samp map[int]string) {
	regs = map[string]string{}
	samp = map[int]string{}
	for _, m := range ctabRe.FindAllStringSubmatch(text, -1) {
		name, st := m[1], m[2]
		reg, _ := strconv.Atoi(m[3])
		cnt, _ := strconv.Atoi(m[4])
		if st == "float4" {
			for k := 0; k < cnt; k++ {
				if cnt == 1 {
					regs[fmt.Sprintf("c%d", reg+k)] = name
				} else {
					regs[fmt.Sprintf("c%d", reg+k)] = fmt.Sprintf("%s[%d]", name, k)
				}
			}
		} else {
			samp[reg] = name
		}
	}
	return
}

// BodyLines is sym.body_lines.
func BodyLines(text string) []string {
	i := strings.Index(text, "---- disassembly ----")
	if i < 0 {
		i = len(text) - 1
		if i < 0 {
			i = 0
		}
	}
	var out []string
	for _, ln := range pySplitLines(text[i:]) {
		if strings.HasPrefix(ln, "    ") && !strings.HasPrefix(ln, "//") {
			out = append(out, ln)
		}
	}
	return out
}

func dclIndex(s string) int {
	if s == "" {
		return 0
	}
	n, _ := strconv.Atoi(s)
	return n
}

// LoadPSText is sym.load_ps on the file's text.
func LoadPSText(g *Graph, text string) (m *Machine, samp map[int]string, err error) {
	err = catch(func() {
		var regs map[string]string
		regs, samp = ParseCtabRegs(text)
		m = NewMachine(g, "ps", regs)
		lines := BodyLines(text)
		for _, ln := range lines {
			s := pyStrip(ln)
			if mm := dclTcRe.FindStringSubmatch(s); mm != nil {
				m.Dcl[mm[2]] = dclIndex(mm[1])
			}
		}
		m.run(lines)
	})
	return
}

// VSDecl is one element of a vertex declaration as sym.load_vs returns it.
type VSDecl struct {
	Stream int
	Offset int
	Type   string
	Usage  string
	Idx    int
}

// LoadVSText is sym.load_vs on the file's text: the machine, texcoord index -> output register, declaration.
func LoadVSText(g *Graph, text string) (m *Machine, outs map[int]string, decl []VSDecl, err error) {
	err = catch(func() {
		regs, _ := ParseCtabRegs(text)
		m = NewMachine(g, "vs", regs)
		lines := BodyLines(text)
		outs = map[int]string{}
		for _, ln := range lines {
			s := pyStrip(ln)
			if mm := dclTcRe.FindStringSubmatch(s); mm != nil {
				m.Dcl[mm[2]] = dclIndex(mm[1])
			}
			if mm := dclOutRe.FindStringSubmatch(s); mm != nil {
				outs[dclIndex(mm[1])] = mm[2]
			}
		}
		m.run(lines)
		head, _, _ := strings.Cut(text, "CTAB")
		for _, mm := range declRe.FindAllStringSubmatch(head, -1) {
			st, _ := strconv.Atoi(mm[2])
			off, _ := strconv.Atoi(mm[3])
			ui, _ := strconv.Atoi(mm[7])
			decl = append(decl, VSDecl{Stream: st, Offset: off, Type: mm[4], Usage: mm[6], Idx: ui})
		}
	})
	return
}

// ---------------------------------------------------------------- analysis

// Linear is sym.linear: (coef, leaf) when n == coef * leaf for an 'in' leaf.
func (g *Graph) Linear(n int) (float64, int, bool) {
	t := g.List[n]
	switch t.Kind {
	case "in":
		return 1.0, n, true
	case "neg":
		c, l, ok := g.Linear(t.A[0])
		if ok {
			return -c, l, true
		}
		return 0, 0, false
	case "mul":
		a, b := t.A[0], t.A[1]
		if g.IsL(a) {
			c, l, ok := g.Linear(b)
			if ok {
				return g.LV(a) * c, l, true
			}
			return 0, 0, false
		}
		if g.IsL(b) {
			c, l, ok := g.Linear(a)
			if ok {
				return g.LV(b) * c, l, true
			}
			return 0, 0, false
		}
		return 0, 0, false
	case "add":
		ca, la, oka := g.Linear(t.A[0])
		cb, lb, okb := g.Linear(t.A[1])
		if oka && okb && la == lb {
			return ca + cb, la, true
		}
		return 0, 0, false
	}
	return 0, 0, false
}

// Pure is sym.pure: built only from literals and non-system texture samples.
func (g *Graph) Pure(n int, cache map[int]bool) bool {
	if r, ok := cache[n]; ok {
		return r
	}
	t := g.List[n]
	var r bool
	switch t.Kind {
	case "lit":
		r = true
	case "tex":
		r = !g.SystemSamplers[t.Sampler]
	case "unk", "in", "cst":
		r = false
	default:
		r = true
		for _, c := range t.A {
			if !g.Pure(c, cache) {
				r = false
				break
			}
		}
	}
	cache[n] = r
	return r
}

// Sig is sym.sig; memo is per mode.
func (g *Graph) Sig(n int, mode string, memo map[int]string) string {
	if r, ok := memo[n]; ok {
		return r
	}
	t := g.List[n]
	var r string
	switch k := t.Kind; k {
	case "lit":
		if mode != "strict" {
			r = "L"
		} else {
			r = PyRepr(PyRound(t.F, 3))
		}
	case "tex":
		ch := string("xyzw"[t.Comp])
		switch mode {
		case "loose":
			r = "T"
		case "fam":
			r = "T." + ch
		default:
			r = fmt.Sprintf("T%d.%s", t.Sampler, ch)
		}
	case "in":
		if mode != "strict" {
			r = "U"
		} else {
			r = fmt.Sprintf("U%s.%s", t.Sem, string("xyzw"[t.Comp]))
		}
	case "cst":
		if mode == "strict" {
			r = fmt.Sprintf("C:%s.%s", t.Name, string("xyzw"[t.Comp]))
		} else {
			r = "C:" + t.Name
		}
	case "add", "mul", "max", "min":
		var items []string
		stack := []int{n}
		for len(stack) > 0 {
			x := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if g.List[x].Kind == k {
				stack = append(stack, g.List[x].A...)
			} else {
				items = append(items, g.Sig(x, mode, memo))
			}
		}
		sort.Strings(items)
		r = k + "(" + strings.Join(items, ",") + ")"
	case "unk":
		r = "?"
	default:
		parts := make([]string, len(t.A))
		for i, c := range t.A {
			parts[i] = g.Sig(c, mode, memo)
		}
		r = k + "(" + strings.Join(parts, ",") + ")"
	}
	memo[n] = r
	return r
}

// Terms is sym.terms.
func (g *Graph) Terms(n int, cache map[int]bool, out *[]int, seen map[int]bool) {
	if seen[n] {
		return
	}
	seen[n] = true
	t := g.List[n]
	if g.Pure(n, cache) {
		if t.Kind != "lit" {
			*out = append(*out, n)
		}
		return
	}
	switch t.Kind {
	case "lit", "in", "cst", "unk":
		return
	}
	for _, c := range t.PyInts() {
		g.Terms(c, cache, out, seen)
	}
}

// Show is sym.show.
func (g *Graph) Show(n int) string { return g.show(n, 0) }

func (g *Graph) show(n, depth int) string {
	t := g.List[n]
	k := t.Kind
	switch k {
	case "lit":
		return PyG4(t.F)
	case "tex":
		return fmt.Sprintf("S%d.%s", t.Sampler, string("xyzw"[t.Comp]))
	case "in":
		return fmt.Sprintf("in%s.%s", t.Sem, string("xyzw"[t.Comp]))
	case "cst":
		return t.Name
	case "unk":
		return "?"
	}
	if depth > 14 {
		return ".."
	}
	switch k {
	case "neg":
		return "-" + g.show(t.A[0], depth+1)
	case "add", "mul":
		var items []string
		stack := []int{n}
		for len(stack) > 0 {
			x := stack[0]
			stack = stack[1:]
			if g.List[x].Kind == k {
				stack = append(append([]int{}, g.List[x].A...), stack...)
			} else {
				items = append(items, g.show(x, depth+1))
			}
		}
		sep := "*"
		if k == "add" {
			sep = " + "
		}
		return "(" + strings.Join(items, sep) + ")"
	}
	parts := make([]string, len(t.A))
	for i, c := range t.A {
		parts[i] = g.show(c, depth+1)
	}
	return k + "(" + strings.Join(parts, ", ") + ")"
}

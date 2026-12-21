package shsurvey

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// surface.py: one material's pixel shader -> surface terms as GLSL statements.

// Unsupported is surface.Unsupported.
type Unsupported struct{ Msg string }

func (e *Unsupported) Error() string { return e.Msg }

func unsupported(format string, a ...any) error { return &Unsupported{Msg: fmt.Sprintf(format, a...)} }

// IsUnsupported reports whether err is (or wraps) a surface.Unsupported.
func IsUnsupported(err error) bool {
	var u *Unsupported
	return errors.As(err, &u)
}

// IndexError is the Python IndexError surface.py can raise (a FLOAT2 element read past its second component).
type IndexError struct{ Msg string }

func (e *IndexError) Error() string { return "IndexError: " + e.Msg }

// OcclusionName is surface.OCCLUSION_NAME; soldier_materials.py replaces it, so it is a variable.
var OcclusionName = regexp.MustCompile(`(?i)(^|_)oc($|_|rgb|rgg|\d)`)

var (
	HalfTypes        = []string{"FLOAT16_4", "FLOAT16_2"}
	lightConstantsRe = regexp.MustCompile(`^(outdoorLight|pointLight|cameraPos)`)
	simpleCoordRe    = regexp.MustCompile(`^(?:\(([-\d.e]+)\*)?s(\d+)\.([xy])\)?$`)
	_                = lightConstantsRe
)

// NormalOffset is surface.NORMAL_OFFSET.
const NormalOffset = 16

// Number is surface.number: a float literal as text.
func Number(value float64) (string, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return "", unsupported("non-finite literal")
	}
	text := PyRepr(value)
	if value < 0 {
		return "(" + text + ")", nil
	}
	return text, nil
}

type strSet map[string]bool

func (s strSet) subsetOf(o ...string) bool {
	for k := range s {
		found := false
		for _, x := range o {
			if k == x {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Terms is the dict decompose / decompose_blended return. Sky is nil with SkyNone set when the dict holds None;
// a lane whose sky is None inside a list is -1 (generate then fails, as Python does with LIST[None]).
type Terms struct {
	Ao, Albedo  []int
	Sky         []int
	SkyNone     bool
	Emissive    []int
	HasEmissive bool
	Alpha       []int
	HasAlpha    bool
}

// Output is one entry of the generated `outputs` dict: GLSL text per lane, or None (Null).
type Output struct {
	Name  string
	Lanes []string
	Null  bool
}

// SamplerRef is one entry of the generated `samplers` list.
type SamplerRef struct {
	Register int
	Texture  string
	Ctab     string
}

// Generated is the dict Material.generate returns. Outputs keep Python's key order.
type Generated struct {
	Statements []string
	Outputs    []Output
	Slots      []int
	UsesWorld  bool
	UsesNormal bool
	Blended    bool
	UsesTime   bool
	UsesFade   bool
	Cutout     string // "" is None
	Samplers   []SamplerRef
	Terms      *Terms
}

// Output looks an output up by name.
func (g *Generated) Output(name string) (Output, bool) {
	for _, o := range g.Outputs {
		if o.Name == name {
			return o, true
		}
	}
	return Output{}, false
}

type sampledKey struct{ Sampler, C0, C1 int }

// Material is surface.Material. The three methods Python subclasses and patches (fade_input, vertex_leaf,
// decompose) can be replaced through the hook fields; each hook may call the DefaultXxx method.
type Material struct {
	G             *Graph
	Survey        *Survey
	VertexFactors bool
	UsesNormal    bool
	DBKey         string
	Analysed      *Analysed
	Out           [4]int
	Textures      map[int]TexEntry
	VS            *VSInfo
	System        map[int]bool
	Slots         map[int]bool
	UsesWorld     bool
	Lines         []string
	Names         map[int]string
	Sampled       map[sampledKey]string
	SampledOrder  []Sampled
	UsesTime      bool
	UsesFade      bool

	leaves map[int]strSet
	fade   map[fadeKey]bool

	FadeInputHook  func(m *Material, t Node) bool
	VertexLeafHook func(m *Material, sem Sem, comp int) (string, error)
	DecomposeHook  func(m *Material) (*Terms, error)
}

// Sampled is one key of Material.sampled in insertion order: (sampler register, u node, v node).
type Sampled struct{ Sampler, C0, C1 int }

type fadeKey struct {
	sem  Sem
	comp int
}

// NewBareMaterial is the state of a Material whose __init__ did not run its analysis (what SoldierMaterial sets
// up itself): the caller fills G, Out, Textures, VS, System, DBKey and Analysed.
func NewBareMaterial(g *Graph) *Material {
	return &Material{G: g, Slots: map[int]bool{}, Names: map[int]string{}, Sampled: map[sampledKey]string{},
		leaves: map[int]strSet{}, fade: map[fadeKey]bool{}}
}

// NewMaterial is Material.__init__(db_key, vertex_factors).
func NewMaterial(s *Survey, dbKey string, vertexFactors bool) (*Material, error) {
	analysed, err := s.Analyse(dbKey)
	if err != nil {
		return nil, err
	}
	if analysed == nil {
		return nil, unsupported("no solved program in db")
	}
	if analysed.VS == "" {
		return nil, fmt.Errorf("TypeError: can only concatenate str (not \"NoneType\") to str")
	}
	m := NewBareMaterial(analysed.G)
	m.Survey = s
	m.VertexFactors = vertexFactors
	m.DBKey = dbKey
	m.Analysed = analysed
	m.Out = analysed.Out
	m.Textures = analysed.Tex
	vs, err := s.VSMap(analysed.G, analysed.VS)
	if err != nil {
		return nil, err
	}
	m.VS = vs
	m.System = map[int]bool{}
	for k := range analysed.G.SystemSamplers {
		m.System[k] = true
	}
	return m, nil
}

func (m *Material) list(n int) Node { return m.G.List[n] }

// TextureName is Material.texture_name; ok is false for None.
func (m *Material) TextureName(register int) (string, bool) {
	e, ok := m.Textures[register]
	if !ok {
		return "", false
	}
	if i := strings.LastIndex(e.Path, "/"); i >= 0 {
		return e.Path[i+1:], true
	}
	return e.Path, true
}

func (m *Material) textureNameOrEmpty(register int) string {
	s, _ := m.TextureName(register)
	return s
}

// DirectLeaves is Material.direct_leaves: leaf kinds of a node, not looking inside texture coordinates.
func (m *Material) DirectLeaves(n int) strSet {
	if r, ok := m.leaves[n]; ok {
		return r
	}
	t := m.list(n)
	r := strSet{}
	switch t.Kind {
	case "lit":
	case "tex":
		if m.System[t.Sampler] {
			r["sys"] = true
		} else {
			r["tex"] = true
		}
	case "in":
		if m.FadeInput(t) {
			r["fade"] = true
		} else {
			r["in"] = true
		}
	case "cst":
		r["cst:"+t.Name] = true
	case "unk":
		r["unk"] = true
	default:
		for _, c := range t.A {
			for k := range m.DirectLeaves(c) {
				r[k] = true
			}
		}
	}
	m.leaves[n] = r
	return r
}

// IsSurface is Material.is_surface.
func (m *Material) IsSurface(n int) bool {
	if m.VertexFactors {
		return m.DirectLeaves(n).subsetOf("tex", "fade", "in")
	}
	return m.DirectLeaves(n).subsetOf("tex", "fade")
}

// FadeInput is Material.fade_input (a hook replaces it).
func (m *Material) FadeInput(t Node) bool {
	if m.FadeInputHook != nil {
		return m.FadeInputHook(m, t)
	}
	return m.DefaultFadeInput(t)
}

// DefaultFadeInput is surface.Material.fade_input.
func (m *Material) DefaultFadeInput(t Node) bool {
	key := fadeKey{t.Sem, t.Comp}
	if v, ok := m.fade[key]; ok {
		return v
	}
	found := false
	if t.Sem.IsInt {
		register, ok := m.VS.Outs[t.Sem.N]
		if ok {
			if vals, has := m.VS.M.Reg[register]; has {
				node := vals[t.Comp]
				names := map[string]bool{}
				for x := range m.Walk(node, nil) {
					if m.list(x).Kind == "cst" {
						names[m.list(x).Name] = true
					}
				}
				found = m.list(node).Kind == "min" && names["transparentStartAndEndAndClamp"]
			}
		}
	}
	m.fade[key] = found
	return found
}

// Factors is Material.factors: the multiplicative factors of n, sorted.
func (m *Material) Factors(n int) []int {
	var out []int
	stack := []int{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if m.list(x).Kind == "mul" {
			stack = append(stack, m.list(x).A...)
		} else {
			out = append(out, x)
		}
	}
	sort.Ints(out)
	return out
}

// Addends is Material.addends: the addends of n, sorted.
func (m *Material) Addends(n int) []int {
	var out []int
	stack := []int{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if m.list(x).Kind == "add" {
			stack = append(stack, m.list(x).A...)
		} else {
			out = append(out, x)
		}
	}
	sort.Ints(out)
	return out
}

// Unlit is Material.unlit.
func (m *Material) Unlit() bool {
	for lane := 0; lane < 3; lane++ {
		if !m.DirectLeaves(m.Out[lane]).subsetOf("tex", "fade") {
			return false
		}
	}
	return true
}

// BareTexture is Material.bare_texture.
func (m *Material) BareTexture(n int) bool {
	t := m.list(n)
	return t.Kind == "tex" && !m.System[t.Sampler]
}

// Product is Material.product.
func (m *Material) Product(nodes []int) int {
	result := m.G.One
	for _, n := range nodes {
		result = m.G.Mul(result, n)
	}
	return result
}

// Decompose is Material.decompose (a hook replaces it).
func (m *Material) Decompose() (*Terms, error) {
	if m.DecomposeHook != nil {
		return m.DecomposeHook(m)
	}
	return m.DefaultDecompose()
}

// DefaultDecompose is surface.Material.decompose.
func (m *Material) DefaultDecompose() (*Terms, error) {
	g := m.G
	cache := map[int]bool{}
	t := &Terms{}
	var sky []int
	anySky := false
	for lane := 0; lane < 3; lane++ {
		diffuse := g.FamAddends(m.Out[lane], cache)
		var parts []int
		for _, a := range diffuse {
			if !(m.list(a).Kind == "lit" && m.list(a).F == 0) {
				parts = append(parts, a)
			}
		}
		if len(parts) != 1 {
			return nil, unsupported("%d diffuse addends in lane %d", len(parts), lane)
		}
		var surface, light []int
		for _, f := range m.Factors(parts[0]) {
			if m.IsSurface(f) {
				surface = append(surface, f)
			} else {
				light = append(light, f)
			}
		}
		var occlusion, rest []int
		for _, f := range surface {
			if m.BareTexture(f) && OcclusionName.MatchString(m.textureNameOrEmpty(m.list(f).Sampler)) {
				occlusion = append(occlusion, f)
			}
		}
		for _, f := range surface {
			in := false
			for _, o := range occlusion {
				if o == f {
					in = true
				}
			}
			if !in {
				rest = append(rest, f)
			}
		}
		t.Ao = append(t.Ao, m.Product(occlusion))
		t.Albedo = append(t.Albedo, m.Product(rest))
		s, ok, err := m.SkyOf(light)
		if err != nil {
			return nil, err
		}
		if ok {
			anySky = true
			sky = append(sky, s)
		} else {
			sky = append(sky, -1)
		}
	}
	if anySky {
		t.Sky = sky
	} else {
		t.SkyNone = true
	}
	return t, nil
}

// SkyOf is Material.sky_of: the bare texture factor that multiplies one addend of the light factor.
func (m *Material) SkyOf(light []int) (int, bool, error) {
	for _, factor := range light {
		if m.list(factor).Kind != "add" {
			continue
		}
		var found [][]int
		for _, addend := range m.Addends(factor) {
			var bare []int
			for _, f := range m.Factors(addend) {
				if m.BareTexture(f) {
					bare = append(bare, f)
				}
			}
			if len(bare) > 0 {
				found = append(found, bare)
			}
		}
		if len(found) == 1 {
			return m.Product(found[0]), true, nil
		}
		if len(found) > 1 {
			return 0, false, unsupported("texture factors in several light addends")
		}
	}
	return 0, false, nil
}

// Blended is Material.blended: (alpha, three un-premultiplied colour nodes), ok false for None.
func (m *Material) Blended() (alpha int, colour [3]int, ok bool) {
	alpha = m.Out[3]
	if m.list(alpha).Kind == "lit" || !m.LeavesDeep(alpha)["fade"] {
		return 0, colour, false
	}
	need := map[int]int{}
	for _, f := range m.Factors(alpha) {
		need[f]++
	}
	for lane := 0; lane < 3; lane++ {
		have := map[int]int{}
		for _, f := range m.Factors(m.Out[lane]) {
			have[f]++
		}
		for k, v := range need {
			if have[k] < v {
				return 0, colour, false
			}
		}
		var rest []int
		for k, c := range have {
			for i := 0; i < c-need[k]; i++ {
				rest = append(rest, k)
			}
		}
		sort.Ints(rest)
		colour[lane] = m.Product(rest)
	}
	return alpha, colour, true
}

// LeavesDeep is Material.leaves_deep: kinds of the inputs and constants anywhere under n.
func (m *Material) LeavesDeep(n int) strSet {
	kinds := strSet{}
	for x := range m.WalkAll(n) {
		t := m.list(x)
		switch t.Kind {
		case "in":
			if m.FadeInput(t) {
				kinds["fade"] = true
			} else {
				kinds["in"] = true
			}
		case "cst":
			kinds["cst:"+t.Name] = true
		}
	}
	return kinds
}

// WalkAll is Material.walk_all (its tex nodes also visit the integers of their tuple as node numbers, as Python does).
func (m *Material) WalkAll(n int) map[int]bool {
	seen := map[int]bool{}
	stack := []int{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[x] {
			continue
		}
		seen[x] = true
		switch m.list(x).Kind {
		case "lit", "in", "cst", "unk":
		default:
			stack = append(stack, m.list(x).PyInts()...)
		}
	}
	return seen
}

// Walk is Material.walk(n, seen): the nodes below n, not looking into leaves or textures. seen may be nil.
func (m *Material) Walk(n int, seen map[int]bool) map[int]bool {
	if seen == nil {
		seen = map[int]bool{}
	}
	stack := []int{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[x] {
			continue
		}
		seen[x] = true
		switch m.list(x).Kind {
		case "lit", "in", "cst", "unk", "tex":
		default:
			stack = append(stack, m.list(x).PyInts()...)
		}
	}
	return seen
}

// DecomposeBlended is Material.decompose_blended.
func (m *Material) DecomposeBlended(colour [3]int) (*Terms, error) {
	g := m.G
	cache := map[int]bool{}
	type lane struct{ light, surface []int }
	var lanes [3]lane
	for l := 0; l < 3; l++ {
		var parts []int
		for _, a := range g.FamAddends(colour[l], cache) {
			if !(m.list(a).Kind == "lit" && m.list(a).F == 0) {
				parts = append(parts, a)
			}
		}
		for _, a := range parts {
			if !m.IsSurface(a) {
				lanes[l].light = append(lanes[l].light, a)
			}
		}
		for _, a := range parts {
			if m.IsSurface(a) {
				lanes[l].surface = append(lanes[l].surface, a)
			}
		}
	}
	any := false
	for _, l := range lanes {
		if len(l.light) > 0 {
			any = true
		}
	}
	one3 := []int{g.One, g.One, g.One}
	if !any {
		return &Terms{Ao: one3, Albedo: colour[:], SkyNone: true}, nil
	}
	t := &Terms{Ao: one3, SkyNone: true, HasEmissive: true}
	for _, l := range lanes {
		products := map[int]bool{}
		var order []int
		for _, a := range l.light {
			var sf []int
			for _, f := range m.Factors(a) {
				if m.IsSurface(f) {
					sf = append(sf, f)
				}
			}
			p := m.Product(sf)
			if !products[p] {
				products[p] = true
				order = append(order, p)
			}
		}
		if len(products) > 1 {
			return nil, unsupported("light addends with different surfaces")
		}
		if len(order) == 1 {
			t.Albedo = append(t.Albedo, order[0])
		} else {
			t.Albedo = append(t.Albedo, g.Zero)
		}
		total := g.Zero
		for _, a := range l.surface {
			total = g.Add(total, a)
		}
		t.Emissive = append(t.Emissive, total)
	}
	return t, nil
}

// VertexLeaf is Material.vertex_leaf (a hook replaces it).
func (m *Material) VertexLeaf(sem Sem, comp int) (string, error) {
	if m.VertexLeafHook != nil {
		return m.VertexLeafHook(m, sem, comp)
	}
	return m.DefaultVertexLeaf(sem, comp)
}

func isHalf(t string) bool { return t == "FLOAT16_4" || t == "FLOAT16_2" }

// DefaultVertexLeaf is surface.Material.vertex_leaf: PS interpolant texcoord<sem>.<comp> -> GLSL text via the vertex shader.
func (m *Material) DefaultVertexLeaf(sem Sem, comp int) (string, error) {
	machine, outs, decl := m.VS.M, m.VS.Outs, m.VS.Decl
	register, ok := "", false
	if sem.IsInt {
		register, ok = outs[sem.N]
	}
	var node int
	if ok {
		var vals [4]int
		vals, ok = machine.Reg[register]
		node = vals[comp]
	}
	if !ok {
		return "", unsupported("texcoord%s not written by the vertex shader", sem)
	}
	t := m.list(node)
	if t.Kind == "lit" {
		return Number(t.F)
	}
	if coef, leaf, lok := m.G.Linear(node); lok {
		lt := m.list(leaf)
		var element *VSDecl
		for k := range decl {
			e := &decl[k]
			if e.Usage == "TEXCOORD" && lt.Sem.IsInt && e.Idx == lt.Sem.N {
				element = e
				break
			}
		}
		if element == nil {
			return "", unsupported("vertex input without declaration")
		}
		vcomp := lt.Comp
		var base int
		var axis string
		switch {
		case isHalf(element.Type):
			base, axis = element.Offset+4*(vcomp/2), string("xy"[vcomp%2])
		case element.Type == "FLOAT2":
			base = element.Offset
			if vcomp > 1 {
				return "", &IndexError{"string index out of range"}
			}
			axis = string("xy"[vcomp])
		default:
			return "", unsupported("vertex element %s", element.Type)
		}
		if vcomp > 3 || (element.Type == "FLOAT2" && vcomp > 1) {
			return "", unsupported("vertex component out of range")
		}
		m.Slots[base] = true
		text := fmt.Sprintf("s%d.%s", base, axis)
		if coef == 1 {
			return text, nil
		}
		c, err := Number(coef)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("(%s*%s)", c, text), nil
	}
	names := m.DirectLeaves(node)
	constants := strSet{}
	for x := range names {
		if strings.HasPrefix(x, "cst:") {
			constants[x] = true
		}
	}
	wanted := fmt.Sprintf("cst:worldMatrix[%d]", comp)
	positions := map[Sem]bool{}
	for x := range m.Walk(node, nil) {
		if m.list(x).Kind == "in" {
			positions[m.list(x).Sem] = true
		}
	}
	firstElement := func() *VSDecl {
		for k := range decl {
			e := &decl[k]
			if e.Usage == "TEXCOORD" && positions[Sem{IsInt: true, N: e.Idx}] {
				return e
			}
		}
		return nil
	}
	if names.subsetOf("in", wanted) && len(constants) == 1 && constants[wanted] && len(positions) == 1 {
		if element := firstElement(); element != nil && element.Offset == 0 {
			m.UsesWorld = true
			return "wp." + string("xyz"[comp]), nil
		}
	}
	if m.VertexFactors && len(names) == 4 && names["in"] && names["cst:worldMatrix[0]"] && names["cst:worldMatrix[1]"] && names["cst:worldMatrix[2]"] && len(positions) == 1 {
		if element := firstElement(); element != nil && element.Offset == NormalOffset {
			m.UsesNormal = true
			return "wn." + string("xyz"[comp]), nil
		}
	}
	return "", unsupported("texcoord%s.%s is neither a vertex slot nor world position", sem, string("xyzw"[comp]))
}

func pyTupleRepr(t Node) string {
	switch t.Kind {
	case "cst":
		return fmt.Sprintf("(%s, %d)", pyStrRepr(t.Name), t.Comp)
	case "unk":
		return "()"
	}
	return "(...)"
}

// pyStrRepr is repr(str) for the ASCII names used here.
func pyStrRepr(s string) string {
	q := "'"
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		q = `"`
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	if q == "'" {
		s = strings.ReplaceAll(s, "'", `\'`)
	}
	return q + s + q
}

// Emit is Material.emit: the name or literal for node n, appending statements for it first.
func (m *Material) Emit(n int) (string, error) {
	if name, ok := m.Names[n]; ok {
		return name, nil
	}
	t := m.list(n)
	kind := t.Kind
	switch kind {
	case "lit":
		return Number(t.F)
	case "in":
		if !t.Sem.IsInt {
			return "", unsupported("pixel input %s", t.Sem)
		}
		if m.FadeInput(t) {
			m.UsesFade = true
			m.Names[n] = "fade"
			return "fade", nil
		}
		text, err := m.VertexLeaf(t.Sem, t.Comp)
		if err != nil {
			return "", err
		}
		m.Names[n] = text
		return text, nil
	case "cst":
		if t.Name == "time" && t.Comp == 0 {
			m.UsesTime = true
			return "uTime", nil
		}
		return "", unsupported("%s in a surface term: %s", kind, pyTupleRepr(t))
	case "unk":
		return "", unsupported("%s in a surface term: %s", kind, pyTupleRepr(t))
	case "tex":
		return m.EmitTexture(n)
	}
	args := make([]string, 0, len(t.A))
	for _, c := range t.A {
		s, err := m.Emit(c)
		if err != nil {
			return "", err
		}
		args = append(args, s)
	}
	a, b := "", "None"
	if len(args) > 0 {
		a = args[0]
	} else {
		a = "None"
	}
	if len(args) > 1 {
		b = args[1]
	}
	third := func() string {
		if len(args) > 2 {
			return args[2]
		}
		raise("IndexError: list index out of range")
		return ""
	}
	var text string
	switch kind {
	case "neg":
		text = fmt.Sprintf("(-%s)", a)
	case "add":
		text = fmt.Sprintf("(%s+%s)", a, b)
	case "mul":
		text = fmt.Sprintf("(%s*%s)", a, b)
	case "abs":
		text = fmt.Sprintf("abs(%s)", a)
	case "sat":
		text = fmt.Sprintf("clamp(%s,0.0,1.0)", a)
	case "rcp":
		text = fmt.Sprintf("rcp(%s)", a)
	case "rsq":
		text = fmt.Sprintf("rsq(%s)", a)
	case "max":
		text = fmt.Sprintf("max(%s,%s)", a, b)
	case "min":
		text = fmt.Sprintf("min(%s,%s)", a, b)
	case "pow":
		text = fmt.Sprintf("dpow(%s,%s)", a, b)
	case "lrp":
		var err error
		err = catch(func() { text = fmt.Sprintf("mix(%s,%s,%s)", third(), b, a) })
		if err != nil {
			return "", err
		}
	case "cmp":
		var err error
		err = catch(func() { text = fmt.Sprintf("cmp(%s,%s,%s)", a, b, third()) })
		if err != nil {
			return "", err
		}
	case "frc":
		text = fmt.Sprintf("fract(%s)", a)
	case "exp":
		text = fmt.Sprintf("exp2(%s)", a)
	case "log":
		text = fmt.Sprintf("log2(%s)", a)
	case "cos":
		text = fmt.Sprintf("cos(%s)", a)
	case "sin":
		text = fmt.Sprintf("sin(%s)", a)
	case "slt":
		text = fmt.Sprintf("slt(%s,%s)", a, b)
	case "sge":
		text = fmt.Sprintf("sge(%s,%s)", a, b)
	default:
		return "", unsupported("operation %s", kind)
	}
	name := fmt.Sprintf("n%d", n)
	m.Lines = append(m.Lines, fmt.Sprintf("float %s = %s;", name, text))
	m.Names[n] = name
	return name, nil
}

// EmitTexture is Material.emit_texture.
func (m *Material) EmitTexture(n int) (string, error) {
	t := m.list(n)
	if t.Name != "texld" {
		return "", unsupported("%s in a surface term", t.Name)
	}
	if _, ok := m.Textures[t.Sampler]; !ok {
		return "", unsupported("s%d has no texture in the state", t.Sampler)
	}
	key := sampledKey{t.Sampler, t.A[0], t.A[1]}
	if _, ok := m.Sampled[key]; !ok {
		u, err := m.Emit(t.A[0])
		if err != nil {
			return "", err
		}
		v, err := m.Emit(t.A[1])
		if err != nil {
			return "", err
		}
		name := fmt.Sprintf("t%d", len(m.Sampled))
		m.Lines = append(m.Lines, fmt.Sprintf("vec4 %s = tx(uT%d,%s,%s);", name, t.Sampler, u, v))
		m.Sampled[key] = name
		m.SampledOrder = append(m.SampledOrder, Sampled(key))
	}
	return fmt.Sprintf("%s.%s", m.Sampled[key], string("xyzw"[t.Comp])), nil
}

// SimpleCoordinate is Material.simple_coordinate: (slot, scale) when both coordinates are k * the two components of
// one vertex slot; ok is false for None.
func (m *Material) SimpleCoordinate(c0, c1 int) (slot int, scale float64, ok bool, err error) {
	type part struct {
		k    float64
		slot int
		axis string
	}
	var parts [2]part
	for i, node := range [2]int{c0, c1} {
		coef, leaf, lok := m.G.Linear(node)
		if !lok {
			return 0, 0, false, nil
		}
		lt := m.list(leaf)
		text, err := m.VertexLeaf(lt.Sem, lt.Comp)
		if err != nil {
			return 0, 0, false, err
		}
		mm := simpleCoordRe.FindStringSubmatch(text)
		if mm == nil {
			return 0, 0, false, nil
		}
		k := 1.0
		if mm[1] != "" {
			k, err = strconv.ParseFloat(mm[1], 64)
			if err != nil {
				return 0, 0, false, fmt.Errorf("%w: could not convert string to float: %q", ErrValue, mm[1])
			}
		}
		sl, _ := strconv.Atoi(mm[2])
		parts[i] = part{coef * k, sl, mm[3]}
	}
	if parts[0].slot == parts[1].slot && parts[0].axis == "x" && parts[1].axis == "y" && PyIsClose(parts[0].k, parts[1].k) {
		return parts[0].slot, parts[0].k, true, nil
	}
	return 0, 0, false, nil
}

// AlphaCutout is Material.alpha_cutout.
func (m *Material) AlphaCutout() bool {
	alpha := m.Out[3]
	return m.list(alpha).Kind != "lit" && m.DirectLeaves(alpha).subsetOf("tex")
}

// AlphaTexture is Material.alpha_texture: the game path of the texture whose alpha is oC0.w, "" with ok false for None.
func (m *Material) AlphaTexture() (string, bool) {
	t := m.list(m.Out[3])
	if t.Kind == "tex" && t.Name == "texld" && !m.System[t.Sampler] && t.Comp == 3 {
		if e, ok := m.Textures[t.Sampler]; ok {
			return e.Path, true
		}
	}
	return "", false
}

// Generate is Material.generate(alpha_test).
func (m *Material) Generate(alphaTest bool) (gen *Generated, err error) {
	var perr error
	perr = catch(func() { gen, err = m.generate(alphaTest) })
	if perr != nil {
		return nil, perr
	}
	return gen, err
}

func (m *Material) generate(alphaTest bool) (*Generated, error) {
	alpha, colour, blended := m.Blended()
	var terms *Terms
	var err error
	if blended {
		terms, err = m.DecomposeBlended(colour)
		if err != nil {
			return nil, err
		}
		terms.Alpha = []int{alpha}
		terms.HasAlpha = true
	} else {
		terms, err = m.Decompose()
		if err != nil {
			return nil, err
		}
	}
	var outputs []Output
	type named struct {
		name  string
		nodes []int
		none  bool
		has   bool
	}
	for _, nm := range []named{
		{"albedo", terms.Albedo, false, true},
		{"ao", terms.Ao, false, true},
		{"sky", terms.Sky, terms.SkyNone, true},
		{"emissive", terms.Emissive, false, terms.HasEmissive},
		{"alpha", terms.Alpha, false, terms.HasAlpha},
	} {
		if !nm.has {
			continue
		}
		if nm.none {
			outputs = append(outputs, Output{Name: nm.name, Null: true})
			continue
		}
		lanes := make([]string, 0, len(nm.nodes))
		for _, node := range nm.nodes {
			if node < 0 {
				return nil, fmt.Errorf("TypeError: list indices must be integers or slices, not NoneType")
			}
			s, err := m.Emit(node)
			if err != nil {
				return nil, err
			}
			lanes = append(lanes, s)
		}
		outputs = append(outputs, Output{Name: nm.name, Lanes: lanes})
	}
	cutout := ""
	if alphaTest && !blended && m.AlphaCutout() {
		cutout, err = m.Emit(m.Out[3])
		if err != nil {
			return nil, err
		}
	} else if m.UsesTime && !blended {
		if m.list(m.Out[3]).Kind == "lit" {
			return nil, unsupported("time in a shader that is neither blended nor cut out")
		}
		cutout, err = m.Emit(m.Out[3])
		if err != nil {
			return nil, err
		}
	}
	var registers []int
	seen := map[int]bool{}
	for k := range m.Sampled {
		if !seen[k.Sampler] {
			seen[k.Sampler] = true
			registers = append(registers, k.Sampler)
		}
	}
	sort.Ints(registers)
	var slots []int
	for s := range m.Slots {
		slots = append(slots, s)
	}
	sort.Ints(slots)
	gen := &Generated{
		Statements: append([]string(nil), m.Lines...), Outputs: outputs, Slots: slots, UsesWorld: m.UsesWorld, UsesNormal: m.UsesNormal,
		Blended: blended, UsesTime: m.UsesTime, UsesFade: m.UsesFade, Cutout: cutout, Terms: terms,
	}
	for _, s := range registers {
		e := m.Textures[s]
		gen.Samplers = append(gen.Samplers, SamplerRef{Register: s, Texture: e.Path, Ctab: e.Ctab})
	}
	return gen, nil
}

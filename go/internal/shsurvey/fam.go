package shsurvey

import (
	"sort"
	"strings"
)

// fam.py and ext.py.

// Survey is the shader dump with the questions of fam.py, ext.py and surface.py asked of it.
type Survey struct {
	Dump *Dump
}

// NewSurvey wraps a dump.
func NewSurvey(d *Dump) *Survey { return &Survey{Dump: d} }

// Analysed is the dict fam.analyse returns. G is the graph that analysis built (Python's global sym.LIST).
type Analysed struct {
	G            *Graph
	DB           string
	PS, VS       string
	Tex          map[int]TexEntry
	TexOrder     []int
	Samp         map[int]string
	Variant      string
	Sig          map[string][3][]string // mode ("fam", "loose", "strict") -> per lane sorted signatures
	NSamplers    int
	UsedSamplers []int
	M            *Machine
	Out          [4]int
}

// HasSpec is fam.has_spec.
func (g *Graph) HasSpec(n int, cache map[int]bool, seen map[int]bool) bool {
	if seen[n] {
		return false
	}
	seen[n] = true
	t := g.List[n]
	if t.Kind == "pow" && !g.Pure(t.A[0], cache) {
		return true
	}
	for _, c := range t.PyInts() {
		if g.HasSpec(c, cache, seen) {
			return true
		}
	}
	return false
}

// FamAddends is fam.addends: the addends of n that hold no pow of an impure value, in Python's visiting order.
func (g *Graph) FamAddends(n int, cache map[int]bool) []int {
	var items []int
	stack := []int{n}
	for len(stack) > 0 {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if g.List[x].Kind == "add" {
			stack = append(stack, g.List[x].A...)
		} else {
			items = append(items, x)
		}
	}
	var out []int
	for _, a := range items {
		if !g.HasSpec(a, cache, map[int]bool{}) {
			out = append(out, a)
		}
	}
	return out
}

// SystemSamplerSet fills g.SystemSamplers from the sampler names (those starting with outdoorLight).
func (g *Graph) SetSystemSamplers(samp map[int]string) {
	g.SystemSamplers = map[int]bool{}
	for k, v := range samp {
		if strings.HasPrefix(v, "outdoorLight") {
			g.SystemSamplers[k] = true
		}
	}
}

// Analyse is fam.analyse(dbkey). It returns (nil, nil) where Python returns None.
func (s *Survey) Analyse(dbKey string) (*Analysed, error) {
	idx, err := s.Dump.Index()
	if err != nil {
		return nil, err
	}
	ent, ok := idx[Casefold(dbKey)]
	if !ok {
		return nil, nil
	}
	rows, err := s.Dump.ParseMaterial(ent.File)
	if err != nil {
		return nil, err
	}
	r, ok, err := s.Dump.PickMain(rows)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	text, err := s.Dump.ReadShader(r.PS)
	if err != nil {
		return nil, err
	}
	g := NewGraph()
	m, samp, err := LoadPSText(g, text)
	if err != nil {
		return nil, err
	}
	g.SetSystemSamplers(samp)
	out, ok := m.Reg["oC0"]
	if !ok {
		return nil, nil
	}
	cache := map[int]bool{}
	res := &Analysed{G: g, DB: dbKey, PS: r.PS, VS: r.VS, Tex: r.Tex, TexOrder: r.TexOrder, Samp: samp, Variant: r.Variant,
		Sig: map[string][3][]string{}, M: m, Out: out}
	for _, mode := range []string{"fam", "loose", "strict"} {
		memo := map[int]string{}
		var lanes [3][]string
		for ln := 0; ln < 3; ln++ {
			var ts []int
			for _, ad := range g.FamAddends(out[ln], cache) {
				g.Terms(ad, cache, &ts, map[int]bool{})
			}
			sigs := make([]string, len(ts))
			for i, t := range ts {
				sigs[i] = g.Sig(t, mode, memo)
			}
			sort.Strings(sigs)
			lanes[ln] = sigs
		}
		res.Sig[mode] = lanes
	}
	used := map[int]bool{}
	for _, t := range g.List {
		if t.Kind == "tex" && !g.SystemSamplers[t.Sampler] {
			used[t.Sampler] = true
		}
	}
	res.NSamplers = len(used)
	for k := range used {
		res.UsedSamplers = append(res.UsedSamplers, k)
	}
	sort.Ints(res.UsedSamplers)
	return res, nil
}

// VSInfo is ext.vs_map's triple: the machine, texcoord index -> output register, declaration.
type VSInfo struct {
	M    *Machine
	Outs map[int]string
	Decl []VSDecl
}

// VSMap is ext.vs_map: the vertex shader's file is loaded into the graph g.
func (s *Survey) VSMap(g *Graph, vsfile string) (*VSInfo, error) {
	text, err := s.Dump.ReadShader(vsfile)
	if err != nil {
		return nil, err
	}
	m, outs, decl, err := LoadVSText(g, text)
	if err != nil {
		return nil, err
	}
	return &VSInfo{M: m, Outs: outs, Decl: decl}, nil
}

// ELSZ is ext.ELSZ: byte size of one component of a vertex element type.
var ELSZ = map[string]int{"FLOAT16_4": 2, "FLOAT16_2": 2, "FLOAT1": 4, "FLOAT2": 4, "FLOAT3": 4, "FLOAT4": 4, "SHORT2N": 2, "SHORT4N": 2,
	"SHORT2": 2, "SHORT4": 2, "USHORT2N": 2, "USHORT4N": 2, "UBYTE4N": 1, "UBYTE4": 1, "D3DCOLOR": 1}

// UVSource is one entry of ext.uv_source's result: (coefficient, byte offset, element type).
type UVSource struct {
	Coef   float64
	Offset int
	Type   string
}

// UVSource is ext.uv_source: for the two pixel coordinates, the vertex element each is a multiple of. ok is false
// where Python returns None.
func (g *Graph) UVSource(coord [2]int, vs *VSInfo) (res [2]UVSource, ok bool) {
	for i, n := range coord {
		psCoef, leaf, lok := g.Linear(n)
		if !lok {
			return res, false
		}
		lt := g.List[leaf]
		if !lt.Sem.IsInt {
			return res, false
		}
		oreg, found := vs.Outs[lt.Sem.N]
		if !found {
			return res, false
		}
		vals, found := vs.M.Reg[oreg]
		if !found {
			return res, false
		}
		vcoef, vleaf, vok := g.Linear(vals[lt.Comp])
		if !vok {
			return res, false
		}
		vt := g.List[vleaf]
		var el *VSDecl
		for k := range vs.Decl {
			e := &vs.Decl[k]
			if e.Usage == "TEXCOORD" && vt.Sem.IsInt && e.Idx == vt.Sem.N {
				el = e
				break
			}
		}
		if el == nil {
			return res, false
		}
		sz, has := ELSZ[el.Type]
		if !has {
			sz = 4
		}
		res[i] = UVSource{Coef: psCoef * vcoef, Offset: el.Offset + sz*vt.Comp, Type: el.Type}
	}
	return res, true
}

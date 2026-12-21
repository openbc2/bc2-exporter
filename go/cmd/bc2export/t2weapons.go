package main

// bc2export t2-weapons: port of the earlier browser prototype (+ tools/merge_materials.py): the GLSL surface programs of the
// third-person weapon meshes' pixel shaders (common/weaponmat.json). It is the soldier pipeline (t2soldiers*.go) with the patches
// weapon_materials.py puts on soldier_materials.py: the outdoor cube map and camera-dependent reflection maps read as 0, `constants`
// (PickupSpec) is 0, sums collect like terms, the skinned vertex normal is `wn`, and a second pass that picks the `def` literals of a
// Fresnel term. The patches are switched on by t2sCtx.w / t2sBuilder.weapon (nil / false for the soldiers).
//
// Inputs come from the game folder only (the meshes through the maps' stores, the shader databases through shader-dump); the list of
// models is the `models` object of weapons.json (--weapons). --controls (mutants; they only fill the validation file) is not ported.
//
// t2WeaponsBuild is the in-process entry point the weapons part of `world` can call.

import (
	"flag"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"bc2export/internal/pyrand"
	"bc2export/internal/shsurvey"
)

const (
	t2wMaxGap = 0.03
)

var t2wNotGenerated = []string{"scopeglass", "glass"}

// t2wState is the module state weapon_materials.py keeps in CUBE, PIXEL_INPUTS and FORCED.
type t2wState struct {
	ctx    *t2sCtx
	cube   map[int]bool // CUBE['registers']: the pair of the running trial
	level  float64      // CUBE['level']: 0.3, 0 while a cube `zero` is active
	cubeOf map[*t2Pair]map[int]bool
}

func newT2wState(c *t2sCtx) *t2wState {
	return &t2wState{ctx: c, level: 0.3, cubeOf: map[*t2Pair]map[int]bool{}}
}

// constants is validate_materials.constants with weapon_materials' patch: `constants` (PickupSpec) is 0.
func (c *t2sCtx) constants(prog *shsurvey.Prog, rng *pyrand.Random) map[string][4]float64 {
	values := t2Constants(prog, rng, true)
	if c.w != nil {
		for _, e := range prog.Ctab {
			if e.Name == "constants" && e.Set == "float4" {
				values[fmt.Sprintf("c%d", e.Reg)] = [4]float64{}
			}
		}
	}
	return values
}

func defItems(values []float64) []t2sZero {
	out := make([]t2sZero, 0, len(values))
	for _, v := range values {
		out = append(out, t2sZero{kind: "def", value: v})
	}
	return out
}

// initPair is weapon_materials.pair_init after SoldierPair.__init__: the cube maps (system samplers but the shadow map, and the 2D
// samplers read at camera dependent coordinates) leave the pair's system set.
func (w *t2wState) initPair(p *t2Pair, ps string) error {
	text, err := w.ctx.dump.ReadShader(ps)
	if err != nil {
		return err
	}
	g := shsurvey.NewGraph()
	machine, _, err := shsurvey.LoadPSText(g, text)
	if err != nil {
		return err
	}
	cube := map[int]bool{}
	for r := range p.system {
		if r != 0 {
			cube[r] = true
		}
	}
	for r := range t2wCameraSamplers(g, machine) {
		cube[r] = true
	}
	for r := range cube {
		delete(p.system, r)
	}
	w.cubeOf[p] = cube
	return nil
}

// t2wCameraSamplers is camera_samplers: registers of the 2D samplers read at coordinates that depend on the camera.
func t2wCameraSamplers(g *shsurvey.Graph, m *shsurvey.Machine) map[int]bool {
	reach := map[int]bool{}
	known := map[int]bool{}
	var camera func(n int) bool
	camera = func(n int) bool {
		if known[n] {
			return reach[n]
		}
		t := g.List[n]
		r := t.Kind == "cst" && t.Name == "cameraPos"
		if t.Kind != "lit" && t.Kind != "cst" && t.Kind != "unk" && t.Kind != "in" {
			kids := t.A
			if t.Kind == "tex" {
				kids = t.A[:2]
			}
			r = false
			for _, c := range kids {
				if camera(c) {
					r = true
					break
				}
			}
		}
		known[n] = true
		reach[n] = r
		return r
	}
	found := map[int]bool{}
	lanes, ok := m.Reg["oC0"]
	if !ok {
		return found
	}
	stack := append([]int(nil), lanes[:3]...)
	seen := map[int]bool{}
	for len(stack) > 0 {
		n := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[n] {
			continue
		}
		seen[n] = true
		t := g.List[n]
		switch {
		case t.Kind == "tex":
			if camera(t.A[0]) || camera(t.A[1]) {
				found[t.Sampler] = true
			}
		case t.Kind != "lit" && t.Kind != "cst" && t.Kind != "unk" && t.Kind != "in":
			stack = append(stack, t.A...)
		}
	}
	return found
}

// ---- sums that collect like terms (weapon_materials.canonical / terms)

func (b *t2sBuilder) collectTerms(n int, coefficient float64, out map[string]*t2wTerm) {
	g := b.g
	t := g.List[n]
	switch t.Kind {
	case "add":
		b.collectTerms(t.A[0], coefficient, out)
		b.collectTerms(t.A[1], coefficient, out)
		return
	case "lit":
		term := out[""]
		if term == nil {
			term = &t2wTerm{}
			out[""] = term
		}
		term.v += float64(coefficient * t.F)
		return
	}
	coef, factors := b.splitTerm(n)
	if len(factors) == 1 {
		for node, count := range factors {
			if count == 1 && g.List[node].Kind == "add" {
				b.collectTerms(node, float64(coefficient*coef), out)
				return
			}
		}
	}
	keys := t2sIntKeys(factors)
	flat := make([]int, 0, 2*len(keys))
	var id strings.Builder
	for _, k := range keys {
		flat = append(flat, k, factors[k])
		fmt.Fprintf(&id, "%d:%d,", k, factors[k])
	}
	term := out[id.String()]
	if term == nil {
		term = &t2wTerm{key: flat}
		out[id.String()] = term
	}
	term.v += float64(coefficient * coef)
}

type t2wTerm struct {
	key []int // flattened (node, count) pairs
	v   float64
}

func (b *t2sBuilder) collectSum(n int) int {
	collected := map[string]*t2wTerm{}
	b.collectTerms(n, 1.0, collected)
	terms := make([]*t2wTerm, 0, len(collected))
	for _, t := range collected {
		terms = append(terms, t)
	}
	sort.Slice(terms, func(i, j int) bool {
		a, c := terms[i].key, terms[j].key
		for k := 0; k < len(a) && k < len(c); k++ {
			if a[k] != c[k] {
				return a[k] < c[k]
			}
		}
		return len(a) < len(c)
	})
	result := b.g.Zero
	for _, t := range terms {
		if t.v != 0 {
			factors := map[int]int{}
			for i := 0; i < len(t.key); i += 2 {
				factors[t.key[i]] = t.key[i+1]
			}
			result = b.g.Add(result, b.product(t.v, factors))
		}
	}
	return result
}

// ---- the material: vertex declaration of the primitive's layout, the `wn` vertex leaf, the camera samplers

type t2wDeclRow = shsurvey.VSDecl

// declBlocksFull is decl_blocks with the usage of each element (declBlocks of t2soldiers.go keeps offset, type and index only).
func (c *t2sCtx) declBlocksFull(vs string) ([][]t2wDeclRow, error) {
	text, err := c.dump.ReadShader(vs)
	if err != nil {
		return nil, err
	}
	head, _, _ := strings.Cut(text, "CTAB")
	var blocks [][]t2wDeclRow
	for _, m := range t2DeclRe.FindAllStringSubmatch(head, -1) {
		idx0, _ := strconv.Atoi(m[1])
		stream, _ := strconv.Atoi(m[2])
		off, _ := strconv.Atoi(m[3])
		uidx, _ := strconv.Atoi(m[6])
		if idx0 == 0 {
			blocks = append(blocks, nil)
		}
		if stream == 0 {
			if len(blocks) == 0 {
				return nil, fmt.Errorf("IndexError: list index out of range")
			}
			blocks[len(blocks)-1] = append(blocks[len(blocks)-1], t2wDeclRow{Offset: off, Type: m[4], Usage: m[5], Idx: uidx})
		}
	}
	return blocks, nil
}

var t2wDefLine = regexp.MustCompile(`(?m)(^\s*def c\d+, )(.*)$`)

// forcePS is weapon_materials.load_ps for a file in FORCED: the `def` literals equal to one of `forced` read as 0.
func forcePS(text string, forced []float64) string {
	var out strings.Builder
	last := 0
	for _, loc := range t2wDefLine.FindAllStringSubmatchIndex(text, -1) {
		out.WriteString(text[last:loc[0]])
		out.WriteString(text[loc[2]:loc[3]])
		parts := strings.Split(text[loc[4]:loc[5]], ",")
		for i, p := range parts {
			v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err == nil {
				for _, one := range forced {
					if math.Abs(v-one) < 1e-6*math.Max(1.0, math.Abs(one)) {
						v = 0.0
						break
					}
				}
			}
			if i > 0 {
				out.WriteString(", ")
			}
			out.WriteString(strconv.FormatFloat(v, 'f', -1, 64))
		}
		last = loc[1]
	}
	out.WriteString(text[last:])
	return out.String()
}

// materialOf is material_of: SoldierMaterial reading slots through the vertex declaration of this primitive's layout, with
// weapon_materials' patches; forced are the `def` literals of second_pass (nil in the first pass).
func (c *t2sCtx) materialOf(dbKey string, row *t2sRow, uv []int, normal int, forced []float64) (*t2sMaterial, error) {
	g := shsurvey.NewGraph()
	text, err := c.dump.ReadShader(row.ps)
	if err != nil {
		return nil, err
	}
	if forced != nil {
		text = forcePS(text, forced)
	}
	machine, samp, err := shsurvey.LoadPSText(g, text)
	if err != nil {
		return nil, err
	}
	g.SetSystemSamplers(samp)
	out, ok := machine.Reg["oC0"]
	if !ok {
		return nil, &shsurvey.Unsupported{Msg: "no oC0"}
	}
	m := shsurvey.NewBareMaterial(g)
	m.Survey = c.survey
	m.DBKey = dbKey
	m.Analysed = &shsurvey.Analysed{G: g, DB: dbKey, PS: row.ps, VS: row.vs, Tex: row.tex, Samp: samp, M: machine, Out: out}
	m.Out = out
	m.Textures = row.tex
	if m.VS, err = c.survey.VSMap(g, row.vs); err != nil {
		return nil, err
	}
	m.System = map[int]bool{}
	for k := range g.SystemSamplers {
		m.System[k] = true
	}
	m.VertexFactors = true
	s := &t2sMaterial{ctx: c, m: m, g: g, b: &t2sBuilder{g: g, system: m.System, weapon: true}}
	m.FadeInputHook = func(*shsurvey.Material, shsurvey.Node) bool { return false }
	m.DecomposeHook = func(m *shsurvey.Material) (*shsurvey.Terms, error) {
		for r := range t2wCameraSamplers(m.G, m.Analysed.M) { // rebuild() reads what it finds here as 0
			m.System[r] = true
		}
		return s.decompose(m)
	}
	m.VertexLeafHook = func(m *shsurvey.Material, sem shsurvey.Sem, comp int) (string, error) {
		return c.wVertexLeaf(m, sem, comp)
	}
	// the declaration of this layout: with a shader database the row's own (rowByGeometry), else the dump block the layout matches
	if c.db != nil {
		var chosen []t2wDeclRow
		for _, d := range row.decl {
			chosen = append(chosen, t2wDeclRow{Offset: d.offset, Type: d.typ, Usage: d.usage, Idx: d.index})
		}
		vs := *m.VS
		vs.Decl = chosen
		m.VS = &vs
		return s, nil
	}
	target, err := c.reads(row.vs, uv, normal)
	if err != nil {
		return nil, err
	}
	blocks, err := c.declBlocksFull(row.vs)
	if err != nil {
		return nil, err
	}
	plain, err := c.declBlocks(row.vs)
	if err != nil {
		return nil, err
	}
	var chosen []t2wDeclRow
	found := false
	for i, b := range plain {
		blockUV, err := c.uvOf(b, uv, normal, row.vs)
		if err != nil {
			return nil, err
		}
		if blockUV != nil && equalInts(blockUV, target) {
			chosen, found = blocks[i], true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("StopIteration")
	}
	vs := *m.VS
	vs.Decl = chosen
	m.VS = &vs
	return s, nil
}

// wVertexLeaf is weapon_materials.vertex_leaf: surface.Material.vertex_leaf, and the normal of a skinned vertex.
func (c *t2sCtx) wVertexLeaf(m *shsurvey.Material, sem shsurvey.Sem, comp int) (string, error) {
	text, err := m.DefaultVertexLeaf(sem, comp)
	if err == nil || !shsurvey.IsUnsupported(err) {
		return text, err
	}
	machine, outs := m.VS.M, m.VS.Outs
	if !sem.IsInt {
		return "", err
	}
	register, ok := outs[sem.N]
	if !ok {
		return "", err
	}
	lanes, ok := machine.Reg[register]
	if !ok {
		return "", err
	}
	node := lanes[comp]
	inputs := map[int]bool{}
	bones := true
	for x := range m.Walk(node, nil) {
		t := m.G.List[x]
		switch t.Kind {
		case "in":
			if t.Sem.IsInt {
				inputs[t.Sem.N] = true
			}
		case "cst":
			if !strings.HasPrefix(t.Name, "boneMatrices") {
				bones = false
			}
		}
	}
	wanted, nerr := c.normalInput(m.Analysed.VS)
	if nerr != nil {
		return "", nerr
	}
	high := map[int]bool{}
	for i := range inputs {
		if i > 2 {
			high[i] = true
		}
	}
	// Inputs 0 to 2 are position, bone numbers and weights (vs_normal_input); position must not be among them.
	if !inputs[0] && len(high) == 1 && wanted >= 0 && high[wanted] && bones {
		m.UsesNormal = true
		return "wn." + string("xyz"[comp]), nil
	}
	return "", err
}

// ---- primitives of the weapon meshes (weapon_primitives)

type t2wModel struct{ name, mesh string }

type t2wPrim struct {
	model, subset, shader string
	dbKey                 string
	hasKey                bool
	uv                    []int // sorted, with repeats
	normal, triangles     int
	geo                   t2sGeoReq // the name-table subset key and bones per vertex (rowByGeometry)
}

// t2WeaponModels reads the `models` of a weapons.json (name -> {mesh}) in file order.
func t2WeaponModels(weaponsJSON []byte) ([]t2wModel, error) {
	doc, err := parseOrdered(weaponsJSON)
	if err != nil {
		return nil, err
	}
	models, _ := oGet(doc, "models").(*omap)
	if models == nil {
		return nil, fmt.Errorf("weapons.json: no models")
	}
	var out []t2wModel
	for i, k := range models.keys {
		out = append(out, t2wModel{k, oStr(oGet(models.vals[i], "mesh"))})
	}
	return out, nil
}

func (c *t2sCtx) weaponPrimitives(e *wExport, models []t2wModel) ([]t2wPrim, []string, error) {
	var found []t2wPrim
	var absent []string
	glbs := map[string]*wGLB{}
	for _, model := range models {
		stem, ok := e.stems[strings.ToLower(model.mesh)]
		if !ok {
			absent = append(absent, model.name)
			continue
		}
		g := glbs[stem]
		if g == nil {
			var err error
			if g, err = e.glb(stem); err != nil {
				return nil, nil, err
			}
			glbs[stem] = g
		}
		nodes := wlList(oGet(g.doc, "nodes"))
		var lod0 any
		for _, i := range wlList(oPath(g.doc, "scenes", 0, "nodes")) {
			if oStr(oGet(nodes[oInt(i)], "name")) == "lod0" {
				lod0 = nodes[oInt(i)]
			}
		}
		if lod0 == nil {
			return nil, nil, fmt.Errorf("%s: KeyError: 'lod0'", model.mesh)
		}
		var list []any
		for _, i := range wlList(oGet(lod0, "children")) {
			list = append(list, nodes[oInt(i)])
		}
		if len(list) == 0 {
			list = []any{lod0}
		}
		for _, node := range list {
			meshIdx := oGet(node, "mesh")
			if meshIdx == nil {
				continue
			}
			for _, pr := range wlList(oPath(g.doc, "meshes", oInt(meshIdx), "primitives")) {
				extras, _ := oGet(pr, "extras").(*omap)
				if extras == nil {
					return nil, nil, fmt.Errorf("%s: KeyError: 'extras'", model.mesh)
				}
				subset := oStr(oGet(extras, "subset"))
				if strings.Contains(strings.ToLower(subset), "zonly") {
					continue
				}
				attrMap, _ := oGet(extras, "attribute_map").(*omap)
				attrs, _ := oGet(pr, "attributes").(*omap)
				if attrMap == nil || attrs == nil {
					return nil, nil, fmt.Errorf("%s: no attribute_map", model.mesh)
				}
				var offsets []int
				for i, key := range attrMap.keys {
					if !(strings.HasPrefix(key, "TEXCOORD_") || strings.HasPrefix(key, "_UV1D_")) {
						continue
					}
					off := oGet(attrMap.vals[i], "offset")
					if off == nil || !attrs.has(key) {
						continue
					}
					offsets = append(offsets, oInt(off))
				}
				sort.Ints(offsets)
				shader := oStr(oGet(extras, "shader"))
				normalInfo := oGet(attrMap, "NORMAL")
				if normalInfo == nil {
					return nil, nil, fmt.Errorf("%s: KeyError: 'NORMAL'", model.mesh)
				}
				p := t2wPrim{model: model.name, subset: subset, shader: shader, uv: offsets, normal: oInt(oGet(normalInfo, "offset")),
					triangles: oInt(oPath(g.doc, "accessors", oInt(oGet(pr, "indices")), "count")) / 3, geo: t2sGeoOf(model.mesh, extras)}
				if row, ok := c.index[shsurvey.Casefold(model.mesh+"/"+shader)]; ok {
					p.dbKey, p.hasKey = row.Material, true
				}
				found = append(found, p)
			}
		}
	}
	return found, absent, nil
}

func t2wGenerated(p t2wPrim) bool {
	if !p.hasKey {
		return false
	}
	name := strings.ToLower(p.shader[strings.LastIndex(p.shader, "/")+1:])
	for _, word := range t2wNotGenerated {
		if strings.Contains(name, word) {
			return false
		}
	}
	return true
}

// ---- the table (transpile, add_program)

type t2wRun struct {
	c        *t2sCtx
	res      *t2sResult
	normalOf map[string]bool
}

func (r *t2wRun) addProgram(e *t2sEntry, row *t2sRow, mat *t2sMaterial, gen *shsurvey.Generated, zero *t2sZero) {
	pid := t2sProgramID(gen)
	if _, ok := r.res.programs[pid]; !ok {
		registers := make([]int, len(gen.Samplers))
		for i, s := range gen.Samplers {
			registers[i] = s.Register
		}
		rec := &t2sProgram{id: pid, statements: gen.Statements, outputs: gen.Outputs, slots: gen.Slots, world: gen.UsesWorld, registers: registers,
			ps: row.ps, vs: row.vs, dropped: mat.droppedDescription(), zeroOptions: []t2sZero{{kind: "cube"}}, zero: zero, maxError: math.NaN()}
		if zero != nil {
			rec.settled = true
		}
		r.res.programs[pid] = rec
		r.res.programOrder = append(r.res.programOrder, pid)
		r.normalOf[pid] = gen.UsesNormal
	}
	mid := t2sMaterialID(pid, gen)
	if !r.res.materials.has(mid) {
		textures, srgb := newOmap(), newOmap()
		for _, s := range gen.Samplers {
			textures.set(strconv.Itoa(s.Register), s.Texture)
		}
		for i, k := range textures.keys {
			srgb.set(k, t2sIsSrgb(textures.vals[i].(string)))
		}
		r.res.materials.set(mid, om("program", pid, "textures", textures, "srgb", srgb))
		r.res.matProgram[mid] = pid
	}
	e.unsupported = ""
	e.material, e.ps, e.vs = mid, row.ps, row.vs
}

// transpile is weapon_materials.transpile.
func (r *t2wRun) transpile(pairs []t2sPrim) error {
	for _, p := range pairs {
		e := &t2sEntry{key: p.uvKey, dbKey: p.dbKey, uv: p.uv, normal: p.normal}
		err := func() error {
			row, err := r.c.chooseRow(p.dbKey, p.uv, p.normal)
			if err != nil {
				return err
			}
			if row == nil {
				return &shsurvey.Unsupported{Msg: "no vertex shader reads this vertex layout"}
			}
			mat, err := r.c.materialOf(p.dbKey, row, p.uv, p.normal, nil)
			if err != nil {
				return err
			}
			gen, err := mat.m.Generate(false)
			if err != nil {
				return err
			}
			r.addProgram(e, row, mat, gen, nil)
			return nil
		}()
		if err != nil {
			if !shsurvey.IsUnsupported(err) {
				return fmt.Errorf("%s: %w", p.uvKey, err)
			}
			e.unsupported = err.Error()
		}
		r.res.entries = append(r.res.entries, e)
		r.res.byKey[e.key] = e
	}
	return nil
}

// meanGap is mean_gap: mean of |shader with the cube at 0 - program| over random inputs.
func (c *t2sCtx) meanGap(prog *t2sProgram, pairs []*t2sPair, trials int, seed int64) (float64, error) {
	rng := pyrand.New(seed)
	total, runs := 0.0, 0
	for _, pair := range pairs {
		for t := 0; t < trials; t++ {
			var expected [4]float64
			var got []float64
			var terr error
			func() {
				restore := c.zeroing(pair, &t2sZero{kind: "cube"})
				defer restore()
				var slots *t2Slots
				expected, slots, terr = c.trial(pair.t2Pair, rng)
				if terr == nil {
					got, terr = c.stored(prog, slots)
				}
			}()
			if terr != nil {
				if t2Invalid(terr) {
					continue
				}
				return 0, terr
			}
			if finite4(expected) {
				sum := 0.0
				for i := 0; i < 3 && i < len(got); i++ {
					sum += math.Abs(expected[i] - got[i])
				}
				total += sum / 3
				runs++
			}
		}
	}
	if runs == 0 {
		return math.Inf(1), nil
	}
	return total / float64(runs), nil
}

type t2wChoice struct {
	gap    float64
	chosen []float64
	mat    *t2sMaterial
	gen    *shsurvey.Generated
	zero   *t2sZero
}

func skippable(err error) bool {
	if shsurvey.IsUnsupported(err) {
		return true
	}
	t := err.Error()
	return strings.HasPrefix(t, "KeyError") || strings.HasPrefix(t, "IndexError")
}

// secondPass is second_pass: for every key whose program did not validate, the `def` literal (or two) of a Fresnel term set to 0.
func (r *t2wRun) secondPass() error {
	c := r.c
	for _, e := range r.res.entries {
		if e.material != "" && r.res.programs[r.res.matProgram[e.material]].validated {
			continue
		}
		row, err := c.chooseRow(e.dbKey, e.uv, e.normal)
		if err != nil {
			return err
		}
		if row == nil {
			continue
		}
		pairs, err := c.pairsOf(e)
		if err != nil {
			return err
		}
		if len(pairs) > 2 {
			pairs = pairs[:2]
		}
		ps, err := c.psProg(row.ps)
		if err != nil {
			return err
		}
		seen := map[float64]bool{}
		var literals []float64
		for _, values := range ps.Defs {
			for _, v := range values {
				if v == 0.0 || v == 1.0 || v == -1.0 {
					continue
				}
				v = pyRound(v, 9)
				if !seen[v] {
					seen[v] = true
					literals = append(literals, v)
				}
			}
		}
		sort.Float64s(literals)
		var choices []t2wChoice
		for size := 1; size <= 2; size++ { // a Fresnel term with two scales of its own needs two
			var combos [][]float64
			var gen func(start int, cur []float64)
			gen = func(start int, cur []float64) {
				if len(cur) == size {
					combos = append(combos, append([]float64(nil), cur...))
					return
				}
				for i := start; i < len(literals); i++ {
					gen(i+1, append(cur, literals[i]))
				}
			}
			gen(0, nil)
			for _, chosen := range combos {
				mat, err := c.materialOf(e.dbKey, row, e.uv, e.normal, chosen)
				var generated *shsurvey.Generated
				if err == nil {
					generated, err = mat.m.Generate(false)
				}
				if err != nil {
					if skippable(err) {
						continue
					}
					return fmt.Errorf("%s: second pass: %w", e.key, err)
				}
				if len(generated.Samplers) == 0 || len(mat.droppedDescription()) > 0 {
					continue
				}
				zero := &t2sZero{kind: "cube", defs: chosen}
				cand := &t2sProgram{statements: generated.Statements, outputs: generated.Outputs, zero: zero}
				worst, _, runs, _, err := c.check(cand, pairs, 4, crc32.ChecksumIEEE([]byte(e.key)), nil)
				if err != nil {
					return fmt.Errorf("%s: second pass check: %w", e.key, err)
				}
				gap := math.Inf(1)
				if runs > 0 && worst <= t2sTolerance {
					if gap, err = c.meanGap(cand, pairs, 12, 1); err != nil {
						return fmt.Errorf("%s: second pass gap: %w", e.key, err)
					}
				}
				if gap <= t2wMaxGap {
					choices = append(choices, t2wChoice{gap, chosen, mat, generated, zero})
				}
			}
			if len(choices) > 0 {
				break
			}
		}
		if len(choices) > 0 {
			sort.SliceStable(choices, func(i, j int) bool {
				a, b := choices[i], choices[j]
				if a.gap != b.gap {
					return a.gap < b.gap
				}
				for k := 0; k < len(a.chosen) && k < len(b.chosen); k++ {
					if a.chosen[k] != b.chosen[k] {
						return a.chosen[k] < b.chosen[k]
					}
				}
				return len(a.chosen) < len(b.chosen)
			})
			best := choices[0]
			r.addProgram(e, row, best.mat, best.gen, best.zero)
			fmt.Printf("t2-weapons: second pass %s literal %v gap %.4f\n", e.key, best.chosen, best.gap)
		} else {
			fmt.Printf("t2-weapons: second pass %s no literal\n", e.key)
		}
	}
	return nil
}

// prune keeps the programs and materials some key uses.
func (r *t2wRun) prune() {
	used := map[string]bool{}
	for _, e := range r.res.entries {
		if e.material != "" {
			used[r.res.matProgram[e.material]] = true
		}
	}
	var order []string
	for _, pid := range r.res.programOrder {
		if used[pid] {
			order = append(order, pid)
		} else {
			delete(r.res.programs, pid)
		}
	}
	r.res.programOrder = order
	mats := newOmap()
	for i, mid := range r.res.materials.keys {
		if used[r.res.matProgram[mid]] {
			mats.set(mid, r.res.materials.vals[i])
		} else {
			delete(r.res.matProgram, mid)
		}
	}
	r.res.materials = mats
}

// doc is the document weapon_materials.py writes for one export.
func (r *t2wRun) doc(prims []t2wPrim) *omap {
	programs := newOmap()
	for _, pid := range r.res.programOrder {
		p := r.res.programs[pid]
		outs := newOmap()
		for _, o := range p.outputs {
			if o.Null {
				outs.set(o.Name, nil)
			} else {
				outs.set(o.Name, o.Lanes)
			}
		}
		opts := make([]any, len(p.zeroOptions))
		for i := range p.zeroOptions {
			opts[i] = p.zeroOptions[i].obj()
		}
		dropped := p.dropped
		if dropped == nil {
			dropped = []string{}
		}
		o := om("statements", p.statements, "outputs", outs, "slots", nzi(p.slots), "world", p.world, "registers", nzi(p.registers),
			"ps", p.ps, "vs", p.vs, "dropped", dropped, "zero_options", opts, "zero", p.zero.obj())
		if r.normalOf[pid] {
			o.set("normal", true)
		}
		if p.settled {
			o.set("zero_settled", true)
		}
		if p.hasResult {
			o.set("validated", p.validated)
			if math.IsNaN(p.maxError) || math.IsInf(p.maxError, 0) {
				o.set("max_error", nil)
			} else {
				o.set("max_error", p.maxError)
			}
			o.set("sheen_max_relative", p.sheen)
		}
		programs.set(pid, o)
	}
	keys := newOmap()
	for _, e := range r.res.entries {
		o := om("db_key", e.dbKey, "uv_offsets", nzi(e.uv), "normal_offset", e.normal)
		if e.unsupported != "" {
			o.set("unsupported", e.unsupported)
		} else {
			o.set("material", e.material)
			o.set("ps", e.ps)
			o.set("vs", e.vs)
		}
		if e.validationError != "" {
			o.set("validation_error", e.validationError)
		}
		keys.set(e.key, o)
	}
	rows := make([]any, len(prims))
	for i, p := range prims {
		var db any
		if p.hasKey {
			db = p.dbKey
		}
		rows[i] = om("model", p.model, "subset", p.subset, "shader", p.shader, "db_key", db, "uv_offsets", nzi(p.uv), "normal_offset", p.normal,
			"triangles", p.triangles)
	}
	return om("prelude", shsurvey.GLSLPrelude, "programs", programs, "materials", r.res.materials, "keys", keys, "primitives", rows)
}

// t2wInput is one export: its meshes and the survey of its own shader database (weapon_materials.py runs once per export).
type t2wInput struct {
	name   string
	e      *wExport
	survey *shsurvey.Survey
}

// t2wExport is weapon_materials.main for one export: the document and the validation of its programs.
func t2wExport(in t2wInput, models []t2wModel, trials int) (doc, validation *omap, err error) {
	t0 := time.Now()
	c, err := newT2sCtx(in.survey)
	if err != nil {
		return nil, nil, err
	}
	db, err := levelShaderDB(in.e.st)
	if err != nil {
		return nil, nil, err
	}
	c.attachDB(db)
	c.w = newT2wState(c)
	prims, absent, err := c.weaponPrimitives(in.e, models)
	if err != nil {
		return nil, nil, err
	}
	present := len(models) - len(absent)
	fmt.Printf("t2-weapons %s: %d models with a mesh in this export, %d without\n", in.name, present, len(absent))
	var pairs []t2sPrim
	set := map[string]bool{}
	for _, p := range prims {
		if !p.hasKey {
			fmt.Printf("t2-weapons %s: NO SHADER IN THE DATABASE %s %s %s\n", in.name, p.model, p.subset, p.shader)
		}
		if !t2wGenerated(p) {
			continue
		}
		uv := distinctSorted(p.uv)
		key := t2sEntryKey(p.dbKey, uv, p.normal)
		c.noteGeometry(p.dbKey, uv, p.normal, p.geo)
		if set[key] {
			continue
		}
		set[key] = true
		pairs = append(pairs, t2sPrim{dbKey: p.dbKey, uv: uv, normal: p.normal, uvKey: key})
	}
	sort.Slice(pairs, func(i, j int) bool {
		a, b := pairs[i], pairs[j]
		if a.dbKey != b.dbKey {
			return a.dbKey < b.dbKey
		}
		for k := 0; k < len(a.uv) && k < len(b.uv); k++ {
			if a.uv[k] != b.uv[k] {
				return a.uv[k] < b.uv[k]
			}
		}
		if len(a.uv) != len(b.uv) {
			return len(a.uv) < len(b.uv)
		}
		return a.normal < b.normal
	})
	r := &t2wRun{c: c, res: &t2sResult{programs: map[string]*t2sProgram{}, materials: newOmap(), matProgram: map[string]string{}, byKey: map[string]*t2sEntry{},
		reasons: map[string]int{}}, normalOf: map[string]bool{}}
	if err := r.transpile(pairs); err != nil {
		return nil, nil, err
	}
	fmt.Printf("t2-weapons %s: %d primitives, %d (shader, layout) pairs, %d programs, %d materials, %.0fs\n", in.name, len(prims), len(pairs),
		len(r.res.programs), len(r.res.materials.keys), time.Since(t0).Seconds())
	if _, err := c.validate(r.res, trials); err != nil {
		return nil, nil, err
	}
	if err := r.secondPass(); err != nil {
		return nil, nil, err
	}
	r.prune()
	val, err := c.validate(r.res, trials)
	if err != nil {
		return nil, nil, err
	}
	fmt.Printf("t2-weapons %s: %d programs checked, %d not validated, %.0fs\n", in.name, val.good+val.bad, val.bad, time.Since(t0).Seconds())
	for _, e := range r.res.entries {
		if e.unsupported != "" {
			fmt.Printf("t2-weapons %s: UNSUPPORTED %s %s\n", in.name, e.key, e.unsupported)
		}
	}
	return r.doc(prims), val.doc, nil
}

func distinctSorted(v []int) []int {
	var out []int
	for i, x := range v {
		if i == 0 || x != v[i-1] {
			out = append(out, x)
		}
	}
	return out
}

// ---- merge_materials.py

var t2wDumpFields = map[string]bool{"ps": true, "vs": true}
var t2wValidationFields = map[string]bool{"validated": true, "accepted": true, "max_error": true, "sheen_max_relative": true, "dropped": true,
	"zero_options": true, "zero": true, "zero_settled": true, "mean_gap": true, "validation_error": true, "unsupported": true, "second_pass": true}

func t2wDiffering(a, b *omap, ignored map[string]bool) []string {
	var out []string
	check := func(k string) {
		if ignored[k] {
			return
		}
		av, _ := a.get(k)
		bv, _ := b.get(k)
		if string(pyDump(av, false)) != string(pyDump(bv, false)) {
			out = append(out, k)
		}
	}
	seen := map[string]bool{}
	for _, k := range a.keys {
		seen[k] = true
		check(k)
	}
	for _, k := range b.keys {
		if !seen[k] {
			check(k)
		}
	}
	sort.Strings(out)
	return out
}

func copyOmap(o *omap) *omap {
	c := newOmap()
	for i, k := range o.keys {
		c.set(k, o.vals[i])
	}
	return c
}

// t2wMerge is merge_materials.merge.
func t2wMerge(names []string, docs []*omap) (*omap, error) {
	first, _ := docs[0].get("prelude")
	out := om("prelude", first, "programs", newOmap(), "materials", newOmap(), "keys", newOmap(), "primitives", []any{})
	get := func(o *omap, k string) *omap { v, _ := o.get(k); m, _ := v.(*omap); return m }
	programs, materials, keys := get(out, "programs"), get(out, "materials"), get(out, "keys")
	var rows []any
	type rowSeen struct{ input, db string }
	firstRow := map[string]rowSeen{}
	seenRows := map[string]bool{}
	dbText := func(v any) string { return string(pyDump(v, false)) }
	for n, doc := range docs {
		prelude, _ := doc.get("prelude")
		if string(pyDump(prelude, false)) != string(pyDump(first, false)) {
			return nil, fmt.Errorf("%s: another prelude", names[n])
		}
		dp := get(doc, "programs")
		for i, pid := range dp.keys {
			program := dp.vals[i].(*omap)
			if !programs.has(pid) {
				programs.set(pid, copyOmap(program))
				continue
			}
			kept := get(programs, pid)
			if fields := t2wDiffering(kept, program, map[string]bool{}); len(fields) > 0 {
				var real []string
				for _, f := range fields {
					if !t2wDumpFields[f] && !t2wValidationFields[f] {
						real = append(real, f)
					}
				}
				if len(real) > 0 {
					return nil, fmt.Errorf("program %s: %s differs from an earlier input in %v", pid, names[n], real)
				}
			}
			if v, _ := program.get("validated"); v == true {
				if k, _ := kept.get("validated"); k != true {
					kept.set("validated", true)
				}
			}
		}
		for _, sec := range []struct {
			name    string
			into    *omap
			ignored map[string]bool
		}{{"materials", materials, map[string]bool{}}, {"keys", keys, t2wDumpFields}} {
			src := get(doc, sec.name)
			for i, key := range src.keys {
				entry := src.vals[i].(*omap)
				if !sec.into.has(key) {
					sec.into.set(key, entry)
				} else if d := t2wDiffering(get(sec.into, key), entry, sec.ignored); len(d) > 0 {
					return nil, fmt.Errorf("%s %s: %s differs from an earlier input in %v", sec.name, key, names[n], d)
				}
			}
		}
		own := map[string]string{}
		var ownOrder []string
		pv, _ := doc.get("primitives")
		for _, rv := range pv.([]any) {
			row := rv.(*omap)
			mesh, _ := row.get("mesh")
			if mesh == nil || mesh == "" {
				mesh, _ = row.get("model")
			}
			subset, _ := row.get("subset")
			shader, _ := row.get("shader")
			db, _ := row.get("db_key")
			key := dbText([]any{mesh, subset, shader})
			if _, ok := own[key]; !ok {
				own[key] = dbText(db)
				ownOrder = append(ownOrder, key)
			}
			if prev, ok := firstRow[key]; ok && prev.input != names[n] && prev.db != dbText(db) {
				return nil, fmt.Errorf("primitive %s: db key %s in %s, %s in %s", key, dbText(db), names[n], prev.db, prev.input)
			}
			text := dbText(row)
			if !seenRows[text] {
				seenRows[text] = true
				rows = append(rows, row)
			}
		}
		for _, key := range ownOrder {
			if _, ok := firstRow[key]; !ok {
				firstRow[key] = rowSeen{names[n], own[key]}
			}
		}
	}
	if rows == nil {
		rows = []any{}
	}
	out.set("primitives", rows)
	return out, nil
}

// ---- entry points

// t2WeaponsOut is what t2WeaponsBuild returns: common/weaponmat.json and its validation file as bytes.
type t2WeaponsOut struct {
	MatJSON, ValidationJSON          []byte
	Programs, Materials, Keys, Prims int
	Validated, NotValidated          int
}

// t2WeaponsBuild is the in-process entry point: one input per export (arica, oasis: each with the shader database of its level),
// the models of weapons.json; the documents are merged as merge_materials.py does.
func t2WeaponsBuild(inputs []t2wInput, models []t2wModel, trials int) (*t2WeaponsOut, error) {
	saved := shsurvey.OcclusionName
	shsurvey.OcclusionName = t2sOcclusion
	defer func() { shsurvey.OcclusionName = saved }()
	var names []string
	var docs []*omap
	validation := newOmap()
	out := &t2WeaponsOut{}
	for _, in := range inputs {
		doc, val, err := t2wExport(in, models, trials)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", in.name, err)
		}
		names = append(names, in.name)
		docs = append(docs, doc)
		validation.set(in.name, val)
	}
	merged, err := t2wMerge(names, docs)
	if err != nil {
		return nil, err
	}
	get := func(k string) *omap { v, _ := merged.get(k); m, _ := v.(*omap); return m }
	out.Programs, out.Materials, out.Keys = len(get("programs").keys), len(get("materials").keys), len(get("keys").keys)
	pv, _ := merged.get("primitives")
	out.Prims = len(pv.([]any))
	progs := get("programs")
	for i := range progs.keys {
		if v, _ := progs.vals[i].(*omap).get("validated"); v == true {
			out.Validated++
		} else {
			out.NotValidated++
		}
	}
	out.MatJSON = t2Escape(pyDump(merged, false))
	out.ValidationJSON = t2Escape(pyDump(validation, true))
	return out, nil
}

func runT2Weapons(args []string) error {
	fs := flag.NewFlagSet("t2-weapons", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	out := fs.String("out", "", "weaponmat.json to write (the merge of the exports)")
	validation := fs.String("validation", "", "weaponmat_validation.json to write (optional)")
	weapons := fs.String("weapons", "", "weapons.json whose `models` are read (required: common/weapons.json written by bc2export world --only weapons)")
	maps := fs.String("maps", "arica,oasis", "exports, comma separated (each with the shader database of its level)")
	trials := fs.Int("trials", 12, "validation trials per permutation")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	t0 := time.Now()
	if *weapons == "" {
		return fmt.Errorf("t2-weapons: --weapons <weapons.json> is required (common/weapons.json written by bc2export world --only weapons)")
	}
	wb, err := os.ReadFile(*weapons)
	if err != nil {
		return err
	}
	models, err := t2WeaponModels(wb)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp("", "bc2t2wpn")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	var inputs []t2wInput
	for _, name := range strings.Split(*maps, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		m, err := loadMap(*game, name)
		if err != nil {
			return err
		}
		dir := filepath.Join(tmp, "export-"+mapFolder(name))
		st, err := openStore(*game, dir, m)
		if err != nil {
			return err
		}
		e := &wExport{name: name, st: st, dir: dir, stems: map[string]string{}, lods: map[string]map[int]string{}}
		for _, en := range st.ofType("MeshData") {
			mt := lodFile.FindStringSubmatch(en.Name)
			if mt == nil {
				continue
			}
			key := strings.ToLower(mt[1])
			if e.lods[key] == nil {
				e.lods[key] = map[int]string{}
				e.stems[key] = mt[1]
			}
			n, _ := strconv.Atoi(mt[2])
			e.lods[key][n] = en.Name
		}
		dumpDir := filepath.Join(tmp, "dump-"+mapFolder(name))
		if err := runShaderDump([]string{"--game", *game, "--map", name, "--out", dumpDir, "--material", "/"}); err != nil {
			return err
		}
		inputs = append(inputs, t2wInput{name, e, shsurvey.NewSurvey(shsurvey.NewDump(os.DirFS(dumpDir)))})
	}
	fmt.Printf("t2-weapons: inputs ready %.1fs\n", time.Since(t0).Seconds())
	res, err := t2WeaponsBuild(inputs, models, *trials)
	if err != nil {
		return err
	}
	fmt.Printf("t2-weapons: merged %d programs (%d validated, %d not), %d materials, %d keys, %d primitives, %.1fs\n", res.Programs, res.Validated,
		res.NotValidated, res.Materials, res.Keys, res.Prims, time.Since(t0).Seconds())
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil && filepath.Dir(*out) != "." {
		return err
	}
	if err := os.WriteFile(*out, res.MatJSON, 0o644); err != nil {
		return err
	}
	if *validation != "" {
		if err := os.WriteFile(*validation, res.ValidationJSON, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("t2-weapons: %s written, %.1fs\n", *out, time.Since(t0).Seconds())
	return nil
}

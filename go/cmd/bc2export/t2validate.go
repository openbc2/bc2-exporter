package main

// validate_materials.py (without --controls): every material of the table is run against an independent interpreter of the same
// disassembly (shsurvey.Prog), over every colour permutation of the game's material and random inputs; a program whose stored
// statements reproduce the interpreter within 1e-9 on all keys gets `validated`.

import (
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/pyrand"
	"bc2export/internal/shsurvey"
)

const t2Tolerance = 1e-9

var (
	t2DeclRe     = regexp.MustCompile(`\[(\d+)\] stream=(\d+) offset=(\d+) type=(\w+)\(\d+\) method=\w+\(\d+\) usage=(\w+)\(\d+\) usageIndex=(\d+)`)
	t2PositionRe = regexp.MustCompile(`dcl_position (o\d+)`)
)

type t2Decl struct {
	offset int
	typ    string
	index  int
	usage  string
}

type t2Pair struct {
	ps, vs   *shsurvey.Prog
	decl     []t2Decl
	position string
	system   map[int]bool
}

func t2NewPair(dump *shsurvey.Dump, psFile, vsFile string) (*t2Pair, error) {
	pt, err := dump.ReadShader(psFile)
	if err != nil {
		return nil, err
	}
	vt, err := dump.ReadShader(vsFile)
	if err != nil {
		return nil, err
	}
	p := &t2Pair{system: map[int]bool{}}
	if p.ps, err = shsurvey.NewProg(pt); err != nil {
		return nil, err
	}
	if p.vs, err = shsurvey.NewProg(vt); err != nil {
		return nil, err
	}
	head := vt
	if i := strings.Index(vt, "CTAB"); i >= 0 {
		head = vt[:i]
	}
	for _, m := range t2DeclRe.FindAllStringSubmatch(head, -1) {
		off, _ := strconv.Atoi(m[3])
		idx, _ := strconv.Atoi(m[6])
		p.decl = append(p.decl, t2Decl{off, m[4], idx, m[5]})
	}
	if m := t2PositionRe.FindStringSubmatch(vt); m != nil {
		p.position = m[1]
	}
	for _, e := range p.ps.Ctab {
		if e.Set == "sampler" && strings.HasPrefix(e.Name, "outdoorLight") {
			p.system[e.Reg] = true
		}
	}
	return p, nil
}

type t2Bias map[[2]int]float64

func t2Smooth(bias t2Bias, register int, u, v float64) [4]float64 {
	var out [4]float64
	for c := 0; c < 4; c++ {
		b, ok := bias[[2]int{register, c}]
		if !ok {
			b = 0.5
		}
		fr, fc := float64(register), float64(c)
		a := float64(float64(0.9+float64(0.37*fr))+float64(0.21*fc)) * u
		bb := float64(float64(1.3+float64(0.11*fr))-float64(0.17*fc)) * v
		arg := float64(float64(float64(a+bb)+float64(0.6*fr)) + float64(1.3*fc))
		out[c] = shsurvey.PyMin(1.0, shsurvey.PyMax(0.0, b+float64(0.3*shsurvey.PySin(arg))))
	}
	return out
}

// t2Constants is validate_materials.constants.
func t2Constants(prog *shsurvey.Prog, rng *pyrand.Random, neutral bool) map[string][4]float64 {
	values := map[string][4]float64{}
	for _, e := range prog.Ctab {
		if e.Set != "float4" {
			continue
		}
		for k := 0; k < e.Count; k++ {
			var v [4]float64
			for i := range v {
				v[i] = rng.Uniform(0.2, 1.5)
			}
			values[fmt.Sprintf("c%d", e.Reg+k)] = v
		}
		if !neutral {
			continue
		}
		key := fmt.Sprintf("c%d", e.Reg)
		switch {
		case e.Name == "outdoorLightTopColor" || e.Name == "outdoorLightBottomColor":
			values[key] = [4]float64{1, 1, 1, 1}
		case e.Name == "outdoorLightKeyColor" || strings.HasPrefix(e.Name, "pointLightColor"):
			values[key] = [4]float64{}
		case e.Name == "outdoorLightKeySpecularColorAndHemisphereVisibility":
			values[key] = [4]float64{0, 0, 0, 1}
		case e.Name == "outdoorLightDir" || e.Name == "outdoorLightHemisphereDir":
			var v [3]float64
			for i := range v {
				v[i] = rng.Uniform(-1, 1)
			}
			length := math.Sqrt(shsurvey.PySum(float64(v[0]*v[0]), float64(v[1]*v[1]), float64(v[2]*v[2])))
			values[key] = [4]float64{shsurvey.PyDiv(v[0], length), shsurvey.PyDiv(v[1], length), shsurvey.PyDiv(v[2], length), 0}
		case e.Name == "cameraPos":
			values[key] = [4]float64{100 + rng.Uniform(0, 20), 100 + rng.Uniform(0, 20), 100 + rng.Uniform(0, 20), 0}
		}
	}
	return values
}

type t2Slots struct {
	uv    map[int][2]float64
	wn    *[3]float64
	time  *float64
	fade  *float64
	bias  t2Bias
	world [3]float64
}

// trial is Pair.trial.
func (p *t2Pair) trial(rng, light *pyrand.Random) (expected [4]float64, slots *t2Slots, err error) {
	slots = &t2Slots{uv: map[int][2]float64{}, bias: t2Bias{}}
	for r := 0; r < 16; r++ {
		for c := 0; c < 4; c++ {
			slots.bias[[2]int{r, c}] = rng.Random()
		}
	}
	attribute := map[int][4]float64{}
	for _, el := range p.decl {
		var vec [4]float64
		for i := range vec {
			vec[i] = rng.Uniform(-1.5, 2.5)
		}
		if strings.HasPrefix(el.typ, "UBYTE") {
			for i := range vec {
				vec[i] = float64(rng.Randint(0, 3))
			}
		}
		if el.offset == 0 {
			for i := 0; i < 3; i++ {
				vec[i] = rng.Uniform(-5, 5)
			}
			vec[3] = 1.0
		}
		attribute[el.index] = vec
		slots.uv[el.offset] = [2]float64{vec[0], vec[1]}
		if el.typ == "FLOAT16_4" {
			slots.uv[el.offset+4] = [2]float64{vec[2], vec[3]}
		}
	}
	posIdx := -1
	for _, el := range p.decl {
		if el.offset == 0 {
			posIdx = el.index
			break
		}
	}
	if posIdx < 0 {
		return expected, nil, errors.New("StopIteration")
	}
	position := attribute[posIdx]
	inputs := map[string][4]float64{}
	for _, d := range p.vs.Dcl {
		if strings.HasPrefix(d.Reg, "v") {
			var dflt [4]float64
			for i := range dflt {
				dflt[i] = float64(rng.Randint(0, 3))
			}
			if a, ok := attribute[d.Idx]; ok {
				inputs[d.Reg] = a
			} else {
				inputs[d.Reg] = dflt
			}
		}
	}
	for k, v := range t2Constants(p.vs, rng, true) {
		inputs[k] = v
	}
	outputs, err := p.vs.Run(inputs, nil)
	if err != nil {
		return expected, nil, err
	}
	var worldRows [][4]float64
	for _, e := range p.vs.Ctab {
		if e.Name == "worldMatrix" {
			worldRows = nil
			for k := 0; k < e.Count; k++ {
				worldRows = append(worldRows, inputs[fmt.Sprintf("c%d", e.Reg+k)])
			}
		}
	}
	if len(worldRows) > 0 {
		for i, row := range worldRows {
			if i >= 3 {
				break
			}
			slots.world[i] = shsurvey.PySum(float64(row[0]*position[0]), float64(row[1]*position[1]), float64(row[2]*position[2])) + row[3]
		}
		if len(worldRows) < 3 {
			// tuple() has one entry per row; a shorter matrix cannot happen for the generated programs
			return expected, nil, errors.New("worldMatrix has fewer than 3 rows")
		}
	}
	var normal *t2Decl
	for i := range p.decl {
		if p.decl[i].offset == 16 {
			normal = &p.decl[i]
			break
		}
	}
	if normal != nil && len(worldRows) > 0 {
		n := attribute[normal.index]
		var turned [3]float64
		for i := 0; i < 3; i++ {
			row := worldRows[i]
			turned[i] = shsurvey.PySum(float64(row[0]*n[0]), float64(row[1]*n[1]), float64(row[2]*n[2]))
		}
		length := math.Sqrt(shsurvey.PySum(float64(turned[0]*turned[0]), float64(turned[1]*turned[1]), float64(turned[2]*turned[2])))
		if length == 0 {
			length = 1.0
		}
		slots.wn = &[3]float64{shsurvey.PyDiv(turned[0], length), shsurvey.PyDiv(turned[1], length), shsurvey.PyDiv(turned[2], length)}
	}
	pixel := map[string][4]float64{}
	for _, d := range p.ps.Dcl {
		var val [4]float64
		for _, o := range p.vs.Dcl {
			if strings.HasPrefix(o.Reg, "o") && o.Idx == d.Idx {
				v, ok := outputs[o.Reg]
				if !ok {
					return expected, nil, fmt.Errorf("KeyError: %q", o.Reg)
				}
				val = v
				break
			}
		}
		pixel[d.Reg] = val
	}
	crng := rng
	if light != nil {
		crng = light
	}
	for k, v := range t2Constants(p.ps, crng, light == nil) {
		pixel[k] = v
	}
	if e, ok := p.ps.CtabByName("time"); ok {
		var v [4]float64
		for i := range v {
			v[i] = rng.Uniform(0.0, 1000.0)
		}
		pixel[fmt.Sprintf("c%d", e.Reg)] = v
		t := v[0]
		slots.time = &t
	}
	if e, ok := p.vs.CtabByName("transparentStartAndEndAndClamp"); ok && p.position != "" {
		c := inputs[fmt.Sprintf("c%d", e.Reg)]
		start, end, clampTo := c[0], c[1], c[2]
		w := outputs[p.position]
		if _, ok := outputs[p.position]; !ok {
			return expected, nil, fmt.Errorf("KeyError: %q", p.position)
		}
		if end-start == 0 {
			return expected, nil, fmt.Errorf("%w: float division by zero", shsurvey.ErrZeroDivision)
		}
		f := shsurvey.PyMin(shsurvey.PyMax(float64((w[3]-start)*(1.0/(end-start))), 0.0), clampTo)
		slots.fade = &f
	}
	tex := func(sampler string, coordinate [4]float64, kind string) [4]float64 {
		register, _ := strconv.Atoi(sampler[1:])
		if p.system[register] {
			if light != nil {
				var v [4]float64
				for i := range v {
					v[i] = light.Uniform(0.0, 1.0)
				}
				return v
			}
			if register == 0 {
				return [4]float64{1, 1, 1, 1}
			}
			return [4]float64{0.3, 0.3, 0.3, 0.3}
		}
		return t2Smooth(slots.bias, register, coordinate[0], coordinate[1])
	}
	regs, err := p.ps.Run(pixel, tex)
	if err != nil {
		return expected, nil, err
	}
	o, ok := regs["oC0"]
	if !ok {
		return expected, nil, errors.New("KeyError: 'oC0'")
	}
	return o, slots, nil
}

// t2Stored is validate_materials.stored_value for the stored program (no mutation).
func t2Stored(prog *t2Program, slots *t2Slots) ([]float64, error) {
	env := shsurvey.PythonHelpers(func(register int, u, v float64) [4]float64 { return t2Smooth(slots.bias, register, u, v) })
	for r := 0; r < 16; r++ {
		env[fmt.Sprintf("uT%d", r)] = r
	}
	for off, v := range slots.uv {
		env[fmt.Sprintf("s%d", off)] = &shsurvey.Vec{X: v[0], Y: v[1]}
	}
	if slots.wn != nil {
		env["wn"] = &shsurvey.Vec{X: slots.wn[0], Y: slots.wn[1], Z: slots.wn[2]}
	}
	if slots.time != nil {
		env["uTime"] = *slots.time
	}
	if slots.fade != nil {
		env["fade"] = *slots.fade
	}
	env["wp"] = &shsurvey.Vec{X: slots.world[0], Y: slots.world[1], Z: slots.world[2]}
	if err := shsurvey.Execute(prog.statements, env); err != nil {
		return nil, err
	}
	out := func(name string) (shsurvey.Output, bool) {
		for _, o := range prog.outputs {
			if o.Name == name {
				return o, true
			}
		}
		return shsurvey.Output{}, false
	}
	lanes := func(name string) ([]float64, error) {
		o, ok := out(name)
		if !ok || o.Null {
			return []float64{1, 1, 1}, nil
		}
		res := make([]float64, len(o.Lanes))
		for i, text := range o.Lanes {
			f, err := shsurvey.EvalFloat(text, env)
			if err != nil {
				return nil, err
			}
			res[i] = f
		}
		return res, nil
	}
	ao, err := lanes("ao")
	if err != nil {
		return nil, err
	}
	albedo, err := lanes("albedo")
	if err != nil {
		return nil, err
	}
	sky, err := lanes("sky")
	if err != nil {
		return nil, err
	}
	n := len(ao)
	if len(albedo) < n {
		n = len(albedo)
	}
	if len(sky) < n {
		n = len(sky)
	}
	colour := make([]float64, n)
	for i := range colour {
		colour[i] = float64(ao[i]*albedo[i]) * sky[i]
	}
	if prog.cutout != "" {
		f, err := shsurvey.EvalFloat(prog.cutout, env)
		if err != nil {
			return nil, err
		}
		return append(colour, f), nil
	}
	alphaOut, hasAlpha := out("alpha")
	if !hasAlpha {
		return colour, nil
	}
	alpha, err := shsurvey.EvalFloat(alphaOut.Lanes[0], env)
	if err != nil {
		return nil, err
	}
	emissive := []float64{0, 0, 0}
	if o, ok := out("emissive"); ok && !o.Null && len(o.Lanes) > 0 {
		if emissive, err = lanes("emissive"); err != nil {
			return nil, err
		}
	}
	res := make([]float64, 0, 4)
	for i := range colour {
		e := 0.0
		if i < len(emissive) {
			e = emissive[i]
		}
		res = append(res, alpha*(colour[i]+e))
	}
	return append(res, alpha), nil
}

func t2Invalid(err error) bool {
	return errors.Is(err, shsurvey.ErrZeroDivision) || errors.Is(err, shsurvey.ErrOverflow) || errors.Is(err, shsurvey.ErrValue)
}

// t2CheckProgram is check_program: (max abs error, trials run, invalid trials).
func t2CheckProgram(prog *t2Program, pairs []*t2Pair, trials int, seed uint32, light bool) (worst float64, runs, invalid int, err error) {
	rng := pyrand.New(int64(seed))
	var lrng *pyrand.Random
	if light {
		lrng = pyrand.New(int64(seed) + 1)
	}
	hasAlpha := false
	for _, o := range prog.outputs {
		if o.Name == "alpha" {
			hasAlpha = true
		}
	}
	for _, pair := range pairs {
		for t := 0; t < trials; t++ {
			exp, slots, terr := pair.trial(rng, lrng)
			if terr != nil {
				return 0, 0, 0, terr
			}
			n := 3
			if hasAlpha || prog.cutout != "" {
				n = 4
			}
			finite := true
			for _, x := range exp[:n] {
				if math.IsNaN(x) || math.IsInf(x, 0) {
					finite = false
				}
			}
			if !finite {
				invalid++
				continue
			}
			got, gerr := t2Stored(prog, slots)
			if gerr != nil {
				if t2Invalid(gerr) {
					invalid++
					continue
				}
				return 0, 0, 0, gerr
			}
			m := math.Abs(exp[0] - got[0])
			for i := 1; i < n && i < len(got); i++ {
				m = shsurvey.PyMax(m, math.Abs(exp[i]-got[i]))
			}
			worst = shsurvey.PyMax(worst, m)
			runs++
		}
	}
	return worst, runs, invalid, nil
}

type t2Row struct {
	key, shader  string
	permutations int
	runs         int
	invalid      int
	maxError     float64
}

// t2Validate runs validate_materials.main over every key of the table, sets validated / max_error on the program objects and writes
// the summary file when path is not empty.
func t2Validate(survey *shsurvey.Survey, res *t2Result, trials int, path string) error {
	dump := survey.Dump
	index, err := dump.Index()
	if err != nil {
		return err
	}
	pairCache := map[[2]string]*t2Pair{}
	perProgram := map[string][]t2Row{}
	var programOrder []string
	var failures [][2]string
	for _, key := range res.keyOrder {
		mid, ok := res.keyMat[key]
		if !ok {
			continue
		}
		pid := res.matProg[mid]
		prog := res.programs[pid]
		blended := false
		for _, o := range prog.outputs {
			if o.Name == "alpha" {
				blended = true
			}
		}
		rows, err := dump.ParseMaterial(index[shsurvey.Casefold(key)].File)
		if err != nil {
			return err
		}
		pairSet := map[[2]string]bool{}
		for _, r := range rows {
			if r.Variant != "Standard" || r.PS == "" || r.VS == "" {
				continue
			}
			dep, err := dump.DepthOnly(r.PS)
			if err != nil {
				return err
			}
			if dep || (blended && shsurvey.ZPass(r)) {
				continue
			}
			pairSet[[2]string{r.PS, r.VS}] = true
		}
		coloured := map[[2]string]bool{}
		for pr := range pairSet {
			cl, err := dump.ColourLess(pr[0])
			if err != nil {
				return err
			}
			if !cl {
				coloured[pr] = true
			}
		}
		use := coloured
		if len(use) == 0 {
			use = pairSet
		}
		names := make([][2]string, 0, len(use))
		for pr := range use {
			names = append(names, pr)
		}
		sort.Slice(names, func(i, j int) bool {
			if names[i][0] != names[j][0] {
				return names[i][0] < names[j][0]
			}
			return names[i][1] < names[j][1]
		})
		pairs := make([]*t2Pair, 0, len(names))
		for _, nm := range names {
			p, ok := pairCache[nm]
			if !ok {
				if p, err = t2NewPair(dump, nm[0], nm[1]); err != nil {
					return err
				}
				pairCache[nm] = p
			}
			pairs = append(pairs, p)
		}
		seed := crc32.ChecksumIEEE([]byte(pid))
		worst, runs, invalid, cerr := t2CheckProgram(prog, pairs, trials, seed, false)
		if cerr == nil && prog.unlit {
			lw, lr, li, lerr := t2CheckProgram(prog, pairs, trials, seed, true)
			if lerr != nil {
				cerr = lerr
			} else {
				worst, runs, invalid = shsurvey.PyMax(worst, lw), runs+lr, invalid+li
			}
		}
		if cerr != nil {
			worst, runs, invalid = math.Inf(1), 0, 0
			failures = append(failures, [2]string{key, cerr.Error()})
		}
		if _, ok := perProgram[pid]; !ok {
			programOrder = append(programOrder, pid)
		}
		perProgram[pid] = append(perProgram[pid], t2Row{key, res.shaderOf[key], len(pairs), runs, invalid, worst})
	}
	summary := newOmap()
	good, bad := 0, 0
	for _, pid := range programOrder {
		rows := perProgram[pid]
		worst := rows[0].maxError
		runs := 0
		shaders := map[string]bool{}
		for _, r := range rows {
			worst = shsurvey.PyMax(worst, r.maxError)
			runs += r.runs
			shaders[r.shader] = true
		}
		ok := worst <= t2Tolerance && runs > 0
		obj := res.programs[pid].obj
		obj.set("validated", ok)
		var me any
		if !math.IsInf(worst, 0) && !math.IsNaN(worst) {
			me = worst
		}
		obj.set("max_error", me)
		var sl []string
		for s := range shaders {
			sl = append(sl, s)
		}
		sort.Strings(sl)
		summary.set(pid, om("ok", ok, "max_error", me, "runs", runs, "keys", len(rows), "shaders", sl))
		if ok {
			good++
		} else {
			bad++
		}
	}
	fmt.Printf("t2-objects: %d programs checked, %d within %g, %d not, %d failures\n", good+bad, good, t2Tolerance, bad, len(failures))
	if path != "" {
		fl := []any{}
		for _, f := range failures {
			fl = append(fl, []string{f[0], f[1]})
		}
		doc := om("tolerance", t2Tolerance, "trials", trials, "programs", summary, "failures", fl)
		os.MkdirAll(filepath.Dir(path), 0o755)
		return os.WriteFile(path, t2Escape(pyDump(doc, true)), 0o644)
	}
	return nil
}

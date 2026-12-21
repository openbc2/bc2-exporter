package main

// t2-soldiers, validation: soldier_materials.validate (without --controls). A copy of the validate_materials Pair.trial / stored_value
// of t2validate.go with the stand-in texture replaceable, because soldier_materials patches vm.smooth to force chosen texture channels
// to 0 while a `zero` is active; the emulated pixel shader can run with `def` constants of its own set to 0 as well.

import (
	"errors"
	"fmt"
	"hash/crc32"
	"math"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/pyrand"
	"bc2export/internal/shsurvey"
)

const t2sLive = 1e-3

type t2sPair struct {
	*t2Pair
	names [2]string
}

// pairsOf is pairs_of: the SoldierPair of every permutation of the entry's material that reads its layout (cached).
func (c *t2sCtx) pairsOf(e *t2sEntry) ([]*t2sPair, error) {
	perms, err := c.permutations(e.dbKey, e.uv, e.normal)
	if err != nil {
		return nil, err
	}
	var pairs []*t2sPair
	for _, names := range perms {
		ck := fmt.Sprintf("%s|%s|%v|%d", names[0], names[1], e.uv, e.normal)
		p, ok := c.pairs[ck]
		if !ok {
			base, err := t2NewPair(c.dump, names[0], names[1])
			if err != nil {
				return nil, err
			}
			if c.db != nil {
				// every permutation shares the chosen row's declaration (permutationsByDecl)
				chosen, err := c.chooseRow(e.dbKey, e.uv, e.normal)
				if err != nil {
					return nil, err
				}
				base.decl = chosen.decl
				if c.w != nil {
					if err := c.w.initPair(base, names[0]); err != nil {
						return nil, err
					}
				}
				p = &t2sPair{t2Pair: base, names: names}
				c.pairs[ck] = p
				pairs = append(pairs, p)
				continue
			}
			target, err := c.reads(names[1], e.uv, e.normal)
			if err != nil {
				return nil, err
			}
			blocks, err := c.declBlocks(names[1])
			if err != nil {
				return nil, err
			}
			found := false
			for _, b := range blocks {
				uv, err := c.uvOf(b, e.uv, e.normal, names[1])
				if err != nil {
					return nil, err
				}
				if uv != nil && equalInts(uv, target) {
					base.decl = b
					found = true
					break
				}
			}
			if !found {
				return nil, errors.New("StopIteration")
			}
			if c.w != nil {
				if err := c.w.initPair(base, names[0]); err != nil {
					return nil, err
				}
			}
			p = &t2sPair{t2Pair: base, names: names}
			c.pairs[ck] = p
		}
		pairs = append(pairs, p)
	}
	return pairs, nil
}

// smooth is the patched vm.smooth.
func (c *t2sCtx) smooth(bias t2Bias, register int, u, v float64) [4]float64 {
	if c.w != nil && c.w.cube[register] {
		return [4]float64{c.w.level, c.w.level, c.w.level, c.w.level}
	}
	values := t2Smooth(bias, register, u, v)
	for z := range c.zeroCh {
		if z[0] == register {
			for ch := 0; ch < 4; ch++ {
				if z[1] < 0 || z[1] == ch {
					values[ch] = 0.0
				}
			}
		}
	}
	return values
}

func zeroItems(z *t2sZero) []t2sZero {
	if z == nil {
		return nil
	}
	if z.kind == "set" {
		return z.items
	}
	return []t2sZero{*z}
}

// zeroing is the context manager: returns the restore function.
func (c *t2sCtx) zeroing(pair *t2sPair, zero *t2sZero) func() {
	if c.w != nil && zero != nil && zero.kind == "cube" { // weapon_materials.zeroing: the cube map at 0 and the chosen `def` literals
		c.w.level = 0.0
		inner := c.zeroing(pair, &t2sZero{kind: "set", items: defItems(zero.defs)})
		return func() { inner(); c.w.level = 0.3 }
	}
	saved := map[string][]float64{}
	for _, item := range zeroItems(zero) {
		if item.kind == "def" {
			regs := make([]string, 0, len(pair.ps.Defs))
			for reg := range pair.ps.Defs {
				regs = append(regs, reg)
			}
			sort.Strings(regs)
			for _, reg := range regs {
				values := pair.ps.Defs[reg]
				for i, v := range values {
					if math.Abs(v-item.value) < 1e-6*shsurvey.PyMax(1.0, math.Abs(item.value)) {
						if _, ok := saved[reg]; !ok {
							saved[reg] = append([]float64(nil), pair.ps.Defs[reg]...)
						}
						pair.ps.Defs[reg][i] = 0.0
					}
				}
			}
		} else if item.kind == "tex" {
			c.zeroCh[[2]int{item.register, item.channel}] = true
		} else {
			c.zeroCh[[2]int{item.register, -1}] = true
		}
	}
	return func() {
		c.zeroCh = map[[2]int]bool{}
		for reg, values := range saved {
			pair.ps.Defs[reg] = values
		}
	}
}

// trial is Pair.trial with the patched stand-in texture (see t2Pair.trial).
func (c *t2sCtx) trial(p *t2Pair, rng *pyrand.Random) (expected [4]float64, slots *t2Slots, err error) {
	slots = &t2Slots{uv: map[int][2]float64{}, bias: t2Bias{}}
	if c.w != nil {
		c.w.cube = c.w.cubeOf[p]
	}
	for r := 0; r < 16; r++ {
		for ch := 0; ch < 4; ch++ {
			slots.bias[[2]int{r, ch}] = rng.Random()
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
	for k, v := range c.constants(p.vs, rng) {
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
		if len(worldRows) < 3 {
			return expected, nil, errors.New("worldMatrix has fewer than 3 rows")
		}
		for i := 0; i < 3; i++ {
			row := worldRows[i]
			slots.world[i] = shsurvey.PySum(float64(row[0]*position[0]), float64(row[1]*position[1]), float64(row[2]*position[2])) + row[3]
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
	for k, v := range c.constants(p.ps, rng) {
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
		cc := inputs[fmt.Sprintf("c%d", e.Reg)]
		start, end, clampTo := cc[0], cc[1], cc[2]
		w, ok := outputs[p.position]
		if !ok {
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
			if register == 0 {
				return [4]float64{1, 1, 1, 1}
			}
			return [4]float64{0.3, 0.3, 0.3, 0.3}
		}
		return c.smooth(slots.bias, register, coordinate[0], coordinate[1])
	}
	regs, err := p.ps.Run(pixel, tex)
	if err != nil {
		return expected, nil, err
	}
	o, ok := regs["oC0"]
	if !ok {
		return expected, nil, errors.New("KeyError: 'oC0'")
	}
	if c.w != nil { // weapon_materials.trial: `wn` is the interpolant the pixel shader reads as texcoord2
		for _, d := range p.ps.Dcl {
			if strings.HasPrefix(d.Reg, "v") && d.Idx == 2 {
				v := pixel[d.Reg]
				slots.wn = &[3]float64{v[0], v[1], v[2]}
				break
			}
		}
	}
	return o, slots, nil
}

// stored is vm.stored_value for the stored program.
func (c *t2sCtx) stored(prog *t2sProgram, slots *t2Slots) ([]float64, error) {
	env := shsurvey.PythonHelpers(func(register int, u, v float64) [4]float64 { return c.smooth(slots.bias, register, u, v) })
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

func finite4(x [4]float64) bool {
	for _, v := range x {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

var errNotFinite = fmt.Errorf("%w: not finite", shsurvey.ErrValue)

// check is soldier_materials.check: (max abs error with W zeroed, max relative gap with the real shader, runs, invalid).
func (c *t2sCtx) check(prog *t2sProgram, pairs []*t2sPair, trials int, seed uint32, magnitude *[3]float64) (worst, gap float64, runs, invalid int, err error) {
	rng := pyrand.New(int64(seed))
	for _, pair := range pairs {
		for t := 0; t < trials; t++ {
			state := rng.GetState()
			var expected, real [4]float64
			var got, plain []float64
			terr := func() error {
				restore := c.zeroing(pair, prog.zero)
				var slots *t2Slots
				var e error
				func() {
					defer restore()
					expected, slots, e = c.trial(pair.t2Pair, rng)
					if e != nil {
						return
					}
					if finite4(expected) {
						got, e = c.stored(prog, slots)
					} else {
						got = nil
					}
				}()
				if e != nil {
					return e
				}
				if got == nil {
					return errNotFinite
				}
				rng.SetState(state)
				real, slots, e = c.trial(pair.t2Pair, rng)
				if e != nil {
					return e
				}
				plain, e = c.stored(prog, slots)
				return e
			}()
			if terr != nil {
				if t2Invalid(terr) {
					invalid++
					continue
				}
				return 0, 0, 0, 0, terr
			}
			n := len(got)
			if n > 4 {
				n = 4
			}
			m := math.Abs(expected[0] - got[0])
			for i := 1; i < n; i++ {
				m = shsurvey.PyMax(m, math.Abs(expected[i]-got[i]))
			}
			worst = shsurvey.PyMax(worst, m)
			runs++
			if magnitude != nil {
				for i := 0; i < 3 && i < len(got); i++ {
					magnitude[i] = shsurvey.PyMax(magnitude[i], math.Abs(got[i]))
				}
			}
			np := len(plain)
			if np > 4 {
				np = 4
			}
			gm := math.Abs(real[0]-plain[0]) / shsurvey.PyMax(math.Abs(plain[0]), t2sGapFloor)
			for i := 1; i < np; i++ {
				gm = shsurvey.PyMax(gm, math.Abs(real[i]-plain[i])/shsurvey.PyMax(math.Abs(plain[i]), t2sGapFloor))
			}
			gap = shsurvey.PyMax(gap, gm)
		}
	}
	return worst, gap, runs, invalid, nil
}

// settleZero is settle_zero.
func (c *t2sCtx) settleZero(prog *t2sProgram, pairs []*t2sPair, seed uint32) error {
	options := append([]t2sZero(nil), prog.zeroOptions...)
	read := map[int]bool{}
	for _, r := range prog.registers {
		read[r] = true
	}
	sort.SliceStable(options, func(i, j int) bool {
		a := options[i].kind == "tex" && read[options[i].register]
		b := options[j].kind == "tex" && read[options[j].register]
		return !a && b
	})
	cands := []*t2sZero{nil}
	for i := range options {
		cands = append(cands, &options[i])
	}
	first := pairs
	if len(first) > 2 {
		first = first[:2]
	}
	for _, cand := range cands {
		prog.zero = cand
		worst, _, runs, _, err := c.check(prog, first, 4, seed, nil)
		if err != nil {
			return err
		}
		if runs > 0 && worst <= t2sTolerance {
			return nil
		}
	}
	if len(options) > 0 {
		prog.zero = &options[0]
	} else {
		prog.zero = nil
	}
	return nil
}

type t2sRowOut struct {
	key          string
	permutations int
	runs         int
	invalid      int
	maxError     float64
	gap          float64
}

func zeroEqual(a, b t2sZero) bool {
	return a.kind == b.kind && a.value == b.value && a.register == b.register && a.channel == b.channel
}

// extendedZero is extended_zero.
func (c *t2sCtx) extendedZero(prog *t2sProgram, keyed []*t2sEntry, trials int, seed uint32) ([]t2sRowOut, error) {
	choices := make([][][]t2sZero, len(keyed))
	for i, e := range keyed {
		choices[i] = c.zeroSets[e.key]
		if len(choices[i]) == 0 {
			return nil, nil
		}
	}
	pairs := make([][]*t2sPair, len(keyed))
	for i, e := range keyed {
		p, err := c.pairsOf(e)
		if err != nil {
			return nil, err
		}
		pairs[i] = p
	}
	tried := map[string]bool{}
	idx := make([]int, len(choices))
	for count := 0; count < 64; count++ {
		var items []t2sZero
		for i, ch := range idx {
			for _, item := range choices[i][ch] {
				dup := false
				for _, e := range items {
					if zeroEqual(e, item) {
						dup = true
						break
					}
				}
				if !dup {
					items = append(items, item)
				}
			}
		}
		var sig strings.Builder
		for _, it := range items {
			fmt.Fprint(&sig, it.kind, "|", it.value, "|", it.register, "|", it.channel, ";")
		}
		advance := func() bool {
			for i := len(idx) - 1; i >= 0; i-- {
				idx[i]++
				if idx[i] < len(choices[i]) {
					return true
				}
				idx[i] = 0
			}
			return false
		}
		if !tried[sig.String()] {
			tried[sig.String()] = true
			saved := prog.zero
			prog.zero = &t2sZero{kind: "set", items: items}
			var rows []t2sRowOut
			ok := true
			for i, e := range keyed {
				var magnitude [3]float64
				worst, gap, runs, invalid, err := c.check(prog, pairs[i], trials, seed, &magnitude)
				if err != nil {
					worst, gap, runs, invalid = math.Inf(1), 0.0, 0, 0
				}
				rows = append(rows, t2sRowOut{e.key, len(pairs[i]), runs, invalid, worst, gap})
				if worst > t2sTolerance || runs == 0 || shsurvey.PyMin(shsurvey.PyMin(magnitude[0], magnitude[1]), magnitude[2]) < t2sLive {
					ok = false
					break
				}
			}
			if ok {
				return rows, nil
			}
			prog.zero = saved
		}
		if !advance() {
			break
		}
	}
	return nil, nil
}

type t2sValidation struct {
	doc       *omap
	good, bad int
}

// validate is soldier_materials.validate (no controls); it sets the result fields of the programs and the entries.
func (c *t2sCtx) validate(res *t2sResult, trials int) (*t2sValidation, error) {
	perProgram := map[string][]t2sRowOut{}
	var order []string
	for _, e := range res.entries {
		if e.material == "" {
			continue
		}
		pid := res.matProgram[e.material]
		prog := res.programs[pid]
		seed := crc32.ChecksumIEEE([]byte(pid))
		pairs, err := c.pairsOf(e)
		if err != nil {
			return nil, err
		}
		var worst, gap float64
		var runs, invalid int
		verr := func() error {
			if !prog.settled {
				if err := c.settleZero(prog, pairs, seed); err != nil {
					return err
				}
				prog.settled = true
			}
			var err error
			worst, gap, runs, invalid, err = c.check(prog, pairs, trials, seed, nil)
			return err
		}()
		if verr != nil {
			worst, gap, runs, invalid = math.Inf(1), 0.0, 0, 0
			e.validationError = verr.Error()
		}
		if _, ok := perProgram[pid]; !ok {
			order = append(order, pid)
		}
		perProgram[pid] = append(perProgram[pid], t2sRowOut{e.key, len(pairs), runs, invalid, worst, gap})
	}
	for _, pid := range order {
		rows := perProgram[pid]
		worst := rows[0].maxError
		total := 0
		for _, r := range rows {
			worst = shsurvey.PyMax(worst, r.maxError)
			total += r.runs
		}
		anyErr := false
		for _, r := range rows {
			if res.byKey[r.key].validationError != "" {
				anyErr = true
			}
		}
		if (worst > t2sTolerance || total == 0) && !anyErr {
			var keyed []*t2sEntry
			for _, r := range rows {
				keyed = append(keyed, res.byKey[r.key])
			}
			better, err := c.extendedZero(res.programs[pid], keyed, trials, crc32.ChecksumIEEE([]byte(pid)))
			if err != nil {
				return nil, err
			}
			if better != nil {
				perProgram[pid] = better
			}
		}
	}
	summary := newOmap()
	v := &t2sValidation{}
	for _, pid := range order {
		rows := perProgram[pid]
		worst := rows[0].maxError
		sheen := rows[0].gap
		runs := 0
		keys := make([]string, len(rows))
		for i, r := range rows {
			worst = shsurvey.PyMax(worst, r.maxError)
			sheen = shsurvey.PyMax(sheen, r.gap)
			runs += r.runs
			keys[i] = r.key
		}
		ok := worst <= t2sTolerance && runs > 0
		prog := res.programs[pid]
		prog.validated, prog.hasResult, prog.maxError, prog.sheen = ok, true, worst, sheen
		var me any
		if !math.IsInf(worst, 0) && !math.IsNaN(worst) {
			me = worst
		}
		dropped := prog.dropped
		if dropped == nil {
			dropped = []string{}
		}
		summary.set(pid, om("ok", ok, "max_error", me, "dropped_max_relative", sheen, "runs", runs, "keys", keys, "dropped", dropped, "zero", prog.zero.obj()))
		if ok {
			v.good++
		} else {
			v.bad++
			fmt.Printf("t2-soldiers: NOT VALIDATED %s %v %v\n", pid, me, keys[:min(2, len(keys))])
		}
	}
	for _, e := range res.entries {
		if e.validationError != "" {
			fmt.Printf("t2-soldiers: VALIDATION ERROR %s %s\n", e.key, e.validationError)
		}
	}
	v.doc = om("tolerance", t2sTolerance, "trials", trials, "programs", summary)
	return v, nil
}

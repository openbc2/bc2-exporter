package main

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"bc2export/internal/shaderdb"
	"bc2export/internal/shsurvey"
)

// mpRaws is every distinct PS / VS of every db.lists row of the Arica Dx9_Single.res.
func mpRaws(t *testing.T, game string) []ppRaw {
	m, err := loadMap(game, "arica")
	if err != nil {
		t.Fatal(err)
	}
	st, err := openStore(game, "", m)
	if err != nil {
		t.Fatal(err)
	}
	data, err := st.read(fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", m.Level))
	if err != nil {
		t.Fatal(err)
	}
	db, err := shaderdb.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var out []ppRaw
	for _, rows := range db.Lists {
		for _, r := range rows {
			if int(r) >= len(db.Solutions) {
				continue
			}
			for _, k := range []mpKey{{"ps", db.Solutions[r].Ps}, {"vs", db.Solutions[r].Vs}} {
				id := fmt.Sprintf("%s%d", k.kind, k.idx)
				if seen[id] {
					continue
				}
				seen[id] = true
				code := db.Ps[k.idx].Code
				if k.kind == "vs" {
					code = db.Vs[k.idx].Code
				}
				out = append(out, ppRaw{id, k.kind, code})
			}
		}
	}
	return out
}

func mpHash4(reg int, c [4]float64) [4]float64 {
	for i := range c {
		c[i] = math.Round(c[i] * 4096)
	}
	h := uint64(reg+1)*0x9E3779B97F4A7C15 ^ math.Float64bits(c[0])*0xC2B2AE3D27D4EB4F ^ math.Float64bits(c[1])*0x165667B19E3779F9 ^ math.Float64bits(c[2])*0x27D4EB2F165667C5
	var out [4]float64
	for i := range out {
		h ^= h >> 29
		h *= 0xBF58476D1CE4E5B9
		h ^= h >> 32
		out[i] = float64(h%4000)/1000 - 1
	}
	return out
}

// TestMaterialProgramsMatchEmulator: every translated material program (incl. cube samples, shadow texldp, if / else) agrees with the asm emulator.
func TestMaterialProgramsMatchEmulator(t *testing.T) {
	game, dis := ppNeedGame(t)
	raws := mpRaws(t, game)
	checked, unsup, cube, shadow, branch, rel, relWide, skipped := 0, 0, 0, 0, 0, 0, 0, 0
	for _, r := range raws {
		text, err := ppDisasm(dis, r.code)
		if err != nil {
			t.Fatal(err)
		}
		tr, err := ppTranslate(text, sdParseCtab(r.code))
		if err != nil {
			unsup++
			t.Errorf("%s: unsupported: %v", r.name, err)
			continue
		}
		prog, err := shsurvey.NewProg("---- disassembly ----\n" + strings.ReplaceAll(strings.ReplaceAll(text, "vPos", "v30"), "vFace", "v31"))
		if err != nil {
			t.Errorf("%s: emulator parse: %v", r.name, err)
			continue
		}
		for _, d := range prog.Defs {
			for i := range d {
				d[i], _ = strconv.ParseFloat(strconv.FormatFloat(float64(float32(d[i])), 'g', -1, 32), 64)
			}
		}
		js := strings.Join(tr.stmts, "\n")
		cube += b2i(strings.Contains(js, "txc"))
		shadow += b2i(strings.Contains(js, "txs("))
		branch += b2i(tr.ops["if"] > 0)
		rel += b2i(tr.ops["mova"] > 0)
		rng := rand.New(rand.NewSource(11))
		for trial := 0; trial < 4; trial++ {
			inputs := map[string][4]float64{}
			env := shsurvey.PythonHelpers(func(reg int, u, v float64) [4]float64 { return mpHash4(reg, [4]float64{u, v, 0, 0}) })
			vec := func(c [4]float64) *shsurvey.Vec { return &shsurvey.Vec{X: c[0], Y: c[1], Z: c[2], W: c[3]} }
			f := func(a []any, i int) float64 { return a[i].(float64) }
			env["txl"] = func(a ...any) (any, error) { return vec(mpHash4(int(f(a, 0)), [4]float64{f(a, 1), f(a, 2), 0, 0})), nil }
			env["txc"] = func(a ...any) (any, error) { return vec(mpHash4(int(f(a, 0)), [4]float64{f(a, 1), f(a, 2), f(a, 3), 0})), nil }
			env["txcl"] = env["txc"]
			env["txs"] = func(a ...any) (any, error) {
				w := f(a, 4)
				return vec(mpHash4(int(f(a, 0)), [4]float64{f(a, 1) / w, f(a, 2) / w, f(a, 3) / w, 1})), nil
			}
			env["log2"] = func(a ...any) (any, error) {
				if f(a, 0) == 0 {
					return math.Inf(-1), nil
				}
				return math.Log2(f(a, 0)), nil
			}
			for i := 0; i < 16; i++ {
				env[fmt.Sprintf("uT%d", i)] = float64(i)
			}
			setVec := func(name string, lo, span float64) {
				var v [4]float64
				for k := range v {
					v[k] = rng.Float64()*span + lo
				}
				inputs[name] = v
				env[name] = vec(v)
			}
			for i := 0; i < 256; i++ {
				setVec(fmt.Sprintf("c%d", i), -1.5, 4)
			}
			for i := 0; i < 16; i++ {
				if trial < 2 {
					setVec(fmt.Sprintf("v%d", i), -1.5, 4)
				} else {
					setVec(fmt.Sprintf("v%d", i), -20, 230) // relative indices over the whole bone arrays and past them (c > 255, < 0)
				}
			}
			// relative read: the emulator's register file (def, else input c0..c255, else 0)
			for k, lane := range "xyzw" {
				env["cr"+string(lane)] = func(a ...any) (any, error) {
					x := f(a, 0)
					if math.IsNaN(x) || math.Abs(x) > 1e6 {
						return 0.0, nil // an untaken if side may index with inf (both sides are computed)
					}
					n := fmt.Sprintf("c%d", int(x))
					if d, ok := prog.Defs[n]; ok && len(d) == 4 {
						return d[k], nil
					}
					return inputs[n][k], nil
				}
			}
			env["rnd"] = func(a ...any) (any, error) { return math.RoundToEven(f(a, 0)), nil }
			setVec("vPos", 0, 100)
			inputs["v30"] = inputs["vPos"]
			face := rng.Float64()*2 - 1 // scalar register: every lane the same
			inputs["vFace"] = [4]float64{face, face, face, face}
			env["vFace"] = vec(inputs["vFace"])
			inputs["v31"] = inputs["vFace"]
			regs, err := prog.Run(inputs, func(sampler string, coord [4]float64, kind string) [4]float64 {
				var reg int
				fmt.Sscanf(sampler, "s%d", &reg)
				dim := tr.samplers[reg]
				switch {
				case kind == "texldp" && strings.Contains(tr.sampName[reg], "Shadowmap"):
					return mpHash4(reg, [4]float64{coord[0] / coord[3], coord[1] / coord[3], coord[2] / coord[3], 1})
				case kind == "texldp":
					return mpHash4(reg, [4]float64{coord[0] / coord[3], coord[1] / coord[3], 0, 0})
				case dim == "cube":
					return mpHash4(reg, [4]float64{coord[0], coord[1], coord[2], 0})
				}
				return mpHash4(reg, [4]float64{coord[0], coord[1], 0, 0})
			})
			if errors.Is(err, shsurvey.ErrZeroDivision) || errors.Is(err, shsurvey.ErrOverflow) || errors.Is(err, shsurvey.ErrValue) {
				skipped++ // pow(0, negative), mova of inf / NaN: the emulator (Python semantics) raises, the GPU gives inf / an undefined index
				continue
			}
			if err != nil {
				t.Errorf("%s: emulator: %v", r.name, err)
				break
			}
			if err := shsurvey.Execute(tr.stmts, env); errors.Is(err, shsurvey.ErrOverflow) || errors.Is(err, shsurvey.ErrValue) {
				skipped++ // fract / floor of inf or NaN on an if side the emulator did not take
				continue
			} else if err != nil {
				t.Errorf("%s: statements: %v", r.name, err)
				break
			}
			if tr.ops["mova"] > 0 && trial >= 2 {
				relWide++
			}
			for _, reg := range tr.outOrder {
				for j := 0; j < 4; j++ {
					if tr.regs[reg][j] == nil {
						continue
					}
					got, err := shsurvey.EvalFloat(tr.outputLane(reg, j), env)
					if err != nil {
						t.Errorf("%s %s.%c: %v", r.name, reg, ppLanes[j], err)
						continue
					}
					want := regs[reg][j]
					if math.IsNaN(want) || math.IsInf(want, 0) || math.IsNaN(got) || math.IsInf(got, 0) {
						continue
					}
					if math.Abs(got-want) > 2e-5*(1+math.Abs(want)) {
						t.Errorf("%s trial %d %s.%c: translated %g, emulator %g", r.name, trial, reg, ppLanes[j], got, want)
					}
				}
			}
		}
		checked++
	}
	if checked < 5700 {
		t.Errorf("only %d programs checked", checked)
	}
	t.Logf("%d material programs checked against the emulator (%d with cube samples, %d with shadow txs, %d with if / else, %d with mova, %d mova trials with wide indices), %d unsupported, %d trials skipped (emulator pow(0, <0), mova of inf)", checked, cube, shadow, branch, rel, relWide, unsup, skipped)
}


package main

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"bc2export/internal/shaderdb"
	"bc2export/internal/shsurvey"
)

// needGame skips when the game folder or the Windows disassembler is missing.
func ppNeedGame(t *testing.T) (string, func([]byte) (string, string)) {
	if _, err := os.Stat(filepath.Join(defaultGame, filepath.FromSlash(ppStartupArc))); err != nil {
		t.Skip("game folder not found")
	}
	dis, err := newDisassembler()
	if err != nil {
		t.Skip(err)
	}
	return defaultGame, dis
}

// TestPostContainer: the DX9 post shader container of startup-00.fbrb has the known entry counts, and the translator takes 103 of the 107 (87 before cube samplers, if / else and nrm .w).
func TestPostContainer(t *testing.T) {
	game, dis := ppNeedGame(t)
	raws, err := ppLoadContainer(game)
	if err != nil {
		t.Fatal(err)
	}
	ps, vs := 0, 0
	for _, r := range raws {
		if r.kind == "ps" {
			ps++
		} else {
			vs++
		}
	}
	if ps != 99 || vs != 8 {
		t.Errorf("container: %d ps, %d vs, want 99 ps, 8 vs", ps, vs)
	}
	doc, ok, bad, err := buildPostPrograms(game, "", dis)
	if err != nil {
		t.Fatal(err)
	}
	if ok+bad != len(raws) || ok != 103 {
		t.Errorf("translated %d, unsupported %d of %d, want 103 translated", ok, bad, len(raws))
	}
	_ = doc
}

func ppHash(reg int, u, v float64) [4]float64 {
	u, v = math.Round(u*4096), math.Round(v*4096) // tolerate last-bit differences in the coordinates
	h := uint64(reg+1)*0x9E3779B97F4A7C15 ^ math.Float64bits(u)*0xC2B2AE3D27D4EB4F ^ math.Float64bits(v)*0x165667B19E3779F9
	var out [4]float64
	for i := range out {
		h ^= h >> 29
		h *= 0xBF58476D1CE4E5B9
		h ^= h >> 32
		out[i] = float64(h%4000)/1000 - 1 // -1 .. 3
	}
	return out
}

// TestPostTranslationMatchesEmulator runs every translated program against the line-by-line asm emulator (shsurvey.Prog, the one the
// material translator is validated with) on random inputs, constants and textures.
func TestPostTranslationMatchesEmulator(t *testing.T) {
	game, dis := ppNeedGame(t)
	raws, err := ppLoadContainer(game)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, r := range append(raws, ppEnvRaws(t, game)...) {
		text, err := ppDisasm(dis, r.code)
		if err != nil {
			t.Fatal(err)
		}
		tr, err := ppTranslate(text, sdParseCtab(r.code))
		if err != nil {
			continue
		}
		prog, err := shsurvey.NewProg("---- disassembly ----\n" + strings.ReplaceAll(text, "vPos", "v7"))
		if err != nil {
			t.Errorf("%s: emulator parse: %v", r.name, err)
			continue
		}
		for _, d := range prog.Defs {
			for i := range d {
				d[i], _ = strconv.ParseFloat(strconv.FormatFloat(float64(float32(d[i])), 'g', -1, 32), 64)
			}
		}
		rng := rand.New(rand.NewSource(7))
		for trial := 0; trial < 12; trial++ {
			inputs := map[string][4]float64{}
			env := shsurvey.PythonHelpers(func(reg int, u, v float64) [4]float64 { return ppHash(reg, u, v) })
			// own helpers for the new ops: txl ignores the lod like the emulator does
			env["txl"] = func(a ...any) (any, error) {
				c := ppHash(int(a[0].(float64)), a[1].(float64), a[2].(float64))
				return &shsurvey.Vec{X: c[0], Y: c[1], Z: c[2], W: c[3]}, nil
			}
			env["txc"] = env["txl"] // the emulator callback hashes (x, y) of cube coordinates too
			env["txcl"] = env["txl"]
			env["log2"] = func(a ...any) (any, error) {
				if a[0].(float64) == 0 {
					return math.Inf(-1), nil
				}
				return math.Log2(a[0].(float64)), nil
			}
			for i := 0; i < 8; i++ {
				env[fmt.Sprintf("uT%d", i)] = float64(i)
			}
			setVec := func(name string) {
				var v [4]float64
				for k := range v {
					v[k] = rng.Float64()*4 - 1.5
				}
				inputs[name] = v
				env[name] = &shsurvey.Vec{X: v[0], Y: v[1], Z: v[2], W: v[3]}
			}
			for i := 0; i < 40; i++ {
				setVec(fmt.Sprintf("c%d", i))
			}
			for i := 0; i < 8; i++ {
				setVec(fmt.Sprintf("v%d", i))
			}
			setVec("vPos")
			inputs["v7"] = inputs["vPos"]
			regs, err := prog.Run(inputs, func(sampler string, coord [4]float64, kind string) [4]float64 {
				var reg int
				fmt.Sscanf(sampler, "s%d", &reg)
				return ppHash(reg, coord[0], coord[1])
			})
			if err != nil {
				t.Errorf("%s: emulator: %v", r.name, err)
				break
			}
			if err := shsurvey.Execute(tr.stmts, env); err != nil {
				t.Errorf("%s: statements: %v", r.name, err)
				break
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
	if checked < 100 {
		t.Errorf("only %d programs checked", checked)
	}
	t.Logf("%d programs checked against the emulator", checked)
}

// ppEnvRaws is every distinct PS / VS of the Environment* materials of the Arica Dx9_Single.res.
func ppEnvRaws(t *testing.T, game string) []ppRaw {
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
	for _, nh := range db.Materials {
		if !strings.HasPrefix(nh.Name, ppEnvPrefix) {
			continue
		}
		for _, r := range db.Lists[nh.Hash] {
			for _, k := range []struct {
				kind string
				i    int
			}{{"ps", db.Solutions[r].Ps}, {"vs", db.Solutions[r].Vs}} {
				id := fmt.Sprintf("env_%s%d", k.kind, k.i)
				if seen[id] {
					continue
				}
				seen[id] = true
				code := db.Ps[k.i].Code
				if k.kind == "vs" {
					code = db.Vs[k.i].Code
				}
				out = append(out, ppRaw{id, k.kind, code})
			}
		}
	}
	return out
}

package shsurvey

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// Golden tests: testdata/golden.json.gz was produced by the Python library itself (gen.py: Python 3.14,
// the original shader survey tool). Set BC2_SHADER_DUMP to a shader dump folder; the tests are skipped when it is
// unset or the dump is missing.

func dumpDir() string { return os.Getenv("BC2_SHADER_DUMP") }

type golden map[string]any

var goldenCache golden

func loadGolden(t *testing.T) golden {
	t.Helper()
	if goldenCache != nil {
		return goldenCache
	}
	f, err := os.Open("testdata/golden.json.gz")
	if err != nil {
		t.Skip("no golden fixture")
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.NewDecoder(zr).Decode(&g); err != nil {
		t.Fatal(err)
	}
	goldenCache = g
	return g
}

func testDump(t *testing.T) *Dump {
	t.Helper()
	if dumpDir() == "" {
		t.Skip("BC2_SHADER_DUMP is not set (folder of a shader dump)")
	}
	if _, err := os.Stat(dumpDir() + "/index.txt"); err != nil {
		t.Skip("shader dump not available: " + dumpDir())
	}
	return NewDump(os.DirFS(dumpDir()))
}

func hexf(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		panic(err)
	}
	return f
}

func bitsEq(a, b float64) bool {
	if a != a && b != b {
		return true
	}
	return math.Float64bits(a) == math.Float64bits(b)
}

func asSlice(v any) []any {
	if v == nil {
		return nil
	}
	return v.([]any)
}

func asStrings(v any) []string {
	var out []string
	for _, x := range asSlice(v) {
		out = append(out, x.(string))
	}
	return out
}

func asInts(v any) []int {
	var out []int
	for _, x := range asSlice(v) {
		out = append(out, int(x.(float64)))
	}
	return out
}

func eq(t *testing.T, what string, got, want any) bool {
	t.Helper()
	gv, wv := reflect.ValueOf(got), reflect.ValueOf(want)
	if gv.Kind() == reflect.Slice && wv.Kind() == reflect.Slice && gv.Len() == 0 && wv.Len() == 0 {
		return true
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got  %v\n want %v", what, got, want)
		return false
	}
	return true
}

func TestGoldenMaterials(t *testing.T) {
	g := loadGolden(t)
	sv := NewSurvey(testDump(t))
	var nGen, nUnsup, nExc int
	for _, m := range asSlice(g["materials"]) {
		rec := m.(map[string]any)
		key := rec["key"].(string)
		for _, variant := range []string{"plain", "vf"} {
			want := rec[variant].(map[string]any)
			name := key + "/" + variant
			mat, err := NewMaterial(sv, key, variant == "vf")
			if err != nil {
				if u, ok := want["unsupported"]; ok {
					if !IsUnsupported(err) || err.Error() != u.(string) {
						t.Errorf("%s: error %v, want Unsupported %q", name, err, u)
					}
					nUnsup++
					continue
				}
				if e, ok := want["exception"]; ok {
					nExc++
					_ = e
					continue
				}
				t.Errorf("%s: unexpected error %v", name, err)
				continue
			}
			if _, ok := want["unsupported"]; ok {
				t.Errorf("%s: Python raised Unsupported %q, Go did not", name, want["unsupported"])
				continue
			}
			if _, ok := want["exception"]; ok {
				t.Errorf("%s: Python raised %v, Go did not", name, want["exception"])
				continue
			}
			a := mat.Analysed
			eq(t, name+" ps", a.PS, want["ps"])
			eq(t, name+" vs", a.VS, want["vs"])
			for mode, lanes := range want["sig"].(map[string]any) {
				for ln, l := range asSlice(lanes) {
					exp := asStrings(l)
					got := a.Sig[mode][ln]
					if len(got) == 0 && len(exp) == 0 {
						continue
					}
					eq(t, fmt.Sprintf("%s sig %s lane %d", name, mode, ln), got, exp)
				}
			}
			eq(t, name+" nsamplers", a.NSamplers, int(want["nsamplers"].(float64)))
			eq(t, name+" used", a.UsedSamplers, asInts(want["used"]))
			eq(t, name+" nodes after init", len(mat.G.List), int(want["nodes_after_init"].(float64)))
			eq(t, name+" unlit", mat.Unlit(), want["unlit"])
			at, ok := mat.AlphaTexture()
			if want["alpha_texture"] == nil {
				eq(t, name+" alpha_texture none", ok, false)
			} else {
				eq(t, name+" alpha_texture", at, want["alpha_texture"])
			}
			var show []string
			var ids []int
			for _, n := range mat.Out {
				show = append(show, mat.G.Show(n))
				ids = append(ids, n)
			}
			eq(t, name+" out show", show, asStrings(want["out_show"]))
			eq(t, name+" out ids", ids, asInts(want["out_ids"]))
			rows, err := sv.Dump.ParseMaterial(mustIndex(t, sv, key).File)
			if err != nil {
				t.Fatal(err)
			}
			tested, err := sv.Dump.AlphaTested(rows)
			if err != nil {
				t.Fatal(err)
			}
			eq(t, name+" alpha_tested", tested, want["alpha_tested"])
			if u, ok := want["gen_unsupported"]; ok {
				_, err := mat.Generate(tested)
				if err == nil || !IsUnsupported(err) || err.Error() != u.(string) {
					t.Errorf("%s: generate error %v, want Unsupported %q", name, err, u)
				}
				nUnsup++
				continue
			}
			gen, err := mat.Generate(tested)
			if err != nil {
				t.Errorf("%s: generate: %v", name, err)
				continue
			}
			nGen++
			wg := want["gen"].(map[string]any)
			eq(t, name+" statements", gen.Statements, asStrings(wg["statements"]))
			var okeys []string
			for _, o := range gen.Outputs {
				okeys = append(okeys, o.Name)
			}
			eq(t, name+" output keys", okeys, asStrings(wg["output_keys"]))
			wout := wg["outputs"].(map[string]any)
			for _, o := range gen.Outputs {
				w := wout[o.Name]
				if w == nil {
					eq(t, name+" output "+o.Name+" null", o.Null, true)
				} else {
					eq(t, name+" output "+o.Name, o.Lanes, asStrings(w))
				}
			}
			eq(t, name+" slots", gen.Slots, asInts(wg["slots"]))
			eq(t, name+" uses_world", gen.UsesWorld, wg["uses_world"])
			eq(t, name+" uses_normal", gen.UsesNormal, wg["uses_normal"])
			eq(t, name+" blended", gen.Blended, wg["blended"])
			eq(t, name+" uses_time", gen.UsesTime, wg["uses_time"])
			eq(t, name+" uses_fade", gen.UsesFade, wg["uses_fade"])
			if wg["cutout"] == nil {
				eq(t, name+" cutout none", gen.Cutout, "")
			} else {
				eq(t, name+" cutout", gen.Cutout, wg["cutout"])
			}
			var smp []any
			for _, s := range gen.Samplers {
				smp = append(smp, map[string]any{"register": float64(s.Register), "texture": s.Texture, "ctab": s.Ctab})
			}
			eq(t, name+" samplers", smp, asSlice(wg["samplers"]))
			eq(t, name+" node count", len(mat.G.List), int(wg["nodes"].(float64)))
			// terms
			wt := wg["terms"].(map[string]any)
			var tkeys []string
			tk := func(k string, got []int) {
				tkeys = append(tkeys, k)
				w, has := wt[k]
				if !has {
					t.Errorf("%s: Go has term %s, Python does not", name, k)
					return
				}
				exp := asSlice(w)
				var g2 []any
				for _, n := range got {
					if n < 0 {
						g2 = append(g2, nil)
					} else {
						g2 = append(g2, float64(n))
					}
				}
				eq(t, name+" term "+k, g2, exp)
			}
			tk("ao", gen.Terms.Ao)
			tk("albedo", gen.Terms.Albedo)
			if gen.Terms.SkyNone {
				tkeys = append(tkeys, "sky")
				eq(t, name+" sky none", wt["sky"], nil)
			} else {
				tk("sky", gen.Terms.Sky)
			}
			if gen.Terms.HasEmissive {
				tk("emissive", gen.Terms.Emissive)
			}
			if gen.Terms.HasAlpha {
				tk("alpha", gen.Terms.Alpha)
			}
			eq(t, name+" term keys", tkeys, asStrings(wg["term_keys"]))
			var sampled []any
			for _, s := range mat.SampledOrder {
				sampled = append(sampled, []any{float64(s.Sampler), float64(s.C0), float64(s.C1)})
			}
			eq(t, name+" sampled", sampled, asSlice(want["sampled"]))
			for i, s := range mat.SampledOrder {
				slot, scale, ok, err := mat.SimpleCoordinate(s.C0, s.C1)
				w := asSlice(want["simple"])[i]
				var got any
				switch {
				case err != nil:
					got = "U:" + err.Error()
				case !ok:
					got = nil
				default:
					got = []any{float64(slot), PyFloatHex(scale)}
				}
				if wl, isList := w.([]any); isList {
					w = []any{wl[0], PyFloatHex(hexf(wl[1].(string)))}
				}
				eq(t, fmt.Sprintf("%s simple_coordinate %d", name, i), got, w)
			}
		}
	}
	t.Logf("materials generated %d, unsupported %d, python exceptions %d", nGen, nUnsup, nExc)
	if nGen < 40 {
		t.Errorf("only %d generated programs compared", nGen)
	}
}

// PyFloatHex is float.hex() in the form the fixtures use (Go's %x differs, so compare by value instead).
func PyFloatHex(f float64) string { return strconv.FormatFloat(f, 'x', -1, 64) }

func mustIndex(t *testing.T, sv *Survey, key string) IndexEntry {
	idx, err := sv.Dump.Index()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := idx[Casefold(key)]
	if !ok {
		t.Fatalf("no index entry for %s", key)
	}
	return e
}

func TestGoldenSym(t *testing.T) {
	g := loadGolden(t)
	d := testDump(t)
	for _, r := range asSlice(g["sym"]) {
		rec := r.(map[string]any)
		file := rec["file"].(string)
		text, err := d.ReadShader(file)
		if err != nil {
			t.Fatal(err)
		}
		gr := NewGraph()
		_, isVS := rec["vs"]
		var m *Machine
		if isVS {
			var outs map[int]string
			var decl []VSDecl
			m, outs, decl, err = LoadVSText(gr, text)
			if _, bad := rec["error"]; bad {
				if err == nil {
					t.Errorf("%s: Python raised, Go did not", file)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", file, err)
				continue
			}
			wo := map[string]any{}
			for k, v := range outs {
				wo[strconv.Itoa(k)] = v
			}
			eq(t, file+" outs", wo, rec["outs"])
			var wd []any
			for _, e := range decl {
				wd = append(wd, map[string]any{"stream": float64(e.Stream), "offset": float64(e.Offset), "type": e.Type, "usage": e.Usage, "idx": float64(e.Idx)})
			}
			eq(t, file+" decl", wd, rec["decl"])
		} else {
			var samp map[int]string
			m, samp, err = LoadPSText(gr, text)
			if _, bad := rec["error"]; bad {
				if err == nil {
					t.Errorf("%s: Python raised, Go did not", file)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", file, err)
				continue
			}
			ws := map[string]any{}
			for k, v := range samp {
				ws[strconv.Itoa(k)] = v
			}
			eq(t, file+" samp", ws, rec["samp"])
			head := asSlice(rec["list_head"])
			for i, h := range head {
				if i >= len(gr.List) {
					break
				}
				wn := h.([]any)
				if wn[0] == "lit" {
					wn = []any{"lit", PyFloatHex(hexf(wn[1].(string)))}
				}
				eq(t, fmt.Sprintf("%s node %d", file, i), nodeRepr(gr.List[i]), any(wn))
			}
		}
		eq(t, file+" node count", len(gr.List), int(rec["nodes"].(float64)))
		ids := rec["reg_ids"].(map[string]any)
		if len(ids) != len(m.Reg) {
			t.Errorf("%s: %d registers, want %d", file, len(m.Reg), len(ids))
		}
		for k, v := range ids {
			got, ok := m.Reg[k]
			if !ok {
				t.Errorf("%s: register %s missing", file, k)
				continue
			}
			eq(t, file+" reg "+k, []int{got[0], got[1], got[2], got[3]}, asInts(v))
		}
		for k, v := range rec["reg"].(map[string]any) {
			got := m.Reg[k]
			var show []string
			for _, n := range got {
				show = append(show, gr.Show(n))
			}
			eq(t, file+" show "+k, show, asStrings(v))
		}
	}
}

// nodeRepr renders a node the way gen.py's kind_repr renders the Python tuple.
func nodeRepr(n Node) []any {
	switch n.Kind {
	case "lit":
		return []any{"lit", PyFloatHex(n.F)}
	case "unk":
		return []any{"unk"}
	case "in":
		var sem any = n.Sem.S
		if n.Sem.IsInt {
			sem = float64(n.Sem.N)
		}
		return []any{"in", sem, float64(n.Comp)}
	case "cst":
		return []any{"cst", n.Name, float64(n.Comp)}
	case "tex":
		return []any{"tex", n.Name, float64(n.Sampler), float64(n.A[0]), float64(n.A[1]), float64(n.A[2]), float64(n.A[3]), float64(n.Comp)}
	}
	out := []any{n.Kind}
	for _, a := range n.A {
		out = append(out, float64(a))
	}
	return out
}

func TestGoldenEmu(t *testing.T) {
	g := loadGolden(t)
	d := testDump(t)
	var total, bad, errs int
	badFiles := map[string]int{}
	for _, r := range asSlice(g["emu"]) {
		rec := r.(map[string]any)
		file := rec["file"].(string)
		text, err := d.ReadShader(file)
		if err != nil {
			t.Fatal(err)
		}
		prog, err := NewProg(text)
		if _, e := rec["prog_error"]; e {
			if err == nil {
				t.Errorf("%s: Python raised on parse", file)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", file, err)
			continue
		}
		var ct []any
		for _, e := range prog.Ctab {
			ct = append(ct, []any{e.Name, e.Set, float64(e.Reg), float64(e.Count)})
		}
		eq(t, file+" ctab", ct, asSlice(rec["ctab"]))
		var dcl []any
		for _, e := range prog.Dcl {
			dcl = append(dcl, []any{e.Reg, float64(e.Idx)})
		}
		eq(t, file+" dcl", dcl, asSlice(rec["dcl"]))
		eq(t, file+" nins", len(prog.Ins), int(rec["nins"].(float64)))
		for k, v := range rec["defs"].(map[string]any) {
			got := prog.Defs[k]
			w := asStrings(v)
			if len(got) != len(w) {
				t.Errorf("%s defs %s: %v vs %v", file, k, got, w)
				continue
			}
			for i := range got {
				if !bitsEq(got[i], hexf(w[i])) {
					t.Errorf("%s defs %s[%d] differ", file, k, i)
				}
			}
		}
		isPS := strings.HasPrefix(file, "ps_")
		for ti, tr := range asSlice(rec["trials"]) {
			trial := tr.(map[string]any)
			inputs := map[string][4]float64{}
			for k, v := range trial["inputs"].(map[string]any) {
				s := asStrings(v)
				inputs[k] = [4]float64{hexf(s[0]), hexf(s[1]), hexf(s[2]), hexf(s[3])}
			}
			var tex TexFunc
			if isPS {
				tex = func(sampler string, c [4]float64, kind string) [4]float64 {
					reg, _ := strconv.Atoi(sampler[1:])
					var res [4]float64
					for ch := 0; ch < 4; ch++ {
						x := float64(c[0]*0.37) + float64(c[1]*0.11) + float64(float64(reg)*0.13) + float64(float64(ch)*0.07)
						if math.IsInf(x, 0) || math.IsNaN(x) {
							res[ch] = 0.5
						} else {
							res[ch] = x - math.Floor(x)
						}
					}
					return res
				}
			}
			regs, err := prog.Run(inputs, tex)
			total++
			if we, isErr := trial["error"]; isErr {
				if err == nil {
					t.Errorf("%s trial %d: Python raised %v, Go did not", file, ti, we)
					bad++
				} else {
					errs++
				}
				continue
			}
			if err != nil {
				t.Errorf("%s trial %d: Go raised %v, Python did not", file, ti, err)
				bad++
				continue
			}
			mismatch := false
			for k, v := range trial["regs"].(map[string]any) {
				w := asStrings(v)
				got := regs.Get(k)
				for i := 0; i < 4; i++ {
					if !bitsEq(got[i], hexf(w[i])) {
						mismatch = true
						if badFiles[file] < 3 {
							t.Logf("%s trial %d reg %s[%d]: go %x python %s", file, ti, k, i, got[i], w[i])
						}
					}
				}
			}
			if mismatch {
				bad++
				badFiles[file]++
			}
		}
	}
	t.Logf("emu trials %d, mismatching %d (files %d), both raised %d", total, bad, len(badFiles), errs)
	if bad > 0 {
		t.Errorf("%d emu trials differ from Python", bad)
	}
}

func TestGoldenDrive(t *testing.T) {
	g := loadGolden(t)
	d := testDump(t)
	for _, r := range asSlice(g["drive"]) {
		rec := r.(map[string]any)
		f := rec["ps"].(string)
		do, err := d.DepthOnly(f)
		if err != nil {
			t.Fatal(err)
		}
		eq(t, f+" depth_only", do, rec["depth_only"])
		pl, _ := d.HasPointlight(f)
		eq(t, f+" pointlight", pl, rec["pointlight"])
		cl, err := d.ColourLess(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, exc := rec["colour_less_exc"]; exc {
			t.Errorf("%s: Python raised in colour_less", f)
		} else {
			eq(t, f+" colour_less", cl, rec["colour_less"])
		}
		aw, err := d.AlphaWritten(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, exc := rec["alpha_written_exc"]; exc {
			t.Errorf("%s: Python raised in alpha_written", f)
		} else {
			eq(t, f+" alpha_written", aw, rec["alpha_written"])
		}
	}
	for _, r := range asSlice(g["drive_mats"]) {
		rec := r.(map[string]any)
		key := rec["key"].(string)
		rows, err := d.ParseMaterial(rec["file"].(string))
		if err != nil {
			t.Fatal(err)
		}
		wrows := asSlice(rec["rows"])
		if len(rows) != len(wrows) {
			t.Fatalf("%s: %d rows, want %d", key, len(rows), len(wrows))
		}
		for i, row := range rows {
			w := wrows[i].(map[string]any)
			eq(t, key+" row", row.Row, int(w["row"].(float64)))
			eq(t, key+" variant", row.Variant, w["variant"])
			ps, vs := any(nil), any(nil)
			if row.PS != "" {
				ps = row.PS
			}
			if row.VS != "" {
				vs = row.VS
			}
			eq(t, key+" ps", ps, w["ps"])
			eq(t, key+" vs", vs, w["vs"])
			eq(t, key+" flags", row.Flags, w["flags"])
			var tex []any
			for _, reg := range row.TexOrder {
				e := row.Tex[reg]
				tex = append(tex, []any{float64(reg), e.Path, e.Ctab})
			}
			eq(t, key+" tex", tex, asSlice(w["tex"]))
			eq(t, key+" zpass", ZPass(row), asSlice(rec["zpass"])[i])
		}
		at, _ := d.AlphaTested(rows)
		eq(t, key+" alpha_tested", at, rec["alpha_tested"])
		pm, ok, _ := d.PickMain(rows)
		if rec["pick_main"] == nil {
			eq(t, key+" pick_main none", ok, false)
		} else {
			eq(t, key+" pick_main", float64(pm.Row), rec["pick_main"])
		}
	}
	idx, _ := d.Index()
	eq(t, "index size", len(idx), int(g["index_size"].(float64)))
	for k, v := range g["index_sample"].(map[string]any) {
		e := idx[k]
		eq(t, "index "+k, []string{e.File, e.Material}, asStrings(v))
	}
}

func TestGoldenMisc(t *testing.T) {
	g := loadGolden(t)["misc"].(map[string]any)
	for _, r := range asSlice(g["g4"]) {
		p := r.([]any)
		eq(t, "%.4g of "+p[0].(string), PyG4(hexf(p[0].(string))), p[1])
	}
	for _, r := range asSlice(g["repr"]) {
		p := r.([]any)
		eq(t, "repr of "+p[0].(string), PyRepr(hexf(p[0].(string))), p[1])
	}
	for _, r := range asSlice(g["round"]) {
		p := r.([]any)
		x := hexf(p[0].(string))
		for i, dg := range []int{3, 9, 12} {
			if !bitsEq(PyRound(x, dg), hexf(p[1+i].(string))) {
				t.Errorf("round(%s, %d): got %x want %s", p[0], dg, PyRound(x, dg), p[1+i])
			}
		}
	}
	for _, r := range asSlice(g["sum"]) {
		p := r.([]any)
		var xs []float64
		for _, s := range asStrings(p[0]) {
			xs = append(xs, hexf(s))
		}
		if got := PySum(xs...); !bitsEq(got, hexf(p[1].(string))) {
			t.Errorf("sum(%v): got %x want %s", xs, got, p[1])
		}
	}
	for _, r := range asSlice(g["isclose"]) {
		p := r.([]any)
		eq(t, "isclose", PyIsClose(hexf(p[0].(string)), hexf(p[1].(string))), p[2])
	}
}

func TestGoldenGLSL(t *testing.T) {
	g := loadGolden(t)
	sv := NewSurvey(testDump(t))
	n := 0
	for _, r := range asSlice(g["glsl"]) {
		rec := r.(map[string]any)
		key := rec["key"].(string)
		mat, err := NewMaterial(sv, key, false)
		if err != nil {
			t.Fatal(err)
		}
		rows, _ := sv.Dump.ParseMaterial(mustIndex(t, sv, key).File)
		at, _ := sv.Dump.AlphaTested(rows)
		gen, err := mat.Generate(at)
		if err != nil {
			t.Fatal(err)
		}
		env := PythonHelpers(func(reg int, u, v float64) [4]float64 {
			var res [4]float64
			for c := 0; c < 4; c++ {
				res[c] = PyMin(1.0, PyMax(0.0, float64(float64(0.5+0.1*float64(reg))+float64(0.2*u))-float64(0.1*v)+float64(0.05*float64(c))))
			}
			return res
		})
		for reg := 0; reg < 16; reg++ {
			env[fmt.Sprintf("uT%d", reg)] = reg
		}
		for _, s := range gen.Slots {
			env[fmt.Sprintf("s%d", s)] = &Vec{X: 0.25 + float64(s)/100, Y: 0.75}
		}
		env["wp"] = &Vec{X: 1.5, Y: 2.5, Z: -3.5}
		env["wn"] = &Vec{X: 0, Y: 1, Z: 0}
		env["uTime"] = 12.5
		env["fade"] = 0.4
		err = Execute(gen.Statements, env)
		if _, bad := rec["error"]; bad {
			if err == nil {
				t.Errorf("%s: Python raised in execute", key)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: execute: %v", key, err)
			continue
		}
		n++
		for name, w := range rec["outputs"].(map[string]any) {
			o, _ := gen.Output(name)
			for i, text := range o.Lanes {
				got, err := EvalFloat(text, env)
				if err != nil {
					t.Errorf("%s %s: %v", key, name, err)
					continue
				}
				if !bitsEq(got, hexf(asStrings(w)[i])) {
					t.Errorf("%s %s[%d]: got %x want %s", key, name, i, got, asStrings(w)[i])
				}
			}
		}
		if c, ok := rec["cutout"]; ok {
			got, _ := EvalFloat(gen.Cutout, env)
			if !bitsEq(got, hexf(c.(string))) {
				t.Errorf("%s cutout: got %x want %s", key, got, c)
			}
		}
	}
	t.Logf("%d programs executed", n)
}

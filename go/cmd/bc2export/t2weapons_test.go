package main

import (
	"strings"
	"testing"

	"bc2export/internal/shsurvey"
)

func TestT2wCollectSum(t *testing.T) {
	g := shsurvey.NewGraph()
	b := &t2sBuilder{g: g, system: map[int]bool{}, weapon: true}
	x, y := g.MkIn(shsurvey.Sem{S: "x"}, 0), g.MkIn(shsurvey.Sem{S: "y"}, 0)
	// 2*x + 3*x + y collects to 5*x + y, in any association
	s1 := b.canonical(g.Add(g.Add(g.Mul(g.Lit(2), x), g.Mul(g.Lit(3), x)), y))
	s2 := b.canonical(g.Add(y, g.Add(g.Mul(x, g.Lit(3)), g.Mul(g.Lit(2), x))))
	if s1 != s2 {
		t.Fatalf("like terms: %d vs %d (%s / %s)", s1, s2, g.Show(s1), g.Show(s2))
	}
	// x - x cancels to the literal 0
	if r := b.canonical(g.Add(x, g.Neg(x))); r != g.Zero {
		t.Fatalf("x - x: %s", g.Show(r))
	}
	// the soldiers' builder keeps the plain association (no collecting)
	plain := &t2sBuilder{g: g, system: map[int]bool{}}
	if r := plain.canonical(g.Add(x, g.Neg(x))); r == g.Zero {
		t.Fatalf("soldier canonical collected like terms")
	}
}

func TestT2wRebuildCube(t *testing.T) {
	g := shsurvey.NewGraph()
	b := &t2sBuilder{g: g, system: map[int]bool{0: true, 3: true}, weapon: true}
	shadow := g.MkTex("tex", 0, [4]int{g.Zero, g.Zero, g.Zero, g.Zero}, 0)
	cube := g.MkTex("tex", 3, [4]int{g.Zero, g.Zero, g.Zero, g.Zero}, 0)
	if r := b.rebuild(shadow, map[int]int{}); !g.IsL(r) || g.LV(r) != 1 {
		t.Fatalf("shadow map: %s", g.Show(r))
	}
	if r := b.rebuild(cube, map[int]int{}); r != g.Zero {
		t.Fatalf("cube map: %s", g.Show(r))
	}
	if r := b.rebuild(g.MkCst("constants", 2), map[int]int{}); r != g.Zero {
		t.Fatalf("constants: %s", g.Show(r))
	}
}

func TestT2wForcePS(t *testing.T) {
	text := "ps_3_0\r\n    def c4, 0.25, 0.0500000007, 1, 0\r\n  mov r0, c4\r\ndef c5, 0.25, 3, 0.5, 0.125\r\n"
	got := forcePS(text, []float64{0.05, 3})
	for _, want := range []string{"def c4, 0.25, 0, 1, 0", "def c5, 0.25, 0, 0.5, 0.125", "mov r0, c4"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if forcePS("mov r0, c4\n", []float64{1}) != "mov r0, c4\n" {
		t.Errorf("text without def lines changed")
	}
}

func TestT2wMerge(t *testing.T) {
	mk := func(ps string, validated bool, prims ...any) *omap {
		prog := om("statements", []string{"a"}, "ps", ps, "vs", "vs_1.txt", "validated", validated, "max_error", 0.0)
		return om("prelude", "P", "programs", om("p1", prog), "materials", om("m1", om("program", "p1")),
			"keys", om("k1", om("db_key", "d", "material", "m1", "ps", ps, "vs", "vs_1.txt")), "primitives", prims)
	}
	row := func(db string) any { return om("model", "x", "subset", "s", "shader", "h"+db, "db_key", db) }
	got, err := t2wMerge([]string{"a", "b"}, []*omap{mk("ps_1.txt", false, row("d")), mk("ps_2.txt", true, row("d"), row("e"))})
	if err != nil {
		t.Fatal(err)
	}
	progs, _ := got.get("programs")
	p1, _ := progs.(*omap).get("p1")
	if v, _ := p1.(*omap).get("validated"); v != true {
		t.Errorf("validated flag not carried: %v", v)
	}
	if v, _ := p1.(*omap).get("ps"); v != "ps_1.txt" {
		t.Errorf("first input must win the dump field: %v", v)
	}
	prims, _ := got.get("primitives")
	if len(prims.([]any)) != 2 {
		t.Errorf("rows: %d", len(prims.([]any)))
	}
	// the same program with other statements stops the merge
	other := mk("ps_3.txt", true)
	other.vals[1].(*omap).vals[0].(*omap).set("statements", []string{"b"})
	if _, err := t2wMerge([]string{"a", "b"}, []*omap{mk("ps_1.txt", false), other}); err == nil {
		t.Errorf("merge of different programs did not stop")
	}
	// the same row with another db key stops the merge
	if _, err := t2wMerge([]string{"a", "b"}, []*omap{mk("ps_1.txt", false, om("model", "x", "subset", "s", "shader", "h", "db_key", "d")),
		mk("ps_1.txt", false, om("model", "x", "subset", "s", "shader", "h", "db_key", "z"))}); err == nil {
		t.Errorf("merge of rows with different db keys did not stop")
	}
}

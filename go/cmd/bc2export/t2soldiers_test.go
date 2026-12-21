package main

import (
	"testing"

	"bc2export/internal/shsurvey"
)

func TestT2sSrgb(t *testing.T) {
	for p, want := range map[string]bool{"a/Arm _C": true, "a/DirtMap_01_C": true, "a/DirtMap_01": false, "a/x_Nm": false, "a/RUS_Spec": false,
		"a/US_oc": false, "a/occlusion_x": false, "a/body_diff": true} {
		if got := t2sIsSrgb(p); got != want {
			t.Errorf("%s: %v want %v", p, got, want)
		}
	}
}

func TestT2sRebuild(t *testing.T) {
	g := shsurvey.NewGraph()
	b := &t2sBuilder{g: g, system: map[int]bool{}}
	// outdoorLightTopColor.x -> 1, vFace -> 1, key colour -> 0: (cst_top * unk) + (cst_key * unk) folds to unk
	top, key := g.MkCst("outdoorLightTopColor", 0), g.MkCst("outdoorLightKeyColor", 0)
	n := g.Add(g.Mul(top, g.Unk), g.Mul(key, g.Unk))
	if got := b.rebuild(n, map[int]int{}); got != g.Unk {
		t.Fatalf("rebuild: node %d (%v), want unk %d", got, g.List[got], g.Unk)
	}
	// products get one association: a*(2*b) and (a*b)*2 are the same node
	a, c := g.MkIn(shsurvey.Sem{S: "x"}, 0), g.MkIn(shsurvey.Sem{S: "y"}, 0)
	p1 := b.canonical(g.Mul(a, g.Mul(g.Lit(2), c)))
	p2 := b.canonical(g.Mul(g.Mul(a, c), g.Lit(2)))
	if p1 != p2 {
		t.Fatalf("canonical: %d vs %d", p1, p2)
	}
	// cos of a literal folds
	if r := b.rebuild(g.Mk("cos", g.Lit(0)), map[int]int{}); !g.IsL(r) || g.LV(r) != 1 {
		t.Fatalf("cos(0): %v", g.List[r])
	}
}

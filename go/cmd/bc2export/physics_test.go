package main

import (
	"testing"

	"bc2export/internal/havok"
)

func TestPxDistMatchesPython(t *testing.T) {
	cases := []struct {
		a, b []float64
		want float64
	}{
		{[]float64{122.90169488970196, 241.78698926072934, 295.19356556569664}, []float64{442.45028377705034, 239.89857473993072, 422.32499666541696}, 343.9146224613907},
		{[]float64{-470.9947717163853, -34.377345621894676, 443.3567169983137}, []float64{148.97455313692421, 400.9004917506227, -386.79403534685565}, 1123.8233985311103},
		{[]float64{-30.93095221783625, -253.4271673801697, 43.76085923593041}, []float64{73.94118792810082, -486.8858104110978, -283.27019953615184}, 415.27149816261226},
		{[]float64{-220.51763398888966, 416.34537180855193, 265.72545162914173}, []float64{-340.39578764196176, 297.14699143120447, -361.23258160109685}, 649.3499834756149},
	}
	for _, c := range cases {
		if got := pxDist(c.a, c.b); got != c.want {
			t.Errorf("pxDist = %v, want %v", got, c.want)
		}
	}
}

func TestPxDjbLower(t *testing.T) {
	if got := pxDjbLower("Metal"); got != 174666324 {
		t.Errorf("djb(Metal) = %d", got)
	}
}

func TestPxHullCube(t *testing.T) {
	var cube []pt
	for _, x := range []float64{0, 1} {
		for _, y := range []float64{0, 1} {
			for _, z := range []float64{0, 1} {
				cube = append(cube, pt{x, y, z})
			}
		}
	}
	cube = append(cube, pt{0.5, 0.5, 0.5}) // inside
	faces, off, ok := pxHull(cube)
	if !ok || len(faces) != 12 || len(off) != 1 || off[0] != 8 {
		t.Fatalf("hull: ok=%v faces=%d off=%v", ok, len(faces), off)
	}
	if _, _, ok := pxHull([]pt{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {1, 1, 0}}); ok {
		t.Error("flat points must have no hull")
	}
	tris := pxFlatPolygon([]pt{{0, 0, 0}, {1, 0, 0}, {0, 1, 0}, {1, 1, 0}})
	if len(tris) != 4 {
		t.Errorf("flat polygon of a square: %d triangles, want 4 (2 per winding)", len(tris))
	}
}

func TestQuatMatrixIdentity(t *testing.T) {
	m := havok.QuatMatrix([4]float64{0, 0, 0, 1}, [3]float64{1, 2, 3})
	p := havok.Apply(&m, [3]float64{4, 5, 6})
	if p != (pt{5, 7, 9}) {
		t.Errorf("apply = %v", p)
	}
}

func TestPackfileRejectsGarbage(t *testing.T) {
	if _, err := havok.Open([]byte("not a packfile at all"), 0); err == nil {
		t.Error("expected an error")
	}
}

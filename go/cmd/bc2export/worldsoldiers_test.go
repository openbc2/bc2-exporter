package main

import (
	"bytes"
	"testing"
)

func TestSolParseOrderedKeepsOrderAndTypes(t *testing.T) {
	v, err := solParseOrdered([]byte(`{"b":1,"a":[1.0,2,"x",null,true],"c":{"z":0.5,"y":-0.0}}`))
	if err != nil {
		t.Fatal(err)
	}
	got := string(pyDump(v, false))
	want := `{"b":1,"a":[1.0,2,"x",null,true],"c":{"z":0.5,"y":-0.0}}`
	if got != want {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestSolCurveSample(t *testing.T) {
	// degree 1 curve: control i ends at knot i, so between knots 0 and 1 the value runs from control 0 to control 1
	cv := &solCurve{format: "D3K8uC8u", size: 1, degree: 1, knots: []float64{0, 1, 2}, controls: []float64{0, 10, 30}}
	if v := cv.sample(0.5, nil, nil); len(v) != 1 || v[0] != 5 {
		t.Fatalf("lerp: %v", v)
	}
	id := &solCurve{format: "DaIdentity"}
	if v := id.sample(0, []float64{7}, nil); v[0] != 7 {
		t.Fatal("identity falls back to the rest value")
	}
	if v := id.sample(0, []float64{7}, []float64{0}); v[0] != 0 {
		t.Fatal("literal identity")
	}
	c := &solCurve{format: "D3Constant32f", size: 3, controls: []float64{1, 2, 3}}
	if v := c.sample(9, nil, nil); len(v) != 3 || v[2] != 3 {
		t.Fatalf("constant: %v", v)
	}
}

func TestSolPNGPixels(t *testing.T) {
	rows := []byte{1, 2, 3, 4, 5, 6}
	_, _, pix, err := pngPixels(solPNG(3, 2, 1, rows))
	if err != nil {
		t.Fatal(err)
	}
	if want := []byte{0, 1, 2, 3, 0, 4, 5, 6}; !bytes.Equal(pix, want) {
		t.Fatalf("pixels %v want %v", pix, want)
	}
}

func TestSolMultiplyIdentity(t *testing.T) {
	id := []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}
	m := []float64{1, 2, 3, 0, 4, 5, 6, 0, 7, 8, 9, 0, 10, 11, 12, 1}
	got := solMultiply(id, m)
	for i := range m {
		if got[i] != m[i] {
			t.Fatalf("index %d: %v", i, got)
		}
	}
}

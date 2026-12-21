package main

import (
	"math"
	"testing"
)

func TestPyDump(t *testing.T) {
	v := om("a", []any{1, 2.5, "x\ny"}, "b", newOmap(), "c", []any{}, "d", nil, "e", om("k", 1e-5))
	if got, want := string(pyDump(v, false)), `{"a":[1,2.5,"x\ny"],"b":{},"c":[],"d":null,"e":{"k":1e-05}}`; got != want {
		t.Errorf("compact: %s", got)
	}
	if got, want := string(pyDump(v, true)), "{\n\"a\": [\n1,\n2.5,\n\"x\\ny\"\n],\n\"b\": {},\n\"c\": [],\n\"d\": null,\n\"e\": {\n\"k\": 1e-05\n}\n}"; got != want {
		t.Errorf("indent0: %q", got)
	}
}

func TestPyRound(t *testing.T) {
	cases := map[float64]float64{2.5: 2.5, 0.12345: 0.1235, -0.00004: 0, 1.00005: 1.0001}
	for in, want := range cases {
		if got := pyRound(in, 4); got != want && !(want == 0 && got == 0) {
			t.Errorf("pyRound(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestPySetOrder(t *testing.T) {
	// small integral floats hash to themselves: slots 1, 2, 3 in order, whatever the insertion order
	got := pySetOrder([]float64{3, 1, 2, 2})
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Errorf("order %v", got)
	}
	if pyHashFloat(1.0) != 1 || pyHashFloat(-1.0) != -2 || pyHashFloat(0.5) != 1152921504606846976 {
		t.Errorf("hash %d %d %d", pyHashFloat(1.0), pyHashFloat(-1.0), pyHashFloat(0.5))
	}
}

func TestPyDist(t *testing.T) {
	if d := pyDist([3]float64{0, 0, 0}, [3]float64{3, 4, 0}); d != 5 {
		t.Errorf("dist %v", d)
	}
	if d := pyDist([3]float64{1, 1, 1}, [3]float64{1, 1, 1}); d != 0 {
		t.Errorf("dist %v", d)
	}
	if d := pyDist([3]float64{0, 0, 0}, [3]float64{1, 1, 1}); d != math.Sqrt(3) {
		t.Errorf("dist %v", d)
	}
}

func TestHalfAndStem(t *testing.T) {
	if lHalf(0x3c00) != 1 || lHalf(0xc000) != -2 || lHalf(0x0001) != math.Ldexp(1, -24) {
		t.Error("half")
	}
	if pyStem("a/b/c_occluderMesh.res") != "c_occluderMesh" || pyStem("x.y/z") != "z" {
		t.Error("stem")
	}
}

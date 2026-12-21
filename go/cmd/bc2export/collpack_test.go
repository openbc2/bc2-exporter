package main

import (
	"math"
	"testing"
)

func TestCpJsNum(t *testing.T) {
	cases := map[float64]string{
		0: "0", 1: "1", -2048: "-2048", 0.5: "0.5", 1e21: "1e+21", 1e20: "100000000000000000000", 1e-6: "0.000001", 1e-7: "1e-7",
		1.5e-7: "1.5e-7", 123456.789: "123456.789", 1000.0 / 65535: "0.015259021896696421", -0.25: "-0.25",
	}
	for v, want := range cases {
		if got := cpJsNum(v); got != want {
			t.Errorf("cpJsNum(%v) = %s, want %s", v, got, want)
		}
	}
	if cpJsNum(math.Copysign(0, -1)) != "0" {
		t.Error("negative zero must print 0")
	}
}

func TestCpCanonical(t *testing.T) {
	v := map[string]any{"b": []any{1, 2.5, "x\"\n"}, "a": nil, "c": map[string]any{"z": true, "y": uint32(7)}}
	want := `{"a":null,"b":[1,2.5,"x\"\n"],"c":{"y":7,"z":true}}`
	if got := cpCanonical(v); got != want {
		t.Errorf("got %s want %s", got, want)
	}
}

func TestCpF32Short(t *testing.T) {
	if got := cpF32Short(float64(float32(0.1))); got != 0.1 {
		t.Errorf("got %v", got)
	}
	if got := cpF32Short(float64(float32(722.0 / 1000))); got != 0.722 {
		t.Errorf("got %v", got)
	}
}

func TestCpStringOrder(t *testing.T) {
	// U+FFFF (BMP) sorts after U+10000 (surrogate pair D800...) in UTF-16 order, the opposite of UTF-8 order
	if cpCmp("￿", "\U00010000") <= 0 {
		t.Error("UTF-16 order expected")
	}
}

func TestCpBvhSmall(t *testing.T) {
	// 6 unit boxes along x: every primitive ends up in exactly one leaf of at most 2
	n := 6
	boxes := make([]float64, n*6)
	for i := 0; i < n; i++ {
		x := float64(i) * 2
		copy(boxes[i*6:], []float64{x, 0, 0, x + 1, 1, 1})
	}
	b := cpBuildBvh(boxes, n, 2)
	seen := map[uint32]bool{}
	for i := 0; i < b.nodeCount; i++ {
		if c := b.nodes[i*8+7]; c > 0 {
			if c > 2 {
				t.Fatalf("leaf of %d", c)
			}
			for p := b.nodes[i*8+6]; p < b.nodes[i*8+6]+c; p++ {
				seen[p] = true
			}
		}
	}
	if len(seen) != n {
		t.Fatalf("leaves cover %d of %d", len(seen), n)
	}
}

func TestCpFlatPolygonAndBox(t *testing.T) {
	sq := []cpV{{0, 0, 0}, {1, 0, 0}, {1, 1, 0}, {0, 1, 0}}
	if tris := cpFlatPolygon(sq); len(tris) != 2 {
		t.Errorf("square fan has %d triangles", len(tris))
	}
	pts, tris := cpBoxGeometry([3]float64{1, 2, 3})
	if len(pts) != 8 || len(tris) != 12 {
		t.Errorf("box %d points %d triangles", len(pts), len(tris))
	}
	if faces, ok := cpConvexHull(pts); !ok || len(faces) != 12 {
		t.Errorf("cube hull ok=%v faces=%d", ok, len(faces))
	}
}

package main

import (
	"math"
	"testing"
)

func TestT2TexelZero(t *testing.T) {
	// DXT1 block: c0 = 0xF800 (red), c1 = 0x001F (blue), index 2 -> (2*red + blue) / 3
	blk := []byte{0x00, 0xF8, 0x1F, 0x00, 0x02, 0, 0, 0}
	v := t2TexelZero("DXT1", blk)
	want := [4]float64{2.0 / 3, 0, 1.0 / 3, 1}
	for i := range v {
		if math.Abs(v[i]-want[i]) > 1e-12 {
			t.Fatalf("DXT1 lane %d: %v want %v", i, v[i], want[i])
		}
	}
	// DXT5: alpha block a0=255 a1=0, index of texel 0 = 1 -> a1 = 0
	if a := t2TexelZero("DXT5", append([]byte{255, 0, 0, 0, 0, 0, 0, 0}, blk...))[3]; a != 1 {
		t.Fatalf("DXT5 alpha %v", a)
	}
	if a := t2TexelZero("DXT5", append([]byte{255, 0, 1, 0, 0, 0, 0, 0}, blk...))[3]; a != 0 {
		t.Fatalf("DXT5 alpha index 1: %v", a)
	}
}

func TestT2Srgb(t *testing.T) {
	if !t2IsSrgb("objects/x/wall_diff") || t2IsSrgb("objects/x/wall_nm") || t2IsSrgb("objects/x/msk_a") || t2IsSrgb("a/b_oc_rgb") {
		t.Fatal("srgb classes")
	}
}

func TestT2ASCII(t *testing.T) {
	if got := t2ASCII("a\"é\n😀"); got != `"a\"\u00e9\n\ud83d\ude00"` {
		t.Fatal(got)
	}
}

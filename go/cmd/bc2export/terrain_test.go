package main

import (
	"bytes"
	"math"
	"testing"
)

func TestPyRandomMatchesPython(t *testing.T) {
	// random.Random(7): randrange(0, 2**23) x 6 (CPython 3.14)
	want := []int{5433012, 2530829, 6624039, 810111, 1215279, 1579240}
	r := newPyRandom(7)
	for i, w := range want {
		if got := r.randbelow(1 << 23); got != w {
			t.Fatalf("draw %d: got %d want %d", i, got, w)
		}
	}
}

func TestStatisticsTypes(t *testing.T) {
	if v, ok := medianInts([]int{3, 1, 2}).(int); !ok || v != 2 {
		t.Fatalf("odd median of ints must be the int 2, got %v", medianInts([]int{3, 1, 2}))
	}
	if v, ok := medianInts([]int{1, 2, 3, 4}).(float64); !ok || v != 2.5 {
		t.Fatalf("even median of ints must be the float 2.5")
	}
	if v, ok := meanInts([]int{1, 3}).(int); !ok || v != 2 {
		t.Fatalf("exact mean of ints must be the int 2")
	}
	if v, ok := meanInts([]int{1, 2}).(float64); !ok || v != 1.5 {
		t.Fatalf("mean of 1,2 must be 1.5")
	}
	if pyRoundInt(2.5) != 2 || pyRoundInt(3.5) != 4 {
		t.Fatalf("round() is half-even")
	}
}

func TestTDumpIndentOne(t *testing.T) {
	v := om("a", []any{1, 2.0}, "b", om(), "c", []any{}, "d", om("x", nil, "y", "é\"\n"))
	want := "{\n \"a\": [\n  1,\n  2.0\n ],\n \"b\": {},\n \"c\": [],\n \"d\": {\n  \"x\": null,\n  \"y\": \"é\\\"\\n\"\n }\n}"
	if got := string(tDump(v)); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestPNGRoundTrip(t *testing.T) {
	px := []byte{0, 1, 2, 3, 4, 5}
	b := pngBytes(3, 2, px, nil)
	ihdr, plte, pix, err := pngPixels(b)
	if err != nil || len(plte) != 0 || len(ihdr) != 13 {
		t.Fatalf("decode: %v %d %d", err, len(plte), len(ihdr))
	}
	if !bytes.Equal(pix, []byte{0, 0, 1, 2, 0, 3, 4, 5}) {
		t.Fatalf("pixels %v", pix)
	}
	b = pngBytes(2, 1, []byte{0, 1}, [][3]int{{1, 2, 3}, {4, 5, 6}})
	_, plte, _, err = pngPixels(b)
	if err != nil || !bytes.Equal(plte, []byte{1, 2, 3, 4, 5, 6}) {
		t.Fatalf("palette: %v %v", err, plte)
	}
}

func TestHalfFloat(t *testing.T) {
	cases := map[uint16]float64{0x3c00: 1, 0xc000: -2, 0x3800: 0.5, 0x0000: 0, 0x7bff: 65504}
	for h, w := range cases {
		if got := halfToFloat(h); got != w {
			t.Fatalf("%#x: got %v want %v", h, got, w)
		}
	}
}

func TestTileHeightInterpolates(t *testing.T) {
	d := make([]byte, heightHeaderLen+2*4*4)
	put := func(off int, v float32) { copy(d[off:], tf32le(v)) }
	put(0, 0)
	put(4, 0)
	put(8, 0)
	put(12, 4)
	put(16, 65535)
	put(20, 4)
	d[0x18] = 4
	for i := 0; i < 16; i++ { // y rises with the column
		d[heightHeaderLen+2*i] = byte(i % 4 * 10)
	}
	h, err := newHeight("Terrains/X/X.Heightfield-000.res", d)
	if err != nil {
		t.Fatal(err)
	}
	a, b := h.y(1, 0), h.y(2, 0)
	got := h.heightAt(1.5, 0.0, h.dx, h.dz)
	if want := (a + b) / 2; got < want-1e-9 || got > want+1e-9 {
		t.Fatalf("got %v want %v", got, want)
	}
}

func tf32le(v float32) []byte {
	b := math32bits(v)
	return []byte{byte(b), byte(b >> 8), byte(b >> 16), byte(b >> 24)}
}

func math32bits(v float32) uint32 { return math.Float32bits(v) }

package main

import (
	"math"
	"testing"
)

func TestVxRoundAndHypot(t *testing.T) {
	for _, c := range [][2]float64{{0.5, 1}, {-0.5, 0}, {1.4999999999999998, 1}, {2.5, 3}, {-2.5, -2}, {0.49999999999999994, 0}} {
		if got := vxRound(c[0]); got != c[1] {
			t.Errorf("round(%v)=%v want %v", c[0], got, c[1])
		}
	}
	if vxHypot3(3, 4, 0) != 5 || vxHypot3(0, 0, 0) != 0 || !math.IsNaN(vxHypot3(math.NaN(), 1, 2)) {
		t.Error("hypot")
	}
	if vxHypot(3, 4, 0) != vxHypot3(3, 4, 0) {
		t.Error("hypot variants differ")
	}
}

func TestVxPackLeafNoPlane(t *testing.T) {
	if got := vxPackLeaf([3]float64{}, 0, 2, false, 5); got != 5|2<<24 {
		t.Errorf("got %x", got)
	}
}

package main

import (
	"math"
	"testing"
)

func TestGmFormats(t *testing.T) {
	for v, want := range map[float64]string{0.5: "0.5", 13.0: "13.0", 1e-5: "1e-05", 1.5e-5: "1.5e-05", 1e16: "1e+16", 123456789012345.0: "123456789012345.0", 0.0001: "0.0001"} {
		if got := gmPyRepr(v); got != want {
			t.Errorf("gmPyRepr(%v) = %s, want %s", v, got, want)
		}
	}
	if got := gmR5(0.123455); got != 0.12346 && got != 0.12345 {
		t.Errorf("gmR5 = %v", got)
	}
	if got := gmSum(0.1, 0.2, 0.3); got != 0.6 { // compensated: plain addition gives 0.6000000000000001
		t.Errorf("gmSum = %v", got)
	}
	if d := gmDist([3]float64{3, 4, 0}, [3]float64{}); d != 5 {
		t.Errorf("gmDist = %v", d)
	}
	if d := gmDist([3]float64{1, 1, 1}, [3]float64{}); d != math.Sqrt(3) {
		t.Errorf("gmDist(1,1,1) = %v", d)
	}
}

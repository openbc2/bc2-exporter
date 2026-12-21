package main

import (
	"testing"
)

func TestA3Num(t *testing.T) {
	cases := map[float64]string{0: "0", 1: "1", 0.1: "0.1", -2.5: "-2.5", 1e-7: "1e-7", 1.5e-7: "1.5e-7", 1e21: "1e+21", 123456789012: "123456789012", 0.000001: "0.000001", 1.0 / 3: "0.3333333333333333"}
	for in, want := range cases {
		if got := a3Num(in); got != want {
			t.Errorf("a3Num(%v) = %s, want %s", in, got, want)
		}
	}
	if got := a3Num(-1e-7); got != "-1e-7" {
		t.Errorf("negative exponent form: %s", got)
	}
	if got := a3Num(negZero()); got != "0" {
		t.Errorf("-0: %s", got)
	}
}

func negZero() float64 { z := 0.0; return -z }

func TestA3Round(t *testing.T) {
	for in, want := range map[float64]float64{2.5: 3, 2.4: 2, 0.5: 1, 10: 10, 7.5: 8} {
		if got := a3Round(in); got != want {
			t.Errorf("a3Round(%v) = %v, want %v", in, got, want)
		}
	}
}

func TestA3Hypot(t *testing.T) {
	if got := a3Hypot([]float64{3, 4, 0, 0}); got != 5 {
		t.Errorf("hypot = %v", got)
	}
}

package main

import (
	"math"
	"testing"
)

func TestOjParseKeepsOrderIntFloatAndNegativeZero(t *testing.T) {
	v, err := ojParse([]byte(`{"b":1,"a":[2.0,-0,"x\u00e9",null,true],"c":{"z":1e-05}}`))
	if err != nil {
		t.Fatal(err)
	}
	o := v.(*omap)
	if o.keys[0] != "b" || o.keys[1] != "a" || o.keys[2] != "c" {
		t.Fatalf("order %v", o.keys)
	}
	l := ojList(ojGet(o, "a"))
	if _, ok := l[0].(float64); !ok {
		t.Fatalf("2.0 must stay a float, got %T", l[0])
	}
	if f, ok := l[1].(float64); !ok || !math.Signbit(f) {
		t.Fatalf("-0 must be a negative float zero, got %#v", l[1])
	}
	if l[2] != "x\u00e9" || l[3] != nil || l[4] != true {
		t.Fatalf("values %#v", l)
	}
	if _, ok := ojGet(ojGet(o, "c"), "z").(float64); !ok {
		t.Fatal("1e-05 must be a float")
	}
}

func TestHalfFloatMatchesStructPackE(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want uint16
	}{{1, 0x3c00}, {-2, 0xc000}, {0.5, 0x3800}, {65504, 0x7bff}, {0, 0}, {5.960464477539063e-08, 1}, {0.333251953125, 0x3555}, {1.0009765625, 0x3c01}, {1.00048828125, 0x3c00}} {
		if got := f64ToHalf(c.in); got != c.want {
			t.Errorf("f64ToHalf(%v) = %#x, want %#x", c.in, got, c.want)
		}
	}
}

func TestPySumIsCompensated(t *testing.T) {
	// sum([1e16, 1.0, -1e16]) is 1.0 in Python 3.12+ (a plain left-to-right sum gives 0.0)
	if got := pySum(1e16, 1.0, -1e16); got != 1.0 {
		t.Fatalf("got %v", got)
	}
}

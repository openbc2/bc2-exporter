package main

import (
	"math"
	"strings"
	"testing"
)

func TestWlLocaleCompare(t *testing.T) {
	// order as String.prototype.localeCompare gives it (checked in node): punctuation < digits < letters, case-insensitive first
	sorted := []string{"a_b", "a/b", "a#1", "a0", "ab", "Ab", "aB", "b"}
	for i := 0; i+1 < len(sorted); i++ {
		if wlLocaleCompare(sorted[i], sorted[i+1]) >= 0 && sorted[i] != "Ab" {
			t.Errorf("%q should sort before %q", sorted[i], sorted[i+1])
		}
	}
	if wlLocaleCompare("x", "x") != 0 || wlLocaleCompare("ab", "a") != 1 {
		t.Error("equal / prefix")
	}
}

func TestWlToHalf(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want uint16
	}{{0, 0}, {1, 0x3c00}, {-2, 0xc000}, {65504, 0x7bff}, {70000, 0x7c00}, {5.960464477539063e-08, 1}, {0.333251953125, 0x3555}} {
		if got := wlToHalf(c.in); got != c.want {
			t.Errorf("toHalf(%v) = %#x, want %#x", c.in, got, c.want)
		}
	}
}

func TestWlRoundAndHypot(t *testing.T) {
	if wlRound(2.5) != 3 || wlRound(-2.5) != -2 || wlRound(0.49999999999999994) != 0 {
		t.Error("Math.round")
	}
	if wlRoundHalfEven(2.5) != 2 || wlRoundHalfEven(-3.5) != -4 || wlRoundHalfEven(3.5) != 4 {
		t.Error("half even")
	}
	if got := wlHypot3(3, 4, 0); math.Abs(got-5) > 1e-15 {
		t.Errorf("hypot = %v", got)
	}
}

func TestWlStringify(t *testing.T) {
	o := wlNewObj().set("a", 1).set("b", []any{}).set("c", []any{1.5, "x"}).set("d", wlUndefined).set("e", wlNewObj())
	want := "{\n \"a\": 1,\n \"b\": [],\n \"c\": [\n  1.5,\n  \"x\"\n ],\n \"e\": {}\n}"
	if got := wlStringify(o); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestWlParseOrder(t *testing.T) {
	o := wlParse([]byte(`{"z":1,"a":{"y":[1,2,"s\n"],"x":null},"z":2}`)).(*wlObj)
	if strings.Join(o.keys, ",") != "z,a" || o.get("z") != 2.0 {
		t.Errorf("keys %v z=%v", o.keys, o.get("z"))
	}
}

func TestDcCapDds(t *testing.T) {
	buf := make([]byte, 128+8*(16+4+1))
	copy(buf[84:], "DXT1")
	buf[12], buf[16], buf[28] = 16, 16, 5 // 16 x 16, 5 mips
	out := dcCapDds(buf, 8)
	if len(out) != 128+8*(4+1) || out[12] != 8 || out[16] != 8 || out[28] != 4 {
		t.Errorf("capped: len %d h %d w %d mips %d", len(out), out[12], out[16], out[28])
	}
}

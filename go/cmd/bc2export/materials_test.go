package main

import (
	"math"
	"testing"
)

func TestCounterMostCommon(t *testing.T) {
	c := newCounter()
	for _, k := range []string{"b", "a", "a", "c", "b", "d"} {
		c.add(k)
	}
	got := c.mostCommon()
	want := []string{"b", "a", "c", "d"} // ties keep insertion order
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%v", got)
		}
	}
}

func TestCleanFloatAndKey(t *testing.T) {
	if cleanFloat(float32(math.NaN())) != "NaN" || cleanFloat(float32(math.Inf(-1))) != "-Inf" {
		t.Fatal("non-finite")
	}
	if v := cleanFloat(0.1).(float64); v != 0.100000001 {
		t.Fatalf("%v", v)
	}
	if valueKey([]any{0.0}) != valueKey([]any{math.Copysign(0, -1)}) {
		t.Fatal("-0 and 0 must share a key")
	}
}

func TestMatchLabel(t *testing.T) {
	labels := []label{{name: "Metal", shader: "a"}, {name: "Metal_Lod1", shader: "b"}, {name: nil}}
	i, left := matchLabel("ruin_Metal_Lod1_ZOnly", labels)
	if i != 1 || left != "ZOnly" {
		t.Fatalf("%d %q", i, left)
	}
	if i, _ := matchLabel("xMetal", labels); i != -1 {
		t.Fatal("needs a word boundary")
	}
}

func TestSafeRelAndPartition(t *testing.T) {
	if refPartition("a/b/c") != "a/b" || refPartition("abc") != "" || refGUID("a/b") != "b" {
		t.Fatal("ref helpers")
	}
}

package main

import "testing"

func TestMaStringify(t *testing.T) {
	got := maStringify(maObj{{"a", []any{1, 0.5}}, {"b", maObj{}}, {"c", []any{}}, {"d", nil}})
	want := "{\n \"a\": [\n  1,\n  0.5\n ],\n \"b\": {},\n \"c\": [],\n \"d\": null\n}"
	if got != want {
		t.Fatalf("got %q", got)
	}
	if v := maR6(float64(float32(0.001))); v != 0.001 {
		t.Fatalf("r6 %v", v)
	}
	if maToHalf(1) != 0x3c00 || maToHalf(-0.5) != 0xb800 || maFromHalf(0x3c00) != 1 {
		t.Fatal("half")
	}
}

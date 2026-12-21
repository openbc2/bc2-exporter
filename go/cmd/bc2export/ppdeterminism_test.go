package main

import (
	"strings"
	"testing"
)

// TestPPTranslateDeterministic: an if / else that changes several registers is merged with cmp temps; the emitted text must not depend on Go map order.
func TestPPTranslateDeterministic(t *testing.T) {
	text := strings.Join([]string{
		"ps_3_0",
		"def c0, 0.5, 2, 3, 4",
		"dcl_texcoord0 v0",
		"mov r0, v0",
		"mov r1, c0",
		"mov r2, c0.yxwz",
		"mov r3, v0.wzyx",
		"if_ge v0.x, c0.x",
		"  mul r0, r0, c0.y",
		"  add r1, r1, v0",
		"  mad r2, r2, c0.z, v0",
		"  mov r3, c0.w",
		"else",
		"  add r0, r0, c0.z",
		"  mul r1, r1, v0.y",
		"  mov r2, r0",
		"  mul r3, r3, c0.w",
		"endif",
		"add oC0, r0, r1",
		"add oC1, r2, r3",
	}, "\n")
	first := ""
	for i := 0; i < 30; i++ {
		tr, err := ppTranslate(text, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := strings.Join(tr.stmts, "\n")
		if !strings.Contains(got, "cmp(") {
			t.Fatalf("no cmp merge emitted, test is void:\n%s", got)
		}
		if i == 0 {
			first = got
		} else if got != first {
			t.Fatalf("run %d differs from run 0:\n%s\n---\n%s", i, first, got)
		}
	}
}

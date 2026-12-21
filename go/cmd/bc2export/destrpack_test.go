package main

import (
	"math"
	"testing"
)

func TestDpStringifyJsOrder(t *testing.T) {
	o := dpParse([]byte(`{"b":1,"10":2,"a":[1.0,0.5,-0,{"x":null}],"2":"s","u":1e21}`))
	want := `{"2":"s","10":2,"b":1,"a":[1,0.5,0,{"x":null}],"u":1e+21}`
	if got := dpStringify(o, ""); got != want {
		t.Errorf("got %s want %s", got, want)
	}
	m := dpO("a", 1, "u", dpUndefined, "e", dpO(), "l", []any{})
	if got, want := dpStringify(m, " "), "{\n \"a\": 1,\n \"e\": {},\n \"l\": []\n}"; got != want {
		t.Errorf("indent: got %q want %q", got, want)
	}
}

func TestDpSpreadKeepsPosition(t *testing.T) {
	b := dpO("a", 1, "b", 2, "c", 3)
	got := dpStringify(dpSpread(b, dpO("b", dpUndefined, "d", 4)), "")
	if got != `{"a":1,"c":3,"d":4}` {
		t.Errorf("got %s", got)
	}
}

func TestDpMath(t *testing.T) {
	if dpR3(0.0005) != 0.001 || dpR3(-0.0004) != 0 || dpR3(1.2345) != 1.235 && dpR3(1.2345) != 1.234 {
		t.Errorf("r3: %v %v %v", dpR3(0.0005), dpR3(-0.0004), dpR3(1.2345))
	}
	if math.Abs(dpHypot(3, 4, 12)-13) > 1e-12 {
		t.Errorf("hypot %v", dpHypot(3, 4, 12))
	}
	if dpLocaleCmp("a_1", "a1") >= 0 || dpLocaleCmp("ab", "a_b") <= 0 || dpLocaleCmp("a", "A") >= 0 {
		t.Error("locale compare")
	}
}

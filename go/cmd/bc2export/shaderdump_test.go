package main

import "testing"

func TestShaderDumpFormatting(t *testing.T) {
	for _, c := range []struct {
		got, want string
	}{
		{g9(0.5), "0.5"}, {g9(1), "1"}, {g9(1e9), "1e+09"}, {g9(-0.0001234), "-0.0001234"}, {g9(1e-5), "1e-05"},
		{pyRepr("a'b"), `"a'b"`}, {pyRepr("ab"), "'ab'"}, {pyStrList([]string{"x", "y"}), "['x', 'y']"}, {pyIntList(nil), "[]"},
		{sdSafeName("A/B c", [16]byte{0xde, 0xad, 0xbe, 0xef}), "A__B_c__deadbeef"},
		{sdVariant("m/Shaders/Standard"), "Standard"},
		{hexSp([]byte{0, 1, 0xff}), "00 01 ff"},
	} {
		if c.got != c.want {
			t.Errorf("got %q want %q", c.got, c.want)
		}
	}
}

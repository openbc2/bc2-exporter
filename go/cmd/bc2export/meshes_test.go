package main

import "testing"

func TestBarePartName(t *testing.T) {
	cases := map[string]string{
		"export|lod0|Wall_A":  "wall_a",
		"Wall_B":              "wall_b",
		"x|y|Door":            "door",
		"a|lod12|b|lod3|Part": "part",
	}
	for in, want := range cases {
		if got := barePartName(in); got != want {
			t.Errorf("barePartName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCategory(t *testing.T) {
	cases := []struct {
		row  placeRow
		mt   int
		want string
	}{
		{placeRow{name: "Objects/InvWall_01", source: "reference"}, 2, "invisible"},
		{placeRow{name: "Objects/BackdropHill", source: "reference"}, 2, "backdrop"},
		{placeRow{name: "x", source: "ForestEntityData"}, 2, "vegetation"},
		{placeRow{name: "x", source: "reference"}, 4, "vegetation"},
		{placeRow{name: "Objects/House", source: "reference"}, 2, "objects"},
	}
	for _, c := range cases {
		if got := category(c.row, c.mt); got != c.want {
			t.Errorf("category(%+v, %d) = %s, want %s", c.row, c.mt, got, c.want)
		}
	}
}

func TestHealthFloat(t *testing.T) {
	n := &jnode{Width: 4, Count: 1, BeHex: "42c80000"}
	if v, ok := firstFloat(n); !ok || v != 100 {
		t.Errorf("firstFloat = %v %v", v, ok)
	}
}

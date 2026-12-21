package main

import (
	"math"
	"testing"
)

func TestWeaponsOrderedJSON(t *testing.T) {
	v, err := parseOrdered([]byte(`{"b":1,"a":[1.0,2,"xé",null,true],"c":{"z":1e3}}`))
	if err != nil {
		t.Fatal(err)
	}
	o := v.(*omap)
	if o.keys[0] != "b" || o.keys[1] != "a" {
		t.Fatalf("order %v", o.keys)
	}
	if got := string(weaponsJSONDump(v)); got != `{"b":1,"a":[1.0,2,"x` + `\` + `u00e9",null,true],"c":{"z":1000.0}}` {
		t.Fatalf("got %q", got)
	}
}

func TestWeaponsHalf(t *testing.T) {
	for _, c := range []struct {
		v float64
		h uint16
	}{{0, 0}, {1, 0x3c00}, {-2, 0xc000}, {0.5, 0x3800}, {65504, 0x7bff}, {6.103515625e-05, 0x0400}, {5.960464477539063e-08, 0x0001}, {0.333251953125, 0x3555}, {1.0009765625, 0x3c01}} {
		if got := wHalf(c.v); got != c.h {
			t.Errorf("half(%v) = %#x, want %#x", c.v, got, c.h)
		}
	}
}

func TestWeaponsQuaternion(t *testing.T) {
	m := wQuatMatrix([]float64{1, 2, 3}, []float64{0, 0, 0, 1})
	if m != (wMat{{1, 0, 0, 1}, {0, 1, 0, 2}, {0, 0, 1, 3}, {0, 0, 0, 1}}) {
		t.Fatalf("matrix %v", m)
	}
	q := wQuaternionOf(wQuatMatrix([]float64{0, 0, 0}, []float64{0, math.Sqrt(0.5), 0, math.Sqrt(0.5)}))
	if q[1] != pyRound(math.Sqrt(0.5), 6) || q[3] != q[1] {
		t.Fatalf("quaternion %v", q)
	}
	inv := wRigidInverse(wQuatMatrix([]float64{1, 2, 3}, []float64{0, math.Sqrt(0.5), 0, math.Sqrt(0.5)}))
	back := wmul(inv, wQuatMatrix([]float64{1, 2, 3}, []float64{0, math.Sqrt(0.5), 0, math.Sqrt(0.5)}))
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			want := 0.0
			if r == c {
				want = 1
			}
			if math.Abs(back[r][c]-want) > 1e-12 {
				t.Fatalf("inverse %v", back)
			}
		}
	}
}

func TestWeaponsMapKeys(t *testing.T) {
	inst := map[string][]wInstance{
		"M16":  {{file: "A/M16.dbx.json", refs: []string{"objects/m16_mesh3p"}, class: "wcAssault", hasClass: true, animBase: "wabsRif"}, {file: "A/M16_Kobra.dbx.json", refs: []string{"objects/other"}}},
		"C4":   {{file: "C/C4.dbx.json", refs: []string{"objects/c4_mesh3p"}, class: "wcC4", hasClass: true}},
		"Many": {{file: "B/B.dbx.json", refs: []string{"x", "y"}}},
	}
	paths := map[string]string{"objects/m16_mesh3p": "Objects/M16_Mesh3p", "objects/c4_mesh3p": "Objects/C4_Mesh3p"}
	got := wMapKeys([]string{"C4", "M16", "Many", "None"}, inst, paths)
	if got["M16"].mesh != "Objects/M16_Mesh3p" || got["M16"].variants != 1 {
		t.Fatalf("M16 %+v", got["M16"])
	}
	if got["C4"].reason != "gadget class wcC4, mesh C4_Mesh3p not drawn" || got["Many"].reason != "2 different Meshes3p across 1 main DBX instances" || got["None"].reason != "no weapon DBX with this Name" {
		t.Fatalf("reasons %+v %+v %+v", got["C4"], got["Many"], got["None"])
	}
}

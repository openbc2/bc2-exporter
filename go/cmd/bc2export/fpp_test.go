package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFppJSONLikePython(t *testing.T) {
	got := string(fppJSON(map[string]any{"b": []float64{1, 0.5, 1e-5}, "a": []any{}, "c": map[string]any{"z": 1, "y": "xé"}, "d": nil}))
	want := "{\n  \"a\": [],\n  \"b\": [\n    1.0,\n    0.5,\n    1e-05\n  ],\n  \"c\": {\n    \"y\": \"x\\u00e9\",\n    \"z\": 1\n  },\n  \"d\": null\n}\n"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestFppSampleDegree2(t *testing.T) {
	c := &fppCurve{dim: 1, deg: 2, knots: []float64{0, 1, 2, 3}, controls: []float64{0, 1, 4, 9}}
	if v := fppSample(c, -10, nil, nil); v[0] != 0 {
		t.Fatalf("low clamp %v", v)
	}
	if v := fppSample(c, 10, nil, nil); v[0] != 9 {
		t.Fatalf("high clamp %v", v)
	}
	if v := fppSample(c, 1.5, nil, nil); math.Abs(v[0]-1.25) > 1e-12 {
		t.Fatalf("mid %v", v)
	}
	if v := fppSample(&fppCurve{ident: true}, 0, []float64{9}, []float64{1}); v[0] != 1 {
		t.Fatalf("identity %v", v)
	}
	if v := fppSample(nil, 0, []float64{9}, []float64{1}); v[0] != 9 {
		t.Fatalf("absent %v", v)
	}
}

func TestFppHname(t *testing.T) {
	if fppHname("") != 5381 || fppHname("A") != (5381*33)^'a' {
		t.Fatal("hash")
	}
}

func TestFppHandSpecs(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	pin := `{"x_rif":{"archive":{"path":"$WEAPON_DIR/x_rif-00.fbrb","bytes":1,"sha256":"00","payloadTotal":2},"dbxPins":[{"path":"$EXPORT/dbx/Objects/Weapons/Handheld/X/X_Mesh.dbx.json"},{"path":"$EXPORT/dbx/Objects/Weapons/Handheld/X/X_Firing.dbx.json"}],"clipDir":"Animations/X/1P/","clips":[["1P_Idle1","1P_Idle1"]],"maxFrames":600}}`
	if err := os.WriteFile(filepath.Join(dir, "scripts", "fpp-weapon-pins.json"), []byte(pin), 0o644); err != nil {
		t.Fatal(err)
	}
	specs, ids, err := loadFppSpecs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 13 || specs["ru_lmg_pkm"] == nil || specs["knife"] == nil || specs["knife"].MeshGlb == nil || specs["knife"].glbStem() != "Objects/Weapons/Handheld/Knife/Knife_Mesh" {
		t.Fatalf("hand table: %d ids", len(ids))
	}
	x := specs["x_rif"]
	if x.archiveName() != "x_rif-00.fbrb" || x.firingDbx() != "Objects/Weapons/Handheld/X/X_Firing.dbx" || x.outDir() != "common/fpp/x_rif" {
		t.Fatalf("pin spec %+v", x)
	}
	if got := fppClipNames(x); len(got) != 1 || got[0] != "Animations/X/1P/1P_Idle1.res" {
		t.Fatalf("clip names %v", got)
	}
	if _, err := fppSelect(specs, ids, "nope"); err == nil {
		t.Fatal("unknown weapon accepted")
	}
	s := &fppSpec{ID: "a_scoped", ClipsOnly: true}
	if s.outDir() != "common/fpp-optics/scoped/a" || !strings.HasSuffix(s.provName(), "-scoped-a.md") {
		t.Fatal("scoped paths")
	}
}

// The PKM base pack is built by default (fpp without --weapon, the fpp-go step of player), from the embedded tables.
func TestFppDefaultHasPkm(t *testing.T) {
	specs, _, err := loadFppSpecs("")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := fppDefaultIDs("", specs)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, id := range ids {
		if id == "ru_lmg_pkm" || id == "ru_lmg_pkm_scoped" {
			n++
		}
	}
	w := specs["ru_lmg_pkm"]
	if n != 2 || w.outDir() != "common/fpp/ru_lmg_pkm" || w.archiveName() != "ru_lmg_pkm-00.fbrb" || w.firingDbx() != "Objects/Weapons/Handheld/RU_lmg_PKM/RU_lmg_PKM_Firing.dbx" || len(w.Clips) != 11 {
		t.Fatalf("PKM in the default list %d times, spec %+v", n, w)
	}
}

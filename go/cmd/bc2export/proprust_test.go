package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPropRustMatchesJSTable builds arica dynamic-props.json from the game archives and the collision pack of BC2_RUST_DATA and
// compares it with the JS hand tables it replaces: PROP_DATA of the earlier browser prototype (key = Havok asset
// name without _havok) and PROP_IMPULSE_ABSORPTION = 0.1 of client/props-blasts.js:18 (every prop material).
// 2026-12-06: the 12 rows and the 0.1 all match; the export adds the blue / red bottle crate blueprints (same asset, same numbers).
func TestPropRustMatchesJSTable(t *testing.T) {
	out := os.Getenv("BC2_RUST_DATA")
	if out == "" {
		t.Skip("BC2_RUST_DATA not set")
	}
	if _, err := os.Stat(filepath.Join(out, "arica", "collision-pack.bin")); err != nil {
		t.Skip("no arica collision pack in BC2_RUST_DATA")
	}
	game, _, err := findGame("")
	if err != nil {
		t.Skip("game folder not found")
	}
	a, err := newAudioCtx(game, "arica", out)
	if err != nil {
		t.Fatal(err)
	}
	files, err := buildPropRust(a)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Blueprints []struct {
			Asset       string  `json:"asset"`
			Material    *string `json:"material"`
			Mass        float64 `json:"mass"`
			Friction    float64 `json:"friction"`
			Restitution float64 `json:"restitution"`
			Placed      int     `json:"placed"`
		} `json:"blueprints"`
		ImpulseAbsorption map[string]float64 `json:"impulseAbsorption"`
	}
	if err := json.Unmarshal(files[0].data, &doc); err != nil {
		t.Fatal(err)
	}
	js := map[string][3]float64{ // PROP_DATA: mass, friction, restitution
		"roadconeplastic_t01v01":           {10, 1, 0.5},
		"oildrumcementfilled_t01v01_br_dy": {40, -1, -1},
		"oildrumempty_t01v01_br_dy":        {20, 4, -1},
		"military_chair":                   {100, -1, -1},
		"military_table_60x80":             {50, -1, -1},
		"pallet_t01v01_br_dy":              {20, 0.5, 0.5},
		"gardenchair":                      {100, -1, -1},
		"gardentable":                      {150, -1, -1},
		"bottlecrate":                      {10, 1, 0.1},
		"box_medium":                       {10, 1, 0.5},
		"tire":                             {15, 1, 0.5},
		"pileplanks_t02v01_br":             {-1, -1, -1},
	}
	seen := map[string]bool{}
	placed := 0
	for _, b := range doc.Blueprints {
		parts := strings.Split(b.Asset, "/")
		key := strings.TrimSuffix(parts[len(parts)-1], "_havok")
		want, ok := js[key]
		if !ok {
			t.Logf("not in the JS table: %s", key)
			continue
		}
		if !seen[key] {
			placed += b.Placed
		}
		seen[key] = true
		got := [3]float64{b.Mass, b.Friction, b.Restitution}
		if got != want {
			t.Errorf("%s: export %v, JS PROP_DATA %v", key, got, want)
		}
		if b.Material == nil {
			t.Errorf("%s: no entity material", key)
			continue
		}
		if v, ok := doc.ImpulseAbsorption[*b.Material]; !ok || v != 0.1 {
			t.Errorf("%s: material %s absorption %v (JS 0.1)", key, *b.Material, v)
		}
	}
	for key := range js {
		if !seen[key] {
			t.Errorf("JS PROP_DATA row %s not exported", key)
		}
	}
	if placed != 312 {
		t.Errorf("%d Dynamic placements (JS: 312)", placed)
	}
}

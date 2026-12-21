package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Counts of the gadget pack: BC2_GADGET_DATA=<data root> go test -run TestGadgetPack -v ./cmd/bc2export (skipped without it).
func TestGadgetPack(t *testing.T) {
	root := os.Getenv("BC2_GADGET_DATA")
	if root == "" {
		t.Skip("BC2_GADGET_DATA not set")
	}
	var g struct {
		Gadgets map[string]struct {
			Weapon     map[string]any `json:"weapon"`
			Projectile map[string]any `json:"projectile"`
			Explosion  map[string]any `json:"explosion"`
		} `json:"gadgets"`
	}
	raw, err := os.ReadFile(filepath.Join(root, "common", "gadgets", "gadgets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Gadgets) != 9 {
		t.Fatalf("gadgets = %d, want 9", len(g.Gadgets))
	}
	c4 := g.Gadgets["c4"].Explosion
	if c4["BlastDamage"] != 290.0 || c4["InnerBlastRadius"] != 0.5 || c4["BlastRadius"] != 8.0 || c4["Material"] != "C4_explosion" {
		t.Fatalf("c4 explosion %v", c4)
	}
	if m := g.Gadgets["mortarstrike"].Explosion; m["BlastDamage"] != 200.0 || m["BlastRadius"] != 6.0 || m["Material"] != "MortarStrike_explosion" {
		t.Fatalf("mortar explosion %v", m)
	}
	var w struct {
		Weapons map[string]json.RawMessage `json:"weapons"`
		Gadgets map[string]struct {
			Firing map[string]any `json:"firing"`
			Weapon struct {
				States []any `json:"states"`
			} `json:"weapon"`
		} `json:"gadgets"`
		Spec []struct {
			Targets []string `json:"specializationWeapons"`
		} `json:"specializationWeapons"`
	}
	raw, err = os.ReadFile(filepath.Join(root, "common", "fx", "weapons.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	if len(w.Weapons) != 46 || len(w.Gadgets) != 9 {
		t.Fatalf("weapons %d gadgets %d", len(w.Weapons), len(w.Gadgets))
	}
	if n := len(w.Gadgets["c4"].Weapon.States); n != 2 {
		t.Fatalf("c4 states = %d", n)
	}
	if lt := w.Gadgets["c4"].Firing["fireLogic"].(map[string]any)["FireLogicType"]; lt != "fltDetonatedFiring" {
		t.Fatalf("c4 FireLogicType %v", lt)
	}
	c4rows := 0
	for _, s := range w.Spec {
		for _, x := range s.Targets {
			if x == "Objects/Weapons/Handheld/C4_Explosives/C4_Explosives" {
				c4rows++
			}
		}
	}
	if c4rows != 23 {
		t.Fatalf("specialization rows naming C4 = %d, want 23", c4rows)
	}
}

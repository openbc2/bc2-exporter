package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Destruction E2: the counts of re:S0724 for MP_006CQ. Needs the written file: BC2_DESTRUCTION (the <data root>/arica/destruction folder),
// default ../../../../bc2-rust-data/arica/destruction; skipped when there is none.
func TestCollapseAreasCounts(t *testing.T) {
	dir := os.Getenv("BC2_DESTRUCTION")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "..", "bc2-rust-data", "arica", "destruction")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "collapse-areas.json"))
	if err != nil {
		t.Skipf("no collapse-areas.json: %v", err)
	}
	var doc carDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	damage := map[string]int{}
	clear := map[string]int{}
	for _, p := range doc.Buildings {
		kind := strings.TrimSuffix(p.Asset[strings.LastIndex(p.Asset, "/")+1:], "_havok")
		for _, c := range p.Connections {
			if c.DamageArea != nil {
				damage[kind]++
				want := 10000.0
				if kind == "guardtower" {
					want = 200
				}
				if c.DamageArea.DamagePerSecond != want || c.DamageArea.DamageTime != 3 || c.DamageArea.Delay != 0 || !c.DamageArea.RunOnce {
					t.Errorf("%s: damage area %+v", kind, c.DamageArea)
				}
			}
			if c.ClearArea != nil {
				clear[kind]++
			}
		}
	}
	// onDestroyed -> Destroy edges of the level (pole -> cable note): 58 joined to pack instances, 46 of them into the 23 wires
	if len(doc.DestroyEdges) != 58 {
		t.Errorf("destroy edges: %d, want 58", len(doc.DestroyEdges))
	}
	// StaticModelTrigger.OnTrigger -> Destroy: four house walls, five shop signs
	if len(doc.PartDestroyEdges) != 5 {
		t.Errorf("part destroy edges: %d, want 5", len(doc.PartDestroyEdges))
	}
	for _, e := range doc.PartDestroyEdges {
		if !strings.HasPrefix(e.SourceLabel, "House_") || !strings.HasPrefix(strings.ToLower(e.TargetLabel), "storesign02") {
			t.Errorf("part destroy edge %+v", e)
		}
	}
	wires := map[int]bool{}
	wireEdges := 0
	for _, e := range doc.DestroyEdges {
		if strings.HasPrefix(e.TargetLabel, "Wire_") {
			wireEdges++
			wires[e.Target] = true
		}
	}
	if wireEdges != 46 || len(wires) != 23 {
		t.Errorf("wire edges %d to %d wires, want 46 to 23", wireEdges, len(wires))
	}
	wantDamage := map[string]int{"house_06_8x8": 7, "house_07_12x12": 8, "ind_factory": 4, "guardtower": 4}
	wantClear := map[string]int{"house_06_8x8": 7, "house_07_12x12": 8, "ind_factory": 2, "guardtower": 4}
	for k, v := range wantDamage {
		if damage[k] != v {
			t.Errorf("damage areas %s: %d, want %d", k, damage[k], v)
		}
		if clear[k] != wantClear[k] {
			t.Errorf("clear areas %s: %d, want %d", k, clear[k], wantClear[k])
		}
	}
}

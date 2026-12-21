package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The 57 particle effects of arica/destruction/parts.json (state effects + effectComponents) resolve into effects.json;
// 16 names are sound templates and are skipped. Needs the fx pack and the destruction pack of bc2-rust-data (BC2_FX_PACK /
// BC2_DESTRUCTION_PACK override the defaults); the pack checks are skipped when there is none.
func TestDestructionEffectsResolve(t *testing.T) {
	if len(fxDestructionEffects) != 57 || len(fxDestructionSkipped) != 16 {
		t.Fatalf("lists: %d effects, %d skipped, want 57 / 16", len(fxDestructionEffects), len(fxDestructionSkipped))
	}
	root := filepath.Join("..", "..", "..", "..", "bc2-rust-data")
	fxDir := os.Getenv("BC2_FX_PACK")
	if fxDir == "" {
		fxDir = filepath.Join(root, "common", "fx")
	}
	dDir := os.Getenv("BC2_DESTRUCTION_PACK")
	if dDir == "" {
		dDir = filepath.Join(root, "arica", "destruction")
	}
	rawFx, err := os.ReadFile(filepath.Join(fxDir, "effects.json"))
	if err != nil {
		t.Skipf("no fx pack: %v", err)
	}
	rawParts, err := os.ReadFile(filepath.Join(dDir, "parts.json"))
	if err != nil {
		t.Skipf("no destruction pack: %v", err)
	}
	var fx struct {
		Effects map[string]struct {
			Emitters []json.RawMessage `json:"emitters"`
		} `json:"effects"`
	}
	if err := json.Unmarshal(rawFx, &fx); err != nil {
		t.Fatal(err)
	}
	var parts struct {
		Effects map[string]json.RawMessage `json:"effects"`
	}
	if err := json.Unmarshal(rawParts, &parts); err != nil {
		t.Fatal(err)
	}
	skipped := map[string]bool{}
	for _, n := range fxDestructionSkipped {
		skipped[n] = true
	}
	want := map[string]bool{}
	for _, p := range fxDestructionEffects {
		want[p[strings.LastIndex(p, "/")+1:]] = true
	}
	for name := range parts.Effects {
		if !skipped[name] && !want[name] {
			t.Errorf("parts.json names %s: not in fxDestructionEffects and not skipped", name)
		}
	}
	for name := range want {
		if _, ok := parts.Effects[name]; !ok {
			t.Errorf("%s is in fxDestructionEffects but parts.json does not name it", name)
		}
		e, ok := fx.Effects[name]
		if !ok {
			t.Errorf("%s: not in effects.json", name)
		} else if len(e.Emitters) == 0 {
			t.Errorf("%s: no emitters", name)
		}
	}
}

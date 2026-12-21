package main

import (
	"strings"
	"testing"
)

// The embedded weapons/*.json serve every reader when --repo is absent.
func TestEmbeddedWeaponTables(t *testing.T) {
	specs, ids, err := loadFppSpecs("")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) < 60 || specs["bu_smg_ump"] == nil || specs["knife"] == nil {
		t.Fatalf("%d specs", len(ids))
	}
	def, err := fppDefaultIDs("", specs)
	if err != nil || len(def) < 40 {
		t.Fatalf("default ids: %d %v", len(def), err)
	}
	tex, err := fppTextureList("")
	if err != nil || len(tex) == 0 || !strings.HasPrefix(tex[0], "Textures/") || strings.Contains(tex[0], " ") {
		t.Fatalf("texture list: %v %v", tex, err)
	}
	ws, err := a3LoadWeapons("")
	if err != nil || ws == nil {
		t.Fatalf("anim3p weapons: %v", err)
	}
	if _, err := weaponsFile(t.TempDir(), "weapon-manifest.json"); err == nil {
		t.Fatal("a --repo without the file must be an error, not a silent fallback")
	}
}

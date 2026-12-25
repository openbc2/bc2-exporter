package main

import (
	"encoding/json"
	"strings"
	"testing"

	"bc2export/internal/fbrb"
)

// A weapon whose sight archive holds zoom clips of its own (Animations/Weapons/Handheld/<W>_Scoped/1P/) needs a zoom-clip
// set in the default fpp list: without it the sight stays at the iron-sight pose and its reticle program draws nothing.
// The archive's content decides, not its name (M16A2 has a _scoped archive with only the base clips).
func TestFppSightArchivesHaveZoomClipSets(t *testing.T) {
	game, _, err := findGame("")
	if err != nil {
		t.Skip("game folder not found")
	}
	specs, _, err := loadFppSpecs("")
	if err != nil {
		t.Fatal(err)
	}
	ids, err := fppDefaultIDs("", specs)
	if err != nil {
		t.Fatal(err)
	}
	built := map[string]bool{}
	for _, id := range ids {
		built[id] = true
	}
	raw, err := weaponsFile("", "weapon-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		Weapons []struct {
			ID string `json:"id"`
		} `json:"weapons"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	read := 0
	for _, w := range manifest.Weapons {
		for _, suffix := range []string{"_scope-00.fbrb", "_scoped-00.fbrb"} {
			path, err := fppArchivePath(game, w.ID+suffix)
			if err != nil {
				continue // the weapon has no sight archive of this name
			}
			arc, err := fbrb.Open(path)
			if err != nil {
				t.Fatalf("%s: %v", w.ID+suffix, err)
			}
			read++
			for i := range arc.Entries {
				e := &arc.Entries[i]
				name := strings.ToLower(e.Name)
				if !e.Live() || !strings.HasPrefix(name, "animations/weapons/handheld/") || !strings.Contains(name, "_scoped/1p/") {
					continue
				}
				if !built[w.ID+"_scoped"] {
					t.Errorf("%s holds %s, but %s_scoped is not in the default fpp list", w.ID+suffix, e.Name, w.ID)
				}
				break
			}
		}
	}
	if read == 0 {
		t.Fatal("no sight archive found in the game folder")
	}
}

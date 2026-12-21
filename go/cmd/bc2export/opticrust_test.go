package main

import (
	"encoding/json"
	"testing"
)

func TestOpticRustMG36Scope(t *testing.T) {
	game, _, err := findGame("")
	if err != nil {
		t.Skip("game folder not found")
	}
	a, err := newAudioCtx(game, "arica", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files, err := buildOpticRust(a)
	if err != nil {
		t.Fatal(err)
	}
	type zoomLevel struct {
		FieldOfView         float64
		TransitionTime      float64
		FovTransitionTime   float64
		LookSpeedMultiplier float64
		RecoilMultiplier    float64
	}
	type sight struct {
		DBX           string
		ZoomRenderFov float64
		MeshZoom1p    string
		HiddenBones   []string
		Firing        struct {
			Aiming struct {
				ZoomLevels []zoomLevel
			}
		}
	}
	var doc struct {
		Weapons map[string]map[string]sight
	}
	if err := json.Unmarshal(files[0].data, &doc); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for weapon, sights := range doc.Weapons {
		for kind := range sights {
			counts[kind]++
			if kind == "scope" && weapon != "bu_lmg_mg36" {
				t.Errorf("unexpected built-in scope for %s", weapon)
			}
		}
	}
	if len(counts) != 3 || counts["kobra"] != 30 || counts["acog"] != 29 || counts["scope"] != 1 {
		t.Errorf("sight counts = %v, want 30 kobra, 29 acog (Mk14EBR _Scope), 1 scope", counts)
	}
	mg36 := doc.Weapons["bu_lmg_mg36"]
	scope, ok := mg36["scope"]
	if _, hasKobra := mg36["kobra"]; !ok || !hasKobra || len(mg36) != 2 {
		t.Fatal("MG36 should have Kobra and built-in scope variants")
	}
	if scope.DBX != "Objects/Weapons/Handheld/BU_lmg_MG36/BU_lmg_MG36_Scope" ||
		scope.MeshZoom1p != "Objects/Weapons/Handheld/Scope/Scope_Mesh" ||
		scope.ZoomRenderFov != 12 || scope.HiddenBones == nil {
		t.Errorf("unexpected scope fields: dbx=%q meshZoom1p=%q zoomRenderFov=%v hiddenBones=%#v",
			scope.DBX, scope.MeshZoom1p, scope.ZoomRenderFov, scope.HiddenBones)
	}
	levels := scope.Firing.Aiming.ZoomLevels
	if len(levels) == 0 {
		t.Fatal("MG36 scope has no zoom levels")
	}
	want := zoomLevel{FieldOfView: 17, TransitionTime: 0.175, FovTransitionTime: 0.175, LookSpeedMultiplier: 0.15, RecoilMultiplier: 0.4}
	if got := levels[len(levels)-1]; got != want {
		t.Errorf("MG36 scope ADS = %+v, want %+v", got, want)
	}
}

// The gadgets' 1P weapon pass FOVs (weapons.json gadgets.<id>.weapon.renderFov / zoomRenderFov, the same dbx fields optics.json reads per sight).
func TestGadgetRenderFov(t *testing.T) {
	game, _, err := findGame("")
	if err != nil {
		t.Skip("game folder not found")
	}
	a, err := newAudioCtx(game, "arica", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &fxrustRun{a: a, d: newB3Dbx(a)}
	pack, _, err := r.gadgetFiringPack()
	if err != nil {
		t.Fatal(err)
	}
	raw := pyDump(pack, true)
	var gadgets map[string]struct {
		Weapon struct {
			RenderFov     *float64
			ZoomRenderFov *float64
		}
	}
	if err := json.Unmarshal(raw, &gadgets); err != nil {
		t.Fatal(err)
	}
	if len(gadgets) != len(gadgetRows) {
		t.Fatalf("gadgets = %d, want %d", len(gadgets), len(gadgetRows))
	}
	for id, g := range gadgets {
		t.Logf("%s renderFov=%v zoomRenderFov=%v", id, g.Weapon.RenderFov != nil, g.Weapon.ZoomRenderFov != nil)
	}
	m := gadgets["mortarstrike"].Weapon
	if m.RenderFov == nil || *m.RenderFov != 30 || m.ZoomRenderFov == nil || *m.ZoomRenderFov != 10.5 {
		t.Errorf("mortarstrike renderFov / zoomRenderFov = %v / %v, want 30 / 10.5", m.RenderFov, m.ZoomRenderFov)
	}
}

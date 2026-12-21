package main

import (
	"fmt"
	"testing"

	"bc2export/internal/glb"
)

func TestWorldPyHelpers(t *testing.T) {
	if fdiv(-7, 2) != -4 || fdiv(7, 2) != 3 || fdiv(-8, 2) != -4 {
		t.Fatal("fdiv is not floor division")
	}
	// snap(value, step) = (value + step // 2) // step * step
	if snap(-9, 16) != -16 || snap(-1, 16) != 0 || snap(-25, 16) != -32 || snap(8, 16) != 16 {
		t.Fatal("snap")
	}
}

func TestWorldHeightsLattice(t *testing.T) {
	h := &wtHeights{central: make([]uint16, wtCentralRes*wtCentralRes), outer: map[[2]int][]uint16{}}
	for i := range h.central {
		h.central[i] = 100
	}
	if h.at(1024, 1024) != 100 || h.at(-1024, -1024) != 100 {
		t.Fatal("central border repeats the last sample")
	}
	if got := h.metres(0.5, 0.5); got < 1.52 || got > 1.53 {
		t.Fatalf("metres %v", got)
	}
}

func TestWorldDumpIndent1(t *testing.T) {
	o := glb.NewObj("a", 1, "b", []any{1.0, "x\u00e9"}, "c", glb.NewObj(), "d", []any{})
	want := "{\n \"a\": 1,\n \"b\": [\n  1.0,\n  \"x\\u00e9\"\n ],\n \"c\": {},\n \"d\": []\n}"
	if got := string(wlDump(o)); got != want {
		t.Fatalf("got %q", got)
	}
}

func TestDbxScalarFloatsStayFloats(t *testing.T) {
	d, _ := decodePy([]byte(`{"count":1,"float32":[300],"int32":[1133903872]}`))
	if v, ok := dbxScalar(d.(map[string]any)).(float64); !ok || v != 300 {
		t.Fatalf("want float 300, got %#v", dbxScalar(d.(map[string]any)))
	}
}

func TestWorldEffectsOasisRow(t *testing.T) {
	defer fxUseLevel("MP_006CQ")
	if err := fxUseLevel("BC1_Oasis_CQ"); err != nil {
		t.Fatal(err)
	}
	var wrecks, bursts []string
	for _, w := range fxWrecks {
		wrecks = append(wrecks, w.k)
	}
	for _, b := range fxBursts {
		bursts = append(bursts, b.k)
	}
	if got := fmt.Sprint(wrecks); got != "[humvee cobra m3a3 bmd3]" {
		t.Fatal("wrecks", got)
	}
	if got := fmt.Sprint(bursts); got != "[grenade c4 mine humvee humvee_wreck cobra cobra_wreck pwc m3a3 m3a3_wreck bmd3 bmd3_wreck]" {
		t.Fatal("bursts", got)
	}
	if len(fxPlacedKinds) != 3 || len(fxPlacedSkipped) != 8 || !fxFromWrecks || len(fxCellSlots) != 0 || fxWater[0] != "pwc" {
		t.Fatal("row")
	}
	if err := fxUseLevel("MP_006CQ"); err != nil || len(fxWrecks) != 2 || len(fxPlacedSkipped) != 0 || fxFromWrecks || len(fxCellSlots) != 6 {
		t.Fatal("Arica row not restored")
	}
	if fxUseLevel("NAM_MP_002CQ") == nil {
		t.Fatal("a level without a hand row must stop fxUseLevel (worldEffects then derives its row)")
	}
}

func TestWorldEffectsMp001Row(t *testing.T) {
	defer fxUseLevel("MP_006CQ")
	if err := fxUseLevel("MP_001"); err != nil {
		t.Fatal(err)
	}
	var wrecks, bursts []string
	for _, w := range fxWrecks {
		wrecks = append(wrecks, w.k)
	}
	for _, b := range fxBursts {
		bursts = append(bursts, b.k)
	}
	if got := fmt.Sprint(wrecks); got != "[m1a2 t90 m3a3 bmd3]" {
		t.Fatal("wrecks", got)
	}
	if got := fmt.Sprint(bursts); got != "[grenade c4 mine m1a2 m1a2_wreck t90 t90_wreck quadbike quadbike_wreck m3a3 m3a3_wreck bmd3 bmd3_wreck]" {
		t.Fatal("bursts", got)
	}
	if len(fxPlacedKinds) != 4 || len(fxPlacedSkipped) != 5 || !fxFromWrecks || !fxTransform16 || fxGameEffects || len(fxWater) != 0 || fxDir != "levels/mp_001" {
		t.Fatal("row")
	}
}

// The name rule of the derived row splits the placed effects of the hand rows (MP_001, Oasis, MP_007, MP_004's smoke) the way the hand lists do.
func TestWorldEffectsDerivedPlacedRule(t *testing.T) {
	for _, r := range []fxRow{fxMp001Row(), fxOasisRow(), fxMp004Row()} {
		var names []string
		for _, n := range append(append([]string{}, r.placedKinds...), r.placedSkipped...) {
			if n != "factorysmoke_01" { // MP_004: a static model, left out because its blueprint is no EffectEntityData (checked on the data)
				names = append(names, n)
			}
		}
		kinds, skipped := fxSplitPlaced(names)
		if fmt.Sprint(kinds) != fmt.Sprint(r.placedKinds) {
			t.Fatal(r.level, "kinds", kinds)
		}
		for _, n := range skipped {
			found := false
			for _, s := range r.placedSkipped {
				found = found || s == n
			}
			if !found {
				t.Fatal(r.level, "skipped", n)
			}
		}
	}
	if k, _ := fxSplitPlaced([]string{"fx_amb_mp07_smokepillar_xxl", "fx_amb_mp07_snowflakes", "fx_amb_mp07_snowstorm_l"}); len(k) != 1 {
		t.Fatal("MP_007", k)
	}
	k, sk := fxSplitPlaced([]string{"fx_amb_bamboobush_fallingleaves_01", "fx_amb_nam_mp02_watermist_still_m", "fx_amb_nam_mp02_tankwreckfire", "fx_amb_nam_mp02_watersplash_xs"})
	if fmt.Sprint(k) != "[fx_amb_nam_mp02_tankwreckfire]" || len(sk) != 3 {
		t.Fatal("NAM", k, sk)
	}
}

func TestWorldTerrainAricaRestored(t *testing.T) {
	wtYPerUnit, wtWaterLevel = 1, 1
	wtTextures = nil
	wtSetArica()
	if wtYPerUnit != 1000.0/65535 || wtWaterLevel != 60.59375 || wtVisualRes != "Terrains/MP_006/MP_006.Visual.res" || len(wtTextures) != 20 {
		t.Fatal("Arica constants not restored")
	}
}

package main

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestProjNum(t *testing.T) {
	if got := projNum(b3FI{f: 1.40129846e-45, i: 1}); got != 1 {
		t.Fatalf("denormal 1 = %v", got)
	}
	if got := projNum(b3FI{f: 7.00649232e-45, i: 5}); got != 5 {
		t.Fatalf("denormal 5 = %v", got)
	}
	if got := projNum(b3FI{f: 0, i: 0}); got != 0.0 {
		t.Fatalf("zero = %v", got)
	}
	if got := projNum(b3FI{f: 0.100000001, i: 1036831949}); got != 0.1 {
		t.Fatalf("0.1 = %v", got)
	}
	if got := projNum(b3FI{f: 0, i: int64(int32(-4194304))}); got != "NaN" { // 0xffc00000
		t.Fatalf("NaN = %v", got)
	}
	if got := projNum(b3FI{f: 0, i: 0x7f800000}); got != "Infinity" {
		t.Fatalf("Infinity = %v", got)
	}
	// a genuine tiny float (1e-35 is a normal float) is not an integer
	tiny := math.Float32bits(1e-35)
	if got := projNum(b3FI{f: 1e-35, i: int64(tiny)}); got != fxRound(1e-35) {
		t.Fatalf("tiny float = %v", got)
	}
}

// A vec4 with a NaN / Inf component keeps the sentinel strings (it was 0 before).
func TestProjValueVectorSentinel(t *testing.T) {
	n := &b3Node{Tag: "complex", Float32: []any{1.5, "NaN", "Inf", "-Inf"}}
	l, _ := projValue(n).([]any)
	if len(l) != 4 || l[0] != 1.5 || l[1] != "NaN" || l[2] != "Infinity" || l[3] != "-Infinity" {
		t.Fatalf("vector = %v", l)
	}
}

// meshes.bin: magic, header length multiple of 4, JSON header, offsets inside the blob, indices of the right size.
func TestProjMeshBin(t *testing.T) {
	m := &rkMesh{pos: []float32{0, 0, 0, 1, 0, 0, 0, 1, 0}, nrm: []float32{0, 0, 1, 0, 0, 1, 0, 0, 1}, uv: []float32{0, 0, 1, 0, 0, 1}, idx: []uint16{0, 1, 2}, subset: "s"}
	pm := &projMesh{key: "tri", stem: "Objects/T", guid: "G", m: m}
	a := projMeshBin([]*projMesh{pm})
	b := projMeshBin([]*projMesh{pm})
	if string(a) != string(b) {
		t.Fatal("meshes.bin is not deterministic")
	}
	if string(a[:8]) != "BC2PMSH1" {
		t.Fatalf("magic %q", a[:8])
	}
	hl := int(binary.LittleEndian.Uint32(a[8:]))
	if hl%4 != 0 || 12+hl > len(a) {
		t.Fatalf("header length %d", hl)
	}
	var h struct {
		Version int `json:"version"`
		Meshes  map[string]struct {
			Vertices, Indices, PositionOffset, NormalOffset, UvOffset, IndexOffset int
		} `json:"meshes"`
	}
	if err := json.Unmarshal(a[12:12+hl], &h); err != nil {
		t.Fatal(err)
	}
	blob := a[12+hl:]
	e := h.Meshes["tri"]
	if h.Version != 1 || e.Vertices != 3 || e.Indices != 3 || e.PositionOffset != 0 || e.NormalOffset != 36 || e.UvOffset != 72 || e.IndexOffset != 96 {
		t.Fatalf("header %+v", h)
	}
	if len(blob) != 104 { // 96 + 6 index bytes padded to 8
		t.Fatalf("blob %d bytes", len(blob))
	}
	if math.Float32frombits(binary.LittleEndian.Uint32(blob[12:])) != 1 || binary.LittleEndian.Uint16(blob[96+4:]) != 2 {
		t.Fatal("blob content")
	}
}

type projWant struct {
	path string
	vals [5]any // hand grenade, 40 mm, RPG-7, M136, Carl Gustaf; nil = "-" in the table (not checked)
}

func all(v any) [5]any { return [5]any{v, v, v, v, v} }

var projTable = []projWant{
	{"shot.InitialSpeed.2", [5]any{20.0, 50.0, 40.0, 25.0, 75.0}},
	{"shot.InitialDirection.1", [5]any{0.1, 0.0, 0.01, 0.0, 0.0}},
	{"shot.InitialDirection.2", all(1.0)},
	{"shot.InitialPosition.0", [5]any{0.0, -0.12, -0.2, -0.2, -0.2}},
	{"shot.InitialPosition.1", [5]any{0.0, -0.15, -0.065, -0.065, -0.065}},
	{"shot.InitialPosition.2", [5]any{0.0, 0.5, 0.35, 0.35, 0.35}},
	{"shot.ForceSpawnToCamera", all(true)},
	{"shot.ActiveForceSpawnToCamera", [5]any{true, true, false, true, true}},
	{"shot.InheritWeaponSpeedAmount", all(0.0)},
	{"shot.SpawnDelay", [5]any{0.45, 0.0, 0.0, 0.0, 0.0}},
	{"projectile.InitialSpeed", [5]any{0.0, 350.0, 0.0, 0.0, 0.0}},
	{"projectile.Gravity", [5]any{-8.0, -9.81, -1.5, -9.8, -1.5}},
	{"projectile.ApplyGravityWhenUnguided", [5]any{nil, nil, true, false, true}},
	{"projectile.TimeToLive", [5]any{3.0, 8.0, 30.0, 10.0, 30.0}},
	{"projectile.DetonateOnTimeout", [5]any{true, false, false, false, false}},
	{"projectile.TimeToArmExplosion", [5]any{nil, 0.2, nil, nil, nil}},
	{"projectile.TimeToArm", [5]any{nil, nil, 0.0, 0.0, 0.0}},
	{"projectile.EngineStrength", [5]any{nil, nil, 10.0, 50.0, 10.0}},
	{"projectile.MaxSpeed", [5]any{nil, nil, 50.0, 75.0, 75.0}},
	{"projectile.EngineTimeToIgnition", [5]any{nil, nil, 0.2, 0.2, 0.2}},
	{"projectile.EngineTimeToLive", [5]any{nil, nil, 30.0, 10.0, 30.0}},
	{"projectile.TimeToActivateGuidingSystem", [5]any{nil, nil, 0.2, 0.3, 0.3}},
	{"projectile.MaxTurnAngle", [5]any{nil, nil, 150.0, 25.0, 180.0}},
	{"projectile.Drag", [5]any{nil, nil, 0.0, 0.0, 0.0}},
	{"projectile.CollisionSpeedMultiplier", [5]any{0.3, nil, nil, nil, nil}},
	{"projectile.MinBounceSpeed", [5]any{1.0, nil, nil, nil, nil}},
	{"projectile.GrenadeProximityRadius", [5]any{5.0, nil, nil, nil, nil}},
	{"projectile.GrenadeProximityTime", [5]any{1.0, nil, nil, nil, nil}},
	{"projectile.InitMeshHideTime", [5]any{0.09, 0.0, 0.0, 0.0, 0.0}},
	{"projectile.VisualConvergeDistance", [5]any{0.0, 30.0, 30.0, 30.0, 30.0}},
	{"projectile.StartDamage", [5]any{nil, 125.0, nil, nil, nil}},
	{"projectile.EndDamage", [5]any{nil, 125.0, nil, nil, nil}},
	{"projectile.DamageFalloffStartDistance", [5]any{nil, 10.0, nil, nil, nil}},
	{"projectile.DamageFalloffEndDistance", [5]any{nil, 20.0, nil, nil, nil}},
	{"projectile.Damage", [5]any{nil, nil, 450.0, 475.0, 350.0}},
	{"projectile.Material", [5]any{"Handgrenade_object", "40mm_Grenade", "MissileGrenade", "MissileGrenade", "MissileGrenade"}},
	{"projectile.ImpactImpulse", [5]any{nil, 1000.0, 15000.0, 16000.0, 13000.0}},
	{"explosion.Material", [5]any{"Handgrenade_explosion", "40mm_grenade_explosion", "RPG_explosion", "RPG_explosion", "RPG_explosion"}},
	{"explosion.BlastDamage", [5]any{110.0, 100.0, 100.0, 100.0, 100.0}},
	{"explosion.InnerBlastRadius", [5]any{1.0, 0.34, 0.34, 0.34, 0.34}},
	{"explosion.BlastRadius", [5]any{8.0, 5.0, 6.0, 3.5, 7.0}},
	{"explosion.CoreRadius", [5]any{0.5, 0.5, 0.34, 0.34, 0.34}},
	{"explosion.BlastImpulse", [5]any{2000.0, 4000.0, 10000.0, 4000.0, 20000.0}},
	{"explosion.ShockwaveDamage", all(1.0)},
	{"explosion.ShockwaveRadius", all(10.0)},
	{"explosion.ShockwaveImpulse", [5]any{500.0, 1000.0, 2000.0, 2500.0, 5000.0}},
	{"explosion.ShockwaveTime", all(0.3)},
	{"explosion.DisableOcclusion", all(false)},
	{"explosion.DisableStaticEntityOcclusion", all(true)},
	{"effects.detonation.key", [5]any{"fx_detonation_s", "fx_soundonly_s", "fx_soundonly_s", "fx_soundonly_s", "fx_soundonly_s"}},
	{"explosion.SootDecal", all("Decals/SmallSootTemplate")},
	{"backblast.Material", [5]any{nil, nil, "small_explosion", "Small_explosion", "small_explosion"}},
	{"backblast.BlastDamage", [5]any{nil, nil, 0.0, 0.0, 0.0}},
	{"backblast.ShockwaveDamage", [5]any{nil, nil, 1.0, 1.0, 1.0}},
	{"backblast.ShockwaveRadius", [5]any{nil, nil, 6.0, 6.0, 6.0}},
	{"backblast.ShockwaveImpulse", [5]any{nil, nil, 100.0, 100.0, 100.0}},
	{"backblast.ShockwaveTime", [5]any{nil, nil, 0.5, 0.5, 0.5}},
	{"fireLogic.FireLogicType", [5]any{"fltHoldAndRelease", "fltSingleFire", "fltSingleFire", "fltSingleFire", "fltSingleFire"}},
	{"fireLogic.HoldAndRelease.Delay", [5]any{0.35, nil, nil, nil, nil}},
	{"fireLogic.HoldAndRelease.MaxHoldTime", [5]any{9999.0, nil, nil, nil, nil}},
	{"fireLogic.HoldAndRelease.ForceFireWhenKilledHolding", all(true)},
	{"fireLogic.HoldAndRelease.KilledHoldingPowerModifier", all(0.0)},
	{"fireLogic.RateOfFire", [5]any{85.0, 100.0, 100.0, 100.0, 100.0}},
	{"firing.ReactivateCooldownTime", [5]any{0.75, nil, nil, nil, nil}},
	{"reload.ReloadTime", [5]any{nil, 2.45, 5.8, 6.0, 5.8}},
	{"reload.ReloadThreshold", [5]any{nil, 0.55, 0.65, 0.65, 0.6}},
	{"reload.HoldReloadUntilZoomRelease", [5]any{false, false, true, true, true}},
	{"reload.HoldReloadUntilFireRelease", [5]any{nil, nil, nil, true, nil}},
	{"ammo.MagazineCapacity", all(1.0)},
	{"ammo.NumberOfMagazines", [5]any{1.0, 2.0, 4.0, 4.0, 4.0}},
	{"ammo.AmmoBoxPickupRate", [5]any{5.0, 7.0, 3.0, 3.0, 3.0}},
	{"ammo.AmmoBoxPickupAmount", [5]any{1.0, "NaN", 1.0, 1.0, 1.0}},
	{"effects.trails.trail.key", [5]any{"fx_trail_handgrenade", "fx_trail_grenaderocket", "fx_trail_antitank", "fx_trail_antitank", "fx_trail_antitank"}},
	{"effects.trails.trail.velocityScale", [5]any{nil, 1.0, nil, nil, nil}},
	{"effects.trails.trail.stopOnUnspawn", [5]any{nil, true, nil, nil, nil}},
	{"effects.fire1p.0.key", [5]any{nil, "fx_muzz_grenadelauncher", "fx_muzz_rocketlauncher", "fx_muzz_rocketlauncher", "fx_muzz_rocketlauncher"}},
	{"effects.fire1p.0.offset.2", [5]any{nil, 0.75, 0.0, 0.0, 0.0}},
	{"effects.fire3p.0.key", [5]any{nil, "fx_muzz_mec_shg_3p", "fx_muzz_rocketlauncher", "fx_muzz_rocketlauncher", "fx_muzz_rocketlauncher"}},
	{"effects.fire3p.0.offset.2", [5]any{nil, 0.75, 0.0, 0.0, 0.0}},
	{"flyBy.radius", [5]any{nil, 5.0, 5.0, 5.0, 5.0}},
	{"flyBy.speed", [5]any{nil, 20.0, 10.0, 10.0, 10.0}},
	{"mesh.key", [5]any{"hand_grenade", "ugl_40mm_shell", "rocket", "rocket", "rocket"}},
	{"weapon.projectileType", [5]any{"GrenadeEntityData", "BulletEntityData", "MissileEntityData", "MissileEntityData", "MissileEntityData"}},
	{"lock.weaponEffects.IsHoming", [5]any{nil, nil, true, false, true}},
	{"lock.weaponEffects.IsGuided", [5]any{nil, nil, false, true, false}},
	{"lock.controller.LockTime", [5]any{nil, nil, 1.5, 0.1, 1.5}},
	{"lock.controller.RayLength", [5]any{nil, nil, 355.0, 1000.0, 355.0}},
	{"lock.controller.ZoomLevelLock.1.LockType", [5]any{nil, nil, "LockOnTagged", "LockAlways", "LockOnTagged"}},
}

var projKindIDs = []string{"hand_grenade", "ugl_40mm", "rpg7", "m136", "carl_gustaf"}

func projWalk(v any, path string) (any, bool) {
	for _, p := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			n, ok := x[p]
			if !ok {
				return nil, false
			}
			v = n
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

// The done-check: the written pack equals docs/projectiles-design.md table 1.1. Needs a pack: BC2_PROJ_PACK (the common/projectiles folder),
// default ../../../../bc2-rust-data/common/projectiles; skipped when there is none.
func TestProjectilesTable(t *testing.T) {
	dir := os.Getenv("BC2_PROJ_PACK")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "..", "bc2-rust-data", "common", "projectiles")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "projectiles.json"))
	if err != nil {
		t.Skipf("no projectiles pack: %v", err)
	}
	var doc struct {
		Kinds map[string]any `json:"kinds"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, w := range projTable {
		for i, id := range projKindIDs {
			want := w.vals[i]
			if want == nil {
				continue
			}
			got, ok := projWalk(doc.Kinds[id], w.path)
			if !ok {
				t.Errorf("%s %s: missing", id, w.path)
				continue
			}
			same := false
			switch x := want.(type) {
			case float64:
				g, isNum := got.(float64)
				same = isNum && math.Abs(g-x) < 1e-6
			default:
				same = got == want
			}
			if !same {
				t.Errorf("%s %s: got %v want %v", id, w.path, got, want)
			}
			t.Logf("%-13s %-45s table %-26v pack %-26v %v", id, w.path, want, got, same)
			checked++
		}
	}
	t.Logf("%d values compared", checked)
}

// Destruction E1: the explosions block of relations.json carries the knife / bullet / shell rows against the part materials.
// Needs the fx pack: BC2_FX_PACK (the common/fx folder), default ../../../../bc2-rust-data/common/fx; skipped when there is none.
func TestRelationsPartMaterialRows(t *testing.T) {
	dir := os.Getenv("BC2_FX_PACK")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "..", "bc2-rust-data", "common", "fx")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "relations.json"))
	if err != nil {
		t.Skipf("no fx pack: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	// MeleeDestruction x Wood_Fragile (Arica = mp_006cq): protection 1; x Wood_Furniture: 0
	cases := []struct {
		mat, surface string
		protection   float64
		threshold    float64
	}{
		{"MeleeDestruction", "Wood_Fragile", 1, 2},
		{"Bullet", "Wood_Fragile", 1, 2},
		{"MeleeDestruction", "Wood_Furniture", 0, 2},
		{"HMG_bullet", "Wood_Furniture", 2, 2},
		{"HMG_bullet", "Metal_Light", 0.5, 2},
		{"Bullet", "Metal_Light", 1.5, 2},
		{"Rocket_explosion", "Metal_Light", 1, 100},
		{"TankShell_explosion", "Wood_Fragile", 1, 135},
	}
	for _, c := range cases {
		path := "levels.mp_006cq.explosions.pairs." + c.mat + "." + c.surface + ".damage"
		prot, ok := projWalk(doc, path+".protection")
		if !ok {
			t.Errorf("%s x %s: no damage.protection", c.mat, c.surface)
			continue
		}
		thr, _ := projWalk(doc, path+".threshold")
		if prot != c.protection || thr != c.threshold {
			t.Errorf("%s x %s: protection %v threshold %v, want %v / %v", c.mat, c.surface, prot, thr, c.protection, c.threshold)
		}
	}
}

package main

// The gadget data of the Rust port (OpenBC2 docs/PLAN-gadgets.md task 0E, format note docs/formats-gadgets.md):
//   <out>/common/fx/weapons.json   top-level `gadgets` (firing block of the nine gadget weapons, same layout as weapons[id].firing plus
//                                  `overHeat`, vectors kept as lists), `specializationWeapons` (which weapon asset lists which gadget); written by
//                                  the fxrust pack (fxrust.go calls gadgetFiringPack)
//   <out>/common/gadgets/gadgets.json   the entity data of every gadget (pack / box / bag / sensor / dart / mortar missile / shock and powertool
//                                  bullet), its explosion row, physics row and weapon-effects row (pack gadgetrust, this file)
// and the relation rows of C4_explosion / MortarStrike_explosion / MortarStrike are in common/fx/relations.json (projRelMats, projrust.go).
// Run: bc2export audio --only fxrust,projrust,gadgetrust --out <data root>.
// Nothing is chosen by file name except the nine main partitions below; the firing file, entity, explosion, physics and effects rows are
// followed through the refs of the dbx (the defibrillator firing file is spelled Defibrilllator_Firing).

import (
	"fmt"
	"sort"
	"strings"
)

const gadgetNotes = "gadgets.<id> = {weapon, firing} of the nine gadget weapons (ammobox, medkit, defibrillator, powertool, c4, at_mine, motionsensor, mortarstrike, tracerdartgun; tracerdartgun is also weapons.tracerdartgun). firing has the layout of weapons[id].firing (fxfiring.go) plus overHeat (FiringFunctionData.OverHeat) and with the vec4 fields of Shot (InitialPosition / InitialDirection / InitialSpeed) as [x, y, z, w] lists (the 46 weapons' blocks have {} there). weapon = {id, name, weaponClass, weaponAssetName, mainDbx, firingDbx, states}: states = SoldierWeaponData.WeaponStates in dbx order (C4: [0] = detonator, [1] = explosives). specializationWeapons = rows {weaponDbx, name, weaponAssetName, specializationWeapons: [partition of the SoldierWeaponAsset it adds]} for every SoldierWeaponData below Objects/Weapons/Handheld whose SpecializationWeapons list is not empty (the C4 rule). Entities / explosions: common/gadgets/gadgets.json."

func init() {
	registerAudioPack(audioPack{name: "gadgetrust", dir: "common/gadgets", build: buildGadgetRust})
}

// gadgetRow: id, main partition, and the short type name of the entity Shot.ProjectileData must resolve to.
type gadgetRow struct{ id, main, projType string }

var gadgetRows = []gadgetRow{
	{"ammobox", "Objects/Weapons/Handheld/AmmoBox/Ammobox", "AmmoBoxEntityData"},
	{"medkit", "Objects/Weapons/Handheld/MedKit/MedKit", "MedicBagEntityData"},
	{"defibrillator", "Objects/Weapons/Handheld/Defibrillator/Defibrillator", "BulletEntityData"},
	{"powertool", "Objects/Weapons/Handheld/PowerTool/PowerTool", "BulletEntityData"},
	{"c4", "Objects/Weapons/Handheld/C4_Explosives/C4_Explosives", "ExplosionPackEntityData"},
	{"at_mine", "Objects/Weapons/Handheld/AT_Mine/AT_Mine", "ExplosionPackEntityData"},
	{"motionsensor", "Objects/Weapons/Handheld/MotionSensor/MotionSensor", "MotionSensorEntityData"},
	{"mortarstrike", "Objects/Weapons/Handheld/MortarStrike/MortarStrike", "MissileEntityData"},
	{"tracerdartgun", "Objects/Weapons/Handheld/TracerDartGun/TracerDartGun", "TracerDartEntityData"},
}

// gadgetData is one gadget read from the archives (instances and canonical partition names; nil / "" when the ref is null).
type gadgetData struct {
	row                                                                   gadgetRow
	mainPart, firingPart, fnPart, projPart, explPart, muzzlePart, fxPart, physPart string
	main, firing, fn, proj, expl, muzzle, fx, phys                        *b3Inst
}

// gadgetFollow follows the ref field `field` of an instance that lives in partition cur and checks the type of the target
// (wantType = short type name, "" = any). A required ref must not be null or missing. Every error names the gadget, the partition and the field.
func gadgetFollow(a *audioCtx, d *projDbx, id, cur, field string, ref any, wantType string, required bool) (*b3Inst, string, error) {
	if ref != nil {
		if _, ok := ref.(b3Ref); !ok {
			return nil, "", fmt.Errorf("%s: %s (partition %s): the field is not a ref", id, field, cur)
		}
	}
	in, part, err := projResolve(a, d, cur, ref)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %s (partition %s): %v", id, field, cur, err)
	}
	if in == nil {
		if required {
			return nil, "", fmt.Errorf("%s: %s (partition %s): the ref is null or missing", id, field, cur)
		}
		return nil, "", nil
	}
	if wantType != "" && shortType(in.typ) != wantType {
		return nil, "", fmt.Errorf("%s: %s (partition %s): the target is a %s, want %s", id, field, cur, in.typ, wantType)
	}
	return in, part, nil
}

func gadgetLoad(a *audioCtx, d *projDbx, row gadgetRow) (*gadgetData, error) {
	g := &gadgetData{row: row}
	id := row.id
	mp := d.load(row.main)
	if mp == nil {
		return nil, fmt.Errorf("%s: partition %s not found", id, row.main)
	}
	g.main = projFirst(mp, "GameSharedResources.SoldierWeaponData")
	if g.main == nil {
		return nil, fmt.Errorf("%s: %s has no SoldierWeaponData", id, row.main)
	}
	g.mainPart = projCanon(a, row.main)
	var err error
	g.firing, g.firingPart, err = gadgetFollow(a, d, id, row.main, "SoldierWeaponData.WeaponFiring", g.main.f.get("WeaponFiring"), "WeaponFiringData", true)
	if err != nil {
		return nil, err
	}
	g.fn, g.fnPart, err = gadgetFollow(a, d, id, g.firingPart, "WeaponFiringData.PrimaryFire", g.firing.f.get("PrimaryFire"), "FiringFunctionData", true)
	if err != nil {
		return nil, err
	}
	shot, ok := g.fn.f.get("Shot").(*b3Obj)
	if !ok {
		return nil, fmt.Errorf("%s: FiringFunctionData.Shot (partition %s): missing or not a struct", id, g.fnPart)
	}
	g.proj, g.projPart, err = gadgetFollow(a, d, id, g.fnPart, "Shot.ProjectileData", shot.get("ProjectileData"), row.projType, true)
	if err != nil {
		return nil, err
	}
	g.muzzle, g.muzzlePart, err = gadgetFollow(a, d, id, g.fnPart, "Shot.MuzzleExplosion", shot.get("MuzzleExplosion"), "ExplosionEntityData", false)
	if err != nil {
		return nil, err
	}
	g.expl, g.explPart, err = gadgetFollow(a, d, id, g.projPart, "ProjectileData.Explosion", g.proj.f.get("Explosion"), "ExplosionEntityData", false)
	if err != nil {
		return nil, err
	}
	g.phys, g.physPart, err = gadgetFollow(a, d, id, g.projPart, "ProjectileData.PhysicsData", g.proj.f.get("PhysicsData"), "PhysicsEntityData", false)
	if err != nil {
		return nil, err
	}
	g.fx, g.fxPart, err = gadgetFollow(a, d, id, row.main, "SoldierWeaponData.Effects", g.main.f.get("Effects"), "", false)
	if err != nil {
		return nil, err
	}
	return g, nil
}

func gadgetTypeName(in *b3Inst) any {
	if in == nil {
		return nil
	}
	return in.typ[strings.LastIndex(in.typ, ".")+1:]
}

// gadgetFiringBlock is the `firing` block of weapons.json (fxfiring.go firingBlock) read through projDbx, so the vec4 fields of Shot
// (InitialPosition / InitialDirection / InitialSpeed) are lists instead of {}; plus `overHeat` (the OverHeat struct of the firing function).
func gadgetFiringBlock(a *audioCtx, d *projDbx, g *gadgetData) (*omap, error) {
	dump := &projDump{a: a}
	id := g.row.id
	logic := fxObj(g.fn.f.get("FireLogic"))
	out := om(
		"weaponFiring", dump.obj(g.firing.f, g.firingPart, fxFiringSkipWF),
		"fireLogic", dump.obj(logic, g.fnPart, nil),
		"shot", dump.obj(fxObj(g.fn.f.get("Shot")), g.fnPart, nil),
		"ammo", dump.obj(fxObj(g.fn.f.get("Ammo")), g.fnPart, nil),
		"overHeat", dump.obj(fxObj(g.fn.f.get("OverHeat")), g.fnPart, nil),
		"dispersion", dump.value(g.fn.f.get("Dispersion"), g.fnPart),
		"weaponDispersion", dump.obj(fxObj(g.fn.f.get("WeaponDispersion")), g.fnPart, nil))

	var sway any
	if g.firing.f.get("WeaponSway") != nil && fxRefOf(g.firing.f.get("WeaponSway")) != "" {
		gi, gpart := d.resolve(fxRefOf(g.firing.f.get("WeaponSway")), g.firingPart)
		if gi == nil {
			return nil, fmt.Errorf("%s: WeaponSway does not resolve", id)
		}
		gpart = projCanon(a, gpart)
		so := dump.obj(gi.f, gpart, projSkipEntity)
		if cref := fxRefOf(gi.f.get("CameraRecoil")); cref != "" {
			ci, cpart := d.resolve(cref, gpart)
			if ci == nil {
				return nil, fmt.Errorf("%s: CameraRecoil does not resolve", id)
			}
			so.set("CameraRecoil", dump.obj(ci.f, projCanon(a, cpart), projSkipEntity))
		}
		sway = so
	}
	out.set("sway", sway)

	var aiming any
	if ref := fxRefOf(g.main.f.get("AimingController")); ref != "" {
		ai, apart := d.resolve(ref, g.mainPart)
		if ai == nil {
			return nil, fmt.Errorf("%s: AimingController does not resolve", id)
		}
		apart = projCanon(a, apart)
		ao := dump.obj(ai.f, apart, projSkipEntity)
		levels := []any{}
		zl, _ := ai.f.get("ZoomLevels").([]any)
		for _, e := range zl {
			zi, zpart := d.resolve(fxRefOf(e), apart)
			if zi == nil {
				return nil, fmt.Errorf("%s: ZoomLevels entry does not resolve", id)
			}
			levels = append(levels, dump.obj(zi.f, projCanon(a, zpart), projSkipEntity))
		}
		ao.set("ZoomLevels", levels)
		aiming = ao
	}
	out.set("aiming", aiming)
	return out, nil
}

// gadgetWeaponBlock: the weapon identity, the WeaponStates (C4: [0] = detonator, [1] = explosives), the 1P weapon pass FOVs (SoldierWeaponData.RenderFov hip /
// ZoomRenderFov aimed, the same fields optics.json reads per sight; null when the gadget has none) and the four out-of-ammo switch flags of the
// SoldierWeaponData (HideWhenOutOfAmmo +0x121, SwitchToPrimaryWhenOutOfAmmo +0x122, SwitchToPreviousWeaponAfterFire +0x123,
// AllowSwitchingToWeaponOutOfAmmo +0x124; read by the out-of-ammo return, re:S2416).
func gadgetWeaponBlock(a *audioCtx, g *gadgetData) *omap {
	dump := &projDump{a: a}
	return om("id", g.row.id, "name", g.main.f.get("Name"), "weaponClass", g.main.f.get("WeaponClass"), "weaponAssetName", g.main.f.get("WeaponAssetName"),
		"mainDbx", g.mainPart, "firingDbx", g.firingPart,
		"states", dump.value(g.main.f.get("WeaponStates"), g.mainPart),
		"renderFov", dump.value(g.main.f.get("RenderFov"), g.mainPart),
		"zoomRenderFov", dump.value(g.main.f.get("ZoomRenderFov"), g.mainPart),
		"hideWhenOutOfAmmo", dump.value(g.main.f.get("HideWhenOutOfAmmo"), g.mainPart),
		"switchToPrimaryWhenOutOfAmmo", dump.value(g.main.f.get("SwitchToPrimaryWhenOutOfAmmo"), g.mainPart),
		"switchToPreviousWeaponAfterFire", dump.value(g.main.f.get("SwitchToPreviousWeaponAfterFire"), g.mainPart),
		"allowSwitchingToWeaponOutOfAmmo", dump.value(g.main.f.get("AllowSwitchingToWeaponOutOfAmmo"), g.mainPart))
}

// gadgetSpecRows: every SoldierWeaponData below Objects/Weapons/Handheld/ whose SpecializationWeapons list is not empty
// (SoldierWeaponData.SpecializationWeapons = refs to SoldierWeaponAsset partitions; the nine primaries x their Assault files list C4_Explosives).
func gadgetSpecRows(a *audioCtx, d *projDbx) ([]any, error) {
	// every partition below Objects/Weapons/Handheld/, whatever its file name; the instance type decides (SoldierWeaponData)
	var names []string
	for k := range a.sc.store.index {
		if strings.HasPrefix(k, "objects/weapons/handheld/") && strings.HasSuffix(k, ".dbx") {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	rows := []any{}
	for _, k := range names {
		part := strings.TrimSuffix(k, ".dbx")
		p := d.load(part)
		if p == nil {
			return nil, fmt.Errorf("specializationWeapons: partition %s cannot be read", part)
		}
		for _, guid := range p.order {
			in := p.inst[guid]
			if in.typ != "GameSharedResources.SoldierWeaponData" {
				continue
			}
			list, _ := in.f.get("SpecializationWeapons").([]any)
			if len(list) == 0 {
				continue
			}
			targets := []any{}
			for _, e := range list {
				s := fxRefOf(e)
				if s == "" {
					continue
				}
				// the target is a SoldierWeaponAsset; a ref without a partition is local to the source partition
				target, tpart := d.resolve(s, part)
				if target == nil || shortType(target.typ) != "SoldierWeaponAsset" {
					return nil, fmt.Errorf("specializationWeapons: %s (partition %s): ref %s is not a SoldierWeaponAsset", in.f.get("Name"), part, s)
				}
				targets = append(targets, projCanon(a, tpart))
			}
			rows = append(rows, om("weaponDbx", projCanon(a, part), "name", in.f.get("Name"), "weaponAssetName", in.f.get("WeaponAssetName"), "specializationWeapons", targets))
		}
	}
	return rows, nil
}

// gadgetFiringPack builds the two blocks fxrust adds to weapons.json: gadgets (id -> {weapon, firing}) and specializationWeapons.
func (r *fxrustRun) gadgetFiringPack() (*omap, []any, error) {
	d := newProjDbx(r.d)
	out := om()
	for _, row := range gadgetRows {
		g, err := gadgetLoad(r.a, d, row)
		if err != nil {
			return nil, nil, err
		}
		fb, err := gadgetFiringBlock(r.a, d, g)
		if err != nil {
			return nil, nil, err
		}
		out.set(row.id, om("weapon", gadgetWeaponBlock(r.a, g), "firing", fb))
	}
	spec, err := gadgetSpecRows(r.a, d)
	if err != nil {
		return nil, nil, err
	}
	return out, spec, nil
}

// gadgetEffectRefs are the effect refs of a gadget (explosion detonation, entity trail / transmission, muzzle explosion detonation).
func gadgetEffectRefs(g *gadgetData) []any {
	var refs []any
	if g.expl != nil {
		refs = append(refs, g.expl.f.get("DetonationEffect"))
	}
	if g.muzzle != nil {
		refs = append(refs, g.muzzle.f.get("DetonationEffect"))
	}
	if g.proj != nil {
		refs = append(refs, g.proj.f.get("TrailEffect"), g.proj.f.get("TransmissionEffect"))
	}
	return refs
}

// gadgetRegister registers the effects of the gadgets for effects.json (no sound templates: task 0F).
func (r *fxrustRun) gadgetRegister() error {
	d := newProjDbx(r.d)
	for _, row := range gadgetRows {
		g, err := gadgetLoad(r.a, d, row)
		if err != nil {
			return err
		}
		for _, ref := range gadgetEffectRefs(g) {
			s := fxRefOf(ref)
			if s == "" {
				continue
			}
			if _, err := r.useEffect(s); err != nil {
				return fmt.Errorf("%s: %w", row.id, err)
			}
		}
	}
	return nil
}

func gadgetEffectRow(a *audioCtx, ref any) (any, error) {
	part, key, err := projEffectOf(a, ref)
	if err != nil || part == nil {
		return nil, err
	}
	return om("effect", part, "key", key), nil
}

func buildGadgetRust(a *audioCtx) ([]audioFile, error) {
	d := newB3Dbx(a)
	mp := d.load("levels/" + a.sc.m.Name + "/Materials_Win32")
	if mp == nil {
		return nil, fmt.Errorf("levels/%s/Materials_Win32.dbx: missing", a.sc.m.Name)
	}
	matName := map[string]string{}
	for _, g := range mp.order {
		if mp.inst[g].typ == "Entity.MaterialData" {
			n, _ := mp.inst[g].f.get("Name").(string)
			matName[fxLower(n)] = n
		}
	}
	px := newProjDbx(d)
	dump := &projDump{a: a}
	gadgets := om()
	var partRows []string
	seen := map[string]bool{}
	note := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			partRows = append(partRows, p)
		}
	}
	for _, row := range gadgetRows {
		g, err := gadgetLoad(a, px, row)
		if err != nil {
			return nil, err
		}
		for _, p := range []string{g.mainPart, g.firingPart, g.projPart, g.explPart, g.muzzlePart, g.fxPart, g.physPart} {
			note(p)
		}
		weapon := om("id", row.id, "name", g.main.f.get("Name"), "weaponClass", g.main.f.get("WeaponClass"), "mainDbx", g.mainPart, "firingDbx", g.firingPart,
			"projectileDbx", projNilIfEmpty(g.projPart), "explosionDbx", projNilIfEmpty(g.explPart), "muzzleExplosionDbx", projNilIfEmpty(g.muzzlePart),
			"physicsDbx", projNilIfEmpty(g.physPart), "weaponEffectsDbx", projNilIfEmpty(g.fxPart),
			"projectileType", gadgetTypeName(g.proj), "weaponEffectsType", gadgetTypeName(g.fx))
		var ent, expl, muz, phys, wfx any
		if g.proj != nil {
			eo := dump.obj(g.proj.f, g.projPart, projSkipEntity)
			eo.set("materialRelationsKey", projMatName(matName, g.proj.f.get("Material")))
			ent = eo
		}
		if g.expl != nil {
			xo := dump.obj(g.expl.f, g.explPart, projSkipEntity)
			xo.set("materialRelationsKey", projMatName(matName, g.expl.f.get("Material")))
			expl = xo
		}
		if g.muzzle != nil {
			mo := dump.obj(g.muzzle.f, g.muzzlePart, projSkipEntity)
			mo.set("materialRelationsKey", projMatName(matName, g.muzzle.f.get("Material")))
			muz = mo
		}
		if g.phys != nil {
			phys = dump.obj(g.phys.f, g.physPart, projSkipEntity)
		}
		if g.fx != nil {
			wfx = dump.obj(g.fx.f, g.fxPart, projSkipEntity)
		}
		effects := om("detonation", nil, "muzzleDetonation", nil, "trail", nil, "transmission", nil)
		var err2 error
		if g.expl != nil {
			if v, err := gadgetEffectRow(a, g.expl.f.get("DetonationEffect")); err != nil {
				err2 = err
			} else {
				effects.set("detonation", v)
			}
		}
		if g.muzzle != nil {
			if v, err := gadgetEffectRow(a, g.muzzle.f.get("DetonationEffect")); err != nil {
				err2 = err
			} else {
				effects.set("muzzleDetonation", v)
			}
		}
		if g.proj != nil {
			if v, err := gadgetEffectRow(a, g.proj.f.get("TrailEffect")); err != nil {
				err2 = err
			} else {
				effects.set("trail", v)
			}
			if v, err := gadgetEffectRow(a, g.proj.f.get("TransmissionEffect")); err != nil {
				err2 = err
			} else {
				effects.set("transmission", v)
			}
		}
		if err2 != nil {
			return nil, fmt.Errorf("%s: %w", row.id, err2)
		}
		gadgets.set(row.id, om("weapon", weapon, "projectile", ent, "explosion", expl, "muzzleExplosion", muz, "physics", phys, "weaponEffects", wfx, "effects", effects))
	}
	notes := "One entry per gadget weapon (weapon-level ids: ammobox, medkit, defibrillator, powertool, c4, at_mine, motionsensor, mortarstrike, tracerdartgun). Every value is read from the dbx archives; numbers are the float32 value as its shortest decimal; an integer stored in a float slot (MaxCount, Ammo) is an integer; NaN is the string \"NaN\"; a ref is '<canonical partition>#<GUID>' (docs/formats-projectiles.md value conventions). " +
		"weapon = where the rows come from (the firing file and entity partitions are followed through the refs). projectile = the entity data of Shot.ProjectileData (AmmoBoxEntityData, MedicBagEntityData, ExplosionPackEntityData (C4, AT mine), MotionSensorEntityData, TracerDartEntityData, MissileEntityData (mortar shell), BulletEntityData (defibrillator shock, powertool)), all fields, dbx names, boilerplate Components / Enumeration / Transform left out, plus materialRelationsKey. " +
		"explosion = ExplosionEntityData of projectile.Explosion (null when the entity names none); muzzleExplosion = Shot.MuzzleExplosion; physics = Physics.PhysicsEntityData of projectile.PhysicsData; weaponEffects = SoldierWeaponData.Effects (AmmoBoxWeaponEffectsData, DetonatedWeaponEffectsData (Range 512), DefibrillatorWeaponEffectsData (Range, FocusConeAngle), MedicBagWeaponEffectsData, MortarStrikeFiringEffectsData (MaxStrikeDistance, StrikeRadius, ...), PowerToolWeaponEffectsData). " +
		"effects.* = effects.json keys (common/fx). The firing blocks are in common/fx/weapons.json gadgets; the relation rows of C4_explosion / MortarStrike_explosion / MortarStrike are in common/fx/relations.json explosions. Models, textures and sound templates are not in this pack (task 0F)."
	doc := om("version", 1, "notes", notes, "gadgets", gadgets)
	js := append(pyDump(doc, true), '\n')
	prov := bt(fmt.Sprintf(`# data/common/gadgets provenance (gadgets pack, gadgetrust)

Generated by §bc2export audio --only gadgetrust§ (bc2-exporter, gadgetrust.go; deterministic, no timestamps). Derived data; read from the game archives (dbx/Objects/Weapons/Handheld/<gadget>/*, levels/%s/Materials_Win32).
Why: entity, explosion, physics and weapon-effects rows of the infantry gadgets for the Rust port (docs/PLAN-gadgets.md task 0E, E2). The firing blocks are in common/fx/weapons.json (gadgets), the relation rows in common/fx/relations.json.
Format: docs/formats-gadgets.md of OpenBC2.

| file | bytes | sha256 | source |
|---|---|---|---|
| gadgets.json | %d | %s | dbx %s |
`, a.sc.m.Name, len(js), sha256Hex(js), strings.Join(partRows, ", ")))
	fmt.Printf("[gadgets] gadgets %d partitions %d bytes %d\n", len(gadgets.keys), len(partRows), len(js))
	return []audioFile{{"common/gadgets/gadgets.json", js}, {"common/gadgets/PROVENANCE-gadgetrust.md", []byte(prov)}}, nil
}

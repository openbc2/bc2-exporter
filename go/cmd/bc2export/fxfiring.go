package main

// The `firing` block of weapons.json (re:S2609, export half). One block per weapon and per
// variant, read from the dbx the weapon walk (fxrust.go walkWeapon) already resolved. Field names are the dbx names, values the dbx
// values in dbx units (seconds, degrees, rounds per minute, radians where the dbx says so); a number is the float32 slot as its
// shortest decimal, an int stored in a float slot is an integer, a bool is true / false, an enum its dbx name (projDump.value, the
// same rules as common/projectiles/projectiles.json).
//
// Layout of weapons.json weapons[id].firing (and weapons[id].variants[v].firing):
//   weaponFiring    WeaponFiringData: DeployTime, ReactivateCooldownTime, FireOnDeploy, AbortReloadOnSprint, ... (PrimaryFire, WeaponSway left out)
//   fireLogic       FiringFunctionData.FireLogic: FireLogicType, RateOfFire, ClientFireRateMultiplier, PreFireDelay, ZoomBeforeFireDelay,
//                   WaitForTriggerRelease, WaitForZoomRelease, HoldReloadUntilFireRelease, HoldReloadUntilZoomRelease, TriggerPullWeight,
//                   ReloadType / ReloadDelay / ReloadTime / ReloadThreshold / PostReloadSequenceTime / ReloadLogic, BoltAction {...},
//                   HoldAndRelease {...}, Recoil {Min/Max RecoilAngle X/Y/Z, Min/Max RecoilFov, RecoilFollowsDispersion}
//   shot            Shot: NumberOfBulletsPerShot, NumberOfBulletsPerShell, SpawnDelay, InitialSpeed, ... (all fields)
//   ammo            Ammo: MagazineCapacity, NumberOfMagazines, TraceFrequency, ... (all fields)
//   dispersion      FiringDispersionData[] (index = pose, stand first): MinAngle, MaxAngle, IncreasePerShot, DecreasePerSecond
//   weaponDispersion  SoldierWeaponDispersion: MoveDispersionAngle, JumpDispersionAngle, MoveZoomedDispersionAngle, DecreasePerSecond, ...
//   sway            GunSwayData of WeaponFiringData.WeaponSway (null when the weapon has none): DeviationScaleFactorZoom / NoZoom,
//                   GameplayDeviationScaleFactorZoom / NoZoom, Stand / Crouch / Prone tables (Zoom / NoZoom -> BaseValue / Moving /
//                   Jumping / Recoil), CameraRecoil (the referenced CameraRecoilData: SpringConstant, SpringDamping, SpringMinThresholdAngle)
//   aiming          SoldierWeaponData.AimingController (SoldierAimingSimulationData; null when none): ZoomType, StandPose / CrouchPose /
//                   PronePose {AimSteadiness, RecoilMultiplier, MinimumPitch, MaximumPitch, ...}, ZoomLevels = the referenced
//                   ZoomLevelData in order (FieldOfView, TransitionTime, DispersionMultiplier, RecoilMultiplier, RecoilFovMultiplier,
//                   LookSpeedMultiplier, SprintLookSpeedMultiplier, SwayPitchMultiplier, TimePitchMultiplier, UseFovSpecialisation, ...)
//   zoomMeshTransitionFactor  SoldierWeaponData.WeaponStates[0].ZoomMeshTransitionFactor (null when the file has no state); file version 2
// weapons.json version 3: gadgets.<id>.weapon.renderFov / zoomRenderFov (gadgetrust.go gadgetWeaponBlock); optics.json stays version 2.
// An unresolved non-null ref is an error (the walk's rule).

import (
	"fmt"
)

var fxFiringSkipWF = map[string]bool{"PrimaryFire": true, "WeaponSway": true}

// firingBlock builds the `firing` object of one walked weapon. sw = the SoldierWeaponData of mainPart, fi / fpart = its WeaponFiringData,
// fn / fnPart = the PrimaryFire FiringFunctionData.
func (r *fxrustRun) firingBlock(id string, sw *b3Inst, mainPart string, fi *b3Inst, fpart string, fn *b3Inst, fnPart string) (*omap, error) {
	dump := &projDump{a: r.a}
	logic := fxObj(fn.f.get("FireLogic"))
	out := om(
		"weaponFiring", dump.obj(fi.f, fpart, fxFiringSkipWF),
		"fireLogic", dump.obj(logic, fnPart, nil),
		"shot", dump.obj(fxObj(fn.f.get("Shot")), fnPart, nil),
		"ammo", dump.obj(fxObj(fn.f.get("Ammo")), fnPart, nil),
		"dispersion", dump.value(fn.f.get("Dispersion"), fnPart),
		"weaponDispersion", dump.obj(fxObj(fn.f.get("WeaponDispersion")), fnPart, nil))

	// GunSwayData, its CameraRecoil resolved
	var sway any
	if ref := fxRefOf(fi.f.get("WeaponSway")); ref != "" {
		gi, gpart, _ := r.d.resolve(ref, fpart)
		if gi == nil {
			return nil, fmt.Errorf("%s: WeaponSway %q does not resolve", id, ref)
		}
		so := dump.obj(gi.f, gpart, projSkipEntity)
		if cref := fxRefOf(gi.f.get("CameraRecoil")); cref != "" {
			ci, cpart, _ := r.d.resolve(cref, gpart)
			if ci == nil {
				return nil, fmt.Errorf("%s: CameraRecoil %q does not resolve", id, cref)
			}
			so.set("CameraRecoil", dump.obj(ci.f, cpart, projSkipEntity))
		}
		sway = so
	}
	out.set("sway", sway)

	// SoldierAimingSimulationData, its ZoomLevels resolved
	var aiming any
	if ref := fxRefOf(sw.f.get("AimingController")); ref != "" {
		ai, apart, _ := r.d.resolve(ref, mainPart)
		if ai == nil {
			return nil, fmt.Errorf("%s: AimingController %q does not resolve", id, ref)
		}
		ao := dump.obj(ai.f, apart, projSkipEntity)
		levels := []any{}
		zl, _ := ai.f.get("ZoomLevels").([]any)
		for _, e := range zl {
			zref := fxRefOf(e)
			zi, zpart, _ := r.d.resolve(zref, apart)
			if zi == nil {
				return nil, fmt.Errorf("%s: ZoomLevels entry %q does not resolve", id, zref)
			}
			levels = append(levels, dump.obj(zi.f, zpart, projSkipEntity))
		}
		ao.set("ZoomLevels", levels)
		aiming = ao
	}
	out.set("aiming", aiming)

	// WeaponStates[0].ZoomMeshTransitionFactor (WeaponStateData +0xb0): the share of the FOV transition after which the zoom mesh replaces
	// the 1P mesh list; null when the weapon has no state. Read from the variant's own file, so a _Scoped / _Kobra variant says 0.
	var zoomMesh any
	if states, _ := sw.f.get("WeaponStates").([]any); len(states) > 0 {
		zoomMesh = dump.value(fxObj(states[0]).get("ZoomMeshTransitionFactor"), mainPart)
	}
	out.set("zoomMeshTransitionFactor", zoomMesh)
	return out, nil
}

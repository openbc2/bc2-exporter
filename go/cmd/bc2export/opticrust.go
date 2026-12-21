package main

// The sight variants of the Rust port (OpenBC2, wave 49 optics): common/optics/optics.json.
// Chain (the JS generator scripts/build-optics-data.js, which this replaces): <Dir>/<main>.dbx SoldierWeaponData.Specializations[].WeaponAsset names the
// variant file; a file ending _Kobra is the red dot ("kobra"), one ending _Scoped (or _Scope without MeshZoom1p, Mk14EBR) the ACOG 4x ("acog"),
// and a _Scope file with a MeshZoom1p is a built-in 4x ("scope", MG36).
// Per weapon id of the 46-row manifest, per sight the weapon has:
//   firing         the same block as weapons.json weapons[id].firing (fxfiring.go firingBlock) of the VARIANT file: its own aiming controller
//                  (ZoomLevels: FieldOfView, TransitionTime, FovTransitionTime, LookSpeedMultiplier, RecoilMultiplier, ...), recoil, dispersion
//   zoomRenderFov  SoldierWeaponData.ZoomRenderFov of the variant (the 1P weapon pass FOV while zoomed)
//   hiddenBones    SoldierWeaponData.WeaponStates[0].HiddenBones1p of the variant (the iron-sight joints the original hides when the sight is on)
//   dbx            the variant partition
//   meshZoom1p     the built-in scope's WeaponStates[0].MeshZoom1p partition, when present
// A weapon without a sight variant has no entry. Run: bc2export audio --only opticrust --out <data root>.

import (
	"encoding/json"
	"fmt"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "opticrust", dir: "common/optics", build: buildOpticRust})
}

func buildOpticRust(a *audioCtx) ([]audioFile, error) {
	raw, err := weaponsFile("", "weapon-manifest.json")
	if err != nil {
		return nil, err
	}
	var manifest fxrustManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, err
	}
	r := &fxrustRun{a: a, d: newB3Dbx(a)}
	dump := &projDump{a: a}
	weapons := om()
	counts := map[string]int{}
	for _, wr := range manifest.Weapons {
		main := wr.DbxMain
		if main == "" {
			main = wr.DbxDir
		}
		mainPart := "Objects/Weapons/Handheld/" + wr.DbxDir + "/" + main
		p := r.d.load(mainPart)
		if p == nil {
			return nil, fmt.Errorf("%s: partition %s not found", wr.ID, mainPart)
		}
		var sw *b3Inst
		for _, g := range p.order {
			if p.inst[g].typ == "GameSharedResources.SoldierWeaponData" {
				sw = p.inst[g]
				break
			}
		}
		if sw == nil {
			return nil, fmt.Errorf("%s: %s has no SoldierWeaponData", wr.ID, mainPart)
		}
		specs, _ := sw.f.get("Specializations").([]any)
		sights := om()
		for _, e := range specs {
			ref := fxRefOf(fxObj(e).get("WeaponAsset"))
			if ref == "" {
				continue
			}
			vsw, vpart := r.variantWeapon(ref, mainPart)
			if vsw == nil {
				return nil, fmt.Errorf("%s: Specializations WeaponAsset %q has no SoldierWeaponData", wr.ID, ref)
			}
			lower := strings.ToLower(vpart)
			kind := ""
			switch {
			case strings.HasSuffix(lower, "_kobra"):
				kind = "kobra"
			case strings.HasSuffix(lower, "_scoped"):
				kind = "acog"
			case strings.HasSuffix(lower, "_scope"):
				// a _Scope file with a MeshZoom1p is a built-in scope (MG36: Scope_Mesh); without one it mounts the ACOG model in Meshes1p (Mk14EBR: acog_4x)
				kind = "acog"
				if states, _ := vsw.f.get("WeaponStates").([]any); len(states) > 0 && fxRefOf(fxObj(states[0]).get("MeshZoom1p")) != "" {
					kind = "scope"
				}
			default:
				continue // slug / frag variants are not sights
			}
			if _, dup := sights.get(kind); dup {
				return nil, fmt.Errorf("%s: two %s variants", wr.ID, kind)
			}
			fi, fpart, _ := r.d.resolve(fxRefOf(vsw.f.get("WeaponFiring")), vpart)
			if fi == nil {
				return nil, fmt.Errorf("%s %s: WeaponFiring does not resolve", wr.ID, kind)
			}
			fn, fnPart, _ := r.d.resolve(fxRefOf(fi.f.get("PrimaryFire")), fpart)
			if fn == nil {
				return nil, fmt.Errorf("%s %s: PrimaryFire does not resolve", wr.ID, kind)
			}
			firing, err := r.firingBlock(wr.ID+"/"+kind, vsw, vpart, fi, fpart, fn, fnPart)
			if err != nil {
				return nil, err
			}
			hidden := any([]any{})
			var zoomMesh string
			if states, _ := vsw.f.get("WeaponStates").([]any); len(states) > 0 {
				state := fxObj(states[0])
				if v := dump.value(state.get("HiddenBones1p"), vpart); v != nil {
					hidden = v
				}
				if ref := fxRefOf(state.get("MeshZoom1p")); kind == "scope" && ref != "" {
					zoomMesh = r.canon(b3Dir(ref))
				}
			}
			sight := om("dbx", r.canon(vpart), "zoomRenderFov", fxNum(b3Num(vsw.f.get("ZoomRenderFov"))), "hiddenBones", hidden, "firing", firing)
			if zoomMesh != "" {
				sight.set("meshZoom1p", zoomMesh)
			}
			sights.set(kind, sight)
			counts[kind]++
		}
		if len(sights.keys) > 0 {
			weapons.set(wr.ID, sights)
		}
	}
	notes := "weapons.<id>.<kobra|acog|scope> = the sight variant file of the weapon (SoldierWeaponData.Specializations[].WeaponAsset for _Kobra, _Scoped or BU_lmg_MG36_Scope): firing = the weapons.json firing block of that file (aiming.ZoomLevels = the sight's own zoom levels, last = ADS), zoomRenderFov, hiddenBones = WeaponStates[0].HiddenBones1p (skeleton joint names), dbx = the variant partition, meshZoom1p = the built-in scope's WeaponStates[0].MeshZoom1p partition when present. A weapon without a sight has no entry."
	doc := om("version", 2, "notes", notes, "weapons", weapons)
	js := append(pyDump(doc, true), '\n')
	prov := bt(fmt.Sprintf(`# data/common/optics provenance (opticrust)

Generated by §bc2export audio --only opticrust§ (bc2-exporter, opticrust.go; deterministic, no timestamps). Derived data; read from the game archives (dbx/objects/weapons/handheld).
Why: the sight variants' zoom levels / firing blocks for the Rust port (replaces the generated JS table client/weapon-optics.js).

| file | bytes | sha256 | content |
|---|---|---|---|
| optics.json | %d | %s | %d weapons, kobra %d, acog %d, scope %d |
`, len(js), sha256Hex(js), len(weapons.keys), counts["kobra"], counts["acog"], counts["scope"]))
	fmt.Printf("[opticrust] weapons %d kobra %d acog %d scope %d bytes %d\n", len(weapons.keys), counts["kobra"], counts["acog"], counts["scope"], len(js))
	return []audioFile{{"common/optics/optics.json", js}, {"common/optics/PROVENANCE-opticrust.md", []byte(prov)}}, nil
}

// variantWeapon is the first SoldierWeaponData of the partition a WeaponAsset ref names (the JS generator's weaponAsset(file)).
func (r *fxrustRun) variantWeapon(ref, cur string) (*b3Inst, string) {
	_, part, _ := r.d.resolve(ref, cur)
	if part == "" {
		return nil, ""
	}
	p := r.d.load(part)
	if p == nil {
		return nil, ""
	}
	for _, g := range p.order {
		if p.inst[g].typ == "GameSharedResources.SoldierWeaponData" {
			return p.inst[g], part
		}
	}
	return nil, ""
}

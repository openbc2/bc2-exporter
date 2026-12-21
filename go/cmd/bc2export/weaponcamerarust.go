package main

// The first-person weapon lag rows of the Rust port (OpenBC2 w108-lagsprings): common/fx/weapon-cameras.json.
//   cameras.<name>   GameSharedResources.FirstPersonCameraData, all fields, dbx names (name = the file name of its partition, lower case:
//                    assaultweaponcamera, defaultweaponcamera, ...); WeaponSpringEffect / CameraSpringEffect = the referenced
//                    WeaponLagSpringEffectData rows in place of the refs (null when the ref is null); vectors are [x, y, z]
//   weapons.<name>   SoldierWeaponData.FirstPersonCamera of every partition below Objects/Weapons/Handheld/ (file name, lower case:
//                    us_rif_xm8c, c4_explosives, handgrenade, knife, ...) -> the camera name
// Run: bc2export audio --only weaponcamerarust --out <data root>.

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "weaponcamerarust", dir: "common/fx", build: buildWeaponCameraRust})
}

// weaponCameraTrim cuts the padding float of every dbx vec3 ([x, y, z, pad]) in a dumped row.
func weaponCameraTrim(x any) any {
	switch v := x.(type) {
	case []any:
		if len(v) == 4 {
			return v[:3]
		}
	case *omap:
		for i, k := range v.keys {
			v.set(k, weaponCameraTrim(v.vals[i]))
		}
	}
	return x
}

func buildWeaponCameraRust(a *audioCtx) ([]audioFile, error) {
	d := newProjDbx(newB3Dbx(a))
	dump := &projDump{a: a}
	var names []string
	for k := range a.sc.store.index {
		if strings.HasPrefix(k, "objects/weapons/handheld/") && strings.HasSuffix(k, ".dbx") {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	cameras, weapons := om(), om()
	for _, k := range names {
		part := strings.TrimSuffix(k, ".dbx")
		p := d.load(part)
		if p == nil {
			return nil, fmt.Errorf("partition %s cannot be read", part)
		}
		for _, guid := range p.order {
			in := p.inst[guid]
			if in.typ != "GameSharedResources.SoldierWeaponData" || fxRefOf(in.f.get("FirstPersonCamera")) == "" {
				continue
			}
			camera, cpart, err := gadgetFollow(a, d, part, part, "FirstPersonCamera", in.f.get("FirstPersonCamera"), "FirstPersonCameraData", true)
			if err != nil {
				return nil, err
			}
			id, cid := path.Base(part), strings.ToLower(path.Base(cpart))
			if old, seen := weapons.get(id); seen && old != cid {
				return nil, fmt.Errorf("%s: two cameras, %v and %s", id, old, cid)
			}
			weapons.set(id, cid)
			if _, seen := cameras.get(cid); seen {
				continue
			}
			row := dump.obj(camera.f, cpart, projSkipEntity)
			for _, key := range []string{"WeaponSpringEffect", "CameraSpringEffect"} {
				spring, spart, err := gadgetFollow(a, d, cid, cpart, key, camera.f.get(key), "WeaponLagSpringEffectData", false)
				if err != nil {
					return nil, err
				}
				if spring != nil {
					row.set(key, dump.obj(spring.f, spart, projSkipEntity))
				}
			}
			cameras.set(cid, weaponCameraTrim(row))
		}
	}
	js := append(pyDump(om("version", 1, "cameras", cameras, "weapons", weapons), true), '\n')
	fmt.Printf("[weaponcamera] cameras %d weapons %d bytes %d\n", len(cameras.keys), len(weapons.keys), len(js))
	return []audioFile{{"common/fx/weapon-cameras.json", js}}, nil
}

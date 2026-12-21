package main

// The dangling parts of the Rust port (OpenBC2 w109-gear): common/fx/fake-physics.json. Every instance below Objects/Soldiers,
// Objects/Vehicles and Objects/Weapons/Handheld that carries fake physics, in partition order:
//   bones[]   one per owner with a non-empty BoneFakePhysics list: partition (lower case), type and guid of the owner (SoldierEntityData,
//             SkinnedMeshComponentData, TrackComponentData, SoldierWeaponData), weapon_state = the WeaponStates index of a weapon's list, its Name / Mesh / Skeleton where it has them, and rows[]
//             = BoneFakePhysicsData in list order: BoneName, BoneId, FakePhysics (null or the row: "type" FakeHingeData / FakeSpringData + every
//             field, dbx names, vectors [x, y, z], ChildFakePhysics nested the same way)
//   loose[]   one per owner with a LoosePartPhysics* field: partition, type, guid, field, rows[] = the LoosePartPhysicsData /
//             NetworkableLoosePartPhysicsData with their FakePhysics nested
// Run: bc2export audio --only fakephysicsrust --out <data root>.

import (
	"fmt"
	"sort"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "fakephysicsrust", dir: "common/fx", build: buildFakePhysicsRust})
}

// fakePhysicsRow dumps one referenced row with the fake physics rows it names in place of the refs; nil for a null ref.
func fakePhysicsRow(a *audioCtx, d *projDbx, dump *projDump, part string, ref any, depth int) (any, error) {
	if fxRefOf(ref) == "" {
		return nil, nil
	}
	if depth > 8 {
		return nil, fmt.Errorf("%s: fake physics nested deeper than 8", part)
	}
	in, ipart, err := projResolve(a, d, part, ref)
	if err != nil {
		return nil, err
	}
	out := om("type", shortType(in.typ))
	row := weaponCameraTrim(dump.obj(in.f, ipart, nil)).(*omap)
	for i, k := range row.keys {
		out.set(k, row.vals[i])
	}
	for _, key := range []string{"FakePhysics", "ChildFakePhysics"} {
		if fxRefOf(in.f.get(key)) == "" {
			continue
		}
		child, err := fakePhysicsRow(a, d, dump, ipart, in.f.get(key), depth+1)
		if err != nil {
			return nil, err
		}
		out.set(key, child)
	}
	return out, nil
}

func buildFakePhysicsRust(a *audioCtx) ([]audioFile, error) {
	d := newProjDbx(newB3Dbx(a))
	dump := &projDump{a: a}
	var names []string
	for k := range a.sc.store.index {
		if !strings.HasSuffix(k, ".dbx") {
			continue
		}
		for _, dir := range []string{"objects/soldiers/", "objects/vehicles/", "objects/weapons/handheld/"} {
			if strings.HasPrefix(k, dir) {
				names = append(names, k)
			}
		}
	}
	sort.Strings(names)
	bones, loose := []any{}, []any{}
	boneRows, looseRows := 0, 0
	for _, k := range names {
		part := strings.TrimSuffix(k, ".dbx")
		p := d.load(part)
		if p == nil {
			return nil, fmt.Errorf("partition %s cannot be read", part)
		}
		for _, guid := range p.order {
			in := p.inst[guid]
			// the instance's own lists, then those of its WeaponStates (SoldierWeaponData)
			type fakeField struct {
				obj   *b3Obj
				key   string
				state int
			}
			var fields []fakeField
			for _, key := range in.f.keys {
				fields = append(fields, fakeField{in.f, key, -1})
			}
			states, _ := in.f.get("WeaponStates").([]any)
			for i, state := range states {
				if so, ok := state.(*b3Obj); ok {
					for _, key := range so.keys {
						fields = append(fields, fakeField{so, key, i})
					}
				}
			}
			for _, ff := range fields {
				field := ff.key
				isBones := field == "BoneFakePhysics"
				if !isBones && !strings.HasPrefix(field, "LoosePartPhysics") {
					continue
				}
				refs, isList := ff.obj.get(field).([]any)
				if !isList {
					refs = []any{ff.obj.get(field)}
				}
				rows := []any{}
				for _, ref := range refs {
					row, err := fakePhysicsRow(a, d, dump, part, ref, 0)
					if err != nil {
						return nil, fmt.Errorf("%s %s: %v", part, field, err)
					}
					if row != nil {
						rows = append(rows, row)
					}
				}
				if len(rows) == 0 {
					continue
				}
				owner := om("partition", part, "type", shortType(in.typ), "guid", strings.ToUpper(guid))
				if ff.state >= 0 {
					owner.set("weapon_state", ff.state)
				}
				for _, key := range []string{"Name", "Mesh", "Skeleton"} {
					if x := in.f.get(key); x != nil {
						if v := dump.value(x, part); v != nil {
							owner.set(key, v)
						}
					}
				}
				if isBones {
					owner.set("rows", rows)
					bones = append(bones, owner)
					boneRows += len(rows)
				} else {
					owner.set("field", field)
					owner.set("rows", rows)
					loose = append(loose, owner)
					looseRows += len(rows)
				}
			}
		}
	}
	js := append(pyDump(om("version", 1, "bones", bones, "loose", loose), true), '\n')
	fmt.Printf("[fakephysics] bone owners %d rows %d, loose part owners %d rows %d, bytes %d\n", len(bones), boneRows, len(loose), looseRows, len(js))
	return []audioFile{{"common/fx/fake-physics.json", js}}, nil
}

package main

// anim-rust: masks.json (InfluenceMapData), skeleton.json (ske01 + its dbx), soldier-collision.json.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"bc2export/internal/dbx"
)

func arF(v any) float64 {
	switch x := v.(type) {
	case arF32:
		return float64(x)
	case int32:
		return float64(x)
	case int:
		return float64(x)
	}
	return 0
}

func arStr(v any) string { s, _ := v.(string); return s }

func arList(v any) []any { l, _ := v.([]any); return l }

// arInstances dumps every instance of a dbx in partition order (refs into the partition inlined).
func (a *arCtx) arInstances(name string) ([]any, *arDbx, error) {
	root, err := a.dbxRoot(name)
	if err != nil {
		return nil, nil, err
	}
	d := newArDbx(a, root)
	var out []any
	for _, p := range root.Children {
		for _, in := range p.Children {
			out = append(out, d.value(in))
		}
	}
	return out, d, nil
}

func arMasks(a *arCtx) ([]byte, int, error) {
	var names []string
	have := map[string]bool{}
	for _, st := range []*store{a.ms, a.ws} {
		for _, e := range st.all {
			l := strings.ToLower(e.Name)
			if strings.HasPrefix(l, "characters/influencemaps/") && strings.HasSuffix(l, ".dbx") && !have[l] {
				have[l] = true
				names = append(names, strings.TrimSuffix(e.Name, ".dbx"))
			}
		}
	}
	sort.Strings(names)
	maps := &arObj{}
	for _, n := range names {
		root, err := a.dbxRoot(n)
		if err != nil {
			return nil, 0, err
		}
		d := newArDbx(a, root)
		for _, in := range d.instances("Animation.InfluenceMapData") {
			v, _ := d.value(in).(*arObj)
			if v == nil {
				continue
			}
			w := make([]arF32, len(a.sk.bones))
			var unknown []string
			listed := 0
			for _, it := range arList(v.get("BoneWeightMap")) {
				o, _ := it.(*arObj)
				if o == nil {
					continue
				}
				bn := arStr(o.get("BoneName"))
				i, ok := a.sk.byName[bn]
				if !ok {
					unknown = append(unknown, bn)
					continue
				}
				w[i] = arF32(arF(o.get("Weight")))
				listed++
			}
			m := &arObj{}
			m.set("listed", listed)
			m.set("unknown_bones", unknown)
			m.set("weights", w)
			maps.set(n, m)
		}
	}
	doc := &arObj{}
	doc.set("version", 1)
	doc.set("notes", []string{
		"maps: game path of the Characters/InfluenceMaps dbx -> Animation.InfluenceMapData.BoneWeightMap (InfluenceMapBoneData {BoneName, Weight})",
		"weights[i] = weight of ske01 bone i (skeleton.json order); bones the map does not list are 0; unknown_bones = listed names that are not ske01 bones",
	})
	doc.set("maps", maps)
	b, err := json.Marshal(doc)
	return append(b, '\n'), len(maps.keys), err
}

func arSkeleton(a *arCtx) ([]byte, error) {
	bones := make([]any, len(a.sk.bones))
	for i, b := range a.sk.bones {
		o := &arObj{}
		o.set("name", b.name)
		o.set("parent", b.parent)
		o.set("position", b.pos[:])
		o.set("orientation", b.ori[:])
		o.set("inverse", b.inv[:])
		bones[i] = o
	}
	ske, _, err := a.arInstances(solSkeleton)
	if err != nil {
		return nil, err
	}
	tree3p, _, err := a.arInstances("Objects/Soldiers/Common/DefaultSoldierAnimTree3p")
	if err != nil {
		return nil, err
	}
	doc := &arObj{}
	doc.set("version", 1)
	doc.set("notes", []string{
		"bones: Characters/Skeletons/ske01 (GrannyModel), parents before children; position / orientation = local bind TRS (x y z, qx qy qz qw), values rounded to 7 digits like the anim export; inverse = InverseWorldTransform, 16 floats as stored (row-major, translation in the last row)",
		"ske01_dbx: every instance of Characters/Skeletons/ske01.dbx (SkeletonAsset, SoldierIKData, BonePriority, ProceduralLeaning ...); soldier_anim_tree_3p: Objects/Soldiers/Common/DefaultSoldierAnimTree3p.dbx (SharedSoldierAnimationTreeData: MinMoveSpeed, MovementCycleScaleFactor, UpperBodyRotation ...)",
		"dbx values: refs inside the partition are inlined, other refs are '<game path>/<guid>'; 4-byte numbers carry no type in the dbx: exponent bits 0 or 255 -> int, else float32; 1-byte values -> bool; vec3 padding 0xCDCDCDCD dropped",
	})
	doc.set("bones", bones)
	doc.set("ske01_dbx", ske)
	doc.set("soldier_anim_tree_3p", tree3p)
	b, err := json.Marshal(doc)
	return append(b, '\n'), err
}

func arCollision(a *arCtx) ([]byte, error) {
	const dir = "Objects/Soldiers/Common/"
	bone, _, err := a.arInstances(dir + "DefaultSoldierCollision")
	if err != nil {
		return nil, err
	}
	fake, _, err := a.arInstances(dir + "DefaultFakeSoldierCollision")
	if err != nil {
		return nil, err
	}
	head, _, err := a.arInstances(dir + "DefaultSoldierHeadCollision")
	if err != nil {
		return nil, err
	}
	var caps []any
	for _, in := range bone {
		o, _ := in.(*arObj)
		if o == nil || arStr(o.get("$type")) != "GameSharedResources.SoldierBoneCollisionData" {
			continue
		}
		for _, it := range arList(o.get("BoneCollisionData")) {
			c, _ := it.(*arObj)
			if c == nil {
				continue
			}
			name := arStr(c.get("BoneName"))
			idx, ok := a.sk.byName[name]
			if !ok {
				return nil, fmt.Errorf("capsule bone %q not in ske01", name)
			}
			off := arList(c.get("CapsuleOffset"))
			if len(off) < 3 {
				return nil, fmt.Errorf("capsule %s: offset", name)
			}
			mat := arStr(c.get("Material"))
			zone := "Body"
			if mat == "SoldierHead" {
				zone = "Head"
			}
			r := &arObj{}
			r.set("bone", name)
			r.set("bone_index", idx)
			r.set("material", mat)
			r.set("zone", zone)
			r.set("axis", c.get("BoneAxis"))
			r.set("length", c.get("CapsuleLength"))
			r.set("radius", c.get("CapsuleRadius"))
			r.set("offset", off[:3])
			caps = append(caps, r)
		}
	}
	if len(caps) != 9 {
		return nil, fmt.Errorf("DefaultSoldierCollision: %d capsules, expected 9", len(caps))
	}
	nFake := 0
	for _, in := range fake {
		if o, _ := in.(*arObj); o != nil {
			nFake += len(arList(o.get("FakePoses")))
		}
	}
	if nFake != 19 {
		return nil, fmt.Errorf("DefaultFakeSoldierCollision: %d fake poses, expected 19", nFake)
	}
	doc := &arObj{}
	doc.set("version", 1)
	doc.set("notes", []string{
		"capsules: Objects/Soldiers/Common/DefaultSoldierCollision (SoldierBoneCollisionData.BoneCollisionData) in file order; bone_index = ske01 index; zone = Head for material SoldierHead, else Body; offset = CapsuleOffset x y z (its 4th float is 0 in the data and dropped); length / radius in m; axis = BoneAxis",
		"bone_collision / fake_collision / head_collision: every instance of DefaultSoldierCollision, DefaultFakeSoldierCollision (19 FakePoses) and DefaultSoldierHeadCollision as dbx values (refs inside the partition inlined; 4-byte numbers: exponent bits 0 or 255 -> int, else float32; 1-byte values -> bool; 0xCDCDCDCD vec3 padding dropped)",
	})
	doc.set("capsules", caps)
	doc.set("bone_collision", bone)
	doc.set("fake_collision", fake)
	doc.set("head_collision", head)
	b, err := json.Marshal(doc)
	return append(b, '\n'), err
}

// arLoad: kit -> weapon partitions, weapon partition -> anim trees (canonical game paths).
type arLoad struct {
	kits    map[string][]string
	weapons map[string][]string
}

// arLoadout reads the kit dbx files (the ones worldsoldiers readKit reads) and follows the handheld refs to the anim trees.
func arLoadout(a *arCtx) (*arLoad, error) {
	const hh = "objects/weapons/handheld/"
	lo := &arLoad{kits: map[string][]string{}, weapons: map[string][]string{}}
	refsOf := map[string][]string{}
	refs := func(part string) []string {
		if r, ok := refsOf[part]; ok {
			return r
		}
		var out []string
		if root, err := a.dbxRoot(part); err == nil {
			out = dbx.References(root)
		}
		refsOf[part] = out
		return out
	}
	for _, team := range solTeams {
		for _, kit := range solKits {
			for _, pre := range []string{"", "UPG_"} {
				name := "Objects/Soldiers/" + team + "/" + pre + solKitFiles[kit]
				if a.info(name+".dbx") == nil {
					return nil, fmt.Errorf("kit %s not in the archives", name)
				}
				var ws []string
				for _, r := range refs(name) {
					if strings.HasPrefix(r, hh) && !strings.Contains(r, "animtree") {
						ws = append(ws, a.canon(r+"/x"))
					}
				}
				lo.kits[name] = ws
				for _, w := range ws {
					if _, done := lo.weapons[w]; done {
						continue
					}
					trees := map[string]bool{}
					seen := map[string]bool{strings.ToLower(w): true}
					level := []string{strings.ToLower(w)}
					for depth := 0; depth < 2 && len(level) > 0; depth++ {
						var nextLevel []string
						for _, p := range level {
							for _, r := range refs(p) {
								if !strings.HasPrefix(r, hh) || seen[r] {
									continue
								}
								seen[r] = true
								if strings.Contains(r, "animtree") {
									trees[a.canon(r+"/x")] = true
								} else {
									nextLevel = append(nextLevel, r)
								}
							}
						}
						level = nextLevel
					}
					list := []string{}
					for t := range trees {
						list = append(list, t)
					}
					sort.Strings(list)
					lo.weapons[w] = list
				}
			}
		}
	}
	return lo, nil
}

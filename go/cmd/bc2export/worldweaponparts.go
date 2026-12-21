package main

import (
	"math"
	"strings"
)

// weapon_parts.json (next to weapons.json): which vertices of a held 3P weapon hang on a joint of their own (bipod legs, levers, slings).
// The models in weapons.bin are placed as one rigid piece by the weapon's HandsIkPose; the game still steps BoneFakePhysics rows on these
// joints (fake-physics.json). Per model: {bone, name, place [t 3, q 4] (the joint in the model's space = the soldier's bind space),
// vertices [[first, count], ...] (vertices of the model whose heaviest joint is this one)}. Consumer: bc2-data weapons3p.rs.
func wModelParts(asm *wAssembly, skeleton []wBone, names []string, batch *wBatch, prims []*wPrim) []any {
	runs := map[string][][2]int{}
	for i, s := range batch.subsets {
		p := prims[i]
		count := len(p.positions) / 3
		if count == 0 {
			continue
		}
		per := len(p.bones) / count
		for k, v := range s.order {
			best := -1
			for j := v * per; j < (v+1)*per; j++ {
				if p.weights[j] > 0 && (best < 0 || p.weights[j] > p.weights[best]) {
					best = j
				}
			}
			if best < 0 {
				continue
			}
			name := names[p.bones[best]]
			if !strings.HasPrefix(name, "jntWpn") || name == wAttachBone || name == "jntWpn_0" {
				continue
			}
			vertex := s.base + k
			list := runs[name]
			if n := len(list); n > 0 && list[n-1][0]+list[n-1][1] == vertex {
				list[n-1][1]++
			} else {
				list = append(list, [2]int{vertex, 1})
			}
			runs[name] = list
		}
	}
	out := []any{}
	for _, name := range wSortedKeys(runs) {
		bone := wIndexOf(names, name)
		place := wRigidInverse(wGrannyInverseBind(skeleton[bone].inverse))
		if asm != nil {
			if moved := asm.skin[bone]; moved != nil {
				place = wmul(*moved, place)
			}
		}
		at := []float64{}
		for r := 0; r < 3; r++ {
			at = append(at, math.Round(place[r][3]*1e6)/1e6)
		}
		at = append(at, wQuaternionOf(place)...)
		spans := []any{}
		for _, r := range runs[name] {
			spans = append(spans, []any{r[0], r[1]})
		}
		out = append(out, om("bone", bone, "name", name, "place", at, "vertices", spans))
	}
	return out
}

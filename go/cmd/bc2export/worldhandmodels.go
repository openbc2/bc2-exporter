package main

// Port of the earlier browser prototype: the part `hand-models` of `bc2export world` (named in --only; a run without
// --only does not include it). Remote-soldier hand models of the gadgets weapons.json does not have (C4 charge, C4 detonator, defibrillator):
// <data root>/common/hand-models/weapons-extra.{json,bin} + textures/N.dds + <data root>/common/PROVENANCE-hand-models.md. Same per-mesh
// steps as the weapons part (LOD0 without ZOnly, skin by the pose, fallback colour map, merged draw groups), from the map's own export.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var wHandTiles = regexp.MustCompile(`(?i)(BrushedMetal|DirtMask|Msk_|^Dt_|^Nm_)`)

const wHandDir = "Objects/Weapons/Handheld"

type wHandModel struct {
	key, mesh, folder string
	parts             [][2]string // (part model key, bone name); nil: one rigid model assembled by the pose
}

var wHandModels = []wHandModel{
	{"c4", wHandDir + "/C4_Explosives/C4_Explosives_Mesh3p", "C4_Explosives", nil},
	{"c4_detonator", wHandDir + "/C4_Detonator/C4_Detonator_Mesh3p", "C4_Detonator", [][2]string{
		{"c4_detonator", "jntWpn_1"}, {"c4_detonator_2", "jntWpn_2"}, {"c4_detonator_3", "jntWpn_3"}, {"c4_detonator_4", "jntWpn_4"},
		{"c4_detonator_5", "jntWpn_5"}, {"c4_detonator_6", "jntWpn_6"}}},
	{"at_mine", wHandDir + "/AT_Mine/AT_Mine_Mesh", "AT_Mine", nil}, // the original has one mesh for 1P and 3P (Meshes3p = AT_Mine_Mesh)
	{"defibrillator", wHandDir + "/Defibrillator/Defibrillator_Mesh", "Defibrillator", [][2]string{
		{"defibrillator", "jntWpn_1"}, {"defibrillator_2", "jntWpn_2"}}},
}

// wSplitByBone is split_by_bone: the triangles whose vertices are skinned mostly to `bone` (a triangle never mixes parts).
func wSplitByBone(p *wPrim, names []string, bone string, boneNames map[string]bool) (*wPrim, error) {
	count := len(p.positions) / 3
	per := len(p.bones) / count
	owner := func(v int) string {
		best, name := 0.0, ""
		for k := 0; k < per; k++ {
			w := p.weights[v*per+k]
			if w > 0 {
				n := names[p.bones[v*per+k]]
				if w > best || (w == best && n > name) {
					best, name = w, n
				}
			}
		}
		return name
	}
	sub := *p
	sub.triangles = nil
	for _, t := range p.triangles {
		o := owner(t[0])
		if owner(t[1]) != o || owner(t[2]) != o || !boneNames[o] {
			return nil, fmt.Errorf("triangle across bones")
		}
		if o == bone {
			sub.triangles = append(sub.triangles, t)
		}
	}
	return &sub, nil
}

func worldHandModels(c *worldCtx) error {
	e, err := c.weaponExport(c.mapName)
	if err != nil {
		return err
	}
	skelDoc, err := readPyJSON(foldPath(e.dir, wSkeleton1))
	if err != nil {
		return err
	}
	skeleton := wSkeleton(skelDoc)
	names := make([]string, len(skeleton))
	for i, b := range skeleton {
		names[i] = b.name
	}
	attach := wIndexOf(names, wAttachBone)
	lib := newWLib([]*wExport{e})
	dataRoot := filepath.Dir(filepath.Dir(c.root))
	outDir := filepath.Join(dataRoot, "common", "hand-models")
	// original DX9 draws (Rust port), as the weapons part: rows of this run's level, their textures into hand-models/layers
	orig, err := newOrigDraws(c.game, c.mapName, filepath.Join(c.tmp, "t2dump"), c.st)
	if err != nil {
		return err
	}
	olib, err := newSolTextures(c.st, filepath.Join(outDir, "layers"))
	if err != nil {
		return err
	}
	blob := &wBlob{}
	models := newOmap()
	type srcRow struct{ name, glb, sha, pose string }
	var sources []srcRow
	for _, hm := range wHandModels {
		stem, ok := e.stems[strings.ToLower(hm.mesh)]
		if !ok {
			return fmt.Errorf("%s: mesh %s not in the export", hm.key, hm.mesh)
		}
		g, err := e.glb(stem)
		if err != nil {
			return err
		}
		glbRel := "meshes/" + treeRel(stem) + ".glb"
		glbBytes, err := os.ReadFile(filepath.Join(e.meshRoot(), filepath.FromSlash(glbRel)))
		if err != nil {
			return err
		}
		posePath, ok := e.poses[strings.ToLower(hm.folder)+"/3p"]
		if !ok {
			return fmt.Errorf("%s: no 3P HandsIkPose", hm.key)
		}
		prims := wLoadMesh(g)
		usedBones := newOmap()
		for _, p := range prims {
			for i, b := range p.bones {
				if p.weights[i] > 0.01 {
					n, _ := usedBones.get(names[b])
					k, _ := n.(int)
					usedBones.set(names[b], k+1)
				}
			}
		}
		restMuzzle, restBounds := wMuzzleOf(wUsedPositions(prims))
		pb, err := os.ReadFile(posePath)
		if err != nil {
			return err
		}
		poseDoc, err := decodePy(pb)
		if err != nil {
			return err
		}
		pose, odd := wReadPose(poseDoc)
		asm := newWAssembly(skeleton, attach, pose)
		usage := map[string]*wUsage{}
		assembled := asm.moves() && hm.parts == nil // a part-by-part model stays in the rest pose
		if assembled {
			for _, p := range prims {
				asm.apply(p, names, usage)
			}
		}
		type group struct {
			key, bone string
			prims     []*wPrim
		}
		var groups []group
		if hm.parts != nil {
			boneNames := map[string]bool{}
			for _, p := range hm.parts {
				boneNames[p[1]] = true
			}
			for _, p := range hm.parts {
				var sub []*wPrim
				for _, pr := range prims {
					s, err := wSplitByBone(pr, names, p[1], boneNames)
					if err != nil {
						return fmt.Errorf("%s: %w", hm.key, err)
					}
					sub = append(sub, s)
				}
				groups = append(groups, group{p[0], p[1], sub})
			}
		} else {
			groups = []group{{hm.key, wAttachBone, prims}}
		}
		round4 := func(b [][2]float64) []any {
			out := []any{}
			for _, p := range b {
				out = append(out, []float64{pyRound(p[0], 4), pyRound(p[1], 4)})
			}
			return out
		}
		poseRel, _ := filepath.Rel(e.dir, posePath)
		poseRel = filepath.ToSlash(poseRel)
		for _, gr := range groups {
			var planned []wPlanned
			var shaderNames []string
			for _, p := range gr.prims {
				if len(p.triangles) == 0 {
					continue
				}
				shaderName := "None"
				if s := p.extra("shader"); s != nil {
					shaderName = oStr(s)
				}
				var plan *wPlan
				if textures, ok := e.shaderTextures(hm.mesh + "/" + shaderName); ok {
					var kept []string
					for _, t := range textures {
						base := t[strings.LastIndex(t, "/")+1:]
						if !wNotDiffuseName.MatchString(base) && !wHandTiles.MatchString(base) {
							kept = append(kept, t)
						}
					}
					colour, err := choosePaths(lib, kept)
					if err != nil {
						return err
					}
					plan = &wPlan{mapTex: -1}
					if colour != "" {
						if plan.mapTex, err = lib.use(colour); err != nil {
							return err
						}
					}
				}
				planned = append(planned, wPlanned{-1, plan, p})
				if s := p.extra("shader"); s != nil {
					shaderNames = append(shaderNames, oStr(s))
				} else {
					shaderNames = append(shaderNames, "")
				}
			}
			idx := make([]int, len(planned))
			for i := range idx {
				idx[i] = i
			}
			mapKey := func(pl wPlanned) [2]int {
				if pl.plan == nil || pl.plan.mapTex < 0 {
					return [2]int{1, 0}
				}
				return [2]int{0, pl.plan.mapTex}
			}
			sort.SliceStable(idx, func(i, j int) bool {
				a, b := mapKey(planned[idx[i]]), mapKey(planned[idx[j]])
				if a[0] != b[0] {
					return a[0] < b[0]
				}
				return a[1] < b[1]
			})
			batch := newWBatch()
			shaders := []any{}
			subPrims := make([]*wPrim, 0, len(idx))
			for _, i := range idx {
				batch.add(planned[i].prim, planned[i].plan)
				shaders = append(shaders, shaderNames[i])
				subPrims = append(subPrims, planned[i].prim)
			}
			batch.finishUVs()
			draws, elems, err := wOrigDraws(orig, olib, hm.mesh, batch, subPrims)
			if err != nil {
				return err
			}
			pos64 := make([]float64, len(batch.positions))
			for i, v := range batch.positions {
				pos64[i] = float64(v)
			}
			muzzle, bounds := wMuzzleOf(pos64)
			var grip any
			if gr.key == hm.key {
				if gp := wGrip(poseDoc, skeleton, names, attach); gp != nil {
					gp.set("ik", false) // Hgr clip set: the arms keep the clip
					grip = gp
				}
			}
			type mgroup struct{ first, count, mapTex int }
			var mg []mgroup
			for _, s := range batch.subsets {
				if n := len(mg); n > 0 && mg[n-1].mapTex == s.mapTex && mg[n-1].first+mg[n-1].count == s.first {
					mg[n-1].count += s.count
				} else {
					mg = append(mg, mgroup{s.first, s.count, s.mapTex})
				}
			}
			subsets := []any{}
			for _, x := range mg {
				var mp any
				if x.mapTex >= 0 {
					mp = x.mapTex
				}
				subsets = append(subsets, om("first", x.first, "count", x.count, "mat", nil, "map", mp))
			}
			other := newOmap()
			for i, k := range usedBones.keys {
				if !strings.HasPrefix(k, "jntWpn") || k == "jntWpn_0" {
					other.set(k, usedBones.vals[i])
				}
			}
			parts := newOmap()
			for _, k := range wSortedKeys(usage) {
				u := usage[k]
				parts.set(k, om("vertices", u.n, "mean_moved", pyRound(u.sum/float64(u.n), 4), "max_moved", pyRound(u.biggest, 4)))
			}
			m := om("mesh", hm.mesh, "vertices", batch.vertexCount(), "indices", len(batch.indices), "triangles", len(batch.indices)/3,
				"bounds", round4(bounds), "muzzle", muzzle, "pose", poseRel, "assembled", assembled,
				"rest_bounds", round4(restBounds), "rest_muzzle", restMuzzle, "flash_joint", nil, "parts_moved", parts,
				"skin_not_on_weapon_joints", other, "subsets", subsets)
			m.set("positions_offset", blob.floats(batch.positions))
			m.set("normals_offset", blob.int8s(batch.normals))
			m.set("uv_offset", blob.floats(batch.uv0))
			m.set("indices_offset", blob.uints(batch.indices))
			m.set("anim_set", "Hgr")
			m.set("slots", newOmap())
			m.set("grip", grip)
			m.set("shaders", shaders)
			if draws != nil {
				m.set("elements_offset", blob.floats(elems)) // as weapons.json: solElemSlots float4 per vertex
				m.set("draws", draws)
			}
			if hm.parts != nil {
				m.set("part_bone", wIndexOf(names, gr.bone))
			}
			models.set(gr.key, m)
		}
		if hm.parts != nil {
			var comp []any
			for _, p := range hm.parts {
				if p[0] != hm.key {
					comp = append(comp, om("model", p[0], "bone", wIndexOf(names, p[1])))
				}
			}
			oGet(models, hm.key).(*omap).set("companions", comp)
		}
		sum := sha256.Sum256(glbBytes)
		note := poseRel
		if len(odd) > 0 {
			note += fmt.Sprintf("; odd tracks %v", odd)
		}
		sources = append(sources, srcRow{hm.key, glbRel, hex.EncodeToString(sum[:]), note})
	}
	meta := om("version", 1, "attach_bone", attach, "attach_bone_name", wAttachBone, "textures", lib.listed, "models", models)
	meta.set("slots", solElemSlots) // w104: float4 element slots per vertex of elements_offset
	meta.set("skipped", orig.skippedList())
	fmt.Printf("hand-models: %d primitives without an original draw\n", len(orig.skipped))
	layers := olib.listed
	if layers == nil {
		layers = []any{}
	}
	meta.set("orig_textures", layers) // files in hand-models/layers/ (as weapons.json orig_textures in weapon_layers/)
	os.RemoveAll(filepath.Join(outDir, "textures"))
	for i, d := range lib.files {
		if err := writeFileMk(filepath.Join(outDir, "textures", fmt.Sprintf("%d.dds", i)), d); err != nil {
			return err
		}
	}
	if err := writeFileMk(filepath.Join(outDir, "weapons-extra.bin"), blob.b); err != nil {
		return err
	}
	if err := writeFileMk(filepath.Join(outDir, "weapons-extra.json"), weaponsJSONDump(meta)); err != nil {
		return err
	}
	var prov strings.Builder
	prov.WriteString("# hand models (C4 charge, C4 detonator, defibrillator) provenance (`bc2export world --only hand-models`, bc2-exporter)\n\n")
	prov.WriteString("- Presentation only. Same record as weapons.json `models`; merged at run time by client/render/hand-models.js. The per-mesh steps are those of the weapons part.\n")
	fmt.Fprintf(&prov, "- Export (scratch): map `%s`. Meshes: C4_Explosives_Mesh3p (-> `c4`), C4_Detonator_Mesh3p (-> `c4_detonator`), Defibrillator_Mesh (the 1P mesh, no *_Mesh3p). The weapon DBX Meshes3p names these meshes (not re-checked here).\n", c.mapName)
	prov.WriteString("- Placement: vertices in the soldier bind space, parts (jntWpn_N) skinned by the weapon HandsIkPose as the weapons part does; runtime matrix = soldier matrix * jntWpn_1 skin matrix.\n")
	prov.WriteString("- Textures: colour map by the fallback rule (OcRGB / EnvMap excluded); BrushedMetal / DirtMask / Msk_ / Dt_ / Nm_ are tiles or masks, not colour.\n- Sources:\n")
	for _, s := range sources {
		m := oGet(models, s.name).(*omap)
		fmt.Fprintf(&prov, "  - `%s`: `%s` sha256 `%s`; pose `%s`; %d vertices / %d triangles, shaders %s\n", s.name, s.glb, s.sha, s.pose, oInt(oGet(m, "vertices")), oInt(oGet(m, "triangles")), weaponsJSONDump(oGet(m, "shaders")))
	}
	fmt.Fprintf(&prov, "- Textures: %s\n", weaponsJSONDump(lib.listed))
	prov.WriteString("- Original draws (Rust port): per model `draws` {first, count, db_key, vs} + `elements_offset` (the original vertex records), textures `orig_textures` in `hand-models/layers/`, as weapons.json (wOrigDraws, worldweaponsmain.go).\n")
	if err := writeFileMk(filepath.Join(dataRoot, "common", "PROVENANCE-hand-models.md"), []byte(prov.String())); err != nil {
		return err
	}
	fmt.Printf("hand-models: %d models, %d textures, bin %d bytes\n", len(models.keys), len(lib.listed), len(blob.b))
	return nil
}

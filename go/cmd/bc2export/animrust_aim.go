package main

// anim-rust: aim.json = what the original's AimNode reads beyond the grid poses (the aim layer, model-space blend and procedural correction: re:S2195, re:S2601): the constant (code 0) tracks of the AimAnimation grids, which aimGrid drops from clips.json,
// and the ResultAnimTreeData.AimControls rows with their AimNode2AimBoneData.

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
)

var arAimFormat = []string{
	"grids: AimAnimation clip game path (as in clips.json) -> constants {ske01 bone index: [px py pz qx qy qz qw]} = the grid's code 0 tracks (one bone-local pose for all 25 grid poses; decoder anim3p_small.go a3DecodeAim), which clips.json leaves out. The original FKs the sampled grid pose from the root through these (Hips is not the bind pose).",
	"controls: tree game path (as in trees.json, baked trees only) -> one row per ResultAnimTreeData.AimControls entry, same order as trees.json aim_controls.",
	"row = {animation, influence_map, position_map (PositionAnimatedBones), min_bone (MinPrimaryAnimationBone: index into animation_bones where the blend starts), animation_bones (PrimaryAnimationBones, ske01 indices), proc_count (PrimaryInfluenceMapBonesProcCount: the first bones of animation_bones still blended beyond lod_far), frames_per_row, limits [LimitALeft, LimitARight, LimitAUp, LimitADown] (rad; left / down negative), exponential_delay (s), aim_strength, lod_near / lod_far / lod_proc [Min, Max] (m), bones}.",
	"bones[i] = AimNode2AimBoneData of AimBones[i]: {bone (AimBoneIndex), position_bone, base_bone (ske01 indices), correct_direction, always_animate, world_rotation (AimBoneWorldRotation: 9 floats, the 3 rows of the row-vector matrix = the aim bone's model rotation in the neutral pose 12), base_offsets (AimPositionBoneBaseTransforms: 25 x [x y z], position_bone minus base_bone in model space per grid pose, row-major like the grid)}.",
}

// aimConstants: the code 0 tracks of a 25-pose grid, ske01 bone -> px py pz qx qy qz qw (nil when the file is not a 25-pose grid).
func (c *a3Ctx) aimConstants(buf []byte) (map[int][]float64, error) {
	aim, err := a3DecodeAim(buf, c.world.bones)
	if err != nil {
		return nil, err
	}
	if aim.poseCount != a3AimPoses {
		return nil, nil
	}
	out := map[int][]float64{}
	for i := range aim.tracks {
		t := &aim.tracks[i]
		if t.bone == "" || t.code != 0 {
			continue
		}
		k := c.world.boneIndex(t.bone)
		if k < 0 {
			continue
		}
		out[k] = append(t.posePos(0), t.poseQuat(0)...)
	}
	return out, nil
}

func acFloats(n *jnode) []arF32 {
	if n == nil {
		return nil
	}
	out := make([]arF32, len(n.Int32))
	for i, v := range n.Int32 {
		out[i] = arF32(math.Float32frombits(uint32(v)))
	}
	return out
}

func acInt(n *jnode) int {
	if v := acInts(n); len(v) == 1 {
		return v[0]
	}
	return -1
}

func acFloat(n *jnode) arF32 {
	if v := acFloats(n); len(v) == 1 {
		return v[0]
	}
	return 0
}

func acBool(n *jnode) bool {
	return n != nil && n.BytesHex != "" && n.BytesHex != "00"
}

// acRange: a {Min, Max} complex.
func acRange(n *jnode) []arF32 {
	f := fields(n)
	return []arF32{acFloat(f["Min"]), acFloat(f["Max"])}
}

// arAimRow: one AimControls entry for aim.json. byGUID = the instances of the tree's dbx (AimBones refs are guids of the same partition).
func (a *arCtx) arAimRow(cf map[string]*jnode, byGUID map[string]*jnode) *arObj {
	row := &arObj{}
	row.set("animation", a.canon(refOf(cf["Animation"])))
	row.set("influence_map", nilIfEmpty(a.canon(refOf(cf["InfluenceMap"]))))
	row.set("position_map", nilIfEmpty(a.canon(refOf(cf["PositionAnimatedBones"]))))
	row.set("min_bone", acInt(cf["MinPrimaryAnimationBone"]))
	row.set("animation_bones", acInts(cf["PrimaryAnimationBones"]))
	row.set("proc_count", acInt(cf["PrimaryInfluenceMapBonesProcCount"]))
	row.set("frames_per_row", acInt(cf["AnimationFramesPerRow"]))
	row.set("limits", []arF32{acFloat(cf["LimitALeft"]), acFloat(cf["LimitARight"]), acFloat(cf["LimitAUp"]), acFloat(cf["LimitADown"])})
	row.set("exponential_delay", acFloat(cf["ExponentialDelay"]))
	row.set("aim_strength", acFloat(cf["AimStrength"]))
	row.set("lod_near", acRange(cf["LodNear"]))
	row.set("lod_far", acRange(cf["LodFar"]))
	row.set("lod_proc", acRange(cf["LodProceduralCorrection"]))
	bones := []*arObj{}
	for _, it := range cf["AimBones"].childrenOrNil() {
		in := byGUID[strings.ToLower(refOf(it))]
		if in == nil {
			continue
		}
		bf := fields(in)
		b := &arObj{}
		b.set("bone", acInt(bf["AimBoneIndex"]))
		b.set("position_bone", acInt(bf["AimPositionBoneIndex"]))
		b.set("base_bone", acInt(bf["AimPositionBaseBoneIndex"]))
		b.set("correct_direction", acBool(bf["CorrectDirection"]))
		b.set("always_animate", acBool(bf["AlwaysAnimate"]))
		rot := []arF32{}
		if m := acFloats(bf["AimBoneWorldRotation"]); len(m) >= 11 {
			rot = []arF32{m[0], m[1], m[2], m[4], m[5], m[6], m[8], m[9], m[10]}
		}
		b.set("world_rotation", rot)
		offs := []arF32{}
		v := acFloats(bf["AimPositionBoneBaseTransforms"])
		for i := 0; i+3 < len(v); i += 4 {
			offs = append(offs, v[i], v[i+1], v[i+2])
		}
		b.set("base_offsets", offs)
		bones = append(bones, b)
	}
	row.set("bones", bones)
	return row
}

func arAimJSON(trees []*arTree, clips []*arClip) ([]byte, int, int, error) {
	grids := &arObj{}
	nGrids := 0
	for _, c := range clips {
		if c.err != "" || !c.aim || c.grid == nil {
			continue
		}
		bones := make([]int, 0, len(c.consts))
		for k := range c.consts {
			bones = append(bones, k)
		}
		sort.Ints(bones)
		consts := &arObj{}
		for _, k := range bones {
			v := make([]arF32, len(c.consts[k]))
			for i, x := range c.consts[k] {
				v[i] = arF32(x)
			}
			consts.set(strconv.Itoa(k), v)
		}
		g := &arObj{}
		g.set("constants", consts)
		grids.set(c.path, g)
		nGrids++
	}
	controls := &arObj{}
	nRows := 0
	for _, t := range trees {
		if !t.baked || len(t.aimRows) == 0 {
			continue
		}
		controls.set(t.name, t.aimRows)
		nRows += len(t.aimRows)
	}
	root := &arObj{}
	root.set("version", 1)
	root.set("format", arAimFormat)
	root.set("grids", grids)
	root.set("controls", controls)
	b, err := json.Marshal(root)
	return b, nGrids, nRows, err
}

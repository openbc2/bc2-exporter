package main

// death-3p, ladder-3p, melee-3p, parachute-3p (build-death-3p-pack.js, build-ladder-3p-pack.js, build-melee-3p-pack.js, build-parachute-3p-pack.js)
// and the AimAnimation decoder (decode-aim-animation.js) with the aim grid bake shared with the weapon packs.

import (
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// ---- AimAnimation .res (decodeAimAnimation)

type a3AimTrack struct {
	id, code  int
	bone      string // "" when the id is outside the skeleton
	positions []float32
	quats     []float32
}

type a3Aim struct {
	poseCount int
	tracks    []a3AimTrack
}

func a3DecodeAim(buf []byte, bones []a3Bone) (*a3Aim, error) {
	n := len(buf)
	if n < 28 {
		return nil, fmt.Errorf("AimAnimation: file too short")
	}
	u32 := func(o int) int { return int(binary.LittleEndian.Uint32(buf[o:])) }
	if u32(0) != 1 {
		return nil, fmt.Errorf("AimAnimation: first u32 is not 1")
	}
	if u32(8) != n-12 {
		return nil, fmt.Errorf("AimAnimation: size field mismatch")
	}
	tableOffset := 12 + (u32(12) - u32(4))
	trackCount, poseCount := u32(16), u32(20)
	o := tableOffset + trackCount*2
	if o > n {
		return nil, fmt.Errorf("AimAnimation: track table runs past the file")
	}
	o = 12 + (o-12+15)/16*16
	f := func() float32 { v := math.Float32frombits(binary.LittleEndian.Uint32(buf[o:])); o += 4; return v }
	aim := &a3Aim{poseCount: poseCount}
	for t := 0; t < trackCount; t++ {
		id, code := int(buf[tableOffset+t*2]), int(buf[tableOffset+t*2+1])
		if code > 2 {
			return nil, fmt.Errorf("AimAnimation: unknown track code %d", code)
		}
		nPos, nQuat, rows := 1, poseCount, 1+poseCount
		if code == 2 {
			nPos, rows = poseCount, poseCount*2
		}
		if code == 0 {
			nQuat, rows = 1, 2
		}
		if o+rows*16 > n {
			return nil, fmt.Errorf("AimAnimation: track data runs past the file")
		}
		tr := a3AimTrack{id: id, code: code, positions: make([]float32, nPos*3), quats: make([]float32, nQuat*4)}
		readPos := func(i int) { tr.positions[i*3], tr.positions[i*3+1], tr.positions[i*3+2] = f(), f(), f(); o += 4 }
		readQuat := func(i int) {
			for k := 0; k < 4; k++ {
				tr.quats[i*4+k] = f()
			}
		}
		if code == 2 {
			for i := 0; i < poseCount; i++ {
				readPos(i)
				readQuat(i)
			}
		} else {
			readPos(0)
			for i := 0; i < nQuat; i++ {
				readQuat(i)
			}
		}
		if id < len(bones) {
			tr.bone = bones[id].Name
		}
		aim.tracks = append(aim.tracks, tr)
	}
	if o != n {
		return nil, fmt.Errorf("AimAnimation: %d bytes left after the last track", n-o)
	}
	return aim, nil
}

func (t *a3AimTrack) poseQuat(i int) []float64 {
	k := i * 4
	if t.code == 0 {
		k = 0
	}
	return []float64{float64(t.quats[k]), float64(t.quats[k+1]), float64(t.quats[k+2]), float64(t.quats[k+3])}
}

func (t *a3AimTrack) posePos(i int) []float64 {
	k := 0
	if t.code == 2 {
		k = i * 3
	}
	return []float64{float64(t.positions[k]), float64(t.positions[k+1]), float64(t.positions[k+2])}
}

const (
	a3AimPoses       = 25
	a3AimNeutralPose = 12
)

// a3AimGrid is the shared bake of aimGridClip / parachuteAimGrid: bone -> 25 x 7 floats, nil when the file is not a 25-pose grid.
func (c *a3Ctx) aimGrid(buf []byte) (map[int][]float64, error) {
	aim, err := a3DecodeAim(buf, c.world.bones)
	if err != nil {
		return nil, err
	}
	if aim.poseCount != a3AimPoses {
		return nil, nil
	}
	tracks := map[int][]float64{}
	for i := range aim.tracks {
		t := &aim.tracks[i]
		k := -1
		if t.bone != "" {
			k = c.world.boneIndex(t.bone)
		}
		if k < 0 || t.code == 0 {
			continue
		}
		ref := t.poseQuat(a3AimNeutralPose)
		v := make([]float64, 0, a3AimPoses*a3Stride)
		for p := 0; p < a3AimPoses; p++ {
			q := t.poseQuat(p)
			if q[0]*ref[0]+q[1]*ref[1]+q[2]*ref[2]+q[3]*ref[3] < 0 {
				for j := range q {
					q[j] = -q[j]
				}
			}
			v = append(v, t.posePos(p)...)
			v = append(v, q...)
		}
		tracks[k] = v
	}
	return tracks, nil
}

func a3SortedKeys(m map[int][]float64) []int {
	k := make([]int, 0, len(m))
	for b := range m {
		k = append(k, b)
	}
	sort.Ints(k)
	return k
}

// a3PackFiles is the standard output of a small clip pack: <dir>/<name>.json, .bin.
func a3PackFiles(dir, name string, p *a3PackBuilder, maxBin int) ([]a3File, error) {
	j, b := p.jsonText("", false), p.bin()
	if len(b) > maxBin || len(j) > a3MaxBytes {
		return nil, fmt.Errorf("%s: output too large", dir)
	}
	return []a3File{{dir + "/" + name + ".json", j}, {dir + "/" + name + ".bin", b}}, nil
}

// ---- death-3p

var a3DeathClips = [][2]string{{"headshot_1", "HeadshotKillStand_1"}, {"headshot_2", "HeadshotKillStand_2"}, {"headshot_3", "HeadshotKillStand_3"}, {"headshot_4", "HeadshotKillStand_4"}, {"headshot_5", "HeadShotKillStand_5"}, {"headshot_6", "HeadShotKillStand_6"}}

func a3Death(c *a3Ctx) ([]a3File, error) {
	w := c.world
	p := newA3Pack()
	var rows []a3Input
	for _, nc := range a3DeathClips {
		rel := "Characters/Animations/BSet_Rif/3P/" + nc[1]
		cl, err := c.clip(rel)
		if err != nil {
			return nil, err
		}
		rows = append(rows, c.exportInput(nc[1], "anim/"+rel, cl))
		baked, err := a3Bake(cl, w.bones, a3BakeOpts{})
		if err != nil {
			return nil, err
		}
		for _, b := range w.runBones {
			if !baked.tracks.has(b) {
				return nil, fmt.Errorf("%s: no track for bone %d %s", nc[1], b, w.bones[b].Name)
			}
		}
		p.put(nc[0], baked, w.runBones, baked.loopT, nil)
	}
	files, err := a3PackFiles("death-3p", "death", p, a3MaxBytes)
	if err != nil {
		return nil, err
	}
	prov := "# Provenance: remote headshot death pack (D1)\n\nDerived. Built by `bc2export anim3p --only death-3p`: the original 3P headshot death clips baked at 30 fps (full body, the bones of the `run` clip).\n\n" +
		"| Input | Path | Bytes | sha256 |\n|---|---|---|---|\n" + a3InputRows([]a3Input{c.soldiersInput()}, rows) + "\n\n| Output | Bytes | sha256 |\n|---|---|---|\n" + a3FilesTable(files) + "\n"
	return append(files, a3File{"PROVENANCE-death-3p.md", []byte(prov)}), nil
}

// ---- ladder-3p

func a3Ladder(c *a3Ctx) ([]a3File, error) {
	w := c.world
	p := newA3Pack()
	var rows []a3Input
	for _, nc := range [][2]string{{"ladder_climb", "ClimbLadderUp"}, {"ladder_getoff", "GetOffLadderTop"}} {
		rel := "Characters/Animations/3P/" + nc[1]
		cl, err := c.clip(rel)
		if err != nil {
			return nil, err
		}
		rows = append(rows, c.exportInput(nc[1], "anim/"+rel, cl))
		baked, err := a3Bake(cl, w.bones, a3BakeOpts{stripRoot: true})
		if err != nil {
			return nil, err
		}
		if a3Join(baked.tracks.sortedKeys()) != a3Join(w.runBones) {
			return nil, fmt.Errorf("%s animates other bones than the run clip", nc[1])
		}
		p.put(nc[0], baked, baked.tracks.order, []float64{0, 0, 0}, nil)
	}
	files, err := a3PackFiles("ladder-3p", "ladder", p, a3MaxBytes*2)
	if err != nil {
		return nil, err
	}
	prov := "# Provenance: remote ladder climb pack (L3)\n\nDerived. Built by `bc2export anim3p --only ladder-3p`: the original 3P clips ClimbLadderUp and GetOffLadderTop baked at 30 fps, full body, root position pinned to its rest pose.\n\n" +
		"| Input | Path | Bytes | sha256 |\n|---|---|---|---|\n" + a3InputRows([]a3Input{c.soldiersInput()}, rows) + "\n\n| Output | Bytes | sha256 |\n|---|---|---|\n" + a3FilesTable(files) + "\n"
	return append(files, a3File{"PROVENANCE-ladder-3p.md", []byte(prov)}), nil
}

// ---- melee-3p

var (
	a3LowerBody = regexp.MustCompile(`Leg|Foot|ToeBase|Eye|Lid`) // LOWER_BODY
	a3Pelvis    = regexp.MustCompile(`^(grannyRootBone|Hips)$`)  // M24_PELVIS
)

const a3Handheld = "Animations/Weapons/Handheld"

func a3Melee(c *a3Ctx) ([]a3File, error) {
	w := c.world
	var keep []int
	for _, b := range w.runBones {
		if !a3LowerBody.MatchString(w.bones[b].Name) {
			keep = append(keep, b)
		}
	}
	knife, gren := a3Handheld+"/Knife/3P", a3Handheld+"/HandGrenade/3P"
	type mc struct{ name, stem, dir string }
	var all []mc
	for _, nc := range [][2]string{{"melee_stand", "StandMelee1"}, {"melee_crouch", "CrouchMelee1"}, {"melee_kill_stand", "DeltaStandFireKill"}, {"melee_kill_crouch", "DeltaCrouchFireKill"},
		{"melee_deploy_stand", "StandDeploy"}, {"melee_deploy_crouch", "CrouchDeploy"}, {"melee_undeploy_stand", "StandUnDeploy"}, {"melee_undeploy_crouch", "CrouchUnDeploy"}, {"melee_fire_stand", "DeltaStandFire"}, {"melee_fire_crouch", "DeltaCrouchFire"}} {
		all = append(all, mc{nc[0], nc[1], knife})
	}
	for _, nc := range [][2]string{{"grenade_start_stand", "StandFireStart"}, {"grenade_hold_stand", "StandFire"}, {"grenade_release_stand", "StandFireRelease"},
		{"grenade_start_crouch", "CrouchFireStart"}, {"grenade_hold_crouch", "CrouchFire"}, {"grenade_release_crouch", "CrouchFireRelease"}} {
		all = append(all, mc{nc[0], nc[1], gren})
	}
	p := newA3Pack()
	var rows []a3Input
	for _, m := range all {
		rel := m.dir + "/" + m.stem
		cl, err := c.clip(rel)
		if err != nil {
			return nil, err
		}
		rows = append(rows, c.exportInput(m.stem, "anim/"+rel, cl))
		additive := strings.HasPrefix(m.name, "melee_fire_")
		var baked *a3Baked
		if additive {
			baked, err = a3BakeDelta(cl, w.bones)
		} else {
			baked, err = a3Bake(cl, w.bones, a3BakeOpts{})
		}
		if err != nil {
			return nil, err
		}
		var use []int
		for _, b := range keep {
			if m.dir == gren && a3Pelvis.MatchString(w.bones[b].Name) {
				continue
			}
			if !baked.tracks.has(b) {
				if additive {
					continue
				}
				return nil, fmt.Errorf("%s: no track for bone %d %s", m.stem, b, w.bones[b].Name)
			}
			use = append(use, b)
		}
		p.put(m.name, baked, use, baked.loopT, nil)
	}
	files, err := a3PackFiles("melee-3p", "melee", p, a3MaxBytes)
	if err != nil {
		return nil, err
	}
	prov := "# Provenance: remote knife attack pack (K5)\n\nDerived. Built by `bc2export anim3p --only melee-3p`: the original 3P knife / hand grenade clips baked at 30 fps, upper body only (run-clip bones minus names matching Leg|Foot|ToeBase|Eye|Lid; the grenade clips also without the pelvis).\n\n" +
		"| Input | Path | Bytes | sha256 |\n|---|---|---|---|\n" + a3InputRows([]a3Input{c.soldiersInput()}, rows) + "\n\n| Output | Bytes | sha256 |\n|---|---|---|\n" + a3FilesTable(files) + "\n"
	return append(files, a3File{"PROVENANCE-melee-3p.md", []byte(prov)}), nil
}

// ---- parachute-3p

func a3Parachute(c *a3Ctx) ([]a3File, error) {
	w := c.world
	p := newA3Pack()
	var rows []a3Input
	for _, nc := range [][2]string{{"parachute_idle", "ParachuteIdle"}, {"parachute_idle_1h", "ParachuteIdleOnehanded"}} {
		rel := "Characters/Animations/BSet_Rif/3P/" + nc[1]
		cl, err := c.clip(rel)
		if err != nil {
			return nil, err
		}
		rows = append(rows, c.exportInput(nc[1], "anim/"+rel, cl))
		baked, err := a3Bake(cl, w.bones, a3BakeOpts{stripRoot: true})
		if err != nil {
			return nil, err
		}
		var use []int
		for _, b := range baked.tracks.order {
			if w.runSet[b] {
				use = append(use, b)
			}
		}
		p.put(nc[0], baked, use, []float64{0, 0, 0}, nil)
	}
	aimDir := a3Handheld + "/US_rif_XM8/3P/"
	for _, g := range [][2]string{{"parachute_aim", "Poses_ParachuteAim_generatedAimAnimation.res"}, {"parachute_aim_1h", "Poses_ParachuteAimOnehanded_generatedAimAnimation.res"}} {
		buf, ok := c.raw(aimDir + g[1])
		if !ok {
			return nil, fmt.Errorf("%s not in the archives", g[1])
		}
		tracks, err := c.aimGrid(buf)
		if err != nil {
			return nil, err
		}
		if tracks == nil {
			return nil, fmt.Errorf("%s: not a 25-pose grid", g[1])
		}
		rows = append(rows, a3Input{key: strings.TrimSuffix(g[1], ".res"), path: "arica/full_export/raw/" + aimDir + g[1], bytes: len(buf), sha: a3Sha(buf)})
		p.putGrid(g[0], a3AimPoses, a3SortedKeys(tracks), tracks)
	}
	files, err := a3PackFiles("parachute-3p", "parachute3p", p, a3MaxBytes*2)
	if err != nil {
		return nil, err
	}
	prov := "# Provenance: remote parachute body pack\n\nDerived. Built by `bc2export anim3p --only parachute-3p`: the original 3P clips ParachuteIdle / ParachuteIdleOnehanded baked at 30 fps (run-clip bones, root pinned) and the XM8 Poses_ParachuteAim* grids (25 frames x 7 floats).\n\n" +
		"| Input | Path | Bytes | sha256 |\n|---|---|---|---|\n" + a3InputRows([]a3Input{c.soldiersInput()}, rows) + "\n\n| Output | Bytes | sha256 |\n|---|---|---|\n" + a3FilesTable(files) + "\n"
	return append(files, a3File{"PROVENANCE-parachute-3p.md", []byte(prov)}), nil
}

package main

// fpp part "ladder": data/common/fpp-ladder.{json,bin} (port of scripts/build-fpp-ladder.js): the generic first-person ladder
// hands clip Characters/Animations/1P/1P_ClimbLadder, one absolute SPARSE clip. The pose sanity numbers compare the climb with
// the PKM 1P_Idle1 frame 0, which is baked here from the PKM archive (the JS read a pinned poses.bin of artifacts/ instead).
// Also here: the model-space maths both ladder and sprint use (Python-exact sums, see meshfmt.PySum).

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"

	"bc2export/internal/fbrb"
	"bc2export/internal/meshfmt"
)

type fppM4 [4][4]float64

func fppEye() fppM4 {
	var m fppM4
	for i := range m {
		m[i][i] = 1
	}
	return m
}

func fppMM(a, b fppM4) fppM4 {
	var o fppM4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			o[i][j] = meshfmt.PySum([]float64{a[i][0] * b[0][j], a[i][1] * b[1][j], a[i][2] * b[2][j], a[i][3] * b[3][j]})
		}
	}
	return o
}

type fppPose struct {
	pos [3]float64
	ori [4]float64
	ss  [9]float64
}

func fppCompose(t fppPose) fppM4 {
	q := fppNorm4(t.ori[:])
	x, y, z, w := q[0], q[1], q[2], q[3]
	r := [3][3]float64{{1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w)}, {2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w)}, {2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y)}}
	m := fppEye()
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			m[i][j] = meshfmt.PySum([]float64{r[i][0] * t.ss[j], r[i][1] * t.ss[3+j], r[i][2] * t.ss[6+j]})
		}
		m[i][3] = t.pos[i]
	}
	return m
}

func (sk *fppSkeleton) worlds(pose func(i int) fppPose) []fppM4 {
	out := make([]fppM4, len(sk.bones))
	for i := range sk.bones {
		m := fppCompose(pose(i))
		if p := sk.bones[i].parent; p >= 0 {
			m = fppMM(out[p], m)
		}
		out[i] = m
	}
	return out
}

func (sk *fppSkeleton) bindPose(i int) fppPose {
	b := &sk.bones[i]
	return fppPose{b.pos, b.ori, b.ss}
}

// framePose is bone i of frame f of a baked pack (float32 values widened, scale/shear identity).
func (p *fppPack) framePose(nbones, f, i int) fppPose {
	v := p.values[(f*nbones+i)*7:]
	return fppPose{[3]float64{float64(v[0]), float64(v[1]), float64(v[2])}, [4]float64{float64(v[3]), float64(v[4]), float64(v[5]), float64(v[6])}, [9]float64{1, 0, 0, 0, 1, 0, 0, 0, 1}}
}

const fppRadToDeg = 180.0 / math.Pi

// fppDeg2Acos is math.degrees(2*math.acos(min(1., abs(dot)))).
func fppDeg2Acos(dot float64) float64 {
	return 2 * fppAcos(min(1, math.Abs(dot))) * fppRadToDeg
}

// fppNorm3 is math.hypot / math.dist / sqrt of a sum of squares: the correctly rounded vector length (what Python's vector_norm delivers).
func fppNorm3(v ...float64) float64 {
	s := new(big.Float).SetPrec(300)
	for _, x := range v {
		t := new(big.Float).SetPrec(300).SetFloat64(x)
		s.Add(s, t.Mul(t, t))
	}
	r, _ := new(big.Float).SetPrec(300).Sqrt(s).Float64()
	return r
}

// ---- weapon archive entries

type fppArchive struct {
	arc *fbrb.Archive
	pl  *fbrb.Payload
	by  map[string]*fbrb.Entry
}

func fppOpenArchive(game, file string) (*fppArchive, error) {
	path, err := fppArchivePath(game, file)
	if err != nil {
		return nil, err
	}
	arc, err := fbrb.Open(path)
	if err != nil {
		return nil, err
	}
	pl, err := arc.OpenPayload()
	if err != nil {
		return nil, err
	}
	a := &fppArchive{arc: arc, pl: pl, by: map[string]*fbrb.Entry{}}
	for i := range arc.Entries {
		e := &arc.Entries[i]
		if e.Live() {
			if _, ok := a.by[strings.ToLower(e.Name)]; !ok {
				a.by[strings.ToLower(e.Name)] = e
			}
		}
	}
	return a, nil
}

// read returns the entry's bytes (the name is matched without case).
func (a *fppArchive) read(name string) ([]byte, error) {
	e := a.by[strings.ToLower(name)]
	if e == nil {
		return nil, fmt.Errorf("resource %s not in %s", name, a.arc.Path)
	}
	return a.pl.Read(e)
}

func (a *fppArchive) close() { a.pl.Close() }

// pkmIdle bakes the PKM 1P_Idle1 clip.
func (c *fppCtx) pkmIdle() (pack *fppPack, err error) {
	a, err := fppOpenArchive(c.game, "ru_lmg_pkm-00.fbrb")
	if err != nil {
		return nil, err
	}
	defer a.close()
	const name = "Animations/Weapons/Handheld/RU_lmg_PKM/1P/1P_Idle1.res"
	b, err := a.read(name)
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("PKM idle: %v", r)
		}
	}()
	return fppBake(fppParseClip(name, b, false, c.sk), "1P_Idle1", c.sk, 600), nil
}

// ---- ladder

const fppLadderClip = "Characters/Animations/1P/1P_ClimbLadder.res"

func fppPartLadder(c *fppCtx, out, repo string) (files []fppOut, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("ladder: %v", r)
		}
	}()
	sk := c.sk
	e := c.store.info(fppLadderClip)
	if e == nil || e.Name != fppLadderClip {
		return nil, fmt.Errorf("clip %s not in the archives", fppLadderClip)
	}
	data, err := c.store.read(fppLadderClip)
	if err != nil {
		return nil, err
	}
	clip := fppParseClip(fppLadderClip, data, true, sk)
	if len(clip.tracks) != 72 {
		return nil, fmt.Errorf("clip has %d tracks, expected 72", len(clip.tracks))
	}
	var joints []int
	for n := range clip.tracks {
		joints = append(joints, sk.byName[n])
	}
	sort.Ints(joints)
	pack := fppBakeEx(clip, "ladder", 30, false, sk, 260)
	nb := len(sk.bones)
	var vals []float32
	for f := range pack.times {
		for _, i := range joints {
			vals = append(vals, pack.values[(f*nb+i)*7:(f*nb+i)*7+7]...)
		}
	}
	idlePack, err := c.pkmIdle()
	if err != nil {
		return nil, err
	}
	// sanity: model space of ske01, positions in the cameraJoint frame
	idleW := sk.worlds(func(i int) fppPose { return idlePack.framePose(nb, 0, i) })
	inJoint := map[int]bool{}
	for _, j := range joints {
		inJoint[j] = true
	}
	var cw [][]fppM4
	for f := range pack.times {
		cw = append(cw, sk.worlds(func(i int) fppPose {
			if inJoint[i] {
				return pack.framePose(nb, f, i)
			}
			return sk.bindPose(i)
		}))
	}
	cam := sk.byName["cameraJoint"]
	inCam := func(w []fppM4, name string) []float64 {
		cm := w[cam]
		j := sk.byName[name]
		var o [3]float64
		for r := 0; r < 3; r++ {
			o[r] = w[j][r][3] - cm[r][3]
		}
		res := make([]float64, 3)
		for a := 0; a < 3; a++ {
			res[a] = meshfmt.PySum([]float64{cm[0][a] * o[0], cm[1][a] * o[1], cm[2][a] * o[2]})
		}
		return res
	}
	names := []string{"jntWpn_0", "jntWpn_1", "jntWpn_Flash", "LeftHand", "RightHand"}
	idleIn, rangeIn, frame0 := map[string]any{}, map[string]any{}, map[string]any{}
	for _, nm := range names {
		idleIn[nm] = inCam(idleW, nm)
		frame0[nm] = inCam(cw[0], nm)
		r := map[string]any{}
		for a, ax := range []string{"x", "y", "z"} {
			lo, hi := math.Inf(1), math.Inf(-1)
			for _, w := range cw {
				v := inCam(w, nm)[a]
				lo, hi = math.Min(lo, v), math.Max(hi, v)
			}
			r[ax] = []float64{lo, hi}
		}
		rangeIn[nm] = r
	}
	seam := 0.0
	last := len(pack.times) - 1
	for _, i := range joints {
		for k := 0; k < 7; k++ {
			seam = max(seam, math.Abs(float64(pack.values[i*7+k])-float64(pack.values[(last*nb+i)*7+k])))
		}
	}
	var wj []any
	for _, i := range joints {
		if strings.HasPrefix(sk.bones[i].name, "jntWpn") {
			wj = append(wj, sk.bones[i].name)
		}
	}
	sort.Slice(wj, func(a, b int) bool { return wj[a].(string) < wj[b].(string) })
	camRot := 0.0
	q0 := pack.framePose(nb, 0, cam).ori
	for f := range pack.times {
		q := pack.framePose(nb, f, cam).ori
		d := meshfmt.PySum([]float64{q0[0] * q[0], q0[1] * q[1], q0[2] * q[2], q0[3] * q[3]})
		camRot = max(camRot, fppDeg2Acos(d))
	}
	sanity := map[string]any{"loop_seam_max_component_difference": seam, "camera_frame_axes": "cameraJoint frame; metres", "idle_in_camera": idleIn, "climb_range_in_camera": rangeIn,
		"climb_frame0_in_camera": frame0, "animated_weapon_joints": wj, "camera_joint_rotation_max_deg": camRot}
	bin := make([]byte, 0, len(vals)*4)
	for _, v := range vals {
		bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
	}
	ts := make([]any, len(pack.times))
	for i, t := range pack.times {
		ts[i] = t
	}
	ji, jn := make([]any, len(joints)), make([]any, len(joints))
	for k, i := range joints {
		ji[k], jn[k] = i, sk.bones[i].name
	}
	meta := map[string]any{"format": "l5-fpp-ladder-poses-1", "binary": "fpp-ladder.bin", "endianness": "little", "bones": 147,
		"layout":         "ONE absolute clip, SPARSE: joints = the animated bones (ascending skeleton index), frame-major, px py pz qx qy qz qw float32 per stored joint; normalized quaternions, hemisphere continuity",
		"sampling":       "30 Hz plus exact serialized endpoint",
		"channel_policy": "DaIdentity: mathematical identity (bind-equivalent within 1e-6 on every identity channel of this clip); a bone without a track is not stored (the client leaves it as the weapon pose has it).",
		"purpose":        "Cosmetic presentation only; not a gameplay timer. The first-person ladder hands clip 1p_climbladder: a free-running 0.8 s loop (node 35 of every 1P weapon tree, bool Climb)",
		"clips": []any{map[string]any{"name": fppLadderClip, "duration": pack.duration, "times": ts, "frames": len(pack.times), "loop_seam_closed": seam < 0.02, "kind": "absolute", "layout": "sparse", "joints": ji,
			"joint_names": jn, "poses": map[string]any{"byteOffset": 0, "byteLength": len(vals) * 4, "componentType": "f", "components": 1, "count": len(vals)}}},
		"sanity": sanity}
	j := fppJSON(meta)
	md := fmt.Sprintf("# fpp-ladder provenance (L5)\n\nDerived. Regenerate: `bc2export fpp --only ladder`. Presentation only, never a gameplay timer.\nOne clip: `%s` (generic first-person ladder hands clip, played by node 35 of every 1P weapon tree on bool Climb), absolute, sparse (the 72 animated joints). Inputs: the game archives (ske01, the clip, the PKM 1P_Idle1 of ru_lmg_pkm-00.fbrb for the sanity numbers).\n\n## Outputs\n| file | bytes | sha256 |\n|---|---|---|\n| fpp-ladder.json | %d | `%s` |\n| fpp-ladder.bin | %d | `%s` |\n",
		fppLadderClip, len(j), sha256Of(j), len(bin), sha256Of(bin))
	return []fppOut{{"common/fpp-ladder.json", j}, {"common/fpp-ladder.bin", bin}, {"common/PROVENANCE-fpp-ladder.md", []byte(md)}}, nil
}

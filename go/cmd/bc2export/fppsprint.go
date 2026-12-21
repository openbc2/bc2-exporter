package main

// fpp part "sprint": data/common/fpp-sprint.{json,bin} (port of scripts/build-fpp-sprint.js): the PKM 1P_Lower pose, the Support /
// Hgr sprint deltas and the class locomotion deltas (sparse), from several weapon archives and a few decoded base-game clips.
// fpp_sprint.json holds the resource table of the JS (names, sizes, sha256 pins, archive file names, the pack's fixed texts).
// The JS also compared two re-baked PKM clips with a pinned T02b poses.bin of artifacts/ (an anchor gate): not ported, the
// output is checked against data/ instead.

import (
	"bytes"
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"bc2export/internal/meshfmt"
)

//go:embed fpp_sprint.json
var fppSprintJSON []byte

type spRes struct {
	Key     string `json:"key"`
	Input   string `json:"input"`
	Archive string `json:"archive"`
	Name    string `json:"name"`
}

type spData struct {
	Archives map[string]struct {
		File string `json:"file"`
	} `json:"archives"`
	Target     spRes             `json:"target"`
	Anchors    []spRes           `json:"anchors"`
	Deltas     []spRes           `json:"deltas"`
	DeltasHgr  []spRes           `json:"deltasHgr"`
	Moves      []spRes           `json:"moves"`
	M60Same    []spRes           `json:"m60Same"`
	GadgetSame []spRes           `json:"gadgetSame"`
	Meta       map[string]string `json:"meta"`
}

const fppSprintCap = 2 * 1024 * 1024

// fppSprintCameraMoves are the base-game cameraJoint deltas of the 1P tree (nodes 49 / 51 DeltaCameraRun, 52 DeltaCameraSneak, 59 / 106
// SprintDeltaCamera, trees.json), appended to the move table for the Rust port: read from the store as raw curves (not the JS's rounded form).
var fppSprintCameraMoves = []spRes{
	{Key: "DeltaCameraRun", Name: "Characters/Animations/1P/1P_DeltaCameraRun.res", Input: "store"},
	{Key: "DeltaCameraSneak", Name: "Characters/Animations/1P/1P_DeltaCameraSneak.res", Input: "store"},
	{Key: "SprintDeltaCamera", Name: "Characters/Animations/1P/1p_SprintDeltaCamera.res", Input: "store"},
}

// fppSprintJumpMoves are the cameraJoint jump delta clips of the 1P trees (nodes 118 1p_JumpDelta / 112 1p_SprintJumpDelta and the class
// variants, trees.json), named exactly as the trees ask for them. The two shared clips are in the base store; the class variants are
// .res entries of weapon archives only (the store has just their dbx): one archive of the class each (the same entry repeats in every
// archive of that class: PKM / MP-443 / UMP / RPG-7).
var fppSprintJumpMoves = []spRes{
	{Key: "1p_JumpDelta", Name: "Characters/Animations/1P/1p_JumpDelta.res", Input: "store"},
	{Key: "1p_SprintJumpDelta", Name: "Characters/Animations/1P/1p_SprintJumpDelta.res", Input: "store"},
	{Key: "AtDelta/1p_JumpDelta", Name: "Characters/Animations/1P/AtDelta/1p_JumpDelta.res", Archive: "archiveRpg7"},
	{Key: "HgrDelta/1p_JumpDelta", Name: "Characters/Animations/1P/HgrDelta/1p_JumpDelta.res", Archive: "archiveHgr"},
	{Key: "SupportDelta/1p_JumpDelta", Name: "Characters/Animations/1P/SupportDelta/1p_JumpDelta.res", Archive: "archive"},
	{Key: "HgrDelta/1p_SprintJumpDelta", Name: "Characters/Animations/1P/HgrDelta/1p_SprintJumpDelta.res", Archive: "archiveHgr"},
	{Key: "SmgDelta/1p_SprintJumpDelta", Name: "Characters/Animations/1P/SmgDelta/1p_SprintJumpDelta.res", Archive: "archiveUmp"},
	{Key: "SupportDelta/1p_SprintJumpDelta", Name: "Characters/Animations/1P/SupportDelta/1p_SprintJumpDelta.res", Archive: "archive"},
}

// fppSprintRandomMoves are the 1P_RandomDelta clips of the 1P trees (leaf nodes 132 / 137 / 141 / 145, trees.json): the base-game one (store) and the
// Defibrillator's own asset in the same slots (defibrillator archive). 20 s, jntWpn_0 position-only, about 1 cm.
var fppSprintRandomMoves = []spRes{
	{Key: "1P_RandomDelta", Name: "Characters/Animations/1P/1P_RandomDelta.res", Input: "store"},
	{Key: "Defibrillator/1P_RandomDelta", Name: "Animations/Weapons/Handheld/Defibrillator/1P/1P_RandomDelta.res", Archive: "archiveDefib"},
}

func fppPartSprint(c *fppCtx, out, repo string) (files []fppOut, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("sprint: %v", r)
		}
	}()
	var d spData
	if err := json.Unmarshal(fppSprintJSON, &d); err != nil {
		return nil, err
	}
	d.Archives["archiveRpg7"] = struct {
		File string `json:"file"`
	}{File: "ru_at_rpg7-00.fbrb"}
	sk := c.sk
	nb := len(sk.bones)
	archives := map[string]*fppArchive{}
	defer func() {
		for _, a := range archives {
			a.close()
		}
	}()
	open := func(key string) (*fppArchive, error) {
		if a := archives[key]; a != nil {
			return a, nil
		}
		in, ok := d.Archives[key]
		if !ok {
			return nil, fmt.Errorf("unknown archive key %s", key)
		}
		a, err := fppOpenArchive(c.game, in.File)
		if err != nil {
			return nil, err
		}
		archives[key] = a
		return a, nil
	}
	readRes := func(key string, r spRes) ([]byte, error) {
		a, err := open(key)
		if err != nil {
			return nil, err
		}
		return a.read(r.Name)
	}
	// the M60 / gadget archives repeat entries of the PKM / MP-443 ones (the pack bakes the PKM / MP-443 copies); a game build
	// where a repeat is missing or differs only gets a warning
	sameAs := func(g spRes, key string, list []spRes) bool {
		got, err := readRes(g.Archive, g)
		if err != nil {
			return false
		}
		for _, x := range list {
			if !strings.EqualFold(x.Name, g.Name) {
				continue
			}
			var want []byte
			if x.Archive != "" {
				want, err = readRes(x.Archive, x)
			} else if key != "" {
				want, err = readRes(key, x)
			} else {
				want, err = c.store.read(x.Name)
			}
			if err == nil && bytes.Equal(want, got) {
				return true
			}
		}
		return false
	}
	for _, g := range d.M60Same {
		if !sameAs(g, "archive", d.Deltas) {
			fmt.Printf("  warning: sprint: the M60 archive's %s is not the PKM one\n", g.Name)
		}
	}
	for _, g := range d.GadgetSame {
		if !sameAs(g, "archiveHgr", d.DeltasHgr) && !sameAs(g, "", d.Moves) {
			fmt.Printf("  warning: sprint: the %s entry %s is not the MP-443 one\n", g.Archive, g.Name)
		}
	}
	parse := func(key string, r spRes, delta bool) (*fppClip, error) {
		b, err := readRes(key, r)
		if err != nil {
			return nil, err
		}
		return fppParseClipEx(r.Name, b, false, delta, sk), nil
	}
	target, err := parse("archive", d.Target, false)
	if err != nil {
		return nil, err
	}
	var idleClip *fppClip
	for _, r := range d.Anchors {
		if strings.HasSuffix(r.Name, "1P_Idle1.res") {
			if idleClip, err = parse("archive", r, false); err != nil {
				return nil, err
			}
		}
	}
	var deltas []*fppClip
	for _, r := range d.Deltas {
		cl, err := parse("archive", r, true)
		if err != nil {
			return nil, err
		}
		deltas = append(deltas, cl)
	}
	for _, r := range d.DeltasHgr {
		cl, err := parse("archiveHgr", r, true)
		if err != nil {
			return nil, err
		}
		deltas = append(deltas, cl)
	}
	var moves []*fppClip
	moveRes := append(append([]spRes{}, d.Moves...), fppSprintCameraMoves...)
	moveRes = append(moveRes, fppSprintJumpMoves...)
	moveRes = append(moveRes, fppSprintRandomMoves...)
	for i, r := range moveRes {
		var cl *fppClip
		if r.Archive != "" {
			if cl, err = parse(r.Archive, r, true); err != nil {
				return nil, err
			}
		} else {
			e := c.store.info(r.Name)
			if e == nil || e.Name != r.Name {
				return nil, fmt.Errorf("clip %s not in the archives", r.Name)
			}
			b, err := c.store.read(r.Name)
			if err != nil {
				return nil, err
			}
			rounded := i < len(d.Moves) // the JS table's decoded-json clips were rounded to 7 digits; the camera deltas are raw
			cl = fppParseClipEx(r.Name, b, rounded, true, sk)
		}
		moves = append(moves, cl)
	}
	bake := func(cl *fppClip, delta bool) *fppPack {
		limit := 260
		if cl.duration > 10 { // the 20 s 1P_RandomDelta loops: 601 frames at 30 fps
			limit = 700
		}
		return fppBakeEx(cl, "", 30, delta, sk, limit)
	}
	baked := bake(target, false)
	rebuiltIdle := bake(idleClip, false)
	var bakedDeltas, bakedMoves []*fppPack
	for _, cl := range deltas {
		bakedDeltas = append(bakedDeltas, bake(cl, true))
	}
	for i, cl := range moves {
		bakedMoves = append(bakedMoves, bake(cl, true))
		if i >= len(d.Moves)+len(fppSprintCameraMoves) {
			fmt.Printf("[fpp] clip %s | dur %.3f s | joints %d\n", strings.TrimSuffix(moveRes[i].Name, ".res"), bakedMoves[i].duration, len(cl.tracks))
		}
	}
	// ---- sanity vs idle
	names := []string{"jntWpn_1", "jntWpn_Flash", "LeftHand", "RightHand", "cameraJoint"}
	posOf := func(p *fppPack, f int) map[string][3]float64 {
		w := sk.worlds(func(i int) fppPose { return p.framePose(nb, f, i) })
		o := map[string][3]float64{}
		for _, n := range names {
			i := sk.byName[n]
			o[n] = [3]float64{w[i][0][3], w[i][1][3], w[i][2][3]}
		}
		return o
	}
	idlePos, lowPos := posOf(rebuiltIdle, 0), posOf(baked, 0)
	idleM, lowM, deltaM := map[string]any{}, map[string]any{}, map[string]any{}
	for _, n := range names {
		a, b := idlePos[n], lowPos[n]
		idleM[n], lowM[n] = []float64{a[0], a[1], a[2]}, []float64{b[0], b[1], b[2]}
		deltaM[n] = []float64{b[0] - a[0], b[1] - a[1], b[2] - a[2]}
	}
	pitch := func(p map[string][3]float64) float64 {
		f, w := p["jntWpn_Flash"], p["jntWpn_1"]
		dd := [3]float64{f[0] - w[0], f[1] - w[1], f[2] - w[2]}
		return fppAtan2(dd[1], fppNorm3(dd[0], dd[2])) * fppRadToDeg
	}
	pIdle, pLow := pitch(idlePos), pitch(lowPos)
	worldsOf := func(p *fppPack, f int) []fppM4 {
		return sk.worlds(func(i int) fppPose { return p.framePose(nb, f, i) })
	}
	jointDist := func(w0, w1 []fppM4) float64 {
		m := 0.0
		for i := range sk.bones {
			m = max(m, fppNorm3(w0[i][0][3]-w1[i][0][3], w0[i][1][3]-w1[i][1][3], w0[i][2][3]-w1[i][2][3]))
		}
		return m
	}
	nf := len(baked.times)
	w0 := worldsOf(baked, 0)
	seam := jointDist(w0, worldsOf(baked, nf-1))
	excursion := 0.0
	for f := 0; f < nf; f++ {
		excursion = max(excursion, jointDist(w0, worldsOf(baked, f)))
	}
	localSeam := 0.0
	for i := 0; i < nb; i++ {
		a, b := baked.framePose(nb, 0, i).ori, baked.framePose(nb, nf-1, i).ori
		localSeam = max(localSeam, fppDeg2Acos(meshfmt.PySum([]float64{a[0] * b[0], a[1] * b[1], a[2] * b[2], a[3] * b[3]})))
	}
	// delta stats
	deltaStats := func(cl *fppClip, b *fppPack) map[string]any {
		v := b.values
		var joints []string
		for i := 0; i < nb; i++ {
			for f := 0; f < len(b.times); f++ {
				o := (f*nb + i) * 7
				mx := math.Max(math.Abs(float64(v[o])), math.Max(math.Abs(float64(v[o+1])), math.Abs(float64(v[o+2]))))
				if mx > 1e-9 || math.Abs(math.Abs(float64(v[o+6]))-1) > 1e-6 {
					joints = append(joints, sk.bones[i].name)
					break
				}
			}
		}
		sort.Strings(joints)
		for _, j := range joints {
			if cl.tracks[j] == nil {
				panic("delta sanity: joint without a track " + j)
			}
		}
		edge := func(f int) map[string]any {
			r := map[string]any{}
			for _, nm := range joints {
				o := (f*nb + sk.byName[nm]) * 7
				x, y, z := float64(v[o]), float64(v[o+1]), float64(v[o+2])
				r[nm] = map[string]any{"pos_m": math.Sqrt(meshfmt.PySum([]float64{x * x, y * y, z * z})), "rot_deg": fppDeg2Acos(float64(v[o+6]))}
			}
			return r
		}
		js := make([]any, len(joints))
		for i, j := range joints {
			js[i] = j
		}
		return map[string]any{"clip": cl.name[strings.LastIndex(cl.name, "/")+1:], "frames": len(b.times), "duration": b.duration, "joints": js, "first_frame": edge(0), "last_frame": edge(len(b.times) - 1)}
	}
	loopSeam := func(b *fppPack) float64 {
		last := (len(b.times) - 1) * nb * 7
		m := 0.0
		for i := 0; i < nb; i++ {
			for a := i * 7; a < i*7+7; a++ {
				m = max(m, math.Abs(float64(b.values[a])-float64(b.values[last+a])))
			}
		}
		return m
	}
	var deltaSanity, moveSanity []any
	for i, b := range bakedDeltas {
		s := deltaStats(deltas[i], b)
		if i == 0 || i == 2 {
			s["loop_seam_max_component_difference"] = loopSeam(b)
		}
		deltaSanity = append(deltaSanity, s)
	}
	var moveSeams []float64
	for i, b := range bakedMoves {
		s := deltaStats(moves[i], b)
		s["key"] = moveRes[i].Key
		ls := loopSeam(b)
		s["loop_seam_max_component_difference"] = ls
		moveSeams = append(moveSeams, ls)
		moveSanity = append(moveSanity, s)
	}
	sanity := map[string]any{"frame0_world_positions_idle": idleM, "frame0_world_positions_lower": lowM, "delta_lower_minus_idle": deltaM,
		"weapon_axis_pitch_deg": map[string]any{"idle": pIdle, "lower": pLow, "change": pLow - pIdle}, "note": d.Meta["note"],
		"loop_seam_max_joint_distance_m": seam, "max_joint_excursion_from_frame0_m": excursion, "loop_seam_max_local_rotation_deg": localSeam,
		"deltas": deltaSanity, "moves": moveSanity}
	// ---- encode
	var bin []byte
	put := func(vals []float32) {
		for _, v := range vals {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
		}
	}
	times := func(b *fppPack) []any {
		ts := make([]any, len(b.times))
		for i, t := range b.times {
			ts[i] = t
		}
		return ts
	}
	posesMeta := func(off, n int) map[string]any {
		return map[string]any{"byteOffset": off, "byteLength": n * 4, "componentType": "f", "components": 1, "count": n}
	}
	var clipMeta []any
	all := append([]*fppPack{baked}, bakedDeltas...)
	for i, b := range all {
		off := len(bin)
		put(b.values)
		m := map[string]any{"name": b.name, "duration": b.duration, "times": times(b), "frames": len(b.times), "loop_seam_closed": i == 0 || i == 1 || i == 3,
			"kind": "absolute", "reference": nil, "poses": posesMeta(off, len(b.values))}
		if i > 0 {
			who := "MP-443"
			if i <= 2 {
				who = "PKM"
			}
			m["kind"] = "delta"
			m["reference"] = who + " 1P_Idle1 frame 0 (dbx ReferencePose); local additive, identity outside the listed joints"
		}
		clipMeta = append(clipMeta, m)
	}
	for i, b := range bakedMoves {
		var joints []int
		for n := range moves[i].tracks {
			joints = append(joints, sk.byName[n])
		}
		sort.Ints(joints)
		var vals []float32
		for f := range b.times {
			for _, j := range joints {
				vals = append(vals, b.values[(f*nb+j)*7:(f*nb+j)*7+7]...)
			}
		}
		off := len(bin)
		put(vals)
		ji, jn := make([]any, len(joints)), make([]any, len(joints))
		for k, j := range joints {
			ji[k], jn[k] = j, sk.bones[j].name
		}
		r := moveRes[i]
		source := "decoded export json " + r.Input
		if r.Input == "store" {
			source = "base-game archives (store), raw curves"
		}
		if r.Archive != "" {
			source = "archive " + r.Archive + " entry"
		}
		clipMeta = append(clipMeta, map[string]any{"name": b.name, "key": r.Key, "duration": b.duration, "times": times(b), "frames": len(b.times), "loop_seam_closed": moveSeams[i] < 0.02,
			"kind": "delta", "layout": "sparse", "joints": ji, "joint_names": jn, "source": source,
			"reference": "the weapon 1P_Idle1 frame 0 (dbx ReferencePose); local additive, identity on every bone outside the listed joints (not stored)", "poses": posesMeta(off, len(vals))})
	}
	meta := map[string]any{"format": "a3-fpp-sprint-poses-4", "binary": "fpp-sprint.bin", "endianness": "little", "bones": 147, "layout": d.Meta["layout"], "sampling": d.Meta["sampling"],
		"channel_policy": d.Meta["channel_policy"], "scale_shear": d.Meta["scale_shear"], "purpose": d.Meta["purpose"], "clips": clipMeta, "sanity": sanity}
	j := fppJSON(meta)
	if len(j)+len(bin) > fppSprintCap {
		return nil, fmt.Errorf("sprint pack over the cap")
	}
	var rows []string
	for i, b := range bakedMoves {
		r := moveRes[i]
		src := r.Archive
		if src == "" {
			src = r.Input
		}
		rows = append(rows, fmt.Sprintf("| %s | `%s` | %s | %v | %d |", r.Key, r.Name, src, b.duration, len(b.times)))
	}
	md := fmt.Sprintf("# fpp-sprint provenance (A3)\n\nDerived. Regenerate: `bc2export fpp --only sprint`. Presentation only, never a gameplay timer.\nInputs: the weapon archives named in the resource table (ru_lmg_pkm, ru_hg_mp443grach, bu_lmg_m60, bu_smg_ump, ul_shg_spas-12, motionsensor, defibrillator, c4_explosives; not compared with a pin) and the base-game clips of the move table, read from the game archives; ske01. Not ported from the JS: the anchor comparison with the pinned T02b poses of artifacts/.\n\n## Outputs\n| file | bytes | sha256 |\n|---|---|---|\n| fpp-sprint.json | %d | `%s` |\n| fpp-sprint.bin | %d | `%s` |\n\nTotal %d bytes (cap %d).\n\n## Locomotion delta clips\n| key | game path | source | duration s | frames |\n|---|---|---|---|---|\n%s\n",
		len(j), sha256Of(j), len(bin), sha256Of(bin), len(j)+len(bin), fppSprintCap, strings.Join(rows, "\n"))
	return []fppOut{{"common/fpp-sprint.json", j}, {"common/fpp-sprint.bin", bin}, {"common/PROVENANCE-fpp-sprint.md", []byte(md)}}, nil
}

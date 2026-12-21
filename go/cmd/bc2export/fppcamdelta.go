package main

// fpp part "camera-deltas": data/common/fpp-camera-deltas.json, the cameraJoint orientation curves of the base-game 1P DeltaAnimation clips
// Characters/Animations/1P/1p_JumpDelta and 1p_SprintJumpDelta (the client's jump / sprint-jump view nod). The clips are read as delta clips
// (local additive on the weapon idle reference, identity outside the listed joints), raw full-precision curves (not the 7-digit rounded form),
// sampled at 120 Hz from 0 to the duration inclusive with fppSample; q is the raw sampled quaternion, rotXDeg = 2*atan2(qx,qw) in degrees.

import (
	"fmt"
	"math"
)

const fppCamDeltaRate = 120

var fppCamDeltaClips = []struct{ key, name string }{
	{"1p_JumpDelta", "Characters/Animations/1P/1p_JumpDelta.res"},
	{"1p_SprintJumpDelta", "Characters/Animations/1P/1p_SprintJumpDelta.res"},
}

// fppCamDeltaClip samples the cameraJoint orientation of one parsed delta clip.
func fppCamDeltaClip(cl *fppClip) (map[string]any, error) {
	tr := cl.tracks["cameraJoint"]
	if tr == nil || tr[1] == nil {
		return nil, fmt.Errorf("%s: no cameraJoint orientation track", cl.name)
	}
	n := int(math.Round(cl.duration*fppCamDeltaRate)) + 1
	ts := make([]float64, 0, n+1)
	for i := 0; i < n; i++ {
		ts = append(ts, float64(i)/fppCamDeltaRate)
	}
	if last := ts[len(ts)-1]; math.Abs(last-cl.duration) > 1e-6 {
		ts = append(ts, cl.duration) // duration is not on the 120 Hz grid: end exactly on it
	}
	t, q, rx := make([]any, len(ts)), make([]any, len(ts)), make([]any, len(ts))
	maxYZ := 0.0
	minX, maxX := math.Inf(1), math.Inf(-1)
	for i, tt := range ts {
		v := fppSample(tr[1], tt, fppIdent[1], fppIdent[1])
		t[i] = tt
		q[i] = []float64{v[0], v[1], v[2], v[3]}
		d := 2 * math.Atan2(v[0], v[3]) * 180 / math.Pi
		rx[i] = d
		minX, maxX = math.Min(minX, d), math.Max(maxX, d)
		maxYZ = math.Max(maxYZ, math.Max(math.Abs(v[1]), math.Abs(v[2])))
	}
	return map[string]any{"duration": cl.duration, "t": t, "q": q, "rotXDeg": rx,
		"stats": map[string]any{"samples": len(ts), "rotXMinDeg": minX, "rotXMaxDeg": maxX, "maxAbsQyQz": maxYZ}}, nil
}

func fppPartCameraDeltas(c *fppCtx, out, repo string) (files []fppOut, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("camera-deltas: %v", r)
		}
	}()
	clips := map[string]any{}
	for _, x := range fppCamDeltaClips {
		e := c.store.info(x.name)
		if e == nil {
			return nil, fmt.Errorf("clip %s not in the archives", x.name)
		}
		b, err := c.store.read(x.name)
		if err != nil {
			return nil, err
		}
		m, err := fppCamDeltaClip(fppParseClipEx(x.name, b, false, true, c.sk))
		if err != nil {
			return nil, err
		}
		fmt.Printf("camera-deltas %s: duration %v s, %v\n", x.key, m["duration"], m["stats"])
		delete(m, "stats")
		clips[x.key] = m
	}
	doc := map[string]any{"version": 1, "rate": fppCamDeltaRate, "joint": "cameraJoint", "clips": clips,
		"source": "base-game archives (store) Characters/Animations/1P/{1p_JumpDelta,1p_SprintJumpDelta}.res, DeltaAnimation, raw curves, cameraJoint OrientationCurve, sampled with fppSample at 120 Hz; local additive delta, raw sign"}
	return []fppOut{{"common/fpp-camera-deltas.json", fppJSON(doc)}}, nil
}

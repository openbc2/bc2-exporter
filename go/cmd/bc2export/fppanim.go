package main

// fpp: skeleton, 1P clips (GR2 curves) and the 30 / 60 Hz sampling of the pose packs (port of the Python of
// scripts/build-fpp-weapon.js: parse_clip, parse_json_clip, sample, bake).

import (
	"sort"
	"fmt"
	"math"
	"strings"

	"bc2export/internal/meshfmt"
)

// fppBone is one ske01 bone as the export's ske01.json holds it (values rounded to 7 digits like animToJSON).
type fppBone struct {
	name   string
	parent int
	flags  int64
	pos    [3]float64
	ori    [4]float64
	ss     [9]float64
	inv    [16]float64
}

type fppSkeleton struct {
	bones  []fppBone
	byName map[string]int
}

func fppFloats(v any) []float64 {
	switch x := v.(type) {
	case []float64:
		return x
	case g2Numeric:
		return floatsOf(x)
	}
	panic(fmt.Sprintf("not a float list: %T", v))
}

// fppLoadSkeleton decodes Characters/Skeletons/ske01 of the archives.
func fppLoadSkeleton(s *store) (*fppSkeleton, error) {
	data, err := s.read("Characters/Skeletons/ske01.res")
	if err != nil {
		return nil, err
	}
	var sk *fppSkeleton
	func() {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("ske01: %v", r)
			}
		}()
		pre := g2SplitPrefix(data, "GrannyModel")
		g := newGr2(data[pre.gr2At:], pre.strings)
		tree := g.rootTree()
		skeletons := asList(tree, "Skeletons")
		doc := animToJSON(skeletons[0], newOrdCounter()).(*omap)
		sk = &fppSkeleton{byName: map[string]int{}}
		for i, bv := range asList(doc, "Bones") {
			b := bv.(*omap)
			tr := g2Get(b, "Transform").(*omap)
			fb := fppBone{name: g2Get(b, "Name").(string), parent: int(g2Int(g2Get(b, "ParentIndex"))), flags: g2Int(g2Get(tr, "flags"))}
			copy(fb.pos[:], fppFloats(g2Get(tr, "position")))
			copy(fb.ori[:], fppFloats(g2Get(tr, "orientation")))
			copy(fb.ss[:], fppFloats(g2Get(tr, "scale_shear")))
			inv := fppFloats(g2Get(b, "InverseWorldTransform"))
			if len(inv) != 16 {
				panic("InverseWorldTransform is not 16 floats")
			}
			copy(fb.inv[:], inv)
			if fb.parent < -1 || fb.parent >= i {
				panic("bone parent order")
			}
			sk.byName[fb.name] = i
			sk.bones = append(sk.bones, fb)
		}
		if len(sk.bones) != 147 {
			panic(fmt.Sprintf("ske01 has %d bones, expected 147", len(sk.bones)))
		}
	}()
	return sk, err
}

// fppHname is the bone-name hash of the mesh sets (lower-case djb2 xor).
func fppHname(name string) uint32 {
	h := uint32(5381)
	for _, c := range []byte(strings.ToLower(name)) {
		h = h*33 ^ uint32(c)
	}
	return h
}

// ---- curves

type fppCurve struct {
	ident    bool
	dim, deg int
	knots    []float64
	controls []float64
}

// fppClip is one decoded 1P clip: the three curves of every named track (0 position, 1 orientation, 2 scale/shear; nil = absent).
type fppClip struct {
	name     string
	duration float64
	tracks   map[string]*[3]*fppCurve
	cov      [2]int // unexplained GR2 bytes (total, non-zero)
}

var fppChannels = [3]string{"PositionCurve", "OrientationCurve", "ScaleShearCurve"}
var fppChannelDim = [3]int{3, 4, 9}

func fppCurveOf(c g2Curve) *fppCurve {
	out := &fppCurve{ident: c.format == "DaIdentity", dim: int(c.dimension), knots: c.knots, controls: c.controls}
	if c.degree != nil {
		out.deg = int(g2Int(c.degree))
	}
	return out
}

// fppParseClip is parse_clip (raw curves, full precision) or, with rounded, parse_json_clip (S3 clips that the old export held
// as JSON: curves rounded to 7 digits like the export's anim/*.json). Panics are turned into errors by the caller.
func fppParseClip(name string, data []byte, rounded bool, sk *fppSkeleton) *fppClip {
	return fppParseClipEx(name, data, rounded, false, sk)
}

// fppParseClipEx also reads a DeltaAnimation (delta): the tracks live under Animations[0].TrackGroups[0] and the prefix lists the animated joints.
func fppParseClipEx(name string, data []byte, rounded, delta bool, sk *fppSkeleton) *fppClip {
	kind := "GrannyAnimation"
	if delta {
		kind = "DeltaAnimation"
	}
	pre := g2SplitPrefix(data, kind)
	g := newGr2(data[pre.gr2At:], pre.strings)
	tree := g.rootTree()
	total, nonzero := g.unexplained()
	if nonzero != 0 || total > 64 {
		panic(fmt.Sprintf("unexplained GR2 bytes %d (non-zero %d)", total, nonzero))
	}
	anims, groups := asList(tree, "Animations"), asList(tree, "TrackGroups")
	if delta {
		if len(anims) != 1 || len(groups) != 0 {
			panic("expected one animation and no root track group")
		}
	} else if len(anims) != 1 || len(groups) != 1 {
		panic("expected one animation and one track group")
	}
	clip := &fppClip{name: name, tracks: map[string]*[3]*fppCurve{}, cov: [2]int{total, nonzero}}
	an := anims[0].(*omap)
	if rounded {
		doc := animToJSON(tree, newOrdCounter()).(*omap)
		an = asList(doc, "Animations")[0].(*omap)
		clip.duration = g2Float(g2Get(an, "Duration"))
		if !delta {
			groups = asList(doc, "TrackGroups")
		}
	} else {
		clip.duration = g2Float(g2Get(an, "Duration"))
	}
	if delta {
		groups = asList(an, "TrackGroups")
		if len(groups) != 1 {
			panic("expected one track group in the delta animation")
		}
	}
	stats := newOrdCounter()
	defer func() {
		if delta && len(clip.tracks) > 0 {
			var have []int
			for n := range clip.tracks {
				have = append(have, sk.byName[n])
			}
			sort.Ints(have)
			want := append([]int{}, pre.joints...)
			sort.Ints(want)
			if fmt.Sprint(have) != fmt.Sprint(want) {
				panic("delta joint list != track names")
			}
		}
	}()
	for _, trv := range asList(groups[0].(*omap), "TransformTracks") {
		tr := trv.(*omap)
		tname := g2Get(tr, "Name").(string)
		if _, ok := sk.byName[tname]; !ok {
			panic("track for unknown bone " + tname)
		}
		var cs [3]*fppCurve
		for ci, ch := range fppChannels {
			cd := g2Get(g2Get(tr, ch).(*omap), "CurveData").(*omap)
			var c *fppCurve
			if rounded { // already the JSON form: format / degree / dimension / knots / controls
				c = &fppCurve{ident: g2Get(cd, "format").(string) == "DaIdentity", dim: g2IntAny(g2Get(cd, "dimension")), knots: fppFloats(g2Get(cd, "knots")), controls: fppFloats(g2Get(cd, "controls"))}
				if d := g2Get(cd, "degree"); d != nil {
					c.deg = g2IntAny(d)
				}
			} else {
				c = fppCurveOf(g2DecodeCurve(cd, stats))
			}
			if c.dim != fppChannelDim[ci] {
				panic("curve dimension")
			}
			for _, v := range c.knots {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					panic("non-finite knot")
				}
			}
			for _, v := range c.controls {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					panic("non-finite control")
				}
			}
			for i := 1; i < len(c.knots); i++ {
				if c.knots[i] < c.knots[i-1] {
					panic("knots not sorted")
				}
			}
			cs[ci] = c
		}
		clip.tracks[tname] = &cs
	}
	return clip
}

func g2IntAny(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	}
	panic(fmt.Sprintf("not an integer: %T", v))
}

// fppSample is `sample`: c nil = the bind value, DaIdentity = the identity, otherwise a de Boor evaluation (degree 0..2).
func fppSample(c *fppCurve, t float64, rest, ident []float64) []float64 {
	if c == nil {
		return rest
	}
	if c.ident {
		return ident
	}
	k, v, d, p := c.knots, c.controls, c.dim, c.deg
	if len(k) == 0 {
		return v[:d]
	}
	if p < 0 || p > 2 {
		panic("curve degree")
	}
	if t > k[len(k)-1] {
		t = k[len(k)-1]
	}
	if t < k[0] {
		t = k[0]
	}
	span := len(k) - 1
	for i, x := range k {
		if t <= x {
			span = i
			break
		}
	}
	cl := func(i int) int { return max(0, min(i, len(k)-1)) }
	var pts [3][9]float64
	for j := 0; j <= p; j++ {
		ci := cl(span-p+j) * d
		copy(pts[j][:d], v[ci:ci+d])
	}
	for r := 1; r <= p; r++ {
		for j := p; j >= r; j-- {
			i := span - p + j
			lo, hi := k[cl(i-1)], k[cl(i+p-r)]
			a := 1.0
			if hi > lo {
				a = (t - lo) / (hi - lo)
			}
			for n := 0; n < d; n++ {
				x, y := pts[j-1][n], pts[j][n]
				pts[j][n] = x + float64((y-x)*a)
			}
		}
	}
	return pts[p][:d:d]
}

var fppIdent = [3][]float64{{0, 0, 0}, {0, 0, 0, 1}, {1, 0, 0, 0, 1, 0, 0, 0, 1}}

func fppNorm4(q []float64) [4]float64 {
	sq := []float64{q[0] * q[0], q[1] * q[1], q[2] * q[2], q[3] * q[3]}
	n := math.Sqrt(meshfmt.PySum(sq))
	if !(n > 1e-12) {
		panic("zero quaternion")
	}
	return [4]float64{q[0] / n, q[1] / n, q[2] / n, q[3] / n}
}

// fppPack is one baked clip: times and frame-major float32 poses (px py pz qx qy qz qw per bone).
type fppPack struct {
	name, key string
	duration  float64
	times     []float64
	values    []float32
	flips     int
	scaleErr  float64
	normErr   float64
}

func fppRate(key string) float64 {
	if strings.Contains(key, "Fire") {
		return 60
	}
	return 30
}

// fppBake is `bake`.
func fppBake(clip *fppClip, key string, sk *fppSkeleton, maxFrames int) *fppPack {
	return fppBakeEx(clip, key, fppRate(key), false, sk, maxFrames)
}

// fppBakeEx: delta clips use the identity (not the bind) for an absent track; rate is the sampling rate in Hz.
func fppBakeEx(clip *fppClip, key string, rate float64, delta bool, sk *fppSkeleton, maxFrames int) *fppPack {
	duration := clip.duration
	var times []float64
	if duration <= 1/rate+1e-6 {
		times = []float64{0, duration}
	} else {
		n := int(math.Floor(duration * rate))
		for i := 0; i <= n; i++ {
			times = append(times, float64(i)/rate)
		}
		times = append(times, duration)
	}
	if len(times) > 2 && times[len(times)-2] >= duration {
		times = append(times[:len(times)-2], times[len(times)-1])
	}
	if len(times) > maxFrames || times[0] != 0 || times[len(times)-1] != duration {
		panic(fmt.Sprintf("clip %s: %d frames", clip.name, len(times)))
	}
	for i := 1; i < len(times); i++ {
		if !(times[i] > times[i-1]) {
			panic("times not increasing")
		}
	}
	p := &fppPack{name: clip.name, key: key, duration: duration, times: times, values: make([]float32, 0, len(times)*len(sk.bones)*7)}
	prev := make([]*[4]float64, len(sk.bones))
	for _, time := range times {
		for i := range sk.bones {
			b := &sk.bones[i]
			tr := clip.tracks[b.name]
			var cs [3]*fppCurve
			if tr != nil {
				cs = *tr
			}
			rp, ro, rs := b.pos[:], b.ori[:], b.ss[:]
			if delta {
				rp, ro, rs = fppIdent[0], fppIdent[1], fppIdent[2]
			}
			pos := fppSample(cs[0], time, rp, fppIdent[0])
			ori := fppSample(cs[1], time, ro, fppIdent[1])
			ss := fppSample(cs[2], time, rs, fppIdent[2])
			for n, x := range ss {
				p.scaleErr = max(p.scaleErr, math.Abs(x-fppIdent[2][n]))
			}
			if p.scaleErr >= 1e-6 {
				panic("meaningful scale/shear")
			}
			q := fppNorm4(ori)
			if pv := prev[i]; pv != nil {
				d := meshfmt.PySum([]float64{q[0] * pv[0], q[1] * pv[1], q[2] * pv[2], q[3] * pv[3]})
				if d < 0 {
					q = [4]float64{-q[0], -q[1], -q[2], -q[3]}
					p.flips++
				}
			}
			qq := q
			prev[i] = &qq
			f := [7]float32{float32(pos[0]), float32(pos[1]), float32(pos[2]), float32(q[0]), float32(q[1]), float32(q[2]), float32(q[3])}
			sq := []float64{float64(f[3]) * float64(f[3]), float64(f[4]) * float64(f[4]), float64(f[5]) * float64(f[5]), float64(f[6]) * float64(f[6])}
			p.normErr = max(p.normErr, math.Abs(math.Sqrt(meshfmt.PySum(sq))-1))
			for _, v := range f {
				if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
					panic("non-finite pose value")
				}
			}
			p.values = append(p.values, f[:]...)
		}
	}
	if p.normErr >= 1e-6 {
		panic("quaternion norm")
	}
	return p
}

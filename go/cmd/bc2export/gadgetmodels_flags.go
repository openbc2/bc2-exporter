package main

// flag-pack (build-flag-pack.js) and flag-anim (build-flag-anim.py), see gadgetmodels.go.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// ---- flag-pack

type gmGeom struct {
	positions, normals, uv []float32
	index                  []uint16
	ranges                 []any
}

func gmGrab(g *gmGlb, subset, uvAttr string) (*gmGeom, error) {
	var p *gmPrim
	for mi := range g.doc.Meshes {
		for pi := range g.doc.Meshes[mi].Primitives {
			q := &g.doc.Meshes[mi].Primitives[pi]
			if s, _ := q.Extras["subset"].(string); s == subset {
				p = q
				break
			}
		}
		if p != nil {
			break
		}
	}
	if p == nil {
		return nil, fmt.Errorf("GLB has no primitive %s", subset)
	}
	pos, err := g.floats(p.Attributes["POSITION"])
	if err != nil {
		return nil, err
	}
	nor, err := g.floats(p.Attributes["NORMAL"])
	if err != nil {
		return nil, err
	}
	uv, err := g.floats(p.Attributes[uvAttr])
	if err != nil {
		return nil, err
	}
	ia, err := g.acc(*p.Indices)
	if err != nil {
		return nil, err
	}
	idx := make([]uint16, len(ia.u))
	for i, v := range ia.u {
		idx[i] = uint16(v) // Uint16Array(...) of the merged geometry
	}
	return &gmGeom{positions: pos, normals: nor, uv: uv, index: idx}, nil
}

func gmMerge(parts []*gmGeom) (*gmGeom, error) {
	nv, ni := 0, 0
	for _, p := range parts {
		nv += len(p.positions) / 3
		ni += len(p.index)
	}
	if nv > 65535 {
		return nil, fmt.Errorf("merged geometry has %d vertices (uint16 index)", nv)
	}
	m := &gmGeom{}
	v, i := 0, 0
	for _, p := range parts {
		n := len(p.positions) / 3
		if len(p.normals) != n*3 || len(p.uv) != n*2 {
			return nil, fmt.Errorf("attribute length mismatch")
		}
		m.positions = append(m.positions, p.positions...)
		m.normals = append(m.normals, p.normals...)
		m.uv = append(m.uv, p.uv...)
		for _, k := range p.index {
			if int(k) >= n {
				return nil, fmt.Errorf("index out of range")
			}
			m.index = append(m.index, uint16(int(k)+v))
		}
		m.ranges = append(m.ranges, gmO("firstIndex", i, "indexCount", len(p.index), "firstVertex", v, "vertexCount", n))
		v += n
		i += len(p.index)
	}
	return m, nil
}

func gmRunFlagPack(args []string) error {
	a, err := gmParse("flag-pack", args)
	if err != nil {
		return err
	}
	const poleSrc = "meshes/Objects/Objects/MP_FlagPole_Mobile_01/MP_FlagPole_Mobile_01_Mesh.glb"
	const clothSub = "lod1|Flag|FlagShape_FlagShader"
	poleSubsets := []string{"lod0|MP_FlagPole_Mobile_01_MP_FlagPole_Mobile_01_Metal", "lod0|MP_FlagPole_Mobile_01_MP_FlagPole_Mobile_01_Sandbags"}
	textures := [][2]string{
		{"flag-neutral.dds", "textures/Textures/Street_Objects/Flag_Neutral_C.dds"},
		{"flag-us.dds", "textures/Textures/Street_Objects/Flag_US_C.dds"},
		{"flag-rus.dds", "textures/Textures/Street_Objects/Flag_RUS_C.dds"},
	}
	var srcs []gmSrc
	load := func(rel string) (*gmGlb, error) {
		b, err := gmReadSrc(a.fe, rel, &srcs)
		if err != nil {
			return nil, err
		}
		return gmReadGlb(b)
	}
	poleGlb, err := load(poleSrc)
	if err != nil {
		return err
	}
	var pparts []*gmGeom
	for _, s := range poleSubsets {
		p, err := gmGrab(poleGlb, s, "TEXCOORD_1")
		if err != nil {
			return err
		}
		pparts = append(pparts, p)
	}
	pole, err := gmMerge(pparts)
	if err != nil {
		return err
	}
	clothGlb, err := load("meshes/Objects/Gameplay/Flag_US/Flag_US_Mesh.glb")
	if err != nil {
		return err
	}
	c0, err := gmGrab(clothGlb, clothSub, "TEXCOORD_0")
	if err != nil {
		return err
	}
	cloth, err := gmMerge([]*gmGeom{c0})
	if err != nil {
		return err
	}
	for _, o := range []struct{ key, rel string }{{"clothRus", "meshes/Objects/Gameplay/Flag_RUS/Flag_RUS_Mesh.glb"}, {"clothNeutral", "meshes/Objects/Gameplay/Flag_Neutral/Flag_Neutral_Mesh.glb"}} {
		g, err := load(o.rel)
		if err != nil {
			return err
		}
		p, err := gmGrab(g, clothSub, "TEXCOORD_0")
		if err != nil {
			return err
		}
		other, err := gmMerge([]*gmGeom{p})
		if err != nil {
			return err
		}
		if len(other.index) != len(cloth.index) || len(other.positions) != len(cloth.positions) || !bytes.Equal(gmF32Bytes(other.positions), gmF32Bytes(cloth.positions)) {
			return fmt.Errorf("%s geometry differs from the US cloth", o.key)
		}
	}
	var blob gmBlob
	describe := func(g *gmGeom) *gmObj {
		o := gmO("vertices", len(g.positions)/3, "indices", len(g.index))
		o.set("positionOffset", blob.put(gmF32Bytes(g.positions)))
		o.set("normalOffset", blob.put(gmF32Bytes(g.normals)))
		o.set("uvOffset", blob.put(gmF32Bytes(g.uv)))
		o.set("indexOffset", blob.put(gmU16Bytes(g.index)))
		o.set("bounds", gmR5s(gmBounds6(g.positions)))
		return o
	}
	poleJ := describe(pole)
	poleJ.set("sections", pole.ranges)
	poleJ.set("sectionNames", []any{"metal", "sandbags"})
	poleJ.set("uvSet", "TEXCOORD_1 (unwrap of MP_FlagPole_Mobile_01_OcRGB; the texture is NOT shipped: it is packed data, not albedo)")
	clothJ := describe(cloth)
	clothJ.set("textures", gmO("neutral", "flag-neutral.dds", "us", "flag-us.dds", "rus", "flag-rus.dds"))
	clothJ.set("uvSet", "TEXCOORD_0")
	js := gmO("version", 1, "pole", poleJ, "cloth", clothJ)
	out := []gmOut{}
	var files []any
	for _, t := range textures {
		b, err := gmReadSrc(a.fe, t[1], &srcs)
		if err != nil {
			return err
		}
		files = append(files, gmO("name", t[0], "bytes", len(b), "sha256", gmSha(b), "source", t[1]))
		out = append(out, gmOut{"flags/" + t[0], b})
	}
	js.set("source", gmSrcJSON(srcs))
	js.set("files", files)
	out = append(out, gmOut{"flags/flags.json", gmJSON(js)}, gmOut{"flags/flags.bin", blob.b})
	return gmWriteAll(a, "flag-pack", out)
}

// ---- flag-anim (Python: sum() is compensated since 3.12, math.dist is the CPython vector_norm)

// gmSum is Python's sum() of floats: first item, then Neumaier compensation.
func gmSum(v ...float64) float64 {
	f := 0.0 + v[0]
	c := 0.0
	for _, x := range v[1:] {
		t := f + x
		if math.Abs(f) >= math.Abs(x) {
			c += float64(f-t) + x
		} else {
			c += float64(x-t) + f
		}
		f = t
	}
	if c != 0 && !math.IsInf(c, 0) && !math.IsNaN(c) {
		f += c
	}
	return f
}

func gmDlMul(x, y float64) (hi, lo float64) {
	hi = x * y
	lo = math.FMA(x, y, -hi)
	return
}

func gmDlFastSum(a, b float64) (hi, lo float64) {
	hi = a + b
	lo = float64(a-hi) + b
	return
}

// gmDist is math.dist(p, q) for three coordinates (CPython 3.12+ vector_norm).
func gmDist(p, q [3]float64) float64 {
	var vec [3]float64
	max := 0.0
	for i := range vec {
		vec[i] = math.Abs(p[i] - q[i])
		if vec[i] > max {
			max = vec[i]
		}
	}
	if max == 0 {
		return max
	}
	_, e := math.Frexp(max)
	scale := math.Ldexp(1.0, -e)
	csum, frac1, frac2 := 1.0, 0.0, 0.0
	for _, x := range vec {
		x *= scale
		phi, plo := gmDlMul(x, x)
		shi, slo := gmDlFastSum(csum, phi)
		csum = shi
		frac1 += plo
		frac2 += slo
	}
	h := math.Sqrt(csum - 1.0 + (frac1 + frac2))
	phi, plo := gmDlMul(-h, h)
	shi, slo := gmDlFastSum(csum, phi)
	csum = shi
	frac1 += plo
	frac2 += slo
	x := csum - 1.0 + (frac1 + frac2)
	h += x / (2.0 * h)
	return h / scale
}

type gmCurve struct {
	CurveData struct {
		Format    string    `json:"format"`
		Dimension int       `json:"dimension"`
		Degree    int       `json:"degree"`
		Knots     []float64 `json:"knots"`
		Controls  []float64 `json:"controls"`
	} `json:"CurveData"`
}

// gmSampleCurve is sample_curve of build-flag-anim.py (identity = None).
func gmSampleCurve(curve *gmCurve, t float64, fallback []float64) []float64 {
	d := &curve.CurveData
	size, knots, controls := d.Dimension, d.Knots, d.Controls
	if d.Format == "DaIdentity" || len(controls) == 0 {
		return fallback
	}
	if len(knots) == 0 {
		return append([]float64(nil), controls[:size]...)
	}
	count := len(knots)
	degree := d.Degree
	span := count - 1
	for k := 0; k < count; k++ {
		if t <= knots[k] {
			span = k
			break
		}
	}
	if count == 1 || degree == 0 {
		return append([]float64(nil), controls[span*size:(span+1)*size]...)
	}
	knot := func(i int) float64 { return knots[max(0, min(i-1, count-1))] }
	control := func(i int) []float64 {
		i = max(0, min(i, count-1))
		return controls[i*size : (i+1)*size]
	}
	points := make([][]float64, degree+1)
	for j := 0; j <= degree; j++ {
		points[j] = append([]float64(nil), control(span-degree+j)...)
	}
	for r := 1; r <= degree; r++ {
		for j := degree; j >= r; j-- {
			index := span - degree + j
			low, high := knot(index), knot(index+degree-r+1)
			alpha := 1.0
			if high > low {
				alpha = (t - low) / (high - low)
			}
			np := make([]float64, len(points[j]))
			for i := range np {
				a, b := points[j-1][i], points[j][i]
				np[i] = a + float64((b-a)*alpha)
			}
			points[j] = np
		}
	}
	return points[degree]
}

func gmNormalised(v []float64) []float64 {
	sq := make([]float64, len(v))
	for i, x := range v {
		sq[i] = x * x
	}
	l := math.Sqrt(gmSum(sq...))
	if l == 0 {
		l = 1.0
	}
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = x / l
	}
	return out
}

type gmM4 [4][4]float64

func gmMul(a, b *gmM4) *gmM4 {
	var o gmM4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			var t [4]float64
			for k := 0; k < 4; k++ {
				t[k] = a[i][k] * b[k][j]
			}
			o[i][j] = gmSum(t[:]...)
		}
	}
	return &o
}

func gmLocalMatrix(position, q, ss []float64) *gmM4 {
	x, y, z, w := q[0], q[1], q[2], q[3]
	r := [3][3]float64{
		{1 - float64(2*float64(y*y+z*z)), float64(2 * float64(x*y-z*w)), float64(2 * float64(x*z+y*w))},
		{float64(2 * float64(x*y+z*w)), 1 - float64(2*float64(x*x+z*z)), float64(2 * float64(y*z-x*w))},
		{float64(2 * float64(x*z-y*w)), float64(2 * float64(y*z+x*w)), 1 - float64(2*float64(x*x+y*y))},
	}
	var s [3][3]float64
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			s[i][j] = ss[j*3+i]
		}
	}
	var m gmM4
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			m[i][j] = gmSum(r[i][0]*s[0][j], r[i][1]*s[1][j], r[i][2]*s[2][j])
		}
		m[i][3] = position[i]
	}
	m[3] = [4]float64{0, 0, 0, 1}
	return &m
}

// gmPyRound3 is round(x, 3): the correctly rounded decimal, as Python does it.
func gmPyRound3(x float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', 3, 64), 64)
	return v
}

func gmRunFlagAnim(args []string) error {
	a, err := gmParse("flag-anim", args)
	if err != nil {
		return err
	}
	const (
		animRel = "anim/Objects/Objects/Flag/Flag_Animation.json"
		skeRel  = "anim/Objects/Objects/Flag/Flag_Ske.json"
		glbRel  = "meshes/Objects/Gameplay/Flag_US/Flag_US_Mesh.glb"
		fps     = 30
	)
	var srcs []gmSrc
	var animDoc struct {
		Tree struct {
			Animations []struct {
				Duration float64 `json:"Duration"`
			} `json:"Animations"`
			TrackGroups []struct {
				TransformTracks []struct {
					Name             string  `json:"Name"`
					OrientationCurve gmCurve `json:"OrientationCurve"`
					PositionCurve    gmCurve `json:"PositionCurve"`
					ScaleShearCurve  gmCurve `json:"ScaleShearCurve"`
				} `json:"TransformTracks"`
			} `json:"TrackGroups"`
		} `json:"tree"`
	}
	var skeDoc struct {
		Tree struct {
			Skeletons []struct {
				Bones []struct {
					Name      string `json:"Name"`
					Parent    int    `json:"ParentIndex"`
					Transform struct {
						Position    []float64 `json:"position"`
						Orientation []float64 `json:"orientation"`
						ScaleShear  []float64 `json:"scale_shear"`
					} `json:"Transform"`
					Inverse []float64 `json:"InverseWorldTransform"`
				} `json:"Bones"`
			} `json:"Skeletons"`
		} `json:"tree"`
	}
	ab, err := gmRead(a.fe, animRel)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(ab, &animDoc); err != nil {
		return err
	}
	sb, err := gmRead(a.fe, skeRel)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(sb, &skeDoc); err != nil {
		return err
	}
	gb, err := gmRead(a.fe, glbRel)
	if err != nil {
		return err
	}
	for _, s := range []struct {
		rel string
		b   []byte
	}{{animRel, ab}, {skeRel, sb}, {glbRel, gb}} {
		srcs = append(srcs, gmSrc{s.rel, len(s.b), gmSha(s.b)})
	}
	bones := skeDoc.Tree.Skeletons[0].Bones
	duration := animDoc.Tree.Animations[0].Duration
	byName := map[string]int{}
	for i, b := range bones {
		byName[b.Name] = i
	}
	tracks := map[int]int{} // bone -> index into TransformTracks
	group := animDoc.Tree.TrackGroups[0]
	for ti, tr := range group.TransformTracks {
		i, ok := byName[tr.Name]
		if !ok {
			return fmt.Errorf("track without bone: %s", tr.Name)
		}
		tracks[i] = ti
		if tr.ScaleShearCurve.CurveData.Format != "DaIdentity" {
			return fmt.Errorf("ScaleShearCurve present: not decoded")
		}
	}
	g, err := gmReadGlb(gb)
	if err != nil {
		return err
	}
	prim := g.doc.Meshes[0].Primitives[0]
	if lod, _ := gmExtraNum(prim.Extras, "lod"); lod != 0 || gmExtraBool(prim.Extras, "zonly") {
		return fmt.Errorf("primitive 0 is not lod0 non-zonly")
	}
	var palette []int
	for _, v := range prim.Extras["bone_palette"].([]any) {
		palette = append(palette, int(v.(float64)))
	}
	if len(palette) != 21 {
		return fmt.Errorf("palette length %d", len(palette))
	}
	inverse := make([]*gmM4, len(bones))
	for b := range bones {
		var m gmM4
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				m[i][j] = bones[b].Inverse[j*4+i]
			}
		}
		inverse[b] = &m
	}
	pose := func(t float64) []*gmM4 {
		world := make([]*gmM4, len(bones))
		for i, bone := range bones {
			rest := bone.Transform
			var pos, q []float64
			if ti, ok := tracks[i]; ok {
				tr := &group.TransformTracks[ti]
				pos = gmSampleCurve(&tr.PositionCurve, t, rest.Position)
				q = gmNormalised(gmSampleCurve(&tr.OrientationCurve, t, rest.Orientation))
			} else {
				pos, q = rest.Position, rest.Orientation
			}
			local := gmLocalMatrix(pos, q, rest.ScaleShear)
			if bone.Parent < 0 {
				world[i] = local
			} else {
				world[i] = gmMul(world[bone.Parent], local)
			}
		}
		return world
	}
	skin := func(world []*gmM4) []*gmM4 {
		out := make([]*gmM4, len(palette))
		for r, b := range palette {
			out[r] = gmMul(world[b], inverse[b])
		}
		return out
	}
	frames := int(math.RoundToEven(float64(duration * fps)))
	buf := make([]float32, 0, frames*21*12)
	var first []*gmM4
	maxDevBind := 0.0
	for f := 0; f < frames; f++ {
		mats := skin(pose(float64(f) / fps))
		if f == 0 {
			first = mats
			for _, m := range mats {
				for i := 0; i < 3; i++ {
					for j := 0; j < 4; j++ {
						want := 0.0
						if i == j {
							want = 1.0
						}
						maxDevBind = math.Max(maxDevBind, math.Abs(m[i][j]-want))
					}
				}
			}
		}
		for _, m := range mats {
			for i := 0; i < 3; i++ {
				for j := 0; j < 4; j++ {
					buf = append(buf, float32(m[i][j]))
				}
			}
		}
	}
	maxDiff := func(x, y []*gmM4) float64 {
		e := 0.0
		for b := 0; b < 21; b++ {
			for i := 0; i < 3; i++ {
				for j := 0; j < 4; j++ {
					e = math.Max(e, math.Abs(x[b][i][j]-y[b][i][j]))
				}
			}
		}
		return e
	}
	loopErr := maxDiff(skin(pose(duration)), first)
	stepErr := maxDiff(skin(pose(float64(frames-1)/fps)), first)
	posAcc, err := g.floats(prim.Attributes["POSITION"])
	if err != nil {
		return err
	}
	idxAcc, err := g.acc(prim.Attributes["_BONE_INDEX_0"])
	if err != nil {
		return err
	}
	wgtAcc, err := g.acc(prim.Attributes["_BONE_WEIGHT_0"])
	if err != nil {
		return err
	}
	nv := len(posAcc) / 3
	maxDisp, maxFrame := 0.0, 0
	row := 12 * 21
	for f := 0; f < frames; f++ {
		base := f * row
		for v := 0; v < nv; v++ {
			p := [3]float64{float64(posAcc[v*3]), float64(posAcc[v*3+1]), float64(posAcc[v*3+2])}
			var ox, oy, oz float64
			wsum := 0
			for k := 0; k < 4; k++ {
				wsum += int(wgtAcc.u[v*4+k])
			}
			if wsum == 0 {
				wsum = 1
			}
			for k := 0; k < 4; k++ {
				w := float64(wgtAcc.u[v*4+k]) / float64(wsum)
				if w == 0 {
					continue
				}
				o := base + int(idxAcc.u[v*4+k])*12
				m := func(n int) float64 { return float64(buf[o+n]) }
				ox += float64(w * (float64(float64(float64(m(0)*p[0])+float64(m(1)*p[1]))+float64(m(2)*p[2])) + m(3)))
				oy += float64(w * (float64(float64(float64(m(4)*p[0])+float64(m(5)*p[1]))+float64(m(6)*p[2])) + m(7)))
				oz += float64(w * (float64(float64(float64(m(8)*p[0])+float64(m(9)*p[1]))+float64(m(10)*p[2])) + m(11)))
			}
			if d := gmDist([3]float64{ox, oy, oz}, p); d > maxDisp {
				maxDisp, maxFrame = d, f
			}
		}
	}
	var near []any
	for r := 0; r < 21; r++ {
		wb := bones[palette[r]].Inverse
		var bp [3]float64
		for c := 0; c < 3; c++ {
			bp[c] = -float64(float64(float64(wb[4*c]*wb[12])+float64(wb[4*c+1]*wb[13])) + float64(wb[4*c+2]*wb[14]))
		}
		best, have := 0.0, false
		for v := 0; v < nv; v++ {
			if int(idxAcc.u[v*4]) == r && wgtAcc.u[v*4] >= 128 {
				d := gmDist([3]float64{float64(posAcc[v*3]), float64(posAcc[v*3+1]), float64(posAcc[v*3+2])}, bp)
				if !have || d < best {
					best, have = d, true
				}
			}
		}
		if have {
			near = append(near, gmPy(gmPyRound3(best)))
		} else {
			near = append(near, nil)
		}
	}
	names := make([]any, len(palette))
	skel := make([]any, len(palette))
	for i, b := range palette {
		names[i] = bones[b].Name
		skel[i] = b
	}
	bin := gmF32Bytes(buf)
	meta := gmO("version", 1, "frames", frames, "fps", fps, "duration", gmPy(duration),
		"loop", "frames 0..frames-1 then wraps to frame 0",
		"lastFrameEqualsFirst", false, "loopClosureError", gmPy(loopErr), "lastToFirstStepError", gmPy(stepErr),
		"bones", names, "skeletonIndices", skel,
		"layout", "float32 little-endian; [frame][bone in `bones` order = vertex bone index][12 floats = top 3 rows of a column-vector 4x4, row-major: "+
			"out = M3x4 * (x, y, z, 1)]; floats per frame = bones * 12; offset of (f, b) = (f * bones + b) * 12 floats",
		"matrix", "skinning = boneWorld(t) * InverseWorldTransform (Granny row matrices transposed to column form); identity at bind",
		"space", "object space of the GLB lod0/lod1 cloth (Flag_US/RUS/Neutral share skeleton, clip and geometry); metres, Y up, cloth hangs along -z, hoisted edge on z = 0",
		"bytes", len(bin),
		"checks", gmO("maxDeviationFrame0FromIdentity", gmPy(maxDevBind), "maxVertexDisplacement", gmPy(maxDisp), "maxDisplacementFrame", maxFrame,
			"nearestDominantVertexToBoneBindPerPaletteRow", near),
		"source", gmSrcJSON(srcs))
	fmt.Printf("frames %d @ %d Hz, %d bytes\n", frames, fps, len(bin))
	return gmWriteAll(a, "flag-anim", []gmOut{{"flags/flag-anim.bin", bin}, {"flags/flag-anim.json", gmJSON(meta)}})
}


package main

// build_weapons.py: the skeleton arithmetic. 4x4 matrices are rows for column vectors (translation in the last column). Sums start
// at 0.0 and add left to right, like Python's sum() on floats, so the results are bit for bit the same.

import (
	"math"
	"regexp"
	"sort"
	"strconv"
)

type wMat [4][4]float64

func wmul(a, b wMat) wMat {
	var o wMat
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			s := 0.0
			for k := 0; k < 4; k++ {
				s += a[r][k] * b[k][c]
			}
			o[r][c] = s
		}
	}
	return o
}

func wIdentity() wMat {
	var m wMat
	for i := 0; i < 4; i++ {
		m[i][i] = 1
	}
	return m
}

func wQuatMatrix(position, quaternion []float64) wMat {
	x, y, z, w := quaternion[0], quaternion[1], quaternion[2], quaternion[3]
	n := math.Sqrt(x*x + y*y + z*z + w*w)
	if n == 0 {
		n = 1.0
	}
	x, y, z, w = x/n, y/n, z/n, w/n
	return wMat{
		{1 - 2*(y*y+z*z), 2 * (x*y - z*w), 2 * (x*z + y*w), position[0]},
		{2 * (x*y + z*w), 1 - 2*(x*x+z*z), 2 * (y*z - x*w), position[1]},
		{2 * (x*z - y*w), 2 * (y*z + x*w), 1 - 2*(x*x+y*y), position[2]},
		{0, 0, 0, 1},
	}
}

func wRigidInverse(m wMat) wMat {
	var r [3][3]float64
	for i := 0; i < 3; i++ {
		for c := 0; c < 3; c++ {
			r[i][c] = m[c][i]
		}
	}
	var t [3]float64
	for i := 0; i < 3; i++ {
		s := 0.0
		for k := 0; k < 3; k++ {
			s += r[i][k] * m[k][3]
		}
		t[i] = -s
	}
	return wMat{{r[0][0], r[0][1], r[0][2], t[0]}, {r[1][0], r[1][1], r[1][2], t[1]}, {r[2][0], r[2][1], r[2][2], t[2]}, {0, 0, 0, 1}}
}

// wGrannyInverseBind: Granny stores 16 floats for row vectors; this is the same matrix for column vectors.
func wGrannyInverseBind(flat []float64) wMat {
	var m wMat
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			m[r][c] = flat[c*4+r]
		}
	}
	return m
}

func wQuaternionOf(m wMat) []float64 {
	trace := m[0][0] + m[1][1] + m[2][2]
	var q [4]float64
	if trace > 0 {
		k := math.Sqrt(trace+1.0) * 2
		q = [4]float64{(m[2][1] - m[1][2]) / k, (m[0][2] - m[2][0]) / k, (m[1][0] - m[0][1]) / k, k / 4}
	} else {
		i := 0
		for a := 1; a < 3; a++ {
			if m[a][a] > m[i][i] {
				i = a
			}
		}
		j, l := (i+1)%3, (i+2)%3
		k := math.Sqrt(1.0+m[i][i]-m[j][j]-m[l][l]) * 2
		q = [4]float64{0, 0, 0, (m[l][j] - m[j][l]) / k}
		q[i], q[j], q[l] = k/4, (m[j][i]+m[i][j])/k, (m[l][i]+m[i][l])/k
	}
	out := make([]float64, 4)
	for i, v := range q {
		out[i] = pyRound(v, 6)
	}
	return out
}

func wRound(v float64, digits int) float64 { return pyRound(v, digits) }

// ---- skeleton and pose

type wBone struct {
	name     string
	parent   int
	position []float64
	orient   []float64
	inverse  []float64
}

func wSkeleton(doc any) []wBone {
	bones := wlList(oSkel(doc))
	out := make([]wBone, len(bones))
	for i, b := range bones {
		m := asMap(b)
		tr := asMap(m["Transform"])
		out[i] = wBone{name: asStr(m["Name"]), parent: wInt(m["ParentIndex"]), position: wFloats(tr["position"]), orient: wFloats(tr["orientation"]), inverse: wFloats(m["InverseWorldTransform"])}
	}
	return out
}

func oSkel(doc any) any {
	return asMap(wlList(asMap(asMap(doc)["tree"])["Skeletons"])[0])["Bones"]
}

func wInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	panic("integer expected")
}

func wFloats(v any) []float64 {
	l := wlList(v)
	out := make([]float64, len(l))
	for i, e := range l {
		out[i] = pyF(e)
	}
	return out
}

// wTracks is the TransformTracks of a pose file by name.
func wTracks(doc any) map[string]map[string]any {
	tracks := map[string]map[string]any{}
	groups := wlList(asMap(asMap(doc)["tree"])["TrackGroups"])
	for _, t := range wlList(asMap(groups[0])["TransformTracks"]) {
		m := asMap(t)
		tracks[asStr(m["Name"])] = m
	}
	return tracks
}

func wControls(track map[string]any, curve string) []float64 {
	return wFloats(asMap(asMap(track[curve])["CurveData"])["controls"])
}

type wPose map[string][2][]float64 // jntWpn track -> position, orientation (nil: the curve has no control)

// wReadPose is read_pose: the jntWpn tracks of the first frame, and the notes about tracks that are not one rigid frame.
func wReadPose(doc any) (wPose, []string) {
	pose, odd := wPose{}, []string{}
	groups := wlList(asMap(asMap(doc)["tree"])["TrackGroups"])
	for _, t := range wlList(asMap(groups[0])["TransformTracks"]) {
		track := asMap(t)
		name := asStr(track["Name"])
		if len(name) < 6 || name[:6] != "jntWpn" {
			continue
		}
		var values [2][]float64
		for ci, cs := range []struct {
			curve string
			size  int
		}{{"PositionCurve", 3}, {"OrientationCurve", 4}} {
			controls := wControls(track, cs.curve)
			rows := map[string]bool{}
			for i := 0; i+cs.size <= len(controls); i += cs.size {
				key := ""
				for _, v := range controls[i : i+cs.size] {
					r := pyRound(v, 6)
					if r == 0 {
						r = 0
					}
					key += strconv.FormatFloat(r, 'g', -1, 64) + ","
				}
				rows[key] = true
			}
			if len(rows) > 1 {
				odd = append(odd, name+" "+cs.curve+" varies")
			}
			if len(controls) >= cs.size {
				values[ci] = controls[:cs.size]
			}
		}
		if len(wControls(track, "ScaleShearCurve")) > 0 {
			odd = append(odd, name+" has scale/shear")
		}
		pose[name] = values
	}
	return pose, odd
}

// ---- Assembly

type wAssembly struct {
	bones   []wBone
	attach  int
	inverse []wMat
	bind    wMat
	chains  map[int]*wMat
	done    map[int]bool
	pose    wPose
	offsets map[string]wMat
	skin    map[int]*wMat
}

func newWAssembly(bones []wBone, attach int, pose wPose) *wAssembly {
	a := &wAssembly{bones: bones, attach: attach, chains: map[int]*wMat{}, done: map[int]bool{}, pose: pose, offsets: map[string]wMat{}, skin: map[int]*wMat{}}
	for _, b := range bones {
		a.inverse = append(a.inverse, wGrannyInverseBind(b.inverse))
	}
	a.bind = wRigidInverse(a.inverse[attach])
	for n := range bones {
		if c := a.chain(n); c != nil {
			if _, ok := pose[bones[n].name]; ok {
				a.offsets[bones[n].name] = *c
			}
		}
	}
	for n := range bones {
		c := a.chain(n)
		if c == nil {
			continue
		}
		m := wmul(wmul(a.bind, *c), a.inverse[n])
		moved := 0.0
		for r := 0; r < 3; r++ {
			for cc := 0; cc < 4; cc++ {
				id := 0.0
				if r == cc {
					id = 1
				}
				if d := math.Abs(m[r][cc] - id); d > moved {
					moved = d
				}
			}
		}
		if moved > 1e-5 {
			mm := m
			a.skin[n] = &mm
		} else {
			a.skin[n] = nil
		}
	}
	return a
}

func (a *wAssembly) local(n int) wMat {
	b := a.bones[n]
	pp := a.pose[b.name]
	position, orientation := pp[0], pp[1]
	if len(position) == 0 {
		position = b.position
	}
	if len(orientation) == 0 {
		orientation = b.orient
	}
	return wQuatMatrix(position, orientation)
}

func (a *wAssembly) chain(n int) *wMat {
	if !a.done[n] {
		a.done[n] = true
		if n == a.attach {
			id := wIdentity()
			a.chains[n] = &id
		} else {
			parent := a.bones[n].parent
			var above *wMat
			if parent >= 0 {
				above = a.chain(parent)
			}
			if above != nil {
				m := wmul(*above, a.local(n))
				a.chains[n] = &m
			} else {
				a.chains[n] = nil
			}
		}
	}
	return a.chains[n]
}

// where is the origin of a bone in the pose in the space of the mesh, or nil.
func (a *wAssembly) where(name string) []float64 {
	chain, ok := a.offsets[name]
	if !ok {
		return nil
	}
	out := make([]float64, 3)
	for i := 0; i < 3; i++ {
		s := 0.0
		for k := 0; k < 3; k++ {
			s += a.bind[i][k] * chain[k][3]
		}
		out[i] = pyRound(s+a.bind[i][3], 4)
	}
	return out
}

func (a *wAssembly) moves() bool {
	for _, m := range a.skin {
		if m != nil {
			return true
		}
	}
	return false
}

type wUsage struct {
	n          int
	sum, biggest float64
}

func wTransform(x, y, z float64, m *[16]float64) (float64, float64, float64) {
	return x*m[0] + y*m[4] + z*m[8] + m[12], x*m[1] + y*m[5] + z*m[9] + m[13], x*m[2] + y*m[6] + z*m[10] + m[14]
}

var wIdentity16 = [16]float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1}

// apply skins the primitive's vertices in place (positions and normals).
func (a *wAssembly) apply(p *wPrim, names []string, usage map[string]*wUsage) {
	positions, normals := p.positions, p.normals
	if p.matrix != wIdentity16 {
		m := p.matrix
		rot := m
		rot[12], rot[13], rot[14], rot[15] = 0, 0, 0, 1
		np := make([]float64, len(positions))
		for i := 0; i < len(positions); i += 3 {
			np[i], np[i+1], np[i+2] = wTransform(positions[i], positions[i+1], positions[i+2], &m)
		}
		positions = np
		if normals != nil {
			nn := make([]float64, len(normals))
			for i := 0; i < len(normals); i += 3 {
				nn[i], nn[i+1], nn[i+2] = wTransform(normals[i], normals[i+1], normals[i+2], &rot)
			}
			normals = nn
		}
		p.matrix = wIdentity16
	}
	count := len(positions) / 3
	per := len(p.bones) / count
	outP := append([]float64(nil), positions...)
	var outN []float64
	if normals != nil {
		outN = append([]float64(nil), normals...)
	}
	type slot struct {
		bone int
		w    float64
	}
	for v := 0; v < count; v++ {
		var slots []slot
		for k := 0; k < per; k++ {
			if w := p.weights[v*per+k]; w > 0 {
				slots = append(slots, slot{p.bones[v*per+k], w})
			}
		}
		total := 0.0
		for _, s := range slots {
			total += s.w
		}
		if len(slots) == 0 || total <= 0 {
			continue
		}
		pp := positions[v*3 : v*3+3]
		var n []float64
		if normals != nil {
			n = normals[v*3 : v*3+3]
		}
		var q, m [3]float64
		for _, s := range slots {
			matrix := a.skin[s.bone]
			share := s.w / total
			for i := 0; i < 3; i++ {
				if matrix == nil {
					q[i] += share * pp[i]
					if n != nil {
						m[i] += share * n[i]
					}
				} else {
					q[i] += share * (matrix[i][0]*pp[0] + matrix[i][1]*pp[1] + matrix[i][2]*pp[2] + matrix[i][3])
					if n != nil {
						m[i] += share * (matrix[i][0]*n[0] + matrix[i][1]*n[1] + matrix[i][2]*n[2])
					}
				}
			}
		}
		copy(outP[v*3:v*3+3], q[:])
		if n != nil {
			length := math.Sqrt(m[0]*m[0] + m[1]*m[1] + m[2]*m[2])
			if length == 0 {
				length = 1.0
			}
			nl := math.Sqrt(n[0]*n[0] + n[1]*n[1] + n[2]*n[2])
			for i := 0; i < 3; i++ {
				outN[v*3+i] = m[i] / length * nl
			}
		}
		main := slots[0]
		for _, s := range slots[1:] {
			if s.w > main.w {
				main = s
			}
		}
		st := usage[names[main.bone]]
		if st == nil {
			st = &wUsage{}
			usage[names[main.bone]] = st
		}
		dx, dy, dz := pp[0]-q[0], pp[1]-q[1], pp[2]-q[2]
		d := math.Sqrt(dx*dx + dy*dy + dz*dz)
		st.n++
		st.sum += d
		if d > st.biggest {
			st.biggest = d
		}
	}
	p.positions, p.normals = outP, outN
}

func wSortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ---- grip

var wFingers = map[string]*regexp.Regexp{
	"Left":  regexp.MustCompile(`^LeftHand(Thumb|Index|Middle|Ring|Pinky)\d$`),
	"Right": regexp.MustCompile(`^RightHand(Thumb|Index|Middle|Ring|Pinky)\d$`),
}

func wIndexOf(names []string, name string) int {
	for i, n := range names {
		if n == name {
			return i
		}
	}
	panic("ValueError: " + name + " is not in the skeleton")
}

// wGrip is grip_of: hand targets of a weapon's HandsIkPose relative to the attach bone, nil if the pose lacks the tracks.
func wGrip(poseDoc any, bones []wBone, names []string, attach int) *omap {
	tracks := wTracks(poseDoc)
	local := func(n int) wMat {
		b := bones[n]
		track, ok := tracks[b.name]
		if !ok {
			return wQuatMatrix(b.position, b.orient)
		}
		position := wControls(track, "PositionCurve")
		if len(position) > 3 {
			position = position[:3]
		}
		orientation := wControls(track, "OrientationCurve")
		if len(orientation) > 4 {
			orientation = orientation[:4]
		}
		if len(position) == 0 {
			position = b.position
		}
		if len(orientation) == 0 {
			orientation = b.orient
		}
		return wQuatMatrix(position, orientation)
	}
	var world func(n int) wMat
	world = func(n int) wMat {
		if p := bones[n].parent; p >= 0 {
			return wmul(world(p), local(n))
		}
		return local(n)
	}
	if _, ok := tracks["LeftHand"]; !ok {
		return nil
	}
	if _, ok := tracks["RightHand"]; !ok {
		return nil
	}
	frame := wRigidInverse(world(attach))
	grip := newOmap()
	for _, side := range [][2]string{{"left", "LeftHand"}, {"right", "RightHand"}} {
		rel := wmul(frame, world(wIndexOf(names, side[1])))
		v := []float64{pyRound(rel[0][3], 5), pyRound(rel[1][3], 5), pyRound(rel[2][3], 5)}
		grip.set(side[0], append(v, wQuaternionOf(rel)...))
	}
	elbow := func(m wMat) []float64 {
		return []float64{pyRound(m[0][3], 5), pyRound(m[1][3], 5), pyRound(m[2][3], 5)}
	}
	armOf := func(side string) *omap {
		arm := wmul(frame, world(wIndexOf(names, side+"Arm")))
		fore := wmul(frame, world(wIndexOf(names, side+"ForeArm")))
		fingers := newOmap()
		for number, b := range bones {
			if !wFingers[side].MatchString(b.name) {
				continue
			}
			t, ok := tracks[b.name]
			if !ok {
				continue
			}
			c := wControls(t, "OrientationCurve")
			if len(c) == 0 {
				continue
			}
			if len(c) > 4 {
				c = c[:4]
			}
			vals := make([]float64, len(c))
			for i, v := range c {
				vals[i] = pyRound(v, 6)
			}
			fingers.set(strconv.Itoa(number), vals)
		}
		return om("elbow", elbow(fore), "arm", wQuaternionOf(arm), "fore", wQuaternionOf(fore),
			"roll", wQuaternionOf(local(wIndexOf(names, side+"ArmRoll"))), "fore_roll", wQuaternionOf(local(wIndexOf(names, side+"ForeArmRoll"))),
			"fingers", fingers)
	}
	left := armOf("Left")
	for i, k := range left.keys {
		grip.set(k, left.vals[i])
	}
	grip.set("right_arm", armOf("Right"))
	return grip
}

package main

// Step 7: GrannyModel, GrannyAnimation, DeltaAnimation, AimAnimation, AnimTreeInfo -> anim/<game path>.json,
// anim/index.json, anim/skeleton_links.json. A port of export_tools/export_anim.py (+ gr2.py, see animgr2.go). Output is byte
// for byte the Python export. _status/anim.json is not written.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func formatG(v float64, prec int) string { return strconv.FormatFloat(v, 'g', prec, 64) }

func parseFloat(s string) (float64, error) { return strconv.ParseFloat(s, 64) }

var animGr2Types = []string{"GrannyModel", "GrannyAnimation", "DeltaAnimation"}

const animQuatTol = 1e-3

type animBindTrack struct {
	name   string
	oriDim int64
	oriFmt string
	ori    []float64 // first 4 controls
	posDim int64
	posFmt string
	pos    []float64 // first 3 controls
}

type animResult struct {
	name, typ, err string
	output         string
	problems       []string
	stats          *ordCounter
	boneErr        *float64
	boneSpread     *float64
	rootOffset     *[3]float64
	intervalTest   *animIntervalTest
	duration       *float64
	knotErr        *float64
	numBones       int
	trackNames     []string
	joints         []int
	intervals      []g2Interval
	unexplained    [2]int
	bones          []string
	bindTransforms map[string]g2Transform // models
	bindTracks     []animBindTrack        // animations
}

type animIntervalTest struct {
	rows, values int
	offGrid      float64
	ordered      bool
}

// animJF is jf: clean_float(v, 7). Non-finite values (strings in Python) are not reproduced.
func animJF(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		panic("non-finite float in anim tree")
	}
	r, _ := parseFloat(formatG(v, 7))
	return r
}

func animJFs(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = animJF(x)
	}
	return out
}

func isCurveDict(o *omap) bool {
	for _, k := range o.keys {
		if strings.HasPrefix(k, "CurveDataHeader_") {
			return true
		}
	}
	return false
}

// animToJSON is to_json.
func animToJSON(v any, stats *ordCounter) any {
	switch x := v.(type) {
	case *omap:
		if isCurveDict(x) {
			c := g2DecodeCurve(x, stats)
			stats.addN("curves", 1)
			stats.addN("fmt_"+c.format, 1)
			return om("format", c.format, "degree", c.degree, "format_id", c.formatID, "dimension", int(c.dimension),
				"knots", animJFs(c.knots), "controls", animJFs(c.controls))
		}
		o := newOmap()
		for i, k := range x.keys {
			o.set(k, animToJSON(x.vals[i], stats))
		}
		return o
	case g2Transform:
		return om("flags", x.flags, "position", animJFs(x.position[:]), "orientation", animJFs(x.orientation[:]), "scale_shear", animJFs(x.scaleShear[:]))
	case g2Numeric:
		if x.isFloat() {
			return animJFs(x.f)
		}
		out := make([]int, len(x.i))
		for i, e := range x.i {
			out[i] = int(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = animToJSON(e, stats)
		}
		return out
	case float64:
		return animJF(x)
	}
	return v
}

type m4 [4][4]float64

func animQuatMat(q [4]float64) [3][3]float64 {
	x, y, z, w := q[0], q[1], q[2], q[3]
	return [3][3]float64{
		{1 - 2*float64(float64(y*y)+float64(z*z)), 2 * float64(float64(x*y)-float64(z*w)), 2 * float64(float64(x*z)+float64(y*w))},
		{2 * float64(float64(x*y)+float64(z*w)), 1 - 2*float64(float64(x*x)+float64(z*z)), 2 * float64(float64(y*z)-float64(x*w))},
		{2 * float64(float64(x*z)-float64(y*w)), 2 * float64(float64(y*z)+float64(x*w)), 1 - 2*float64(float64(x*x)+float64(y*y))},
	}
}

// animSum is Python's sum() of floats from the int 0 (3.12+: the first term, then Neumaier compensated summation).
type animSum struct {
	n    int
	f, c float64
}

func (s *animSum) add(x float64) {
	if s.n == 0 {
		s.f = 0 + x
		s.n = 1
		return
	}
	t := s.f + x
	if math.Abs(s.f) >= math.Abs(x) {
		s.c += (s.f - t) + x
	} else {
		s.c += (x - t) + s.f
	}
	s.f = t
	s.n++
}

func (s *animSum) result() float64 {
	if s.c != 0 && !math.IsInf(s.c, 0) && !math.IsNaN(s.c) {
		return s.f + s.c
	}
	return s.f
}

func animMul(a, b m4) m4 {
	var o m4
	for i := 0; i < 4; i++ {
		for j := 0; j < 4; j++ {
			var s animSum
			for k := 0; k < 4; k++ {
				s.add(float64(a[i][k] * b[k][j]))
			}
			o[i][j] = s.result()
		}
	}
	return o
}

func animLocalMatrix(t g2Transform) m4 {
	r := animQuatMat(t.orientation)
	var m3 [3][3]float64
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			var s animSum
			for k := 0; k < 3; k++ {
				s.add(float64(r[i][k] * t.scaleShear[3*k+j]))
			}
			m3[i][j] = s.result()
		}
	}
	return m4{
		{m3[0][0], m3[0][1], m3[0][2], t.position[0]},
		{m3[1][0], m3[1][1], m3[1][2], t.position[1]},
		{m3[2][0], m3[2][1], m3[2][2], t.position[2]},
		{0, 0, 0, 1},
	}
}

// pyMax2 is Python's max(a, b): a unless b is greater.
func pyMax2(a, b float64) float64 {
	if b > a {
		return b
	}
	return a
}

// animSkeletonTest is skeleton_test: (worst, spread, offset0).
func animSkeletonTest(skeleton *omap) (float64, float64, [3]float64) {
	var worlds []m4
	worst := 0.0
	var offset0 [3]float64
	haveOff := false
	spread := 0.0
	bones, _ := g2Get(skeleton, "Bones").([]any)
	for _, bv := range bones {
		bone := bv.(*omap)
		local := animLocalMatrix(g2Get(bone, "Transform").(g2Transform))
		parent := int(g2Int(g2Get(bone, "ParentIndex")))
		if parent >= len(worlds) {
			panic("parent index after child")
		}
		var world m4
		if parent >= 0 {
			world = animMul(worlds[parent], local)
		} else {
			world = local
		}
		worlds = append(worlds, world)
		inv := g2Nums(g2Get(bone, "InverseWorldTransform"))
		var invM m4
		for r := 0; r < 4; r++ {
			for c := 0; c < 4; c++ {
				invM[r][c] = inv.at(4*c + r)
			}
		}
		product := animMul(world, invM)
		ident := func(i, j int) float64 {
			if i == j {
				return 1.0
			}
			return 0.0
		}
		maxOver := func(n int) float64 {
			m := math.Abs(product[0][0] - ident(0, 0))
			for i := 0; i < n; i++ {
				for j := 0; j < n; j++ {
					if v := math.Abs(product[i][j] - ident(i, j)); v > m {
						m = v
					}
				}
			}
			return m
		}
		worst = pyMax2(worst, maxOver(4))
		rot := maxOver(3)
		off := [3]float64{product[0][3], product[1][3], product[2][3]}
		if !haveOff {
			offset0, haveOff = off, true
		}
		d := math.Abs(off[0] - offset0[0])
		for k := 1; k < 3; k++ {
			if v := math.Abs(off[k] - offset0[k]); v > d {
				d = v
			}
		}
		spread = pyMax2(pyMax2(spread, rot), d)
	}
	return worst, spread, offset0
}

func fp(v float64) *float64 { return &v }

// animProcessGr2 is _process_gr2 for one resource; the file is written and the in-memory facts returned.
func animProcessGr2(root, name, resType string, data []byte) (res *animResult) {
	defer func() {
		if r := recover(); r != nil {
			res = &animResult{name: name, typ: resType, err: fmt.Sprint(r)}
		}
	}()
	stats := newOrdCounter()
	pre := g2SplitPrefix(data, resType)
	g := newGr2(data[pre.gr2At:], pre.strings)
	tree := g.rootTree()
	unTotal, unNonzero := g.unexplained()
	docTree := newOmap()
	for i, k := range tree.keys {
		docTree.set(k, animToJSON(tree.vals[i], stats))
	}
	var problems []string
	if unNonzero != 0 {
		problems = append(problems, fmt.Sprintf("%d non-zero GR2 bytes outside the walk", unNonzero))
	}
	var boneErr, boneSpread *float64
	var rootOffset *[3]float64
	skeletons := asList(tree, "Skeletons")
	for _, sv := range skeletons {
		e, spread, off := animSkeletonTest(sv.(*omap))
		if boneErr == nil || e > *boneErr {
			offc := off
			boneErr, boneSpread, rootOffset = fp(e), fp(spread), &offc
		}
	}
	if boneSpread != nil && *boneSpread > 0.02 {
		problems = append(problems, fmt.Sprintf("bind test error %s, not one shared root offset (spread %s)", formatG(*boneErr, 3), formatG(*boneSpread, 3)))
	}
	anims := asList(tree, "Animations")
	docAnims := asList(docTree, "Animations")
	var durations []*float64
	for _, a := range docAnims {
		an := a.(*omap)
		var d *float64
		if v, ok := an.get("Duration"); ok && v != nil {
			d = fp(g2Float(v))
		}
		durations = append(durations, d)
	}
	var trackNames []string
	var lastKnots []float64
	groups := asList(docTree, "TrackGroups")
	for _, a := range docAnims {
		if len(groups) == 0 {
			groups = nil
			for _, t := range asList(a.(*omap), "TrackGroups") {
				if _, ok := t.(*omap); ok {
					groups = append(groups, t)
				}
			}
		}
	}
	for _, tgv := range groups {
		tg := tgv.(*omap)
		for _, trv := range asList(tg, "TransformTracks") {
			tr := trv.(*omap)
			if n, ok := tr.get("Name"); ok {
				if s, ok := n.(string); ok {
					trackNames = append(trackNames, s)
				} else {
					trackNames = append(trackNames, "")
				}
			} else {
				trackNames = append(trackNames, "")
			}
			for _, key := range []string{"OrientationCurve", "PositionCurve", "ScaleShearCurve"} {
				c := g2Get(g2Get(tr, key).(*omap), "CurveData").(*omap)
				kn := g2Get(c, "knots").([]float64)
				if len(kn) > 0 {
					lastKnots = append(lastKnots, kn[len(kn)-1])
				}
			}
		}
	}
	// Animations[].TrackGroups repeat the root TrackGroups through a pointer, Models[].Skeleton repeats Skeletons[]: keep names only.
	if len(asList(docTree, "TrackGroups")) > 0 {
		for _, a := range docAnims {
			an := a.(*omap)
			var names []any
			for _, t := range asList(an, "TrackGroups") {
				if o, ok := t.(*omap); ok {
					nm, _ := o.get("Name")
					names = append(names, nm)
				} else {
					names = append(names, t)
				}
			}
			if names == nil {
				names = []any{}
			}
			an.set("TrackGroups", names)
		}
	}
	for _, m := range asList(docTree, "Models") {
		md := m.(*omap)
		if sk, ok := md.get("Skeleton"); ok {
			if o, ok := sk.(*omap); ok {
				nm, _ := o.get("Name")
				md.set("Skeleton", nm)
			}
		}
	}
	var duration *float64
	if len(durations) > 0 {
		duration = durations[0]
	}
	var knotErr *float64
	if duration != nil && *duration != 0 && len(lastKnots) > 0 {
		m := math.Abs(lastKnots[0] - *duration)
		for _, k := range lastKnots {
			if v := math.Abs(k - *duration); v > m {
				m = v
			}
		}
		knotErr = fp(m)
	}
	if n := stats.n["quat_rest_negative"]; n != 0 {
		problems = append(problems, fmt.Sprintf("%d quaternions with |xyz|>1", n))
	}
	var intervalTest *animIntervalTest
	var intervalOm any
	if len(pre.intervals) > 0 {
		an := anims[0].(*omap)
		durationRaw, step := g2Float(g2Get(an, "Duration")), g2Float(g2Get(an, "TimeStep"))
		var pairs []float64
		for _, row := range pre.intervals {
			for _, p := range row.pairs {
				pairs = append(pairs, p[0], p[1])
			}
		}
		if len(pairs) == 0 {
			panic("max() iterable argument is empty")
		}
		offGrid := 0.0
		for i, v := range pairs {
			q := float64(v*durationRaw) / step
			x := math.Abs(q - math.RoundToEven(q))
			if i == 0 || x > offGrid {
				offGrid = x
			}
		}
		ordered := true
		for _, row := range pre.intervals {
			for _, p := range row.pairs {
				if !(p[0] <= p[1]) {
					ordered = false
				}
			}
		}
		intervalTest = &animIntervalTest{rows: len(pre.intervals), values: len(pairs), offGrid: offGrid, ordered: ordered}
		intervalOm = om("rows", intervalTest.rows, "values", intervalTest.values, "max_off_timestep_grid", offGrid, "ordered", ordered)
		if offGrid > 0.05 || !ordered {
			problems = append(problems, fmt.Sprintf("prefix interval table parsed by structure only (off the time grid by %s steps)", formatG(offGrid, 3)))
		}
	}
	joints := make([]any, len(pre.joints))
	for i, j := range pre.joints {
		joints[i] = j
	}
	ivs := make([]any, len(pre.intervals))
	for i, row := range pre.intervals {
		pairs := make([]any, len(row.pairs))
		for k, p := range row.pairs {
			pairs[k] = []float64{p[0], p[1]}
		}
		ivs[i] = om("id", row.id, "pairs", pairs)
	}
	doc := om("game_path", name, "type", resType,
		"gr2", om("version", g.version, "sections", g.numSections, "tag", g.tag, "type_tag_extra", []uint32{g.extraTags[0], g.extraTags[1], g.extraTags[2], g.extraTags[3]},
			"string_crc", g.stringCRC, "size", g.fileSize),
		"prefix", om("joint_indices", joints, "intervals", ivs, "interval_test", intervalOm),
		"unexplained_bytes", om("total", unTotal, "nonzero", unNonzero), "tree", docTree)
	rel := "anim/" + treeRel(strings.TrimSuffix(name, ".res")) + ".json"
	if err := animWrite(root, rel, pyDump(doc, false)); err != nil {
		panic(err)
	}
	r := &animResult{name: name, typ: resType, output: rel, problems: problems, stats: stats, boneErr: boneErr, boneSpread: boneSpread, rootOffset: rootOffset,
		intervalTest: intervalTest, duration: duration, knotErr: knotErr, trackNames: trackNames, joints: pre.joints, intervals: pre.intervals,
		unexplained: [2]int{unTotal, unNonzero}}
	for _, sv := range skeletons {
		r.numBones += len(asList(sv.(*omap), "Bones"))
	}
	if len(skeletons) > 0 {
		for _, bv := range asList(skeletons[0].(*omap), "Bones") {
			r.bones = append(r.bones, g2Get(bv.(*omap), "Name").(string))
		}
	}
	if resType == "GrannyModel" {
		r.bindTransforms = map[string]g2Transform{}
		for _, sv := range asList(tree, "Skeletons") {
			for _, bv := range asList(sv.(*omap), "Bones") {
				b := bv.(*omap)
				r.bindTransforms[g2Get(b, "Name").(string)] = g2Get(b, "Transform").(g2Transform)
			}
		}
	} else if resType == "GrannyAnimation" {
		for _, tgv := range asList(docTree, "TrackGroups") {
			for _, trv := range asList(tgv.(*omap), "TransformTracks") {
				tr := trv.(*omap)
				nm, _ := g2Get(tr, "Name").(string)
				oc := g2Get(g2Get(tr, "OrientationCurve").(*omap), "CurveData").(*omap)
				pc := g2Get(g2Get(tr, "PositionCurve").(*omap), "CurveData").(*omap)
				bt := animBindTrack{name: nm, oriDim: int64(g2Get(oc, "dimension").(int)), posDim: int64(g2Get(pc, "dimension").(int)),
					oriFmt: g2Get(oc, "format").(string), posFmt: g2Get(pc, "format").(string)}
				oct := g2Get(oc, "controls").([]float64)
				if len(oct) > 4 {
					oct = oct[:4]
				}
				pct := g2Get(pc, "controls").([]float64)
				if len(pct) > 3 {
					pct = pct[:3]
				}
				bt.ori, bt.pos = oct, pct
				r.bindTracks = append(r.bindTracks, bt)
			}
		}
	}
	return r
}

// asList is tree.get(key) or [] as a list of values.
func asList(o *omap, key string) []any {
	v, ok := o.get(key)
	if !ok || v == nil {
		return nil
	}
	if l, ok := v.([]any); ok {
		return l
	}
	if n, ok := v.(g2Numeric); ok && n.length() == 0 {
		return nil
	}
	panic(fmt.Sprintf("%s is not a list: %T", key, v))
}

func animWrite(root, rel string, data []byte) error {
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

// animDbxOf is dbx_of: the link row of a resource's DBX partition, or nil.
func animDbxOf(root, name string) *omap {
	path := filepath.Join(root, "dbx", filepath.FromSlash(treeRel(strings.TrimSuffix(name, ".res"))+".dbx.json"))
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		panic(err)
	}
	var doc jdoc
	if err := json.Unmarshal(b, &doc); err != nil {
		panic(err)
	}
	inst := doc.Tree[0].Children[0]
	fields := map[string]*jnode{}
	for _, c := range inst.Children {
		if nm, ok := c.Attrs["name"]; ok {
			fields[nm] = c
		}
	}
	var assetType any
	if t, ok := inst.Attrs["type"]; ok {
		assetType = t
	}
	row := om("asset_type", assetType)
	for _, key := range []string{"Skeleton", "ExportBonesSelection", "ExportQuality", "SourceFile", "RootNode"} {
		node := fields[key]
		if node == nil {
			continue
		}
		var value string
		ref, hasRef := node.Attrs["ref"]
		if hasRef {
			value = ref
		} else if node.Text != nil {
			value = *node.Text
		}
		if value != "" && value != "null" {
			if hasRef {
				if i := strings.LastIndex(value, "/"); i >= 0 {
					value = value[:i]
				} else {
					value = ""
				}
			}
			row.set(key, value)
		}
	}
	return row
}

func linkSkeleton(link *omap) string {
	if link == nil {
		return ""
	}
	if v, ok := link.get("Skeleton"); ok {
		return v.(string)
	}
	return ""
}

func animLinkValue(link *omap) any {
	if link == nil {
		return nil
	}
	return link
}

// ---- Aim and tree sidecars

// The aim sidecar's "unresolved" text is kept for byte parity with the Python export; the float area is decoded by a3DecodeAim (anim3p_small.go).

func animAimSidecar(name string, d []byte) *omap {
	u := func(i int) uint32 { return binary.LittleEndian.Uint32(d[4*i:]) }
	version, ptr1, size, ptr2, n1, n2 := u(0), u(1), u(2), u(3), u(4), u(5)
	tracks := make([]any, 0, n1)
	for i := 0; i < int(n1); i++ {
		tracks = append(tracks, om("id", int(d[24+2*i]), "code", int(d[25+2*i])))
	}
	tests := om("first_u32_is_1", version == 1, "size_is_len_minus_12", int(size) == len(d)-12, "ptr2_is_ptr1_plus_16", ptr2 == ptr1+16)
	return om("game_path", name, "type", "AimAnimation", "size", len(d),
		"header", om("first", version, "ptr1", ptr1, "data_size", size, "ptr2", ptr2, "track_count", n1, "count2", n2),
		"tracks", tracks, "float_area_offset", 24+2*int(n1), "tests", tests,
		"unresolved", "float area layout not established; raw bytes in raw/")
}

func animTreeSidecar(name string, d []byte) *omap {
	u := func(i int) uint32 { return binary.LittleEndian.Uint32(d[4*i:]) }
	version, base, s1, s2, s3 := u(0), u(1), u(2), u(3), u(4)
	total := int64(s1) + int64(s2) + int64(s3)
	pointers := 0
	for i := 5; i < len(d)/4; i++ {
		w := u(i)
		if base <= w && int64(w) < int64(base)+total+0x10000 {
			pointers++
		}
	}
	var firstTable any
	if len(d) >= 28 {
		firstTable = u(6)
	}
	tests := om("first_u32_is_6", version == 6, "parts_fill_payload", 20+int64(s1)+int64(s2)+int64(s3) == int64(len(d)))
	return om("game_path", name, "type", "AnimTreeInfo", "size", len(d), "header", om("first", version, "base", base, "part_sizes", []uint32{s1, s2, s3}),
		"tests", tests, "pointer_like_words", pointers, "first_table_count", firstTable,
		"unresolved", "memory image; object layouts not established. Pointer-like values are base + offset. The DBX partition of the same name holds the readable tree.")
}

// ---- skeleton links

// animSkeletonUsers: skeleton partition -> partitions whose DBX references it, found by the "ref":"<partition>/<guid>"
// pattern in the DBX JSON text; a partition whose name ends in _mesh is listed as a mesh.
func animSkeletonUsers(root string, names []string) *omap {
	want := map[string]string{}
	for _, n := range names {
		want[strings.ToLower(strings.TrimSuffix(n, ".res"))] = n
	}
	type row struct{ meshes, others []string }
	out := map[string]*row{}
	for _, n := range names {
		out[n] = &row{}
	}
	dbxRoot := filepath.Join(root, "dbx")
	var paths []string
	filepath.WalkDir(dbxRoot, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".dbx.json") {
			paths = append(paths, p)
		}
		return nil
	})
	var mu sync.Mutex
	var wg sync.WaitGroup
	jobs := make(chan string)
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				b, err := os.ReadFile(p)
				if err != nil {
					panic(err)
				}
				hits := map[string]bool{}
				text := string(b)
				const pat = `"ref":"`
				for at := 0; ; {
					i := strings.Index(text[at:], pat)
					if i < 0 {
						break
					}
					start := at + i + len(pat)
					at = start
					end := strings.IndexByte(text[start:], '"')
					if end < 0 {
						break
					}
					val := text[start : start+end]
					k := strings.LastIndexByte(val, '/')
					if k <= 0 || !animGuidLike(val[k+1:]) {
						continue
					}
					ok := true
					for _, seg := range strings.Split(val[:k], "/") {
						if seg == "" {
							ok = false
							break
						}
					}
					if ok {
						hits[strings.ToLower(val[:k])] = true
					}
				}
				var matched []string
				for h := range hits {
					if _, ok := want[h]; ok {
						matched = append(matched, h)
					}
				}
				if len(matched) == 0 {
					continue
				}
				rel, _ := filepath.Rel(dbxRoot, p)
				me := strings.TrimSuffix(filepath.ToSlash(rel), ".dbx.json")
				mu.Lock()
				for _, h := range matched {
					if strings.ToLower(me) == h {
						continue
					}
					r := out[want[h]]
					if strings.HasSuffix(strings.ToLower(me), "_mesh") {
						r.meshes = append(r.meshes, me)
					} else {
						r.others = append(r.others, me)
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, p := range paths {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	res := newOmap()
	for _, n := range names {
		r := out[n]
		sort.Strings(r.meshes)
		sort.Strings(r.others)
		if r.meshes == nil {
			r.meshes = []string{}
		}
		if r.others == nil {
			r.others = []string{}
		}
		res.set(n, om("meshes", r.meshes, "others", r.others))
	}
	return res
}

func animGuidLike(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F' || c == '-') {
			return false
		}
	}
	return true
}

// ---- math.dist for three coordinates, as CPython computes it (vector_norm with exact squares)

func animDist(p, q []float64) float64 {
	var diffs [3]float64
	max := 0.0
	for i := 0; i < 3; i++ {
		x := math.Abs(p[i] - q[i])
		diffs[i] = x
		if x > max {
			max = x
		}
	}
	return animVectorNorm(diffs[:], max)
}

func animVectorNorm(vec []float64, max float64) float64 {
	if math.IsInf(max, 0) {
		return max
	}
	if max == 0.0 || len(vec) <= 1 {
		return max
	}
	_, maxE := math.Frexp(max)
	if maxE < -1023 {
		const dblMin = 2.2250738585072014e-308
		nv := make([]float64, len(vec))
		for i, v := range vec {
			nv[i] = v / dblMin
		}
		return dblMin * animVectorNorm(nv, max/dblMin)
	}
	scale := math.Ldexp(1.0, -maxE)
	csum, frac1, frac2 := 1.0, 0.0, 0.0
	for _, x := range vec {
		x *= scale
		prHi := x * x
		prLo := math.FMA(x, x, -prHi)
		smHi := csum + prHi
		smLo := (csum - smHi) + prHi
		csum = smHi
		frac1 += prLo
		frac2 += smLo
	}
	h := math.Sqrt(csum - 1.0 + (frac1 + frac2))
	prHi := -h * h
	prLo := math.FMA(-h, h, -prHi)
	smHi := csum + prHi
	smLo := (csum - smHi) + prHi
	csum = smHi
	frac1 += prLo
	frac2 += smLo
	x := csum - 1.0 + (frac1 + frac2)
	h += x / (2.0 * h)
	return h / scale
}

// ---- main

type animIndexRow struct {
	name, typ, output   string
	numBones, numTracks int
	duration            *float64
	dbx                 *omap
	boneErr             *float64
	problems            []string
	full                bool // GR2 row (all fields) or sidecar row (game_path, type, output, dbx)
}

type namedErr struct {
	e    float64
	name string
}

func sortNamedErr(v []namedErr) {
	sort.SliceStable(v, func(i, j int) bool {
		if v[i].e != v[j].e {
			return v[i].e < v[j].e
		}
		return v[i].name < v[j].name
	})
}

func (r animIndexRow) omap() *omap {
	if !r.full {
		return om("game_path", r.name, "type", r.typ, "output", r.output, "dbx", animLinkValue(r.dbx))
	}
	var dur, be any
	if r.duration != nil {
		dur = *r.duration
	}
	if r.boneErr != nil {
		be = *r.boneErr
	}
	pr := r.problems
	if pr == nil {
		pr = []string{}
	}
	return om("game_path", r.name, "type", r.typ, "output", r.output, "num_bones", r.numBones, "num_tracks", r.numTracks, "duration", dur,
		"dbx", animLinkValue(r.dbx), "bone_err", be, "problems", pr)
}

func runAnim(game, mapName, out string) error {
	start := time.Now()
	nc, err := newCtx(game, mapName, out)
	if err != nil {
		return err
	}
	st, root := nc.st, nc.root
	if err := os.RemoveAll(filepath.Join(root, "anim")); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(root, "anim"), 0o755); err != nil {
		return err
	}
	type job struct{ name, typ string }
	var jobs []job
	for _, t := range animGr2Types {
		es := st.ofType(t)
		sort.Slice(es, func(i, j int) bool { return es[i].Name < es[j].Name })
		for _, e := range es {
			jobs = append(jobs, job{e.Name, t})
		}
	}
	fmt.Println("gr2 jobs", len(jobs))
	results := make([]*animResult, len(jobs))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				j := jobs[i]
				data, err := st.read(j.name)
				if err != nil {
					results[i] = &animResult{name: j.name, typ: j.typ, err: err.Error()}
					continue
				}
				results[i] = animProcessGr2(root, j.name, j.typ, data)
			}
		}()
	}
	for i := range jobs {
		next <- i
	}
	close(next)
	wg.Wait()

	// dbx links (read ahead in parallel)
	var linkNames []string
	for _, r := range results {
		linkNames = append(linkNames, r.name)
	}
	aimEntries := st.ofType("AimAnimation")
	sort.Slice(aimEntries, func(i, j int) bool { return aimEntries[i].Name < aimEntries[j].Name })
	treeEntries := st.ofType("AnimTreeInfo")
	sort.Slice(treeEntries, func(i, j int) bool { return treeEntries[i].Name < treeEntries[j].Name })
	for _, e := range aimEntries {
		linkNames = append(linkNames, e.Name)
	}
	for _, e := range treeEntries {
		linkNames = append(linkNames, e.Name)
	}
	links := map[string]*omap{}
	{
		var mu sync.Mutex
		var wg2 sync.WaitGroup
		ch := make(chan string)
		for w := 0; w < runtime.NumCPU(); w++ {
			wg2.Add(1)
			go func() {
				defer wg2.Done()
				for n := range ch {
					l := animDbxOf(root, n)
					mu.Lock()
					links[n] = l
					mu.Unlock()
				}
			}()
		}
		for _, n := range linkNames {
			ch <- n
		}
		close(ch)
		wg2.Wait()
	}

	summary := newCounterMap()
	var index []animIndexRow
	skeletonBones := map[string][]string{}
	for _, r := range results {
		if r.err == "" && len(r.bones) > 0 {
			skeletonBones[strings.ToLower(strings.TrimSuffix(r.name, ".res"))] = r.bones
		}
	}
	fmtC, quatC := newOrdCounter(), newOrdCounter()
	var boneErrs, knotErrs []namedErr
	jointOK, jointTotal, jointFiles, jointFail := 0, 0, 0, 0
	var rootOffsetRows []any
	intervalFiles, intervalPassed, intervalIDs, intervalIDsInTracks := 0, 0, 0, 0
	intervalWorst := 0.0
	aimIDsOK, aimIDsTotal := 0, 0
	unexplainedNonzero := 0
	var unexplainedFiles []namedErr
	for _, r := range results {
		if r.err != "" {
			fmt.Fprintf(os.Stderr, "failed: %s: %s\n", r.name, r.err)
			summary.add("failed")
			continue
		}
		link := links[r.name]
		for _, k := range r.stats.keys {
			v := r.stats.n[k]
			if strings.HasPrefix(k, "fmt_") {
				fmtC.addN(k[4:], v)
			} else if strings.HasPrefix(k, "quat") {
				quatC.addN(k, v)
			}
		}
		if r.boneErr != nil {
			boneErrs = append(boneErrs, namedErr{*r.boneErr, r.name})
			if *r.boneErr > 0.02 && *r.boneSpread <= 0.02 {
				rootOffsetRows = append(rootOffsetRows, om("game_path", r.name, "error", *r.boneErr, "spread", *r.boneSpread,
					"offset", []float64{r.rootOffset[0], r.rootOffset[1], r.rootOffset[2]}))
			}
		}
		if r.intervalTest != nil {
			intervalFiles++
			intervalWorst = pyMax2(intervalWorst, r.intervalTest.offGrid)
			if r.intervalTest.offGrid <= 0.05 && r.intervalTest.ordered {
				intervalPassed++
			}
			bones := skeletonBones[strings.ToLower(linkSkeleton(link))]
			if len(bones) > 0 {
				for _, row := range r.intervals {
					intervalIDs++
					if row.id < len(bones) && animContains(r.trackNames, bones[row.id]) {
						intervalIDsInTracks++
					}
				}
			}
		}
		if r.knotErr != nil {
			knotErrs = append(knotErrs, namedErr{*r.knotErr, r.name})
		}
		if r.unexplained[1] != 0 {
			unexplainedNonzero += r.unexplained[1]
			unexplainedFiles = append(unexplainedFiles, namedErr{float64(r.unexplained[1]), r.name})
		}
		if r.typ == "DeltaAnimation" && linkSkeleton(link) != "" {
			bones := skeletonBones[strings.ToLower(linkSkeleton(link))]
			if len(bones) > 0 && len(r.joints) > 0 {
				jointFiles++
				hits := 0
				for _, j := range r.joints {
					if j < len(bones) && animContains(r.trackNames, bones[j]) {
						hits++
					}
				}
				jointOK += hits
				jointTotal += len(r.joints)
				if hits != len(r.joints) {
					jointFail++
				}
			}
		}
		index = append(index, animIndexRow{name: r.name, typ: r.typ, output: r.output, numBones: r.numBones, numTracks: len(r.trackNames),
			duration: r.duration, dbx: link, boneErr: r.boneErr, problems: r.problems, full: true})
		if len(r.problems) > 0 {
			summary.add("raw")
		} else {
			summary.add("decoded")
		}
	}
	aimTests := newOrdCounter()
	for _, e := range aimEntries {
		func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "failed: %s: %v\n", e.Name, r)
				}
			}()
			data, err := st.read(e.Name)
			if err != nil {
				panic(err)
			}
			doc := animAimSidecar(e.Name, data)
			link := links[e.Name]
			doc.set("dbx", animLinkValue(link))
			bones := []string(nil)
			if link != nil && linkSkeleton(link) != "" {
				bones = skeletonBones[strings.ToLower(linkSkeleton(link))]
			}
			tracks := mustGetList(doc, "tracks")
			if len(bones) > 0 {
				aimIDsTotal += len(tracks)
				for _, t := range tracks {
					to := t.(*omap)
					id := to.vals[0].(int)
					if id < len(bones) {
						aimIDsOK++
					}
				}
				for _, t := range tracks {
					to := t.(*omap)
					id := to.vals[0].(int)
					if id < len(bones) {
						to.set("bone", bones[id])
					} else {
						to.set("bone", nil)
					}
				}
			}
			tests := mustGet(doc, "tests").(*omap)
			for i, k := range tests.keys {
				aimTests.addN(k, b2i(tests.vals[i].(bool)))
			}
			aimTests.addN("n", 1)
			rel := "anim/" + treeRel(strings.TrimSuffix(e.Name, ".res")) + ".json"
			if err := animWrite(root, rel, pyDump(doc, false)); err != nil {
				panic(err)
			}
			index = append(index, animIndexRow{name: e.Name, typ: "AimAnimation", output: rel, dbx: link})
		}()
	}
	treeTests := newOrdCounter()
	for _, e := range treeEntries {
		func() {
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "failed: %s: %v\n", e.Name, r)
				}
			}()
			data, err := st.read(e.Name)
			if err != nil {
				panic(err)
			}
			doc := animTreeSidecar(e.Name, data)
			link := links[e.Name]
			doc.set("dbx", animLinkValue(link))
			tests := mustGet(doc, "tests").(*omap)
			for i, k := range tests.keys {
				treeTests.addN(k, b2i(tests.vals[i].(bool)))
			}
			treeTests.addN("n", 1)
			rel := "anim/" + treeRel(strings.TrimSuffix(e.Name, ".res")) + ".json"
			if err := animWrite(root, rel, pyDump(doc, false)); err != nil {
				panic(err)
			}
			index = append(index, animIndexRow{name: e.Name, typ: "AnimTreeInfo", output: rel, dbx: link})
		}()
	}
	sortNamedErr(boneErrs)
	sortNamedErr(knotErrs)
	// skeleton transforms by skeleton, for the first-key comparison
	skeletons := map[string]map[string]g2Transform{}
	for _, r := range results {
		if r.err == "" && r.typ == "GrannyModel" {
			skeletons[strings.ToLower(strings.TrimSuffix(r.name, ".res"))] = r.bindTransforms
		}
	}
	trackByName := map[string]*animResult{}
	for _, r := range results {
		trackByName[r.name] = r
	}
	bindCmp := animBindCompare(index, skeletons, trackByName)

	var bindMedian, bindMax any
	if len(boneErrs) > 0 {
		bindMedian = boneErrs[len(boneErrs)/2].e
		bindMax = []any{boneErrs[len(boneErrs)-1].e, boneErrs[len(boneErrs)-1].name}
	}
	var knotMedian, knotP95, knotMax any
	if len(knotErrs) > 0 {
		knotMedian = knotErrs[len(knotErrs)/2].e
		knotP95 = knotErrs[int(float64(len(knotErrs))*0.95)].e
		knotMax = []any{knotErrs[len(knotErrs)-1].e, knotErrs[len(knotErrs)-1].name}
	}
	sortNamedErr(unexplainedFiles)
	worst := []any{}
	for i := len(unexplainedFiles) - 3; i < len(unexplainedFiles); i++ {
		if i >= 0 {
			worst = append(worst, []any{int(unexplainedFiles[i].e), unexplainedFiles[i].name})
		}
	}
	if rootOffsetRows == nil {
		rootOffsetRows = []any{}
	}
	var modelNames []string
	for _, r := range results {
		if r.typ == "GrannyModel" {
			modelNames = append(modelNames, r.name)
		}
	}
	skLinks := animSkeletonUsers(root, modelNames)
	withMesh, withAny := 0, 0
	for _, v := range skLinks.vals {
		o := v.(*omap)
		m, _ := o.get("meshes")
		ot, _ := o.get("others")
		if len(m.([]string)) > 0 {
			withMesh++
		}
		if len(m.([]string)) > 0 || len(ot.([]string)) > 0 {
			withAny++
		}
	}
	tests := om("gr2_status", summary.omap(), "curve_formats", fmtC.omap(), "quaternions", quatC.omap(),
		"first_key_vs_bind_abs_dot", bindCmp,
		"bind_err", om("n", len(boneErrs), "median", bindMedian, "max", bindMax),
		"last_knot_vs_duration", om("n", len(knotErrs), "median", knotMedian, "p95", knotP95, "max", knotMax),
		"bind_shared_root_offset", rootOffsetRows,
		"prefix_intervals", om("files", intervalFiles, "passed_grid_and_order", intervalPassed, "worst_off_grid_steps", intervalWorst, "ids", intervalIDs, "ids_are_tracks_of_file", intervalIDsInTracks),
		"delta_joints_in_tracks", om("files", jointFiles, "joints", jointTotal, "ok", jointOK, "files_failed", jointFail),
		"aim_track_ids_in_skeleton", om("total", aimIDsTotal, "ok", aimIDsOK),
		"aim_header", aimTests.omap(), "anim_tree_header", treeTests.omap(),
		"unexplained_nonzero", om("bytes", unexplainedNonzero, "files", len(unexplainedFiles), "worst", worst),
		"skeletons_referenced_by_dbx", om("skeletons", len(skLinks.keys), "with_mesh_partition", withMesh, "with_any", withAny))
	if err := animWrite(root, "anim/skeleton_links.json", pyDump(skLinks, true)); err != nil {
		return err
	}
	entries := make([]any, len(index))
	for i, r := range index {
		entries[i] = r.omap()
	}
	if err := animWrite(root, "anim/index.json", pyDump(om("tests", tests, "entries", entries), true)); err != nil {
		return err
	}
	fmt.Printf("anim: %d GR2 resources (%v), %d aim, %d tree, %d index rows, %s\n", len(results), summary.omap().keys, len(aimEntries), len(treeEntries), len(index), time.Since(start).Round(time.Millisecond))
	return nil
}

func mustGet(o *omap, k string) any { return g2Get(o, k) }

func mustGetList(o *omap, k string) []any { return g2Get(o, k).([]any) }

func animContains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// animBindCompare is bind_compare: first key of each track against the bind transform of the same bone, by curve format.
func animBindCompare(index []animIndexRow, skeletons map[string]map[string]g2Transform, results map[string]*animResult) *omap {
	type series struct {
		keys []string
		v    map[string][]float64
	}
	orient, pos := &series{v: map[string][]float64{}}, &series{v: map[string][]float64{}}
	add := func(s *series, k string, x float64) {
		if _, ok := s.v[k]; !ok {
			s.keys = append(s.keys, k)
		}
		s.v[k] = append(s.v[k], x)
	}
	for _, row := range index {
		if !row.full || row.typ != "GrannyAnimation" || row.dbx == nil {
			continue
		}
		bones := skeletons[strings.ToLower(linkSkeleton(row.dbx))]
		if len(bones) == 0 {
			continue
		}
		r := results[row.name]
		for _, tr := range r.bindTracks {
			bind, ok := bones[tr.name]
			if !ok {
				continue
			}
			if tr.oriDim == 4 && len(tr.ori) >= 4 {
				var s animSum
				for i := 0; i < 4; i++ {
					s.add(float64(bind.orientation[i] * tr.ori[i]))
				}
				add(orient, tr.oriFmt, math.Abs(s.result()))
			}
			if tr.posDim == 3 && len(tr.pos) >= 3 {
				add(pos, tr.posFmt, animDist(bind.position[:], tr.pos))
			}
		}
	}
	oo, po := newOmap(), newOmap()
	for _, k := range orient.keys {
		v := orient.v[k]
		sort.Float64s(v)
		oo.set(k, om("n", len(v), "p10", v[len(v)/10], "median", v[len(v)/2]))
	}
	for _, k := range pos.keys {
		v := pos.v[k]
		sort.Float64s(v)
		po.set(k, om("n", len(v), "median", v[len(v)/2], "p90", v[int(float64(len(v))*0.9)]))
	}
	return om("orientation_abs_dot", oo, "position_distance", po)
}

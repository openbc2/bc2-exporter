package main

// build_world.py, part 2: destruction.json + destruction.bin (the composite blueprints' parts, broken edges, collapse meshes and clips).

import (
	"bytes"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ---- dbx trees (ordered)

type dbxTreeDoc struct {
	raw    []byte
	guids  []string
	by     map[string]*omap
	types  map[string]bool
	typeOf map[string]string
}

func (ob *objBuild) dbxPaths() map[string]string {
	if ob.dbxFiles != nil {
		return ob.dbxFiles
	}
	root := filepath.Join(ob.export, "dbx")
	ob.dbxFiles = map[string]string{}
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".dbx.json") {
			rel, _ := filepath.Rel(root, p)
			ob.dbxFiles[strings.ToLower(filepath.ToSlash(rel))] = p
		}
		return nil
	})
	return ob.dbxFiles
}

func (ob *objBuild) dbx(path string) *dbxTreeDoc {
	if d, ok := ob.dbxCache[path]; ok {
		return d
	}
	b, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	doc, err := ojParse(b)
	if err != nil {
		panic(fmt.Errorf("%s: %w", path, err))
	}
	d := &dbxTreeDoc{raw: b, by: map[string]*omap{}, types: map[string]bool{}}
	var walk func(n any)
	walk = func(n any) {
		m := ojMap(n)
		if m == nil {
			return
		}
		if ojStr(ojGet(m, "tag")) == "instance" {
			a := ojGet(m, "attrs")
			g := strings.ToLower(ojStr(ojGet(a, "guid")))
			if _, ok := d.by[g]; !ok {
				d.guids = append(d.guids, g)
			}
			d.by[g] = m
			t := ojStr(ojGet(a, "type"))
			d.types[t[strings.LastIndex(t, ".")+1:]] = true
		}
		for _, c := range ojList(ojGet(m, "children")) {
			walk(c)
		}
	}
	tree := ojGet(doc, "tree")
	if l, ok := tree.([]any); ok {
		for _, r := range l {
			walk(r)
		}
	} else {
		walk(tree)
	}
	if ob.dbxCache == nil {
		ob.dbxCache = map[string]*dbxTreeDoc{}
	}
	ob.dbxCache[path] = d
	return d
}

func dbxF(node any, name string) *omap {
	for _, c := range ojList(ojGet(node, "children")) {
		if ojStr(ojGet(ojGet(c, "attrs"), "name")) == name {
			return ojMap(c)
		}
	}
	return nil
}

func hasSuffixType(n *omap, suffix string) bool {
	return strings.HasSuffix(ojStr(ojGet(ojGet(n, "attrs"), "type")), suffix)
}

// dbxRef is dbx_reference: (path or "", path ok, guid, guid ok).
func dbxRef(f *omap) (string, bool, string, bool) {
	value := "null"
	if f != nil {
		switch {
		case ojTruthy(ojGet(f, "text")):
			value = strings.ToLower(ojStr(ojGet(f, "text")))
		case ojTruthy(ojGet(ojGet(f, "attrs"), "ref")):
			value = strings.ToLower(ojStr(ojGet(ojGet(f, "attrs"), "ref")))
		}
	}
	if value == "null" {
		return "", false, "", false
	}
	i := strings.LastIndex(value, "/")
	path, guid := "", value
	if i >= 0 {
		path, guid = value[:i], value[i+1:]
	}
	return path, path != "", guid, true
}

type partState struct {
	health float64
	mesh   string
}

// readPartTable is read_part_table.
func (ob *objBuild) readPartTable(path string) [][]partState {
	if path == "" {
		return nil
	}
	d := ob.dbx(path)
	var table [][]partState
	for _, g := range d.guids {
		node := d.by[g]
		if !hasSuffixType(node, "PartComponentData") {
			continue
		}
		var states []partState
		for _, item := range ojList(ojGet(dbxF(node, "HealthStates"), "children")) {
			ref := ojStr(ojGet(ojGet(item, "attrs"), "ref"))
			ref = strings.ToLower(ref[strings.LastIndex(ref, "/")+1:])
			state := d.by[ref]
			var st partState
			if state != nil {
				if h := dbxF(state, "Health"); h != nil {
					st.health = 0.0
					if l := ojList(ojGet(h, "float32")); ojHas(h, "float32") && len(l) > 0 {
						st.health = pyF(l[0])
					}
				}
				if m := dbxF(state, "MeshName"); m != nil {
					st.mesh = ojStr(ojGet(m, "text"))
				}
			}
			states = append(states, st)
		}
		table = append(table, states)
	}
	return table
}

// ---- the collapse clip

type collapseClip struct {
	bones    []any
	duration float64
	step     float64
	tracks   map[string]any
}

func newCollapseClip(skeletonPath, clipPath string) *collapseClip {
	sb, err := os.ReadFile(skeletonPath)
	if err != nil {
		panic(err)
	}
	sd, err := ojParse(sb)
	if err != nil {
		panic(err)
	}
	cb, err := os.ReadFile(clipPath)
	if err != nil {
		panic(err)
	}
	cd, err := ojParse(cb)
	if err != nil {
		panic(err)
	}
	c := &collapseClip{tracks: map[string]any{}}
	c.bones = ojList(ojGet(ojList(ojGet(ojGet(sd, "tree"), "Skeletons"))[0], "Bones"))
	tree := ojGet(cd, "tree")
	anim := ojList(ojGet(tree, "Animations"))[0]
	c.duration, c.step = pyF(ojGet(anim, "Duration")), pyF(ojGet(anim, "TimeStep"))
	for _, tr := range ojList(ojGet(ojList(ojGet(tree, "TrackGroups"))[0], "TransformTracks")) {
		c.tracks[ojStr(ojGet(tr, "Name"))] = tr
		if ojStr(ojGet(ojGet(ojGet(tr, "ScaleShearCurve"), "CurveData"), "format")) != "DaIdentity" {
			panic(fmt.Sprintf("%s: %s scales", clipPath, ojStr(ojGet(tr, "Name"))))
		}
	}
	return c
}

func objSlice(v []float64, a, b int) []float64 {
	a, b = min(max(a, 0), len(v)), min(max(b, 0), len(v))
	if a > b {
		return nil
	}
	return v[a:b]
}

func sampleCurve(curve any, t float64, fallback []float64) []float64 {
	data := ojGet(curve, "CurveData")
	size := ojInt(ojGet(data, "dimension"))
	knots, controls := ojFloats(ojGet(data, "knots")), ojFloats(ojGet(data, "controls"))
	if ojStr(ojGet(data, "format")) == "DaIdentity" || len(controls) == 0 {
		return fallback
	}
	if len(knots) == 0 {
		return objSlice(controls, 0, size)
	}
	count := len(knots)
	degree := ojInt(ojGet(data, "degree"))
	span := count - 1
	for k := 0; k < count; k++ {
		if t <= knots[k] {
			span = k
			break
		}
	}
	if count == 1 || degree == 0 {
		return objSlice(controls, span*size, (span+1)*size)
	}
	knot := func(i int) float64 { return knots[max(0, min(i-1, count-1))] }
	control := func(i int) []float64 {
		i = max(0, min(i, count-1))
		return objSlice(controls, i*size, (i+1)*size)
	}
	points := make([][]float64, degree+1)
	for j := range points {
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
			next := make([]float64, 0, len(points[j]))
			for i := range points[j-1] {
				if i >= len(points[j]) {
					break
				}
				a, b := points[j-1][i], points[j][i]
				next = append(next, a+float64((b-a)*alpha))
			}
			points[j] = next
		}
	}
	return points[degree]
}

func objMultiply(a, b []float64) [16]float64 {
	var r [16]float64
	for col := 0; col < 4; col++ {
		for row := 0; row < 4; row++ {
			r[col*4+row] = pySum(float64(a[row]*b[4*col]), float64(a[row+4]*b[1+4*col]), float64(a[row+8]*b[2+4*col]), float64(a[row+12]*b[3+4*col]))
		}
	}
	return r
}

func objRigid(position, o []float64) [16]float64 {
	x, y, z, w := o[0], o[1], o[2], o[3]
	l := math.Sqrt(float64(float64(float64(x*x)+float64(y*y))+float64(z*z)) + float64(w*w))
	if l == 0 {
		l = 1.0
	}
	x, y, z, w = x/l, y/l, z/l, w/l
	return [16]float64{
		1 - float64(2*(float64(y*y)+float64(z*z))), float64(2 * (float64(x*y) + float64(z*w))), float64(2 * (float64(x*z) - float64(y*w))), 0.0,
		float64(2 * (float64(x*y) - float64(z*w))), 1 - float64(2*(float64(x*x)+float64(z*z))), float64(2 * (float64(y*z) + float64(x*w))), 0.0,
		float64(2 * (float64(x*z) + float64(y*w))), float64(2 * (float64(y*z) - float64(x*w))), 1 - float64(2*(float64(x*x)+float64(y*y))), 0.0,
		position[0], position[1], position[2], 1.0}
}

func objMatrixQuaternion(m [16]float64) [4]float64 {
	var q [4]float64
	trace := m[0] + m[5] + m[10]
	switch {
	case trace > 0:
		s := math.Sqrt(trace+1.0) * 2
		q = [4]float64{(m[6] - m[9]) / s, (m[8] - m[2]) / s, (m[1] - m[4]) / s, s / 4}
	case m[0] > m[5] && m[0] > m[10]:
		s := math.Sqrt(1.0+m[0]-m[5]-m[10]) * 2
		q = [4]float64{s / 4, (m[4] + m[1]) / s, (m[8] + m[2]) / s, (m[6] - m[9]) / s}
	case m[5] > m[10]:
		s := math.Sqrt(1.0+m[5]-m[0]-m[10]) * 2
		q = [4]float64{(m[4] + m[1]) / s, s / 4, (m[9] + m[6]) / s, (m[8] - m[2]) / s}
	default:
		s := math.Sqrt(1.0+m[10]-m[0]-m[5]) * 2
		q = [4]float64{(m[8] + m[2]) / s, (m[9] + m[6]) / s, s / 4, (m[1] - m[4]) / s}
	}
	l := math.Sqrt(pySum(float64(q[0]*q[0]), float64(q[1]*q[1]), float64(q[2]*q[2]), float64(q[3]*q[3])))
	if l == 0 {
		l = 1.0
	}
	for i := range q {
		q[i] /= l
	}
	return q
}

func (c *collapseClip) skin(t float64) [][16]float64 {
	var world, result [][16]float64
	for _, bv := range c.bones {
		rest := ojGet(bv, "Transform")
		track := c.tracks[ojStr(ojGet(bv, "Name"))]
		position, orientation := ojFloats(ojGet(rest, "position")), ojFloats(ojGet(rest, "orientation"))
		if track != nil {
			position = sampleCurve(ojGet(track, "PositionCurve"), t, position)
			orientation = sampleCurve(ojGet(track, "OrientationCurve"), t, orientation)
		}
		local := objRigid(position, orientation)
		parent := ojInt(ojGet(bv, "ParentIndex"))
		if parent < 0 {
			world = append(world, local)
		} else {
			world = append(world, objMultiply(world[parent][:], local[:]))
		}
		result = append(result, objMultiply(world[len(world)-1][:], ojFloats(ojGet(bv, "InverseWorldTransform"))))
	}
	return result
}

func (c *collapseClip) frames() int {
	return max(2, int(math.RoundToEven(c.duration/c.step))+1)
}

func objSkeletonBones(p *primitive) []int {
	palette := ojList(ojGet(p.extras, "bone_palette"))
	n := len(p.bones) / 4
	out := make([]int, n)
	for v := 0; v < n; v++ {
		if p.weights[v*4] != 255 {
			panic(fmt.Sprintf("%s: a vertex with several influences", p.subset()))
		}
		out[v] = ojInt(palette[int(p.bones[v*4])])
	}
	return out
}

func objPosed(p *primitive, skins [][16]float64) *primitive {
	if p.matrix != objIdentity {
		panic("posed primitive: " + p.subset())
	}
	q := *p
	q.positions, q.normals = nil, nil
	for v, bone := range objSkeletonBones(p) {
		m := skins[bone]
		pt := objTransform(p.positions[v*3], p.positions[v*3+1], p.positions[v*3+2], &m)
		q.positions = append(q.positions, pt[0], pt[1], pt[2])
		if p.normals != nil {
			rot := m
			rot[12], rot[13], rot[14], rot[15] = 0, 0, 0, 1
			n := objTransform(p.normals[v*3], p.normals[v*3+1], p.normals[v*3+2], &rot)
			q.normals = append(q.normals, n[0], n[1], n[2])
		}
	}
	q.matrix = objIdentity
	return &q
}

// ---- group tables

func levelValue(v any) any {
	if m, ok := v.(map[string]any); ok {
		return m["i"]
	}
	return v
}

func levelInt(v any) int { return objInt(levelValue(v)) }

func objInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case float64:
		return int(x)
	}
	panic(fmt.Sprintf("int expected, got %T", v))
}

type groupRow struct {
	number, offset int
	member         map[string]any
}

func objGroupRows(level map[string]any, entity map[string]any, firstF, endF, perF string) []groupRow {
	numbers := map[string]int{}
	for n, pv := range wlList(level["placements"]) {
		numbers[strings.ToLower(asStr(asMap(pv)["guid"]))] = n
	}
	byGUID := map[string]map[string]any{}
	for _, rv := range wlList(level["instances"]) {
		r := asMap(rv)
		if g := asStr(r["guid"]); g != "" {
			byGUID[strings.ToLower(g)] = r
		}
	}
	fieldsOf := asMap(entity["fields"])
	var members []map[string]any
	for _, ref := range wlList(fieldsOf["MemberDatas"]) {
		m := byGUID[strings.ToLower(asStr(asMap(ref)["ref"]))]
		if m == nil {
			panic("KeyError: member " + asStr(asMap(ref)["ref"]))
		}
		members = append(members, m)
	}
	sort.SliceStable(members, func(i, j int) bool {
		return levelInt(asMap(members[i]["fields"])[firstF]) < levelInt(asMap(members[j]["fields"])[firstF])
	})
	var rows []groupRow
	for _, member := range members {
		f := asMap(member["fields"])
		first, end, per := levelInt(f[firstF]), levelInt(f[endF]), levelInt(f[perF])
		spawns := wlList(f["SpawnDatas"])
		if first != len(rows) {
			panic(fmt.Sprintf("%s: starts at %d, expected %d", asStr(f["Name"]), first, len(rows)))
		}
		if end != first+per*len(spawns) || len(spawns) != levelInt(f["InstanceCount"]) {
			panic(fmt.Sprintf("%s: group counts", asStr(f["Name"])))
		}
		if per == 0 {
			continue
		}
		for _, sp := range spawns {
			key := strings.ToLower(fmt.Sprintf("%s-%s", asStr(entity["guid"]), pyStr(levelValue(asMap(sp)["Enumeration"]))))
			number, ok := numbers[key]
			if !ok {
				panic("KeyError: placement " + key)
			}
			for off := 0; off < per; off++ {
				rows = append(rows, groupRow{number, off, member})
			}
		}
	}
	return rows
}

func objMemberParts(table [][]partState, networkIDs, stateIndices any, per int) []int {
	toList := func(v any) []any {
		if l, ok := v.([]any); ok {
			return l
		}
		return []any{v}
	}
	ids, idx := toList(networkIDs), toList(stateIndices)
	if len(table) != len(ids) || len(table) != len(idx) {
		panic(fmt.Sprintf("%d parts, arrays %v %v", len(table), networkIDs, stateIndices))
	}
	state, offset := 0, 0
	parts := make([]int, per)
	for i := range parts {
		parts[i] = -1
	}
	for part, states := range table {
		if objInt(idx[part]) != state {
			panic(fmt.Sprintf("part %d: first state %v, expected %d", part, idx[part], state))
		}
		want := -1
		if len(states) > 1 {
			want = offset
		}
		if objInt(ids[part]) != want {
			panic(fmt.Sprintf("part %d: first id %v, expected %d", part, ids[part], want))
		}
		if len(states) > 1 {
			parts[offset] = part
		}
		state += len(states)
		offset += len(states) - 1
	}
	if offset != per {
		panic(fmt.Sprintf("%d ids from the part table, %d per instance", offset, per))
	}
	return parts
}

var objGroupEntities = []struct {
	typ, first, end, per string
	names                bool
}{
	{"ForestEntityData", "FirstPhysicsPart", "PhysicsPartCount", "PhysicsPartCountPerInstance", false},
	{"MiddlegrowthModelGroupEntityData", "FirstPhysicsPart", "PhysicsPartCount", "PhysicsPartCountPerInstance", false},
	{"StaticModelGroupEntityData", "FirstNetworkId", "NetworkIdCount", "NetworkIdCountPerInstance", true},
}

// ---- edges (EdgeModelInstances)

type edgeLink struct {
	parts   []int
	members []edgeMember
}

type edgeMember struct {
	mesh   int
	matrix []float64
}

// readEdgeLinks is read_edge_links: (mesh blueprints, links) or ok=false.
func (ob *objBuild) readEdgeLinks(path string) (meshes []string, links []edgeLink, ok bool) {
	if path == "" {
		return
	}
	d := ob.dbx(path)
	if !bytes.Contains(d.raw, []byte("EdgeModelInstances")) {
		return
	}
	instancesOf := func(suffix string) []*omap {
		var r []*omap
		for _, g := range d.guids {
			if hasSuffixType(d.by[g], suffix) {
				r = append(r, d.by[g])
			}
		}
		return r
	}
	edges, models := instancesOf("EdgeModelInstances"), instancesOf("StaticModelEntityData")
	if len(edges) != 1 || len(models) != 1 {
		panic(fmt.Sprintf("%s: %d edge instances, %d models", path, len(edges), len(models)))
	}
	edge, model := edges[0], models[0]
	var table []string
	for _, g := range d.guids {
		if hasSuffixType(d.by[g], "PartComponentData") {
			table = append(table, g)
		}
	}
	var partOf []int
	for _, item := range ojList(ojGet(dbxF(model, "Components"), "children")) {
		_, _, guid, _ := dbxRef(ojMap(item))
		at := -1
		for i, g := range table {
			if g == guid {
				at = i
				break
			}
		}
		partOf = append(partOf, at)
	}
	fixed := func(inst any) edgeMember {
		var m []float64
		for _, v := range ojList(ojGet(dbxF(inst, "Transform"), "float32")) {
			m = append(m, pyF(v))
		}
		m[3], m[7], m[11], m[15] = 0, 0, 0, 1
		return edgeMember{ojInt(ojList(ojGet(dbxF(inst, "EdgeModelIndex"), "int32"))[0]), m}
	}
	items := func(link any) []edgeMember {
		var r []edgeMember
		for _, i := range ojList(ojGet(dbxF(link, "Instances"), "children")) {
			r = append(r, fixed(i))
		}
		return r
	}
	type rawLink struct {
		indices []int
		members []edgeMember
	}
	var raw []rawLink
	for _, link := range ojList(ojGet(dbxF(edge, "MultiLinks"), "children")) {
		var idx []int
		for _, v := range ojList(ojGet(dbxF(link, "PartComponentIndices"), "int32")) {
			idx = append(idx, ojInt(v))
		}
		raw = append(raw, rawLink{idx, items(link)})
	}
	for _, link := range ojList(ojGet(dbxF(edge, "Links"), "children")) {
		_, _, guid, _ := dbxRef(dbxF(link, "Link"))
		target := d.by[guid]
		var idx []int
		for _, n := range []string{"PartComponentIndex1", "PartComponentIndex2"} {
			idx = append(idx, ojInt(ojList(ojGet(dbxF(target, n), "int32"))[0]))
		}
		raw = append(raw, rawLink{idx, items(link)})
	}
	for _, r := range raw {
		var parts []int
		for _, i := range r.indices {
			if partOf[i] < 0 {
				panic(fmt.Sprintf("%s: a link names a component that is not a part: %v", path, r.indices))
			}
			parts = append(parts, partOf[i])
		}
		links = append(links, edgeLink{parts, r.members})
	}
	for _, item := range ojList(ojGet(dbxF(edge, "Meshes"), "children")) {
		p, _, _, _ := dbxRef(ojMap(item))
		meshes = append(meshes, p)
	}
	return meshes, links, true
}

func (ob *objBuild) edgeMeshStem(blueprint string) string {
	if path := ob.dbxPaths()[blueprint+".dbx.json"]; path != "" {
		d := ob.dbx(path)
		for _, g := range d.guids {
			if stem, ok, _, _ := dbxRef(dbxF(d.by[g], "Mesh")); ok {
				return stem
			}
		}
	}
	return blueprint + "_mesh"
}

// ---- the build

type bpRow struct {
	row        *omap
	blueprint  string
	meshNames  []string
	partStates [][]any // per part: mesh index (int) or nil
}

type destrPart struct {
	name         string
	solid, glass *batch
	on           map[bool]bool
}

func (ob *objBuild) buildDestruction(out, levelName string, level map[string]any, meshes map[string][]*primitive, glbs map[string]*omap,
	geometry map[string]*objGeom, setNumbers []int) error {
	// Without a recording of the level (Vietnam maps) there is no destruction config: the composite ids are then numbered 0..n-1
	// in level order over the placements with a composite (the recording's constantly toggling ids, which own no placement, are
	// unknown and left out) and the group sizes are taken as counted. Only replay decoding needs the recorded ids. [U]
	cb, configPath, err := frozenDestructionConfig(levelName)
	synthetic := err != nil
	var cfg any
	if synthetic {
		fmt.Printf("note: %s is missing (no recording of this level): composite ids numbered in level order, group sizes as counted\n", configPath)
	} else if cfg, err = ojParse(cb); err != nil {
		return err
	}
	placements := wlList(level["placements"])
	paths := ob.dbxPaths()
	tables := map[string][][]partState{}
	tableOf := func(blueprint string) [][]partState {
		k := strings.ToLower(blueprint)
		if t, ok := tables[k]; ok {
			return t
		}
		t := ob.readPartTable(paths[k+".dbx.json"])
		tables[k] = t
		return t
	}
	entityTypes := map[string]bool{}
	composites := map[string]bool{"StaticModelEntityData": true, "LadderEntityData": true, "FenceModelEntityData": true}
	hasComposite := func(blueprint string) bool {
		k := strings.ToLower(blueprint)
		if v, ok := entityTypes[k]; ok {
			return v
		}
		v := false
		if p := paths[k+".dbx.json"]; p != "" {
			for t := range ob.dbx(p).types {
				v = v || composites[t]
			}
		}
		entityTypes[k] = v
		return v
	}

	// map_composite
	type pc struct{ number, parts int }
	var partCounts []pc
	for n, pv := range placements {
		p := asMap(pv)
		if asStr(p["source"]) == "reference" && hasComposite(asStr(p["blueprint"])) {
			partCounts = append(partCounts, pc{n, len(tableOf(asStr(p["blueprint"])))})
		}
	}
	var shapes []any
	if synthetic {
		for _, p := range partCounts {
			shapes = append(shapes, []any{float64(p.parts + 2), float64(0)})
		}
	} else {
		shapes = ojList(ojGet(cfg, "composite"))
	}
	var ids []int
	for i, s := range shapes {
		if ojInt(ojList(s)[1]) != 2 {
			ids = append(ids, i)
		}
	}
	if len(ids) != len(partCounts) {
		return fmt.Errorf("%d composite ids, %d placements", len(ids), len(partCounts))
	}
	composite := newOmap()
	var compIDs, compNumbers []int
	for k, i := range ids {
		if ojInt(ojList(shapes[i])[0]) != partCounts[k].parts+2 {
			return fmt.Errorf("composite id %d: %v elements, placement %d has %d parts", i, ojList(shapes[i])[0], partCounts[k].number, partCounts[k].parts)
		}
		if partCounts[k].parts > 0 {
			composite.set(strconv.Itoa(i), partCounts[k].number)
			compIDs, compNumbers = append(compIDs, i), append(compNumbers, partCounts[k].number)
		}
	}
	_ = compIDs

	// map_groups
	var sizes []int
	if !synthetic {
		for _, v := range ojList(ojGet(cfg, "group_sizes")) {
			sizes = append(sizes, ojInt(v))
		}
	}
	type entSpec struct {
		row  map[string]any
		spec int
	}
	var ents []entSpec
	for _, rv := range wlList(level["instances"]) {
		r := asMap(rv)
		for si, sp := range objGroupEntities {
			if strings.HasSuffix(asStr(r["type"]), sp.typ) {
				ents = append(ents, entSpec{r, si})
			}
		}
	}
	var groupRows [][]groupRow
	for _, e := range ents {
		sp := objGroupEntities[e.spec]
		groupRows = append(groupRows, objGroupRows(level, e.row, sp.first, sp.end, sp.per))
	}
	if synthetic {
		for _, r := range groupRows {
			sizes = append(sizes, len(r))
		}
	}
	if len(groupRows) != len(sizes) {
		return fmt.Errorf("group sizes: %d groups, config %v", len(groupRows), sizes)
	}
	for i, r := range groupRows {
		if len(r) != sizes[i] {
			return fmt.Errorf("group sizes %d, config %v", len(r), sizes)
		}
	}
	memberParts := map[string][]int{}
	var groups []any
	var reachable []int
	for gi, e := range ents {
		sp := objGroupEntities[e.spec]
		var list []any
		for _, r := range groupRows[gi] {
			if !sp.names {
				list = append(list, r.number)
				reachable = append(reachable, r.number)
				continue
			}
			f := asMap(r.member["fields"])
			name := asStr(f["Name"])
			if _, ok := memberParts[name]; !ok {
				if t := tableOf(name); len(t) == 0 {
					// MP_012CQ: a member whose part table this export does not find; its instances get no part (-1) instead of stopping the map
					n := max(levelInt(f["NetworkIdCountPerInstance"]), 1)
					memberParts[name] = make([]int, n)
					for i := range memberParts[name] {
						memberParts[name][i] = -1
					}
					fmt.Fprintf(os.Stderr, "note: group member %s: no part table found, its instances have no destruction part\n", name)
				} else {
					memberParts[name] = objMemberParts(t, levelValue(f["FirstPartHealthStateNetworkIds"]), levelValue(f["FirstPartHealthStateIndices"]), levelInt(f["NetworkIdCountPerInstance"]))
				}
			}
			list = append(list, []any{r.number, memberParts[name][r.offset]})
			reachable = append(reachable, r.number)
		}
		if list == nil {
			list = []any{}
		}
		groups = append(groups, list)
	}
	reachable = append(reachable, compNumbers...)

	// by_blueprint
	type bkey struct{ stem, blueprint string }
	var bOrder []bkey
	byBlueprint := map[bkey][]int{}
	for n, pv := range placements {
		p := asMap(pv)
		if p["mesh_type"] != objCompositeMeshType {
			continue
		}
		multi := false
		for _, st := range tableOf(asStr(p["blueprint"])) {
			multi = multi || len(st) > 1
		}
		if multi {
			k := bkey{strings.ToLower(asStr(p["mesh"])), strings.ToLower(asStr(p["blueprint"]))}
			if _, ok := byBlueprint[k]; !ok {
				bOrder = append(bOrder, k)
			}
			byBlueprint[k] = append(byBlueprint[k], n)
		}
	}

	w, err := newBinWriter(filepath.Join(out, "destruction.bin"))
	if err != nil {
		return err
	}
	var batches []any
	var bps []*bpRow
	blueprintIndex := map[bkey]int{}

	for _, k := range bOrder {
		numbers := byBlueprint[k]
		table := tableOf(k.blueprint)
		meshEntry := ojMap(ojGetKey(ob.materials, k.stem))
		category := asStr(asMap(placements[numbers[0]])["category"])
		setSet := map[int]bool{}
		for _, n := range numbers {
			setSet[setNumbers[n]] = true
		}
		var sets []int
		for s := range setSet {
			sets = append(sets, s)
		}
		sort.Ints(sets)
		var partOrder []string
		parts := map[string]*destrPart{}
		for _, pr := range meshes[k.stem] {
			if len(pr.triangles) == 0 {
				continue
			}
			pn := ojStr(ojGet(pr.extras, "part_name"))
			name := pn[strings.LastIndex(pn, "|")+1:]
			ck := strings.ToLower(name)
			part := parts[ck]
			if part == nil {
				part = &destrPart{name: name, solid: newBatch(), glass: newBatch(), on: map[bool]bool{}}
				parts[ck] = part
				partOrder = append(partOrder, ck)
			}
			part.on[objInitial(pr, k.blueprint, true)] = true
			ob.addToBatches(pr, part.solid, part.glass, meshEntry, category)
		}
		meshIndex := map[string]int{}
		for i, n := range partOrder {
			meshIndex[n] = i
		}
		var meshRows []any
		var meshNames []string
		for _, ck := range partOrder {
			part := parts[ck]
			if len(part.on) != 1 {
				return fmt.Errorf("%s: mesh part %s is partly on", k.blueprint, part.name)
			}
			part.solid.finishUVs()
			perSet := newOmap()
			for _, s := range sets {
				perSet.set(strconv.Itoa(s), []any{})
			}
			for gi, bt := range []*batch{part.solid, part.glass} {
				if len(bt.indices) == 0 {
					continue
				}
				isGlass := gi == 1
				stored := geomFields(bt, w)
				made := map[string]int{}
				for _, s := range sets {
					var resolved []resPair
					if !isGlass {
						for _, sub := range bt.subsets {
							r, _ := objResolve(meshEntry, sub.key, sub.slot, s)
							resolved = append(resolved, r)
						}
					}
					rk := objResolvedKey(resolved)
					idx, ok := made[rk]
					if !ok {
						idx = len(batches)
						made[rk] = idx
						b := om("mesh", k.stem, "glass", isGlass, "category", category, "subsets", ob.subsetEntries(bt, resolved, isGlass, category))
						objAppendFields(b, stored)
						batches = append(batches, b)
					}
					cur, _ := perSet.get(strconv.Itoa(s))
					perSet.set(strconv.Itoa(s), append(cur.([]any), idx))
				}
			}
			meshRows = append(meshRows, om("name", part.name, "batches", perSet))
			meshNames = append(meshNames, strings.ToLower(part.name))
		}
		var partRows []any
		var partStates [][]any
		for _, states := range table {
			if len(states) == 0 {
				// Vietnam (nam_hut_05): a PartComponentData with no HealthStates cannot change; it keeps its row (part indices stay aligned)
				// with one state that names no mesh. Its meshes, named by no state, are drawn always. Arica / Oasis / MP_00x have none.
				fmt.Printf("note: %s: a part without health states (kept as one state naming no mesh)\n", k.blueprint)
				partStates = append(partStates, []any{nil})
				partRows = append(partRows, om("states", []any{nil}, "default", 0))
				continue
			}
			var st []any
			best := 0
			for i, s := range states {
				if s.mesh != "" {
					mi, ok := meshIndex[strings.ToLower(s.mesh)]
					if !ok {
						return fmt.Errorf("%s: health states name unknown mesh part %s", k.blueprint, s.mesh)
					}
					st = append(st, mi)
				} else {
					st = append(st, nil)
				}
				if s.health > states[best].health {
					best = i
				}
			}
			partStates = append(partStates, st)
			partRows = append(partRows, om("states", st, "default", best))
		}
		named := map[string]bool{}
		for _, states := range table {
			for _, s := range states {
				if s.mesh != "" {
					named[strings.ToLower(s.mesh)] = true
				}
			}
		}
		var always []any
		for i, ck := range partOrder {
			if !named[ck] && parts[ck].on[true] {
				always = append(always, i)
			}
		}
		if partRows == nil {
			partRows = []any{}
		}
		if meshRows == nil {
			meshRows = []any{}
		}
		if always == nil {
			always = []any{}
		}
		row := om("stem", k.stem, "blueprint", k.blueprint, "parts", partRows, "meshes", meshRows, "always", always)
		blueprintIndex[k] = len(bps)
		bps = append(bps, &bpRow{row: row, blueprint: k.blueprint, meshNames: meshNames, partStates: partStates})
	}

	edgeMeshes, err := ob.addRuins(bps, &batches, w, glbs)
	if err != nil {
		return err
	}
	if err := w.close(); err != nil {
		return err
	}

	// the placement rows
	sort.Ints(reachable)
	placementRows := newOmap()
	var last = -1
	for _, number := range reachable {
		if number == last {
			continue
		}
		last = number
		p := asMap(placements[number])
		index := -1
		if p["mesh_type"] == objCompositeMeshType {
			i, ok := blueprintIndex[bkey{strings.ToLower(asStr(p["mesh"])), strings.ToLower(asStr(p["blueprint"]))}]
			if !ok {
				multi := false
				for _, st := range tableOf(asStr(p["blueprint"])) {
					multi = multi || len(st) > 1
				}
				if !multi {
					continue
				}
				return fmt.Errorf("placement %d (%s) can be reached, but its blueprint has no multi-state part", number, asStr(p["label"]))
			}
			index = i
		}
		row := om("blueprint", index, "set", setNumbers[number])
		if index < 0 && asStr(p["source"]) == "reference" && len(tableOf(asStr(p["blueprint"]))) > 1 {
			row.set("element", 0)
		}
		placementRows.set(strconv.Itoa(number), row)
	}
	var bpl []any
	for _, b := range bps {
		bpl = append(bpl, b.row)
	}
	if bpl == nil {
		bpl = []any{}
	}
	meta := om("version", 1, "composite", composite, "groups", groups, "placements", placementRows, "blueprints", bpl, "batches", batches, "edge_meshes", edgeMeshes)
	if err := os.WriteFile(filepath.Join(out, "destruction.json"), pyDump(meta, false), 0o644); err != nil {
		return err
	}
	if st, err := os.Stat(filepath.Join(out, "destruction.bin")); err == nil && st.Size() > 40_000_000 {
		return fmt.Errorf("destruction.bin is %d bytes, over the limit of 40000000", st.Size())
	}
	return nil
}

// addRuins is add_ruins: the broken edges and the collapse meshes, appended to the destruction tables.
func (ob *objBuild) addRuins(bps []*bpRow, batches *[]any, w *binWriter, glbs map[string]*omap) ([]any, error) {
	paths := ob.dbxPaths()
	madeEdges := map[string]int{}
	edgeMeshes := []any{}

	geometryBatch := func(stem string, prims []*primitive) (*omap, *batch) {
		row := glbs[stem]
		entry := ojMap(ojGetKey(ob.materials, stem))
		if !ojTruthy(entry) {
			entry = ob.shaderOnlyEntry(filepath.Join(ob.export, filepath.FromSlash(ojStr(ojGet(row, "glb")))), ojStr(ojGet(row, "game_path")))
		}
		solid, glass := newBatch(), newBatch()
		for _, p := range prims {
			if len(p.triangles) > 0 {
				ob.addToBatches(p, solid, glass, entry, "objects")
			}
		}
		if len(glass.indices) > 0 {
			panic(stem + ": glass in a mesh that has no glass handling here")
		}
		solid.finishUVs()
		return entry, solid
	}
	addBatch := func(stem string, entry *omap, solid *batch, extra []any) int {
		var resolved []resPair
		for _, s := range solid.subsets {
			r, _ := objResolve(entry, s.key, s.slot, 0)
			resolved = append(resolved, r)
		}
		b := om("mesh", stem, "glass", false, "category", "objects", "subsets", ob.subsetEntries(solid, resolved, false, "objects"))
		objAppendFields(b, geomFields(solid, w))
		objAppendFields(b, extra)
		*batches = append(*batches, b)
		return len(*batches) - 1
	}
	edgeMesh := func(stem string) int {
		if i, ok := madeEdges[stem]; ok {
			return i
		}
		prims, err := loadMesh(filepath.Join(ob.export, filepath.FromSlash(ojStr(ojGet(glbs[stem], "glb")))), true)
		if err != nil {
			panic(err)
		}
		entry, solid := geometryBatch(stem, prims)
		madeEdges[stem] = len(edgeMeshes)
		edgeMeshes = append(edgeMeshes, om("stem", stem, "batch", addBatch(stem, entry, solid, nil)))
		return madeEdges[stem]
	}

	for _, bp := range bps {
		path := paths[bp.blueprint+".dbx.json"]
		if meshes, links, ok := ob.readEdgeLinks(path); ok {
			stems := make([]any, len(meshes))
			for m, blueprint := range meshes {
				used := false
				for _, l := range links {
					for _, mem := range l.members {
						used = used || mem.mesh == m
					}
				}
				if used {
					stems[m] = edgeMesh(ob.edgeMeshStem(blueprint))
				}
			}
			var matrices []float64
			meshRows := []any{}
			linkRows := []any{}
			for _, l := range links {
				linkRows = append(linkRows, om("parts", objIntList(l.parts), "first", len(meshRows), "count", len(l.members)))
				for _, mem := range l.members {
					meshRows = append(meshRows, stems[mem.mesh])
					matrices = append(matrices, mem.matrix...)
				}
			}
			bp.row.set("edges", om("matrices_offset", w.write(bytesF32From64(matrices)), "mesh", meshRows, "links", linkRows))
		}

		// the collapse mesh (INFERENCE for the trigger: a mesh named ruin_downed that a part state names)
		when := -1
		for i, n := range bp.meshNames {
			if n == "ruin_downed" {
				when = i
				break
			}
		}
		if when >= 0 {
			named := false
			for _, st := range bp.partStates {
				for _, s := range st {
					if si, ok := s.(int); ok && si == when {
						named = true
					}
				}
			}
			if !named {
				when = -1
			}
		}
		var fMesh, fAnim string
		if path != "" {
			d := ob.dbx(path)
			for _, g := range d.guids {
				if hasSuffixType(d.by[g], "StaticModelEntityData") {
					fMesh, _, _, _ = dbxRef(dbxF(d.by[g], "AnimatedMesh"))
					fAnim, _, _, _ = dbxRef(dbxF(d.by[g], "Animation"))
				}
			}
		}
		if when < 0 || fMesh == "" || glbs[fMesh] == nil || fAnim == "" {
			continue
		}
		skeletonPath, clipPath := ob.clipPaths(fAnim)
		if skeletonPath == "" || clipPath == "" {
			continue
		}
		clip := newCollapseClip(skeletonPath, clipPath)
		glbPath := filepath.Join(ob.export, filepath.FromSlash(ojStr(ojGet(glbs[fMesh], "glb"))))
		prims, err := loadMesh(glbPath, false)
		if err != nil {
			return nil, err
		}
		last := clip.skin(clip.duration)
		var posed []*primitive
		for _, p := range prims {
			posed = append(posed, objPosed(p, last))
		}
		entry, baked := geometryBatch(fMesh, posed)
		batchNo := addBatch(fMesh, entry, baked, nil)
		_, rest := geometryBatch(fMesh, prims)
		var vertices []byte
		for _, p := range prims {
			bones := objSkeletonBones(p)
			seen := map[int]bool{}
			for _, t := range p.triangles {
				for _, v := range t {
					if !seen[v] {
						seen[v] = true
						vertices = append(vertices, byte(bones[v]))
					}
				}
			}
		}
		if len(vertices) != rest.vertexCount() {
			return nil, fmt.Errorf("%s: %d bone numbers, %d vertices", bp.blueprint, len(vertices), rest.vertexCount())
		}
		frames := clip.frames()
		var poses []float64
		lows := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
		highs := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
		usedSet := map[int]bool{}
		for _, v := range vertices {
			usedSet[int(v)] = true
		}
		var used []int
		for b := range usedSet {
			used = append(used, b)
		}
		sort.Ints(used)
		members := map[int][][3]float64{}
		for i, owner := range vertices {
			members[int(owner)] = append(members[int(owner)], [3]float64{float64(rest.positions[i*3]), float64(rest.positions[i*3+1]), float64(rest.positions[i*3+2])})
		}
		for frame := 0; frame < frames; frame++ {
			skins := clip.skin(math.Min(float64(frame)*clip.step, clip.duration))
			for _, m := range skins {
				q := objMatrixQuaternion(m)
				poses = append(poses, m[12], m[13], m[14], q[0], q[1], q[2], q[3])
			}
			if frame%10 == 0 || frame == frames-1 {
				for _, b := range used {
					for _, pt := range members[b] {
						moved := objTransform(pt[0], pt[1], pt[2], &skins[b])
						for ax := 0; ax < 3; ax++ {
							lows[ax] = math.Min(lows[ax], moved[ax])
							highs[ax] = math.Max(highs[ax], moved[ax])
						}
					}
				}
			}
		}
		var centre []float64
		var sq []float64
		for ax := 0; ax < 3; ax++ {
			centre = append(centre, pyRound((lows[ax]+highs[ax])/2, 3))
			d := highs[ax] - lows[ax]
			sq = append(sq, float64(d*d))
		}
		radius := math.Sqrt(pySum(sq...))/2 + 1.0
		storedBones := w.write(vertices)
		clipBatch := addBatch(fMesh, entry, rest, []any{"bones_offset", storedBones})
		clipRow := om("batch", clipBatch, "duration", clip.duration, "frames", frames, "bones", len(clip.bones),
			"poses_offset", w.write(bytesF32From64(poses)), "centre", centre, "radius", pyRound(radius, 3))
		bp.row.set("rubble", om("batch", batchNo, "when", when, "clip", clipRow))
	}
	return edgeMeshes, nil
}

func (ob *objBuild) clipPaths(animation string) (string, string) {
	i := strings.LastIndex(animation, "/")
	folder, name := "", animation
	if i >= 0 {
		folder, name = animation[:i], animation[i+1:]
	}
	stem := strings.TrimSuffix(name, "_animation")
	dir := foldPath(ob.export, "anim/"+folder)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", ""
	}
	files := map[string]string{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			files[strings.ToLower(e.Name())] = filepath.Join(dir, e.Name())
		}
	}
	return files[stem+"_ske.json"], files[name+".json"]
}

// shaderOnlyEntry is shader_only_entry: what materials.json would say for a mesh that nothing places.
func (ob *objBuild) shaderOnlyEntry(path, gamePath string) *omap {
	doc, _, err := glbReadDoc(path)
	if err != nil {
		panic(err)
	}
	subsets := newOmap()
	for _, m := range ojList(ojGet(doc, "meshes")) {
		for _, pr := range ojList(ojGet(m, "primitives")) {
			extras := ojGet(pr, "extras")
			shader := pyStr(ojGet(extras, "shader"))
			dbKey := gamePath + "/" + shader
			sh, ok := ob.shaders.get(dbKey)
			if ok && ojGet(extras, "lod") == 0 {
				subsets.set(ojStr(ojGet(extras, "subset")), om("db_key", dbKey, "shader", ojGet(extras, "shader"), "textures", ojGet(sh, "textures")))
			}
		}
	}
	return om("subsets", subsets)
}

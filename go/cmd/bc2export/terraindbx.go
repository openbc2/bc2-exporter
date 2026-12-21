package main

// Terrain step: the DBX trees as plain data (plain, fields, instances of export_terrain_full.py), decals and splines.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
)

type dnode = map[string]any

// loadDbxTree reads dbx/<name>.json of step 1 with numbers kept as text (json.Number).
func loadDbxTree(path string) ([]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	t, _ := doc["tree"].([]any)
	return t, nil
}

func dAttrs(n dnode) map[string]any {
	a, _ := n["attrs"].(map[string]any)
	return a
}

func dKids(n dnode) ([]any, bool) {
	k, ok := n["children"].([]any)
	return k, ok
}

func dStr(n dnode, k string) string {
	s, _ := n[k].(string)
	return s
}

func dAttrStr(n dnode, k string) (string, bool) {
	s, ok := dAttrs(n)[k].(string)
	return s, ok
}

func numInt(x any) int {
	switch t := x.(type) {
	case json.Number:
		if i, err := strconv.ParseInt(string(t), 10, 64); err == nil {
			return int(i)
		}
		f, _ := strconv.ParseFloat(string(t), 64)
		return int(f)
	case int:
		return t
	case float64:
		return int(t)
	}
	panic(fmt.Errorf("numInt: %T", x))
}

func numFloat(x any) float64 {
	switch t := x.(type) {
	case json.Number:
		f, _ := strconv.ParseFloat(string(t), 64)
		return f
	case int:
		return float64(t)
	case float64:
		return t
	}
	panic(fmt.Errorf("numFloat: %T", x))
}

// toF is a number of plain() data as a float.
func toF(v any) float64 { return numFloat(v) }

var tIntFields = map[string]bool{"StartIndex": true, "EndIndex": true, "Segments": true, "DefaultSegments": true, "TileIndexX": true,
	"TileIndexY": true, "TileCountX": true, "TileCountY": true, "Enumeration": true, "GridCellResolution": true, "MaskTileSize": true,
	"MaterialMaskStepSize": true, "Resolution": true, "InnerResolution": true}

// dScalar is scalar(node): the field's values with the CD padding dropped, or false for None.
func dScalar(n dnode) (any, bool) {
	if f, ok := n["float32"]; ok {
		fl, _ := f.([]any)
		ints, _ := n["int32"].([]any)
		hex, _ := n["be_hex"].(string)
		values := []any{}
		for k := 0; k < len(fl) && k < len(ints) && k*8 < len(hex); k++ {
			end := min(k*8+8, len(hex))
			if strings.EqualFold(hex[k*8:end], "cdcdcdcd") {
				continue
			}
			var fv any
			if num, isNum := fl[k].(json.Number); isNum {
				fv = numFloat(num)
			} else {
				fv = fl[k]
			}
			i := numInt(ints[k])
			if ff, isF := fv.(float64); isF && absF(ff) < 1e-30 && i != 0 {
				values = append(values, i)
			} else {
				values = append(values, fv)
			}
		}
		if len(values) == 1 {
			return values[0], true
		}
		return values, true
	}
	if v, ok := n["int16"]; ok {
		l, _ := v.([]any)
		out := make([]any, len(l))
		for i, x := range l {
			out[i] = numInt(x)
		}
		return out, true
	}
	if h, ok := n["bytes_hex"].(string); ok {
		if len(h) <= 2 {
			v, _ := strconv.ParseInt(h, 16, 64)
			return int(v), true
		}
		return h, true
	}
	return nil, false
}

func absF(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

// kidName is k["attrs"].get("name"), "null" (the JSON key of None) when absent.
func kidName(k dnode) string {
	if s, ok := dAttrs(k)["name"].(string); ok {
		return s
	}
	return "null"
}

// dPlain is plain(node).
func dPlain(n dnode) any {
	attrs := dAttrs(n)
	name, _ := attrs["name"].(string)
	if tIntFields[name] {
		if i32, ok := n["int32"].([]any); ok {
			if c, ok := n["count"]; ok && numFloat(c) == 1 && len(i32) > 0 {
				return numInt(i32[0])
			}
		}
	}
	if r, ok := attrs["ref"].(string); ok {
		if r == "null" {
			return nil
		}
		return om("ref", r)
	}
	if kids, ok := dKids(n); ok {
		allUnnamed := true
		for _, k := range kids {
			if s, _ := dAttrs(k.(dnode))["name"].(string); s != "" {
				allUnnamed = false
			}
		}
		if dStr(n, "tag") == "array" || allUnnamed {
			out := make([]any, len(kids))
			for i, k := range kids {
				out[i] = dPlain(k.(dnode))
			}
			return out
		}
		o := newOmap()
		for _, k := range kids {
			o.set(kidName(k.(dnode)), dPlain(k.(dnode)))
		}
		return o
	}
	if v, ok := dScalar(n); ok {
		return v
	}
	if dStr(n, "tag") == "array" {
		return []any{}
	}
	return dStr(n, "text")
}

type dinst struct {
	guid string
	n    dnode
}

// dInstances is instances(tree): the instances of the first partition by lower-case guid (a repeated guid keeps its place).
func dInstances(tree []any) []dinst {
	var out []dinst
	pos := map[string]int{}
	if len(tree) == 0 {
		return nil
	}
	kids, _ := dKids(tree[0].(dnode))
	for _, k := range kids {
		n := k.(dnode)
		g, _ := dAttrStr(n, "guid")
		g = strings.ToLower(g)
		if i, ok := pos[g]; ok {
			out[i].n = n
			continue
		}
		pos[g] = len(out)
		out = append(out, dinst{g, n})
	}
	return out
}

func instType(i dinst) string {
	t, _ := dAttrStr(i.n, "type")
	return t
}

// dFields is fields(inst).
func dFields(i dinst) *omap {
	o := newOmap()
	kids, _ := dKids(i.n)
	for _, k := range kids {
		o.set(kidName(k.(dnode)), dPlain(k.(dnode)))
	}
	return o
}

// refOfPlain is resolve(ref) for a plain() value: nil for None, else the ref text.
func refOfPlain(v any) (string, bool) {
	o, ok := v.(*omap)
	if !ok || o == nil {
		return "", false
	}
	s, _ := o.get("ref")
	r, _ := s.(string)
	return r, true
}

func rpart2(s string) string { // s.rpartition("/")[2]
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func rpart0(s string) string { // s.rpartition("/")[0]
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[:i]
	}
	return ""
}

type heightQuery func(x, z float64) (float64, bool)

// ---- decals

func exportDecals(terrainTree []any, query heightQuery, source string) (*omap, map[string]*omap, int) {
	inst := dInstances(terrainTree)
	type row struct {
		guid string
		f    *omap
	}
	var rows []row
	byGuid := map[string]*omap{}
	for _, in := range inst {
		t := instType(in)
		if strings.Contains(t, "Decal") {
			f := dFields(in)
			f.set("guid", in.guid)
			f.set("type", t)
			if m, ok := f.get("Material"); ok && m != nil {
				r, _ := refOfPlain(m)
				f.set("material_name", rpart2(rpart0(r)))
			} else {
				f.set("material_name", nil)
			}
			rows = append(rows, row{in.guid, f})
			byGuid[in.guid] = f
		}
	}
	var tfInst dinst
	for _, in := range inst {
		if instType(in) == "Terrain.TerrainData" {
			tfInst = in
			break
		}
	}
	tf := dFields(tfInst)
	parent := map[string]string{}
	for _, r := range rows {
		if omapStr(r.f, "type") == "Terrain.TerrainGroupDecal" {
			ds, _ := r.f.get("Decals")
			l, _ := ds.([]any)
			for _, x := range l {
				if c, ok := refOfPlain(x); ok {
					parent[c] = r.guid
				}
			}
		}
	}
	var roots []string
	for _, r := range rows {
		if omapStr(r.f, "type") == "Terrain.TerrainGroupDecal" {
			if _, ok := parent[r.guid]; !ok {
				roots = append(roots, r.guid)
			}
		}
	}
	for _, r := range rows {
		if p, ok := parent[r.guid]; ok {
			r.f.set("group", byGuid[p].mustGet("Name"))
		} else {
			r.f.set("group", nil)
		}
	}
	var quadH []float64
	for _, r := range rows {
		if omapStr(r.f, "type") == "Terrain.TerrainQuadDecal" {
			mv, _ := r.f.get("Transform")
			if m, ok := mv.([]any); ok && len(m) == 12 {
				r.f.set("transform_right_up_forward_position", []any{m[0:3], m[3:6], m[6:9], m[9:12]})
				x, y, z := toF(m[9]), toF(m[10]), toF(m[11])
				if h, ok := query(x, z); ok {
					quadH = append(quadH, y-h)
				}
			}
		}
	}
	byType := newOcount[string]()
	for _, r := range rows {
		byType.add(afterLastDot(omapStr(r.f, "type")), 1)
	}
	counts := newOmap()
	for _, k := range byType.keys {
		counts.set(k, byType.n[k])
	}
	var rootNames []any
	for _, g := range roots {
		rootNames = append(rootNames, byGuid[g].mustGet("Name"))
	}
	if rootNames == nil {
		rootNames = []any{}
	}
	td := newOmap()
	for i, k := range tf.keys {
		if k != "Heightfields" {
			td.set(k, tf.vals[i])
		}
	}
	sorted := make([]*omap, len(rows))
	for i, r := range rows {
		sorted[i] = r.f
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		ti, tj := omapStr(sorted[i], "type"), omapStr(sorted[j], "type")
		if ti != tj {
			return ti < tj
		}
		return pyStrOf(sorted[i].mustGet("Name")) < pyStrOf(sorted[j].mustGet("Name"))
	})
	decals := make([]any, len(sorted))
	for i, f := range sorted {
		decals[i] = f
	}
	out := om("source", source, "terrain_data", td, "counts", counts, "group_roots", rootNames,
		"material_partitions_in_archives", "", "quad_position_y_minus_terrain_m", tStats(quadH, 3), "shadowed_version", nil, "decals", decals)
	return out, byGuid, len(inst)
}

// mustGet is dict.get(k) (None when absent).
func (o *omap) mustGet(k string) any {
	v, _ := o.get(k)
	return v
}

// pyStrOf is str(x) for the values a decal name can hold.
func pyStrOf(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	}
	return fmt.Sprint(v)
}

// ---- splines

type splineRow struct {
	material string
	x, z     float64
}

func exportSplines(levelTree, terrainTree []any, query heightQuery, levelDBX, prefix, stem string) (*omap, []splineRow) {
	inst := dInstances(levelTree)
	ofType := func(t string) []dinst {
		var out []dinst
		for _, i := range inst {
			if instType(i) == t {
				out = append(out, i)
			}
		}
		return out
	}
	splines, planes := ofType("Terrain.TerrainSplineData"), ofType("Terrain.TerrainSplinePlaneData")
	points, planePoints := ofType("Terrain.TerrainSplinePointData"), ofType("Terrain.TerrainSplinePlanePointData")
	terrainInst := dInstances(terrainTree)
	decalBySpline := map[string][]any{}
	for _, i := range terrainInst {
		if instType(i) == "Terrain.TerrainSplineDecal" {
			f := dFields(i)
			if target, ok := refOfPlain(f.mustGet("Spline")); ok && target != "" {
				mat, _ := refOfPlain(f.mustGet("Material"))
				var matV any = mat
				if _, has := refOfPlain(f.mustGet("Material")); !has {
					matV = nil
				}
				decalBySpline[rpart2(target)] = append(decalBySpline[rpart2(target)], om("guid", i.guid, "name", f.mustGet("Name"), "material", matV, "spline_ref", target))
			}
		}
	}
	withGuid := func(i dinst) *omap {
		o := om("guid", i.guid)
		f := dFields(i)
		for k, key := range f.keys {
			o.set(key, f.vals[k])
		}
		return o
	}
	outPoints, outPP, outPlanes := map[string]*omap{}, map[string]*omap{}, map[string]*omap{}
	for _, i := range points {
		outPoints[i.guid] = withGuid(i)
	}
	for _, i := range planePoints {
		outPP[i.guid] = withGuid(i)
	}
	for _, i := range planes {
		outPlanes[i.guid] = withGuid(i)
	}
	links := newOcount[string]()
	var heights []float64
	var rows []splineRow
	for _, i := range planePoints {
		row := outPP[i.guid]
		if target, ok := refOfPlain(row.mustGet("AffectedPoint")); ok {
			suffix := ".unresolved"
			if _, in := outPoints[rpart2(target)]; in {
				suffix = ".resolved"
			}
			links.add("plane_point.AffectedPoint"+suffix, 1)
		}
	}
	var outSplines []any
	usedPoints, usedPlanes, usedPP := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, si := range splines {
		g := si.guid
		f := dFields(si)
		resolveList := func(v any) []string {
			l, _ := v.([]any)
			out := make([]string, len(l))
			for k, p := range l {
				out[k], _ = refOfPlain(p)
			}
			return out
		}
		ids := resolveList(omapPop(f, "Points"))
		pl := resolveList(omapPop(f, "Planes"))
		var pts []any
		for _, pid := range ids {
			p := outPoints[pid]
			if p != nil {
				links.add("spline.Points.resolved", 1)
			} else {
				links.add("spline.Points.unresolved", 1)
				continue
			}
			if pr, ok := refOfPlain(p.mustGet("Parent")); ok && rpart2(pr) == g {
				links.add("point.Parent==spline", 1)
			} else {
				links.add("point.Parent!=spline", 1)
			}
			pts = append(pts, p)
			pos := p.mustGet("Position").([]any)
			if h, ok := query(toF(pos[0]), toF(pos[2])); ok {
				heights = append(heights, toF(pos[1])-h)
			}
		}
		var planeRows []any
		for _, pid := range pl {
			p := outPlanes[pid]
			if p == nil {
				links.add("spline.Planes.unresolved", 1)
				continue
			}
			links.add("spline.Planes.resolved", 1)
			cp := omapClone(p)
			if pr, ok := refOfPlain(cp.mustGet("Parent")); !ok {
				links.add("plane.Parent null", 1)
			} else if rpart2(pr) == g {
				links.add("plane.Parent==spline", 1)
			} else {
				links.add("plane.Parent other", 1)
			}
			var ppts []any
			ql, _ := omapPop(cp, "Points").([]any)
			for _, q := range ql {
				ref, _ := refOfPlain(q)
				got := outPP[ref]
				if got != nil {
					links.add("plane.Points.resolved", 1)
					ppts = append(ppts, got)
				} else {
					links.add("plane.Points.unresolved", 1)
				}
			}
			if ppts == nil {
				ppts = []any{}
			}
			cp.set("points", ppts)
			planeRows = append(planeRows, cp)
		}
		decals := decalBySpline[g]
		if len(decals) > 0 {
			links.add("spline with a TerrainSplineDecal", 1)
		} else {
			links.add("spline without a TerrainSplineDecal", 1)
		}
		if decals == nil {
			decals = []any{}
		}
		if pts == nil {
			pts = []any{}
		}
		if planeRows == nil {
			planeRows = []any{}
		}
		o := om("guid", g)
		for k, key := range f.keys {
			o.set(key, f.vals[k])
		}
		o.set("decals", decals)
		o.set("points", pts)
		o.set("planes", planeRows)
		outSplines = append(outSplines, o)
		for _, d := range decals {
			mat, _ := d.(*omap).mustGet("material").(string)
			for _, p := range pts {
				pos := p.(*omap).mustGet("Position").([]any)
				rows = append(rows, splineRow{rpart2(rpart0(mat)), toF(pos[0]), toF(pos[2])})
			}
		}
	}
	if outSplines == nil {
		outSplines = []any{}
	}
	var tdata *omap = newOmap()
	for _, i := range terrainInst {
		if instType(i) == "Terrain.TerrainData" {
			tdata = dFields(i)
			break
		}
	}
	arr := func(k string) []any {
		l, _ := tdata.mustGet(k).([]any)
		if len(l) == 0 {
			return []any{}
		}
		return l
	}
	tfArrays := [2][]any{arr("TerrainSplines"), arr("ConvertedTerrainSplines")}
	tfEmpty := len(tfArrays[0]) == 0 && len(tfArrays[1]) == 0
	for _, s := range outSplines {
		so := s.(*omap)
		for _, p := range so.mustGet("points").([]any) {
			usedPoints[p.(*omap).mustGet("guid").(string)] = true
		}
		for _, p := range so.mustGet("planes").([]any) {
			po := p.(*omap)
			usedPlanes[po.mustGet("guid").(string)] = true
			for _, q := range po.mustGet("points").([]any) {
				usedPP[q.(*omap).mustGet("guid").(string)] = true
			}
		}
	}
	planeTypes := newOcount[string]()
	for _, i := range planes {
		planeTypes.add(pyKey(outPlanes[i.guid].mustGet("PlaneType")), 1)
	}
	var unlPlanes, unlPP []any
	var pg, qg []string
	for g := range outPlanes {
		if !usedPlanes[g] {
			pg = append(pg, g)
		}
	}
	for g := range outPP {
		if !usedPP[g] {
			qg = append(qg, g)
		}
	}
	sort.Strings(pg)
	sort.Strings(qg)
	for _, g := range pg {
		unlPlanes = append(unlPlanes, outPlanes[g])
	}
	for _, g := range qg {
		unlPP = append(unlPP, outPP[g])
	}
	if unlPlanes == nil {
		unlPlanes = []any{}
	}
	if unlPP == nil {
		unlPP = []any{}
	}
	note := fmt.Sprintf("%s%s.dbx TerrainData spline arrays are not both empty: see decals.json terrain_data", prefix, stem)
	if tfEmpty {
		note = fmt.Sprintf("Both arrays in %s%s.dbx TerrainData are empty; decals reach the splines through TerrainSplineDecal.Spline.", prefix, stem)
	}
	linkOut := newOmap()
	for _, k := range links.keys {
		linkOut.set(k, links.n[k])
	}
	ptOut := newOmap()
	for _, k := range planeTypes.keys {
		ptOut.set(k, planeTypes.n[k])
	}
	data := om("source", levelDBX,
		"counts", om("splines", len(splines), "planes", len(planes), "points", len(points), "plane_points", len(planePoints)),
		"linked", om("points", len(usedPoints), "planes", len(usedPlanes), "plane_points", len(usedPP)),
		"link_tests", linkOut, "plane_types", ptOut, "point_height_minus_terrain_m", tStats(heights, 3),
		"unlinked", om("note", "Exported in full. No Planes or Points array references these.", "planes", unlPlanes, "plane_points", unlPP),
		"terrain_data_spline_fields", om("TerrainSplines", tfArrays[0], "ConvertedTerrainSplines", tfArrays[1], "note", note),
		"splines", outSplines)
	return data, rows
}

// pyKey is the JSON object key Python writes for a dict key (None, bool, int, float, str).
func pyKey(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		return pyFloatStr(t)
	}
	return fmt.Sprint(v)
}

func afterLastDot(s string) string {
	if i := strings.LastIndex(s, "."); i >= 0 {
		return s[i+1:]
	}
	return s
}

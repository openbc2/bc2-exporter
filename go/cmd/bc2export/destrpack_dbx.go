package main

// Destruction pack port: scripts/lib/destruction-dbx.js (read-only extraction of the destruction data of one object blueprint dbx).
// Values of the export tree are converted like the JS conv(): nil, string, float64, []any, map[string]any ({"$ref": lower-case ref} / {"hex": ..} / objects).

import (
	"encoding/json"
	"sort"
	"strings"
)

var dpIntFields = map[string]bool{"PartComponentIndex1": true, "PartComponentIndex2": true, "PartComponentIndices": true, "EdgeModelIndex": true, "InstanceSetIndex": true, "LinkToHealthState": true, "From": true, "To": true, "NeighbourLinks": true, "Enumeration": true}

const dpPad = float64(-431602080)

func dpNums(a []cpNum) []any {
	out := make([]any, len(a))
	for i, v := range a {
		out[i] = float64(v)
	}
	return out
}

func dpConv(n *cpNode, name string) any {
	if n.Tag == "item" && n.Attrs["ref"] != "" {
		return map[string]any{"$ref": strings.ToLower(n.Attrs["ref"])}
	}
	if n.Float32 != nil && n.Children == nil {
		v := n.Float32
		if dpIntFields[name] {
			v = n.Int32
			if v == nil {
				cpFail("int field %s without int32", name)
			}
		}
		if len(v) == 1 {
			return float64(v[0])
		}
		return dpNums(v)
	}
	if n.Tag == "array" {
		out := make([]any, 0, len(n.Children))
		for _, c := range n.Children {
			out = append(out, dpConv(c, name))
		}
		return out
	}
	if n.Children != nil {
		o := map[string]any{}
		for _, c := range n.Children {
			if c.Tag == "item" {
				items, _ := o["items"].([]any)
				o["items"] = append(items, dpConv(c, name))
				continue
			}
			k, ok := c.Attrs["name"]
			if !ok {
				k = "undefined"
			}
			o[k] = dpConv(c, k)
		}
		return o
	}
	if n.Attrs["ref"] != "" && n.Attrs["name"] != "" {
		return map[string]any{"$ref": strings.ToLower(n.Attrs["ref"])}
	}
	if n.BytesHex != nil {
		return map[string]any{"hex": *n.BytesHex}
	}
	if n.Text != nil && *n.Text != "" {
		return *n.Text
	}
	if n.Int32 != nil {
		if len(n.Int32) == 1 {
			return float64(n.Int32[0])
		}
		return dpNums(n.Int32)
	}
	return nil
}

// dpInstances: the instances of a partition in document order (duplicate guid: last value, first position), by lower-case guid.
type dpInstances struct {
	all []map[string]any
	by  map[string]map[string]any
}

func dpParseTree(data []byte) *cpNode {
	var doc struct {
		Tree []*cpNode `json:"tree"`
	}
	if err := json.Unmarshal(data, &doc); err != nil || len(doc.Tree) == 0 {
		cpFail("dbx json: %v", err)
	}
	return doc.Tree[0]
}

func dpLoadInstances(data []byte) *dpInstances {
	part := dpParseTree(data)
	out := &dpInstances{by: map[string]map[string]any{}}
	pos := map[string]int{}
	for _, c := range part.Children {
		if c.Tag != "instance" {
			continue
		}
		if c.Children == nil {
			cpFail("instance without children")
		}
		o := dpConv(&cpNode{Children: c.Children}, "").(map[string]any)
		g := strings.ToLower(c.Attrs["guid"])
		o["$type"], o["$id"], o["$guid"] = c.Attrs["type"], c.Attrs["id"], g
		if i, ok := pos[g]; ok {
			out.all[i] = o
		} else {
			pos[g] = len(out.all)
			out.all = append(out.all, o)
		}
		out.by[g] = o
	}
	return out
}

func dpIsRef(v any) bool {
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	r, ok := m["$ref"].(string)
	return ok && r != "null"
}

func dpRefStr(v any) string { return v.(map[string]any)["$ref"].(string) }

// dpRefName is `path/name/guid` -> name (the second to last segment); "" when there is none.
func dpRefName(r string) string {
	s := strings.Split(r, "/")
	if len(s) < 2 {
		return ""
	}
	return s[len(s)-2]
}

// dpRefPath is the partition path of an external ref.
func dpRefPath(r string) string {
	s := strings.Split(r, "/")
	return strings.Join(s[:len(s)-1], "/")
}

func dpHex(v any) bool {
	m, ok := v.(map[string]any)
	return ok && m["hex"] == "01"
}

func dpTranslationOf(m any) [3]float64 {
	a, ok := m.([]any)
	if !ok || len(a) != 16 {
		return [3]float64{}
	}
	var t [3]float64
	for i := 0; i < 3; i++ {
		x, _ := a[12+i].(float64)
		if x != dpPad {
			t[i] = x
		}
	}
	return t
}

type dpState struct {
	health         any // float64 or dpUndefined
	mesh           string
	effects        []string
	effectRefs     []string
	explosion      any // DBX ref: local GUID or partition/GUID
	spawnedBanger  any
	loosePart      any
	loosePartArray any
}

type dpBPPart struct {
	index       int
	name        any // string or nil
	translation [3]float64
	flags       [5]bool // supported fragile loadBearing canTriggerCollapse canCollapse
	states      []dpState
}

type dpChild struct {
	blueprint string
	part      any
	transform []any
}

type dpEffComp struct {
	name, linkToHealth, probability any
	offset                          [3]float64
	effects, effectRefs             []string
}

type dpBP struct {
	blueprint     string
	parts         []dpBPPart
	viewerOrder   []int
	partLinks     [][2]any
	hasEdge       bool
	edgeTotal     int
	children      []dpChild
	effComps      []dpEffComp
	destroyRuin   any
	manyParts     any
	aboutToBe     any
	animation     any
}

func dpField(o map[string]any, k string) any {
	if v, ok := o[k]; ok {
		return v
	}
	return dpUndefined
}

func dpOrNull(v any) any {
	if dpIsNull(v) {
		return nil
	}
	return v
}

func dpRefList(v any) (names, paths []string) {
	a, _ := v.([]any)
	for _, r := range a {
		if dpIsRef(r) {
			s := dpRefStr(r)
			names = append(names, dpRefName(s))
			paths = append(paths, dpRefPath(s))
		}
	}
	return
}

func dpRefOrNull(v any) any {
	if dpIsRef(v) {
		if len(strings.Split(dpRefStr(v), "/")) < 2 {
			return dpUndefined // refName: slice(-2, -1)[0] of a one-segment ref
		}
		return dpRefName(dpRefStr(v))
	}
	return nil
}

func dpHasSuffix(o map[string]any, suf string) bool { return strings.HasSuffix(o["$type"].(string), suf) }

// dpExtractBlueprint is extractBlueprint(I); nil when there is no model entity.
func dpExtractBlueprint(I *dpInstances) *dpBP {
	var sm map[string]any
	for _, o := range I.all {
		if dpHasSuffix(o, "StaticModelEntityData") {
			sm = o
			break
		}
	}
	if sm == nil {
		for _, o := range I.all {
			if dpHasSuffix(o, "ModelEntityData") {
				sm = o
				break
			}
		}
	}
	if sm == nil {
		return nil
	}
	comps, ok := sm["Components"].([]any)
	if !ok {
		cpFail("blueprint without Components")
	}
	var partComps []map[string]any
	for _, r := range comps {
		c := I.by[dpRefStr(r)]
		if c != nil && dpHasSuffix(c, "PartComponentData") {
			partComps = append(partComps, c)
		}
	}
	bp := &dpBP{blueprint: dpMustString(sm["Name"], "blueprint Name")}
	for index, c := range partComps {
		p := dpBPPart{index: index, name: dpOrNull(dpField(c, "Name")), translation: dpTranslationOf(c["Transform"])}
		p.flags = [5]bool{dpHex(c["IsSupported"]), dpHex(c["IsFragile"]), dpHex(c["IsLoadBearing"]), dpHex(c["CanTriggerCollapse"]), dpHex(c["CanCollapse"])}
		hs, _ := c["HealthStates"].([]any)
		for _, r := range hs {
			s := I.by[dpRefStr(r)]
			if s == nil {
				cpFail("health state %s missing", dpRefStr(r))
			}
			st := dpState{health: dpField(s, "Health")}
			if m, ok := s["MeshName"].(string); ok {
				st.mesh = m
			}
			st.effects, st.effectRefs = dpRefList(s["Effects"])
			if dpIsRef(s["Explosion"]) {
				st.explosion = dpRefStr(s["Explosion"])
			}
			st.spawnedBanger, st.loosePart = dpRefOrNull(s["SpawnedBanger"]), dpRefOrNull(s["LoosePartPhysics"])
			if a, ok := s["LoosePartPhysicsArray"]; !ok || a == nil {
				st.loosePartArray = float64(0)
			} else if arr, ok := a.([]any); ok {
				st.loosePartArray = float64(len(arr))
			} else {
				st.loosePartArray = dpUndefined
			}
			p.states = append(p.states, st)
		}
		bp.parts = append(bp.parts, p)
	}
	fileRank := map[string]int{}
	rank := 0
	for _, o := range I.all {
		if dpHasSuffix(o, "PartComponentData") {
			fileRank[o["$guid"].(string)] = rank
			rank++
		}
	}
	idxOfGuid := map[string]int{}
	for i, c := range partComps {
		bp.viewerOrder = append(bp.viewerOrder, fileRank[c["$guid"].(string)])
		idxOfGuid[c["$guid"].(string)] = i
	}
	pl, _ := sm["PartLinks"].([]any)
	for _, r := range pl {
		l := I.by[dpRefStr(r)]
		bp.partLinks = append(bp.partLinks, [2]any{dpField(l, "PartComponentName1"), dpField(l, "PartComponentName2")})
	}
	for _, o := range I.all {
		if !dpHasSuffix(o, "EdgeModelInstances") {
			continue
		}
		bp.hasEdge = true
		for _, key := range []string{"Links", "MultiLinks"} {
			ls, _ := o[key].([]any)
			for _, l := range ls {
				inst, ok := l.(map[string]any)["Instances"].([]any)
				if !ok {
					cpFail("edge link without Instances")
				}
				bp.edgeTotal += len(inst)
			}
		}
		if _, ok := o["Meshes"].([]any); !ok {
			cpFail("edge instances without Meshes")
		}
		break
	}
	for _, o := range I.all {
		if o["$type"] != "Entity.ObjectSet" {
			continue
		}
		cs, _ := o["Connections"].([]any)
		for _, cv := range cs {
			c := cv.(map[string]any)
			var ch, part map[string]any
			if m, ok := c["FromData"].(map[string]any); ok {
				ch = I.by[dpRefOf(m)]
			}
			if m, ok := c["ToData"].(map[string]any); ok {
				part = I.by[dpRefOf(m)]
			}
			if ch == nil || part == nil {
				continue
			}
			ro, ok := ch["ReferencedObject"].(map[string]any)
			if !ok {
				continue
			}
			tr, _ := ch["Transform"].([]any)
			bp.children = append(bp.children, dpChild{blueprint: dpRefPath(dpRefOf(ro)), part: dpOrNull(dpField(part, "Name")), transform: tr})
		}
	}
	for _, o := range I.all {
		if !dpHasSuffix(o, "SpawnableEffectComponentData") {
			continue
		}
		e := dpEffComp{name: dpOrNull(dpField(o, "Name")), linkToHealth: dpField(o, "LinkToHealthState"), offset: dpTranslationOf(o["Transform"]), probability: dpField(o, "SpawnProbabilityFactor")}
		e.effects, e.effectRefs = dpRefList(o["Effects"])
		bp.effComps = append(bp.effComps, e)
	}
	bp.destroyRuin, bp.manyParts, bp.aboutToBe = dpNullDefault(sm["DestroyRuinPartPercentage"]), dpNullDefault(sm["ManyPartsDestroyedPercentage"]), dpNullDefault(sm["AboutToBeDestroyedTime"])
	bp.animation = dpRefOrNull(sm["Animation"])
	return bp
}

func dpRefOf(m map[string]any) string {
	s, _ := m["$ref"].(string)
	return s
}

func dpNullDefault(v any) any {
	if v == nil {
		return nil
	}
	return v
}

func dpMustString(v any, what string) string {
	s, ok := v.(string)
	if !ok {
		cpFail("%s is not a string", what)
	}
	return s
}

// dpEffectRefs: all external refs of an effect partition (emitters, sounds, others), each `name|path` sorted.
func dpEffectRefs(I *dpInstances) (emitters, sounds, others []string) {
	em, so, ot := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			if r, ok := x["$ref"].(string); ok && strings.Contains(r, "/") {
				seg := strings.Split(r, "/")
				key := seg[len(seg)-2] + "|" + strings.Join(seg[:len(seg)-2], "/")
				switch {
				case strings.HasPrefix(r, "sound/"):
					so[key] = true
				case strings.Contains(strings.ToLower(r), "emitter"):
					em[key] = true
				default:
					ot[key] = true
				}
				return
			}
			for _, e := range x {
				walk(e)
			}
		}
	}
	for _, o := range I.all {
		walk(o)
	}
	keys := func(m map[string]bool) []string {
		out := make([]string, 0, len(m))
		for k := range m {
			out = append(out, k)
		}
		sort.Slice(out, func(i, j int) bool { return cpCmp(out[i], out[j]) < 0 })
		return out
	}
	return keys(em), keys(so), keys(ot)
}

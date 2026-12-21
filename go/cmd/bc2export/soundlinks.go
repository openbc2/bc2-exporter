package main

// sound/links.json (export_sound.build_links): which sound templates, waves, entities and impulse responses a level object,
// sound area, voice-over or group member reaches through DBX references.
//
// One difference from the Python: it inserts the sound templates into its template table in the iteration order of a set of
// strings, which changes from run to run (hash randomisation). Here the order is sorted, so the "sound_templates" array of the
// file is deterministic; its content is the same.

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

func nowSeconds() float64 { return float64(time.Now().UnixNano()) / 1e9 }

type gRef struct {
	label *string
	part  string
	guid  string
}

type voEntry struct {
	hash  int64
	path  *string
	count int64
}

type gNode struct {
	typ   string
	hasTy bool
	refs  []gRef
	scal  map[string]any
}

type gPart struct {
	nodes   map[string]*gNode
	order   []string
	primary string
}

var gKeep = map[string]bool{"Name": true, "Loop": true, "NodeName": true, "BasePitch": true, "Team": true, "Radius": true, "HashedName": true,
	"Path": true, "WaveCount": true, "AreaType": true, "FadeWidth": true, "MinY": true, "Height": true}

type soundGraph struct {
	c     *soundCtx
	mu    sync.Mutex
	parts map[string]*gPart
}

func (g *soundGraph) load(partition string) *gPart {
	key := strings.ToLower(partition)
	g.mu.Lock()
	p, ok := g.parts[key]
	g.mu.Unlock()
	if ok {
		return p
	}
	p = &gPart{nodes: map[string]*gNode{}}
	if doc, err := g.c.loadDbx(key); err == nil {
		for _, tree := range doc.Tree {
			p.primary = strings.ToLower(tree.Attrs["primaryInstance"])
			for _, inst := range tree.Children {
				if inst.Tag != "instance" {
					continue
				}
				n := &gNode{scal: map[string]any{}}
				n.typ, n.hasTy = inst.Attrs["type"]
				scanNode(inst, &n.refs, n.scal, key)
				guid := strings.ToLower(inst.Attrs["guid"])
				if _, dup := p.nodes[guid]; !dup {
					p.order = append(p.order, guid)
				}
				p.nodes[guid] = n
			}
		}
	}
	g.mu.Lock()
	if q, ok := g.parts[key]; ok {
		p = q
	} else {
		g.parts[key] = p
	}
	g.mu.Unlock()
	return p
}

func (g *soundGraph) node(part, guid string) *gNode { return g.load(part).nodes[guid] }

func scanNode(node *sdNode, refs *[]gRef, scal map[string]any, part string) {
	for _, c := range node.Children {
		r := c.Attrs["ref"]
		name := c.Attrs["name"]
		if r != "" && r != "null" {
			var label *string
			if name != "" {
				label = &name
			} else if nn, ok := node.Attrs["name"]; ok {
				label = &nn
			}
			if i := strings.LastIndex(r, "/"); i >= 0 {
				*refs = append(*refs, gRef{label, strings.ToLower(r[:i]), strings.ToLower(r[i+1:])})
			} else {
				*refs = append(*refs, gRef{label, part, strings.ToLower(r)})
			}
		}
		if name == "Transform" && c.Float32 != nil && len(c.Float32) == 16 {
			scal["Transform"] = c.Float32
		} else if gKeep[name] && node.Tag == "instance" {
			if c.Text != nil && *c.Text != "" {
				scal[name] = *c.Text
			} else if c.Float32 != nil && c.Count != nil && *c.Count == 1 && len(c.Float32) > 0 {
				scal[name] = sdFloat(c.Float32[0])
			}
		}
		if name == "VoiceOverEntries" {
			var entries []voEntry
			for _, e := range c.Children {
				f := map[string]*sdNode{}
				for _, x := range e.Children {
					f[x.Attrs["name"]] = x
				}
				ve := voEntry{}
				if h := f["HashedName"]; h != nil && len(h.Int32) > 0 {
					ve.hash = h.Int32[0]
				}
				if p := f["Path"]; p != nil {
					ve.path = p.Text
				}
				if w := f["WaveCount"]; w != nil && len(w.Int32) > 0 {
					ve.count = w.Int32[0]
				}
				entries = append(entries, ve)
			}
			scal["VoiceOverEntries"] = entries
		}
		if len(c.Children) > 0 && (c.Tag == "array" || c.Tag == "complex" || c.Tag == "item" || c.Tag == "field") {
			scanNode(c, refs, scal, part)
		}
	}
}

// ---- helpers on the Python-ish values

func cleanVec(vals []any) []any {
	out := make([]any, len(vals))
	for i, v := range vals {
		if f, ok := v.(float64); ok {
			out[i] = cleanFloat9(f)
		} else {
			out[i] = v
		}
	}
	return out
}

func scalString(n *gNode, key string) (string, bool) {
	s, ok := n.scal[key].(string)
	return s, ok
}

func scalAny(n *gNode, key string) any {
	if v, ok := n.scal[key]; ok {
		return v
	}
	return nil
}

func nameOr(n *gNode, key, dflt string) string {
	switch v := n.scal[key].(type) {
	case string:
		return v
	case nil:
		return dflt
	default:
		return fmt.Sprint(v)
	}
}

func transformOf(n *gNode) []any {
	if t, ok := n.scal["Transform"].([]any); ok {
		return t
	}
	return nil
}

func fbHash(text string) int64 {
	h := uint32(5381)
	for _, ch := range text {
		h = (h*33 ^ uint32(ch))
	}
	return int64(int32(h))
}

func labelAny(l *string) any {
	if l == nil {
		return nil
	}
	return *l
}

func strAny(s string, ok bool) any {
	if !ok {
		return nil
	}
	return s
}

// ---- reach

type reachOut struct {
	templates map[[2]string]bool
	waves     map[string]any // name -> loop mode (nil or string)
	entities  map[string]any
	irs       map[string]bool
	truncated bool
}

func (g *soundGraph) reach(part, guid string, skip map[string]bool, followTemplate bool) *reachOut {
	const maxNodes = 200000
	seen := map[[2]string]bool{}
	stack := [][2]string{{part, guid}}
	out := &reachOut{templates: map[[2]string]bool{}, waves: map[string]any{}, entities: map[string]any{}, irs: map[string]bool{}}
	for len(stack) > 0 && len(seen) < maxNodes {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		p, gd := top[0], top[1]
		if seen[top] || (skip[p] && top != [2]string{part, guid}) {
			continue
		}
		seen[top] = true
		n := g.node(p, gd)
		if n == nil {
			continue
		}
		t := n.typ
		if t == "Audio.SoundEntityData" {
			if tr := transformOf(n); tr != nil {
				out.entities[p+"/"+gd] = cleanVec(tr[12:15])
			} else {
				out.entities[p+"/"+gd] = nil
			}
		}
		if t == "Audio.SoundTemplate" && !followTemplate {
			out.templates[top] = true
			continue
		}
		if t == "Audio.WaveAsset" {
			k := nameOr(n, "Name", p)
			if _, ok := out.waves[k]; !ok {
				out.waves[k] = nil
			}
			continue
		}
		if t == "Audio.IrAsset" {
			out.irs[nameOr(n, "Name", p)] = true
			continue
		}
		if t == "Audio.SamplerWaveMapEntry" {
			for _, r := range n.refs {
				w := g.node(r.part, r.guid)
				if w != nil && w.typ == "Audio.WaveAsset" {
					out.waves[nameOr(w, "Name", r.part)] = scalAny(n, "Loop")
				}
			}
		}
		for _, r := range n.refs {
			stack = append(stack, [2]string{r.part, r.guid})
		}
	}
	out.truncated = len(stack) > 0
	return out
}

// ---- tree dump of a level instance (sound-area shapes)

func treeDump(n *sdNode) map[string]any {
	out := map[string]any{}
	for _, c := range n.Children {
		name := c.Attrs["name"]
		if name == "" {
			name = c.Tag
		}
		var v any
		switch {
		case c.Attrs["ref"] != "":
			v = c.Attrs["ref"]
		case len(c.Children) > 0:
			if c.Tag != "array" {
				v = treeDump(c)
			} else {
				list := make([]any, 0, len(c.Children))
				for _, x := range c.Children {
					switch {
					case len(x.Children) > 0:
						list = append(list, treeDump(x))
					case x.Attrs["ref"] != "":
						list = append(list, x.Attrs["ref"])
					case x.Float32 != nil:
						list = append(list, x.Float32)
					default:
						list = append(list, nil)
					}
				}
				v = list
			}
		case c.Float32 != nil:
			vec := cleanVec(c.Float32)
			if len(vec) > 1 || len(vec) == 0 {
				v = vec
			} else {
				v = vec[0]
			}
		case c.BytesHex != nil:
			v = *c.BytesHex
		default:
			if c.Text != nil {
				v = *c.Text
			} else {
				v = ""
			}
		}
		out[name] = v
	}
	return out
}

// ---- build

func anyOmaps(l []*omap) []any {
	out := make([]any, len(l))
	for i, o := range l {
		out[i] = o
	}
	return out
}

type gSummary struct {
	templates []string
	waves     []*omap
	entities  []*omap
	irs       []string
	truncated bool
}

func (s *gSummary) hasSound() bool {
	return len(s.templates) > 0 || len(s.waves) > 0 || len(s.irs) > 0 || len(s.entities) > 0
}

func (s *gSummary) addTo(o *omap) {
	o.set("sound_templates", s.templates)
	o.set("direct_waves", anyOmaps(s.waves))
	o.set("sound_entities", anyOmaps(s.entities))
	o.set("impulse_responses", s.irs)
	o.set("truncated", s.truncated)
}

func sortedStrKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (c *soundCtx) buildLinks(rows []*omap) (*omap, error) {
	t0 := nowSeconds()
	g := &soundGraph{c: c, parts: map[string]*gPart{}}
	levelPart := strings.ToLower("Levels/" + c.m.Level)
	levelDoc, err := c.loadDbx("Levels/" + c.m.Level)
	if err != nil {
		return nil, err
	}
	levelInsts := map[string]*sdNode{}
	for _, i := range levelDoc.Tree[0].Children {
		if i.Tag == "instance" {
			levelInsts[strings.ToLower(i.Attrs["guid"])] = i
		}
	}
	lvl := g.load(levelPart)
	// the closure partitions, loaded in parallel (the graph caches them)
	var reachedList []string
	cb, err := os.ReadFile(c.out + "/_status/closure.json")
	if err != nil {
		return nil, err
	}
	var closure struct {
		Reached []string `json:"reached"`
	}
	if err := json.Unmarshal(cb, &closure); err != nil {
		return nil, err
	}
	reachedList = closure.Reached
	{
		var wg sync.WaitGroup
		ch := make(chan string)
		for k := 0; k < runtime.NumCPU(); k++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for p := range ch {
					g.load(p)
				}
			}()
		}
		for _, p := range reachedList {
			ch <- p
		}
		close(ch)
		wg.Wait()
	}
	skip := map[string]bool{levelPart: true}

	indexRows := map[string]*omap{}
	for _, r := range rows {
		gp, _ := r.get("game_path")
		indexRows[strings.ToLower(gp.(string))] = r
	}

	waveRow := func(name string, loop any) *omap {
		path := name + ".res"
		var wav any
		if r := indexRows[strings.ToLower(path)]; r != nil {
			if v, ok := r.get("wav"); ok {
				wav = v
			}
		}
		return om("wave", path, "wav", wav, "loop_mode", loop, "in_store", c.store.has(path))
	}

	templates := map[string]*omap{}
	var templateKeys []string
	templateID := func(part, guid string) string {
		key := part + "/" + guid
		if _, ok := templates[key]; !ok {
			n := g.node(part, guid)
			sub := g.reach(part, guid, skip, true)
			var nm any
			if n != nil {
				nm = scalAny(n, "Name")
			}
			var waves []any
			for _, w := range sortedStrKeys(sub.waves) {
				waves = append(waves, waveRow(w, sub.waves[w]))
			}
			templates[key] = om("template", key, "name", nm, "waves", waves, "irs", sortedStrKeys(sub.irs))
			templateKeys = append(templateKeys, key)
		}
		return key
	}
	summarise := func(part, guid string) *gSummary {
		r := g.reach(part, guid, skip, false)
		s := &gSummary{truncated: r.truncated}
		var tk [][2]string
		for t := range r.templates {
			tk = append(tk, t)
		}
		sort.Slice(tk, func(i, j int) bool {
			if tk[i][0] != tk[j][0] {
				return tk[i][0] < tk[j][0]
			}
			return tk[i][1] < tk[j][1]
		})
		var ids []string
		for _, t := range tk {
			ids = append(ids, templateID(t[0], t[1]))
		}
		sort.Strings(ids)
		s.templates = ids
		for _, w := range sortedStrKeys(r.waves) {
			s.waves = append(s.waves, waveRow(w, r.waves[w]))
		}
		for _, e := range sortedStrKeys(r.entities) {
			s.entities = append(s.entities, om("entity", e, "local_translation", r.entities[e]))
		}
		s.irs = sortedStrKeys(r.irs)
		return s
	}
	memo := map[[2]string]*gSummary{}
	memoSummary := func(part, guid string) *gSummary {
		k := [2]string{part, guid}
		if s, ok := memo[k]; ok {
			return s
		}
		s := summarise(part, guid)
		memo[k] = s
		return s
	}

	var links []any
	// voice-over tree
	voTable := map[int64]voEntry{}
	for _, p := range []string{"sound/vo/vo_en", "sound/vo/vo_common"} {
		gp := g.load(p)
		for _, guid := range gp.order {
			if es, ok := gp.nodes[guid].scal["VoiceOverEntries"].([]voEntry); ok {
				for _, e := range es {
					voTable[e.hash] = e
				}
			}
		}
	}
	voStats := newCounterMap()
	var dialogWaves func(part, guid string, depth int) []any
	dialogWaves = func(part, guid string, depth int) []any {
		n := g.node(part, guid)
		if n == nil || n.typ != "Audio.DialogLineNode" {
			voStats.add("not_dialog_node")
			return nil
		}
		name := nameOr(n, "NodeName", "")
		var found []any
		entry, ok := voTable[fbHash(strings.ToLower(name))]
		if !ok {
			entry, ok = voTable[fbHash(name)]
		}
		if ok {
			voStats.add("node_hash_found")
			path := ""
			if entry.path != nil {
				path = *entry.path
			}
			for k := int64(1); k <= entry.count; k++ {
				base := fmt.Sprintf("%s%s_%02d_wave", path, name, k)
				found = append(found, waveRow(base, nil))
				if c.store.has(base + ".res") {
					voStats.add("wave_in_store")
				} else {
					voStats.add("wave_name_not_in_store")
				}
			}
		} else {
			voStats.add("node_hash_missing")
		}
		for _, r := range n.refs {
			if depth < 8 {
				if m := g.node(r.part, r.guid); m != nil && m.typ == "Audio.DialogLineNode" {
					found = append(found, dialogWaves(r.part, r.guid, depth+1)...)
				}
			}
		}
		return found
	}
	translation := func(n *gNode) any {
		if tr := transformOf(n); tr != nil {
			return cleanVec(tr[12:15])
		}
		return nil
	}
	polygon := func(start string) *omap {
		var pts []any
		cur := start
		seen := map[string]bool{}
		var height any
		for {
			inst, ok := levelInsts[cur]
			if !ok || seen[cur] {
				break
			}
			seen[cur] = true
			data := treeDump(inst)
			if tr, ok := data["Transform"].([]any); ok && len(tr) >= 15 {
				pts = append(pts, tr[12:15])
			}
			if h, ok := data["Height"]; ok {
				height = h
			}
			next := ""
			if v, ok := data["Next"]; ok {
				next = strings.ToLower(fmt.Sprint(v))
			}
			cur = next
		}
		_, resolved := levelInsts[start]
		return om("start", start, "resolved", resolved, "closed", cur == start, "height", height, "points", pts)
	}

	done := map[string]bool{}
	var levelDataGuid string
	var levelData *gNode
	for _, guid := range lvl.order {
		n := lvl.nodes[guid]
		t := n.typ
		src := om("partition", levelPart, "guid", guid, "type", strAny(n.typ, n.hasTy), "name", scalAny(n, "Name"))
		switch t {
		case "GameSharedResources.LevelData":
			levelDataGuid, levelData = guid, n
		case "GameSharedResources.SoundAreaEntityData":
			inst := levelInsts[guid]
			shapes := newOmap()
			for _, field := range inst.Children {
				fname := field.Attrs["name"]
				if fname == "Geometry" || fname == "OuterGeometry" {
					var polys []any
					for _, it := range field.Children {
						polys = append(polys, polygon(strings.ToLower(it.Attrs["ref"])))
					}
					shapes.set(fname, polys)
				}
			}
			s := summarise(levelPart, guid)
			o := om("kind", "sound_area", "source", src, "position", translation(n),
				"fields", om("AreaType", scalAny(n, "AreaType"), "FadeWidth", scalAny(n, "FadeWidth"), "MinY", scalAny(n, "MinY"), "Height", scalAny(n, "Height")),
				"shape", shapes)
			s.addTo(o)
			links = append(links, o)
			done[guid] = true
		case "GameSharedResources.VoiceOverEntityData":
			var waves []any
			nodes := []string{}
			for _, r := range n.refs {
				line := g.node(r.part, r.guid)
				if line != nil && line.typ == "GameSharedResources.VoiceOverLineAsset" {
					for _, r2 := range line.refs {
						if r2.label != nil && *r2.label == "DialogLineNode" {
							nodes = append(nodes, r2.part+"/"+r2.guid)
							waves = append(waves, dialogWaves(r2.part, r2.guid, 0)...)
						}
					}
				}
			}
			links = append(links, om("kind", "voice_over", "source", src, "position", translation(n), "team", scalAny(n, "Team"),
				"radius", scalAny(n, "Radius"), "dialog_nodes", nodes, "waves", waves,
				"wave_link", "VoiceOverTree entry: FB hash of NodeName -> Path, WaveCount"))
			done[guid] = true
		case "GameSharedResources.VoiceOverLineAsset":
			done[guid] = true
		}
	}
	if levelData != nil {
		guid, n := levelDataGuid, levelData
		for _, r := range n.refs {
			src := om("partition", levelPart, "guid", guid, "type", n.typ, "field", labelAny(r.label), "target", r.part+"/"+r.guid)
			target := g.node(r.part, r.guid)
			targetType := func() any {
				if target != nil {
					return strAny(target.typ, target.hasTy)
				}
				return nil
			}
			f := ""
			if r.label != nil {
				f = *r.label
			}
			switch f {
			case "AmbientSounds":
				o := om("kind", "level_ambient", "source", src)
				summarise(r.part, r.guid).addTo(o)
				links = append(links, o)
			case "ReverbSettings":
				o := om("kind", "level_reverb", "source", src, "target_type", targetType())
				summarise(r.part, r.guid).addTo(o)
				links = append(links, o)
			case "SoundStates":
				o := om("kind", "level_sound_states", "source", src, "target_type", targetType())
				summarise(r.part, r.guid).addTo(o)
				links = append(links, o)
			case "VoiceOvers":
				links = append(links, om("kind", "level_vo_asset", "source", src, "target_type", targetType()))
			case "VoiceOverLines":
				var dn any
				if target != nil {
					if s, ok := scalString(target, "NodeName"); ok {
						dn = s
					}
				}
				links = append(links, om("kind", "level_vo_line", "source", src, "waves", dialogWaves(r.part, r.guid, 0), "dialog_node", dn,
					"wave_link", "VoiceOverTree entry: FB hash of NodeName -> Path, WaveCount"))
			}
		}
	}

	// everything else in the level with a transform
	for _, guid := range lvl.order {
		n := lvl.nodes[guid]
		if done[guid] || n.typ == "GameSharedResources.LevelData" {
			continue
		}
		tr := transformOf(n)
		if tr == nil {
			continue
		}
		src := om("partition", levelPart, "guid", guid, "type", strAny(n.typ, n.hasTy), "name", scalAny(n, "Name"))
		var via []any
		tmpl := map[string]bool{}
		irs := map[string]bool{}
		var waveKeys, entKeys []string
		waveMap := map[string]*omap{}
		entMap := map[string]*omap{}
		found := false
		for _, r := range n.refs {
			s := memoSummary(r.part, r.guid)
			if !s.hasSound() {
				continue
			}
			found = true
			via = append(via, om("field", labelAny(r.label), "target", r.part+"/"+r.guid))
			for _, t := range s.templates {
				tmpl[t] = true
			}
			for _, i := range s.irs {
				irs[i] = true
			}
			for _, w := range s.waves {
				k, _ := w.get("wave")
				if _, ok := waveMap[k.(string)]; !ok {
					waveKeys = append(waveKeys, k.(string))
				}
				waveMap[k.(string)] = w
			}
			for _, e := range s.entities {
				k, _ := e.get("entity")
				if _, ok := entMap[k.(string)]; !ok {
					entKeys = append(entKeys, k.(string))
				}
				entMap[k.(string)] = e
			}
		}
		if found {
			kind := "level_entity"
			if n.typ == "Entity.ReferenceObjectData" {
				kind = "placed_object"
			}
			var ws, es []*omap
			for _, k := range waveKeys {
				ws = append(ws, waveMap[k])
			}
			for _, k := range entKeys {
				es = append(es, entMap[k])
			}
			links = append(links, om("kind", kind, "source", src, "position", cleanVec(tr[12:15]), "via", via,
				"sound_templates", sortedStrKeys(tmpl), "direct_waves", anyOmaps(ws), "sound_entities", anyOmaps(es), "impulse_responses", sortedStrKeys(irs)))
		}
	}

	// static-model-group members
	nc, err := newCtx(c.game, c.m.Name, c.out)
	if err != nil {
		return nil, err
	}
	lc := &lctx{s: nc.st, docs: map[string]*ldoc{}}
	levelLDoc, err := lc.doc("Levels/" + c.m.Level + ".dbx")
	if err != nil {
		return nil, err
	}
	_, prow, _, _, err := lc.loadPlacements(levelLDoc)
	if err != nil {
		return nil, err
	}
	for _, row := range prow {
		if row.source == "reference" || row.blueprint == nil || *row.blueprint == "" {
			continue
		}
		part := strings.ToLower(*row.blueprint)
		gp := g.load(part)
		if gp.primary == "" {
			continue
		}
		s := memoSummary(part, gp.primary)
		if !s.hasSound() {
			continue
		}
		var ty any
		if nd := gp.nodes[gp.primary]; nd != nil {
			ty = strAny(nd.typ, nd.hasTy)
		}
		m := make([]any, 3)
		for i := range m {
			m[i] = row.m[12+i]
		}
		o := om("kind", "placed_group_member", "source", om("partition", part, "guid", gp.primary, "type", ty, "name", row.name),
			"position", cleanVec(m), "via", []any{om("field", "MemberType", "target", part+"/"+gp.primary)},
			"sound_templates", s.templates, "direct_waves", anyOmaps(s.waves), "sound_entities", anyOmaps(s.entities), "impulse_responses", s.irs)
		links = append(links, o)
	}

	// every sound template in the closure
	for _, p := range reachedList {
		gp := g.load(p)
		for _, guid := range gp.order {
			if gp.nodes[guid].typ == "Audio.SoundTemplate" {
				templateID(strings.ToLower(p), guid)
			}
		}
	}

	// loop mode per wave
	modes := map[string]map[string]bool{}
	for _, tk := range templateKeys {
		ws, _ := templates[tk].get("waves")
		for _, w := range ws.([]any) {
			wo := w.(*omap)
			lm, _ := wo.get("loop_mode")
			if s, ok := lm.(string); ok && s != "" {
				wv, _ := wo.get("wave")
				k := strings.ToLower(wv.(string))
				if modes[k] == nil {
					modes[k] = map[string]bool{}
				}
				modes[k][s] = true
			}
		}
	}
	for k, r := range indexRows {
		if m, ok := modes[k]; ok {
			r.set("dbx_loop_modes", sortedStrKeys(m))
		}
	}

	totals := newCounterMap()
	for _, l := range links {
		k, _ := l.(*omap).get("kind")
		totals.add(k.(string))
	}
	totals.add("sound_template")
	tm := totals.omap()
	tm.set("sound_template", len(templates))
	tkeys := append([]string(nil), tm.keys...)
	sort.Strings(tkeys)
	sortedTotals := newOmap()
	for _, k := range tkeys {
		v, _ := tm.get(k)
		sortedTotals.set(k, v)
	}
	var tl []any
	for _, k := range templateKeys {
		tl = append(tl, templates[k])
	}
	data := om("totals", sortedTotals, "voice_over_resolution", voStats.omap(),
		"note", "Every link follows DBX references, except wave names of voice-over lines, which follow VoiceOverTree hash entries. "+
			"position is the translation (m[12:15]) of the level instance or group member; local_translation of a sound entity is its own Transform and is not composed with position.",
		"links", links, "sound_templates", tl)
	fmt.Printf("[links] %s vo=%s in %.0fs\n", pyDump(sortedTotals, false), pyDump(voStats.omap(), false), nowSeconds()-t0)
	return data, nil
}

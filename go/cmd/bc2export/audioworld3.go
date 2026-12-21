package main

// The placed sound effects of a level for the world-sounds pack: the part of export_sound.build_links that stage 2 of build_sounds.py reads
// (kind level_entity of a GameEffectEntityData: position + the sound templates its references reach). soundlinks.go does the whole of build_links,
// but from the files of an export folder; this one loads the partitions from the archives (a.dbxFile) and reuses scanNode / gNode / gPart.

import (
	"sort"
	"strings"
	"sync"
)

type wsGraph struct {
	a     *audioCtx
	mu    sync.Mutex
	parts map[string]*gPart
}

func (g *wsGraph) load(partition string) *gPart {
	key := strings.ToLower(partition)
	g.mu.Lock()
	p, ok := g.parts[key]
	g.mu.Unlock()
	if ok {
		return p
	}
	p = &gPart{nodes: map[string]*gNode{}}
	name := key
	if !strings.HasSuffix(name, ".dbx") {
		name += ".dbx"
	}
	if _, doc, err := g.a.dbxFile(name); err == nil {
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
	g.parts[key] = p
	g.mu.Unlock()
	return p
}

func (g *wsGraph) node(part, guid string) *gNode { return g.load(part).nodes[guid] }

// templates is reach(part, guid, skip, followTemplate=False).templates: the sound templates reachable from a node, not looking inside a template.
func (g *wsGraph) templates(part, guid string, skip map[string]bool) map[[2]string]bool {
	const maxNodes = 200000
	seen := map[[2]string]bool{}
	stack := [][2]string{{part, guid}}
	out := map[[2]string]bool{}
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
		switch n.typ {
		case "Audio.SoundTemplate":
			out[top] = true
			continue
		case "Audio.WaveAsset", "Audio.IrAsset":
			continue
		}
		for _, r := range n.refs {
			stack = append(stack, [2]string{r.part, r.guid})
		}
	}
	return out
}

type wsFire struct {
	template string // part/guid of the fire_rumble template
	position []any
}

// placedFires lists the GameEffectEntityData of the level whose first (sorted) reachable sound template is a fire_rumble, in level order.
func (w *wsRun) placedFires(levelPart string) []wsFire {
	g := &wsGraph{a: w.a, parts: map[string]*gPart{}}
	lvl := g.load(levelPart)
	skip := map[string]bool{levelPart: true}
	memo := map[[2]string]map[[2]string]bool{}
	var out []wsFire
	for _, guid := range lvl.order {
		n := lvl.nodes[guid]
		if !strings.HasSuffix(n.typ, "GameEffectEntityData") {
			continue
		}
		tr := transformOf(n)
		if tr == nil {
			continue
		}
		set := map[string]bool{}
		for _, r := range n.refs {
			k := [2]string{r.part, r.guid}
			t, ok := memo[k]
			if !ok {
				t = g.templates(r.part, r.guid, skip)
				memo[k] = t
			}
			for id := range t {
				set[id[0]+"/"+id[1]] = true
			}
		}
		var ids []string
		for id := range set {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		if len(ids) == 0 || wsSecondLast(ids[0]) != "fire_rumble" {
			continue
		}
		pos := []any{}
		for _, x := range cleanVec(tr[12:15]) {
			pos = append(pos, pyRound(x.(float64), 2))
		}
		out = append(out, wsFire{ids[0], pos})
	}
	return out
}

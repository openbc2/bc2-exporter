package main

// The ambient-fx pack (port of scripts/build-ambient-fx.js): <out>/arica/ambient-fx/{effects.json, placements.json} +
// <out>/arica/PROVENANCE-ambient-fx.md. The always-on AMBIENT particle effects the level file places (sand mist, the ship's smoke
// pillar, fires / smoke columns of wrecks), projected like common/explosion-fx/effects.json (b2Emitter + the entityTransform of
// every emitter), and the placements. The level instances come straight from the Levels/<level>.dbx of the game archives (the
// level step's instance rows, built in memory with lInstanceRow), no level.json on disk. Arica only.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "ambient-fx", dir: "<map>/ambient-fx", build: buildAmbientFx, extra: []string{"arica/PROVENANCE-ambient-fx.md"}})
}

var (
	amPrefixes = []string{"fx/ambient/levelspecific/mp06/", "fx/ambient/generic/trash/"}
	amGuid     = regexp.MustCompile(`/([0-9a-f-]{36})$`)
)

// amLevelDoc is the parsed Levels/<L>.dbx as the level step reads it.
func (a *audioCtx) amLevelDoc() (*ldoc, error) {
	js, _, err := a.dbxFile("Levels/" + a.sc.m.Level + ".dbx")
	if err != nil {
		return nil, err
	}
	d := &ldoc{}
	if err := json.Unmarshal(js, d); err != nil {
		return nil, err
	}
	d.byGUID = map[string]*lnode{}
	for _, part := range d.Tree {
		for _, ch := range part.Children {
			if ch.Tag == "instance" {
				d.insts = append(d.insts, ch)
				d.byGUID[strings.ToLower(ch.Attrs["guid"])] = ch
			}
		}
	}
	return d, nil
}

func amRefOf(inst *lnode) (string, bool) {
	switch inst.Attrs["type"] {
	case "GameSharedResources.GameEffectEntityData":
		return lRef(inst, "Effect")
	case "Entity.ReferenceObjectData":
		return lRef(inst, "ReferencedObject")
	}
	return "", false
}

func amBytes(n *lnode, name string) (string, bool) {
	f := lField(n, name)
	if f == nil || f.BytesHex == nil {
		return "", false
	}
	return *f.BytesHex, true
}

// amStarted is startedOf(level): the guids of the entities a Start event reaches from an auto-triggered DelayTrigger.
func amStarted(d *ldoc) map[string]bool {
	type edge struct{ t, e string }
	out := map[string][]edge{}
	low := strings.ToLower
	for _, inst := range d.insts {
		if inst.Attrs["type"] == "GameSharedResources.LevelData" {
			for _, c := range lField(inst, "EventConnections").children() {
				s, _ := lRef(c, "Source")
				t, _ := lRef(c, "Target")
				ev, _ := lText(lField(c, "TargetEvent"), "Name")
				out[low(s)] = append(out[low(s)], edge{low(t), ev})
			}
			break
		}
	}
	for _, i := range d.insts {
		if i.Attrs["type"] != "Entity.SequenceData" {
			continue
		}
		for _, e := range lField(i, "Events").children() {
			t, _ := lRef(e, "Target")
			ev, _ := lText(lField(e, "Event"), "Name")
			out[low(i.Attrs["guid"])] = append(out[low(i.Attrs["guid"])], edge{low(t), ev})
		}
	}
	var queue []string
	for _, i := range d.insts {
		if i.Attrs["type"] != "GameSharedResources.DelayTriggerEntityData" {
			continue
		}
		if b, _ := amBytes(i, "AutoTriggerEvent"); b != "01" {
			continue
		}
		if b, ok := amBytes(i, "Enabled"); ok && b == "00" {
			continue
		}
		queue = append(queue, low(i.Attrs["guid"]))
	}
	live := map[string]bool{}
	for _, q := range queue {
		live[q] = true
	}
	started := map[string]bool{}
	for len(queue) > 0 {
		g := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for _, ed := range out[g] {
			if ed.e == "Start" {
				started[ed.t] = true
			}
			if !live[ed.t] {
				live[ed.t] = true
				queue = append(queue, ed.t)
			}
		}
	}
	return started
}

func (n *lnode) children() []*lnode {
	if n == nil {
		return nil
	}
	return n.Children
}

type amPlacement struct {
	effect, name, guid, refGuid, via string
	position, basis                  []any
	multiplier                       any
}

// compact is JSON.stringify(v) without indentation for omaps, lists, strings and numbers.
func amCompact(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case string:
		return jsStr(x)
	case int:
		return strconv.Itoa(x)
	case float64:
		return jsNum(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = amCompact(e)
		}
		return "[" + strings.Join(parts, ",") + "]"
	case *omap:
		parts := make([]string, len(x.keys))
		for i, k := range x.keys {
			parts[i] = jsStr(k) + ":" + amCompact(x.vals[i])
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	panic(fmt.Sprintf("amCompact: %T", v))
}

func buildAmbientFx(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	if a.mapID != "arica" {
		return nil, fmt.Errorf("ambient-fx is built for arica only")
	}
	d, e := a.amLevelDoc()
	if e != nil {
		return nil, e
	}
	started := amStarted(d)
	hasPrefix := func(path string) bool {
		for _, p := range amPrefixes {
			if strings.HasPrefix(path, p) {
				return true
			}
		}
		return false
	}
	var placements []amPlacement
	byEffect := map[string]string{}
	for _, inst := range d.insts {
		ref, ok := amRefOf(inst)
		if !ok {
			continue
		}
		low := strings.ToLower(ref)
		path := amGuid.ReplaceAllString(low, "")
		if hasPrefix(path) {
			byEffect[path[strings.LastIndex(path, "/")+1:]] = path
		}
		if !strings.HasPrefix(low, "fx/ambient/") || !hasPrefix(path) {
			continue
		}
		isEffect := inst.Attrs["type"] == "GameSharedResources.GameEffectEntityData"
		if isEffect {
			if b, _ := amBytes(inst, "Enabled"); b != "01" {
				continue
			}
			if !started[strings.ToLower(inst.Attrs["guid"])] {
				continue
			}
		}
		t := lMatrix(inst)
		if t == nil {
			continue
		}
		ct := make([]float64, 16)
		okT := true
		for i := range ct {
			c, _ := cleanFloat(float32(t[i])).(float64)
			ct[i] = c
			if (i%4 != 3) && (c == -431602080 || cleanFloat(float32(t[i])) != any(c)) {
				okT = false
			}
		}
		if !okT {
			continue
		}
		name := ""
		if n, ok := lText(inst, "Name"); ok {
			name = n
		}
		var mult any = 1
		if f := lField(inst, "Multiplier"); f != nil && f.BeHex != nil && f.Width == 4 && f.Count == 1 {
			if v := lFloats(f); len(v) == 1 {
				if c, ok := cleanFloat(float32(v[0])).(float64); ok {
					mult = r6(c)
				}
			}
		}
		r := func(idx ...int) []any {
			out := make([]any, len(idx))
			for i, k := range idx {
				out[i] = r6(ct[k])
			}
			return out
		}
		p := amPlacement{effect: path[strings.LastIndex(path, "/")+1:], name: name, position: r(12, 13, 14), basis: r(0, 1, 2, 4, 5, 6, 8, 9, 10),
			multiplier: mult, guid: inst.Attrs["guid"], via: "effect"}
		if m := amGuid.FindStringSubmatch(low); m != nil {
			p.refGuid = m[1]
		}
		if inst.Attrs["type"] == "Entity.ReferenceObjectData" {
			p.via = "reference"
		}
		placements = append(placements, p)
	}
	var keys []string
	for k := range byEffect {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	effects := om()
	for _, key := range keys {
		path := byEffect[key]
		rec := a.sc.store.index[path+".dbx"]
		if rec == nil {
			return nil, fmt.Errorf("dbx file %s.dbx missing", path)
		}
		source := "dbx/" + rec.e.Name + ".json"
		_, doc, e := a.dbxFile(path + ".dbx")
		if e != nil {
			return nil, e
		}
		by := newDbxView(doc)
		assets := by.ofType("Entity.EffectAsset")
		if len(assets) == 0 || strings.ToLower(sdText(sdFields(assets[0])["Name"])) != path {
			return nil, fmt.Errorf("dbx: %s is not %s", source, path)
		}
		asset := assets[0]
		root := by.must(rkRef(sdFields(asset)["Object"]))
		skippedComps, skippedEm, emitters := []any{}, []any{}, []any{}
		var ents []*sdNode
		for _, r := range sdRefList(sdFields(root)["Components"]) {
			c := by.by[strings.ToLower(r)]
			switch {
			case c == nil:
				skippedComps = append(skippedComps, nil)
			case c.Attrs["type"] == "Emitter.EmitterEntityData":
				ents = append(ents, c)
			default:
				skippedComps = append(skippedComps, c.Attrs["type"])
			}
		}
		for _, en := range ents {
			em, e := a.b2Emitter(en)
			if e != nil {
				parts := strings.Split(sdRefOf(sdFields(en)["Emitter"]), "/")
				skippedEm = append(skippedEm, parts[len(parts)-2]+": "+e.Error())
				continue
			}
			tpl, _ := em.get("template")
			if et, _ := tpl.(*omap).get("emittableType"); et == "ParticleMesh" {
				nm, _ := em.get("name")
				skippedEm = append(skippedEm, nm.(string)+": ParticleMesh")
				continue
			}
			em.set("entityTransform", rkTransform(en))
			emitters = append(emitters, em)
		}
		guid := asset.Attrs["guid"]
		for _, p := range placements {
			if p.effect == key && p.refGuid != "" && !strings.EqualFold(p.refGuid, guid) {
				return nil, fmt.Errorf("placement %s: ref guid %s is not the EffectAsset %s of %s", p.guid, p.refGuid, guid, key)
			}
		}
		if len(emitters) == 0 {
			continue
		}
		effects.set(key, om("name", sdText(sdFields(asset)["Name"]), "assetGuid", guid, "source", source, "maxInstanceCount", rkInt(sdFields(root)["MaxInstanceCount"]),
			"skippedComponents", skippedComps, "skippedEmitters", skippedEm, "emitters", emitters))
	}
	var kept []any
	counts := map[string]int{}
	for _, p := range placements {
		if effects.has(p.effect) {
			kept = append(kept, om("effect", p.effect, "name", p.name, "position", p.position, "basis", p.basis, "multiplier", p.multiplier, "guid", p.guid, "via", p.via))
			counts[p.effect]++
		}
	}
	if kept == nil {
		kept = []any{}
	}
	notes := "AMB1: ambient (always-on) effects of the level. Same format as data/common/explosion-fx/effects.json (values copied from the dbx) + per emitter `entityTransform` (right / up / forward / translation rows of the emitter inside the effect). ParticleMesh emitters and sound components skipped."
	fxBuf := []byte(jsStringify(om("version", 1, "notes", notes, "effects", effects), 1) + "\n")
	plBuf := []byte(amCompact(kept) + "\n")
	var lines []string
	for i, k := range effects.keys {
		fx := effects.vals[i].(*omap)
		em, _ := fx.get("emitters")
		sk, _ := fx.get("skippedEmitters")
		lines = append(lines, fmt.Sprintf("| %s | %d | %d | %d |", k, counts[k], len(em.([]any)), len(sk.([]any))))
	}
	prov := bt(fmt.Sprintf(`# ambient-fx provenance (§bc2export audio --only ambient-fx§)

Why: the original level places always-on ambient particle effects (sand mist, the ship's smoke pillar, fires / smoke of wrecks) that we drew none of. Inputs are read from the game archives: the §Levels/MP_006CQ§ instances (GameEffectEntityData with Enabled 01, ReferenceObjectData naming the EffectAsset), §dbx/FX/Ambient/**§, §dbx/levels/mp_006cq/fx/ambient/**§. Used by §client/render/ambient-fx.js§ (switch §?ambfx=0§).
Skipped: ParticleMesh emitters (trash), sound components, effects outside fx/ambient/levelspecific/mp06/ and fx/ambient/generic/trash/ (lampsparks, goldcrate, fx/firesmoke/**).

| file | bytes | sha256 |
|---|---|---|
| ambient-fx/effects.json | %d | %s |
| ambient-fx/placements.json | %d | %s |

| effect | placements | quad emitters | skipped emitters |
|---|---|---|---|
%s
`, len(fxBuf), sha256Hex(fxBuf), len(plBuf), sha256Hex(plBuf), strings.Join(lines, "\n")))
	return []audioFile{{"arica/ambient-fx/effects.json", fxBuf}, {"arica/ambient-fx/placements.json", plBuf}, {"arica/PROVENANCE-ambient-fx.md", []byte(prov)}}, nil
}

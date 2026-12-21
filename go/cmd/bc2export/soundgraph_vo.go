package main

// The game-info voice-over trigger sets of the level (OpenBC2 w100-uav): "vo_events" of common/fx/sound-graphs.json.
// LevelData.VoiceOvers of the run level names four GameSharedResources.VOAsset sets (US / RU x Generic / Gameinfo): the soldiers' shouts (Generic, w135)
// and the commander / UAV pilot radio lines (Gameinfo). All are exported here whole: every VOEvent with its rows, params, groups and lines, and every
// wave of every dialog line they name, so the Rust client picks the events it plays (one source of truth, no hand table). The soldier-vo pack of the
// JS game (audiosoldiervo.go) stays a hand-picked subset of the Generic sets.
//
// Wave of a dialog line (re:S2628 [C]): the VoiceOverTree entry whose HashedName is the
// djb2-xor hash (fbHash) of the lowercased node name, trees in load order VO_Common then VO_EN (the first hit wins); path =
// <Entry.Path><NodeName>_<NN>_wave (NN = 2 digits, 1-based) for WaveCount >= 1, <Entry.Path><NodeName>_wave for WaveCount 0. A wave missing
// from the archives is a problem line (the line keeps the names it has).
//
// FILE key "vo_events" = { <VOAsset partition>: SET, ... } in LevelData.VoiceOvers order
//   SET   = {"events": [EVENT]}
//   EVENT = {"NodeName", "EventType" (text), "PauseTime" s, "rows": [ROW]}
//   ROW   = {"row_data": [ITEM]} (VORow.RowData in order; the params and the groups of the row)
//   ITEM  = {"type": class without "GameSharedResources.", then every dbx field: ParameterType, Listener, Team, MaxDistance, ...;
//            a VOType ref (Person / Vehicle / Weapon / Kit ...) = the Name of that VOType ("American", "UAV_Helo", ...)}
//            VOGroup items: {"type": "VOGroup", "Chance", "PauseTime", "Lines": [LINE]}
//   LINE  = {"type": "VOLine", "Source" (text), "UrgencyLevel" int, "Delay" s, "CanSkip" bool, "SourcePerson": name|null,
//            "TalkDialogLine" / "ScreamDialogLine" / "RadioDialogLine": DIALOG|null, "StandAnimation" / "CrouchAnimation": partition/guid|null}
//   DIALOG = {"NodeName", "Priority" int, "BlockAllSoundsWithLowerPriority" bool, "tree": VoiceOverTree partition of the hit,
//            "path": Entry.Path, "wave_count": int, "files": ["waves/<name>.opus" in index order 01..NN]}

import (
	"fmt"
	"strings"
)

var voIntFields = map[string]bool{"Priority": true, "UrgencyLevel": true, "WaveCount": true}

// voTreeOrder is the load order of the VoiceOverTree partitions the lookup scans (Common, then the language; English is the run language).
var voTreeOrder = []string{"Sound/VO/VO_Common", "Sound/VO/VO_EN"}

type voEntry3 struct {
	path  string
	count int64
	tree  string
}

type voRun struct {
	r       *fxrustRun
	entries map[int64]voEntry3 // fbHash -> first entry in load order
	listed  map[string][]string
}

// voGameinfoWants builds the vo_events document and registers its waves (called from levelSoundWants, before the waves are decoded).
func (r *fxrustRun) voGameinfoWants() error {
	d := r.d
	level := "levels/" + r.a.sc.m.Name
	lp := d.load(level)
	if lp == nil {
		r.problem("%s.dbx: missing (no vo_events)", level)
		return nil
	}
	var sets []string
	for _, gu := range lp.order {
		in := lp.inst[gu]
		if !strings.HasSuffix(in.typ, ".LevelData") {
			continue
		}
		list, _ := in.f.get("VoiceOvers").([]any)
		for _, x := range list {
			ref := fxRefOf(x)
			if ref != "" {
				sets = append(sets, ref)
			}
		}
	}
	v := &voRun{r: r, entries: map[int64]voEntry3{}, listed: map[string][]string{}}
	for _, tree := range voTreeOrder {
		p := d.load(tree)
		if p == nil {
			r.problem("%s.dbx: missing", tree)
			continue
		}
		for _, gu := range p.order {
			in := p.inst[gu]
			if in.typ != "Audio.VoiceOverTree" {
				continue
			}
			list, _ := in.f.get("VoiceOverEntries").([]any)
			for _, e := range list {
				o := fxObj(e)
				h, _ := o.get("HashedName").(b3FI)
				path, _ := o.get("Path").(string)
				count, _ := o.get("WaveCount").(b3FI)
				key := int64(int32(h.i))
				if _, seen := v.entries[key]; !seen {
					v.entries[key] = voEntry3{path: path, count: count.i, tree: tree}
				}
			}
		}
	}
	doc := om()
	for _, ref := range sets {
		part := ref
		if i := strings.LastIndex(ref, "/"); i >= 0 {
			part = ref[:i]
		}
		set, real, err := v.set(part)
		if err != nil {
			return err
		}
		doc.set(real, set)
	}
	r.sg.vo = doc
	return nil
}

// set is one VOAsset partition: its events in VOAsset.Events order.
func (v *voRun) set(part string) (*omap, string, error) {
	d := v.r.d
	p := d.load(part)
	if p == nil {
		return nil, part, fmt.Errorf("vo_events: %s.dbx missing", part)
	}
	real := v.r.canon(part)
	var events []any
	for _, gu := range p.order {
		in := p.inst[gu]
		if !strings.HasSuffix(in.typ, ".VOAsset") {
			continue
		}
		list, _ := in.f.get("Events").([]any)
		for _, x := range list {
			ev, epart, _ := d.resolve(fxRefOf(x), part)
			if ev == nil {
				v.r.problem("vo_events %s: event %v does not resolve", real, x)
				continue
			}
			events = append(events, v.event(ev, epart))
		}
	}
	return om("events", events), real, nil
}

func (v *voRun) event(ev *b3Inst, part string) *omap {
	o := om("NodeName", ev.f.get("NodeName"), "EventType", ev.f.get("EventType"), "PauseTime", v.val("PauseTime", ev.f.get("PauseTime")))
	var rows []any
	list, _ := ev.f.get("Rows").([]any)
	for _, x := range list {
		row, rpart, _ := v.r.d.resolve(fxRefOf(x), part)
		if row == nil {
			continue
		}
		var items []any
		data, _ := row.f.get("RowData").([]any)
		for _, y := range data {
			item, ipart, _ := v.r.d.resolve(fxRefOf(y), rpart)
			if item == nil {
				continue
			}
			items = append(items, v.item(item, ipart))
		}
		rows = append(rows, om("row_data", items))
	}
	o.set("rows", rows)
	return o
}

// item is a param, a group or a line: every field; refs resolved (VOType -> Name, VOGroup.Lines -> LINE, *DialogLine -> DIALOG).
func (v *voRun) item(in *b3Inst, part string) *omap {
	o := om("type", sgShortType(in.typ))
	for _, k := range in.f.keys {
		if k == "NodeName" {
			continue
		}
		x := in.f.get(k)
		switch {
		case k == "Lines":
			var lines []any
			list, _ := x.([]any)
			for _, y := range list {
				line, lpart, _ := v.r.d.resolve(fxRefOf(y), part)
				if line != nil {
					lines = append(lines, v.item(line, lpart))
				}
			}
			o.set(k, lines)
		case strings.HasSuffix(k, "DialogLine"):
			o.set(k, v.dialog(fxRefOf(x), part))
		default:
			o.set(k, v.refOrVal(k, x, part))
		}
	}
	return o
}

// refOrVal: a ref to an instance with a Name (VOPerson / VOVehicle / VOWeapon ...) is that Name, another ref is "partition/guid", null is nil.
func (v *voRun) refOrVal(k string, x any, part string) any {
	ref, isRef := x.(b3Ref)
	if !isRef {
		return v.val(k, x)
	}
	if string(ref) == "null" {
		return nil
	}
	in, rpart, guid := v.r.d.resolve(string(ref), part)
	if in != nil {
		if n, ok := in.f.get("Name").(string); ok && n != "" {
			return n
		}
		return v.r.canon(rpart) + "/" + guid
	}
	return string(ref)
}

func (v *voRun) val(k string, x any) any {
	switch y := x.(type) {
	case b3FI:
		if voIntFields[k] {
			return y.i
		}
		return sgFloat(y.f)
	case string:
		if y == "x01" {
			return true
		}
		if y == "x00" {
			return false
		}
		return y
	}
	return x
}

// dialog is a DialogLineNode with its tree entry and the files of its waves (each registered for decoding).
func (v *voRun) dialog(ref, part string) any {
	if ref == "" {
		return nil
	}
	in, _, _ := v.r.d.resolve(ref, part)
	if in == nil {
		v.r.problem("vo_events: dialog line %s does not resolve", ref)
		return nil
	}
	node, _ := in.f.get("NodeName").(string)
	o := om("NodeName", node, "Priority", v.val("Priority", in.f.get("Priority")),
		"BlockAllSoundsWithLowerPriority", v.val("BlockAllSoundsWithLowerPriority", in.f.get("BlockAllSoundsWithLowerPriority")))
	e, ok := v.entries[fbHash(strings.ToLower(node))]
	if !ok {
		v.r.problem("vo_events: dialog line %s has no VoiceOverTree entry", node)
		return o
	}
	o.set("tree", e.tree)
	o.set("path", e.path)
	o.set("wave_count", e.count)
	dir := strings.TrimSuffix(e.path, "/")
	if _, seen := v.listed[dir]; !seen {
		v.listed[dir] = b1ListWaves(v.r.a, dir)
	}
	var names []string
	if e.count == 0 {
		names = append(names, node+"_wave")
	}
	for i := int64(1); i <= e.count; i++ {
		names = append(names, fmt.Sprintf("%s_%02d_wave", node, i))
	}
	files := []any{}
	for _, name := range names {
		want := strings.ToLower(dir + "/" + name + ".wav")
		found := ""
		for _, rel := range v.listed[dir] {
			if strings.ToLower(rel) == want {
				found = strings.TrimSuffix(rel, ".wav")
			}
		}
		if found == "" {
			v.r.problem("vo_events: %s: wave %s/%s missing", node, dir, name)
			continue
		}
		files = append(files, "waves/"+v.r.wantWave(found))
	}
	o.set("files", files)
	return o
}

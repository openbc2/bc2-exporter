package main

// The level's effect events of the Rust port (OpenBC2 w120-contact, spec w119-fxspec section 5):
//   common/fx/level-events.json   sequences: the SequenceData entities of the level that start or stop placed effects, with their events and
//                                 the delays of the triggers that start and restart them; buildings: the EventConnections of the
//                                 collapsible buildings (houses, factories, guard towers) to placed effects.
// An effect instance is the guid of a GameEffectEntityData: effect-refs.json `instances` (levelfx.go) has its transform and effect.
// A building is the pack instance of collapse-areas.json (the id of the port's collapse events).
// Run after levelfx (the pack name sorts behind it in a whole audio export) and collapse-areas: bc2export audio --only levelfx-events --out <data root>.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "levelfx-events", dir: "common/fx", build: buildLevelEvents})
}

const levelEventsNotes = "sequences: one row per SequenceData of the level with events on placed effects: length_ms, looping, start_delay_ms = delay from the level start " +
	"to its first start through the auto-triggered DelayTriggers (null = nothing starts it at the level start), restart_delay_ms = delay from its end to its next start (null = it runs once), " +
	"events sorted by t_ms (event = Start | Stop, instance = key of effect-refs.json instances, effect = key of effect-refs.json effects), other_events = its events on entities that are no effect (left out). " +
	"buildings: one row per collapsible building with effect events: pack_instance (collapse-areas.json packInstance), asset, guid, " +
	"events (on = warn (onAboutToBeDestroyed) | fall (onDestroyed), event = Start | Stop, instance, effect)."

// leEdge is one event connection.
type leEdge struct {
	source, sourceEvent, target, targetEvent string
}

const (
	leEffectType   = "GameSharedResources.GameEffectEntityData"
	leSequenceType = "Entity.SequenceData"
	leDelayType    = "GameSharedResources.DelayTriggerEntityData"
)

// leInt is the first 32-bit value of a field as an integer (a sequence's times are milliseconds, not floats).
func leInt(n *lnode, name string) (int, bool) {
	f := lField(n, name)
	if f == nil || f.BeHex == nil || f.Width != 4 || f.Count < 1 {
		return 0, false
	}
	return int(int32(binary.BigEndian.Uint32(f.rawBytes()))), true
}

func leFlag(n *lnode, name string) bool {
	b, ok := amBytes(n, name)
	return ok && b == "01"
}

// leDelayMs is a DelayTrigger's delay in whole milliseconds.
func leDelayMs(n *lnode) int {
	v := lFloats(lField(n, "Delay"))
	if len(v) == 0 {
		return 0
	}
	return int(math.Round(v[0] * 1000))
}

// leWaits follows the triggers from the entities `from` (entity -> ms already waited) and returns, per sequence they start, the shortest
// wait in ms. EventSplitters pass an event on at once, DelayTriggers after their delay.
func leWaits(d *ldoc, edges []leEdge, from map[string]int) map[string]int {
	waits := map[string]int{}
	for k, v := range from {
		waits[k] = v
	}
	started := map[string]int{}
	for changed := true; changed; {
		changed = false
		for _, e := range edges {
			wait, ok := waits[e.source]
			if !ok {
				continue
			}
			target := d.byGUID[e.target]
			if target == nil {
				continue
			}
			var into map[string]int
			switch {
			case target.Attrs["type"] == leSequenceType && e.targetEvent == "Start":
				into = started
			case target.Attrs["type"] == leDelayType && e.targetEvent == "Trigger":
				wait += leDelayMs(target)
				into = waits
			case target.Attrs["type"] == "GameSharedResources.EventSplitterEntityData" && e.targetEvent == "Impulse":
				into = waits
			default:
				continue
			}
			if old, ok := into[e.target]; !ok || wait < old {
				into[e.target] = wait
				changed = true
			}
		}
	}
	return started
}

func leOrNull(m map[string]int, key string) any {
	if v, ok := m[key]; ok {
		return v
	}
	return nil
}

func buildLevelEvents(a *audioCtx) ([]audioFile, error) {
	// a whole `audio` export of another map, or of a fresh data root before collapse-areas, goes on without the file
	if "Levels/"+a.sc.m.Level != levelAmbientLevel {
		fmt.Printf("[levelfx-events] skipped: only %s has effect-refs.json rows\n", levelAmbientLevel)
		return nil, nil
	}
	if _, err := os.Stat(filepath.Join(a.out, a.mapID, "destruction", "collapse-areas.json")); err != nil {
		fmt.Printf("[levelfx-events] skipped: run collapse-areas first: %v\n", err)
		return nil, nil
	}
	var refs struct {
		Instances map[string]struct {
			Fields struct {
				Effect    string    `json:"effect"`
				Transform []float64 `json:"transform"`
			} `json:"fields"`
		} `json:"instances"`
		Refs []struct {
			Instance string `json:"instance"`
			Effect   string `json:"effect"`
		} `json:"refs"`
	}
	if err := leRead(filepath.Join(a.out, "common", "fx", "effect-refs.json"), &refs); err != nil {
		return nil, err
	}
	effectOf := map[string]string{}
	for _, r := range refs.Refs {
		effectOf[strings.ToLower(r.Instance)] = r.Effect
	}
	var areas struct {
		Placements []struct {
			Guid         string `json:"guid"`
			Asset        string `json:"asset"`
			PackInstance int    `json:"packInstance"`
		} `json:"placements"`
	}
	if err := leRead(filepath.Join(a.out, a.mapID, "destruction", "collapse-areas.json"), &areas); err != nil {
		return nil, err
	}

	d, err := a.amLevelDoc()
	if err != nil {
		return nil, err
	}
	var edges []leEdge
	for _, inst := range d.insts {
		if inst.Attrs["type"] != "GameSharedResources.LevelData" {
			continue
		}
		for _, c := range lField(inst, "EventConnections").children() {
			s, _ := lRef(c, "Source")
			t, _ := lRef(c, "Target")
			se, _ := lText(lField(c, "SourceEvent"), "Name")
			te, _ := lText(lField(c, "TargetEvent"), "Name")
			edges = append(edges, leEdge{strings.ToLower(s), se, strings.ToLower(t), te})
		}
	}
	// effect is the effect key of a placed effect; an instance effect-refs.json does not place is an error (the reader joins on it)
	effect := func(guid string) (string, error) {
		row, ok := refs.Instances[guid]
		if !ok || effectOf[guid] == "" || len(row.Fields.Transform) != 12 {
			return "", fmt.Errorf("level-events: effect instance %s has no transform or effect in effect-refs.json (run levelfx first)", guid)
		}
		return effectOf[guid], nil
	}

	first := map[string]int{}
	for _, i := range d.insts {
		if i.Attrs["type"] == leDelayType && leFlag(i, "AutoTriggerEvent") && leFlag(i, "Enabled") {
			first[strings.ToLower(i.Attrs["guid"])] = leDelayMs(i)
		}
	}
	starts := leWaits(d, edges, first)

	sequences := []any{}
	startCount := newCounterMap()
	for _, i := range d.insts {
		if i.Attrs["type"] != leSequenceType {
			continue
		}
		guid := strings.ToLower(i.Attrs["guid"])
		name, _ := lText(i, "Name")
		length, ok := leInt(i, "SequenceLength")
		if !ok {
			return nil, fmt.Errorf("level-events: sequence %s has no SequenceLength", guid)
		}
		type event struct {
			t, order int
			row      *omap
		}
		var events []event
		other := 0
		seen := map[string]bool{}
		for _, e := range lField(i, "Events").children() {
			t, _ := lRef(e, "Target")
			t = strings.ToLower(t)
			what, _ := lText(lField(e, "Event"), "Name")
			target := d.byGUID[t]
			if target == nil || target.Attrs["type"] != leEffectType || (what != "Start" && what != "Stop") {
				other++
				continue
			}
			at, ok := leInt(e, "Time")
			if !ok {
				return nil, fmt.Errorf("level-events: sequence %s: an event without Time", name)
			}
			if at < 0 || at > length {
				return nil, fmt.Errorf("level-events: sequence %s: event at %d ms of %d", name, at, length)
			}
			key, err := effect(t)
			if err != nil {
				return nil, err
			}
			order, _ := leInt(e, "SortKey")
			events = append(events, event{at, order, om("t_ms", at, "event", what, "instance", t, "effect", key)})
			if what == "Start" && !seen[t] {
				seen[t] = true
				startCount.add(name + " | " + key)
			}
		}
		if len(events) == 0 {
			continue
		}
		sort.SliceStable(events, func(x, y int) bool {
			if events[x].t != events[y].t {
				return events[x].t < events[y].t
			}
			return events[x].order < events[y].order
		})
		rows := []any{}
		for _, e := range events {
			rows = append(rows, e.row)
		}
		// from its end: the edges that leave it are its OnFinish ones
		again := leWaits(d, edges, map[string]int{guid: 0})
		sequences = append(sequences, om("name", name, "guid", guid, "length_ms", length, "looping", leFlag(i, "Looping"),
			"start_delay_ms", leOrNull(starts, guid), "restart_delay_ms", leOrNull(again, guid), "other_events", other, "events", rows))
	}

	buildings := []any{}
	linkCount := newCounterMap()
	linked := map[string]bool{}
	for _, p := range areas.Placements {
		guid := strings.ToLower(p.Guid)
		rows := []any{}
		for _, e := range edges {
			target := d.byGUID[e.target]
			if e.source != guid || target == nil || target.Attrs["type"] != leEffectType {
				continue
			}
			on := ""
			switch e.sourceEvent {
			case "onAboutToBeDestroyed":
				on = "warn"
			case "onDestroyed":
				on = "fall"
			default:
				return nil, fmt.Errorf("level-events: building %s: source event %q", guid, e.sourceEvent)
			}
			key, err := effect(e.target)
			if err != nil {
				return nil, err
			}
			rows = append(rows, om("on", on, "event", e.targetEvent, "instance", e.target, "effect", key))
			linkCount.add(p.Asset[strings.LastIndex(p.Asset, "/")+1:] + " " + on + " " + e.targetEvent + " " + key)
			linked[e.source+e.sourceEvent+e.target+e.targetEvent] = true
		}
		if len(rows) > 0 {
			buildings = append(buildings, om("pack_instance", p.PackInstance, "asset", p.Asset, "guid", guid, "events", rows))
		}
	}
	// a placed object outside collapse-areas.json that drives an effect would be lost: name it
	for _, e := range edges {
		source, target := d.byGUID[e.source], d.byGUID[e.target]
		if source == nil || target == nil || source.Attrs["type"] != "Entity.ReferenceObjectData" || target.Attrs["type"] != leEffectType {
			continue
		}
		if !linked[e.source+e.sourceEvent+e.target+e.targetEvent] {
			fmt.Printf("[levelfx-events] PROBLEM: %s %s -> %s %s: the source is no building of collapse-areas.json\n", e.source, e.sourceEvent, e.target, e.targetEvent)
		}
	}

	for _, k := range startCount.keys {
		fmt.Printf("[levelfx-events] sequence starts: %s: %d instances\n", k, startCount.n[k])
	}
	for _, k := range linkCount.keys {
		fmt.Printf("[levelfx-events] building links: %s: %d\n", k, linkCount.n[k])
	}
	fmt.Printf("[levelfx-events] %d sequences, %d buildings\n", len(sequences), len(buildings))
	doc := om("version", 1, "level", a.sc.m.Level, "notes", levelEventsNotes, "sequences", sequences, "buildings", buildings)
	return []audioFile{{"common/fx/level-events.json", append(pyDump(doc, true), '\n')}}, nil
}

func leRead(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

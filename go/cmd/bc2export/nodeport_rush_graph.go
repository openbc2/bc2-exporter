package main

// Decoded DBX event graph and Rush stage walker, ported from the earlier browser prototype

import (
	"container/heap"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
)

const (
	rushLife   = "GameSharedResources.LifeCounterEntityData"
	rushMulti  = "GameSharedResources.MultipleTriggerEntityData"
	rushDelay  = "GameSharedResources.DelayTriggerEntityData"
	rushInter  = "GameSharedResources.GameInteractionEntityData"
	rushMarker = "GameSharedResources.MapMarkerEntityData"
	rushRefObj = "Entity.ReferenceObjectData"
)

type rushOutput struct {
	guid, event string
}

type rushEdge struct {
	source, target rushOutput
}

type rushLevel struct {
	byGUID  map[string]*cqNode
	byType  map[string][]*cqNode
	edges   []rushEdge
	outputs map[rushOutput][]rushEdge
	// Remember the first field error while decoding a group of related fields.
	err error
}

func rushGUID(n *cqNode) string { return strings.ToLower(n.Attrs["guid"]) }

func rushRef(n *cqNode, name string) string {
	field := cqField(n, name)
	if field == nil || field.Attrs["ref"] == "null" {
		return ""
	}
	return strings.ToLower(field.Attrs["ref"])
}

func rushRefs(n *cqNode, name string) []string {
	var refs []string
	if field := cqField(n, name); field != nil {
		for _, child := range field.Children {
			if child != nil && child.Attrs["ref"] != "" {
				refs = append(refs, strings.ToLower(child.Attrs["ref"]))
			}
		}
	}
	return refs
}

func loadRushLevel(doc cqFile, blueprint bool) (*rushLevel, error) {
	if len(doc.Tree) == 0 || doc.Tree[0] == nil || doc.Tree[0].Children == nil {
		return nil, fmt.Errorf("level json: no tree[0].children")
	}
	level := &rushLevel{
		byGUID:  make(map[string]*cqNode),
		byType:  make(map[string][]*cqNode),
		outputs: make(map[rushOutput][]rushEdge),
	}
	var levelNodes []*cqNode
	for _, n := range doc.Tree[0].Children {
		if n == nil {
			continue
		}
		typ := n.Attrs["type"]
		guid := rushGUID(n)
		if guid != "" {
			level.byGUID[guid] = n
		}
		level.byType[typ] = append(level.byType[typ], n)
		if strings.HasSuffix(typ, ".LevelData") {
			levelNodes = append(levelNodes, n)
		}
	}
	if blueprint {
		return level, nil
	}
	if len(levelNodes) != 1 {
		return nil, fmt.Errorf("level json: expected one LevelData, got %d", len(levelNodes))
	}
	if connections := cqField(levelNodes[0], "EventConnections"); connections != nil {
		for i, n := range connections.Children {
			source := rushOutput{rushRef(n, "Source"), cqText(cqField(n, "SourceEvent"), "Name")}
			target := rushOutput{rushRef(n, "Target"), cqText(cqField(n, "TargetEvent"), "Name")}
			if source.guid == "" || target.guid == "" || source.event == "" || target.event == "" {
				return nil, fmt.Errorf("EventConnections[%d]: incomplete edge", i)
			}
			edge := rushEdge{source, target}
			level.edges = append(level.edges, edge)
			level.outputs[source] = append(level.outputs[source], edge)
		}
	}
	return level, nil
}

func (l *rushLevel) out(guid, event string) []rushEdge {
	return l.outputs[rushOutput{guid, event}]
}

func (l *rushLevel) typeOf(guid string) string {
	if n := l.byGUID[guid]; n != nil {
		return n.Attrs["type"]
	}
	return ""
}

func rushShortType(typ string) string {
	if dot := strings.LastIndexByte(typ, '.'); dot >= 0 {
		return typ[dot+1:]
	}
	return typ
}

func (l *rushLevel) label(guid string) string {
	typ := rushShortType(l.typeOf(guid))
	if typ == "" {
		typ = "external"
	}
	if strings.HasSuffix(typ, "EntityData") {
		typ = strings.TrimSuffix(typ, "EntityData")
	} else {
		typ = strings.TrimSuffix(typ, "Data")
	}
	if name := cqText(l.byGUID[guid], "Name"); name != "" {
		typ += " \"" + name + "\""
	}
	return typ + " " + guid[:min(8, len(guid))]
}

func (l *rushLevel) fieldError(n *cqNode, name, detail string) {
	if l.err == nil {
		l.err = fmt.Errorf("%s field %s: %s", l.label(rushGUID(n)), name, detail)
	}
}

// Numeric fields decode small nonzero float words as int32. Transforms use
// the printed float values directly, as in the JS reference.
func (l *rushLevel) nums(n *cqNode, name string) npArr {
	f := cqField(n, name)
	if f == nil {
		return nil
	}
	if f.BEHex != nil && len(*f.BEHex)%8 == 0 {
		raw, err := hex.DecodeString(*f.BEHex)
		if err != nil {
			l.fieldError(n, name, err.Error())
			return nil
		}
		vals := make(npArr, 0, len(raw)/4)
		for i := 0; i < len(raw); i += 4 {
			word := binary.BigEndian.Uint32(raw[i : i+4])
			value := float64(math.Float32frombits(word))
			if value != 0 && math.Abs(value) < 1e-30 {
				value = float64(int32(word))
			}
			vals = append(vals, value)
		}
		return vals
	}
	if f.Float32 != nil {
		vals := make(npArr, len(f.Float32))
		for i, raw := range f.Float32 {
			value := float64(raw)
			if value != 0 && math.Abs(value) < 1e-30 && f.Int32 != nil {
				if i >= len(f.Int32) {
					l.fieldError(n, name, "missing int32 word")
					return nil
				}
				value = float64(f.Int32[i])
			}
			vals[i] = value
		}
		return vals
	}
	if f.Tag == "array" && f.Children == nil && (f.Text == nil || *f.Text == "") {
		return npArr{}
	}
	return nil
}

func (l *rushLevel) num(n *cqNode, name string) any {
	vals := l.nums(n, name)
	if vals == nil {
		return nil
	}
	if len(vals) != 1 {
		l.fieldError(n, name, fmt.Sprintf("expected one value, got %d", len(vals)))
		return nil
	}
	return vals[0]
}

func (l *rushLevel) numberOrZero(n *cqNode, name string) float64 {
	value, _ := l.num(n, name).(float64)
	return value
}

func (l *rushLevel) boolean(n *cqNode, name string) any {
	f := cqField(n, name)
	if f == nil {
		return nil
	}
	if f.BytesHex != nil {
		switch *f.BytesHex {
		case "00":
			return false
		case "01":
			return true
		}
	}
	l.fieldError(n, name, "expected bool (bytes_hex 00 or 01)")
	return nil
}

func (l *rushLevel) transform(n *cqNode, withYaw bool) npObj {
	t := cqF32(n, "Transform")
	if len(t) < 15 {
		l.fieldError(n, "Transform", fmt.Sprintf("expected at least 15 floats, got %d", len(t)))
		return nil
	}
	pos := cqPoint(t)
	if withYaw {
		pos = append(pos, npField{"yaw", npR6(math.Atan2(t[8], t[10]))})
	}
	return pos
}

type rushEvent struct {
	t   float64
	seq int
	rushEdge
}

type rushQueue []rushEvent

func (q rushQueue) Len() int { return len(q) }
func (q rushQueue) Less(i, j int) bool {
	if q[i].t == q[j].t {
		return q[i].seq < q[j].seq
	}
	return q[i].t < q[j].t
}
func (q rushQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *rushQueue) Push(x any)   { *q = append(*q, x.(rushEvent)) }
func (q *rushQueue) Pop() any {
	last := len(*q) - 1
	ev := (*q)[last]
	*q = (*q)[:last]
	return ev
}

type rushLog struct {
	rushEvent
	kind string
}

type rushWalker struct {
	level                                     *rushLevel
	stations                                  map[string]string
	enabled, disabledFunction, fired, pending map[string]bool
	left                                      map[string]float64
	queue                                     rushQueue
	seq                                       int
	log                                       []rushLog
}

func newRushWalker(l *rushLevel, stations map[string]string) *rushWalker {
	w := &rushWalker{
		level: l, stations: stations,
		enabled: make(map[string]bool), disabledFunction: make(map[string]bool),
		fired: make(map[string]bool), pending: make(map[string]bool), left: make(map[string]float64),
	}
	for guid, n := range l.byGUID {
		if enabled, ok := l.boolean(n, "Enabled").(bool); ok {
			w.enabled[guid] = enabled
		}
	}
	return w
}

func (w *rushWalker) emit(guid, event string, t float64) {
	for _, edge := range w.level.out(guid, event) {
		w.enqueue(edge, t)
	}
}

func (w *rushWalker) enqueue(edge rushEdge, t float64) {
	heap.Push(&w.queue, rushEvent{t, w.seq, edge})
	w.seq++
}

func (w *rushWalker) record(ev rushEvent, kind string) {
	w.log = append(w.log, rushLog{ev, kind})
}

func (w *rushWalker) fall(stations []rushStation) ([]rushLog, error) {
	start := len(w.log)
	for _, station := range stations {
		w.emit(station.guid, "onDestroyed", 0)
	}
	for steps := 0; w.queue.Len() != 0; steps++ {
		if steps == 100000 {
			return nil, fmt.Errorf("event walk: more than 100000 steps (loop?)")
		}
		ev := heap.Pop(&w.queue).(rushEvent)
		if err := w.deliver(ev); err != nil {
			return nil, err
		}
		if w.level.err != nil {
			return nil, w.level.err
		}
	}
	return w.log[start:], w.level.err
}

func rushGated(typ string) bool {
	switch typ {
	case cqTSpawn, cqTVeh, cqTCap, rushArea, rushMulti, rushLife:
		return true
	}
	return false
}

func (w *rushWalker) deliver(ev rushEvent) error {
	l := w.level
	guid, event := ev.target.guid, ev.target.event
	n := l.byGUID[guid]
	if n == nil {
		w.record(ev, "external")
		return nil
	}
	if event == "Enable" || event == "Disable" {
		want := event == "Enable"
		if !want && w.pending[guid] {
			w.record(ev, "pending-kept")
		}
		if old, ok := w.enabled[guid]; ok && old == want {
			w.record(ev, "no-change")
			return nil
		}
		w.enabled[guid] = want
		if want {
			w.record(ev, "enabled")
			w.emit(guid, "OnEnabled", ev.t)
		} else {
			w.record(ev, "disabled")
			w.emit(guid, "OnDisabled", ev.t)
		}
		return nil
	}
	typ := n.Attrs["type"]
	kind := rushShortType(typ)
	switch {
	case event == "Trigger" && (kind == "MultipleTriggerEntityData" || kind == "DelayTriggerEntityData"):
		if !w.enabled[guid] {
			w.record(ev, "ignored-disabled")
			return nil
		}
		if l.boolean(n, "RunOnce") == true && w.fired[guid] {
			w.record(ev, "ignored-runonce")
			return nil
		}
		delay := l.numberOrZero(n, "Delay")
		if math.IsNaN(delay) || math.IsInf(delay, 0) {
			return fmt.Errorf("%s: invalid trigger delay %v", l.label(guid), delay)
		}
		if kind == "MultipleTriggerEntityData" {
			amount := l.numberOrZero(n, "TriggerAmount")
			if !(amount >= 1) {
				return fmt.Errorf("%s: invalid TriggerAmount %s", l.label(guid), rushJS(l.num(n, "TriggerAmount")))
			}
			if outs := l.num(n, "OutputEventAmount"); outs != float64(1) {
				return fmt.Errorf("%s: OutputEventAmount %s (only 1 is modelled)", l.label(guid), rushJS(outs))
			}
			left, ok := w.left[guid]
			if !ok {
				left = amount
			}
			left--
			if left > 0 {
				w.left[guid] = left
				w.record(ev, "counted")
				return nil
			}
			w.left[guid] = amount
			w.emit(guid, "OnTrigger", ev.t+delay)
		} else {
			w.pending[guid] = true
			w.enqueue(rushEdge{rushOutput{guid, "Trigger"}, rushOutput{guid, "__delayed"}}, ev.t+delay)
		}
		w.fired[guid] = true
		w.record(ev, "fired")
	case event == "__delayed":
		delete(w.pending, guid)
		w.emit(guid, "OnTrigger", ev.t)
	case kind == "DelayTriggerEntityData" && event == "Reset":
		if w.pending[guid] {
			w.record(ev, "pending-kept")
		} else {
			w.record(ev, "ignored")
		}
	case kind == "EventSplitterEntityData" && event == "Impulse":
		if w.enabled[guid] {
			w.record(ev, "relayed")
			w.emit(guid, "OnImpulse", ev.t)
		} else {
			w.record(ev, "ignored-disabled")
		}
	case kind == "VehicleSpawnEntityData" && event == "DisableSpawnPointFunctionality":
		w.disabledFunction[guid] = true
		w.record(ev, "functionality-off")
	default:
		if typ == rushRefObj && event == "Destroy" && w.stations[guid] != "" {
			return fmt.Errorf("walk: station %s receives Destroy during a stage fall", l.label(guid))
		}
		lifeInput := typ == rushLife && (event == "DestructBase" || event == "IncreaseReinforce" || event == "Winner")
		vehicleInput := typ == cqTVeh && (event == "Spawn" || event == "UnSpawnVehicle")
		if rushGated(typ) && !lifeInput && !vehicleInput {
			return fmt.Errorf("walk: unmodelled event %s reaches %s (from %s.%s)", event, l.label(guid), l.label(ev.source.guid), ev.source.event)
		}
		w.record(ev, "unmodelled")
	}
	return nil
}

package main

// Stage snapshots and event-walk diagnostics from the earlier browser prototype

import (
	"fmt"
	"strings"
)

type rushStageInputs struct {
	soldiers, areas, vehicles, captures []*cqNode
	shapes                              map[string]npArr
	owner                               map[string]string
	chute                               map[string]float64
}

func (b *rushBuilder) shapes(n *cqNode) (npArr, error) {
	l := b.level
	guid := rushGUID(n)
	refs := rushRefs(n, "Geometry")
	if len(refs) == 0 {
		return nil, fmt.Errorf("%s: no Geometry ref", l.label(guid))
	}
	if len(refs) > 1 {
		b.note("%s: %d Geometry rings, written as %d entries of the same name (inside any = inside the area [P])", l.label(guid), len(refs), len(refs))
	}
	shapes := npArr{}
	for _, start := range refs {
		points := npArr{}
		var heights []float64
		seen := make(map[string]bool)
		current := start
		for current != "" && !seen[current] {
			node := l.byGUID[current]
			if node == nil {
				return nil, fmt.Errorf("area ring: node %s missing", current)
			}
			seen[current] = true
			points = append(points, l.transform(node, false))
			heights = append(heights, npR3(l.numberOrZero(node, "Height")))
			current = rushRef(node, "Next")
		}
		if current != start {
			return nil, fmt.Errorf("%s: area ring not closed", l.label(guid))
		}
		heights = rushUnique(heights)
		if len(heights) != 1 {
			b.note("%s: ring nodes have %d Height values (%s); first written", l.label(guid), len(heights), rushJoin(heights, ", "))
		}
		shapes = append(shapes, npObj{{"name", cqText(n, "Name")}, {"height", heights[0]}, {"points", points}})
	}
	return shapes, l.err
}

// Follow DelayTrigger outputs on the current path, allowing a shared
// downstream trigger to be visited at different accumulated delays.
func (l *rushLevel) parachute(guid string) (float64, bool, error) {
	var hits []float64
	seen := make(map[string]bool)
	steps := 0
	var walk func(rushOutput, float64) error
	walk = func(src rushOutput, delay float64) error {
		for _, e := range l.outputs[src] {
			steps++
			if steps > 100000 {
				return fmt.Errorf("%s: OnSpawn event walk exceeded 100000 steps", l.label(guid))
			}
			g := e.target.guid
			if e.target.event == "EnableParachute" {
				hits = append(hits, npR6(delay))
			} else if e.target.event == "Trigger" && l.typeOf(g) == rushDelay && !seen[g] {
				seen[g] = true
				t := delay + l.numberOrZero(l.byGUID[g], "Delay")
				if err := walk(rushOutput{g, "OnTrigger"}, t); err != nil {
					return err
				}
				delete(seen, g)
			}
		}
		return nil
	}
	if err := walk(rushOutput{guid, "OnSpawn"}, 0); err != nil {
		return 0, false, err
	}
	hits = rushUnique(hits)
	switch len(hits) {
	case 0:
		return 0, false, l.err
	case 1:
		return hits[0], true, l.err
	default:
		return 0, false, fmt.Errorf("%s: OnSpawn reaches EnableParachute after %s s", l.label(guid), rushJoin(hits, " / "))
	}
}

type rushSnapshot struct {
	spawns, areas   [2]npArr
	bases, vehicles npArr
	mismatches      []string
}

func (b *rushBuilder) snapshot(inputs rushStageInputs, w *rushWalker) (rushSnapshot, error) {
	l := b.level
	st := rushSnapshot{spawns: [2]npArr{{}, {}}, areas: [2]npArr{{}, {}}, bases: npArr{}, vehicles: npArr{}}
	for _, n := range inputs.soldiers {
		guid := rushGUID(n)
		if !w.enabled[guid] {
			continue
		}
		teamName := cqText(n, "Team")
		team := cqTeamIndex(teamName)
		if team < 0 {
			return st, fmt.Errorf("soldier spawn %s: Team %s", l.label(guid), teamName)
		}
		for _, ref := range rushRefs(n, "AlternativeSpawnPoints") {
			if l.typeOf(ref) != cqTAlt {
				return st, fmt.Errorf("%s: alternate spawn %s", l.label(guid), ref)
			}
			spawn := l.transform(l.byGUID[ref], true)
			if delay, ok := inputs.chute[guid]; ok {
				spawn = append(spawn, npField{"parachuteS", delay})
			}
			st.spawns[team] = append(st.spawns[team], spawn)
		}
	}
	for _, n := range inputs.areas {
		guid := rushGUID(n)
		if w.enabled[guid] {
			teamName := cqText(n, "Team")
			team := cqTeamIndex(teamName)
			if team < 0 {
				return st, fmt.Errorf("%s: Team %s", l.label(guid), teamName)
			}
			st.areas[team] = append(st.areas[team], inputs.shapes[guid]...)
		}
	}
	for _, n := range inputs.captures {
		if w.enabled[rushGUID(n)] && cqTeamIndex(cqText(n, "InitialOwnerTeam")) == b.defenders {
			name := cqText(n, "LocationName")
			if name == "" {
				name = cqText(n, "Name")
			}
			st.bases = append(st.bases, name)
		}
	}
	for _, n := range inputs.vehicles {
		guid := rushGUID(n)
		if !w.enabled[guid] || w.disabledFunction[guid] || l.boolean(n, "AutoSpawn") != true {
			continue
		}
		var team, blueprint any
		if t := cqTeamIndex(cqText(n, "Team")); t >= 0 {
			team = t
		}
		if ref := rushRef(n, "Vehicle"); ref != "" {
			blueprint = rushGUIDSuffix.ReplaceAllString(ref, "")
		} else if len(rushRefs(n, "Vehicles")) != 0 {
			return st, fmt.Errorf("%s: Vehicles list instead of Vehicle (not modelled)", l.label(guid))
		}
		v := append(npObj{{"team", team}}, l.transform(n, true)...)
		v = append(v, npField{"vehicle", blueprint}, npField{"delayS", l.num(n, "SpawnDelay")}, npField{"name", cqText(n, "Name")})
		st.vehicles = append(st.vehicles, v)
	}
	for _, n := range inputs.soldiers {
		g := rushGUID(n)
		owner := inputs.owner[g]
		if owner == "" {
			continue
		}
		on, ownerOn := w.enabled[g] && !w.disabledFunction[g], w.enabled[owner]
		if on != ownerOn {
			st.mismatches = append(st.mismatches, fmt.Sprintf("%s %s while owner %s %s", l.label(g), rushOn(on), l.label(owner), rushOn(ownerOn)))
		}
		team, ownerTeam := cqText(n, "Team"), cqText(l.byGUID[owner], "InitialOwnerTeam")
		if team != ownerTeam {
			st.mismatches = append(st.mismatches, fmt.Sprintf("%s Team %s vs owner %s %s", l.label(g), team, l.label(owner), ownerTeam))
		}
	}
	var vsOn, vsTeam []string
	for _, n := range inputs.vehicles {
		g := rushGUID(n)
		owner := inputs.owner[g]
		if owner == "" || l.boolean(n, "AutoSpawn") != true {
			continue
		}
		if w.enabled[g] && !w.disabledFunction[g] && !w.enabled[owner] {
			vsOn = append(vsOn, fmt.Sprintf("%s (owner %s)", l.label(g), l.label(owner)))
		}
		team, ownerTeam := cqText(n, "Team"), cqText(l.byGUID[owner], "InitialOwnerTeam")
		if team != ownerTeam {
			vsTeam = append(vsTeam, fmt.Sprintf("%s %s / owner %s", l.label(g), team, ownerTeam))
		}
	}
	if len(vsOn) != 0 {
		st.mismatches = append(st.mismatches, fmt.Sprintf("%d listed vehicle spawner(s) are on while their owner capture point is off: %s", len(vsOn), strings.Join(vsOn, ", ")))
	}
	if len(vsTeam) != 0 {
		st.mismatches = append(st.mismatches, fmt.Sprintf("%d vehicle spawner(s) have a Team other than their owner's InitialOwnerTeam: %s", len(vsTeam), strings.Join(vsTeam, ", ")))
	}
	return st, l.err
}

func rushState(w *rushWalker, watch []string) map[string]bool {
	state := make(map[string]bool, len(watch))
	for _, g := range watch {
		state[g] = w.enabled[g] && !w.disabledFunction[g]
	}
	return state
}

func (b *rushBuilder) partialFalls(watch []string) error {
	l := b.level
	for k, stations := range b.stageStations {
		if len(stations) < 2 {
			continue
		}
		for _, s := range stations {
			w := newRushWalker(l, b.stations)
			for _, earlier := range b.stageStations[:k] {
				if _, err := w.fall(earlier); err != nil {
					return err
				}
			}
			before := rushState(w, watch)
			if _, err := w.fall([]rushStation{s}); err != nil {
				return err
			}
			after := rushState(w, watch)
			var changes []string
			for _, g := range watch {
				if before[g] != after[g] {
					changes = append(changes, l.label(g)+" "+rushOn(after[g]))
				}
			}
			if len(changes) != 0 {
				id := s.id
				if id == "" {
					id = s.guid
				}
				b.note("stage %d: when station %s alone is destroyed (the other still standing): %s (not in the stage entry)", k+1, id, strings.Join(changes, ", "))
			}
		}
	}
	return nil
}

type rushFall struct {
	before, after map[string]bool
	log           []rushLog
}

func (b *rushBuilder) transition(k int, previous rushFall) float64 {
	l := b.level
	isAttackArea := func(g string) bool {
		return l.typeOf(g) == rushArea && cqTeamIndex(cqText(l.byGUID[g], "Team")) == b.attackers
	}
	delay, hasDelay := 0.0, false
	last := make(map[string]float64)
	var changed []string
	for _, ev := range previous.log {
		g := ev.target.guid
		if (ev.kind == "enabled" || ev.kind == "disabled") && isAttackArea(g) {
			if !hasDelay || ev.t > delay {
				delay, hasDelay = ev.t, true
			}
		}
		_, watched := previous.before[g]
		if watched && (ev.kind == "enabled" || ev.kind == "disabled" || ev.kind == "functionality-off") {
			if _, present := last[g]; !present {
				changed = append(changed, g)
			}
			last[g] = ev.t
		}
	}
	for _, g := range changed {
		t := last[g]
		if t != 0 && previous.before[g] != previous.after[g] && !isAttackArea(g) {
			b.note("stage %d: %s turns %s %s s after stage %d fell (the stage entry holds the state after it)", k+1, l.label(g), rushOn(previous.after[g]), rushJS(npR3(t)), k)
		}
	}
	for _, ev := range previous.log {
		if ev.kind == "pending-kept" {
			b.note("stage %d fall: %s reaches %s while its delay is pending; the walk keeps the pending output", k, ev.target.event, l.label(ev.target.guid))
		}
	}
	return npR3(delay)
}

func (b *rushBuilder) stageFacts(defender string) (npArr, any, error) {
	l := b.level
	in := rushStageInputs{
		soldiers: l.byType[cqTSpawn], areas: l.byType[rushArea], vehicles: l.byType[cqTVeh], captures: l.byType[cqTCap],
		shapes: make(map[string]npArr), owner: make(map[string]string), chute: make(map[string]float64),
	}
	returnS := b.one(l.values(in.areas, "TimeToReturn", false), "combat area TimeToReturn")
	if restrict := rushUnique(l.values(in.areas, "UseTeamRestriction", true)); rushJoin(restrict, ",") != "true" {
		b.note("combat area UseTeamRestriction %s", rushJoin(restrict, "/"))
	}
	surrounding := 0
	for _, n := range in.areas {
		shapes, err := b.shapes(n)
		if err != nil {
			return nil, nil, err
		}
		in.shapes[rushGUID(n)] = shapes
		if len(rushRefs(n, "SurroundingGeometry")) != 0 {
			surrounding++
		}
	}
	b.note("combatAreas: each area = its Geometry ring (AreaGeometryEntityData nodes linked by Next from the referenced node; points = node transform translations, height = the nodes' Height); %d of %d areas also carry a SurroundingGeometry ring, not written (role unknown)", surrounding, len(in.areas))
	for _, n := range in.captures {
		for _, ref := range rushRefs(n, "Spawners") {
			in.owner[ref] = rushGUID(n)
		}
	}
	var chutes, watch []string
	for _, n := range in.soldiers {
		guid := rushGUID(n)
		delay, found, err := l.parachute(guid)
		if err != nil {
			return nil, nil, err
		}
		if found {
			if _, exists := in.chute[guid]; !exists {
				chutes = append(chutes, guid)
			}
			in.chute[guid] = delay
		}
	}
	if len(chutes) != 0 {
		var names []string
		for _, g := range chutes {
			names = append(names, fmt.Sprintf("%s (%s s)", l.label(g), rushJS(in.chute[g])))
		}
		b.note("spawns: parachuteS = the delay after which the spawned soldier's parachute is enabled (SoldierSpawn OnSpawn -> DelayTrigger(s) -> CharacterStateTrigger.EnableParachute, Delay summed) on the points of %s; these points lie in the air", strings.Join(names, ", "))
	}
	for _, group := range [][]*cqNode{in.soldiers, in.areas, in.vehicles, in.captures} {
		for _, n := range group {
			watch = append(watch, rushGUID(n))
		}
	}
	watch = rushUnique(watch)
	if err := b.partialFalls(watch); err != nil {
		return nil, nil, err
	}
	w := newRushWalker(l, b.stations)
	stages := npArr{}
	var previous rushFall
	for k, stations := range b.stageStations {
		st, err := b.snapshot(in, w)
		if err != nil {
			return nil, nil, err
		}
		var delay any
		if k > 0 {
			delay = b.transition(k, previous)
		}
		for _, mismatch := range st.mismatches {
			b.note("stage %d: %s", k+1, mismatch)
		}
		stationFacts := npArr{}
		for _, s := range stations {
			stationFacts = append(stationFacts, s.facts)
		}
		stages = append(stages, npObj{
			{"name", cqText(l.byGUID[b.order[k]], "Name")}, {"defenderBase", st.bases}, {"stations", stationFacts},
			{"spawns", rushTeamFacts(st.spawns)}, {"combatAreas", rushTeamFacts(st.areas)}, {"attackerAreaDelayS", delay}, {"vehicleSpawns", st.vehicles},
		})
		before := rushState(w, watch)
		log, err := w.fall(stations)
		if err != nil {
			return nil, nil, err
		}
		destruct := 0
		for _, ev := range log {
			if ev.target == (rushOutput{defender, "DestructBase"}) {
				destruct++
			}
		}
		if destruct != 1 {
			return nil, nil, fmt.Errorf("walk: the fall of stage %d (%s) sends %d DestructBase", k+1, l.label(b.order[k]), destruct)
		}
		if k+1 < len(b.order) && !w.enabled[b.order[k+1]] {
			return nil, nil, fmt.Errorf("walk: stage %d counter %s not enabled after stage %d fell", k+2, l.label(b.order[k+1]), k+1)
		}
		previous = rushFall{before, rushState(w, watch), log}
	}
	noAuto, neutral := 0, 0
	for _, n := range in.vehicles {
		if l.boolean(n, "AutoSpawn") != true {
			noAuto++
		}
		if cqTeamIndex(cqText(n, "Team")) < 0 {
			neutral++
		}
	}
	b.note("vehicleSpawns: VehicleSpawnEntityData that are Enabled, not DisableSpawnPointFunctionality'd and AutoSpawn 1 while the stage is active; %d of %d spawners have AutoSpawn 0 (cutscene / event-spawned) and are never listed; team null = TeamNeutral (%d spawners); vehicle = the Vehicle blueprint path without its guid; delayS = SpawnDelay", noAuto, len(in.vehicles), neutral)
	b.auditWalk(w.log)
	return stages, returnS, l.err
}

func (b *rushBuilder) auditWalk(log []rushLog) {
	l := b.level
	off := make(map[string]bool)
	var reenabled []string
	for _, ev := range log {
		g := ev.target.guid
		if ev.kind == "functionality-off" {
			off[g] = true
		} else if ev.target.event == "Enable" && off[g] {
			reenabled = append(reenabled, g)
		}
	}
	reenabled = rushUnique(reenabled)
	if len(reenabled) != 0 {
		var names []string
		for _, g := range reenabled {
			names = append(names, l.label(g))
		}
		b.note("walk: Enable reaches %d vehicle spawner(s) after DisableSpawnPointFunctionality (%s); kept off (assumption)", len(reenabled), strings.Join(names, ", "))
	}
	edges := make(map[string][]rushOutput)
	for _, e := range l.edges {
		edges[e.source.guid] = append(edges[e.source.guid], e.target)
	}
	reach := make(map[string][]string)
	var droppedOrder []string
	dropped := make(map[string][]string)
	vehicleEvents := 0
	for _, ev := range log {
		if ev.kind != "unmodelled" && ev.kind != "external" {
			continue
		}
		g := ev.target.guid
		switch l.typeOf(g) {
		case cqTVeh:
			if ev.kind == "unmodelled" {
				vehicleEvents++
			}
			continue
		case rushLife:
			continue
		}
		hits, cached := reach[g]
		if !cached {
			seen := map[string]bool{g: true}
			stack := []string{g}
			for len(stack) != 0 {
				src := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				for _, dest := range edges[src] {
					if seen[dest.guid] {
						continue
					}
					seen[dest.guid] = true
					if rushGated(l.typeOf(dest.guid)) || b.stations[dest.guid] != "" {
						hits = append(hits, l.label(dest.guid)+"."+dest.event)
					} else {
						stack = append(stack, dest.guid)
					}
				}
			}
			reach[g] = hits
		}
		if len(hits) > 0 {
			key := l.label(g) + "." + ev.target.event
			if _, ok := dropped[key]; !ok {
				droppedOrder = append(droppedOrder, key)
			}
			dropped[key] = hits
		}
	}
	if len(droppedOrder) != 0 {
		var lines []string
		for _, key := range droppedOrder {
			hits := dropped[key]
			unique := rushUnique(hits)
			line := key + " -> " + strings.Join(unique[:min(4, len(unique))], ", ")
			if len(hits) > 4 {
				line += ", ..."
			}
			lines = append(lines, line)
		}
		b.note("walk: %d unmodelled event(s) during stage falls have a downstream path to spawns / areas / capture points / stage counters / stations, NOT followed: %s", len(lines), strings.Join(lines, "; "))
	} else {
		b.note("walk: no unmodelled event of a stage fall (Destroy of other objects, cutscenes, sounds, effects, ...) has any downstream path to a spawn, area, capture point, stage counter or station")
	}
	if vehicleEvents != 0 {
		b.note("walk: %d Spawn / UnSpawnVehicle events reach vehicle spawners during stage falls (recorded, not modelled)", vehicleEvents)
	}
}

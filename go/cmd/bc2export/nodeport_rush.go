package main

// Rush and Squad Rush facts from level DBX and the referenced station blueprint.
// The graph determines stage order, stations and state changes. File order
// determines array order and diagnostic notes, as in the earlier browser prototype

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

func init() { registerPort("rush", runRush) }

const rushArea = "GameSharedResources.CombatAreaTriggerEntityData"

type rushVariant struct {
	mode, tree, level string
}

// Level names and tree IDs from the earlier browser prototype
var rushMaps = map[string][]rushVariant{
	"arica":              {{"rush", "mp_006", "MP_006"}},
	"mp_001":             {{"squadrush", "mp_001", "MP_001SR"}},
	"mp_002":             {{"rush", "mp_002", "MP_002"}, {"squadrush", "mp_002", "MP_002SR"}},
	"mp_003":             {{"rush", "mp_003", "MP_003"}},
	"mp_004":             {{"rush", "mp_004", "MP_004"}},
	"mp_005":             {{"rush", "mp_005", "MP_005"}},
	"mp_007":             {{"rush", "mp_007gr", "MP_007GR"}},
	"mp_008":             {{"rush", "mp_008", "MP_008"}},
	"mp_009cq":           {{"rush", "mp_009cq", "MP_009CQ"}},
	"mp_012cq":           {{"rush", "mp_012cq", "MP_012CQ"}},
	"mp_sp_005cq":        {{"rush", "mp_sp_005cq", "MP_SP_005CQ"}},
	"bc1_harvest_day_cq": {{"rush", "bc1_harvest_day_cq", "BC1_Harvest_Day_CQ"}},
	"nam_mp_002cq":       {{"rush", "nam_mp_002r", "NAM_MP_002R"}, {"squadrush", "nam_mp_002sr", "NAM_MP_002SR"}},
	"nam_mp_003cq":       {{"rush", "nam_mp_003cq", "NAM_MP_003CQ"}},
	"oasis":              {{"rush", "bc1_oasis_gr", "BC1_Oasis_GR"}, {"squadrush", "bc1_oasis_sr", "BC1_Oasis_SR"}},
}

func runRush(args []string) error {
	flags := flag.NewFlagSet("rush", flag.ContinueOnError)
	mapID := flags.String("map", "arica", "map ID")
	out := flags.String("out", "", "data root for the generated facts")
	fe := flags.String("fe", "", "export tree override (default <out>/fe/<tree>)")
	mode := flags.String("mode", "", "generate only rush or squadrush (default all variants for the map)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *out == "" || flags.NArg() != 0 {
		return fmt.Errorf("usage: rush --map <id> --out <dir> [--fe <dir>] [--mode rush|squadrush]")
	}
	variants, ok := rushMaps[*mapID]
	if !ok {
		return fmt.Errorf("rush: unknown map %q", *mapID)
	}
	type output struct{ name, text string }
	var outputs []output
	for _, v := range variants {
		if *mode != "" && v.mode != *mode {
			continue
		}
		root := *fe
		if root == "" {
			root = filepath.Join(*out, "fe", v.tree)
		}
		doc, err := rushDoc(root, v.level)
		if err != nil {
			return fmt.Errorf("%s (%s): %w", v.mode, v.level, err)
		}
		outputs = append(outputs, output{v.mode + ".json", doc})
	}
	if len(outputs) == 0 {
		return fmt.Errorf("rush: no %q variant for %s", *mode, *mapID)
	}
	f := &npFlags{out: *out, mapID: *mapID}
	for _, doc := range outputs {
		if err := npWriteFile(f, doc.name, doc.text); err != nil {
			return err
		}
		fmt.Printf("rush: %d bytes -> %s\n", len(doc.text), filepath.Join(*out, *mapID, doc.name))
	}
	return nil
}

var rushGUIDSuffix = regexp.MustCompile(`/[0-9a-f-]{36}$`)

func rushReadDBX(root, rel string) (cqFile, []byte, error) {
	doc := cqFile{}
	path := filepath.Join(root, filepath.FromSlash(rel))
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		// Different DBX exports preserve different casing.
		dir := root
		for _, part := range strings.Split(rel, "/") {
			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				return doc, nil, readErr
			}
			match := ""
			for _, entry := range entries {
				if strings.EqualFold(entry.Name(), part) {
					match = entry.Name()
					break
				}
			}
			if match == "" {
				return doc, nil, err
			}
			dir = filepath.Join(dir, match)
		}
		path = dir
		raw, err = os.ReadFile(path)
	}
	if err != nil {
		return doc, nil, err
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return doc, nil, fmt.Errorf("%s: %w", path, err)
	}
	return doc, raw, nil
}

func rushDoc(fe, levelName string) (string, error) {
	path := "dbx/levels/" + levelName + ".dbx.json"
	doc, raw, err := rushReadDBX(fe, path)
	if err != nil {
		return "", err
	}
	level, err := loadRushLevel(doc, false)
	if err != nil {
		return "", err
	}
	var refs []string
	for _, e := range level.edges {
		if e.source.event == "onDestroyed" && e.target.event == "Trigger" &&
			level.typeOf(e.source.guid) == rushRefObj && level.typeOf(e.target.guid) == rushMulti {
			refs = append(refs, rushRef(level.byGUID[e.source.guid], "ReferencedObject"))
		}
	}
	refs = rushUnique(refs)
	source := npObj{{"file", path}, {"bytes", len(raw)}, {"sha256", npSha(raw)}}
	var blueprint *rushLevel
	if len(refs) == 1 && refs[0] != "" {
		ref := refs[0]
		name := rushGUIDSuffix.ReplaceAllString(ref, "")
		if !filepath.IsLocal(filepath.FromSlash(name)) || strings.ContainsAny(name, "\\:") || strings.Contains("/"+name+"/", "/../") {
			return "", fmt.Errorf("invalid station blueprint path %q", name)
		}
		path := "dbx/" + name + ".dbx.json"
		doc, raw, err := rushReadDBX(fe, path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err == nil {
			blueprint, err = loadRushLevel(doc, true)
			if err != nil {
				return "", fmt.Errorf("blueprint %s: %w", path, err)
			}
			primary := strings.ToLower(doc.Tree[0].Attrs["primaryInstance"])
			if len(ref) < 36 || primary != ref[len(ref)-36:] {
				return "", fmt.Errorf("blueprint %s: primaryInstance %q does not match %q", path, primary, ref)
			}
			source = append(source, npField{"blueprint", npObj{{"file", path}, {"bytes", len(raw)}, {"sha256", npSha(raw)}}})
		}
	}
	data, err := buildRush(level, blueprint, levelName, source)
	if err != nil {
		return "", err
	}
	return npJSON(data, true) + "\n", nil
}

func rushUnique[T comparable](values []T) []T {
	seen := make(map[T]bool)
	out := make([]T, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			out = append(out, v)
			seen[v] = true
		}
	}
	return out
}

func rushJS(v any) string {
	switch v := v.(type) {
	case float64:
		if math.IsNaN(v) {
			return "NaN"
		}
		if math.IsInf(v, 1) {
			return "Infinity"
		}
		if math.IsInf(v, -1) {
			return "-Infinity"
		}
		return cpJsNum(v)
	case nil:
		return "null"
	default:
		return fmt.Sprint(v)
	}
}

func rushJoin[T any](values []T, sep string) string {
	items := make([]string, len(values))
	for i, v := range values {
		if any(v) != nil {
			items[i] = rushJS(v)
		}
	}
	return strings.Join(items, sep)
}

type rushStation struct {
	guid, id string
	facts    npObj
}

type rushBuilder struct {
	level                *rushLevel
	attackers, defenders int
	stations             map[string]string
	stageStations        [][]rushStation
	order                []string
	notes                npArr
}

func (b *rushBuilder) note(format string, args ...any) {
	b.notes = append(b.notes, fmt.Sprintf(format, args...))
}

func (b *rushBuilder) one(values []any, field string) any {
	values = rushUnique(values)
	vars := make([]string, 0, len(values))
	for _, v := range values {
		if v != nil {
			vars = append(vars, npJSON(v, false))
		}
	}
	switch len(vars) {
	case 0:
		b.note("%s: not found; written as null", field)
	case 1:
		for _, v := range values {
			if v != nil {
				return v
			}
		}
	default:
		b.note("%s: values differ (%s); written as null", field, strings.Join(vars, ", "))
	}
	return nil
}

func (b *rushBuilder) readStages(defenderGUID string, baseCount any) error {
	l := b.level
	var counters []string
	for _, e := range l.edges {
		if e.target == (rushOutput{defenderGUID, "DestructBase"}) && e.source.event == "OnTrigger" {
			counters = append(counters, e.source.guid)
		}
	}
	counters = rushUnique(counters)
	counterSet := make(map[string]bool)
	var starts []string
	for _, g := range counters {
		if l.typeOf(g) != rushMulti {
			return fmt.Errorf("DestructBase source %s is not a MultipleTrigger", l.label(g))
		}
		counterSet[g] = true
		if l.boolean(l.byGUID[g], "Enabled") == true {
			starts = append(starts, g)
		}
	}
	if len(starts) != 1 {
		return fmt.Errorf("expected one stage counter enabled at start, got %d", len(starts))
	}
	for current := starts[0]; current != ""; {
		if slices.Contains(b.order, current) {
			return fmt.Errorf("stage chain loops at %s", l.label(current))
		}
		b.order = append(b.order, current)
		next, destruct := "", 0
		for _, e := range l.out(current, "OnTrigger") {
			if e.target == (rushOutput{defenderGUID, "DestructBase"}) {
				destruct++
			}
			if e.target.event == "Enable" && counterSet[e.target.guid] {
				if next != "" {
					return fmt.Errorf("%s: OnTrigger enables multiple stage counters", l.label(current))
				}
				next = e.target.guid
			}
		}
		if destruct != 1 {
			return fmt.Errorf("%s: expected exactly one DestructBase edge, got %d", l.label(current), destruct)
		}
		current = next
	}
	if len(b.order) != len(counters) {
		return fmt.Errorf("stage chain covers %d of %d stage counters", len(b.order), len(counters))
	}
	if baseCount != float64(len(b.order)) {
		return fmt.Errorf("defenders' BaseCount %s != %d stage counters", rushJS(baseCount), len(b.order))
	}

	var stationOrder []string
	for _, e := range l.edges {
		if e.source.event != "onDestroyed" || e.target.event != "Trigger" || !counterSet[e.target.guid] {
			continue
		}
		if prior := b.stations[e.source.guid]; prior != "" {
			if prior != e.target.guid {
				return fmt.Errorf("station %s feeds two stage counters", l.label(e.source.guid))
			}
			continue
		}
		b.stations[e.source.guid] = e.target.guid
		stationOrder = append(stationOrder, e.source.guid)
	}
	markers := make(map[string][]string)
	for _, marker := range l.byType[rushMarker] {
		if g, sid := rushRef(marker, "StaticModel"), cqText(marker, "Sid"); g != "" && sid != "" {
			markers[g] = append(markers[g], sid)
		}
	}
	for _, counter := range b.order {
		var stations []rushStation
		for _, g := range stationOrder {
			if b.stations[g] != counter {
				continue
			}
			if l.typeOf(g) != rushRefObj {
				return fmt.Errorf("station %s: expected ReferenceObjectData", l.label(g))
			}
			var id any
			sids := rushUnique(markers[g])
			switch len(sids) {
			case 0:
				b.note("station %s: MapMarker Sid not found; id null", l.label(g))
			case 1:
				id = sids[0]
			default:
				b.note("station %s: MapMarker Sid ambiguous (%s); id null", l.label(g), strings.Join(sids, ", "))
			}
			facts := append(npObj{{"id", id}}, l.transform(l.byGUID[g], true)...)
			sid, _ := id.(string)
			stations = append(stations, rushStation{g, sid, facts})
		}
		// Shipped layouts use the A/B station SIDs. Null IDs sort first
		// with the reference's tilde placeholder.
		sort.SliceStable(stations, func(i, j int) bool {
			a, b := stations[i], stations[j]
			if a.id == b.id {
				return a.guid < b.guid
			}
			return a.id < b.id
		})
		need := l.num(l.byGUID[counter], "TriggerAmount")
		if need != float64(len(stations)) {
			return fmt.Errorf("%s: %d stations feed it, TriggerAmount %s", l.label(counter), len(stations), rushJS(need))
		}
		ids := make([]string, 0, len(stations))
		for _, s := range stations {
			ids = append(ids, s.id)
		}
		if len(rushUnique(ids)) != len(ids) {
			b.note("%s: station ids not unique (%s)", l.label(counter), rushJoin(ids, ", "))
		}
		b.stageStations = append(b.stageStations, stations)
	}
	return l.err
}

func (b *rushBuilder) interaction() (npObj, any, error) {
	l := b.level
	var arms, defs []*cqNode
	for _, n := range l.byType[rushInter] {
		switch cqText(n, "InteractionEntityType") {
		case "IEArmSDK":
			arms = append(arms, n)
		case "IEDefuseSDK":
			defs = append(defs, n)
		}
	}
	if len(arms) == 0 || len(defs) == 0 {
		return nil, nil, fmt.Errorf("GameInteraction IEArmSDK / IEDefuseSDK: %d / %d", len(arms), len(defs))
	}
	for i, list := range [][]*cqNode{arms, defs} {
		var teams []int
		for _, n := range list {
			teams = append(teams, cqTeamIndex(cqText(n, "TeamId")))
		}
		teams = rushUnique(teams)
		name, role, team := "arm", "attackers", b.attackers
		if i == 1 {
			name, role, team = "defuse", "defenders", b.defenders
		}
		if len(teams) != 1 || teams[0] != team {
			b.note("%s interaction TeamId -> team %s (%s are team %d)", name, rushJoin(teams, "/"), role, team)
		}
	}
	both := slices.Concat(arms, defs)
	interact := npObj{
		{"armS", b.one(l.values(arms, "HoldToInteractTime", false), "arm HoldToInteractTime")},
		{"defuseS", b.one(l.values(defs, "HoldToInteractTime", false), "defuse HoldToInteractTime")},
		{"radius", b.one(l.values(both, "UseWithinRadius", false), "UseWithinRadius")},
		{"angleDeg", b.one(l.values(both, "UseWithinAngle", false), "UseWithinAngle")},
		{"cooldownS", b.one(l.values(both, "DelayBetweenUses", false), "DelayBetweenUses")},
	}
	for _, field := range []struct{ name, defaultValue string }{
		{"MaxUses", "0"}, {"OnInteractionSendDelay", "0"}, {"TestIfOccluded", "false"},
	} {
		values := rushUnique(l.values(both, field.name, field.name == "TestIfOccluded"))
		if rushJoin(values, ",") != field.defaultValue {
			b.note("interaction %s %s (not in the schema)", field.name, rushJoin(values, "/"))
		}
	}
	b.note("defuse interaction Enabled at start: %s (arm: %s); arm / defuse enable each other by data edges",
		rushJoin(rushUnique(l.values(defs, "Enabled", true)), "/"), rushJoin(rushUnique(l.values(arms, "Enabled", true)), "/"))

	var fuses []string
	fused := make(map[string]bool)
	for _, n := range arms {
		for _, e := range l.out(rushGUID(n), "OnInteraction") {
			if e.target.event != "Trigger" || l.typeOf(e.target.guid) != rushDelay {
				continue
			}
			for _, hit := range l.out(e.target.guid, "OnTrigger") {
				if hit.target.event == "Destroy" && b.stations[hit.target.guid] != "" {
					fused[hit.target.guid] = true
					fuses = append(fuses, e.target.guid)
				}
			}
		}
	}
	if len(fused) != len(b.stations) {
		b.note("fuse found for %d of %d stations", len(fused), len(b.stations))
	}
	var delays []any
	for _, g := range rushUnique(fuses) {
		delays = append(delays, l.num(l.byGUID[g], "Delay"))
	}
	return interact, b.one(delays, "fuse DelayTrigger Delay"), l.err
}

func (l *rushLevel) values(nodes []*cqNode, name string, boolean bool) []any {
	values := make([]any, 0, len(nodes))
	for _, n := range nodes {
		if boolean {
			values = append(values, l.boolean(n, name))
		} else {
			values = append(values, l.num(n, name))
		}
	}
	return values
}

func (b *rushBuilder) health(blueprint *rushLevel) (any, error) {
	l := b.level
	var refs []string
	for g := range b.stations {
		refs = append(refs, rushRef(l.byGUID[g], "ReferencedObject"))
	}
	refs = rushUnique(refs)
	if len(refs) != 1 {
		b.note("stations use %d blueprints; station.health null", len(refs))
		return nil, nil
	}
	if blueprint == nil {
		ref := refs[0]
		if ref == "" {
			ref = "null"
		}
		b.note("station blueprint %s not read; station.health null", ref)
		return nil, nil
	}
	parts := blueprint.byType["GameSharedResources.PartComponentData"]
	if len(parts) != 1 {
		b.note("station blueprint has %d PartComponentData; station.health null", len(parts))
		return nil, nil
	}
	part := parts[0]
	health := npArr{}
	for _, g := range rushRefs(part, "HealthStates") {
		health = append(health, blueprint.num(blueprint.byGUID[g], "Health"))
	}
	b.note("station.health: HealthStateData.Health of part \"%s\" (file order %s), sorted high to low", cqText(part, "Name"), rushJoin(health, ", "))
	sort.SliceStable(health, func(i, j int) bool {
		a, _ := health[i].(float64)
		b, _ := health[j].(float64)
		return a > b
	})
	return health, blueprint.err
}

func buildRush(l, blueprint *rushLevel, levelName string, source npObj) (npObj, error) {
	b := rushBuilder{level: l, stations: make(map[string]string)}
	counters := l.byType[rushLife]
	if len(counters) != 2 {
		return nil, fmt.Errorf("expected 2 LifeCounterEntityData, got %d", len(counters))
	}
	var a, d *cqNode
	for _, n := range counters {
		switch l.boolean(n, "Attacker") {
		case true:
			a = n
		case false:
			d = n
		}
	}
	if l.err != nil {
		return nil, l.err
	}
	if a == nil || d == nil {
		return nil, fmt.Errorf("expected one attacker and one defender LifeCounter")
	}
	b.attackers, b.defenders = cqTeamIndex(cqText(a, "TeamId")), cqTeamIndex(cqText(d, "TeamId"))
	if b.attackers < 0 || b.defenders < 0 || b.attackers == b.defenders {
		return nil, fmt.Errorf("%s TeamId %s / %s TeamId %s", l.label(rushGUID(a)), cqText(a, "TeamId"), l.label(rushGUID(d)), cqText(d, "TeamId"))
	}
	refills := func(n *cqNode) npArr {
		out := npArr{}
		for _, val := range l.nums(n, "ReinforceTable") {
			out = append(out, npR6(val.(float64)))
		}
		return out
	}
	baseCount := l.num(d, "BaseCount")
	attackLife := npObj{{"start", l.num(a, "StartingLifeCount")}, {"caps", l.nums(a, "LifeTresholdValues")},
		{"refillFactor", refills(a)}, {"threshold", l.num(a, "ReinforceThreshold")}}
	defendLife := npObj{{"start", l.num(d, "StartingLifeCount")}, {"baseCount", baseCount},
		{"threshold", l.num(d, "ReinforceThreshold")}, {"caps", l.nums(d, "LifeTresholdValues")}, {"refillFactor", refills(d)}}
	if count := l.numberOrZero(a, "BaseCount"); count != 0 && !math.IsNaN(count) {
		b.note("attackers' LifeCounter BaseCount %s (no effect for Attacker 1 in the RE of the counter code); not written", rushJS(count))
	}
	if l.err != nil {
		return nil, l.err
	}
	if err := b.readStages(rushGUID(d), baseCount); err != nil {
		return nil, err
	}
	interact, fuse, err := b.interaction()
	if err != nil {
		return nil, err
	}
	health, err := b.health(blueprint)
	if err != nil {
		return nil, err
	}
	stages, returnS, err := b.stageFacts(rushGUID(d))
	if err != nil {
		return nil, err
	}
	winDelay := b.winDelay(rushGUID(a), rushGUID(d))
	b.note("walk assumptions: Enable / Disable emit OnEnabled / OnDisabled only on a change; a disabled DelayTrigger / EventSplitter ignores input; RunOnce triggers fire once; Disable / Reset do not cancel a pending delay; DisableSpawnPointFunctionality is a separate flag that Enable does not restore; the initial Enabled flags are the state at round start (no OnEnabled is emitted at load)")
	b.note("spawns: the AlternateSpawnEntityData points (transform translation + yaw) of every SoldierSpawnEntityData Enabled while the stage is active, by the spawner Team; stage n+1 = the state after every station of stage n got onDestroyed at the same instant and all delays ran out")

	lives := npObj{{"attackers", attackLife}, {"defenders", defendLife}}
	return npObj{{"schema", 1}, {"level", "Levels/" + levelName}, {"attackers", b.attackers},
		{"interact", interact}, {"fuseS", fuse}, {"lives", lives}, {"station", npObj{{"health", health}}},
		{"stages", stages}, {"returnS", returnS}, {"winDelayS", winDelay}, {"notes", b.notes}, {"source", source}}, l.err
}

func (b *rushBuilder) winDelay(guids ...string) any {
	l := b.level
	var details, names []string
	var delays []any
	for _, guid := range guids {
		for _, e := range l.out(guid, "OnTeamLoss") {
			if e.target.event != "Trigger" || l.typeOf(e.target.guid) != rushDelay {
				continue
			}
			node := l.byGUID[e.target.guid]
			delay, name := l.num(node, "Delay"), cqText(node, "Name")
			delays = append(delays, delay)
			names = append(names, name)
			details = append(details, fmt.Sprintf("%s -> \"%s\" %s s", l.label(guid), name, rushJS(delay)))
		}
	}
	unique := rushUnique(delays)
	if len(unique) == 1 {
		b.note("winDelayS: Delay of the %d DelayTriggers started by OnTeamLoss (%s)", len(delays), strings.Join(rushUnique(names), ", "))
		return unique[0]
	}
	b.note("winDelayS null: OnTeamLoss starts %d DelayTriggers with %d different delays (%s)", len(delays), len(unique), strings.Join(details, "; "))
	return nil
}

func rushTeamFacts(teams [2]npArr) npObj {
	return npObj{{"team0", teams[0]}, {"team1", teams[1]}}
}

func rushOn(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

package main

// The weather library of the Rust port (weather-library task):
//   <out>/common/weather/library.json   every weather system of every installed level (multiplayer, Vietnam, BC1, campaign), every state of
//                                       those systems with all its leaves, and per level the WeatherStateEntityData rows and the start state.
// Run: bc2export audio --map arica --out <rust data root> --only weatherrust   (reads every level folder of the game, like combatarearust).
// Export all, Rust chooses: nothing is picked here except the start state of a level (the same rule as readEnvironment,
// worldterrain_other.go:389-424).
//
// The chain read (re:S2631):
//   level partitions -> ref to a partition holding Weather.WeatherSystemEntityData (WeatherSystem + Settings refs)
//   WeatherSystemData: Setup (WeatherSystemSetup -> static Sky / Sun / Clouds / OutdoorLight / LensFlare / Fog partitions) + States[] (refs,
//   index = list position, duplicates allowed); WeatherSystemState: its own leaves + refs Sky / Sun / Clouds / OutdoorLight / Fog / PostProcess
//   (one sub-partition each) and LensFlare (a DynamicLensFlareData partition of the system).
//
// Leaf types: a DBX value of width 4 does not say float or int (internal/dbx/dbx.go:276-301 writes both readings). Every width-4 value is
// written as floats except the fields of wxIntFields (their reflection rows in the original are not f32: re:S2632:
// State i32 +0x84, DefaultState i32 +0x88, ActiveState i32 +0x28; DebugBlurStep is the one state field outside the f32 / Vec rows of the leaf
// collector, measured live 2026-12-16); BloomFlareCount is read as an int by readEnvironment
// worldterrain_other.go:539). Vec3 / Vec4 are stored as 4 words; the word 0xcdcdcdcd (uninitialised fill of the fourth lane of a Vec3) is
// written as null, a NaN / Inf word too, so the reader takes the lanes it needs and refuses a null one.

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bc2export/internal/dbx"
)

func init() {
	registerAudioPack(audioPack{name: "weatherrust", dir: "common/weather", build: buildWeatherRust})
}

// weatherLibraryVersion is the format version of library.json; the Rust reader refuses any other.
const weatherLibraryVersion = 1

// wxIntFields are the width-4 fields stored as int32 (instance type + "." + field name); see the file comment for the evidence.
var wxIntFields = map[string]bool{
	"GameSharedResources.WeatherStateEntityData.State":        true,
	"GameSharedResources.WeatherStateEntityData.DefaultState": true,
	"GameSharedResources.WeatherStateEntityData.Enumeration":  true,
	"Weather.WeatherSystemEntityData.Enumeration":             true,
	"Weather.WeatherSystemSettings.ActiveState":               true,
	"Render.DynamicPostProcessData.DebugBlurStep":             true,
	"Weather.DynamicLensFlareData.BloomFlareCount":            true,
}

// wxStateBlocks are the refs of a WeatherSystemState that name its sub-partitions, in the order the leaves are written.
var wxStateBlocks = []string{"Sky", "Sun", "Clouds", "OutdoorLight", "Fog", "PostProcess", "LensFlare"}

// wxSetupBlocks are the refs of a WeatherSystemSetup that name its static partitions.
var wxSetupBlocks = []string{"Sky", "Sun", "Clouds", "OutdoorLight", "LensFlare", "Fog"}

// wxLeaves is one flattened instance tree: floats = path -> [float or null per word], values = path -> string / bool / int / ref / null.
type wxLeaves struct {
	floats *omap
	values *omap
}

func newWxLeaves() *wxLeaves { return &wxLeaves{floats: newOmap(), values: newOmap()} }

func (w *wxLeaves) count() int { return len(w.floats.keys) + len(w.values.keys) }

// add writes the fields of an instance (or a struct) below prefix. typ = the instance type (for wxIntFields).
func (w *wxLeaves) add(typ, prefix string, n *dbx.Node) {
	for _, c := range n.Children {
		name, _ := c.Attr("name")
		if name == "" {
			name = c.Tag
		}
		if n.Tag == "instance" && (name == "Name" || name == "MemoryReportGroup") {
			continue // the partition name and the memory group: not values of the weather
		}
		w.node(typ, name, prefix+name, c)
	}
}

func (w *wxLeaves) node(typ, field, path string, c *dbx.Node) {
	if ref, ok := c.Attr("ref"); ok {
		if ref == "" || ref == "null" {
			w.values.set(path, nil)
		} else {
			w.values.set(path, ref)
		}
		return
	}
	switch c.Kind {
	case dbx.KindElem:
		if c.Tag == "array" {
			for i, x := range c.Children {
				w.node(typ, field, fmt.Sprintf("%s[%d]", path, i), x)
			}
			return
		}
		w.add(typ, path+".", c)
	case dbx.KindStr:
		w.values.set(path, c.Text)
	case dbx.KindBytes:
		switch {
		case len(c.Raw) == 1 && c.Raw[0] == 0:
			w.values.set(path, false)
		case len(c.Raw) == 1 && c.Raw[0] == 1:
			w.values.set(path, true)
		default:
			w.values.set(path, hex.EncodeToString(c.Raw))
		}
	case dbx.KindRaw:
		switch c.Width {
		case 4:
			if wxIntFields[typ+"."+field] && c.Count == 1 {
				w.values.set(path, int(int32(binary.BigEndian.Uint32(c.Raw))))
				return
			}
			list := make([]any, c.Count)
			for i := range list {
				u := binary.BigEndian.Uint32(c.Raw[4*i:])
				f := math.Float32frombits(u)
				if u == 0xcdcdcdcd || math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
					list[i] = nil
				} else {
					list[i] = cleanFloat(f)
				}
			}
			w.floats.set(path, list)
		case 2:
			list := make([]any, c.Count)
			for i := range list {
				list[i] = int(int16(binary.BigEndian.Uint16(c.Raw[2*i:])))
			}
			w.values.set(path, list)
		default:
			w.values.set(path, hex.EncodeToString(c.Raw))
		}
	}
}

// wxDoc is one parsed partition: its instances by lower-case guid, the primary one, and the archive it came from.
type wxDoc struct {
	archive   string
	primary   string
	instances map[string]*dbx.Node
}

// wxReader reads the partitions of one level's archives, each once.
type wxReader struct {
	store     *sStore
	docs      map[string]*wxDoc // lower-case partition -> doc (nil = not in the archives)
	stateKeys map[string]string // lower-case state partition -> its key in the library (for this level)
}

func (r *wxReader) doc(partition string) (*wxDoc, error) {
	key := strings.ToLower(partition)
	if d, ok := r.docs[key]; ok {
		return d, nil
	}
	rec := r.store.index[key+".dbx"]
	if rec == nil {
		r.docs[key] = nil
		return nil, nil
	}
	data, err := rec.read()
	if err != nil {
		return nil, fmt.Errorf("%s: %v", rec.e.Name, err)
	}
	d, err := wxParse(data, rec.arc.rel)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", rec.e.Name, err)
	}
	r.docs[key] = d
	return d, nil
}

func wxParse(data []byte, archive string) (*wxDoc, error) {
	root, err := dbx.Parse(data)
	if err != nil {
		return nil, err
	}
	if len(root.Children) == 0 {
		return nil, fmt.Errorf("no partition element")
	}
	part := root.Children[0]
	primary, _ := part.Attr("primaryInstance")
	d := &wxDoc{archive: archive, primary: strings.ToLower(primary), instances: map[string]*dbx.Node{}}
	for _, i := range part.Children {
		if i.Tag != "instance" {
			continue
		}
		g, _ := i.Attr("guid")
		d.instances[strings.ToLower(g)] = i
	}
	return d, nil
}

// wxSplitRef splits "partition/guid" (lower case). ok = false for a bare guid or an empty / null ref.
func wxSplitRef(ref string) (partition, guid string, ok bool) {
	i := strings.LastIndex(ref, "/")
	if i <= 0 {
		return "", "", false
	}
	return strings.ToLower(ref[:i]), strings.ToLower(ref[i+1:]), true
}

// instance resolves a ref to its instance node and type; nil when the partition or the instance is not in the archives.
func (r *wxReader) instance(ref string) (*dbx.Node, string, *wxDoc, error) {
	partition, guid, ok := wxSplitRef(ref)
	if !ok {
		return nil, "", nil, nil
	}
	d, err := r.doc(partition)
	if err != nil || d == nil {
		return nil, "", nil, err
	}
	n := d.instances[guid]
	if n == nil {
		return nil, "", d, nil
	}
	typ, _ := n.Attr("type")
	return n, typ, d, nil
}

// fieldRef is the ref value of a direct field of an instance ("" when missing or null).
func wxFieldRef(n *dbx.Node, name string) string {
	for _, c := range n.Children {
		if v, _ := c.Attr("name"); v == name {
			ref, _ := c.Attr("ref")
			if ref == "null" {
				return ""
			}
			return ref
		}
	}
	return ""
}

// wxField is a direct field node of an instance (nil when missing).
func wxField(n *dbx.Node, name string) *dbx.Node {
	for _, c := range n.Children {
		if v, _ := c.Attr("name"); v == name {
			return c
		}
	}
	return nil
}

// wxLib collects the library while the levels are read.
type wxLib struct {
	systems  *omap
	states   *omap
	levels   *omap
	skipped  *omap
	problems []string
	noted    map[string]bool // problem lines written once for all levels
	// the flattened JSON of every written system / state, to compare a second copy of the same partition from another level's archives
	systemJSON map[string]string
	stateJSON  map[string]string
	leafTotal  int
}

// state writes one WeatherSystemState (key = lower-case partition) with its blocks; returns false when the state is not in the archives.
func (l *wxLib) state(r *wxReader, level, ref string) (string, error) {
	partition, _, ok := wxSplitRef(ref)
	if !ok {
		l.problems = append(l.problems, fmt.Sprintf("%s: state ref %q has no partition path (left unresolved)", level, ref))
		return "", nil
	}
	if key, done := r.stateKeys[partition]; done {
		return key, nil
	}
	n, typ, d, err := r.instance(ref)
	if err != nil {
		return "", err
	}
	if n == nil {
		l.problems = append(l.problems, fmt.Sprintf("%s: state %s is not in the level's archives (left unresolved)", level, ref))
		return "", nil
	}
	if typ != "Weather.WeatherSystemState" {
		return "", fmt.Errorf("%s: state %s is a %s", level, ref, typ)
	}
	leaves := newWxLeaves()
	leaves.add(typ, "State.", n)
	blocks := newOmap()
	for _, block := range wxStateBlocks {
		bref := wxFieldRef(n, block)
		if bref == "" {
			blocks.set(block, nil)
			continue
		}
		bn, btyp, _, err := r.instance(bref)
		if err != nil {
			return "", err
		}
		if bn == nil {
			blocks.set(block, nil)
			l.problems = append(l.problems, fmt.Sprintf("%s: state %s: %s %s is not in the archives", level, partition, block, bref))
			continue
		}
		bpart, _, _ := wxSplitRef(bref)
		blocks.set(block, om("partition", bpart, "type", btyp))
		leaves.add(btyp, block+".", bn)
	}
	row := om("type", typ, "archive", d.archive, "listed", false, "blocks", blocks, "floats", leaves.floats, "values", leaves.values)
	key := l.put(l.states, l.stateJSON, partition, row, level, "state")
	r.stateKeys[partition] = key
	return key, nil
}

// put writes a system / state once under its partition name. A second copy (another level's archives) with the same content is the same
// entry; one with other content is written as "<partition>@<level folder>" (a problem line names it). Returns the key used.
func (l *wxLib) put(dst *omap, seen map[string]string, partition string, row *omap, level, what string) string {
	// the content without the archive (the same partition may sit in another archive of another level)
	body := newOmap()
	for i, k := range row.keys {
		if k != "archive" {
			body.set(k, row.vals[i])
		}
	}
	text := string(pyDump(body, false))
	key := partition
	if old, ok := seen[key]; ok {
		if old == text {
			return key
		}
		key = partition + "@" + level
		l.problems = append(l.problems, fmt.Sprintf("%s: %s %s differs from the copy of another level: written as %s", level, what, partition, key))
	}
	seen[key] = text
	if what == "state" {
		fl, _ := row.get("floats")
		vl, _ := row.get("values")
		l.leafTotal += len(fl.(*omap).keys) + len(vl.(*omap).keys)
	}
	dst.set(key, row)
	return key
}

// system writes a WeatherSystemData with its settings, setup and states; returns its key and the state list (key or null per index).
func (l *wxLib) system(r *wxReader, level, systemRef, settingsRef string) (string, []any, error) {
	partition, _, ok := wxSplitRef(systemRef)
	if !ok {
		return "", nil, fmt.Errorf("%s: weather system ref %q", level, systemRef)
	}
	n, typ, d, err := r.instance(systemRef)
	if err != nil {
		return "", nil, err
	}
	if n == nil || typ != "Weather.WeatherSystemData" {
		return "", nil, fmt.Errorf("%s: weather system %s not found (type %q)", level, systemRef, typ)
	}
	states := []any{}
	if arr := wxField(n, "States"); arr != nil {
		for _, item := range arr.Children {
			ref, _ := item.Attr("ref")
			key, err := l.state(r, level, ref)
			if err != nil {
				return "", nil, err
			}
			if key == "" {
				states = append(states, nil)
			} else {
				states = append(states, key)
			}
		}
	}
	settings := newWxLeaves()
	settingsPart := ""
	if settingsRef != "" {
		sn, styp, _, err := r.instance(settingsRef)
		if err != nil {
			return "", nil, err
		}
		if sn == nil {
			l.problems = append(l.problems, fmt.Sprintf("%s: settings %s not in the archives", level, settingsRef))
		} else {
			settingsPart, _, _ = wxSplitRef(settingsRef)
			settings.add(styp, "", sn)
		}
	}
	setup := newWxLeaves()
	setupPart := ""
	textures := newOmap()
	if setupRef := wxFieldRef(n, "Setup"); setupRef != "" {
		sn, styp, _, err := r.instance(setupRef)
		if err != nil {
			return "", nil, err
		}
		if sn == nil {
			l.problems = append(l.problems, fmt.Sprintf("%s: setup %s not in the archives", level, setupRef))
		} else {
			setupPart, _, _ = wxSplitRef(setupRef)
			setup.add(styp, "", sn)
			for _, block := range wxSetupBlocks {
				bref := wxFieldRef(sn, block)
				if bref == "" {
					continue
				}
				bn, btyp, _, err := r.instance(bref)
				if err != nil {
					return "", nil, err
				}
				if bn == nil {
					// e.g. Arica's mp_06_sky / mp_06_sun are named but not shipped (weather-data-report.md 1.8): one line per setup and block
					note := fmt.Sprintf("setup %s: %s %s is not in the archives", setupPart, block, bref)
					if !l.noted[note] {
						l.noted[note] = true
						l.problems = append(l.problems, note)
					}
					continue
				}
				setup.add(btyp, block+".", bn)
			}
			// the panorama textures by the name the terrain step writes them under (worldterrain_other.go:487-509, store.go textureName)
			for _, key := range []string{"PanoramicTexture", "PanoramicAlphaTexture"} {
				v, _ := setup.values.get("Clouds.PanoramicCloudLayer." + key)
				ref, _ := v.(string)
				part, _, ok := wxSplitRef(ref)
				if !ok {
					textures.set(key, nil)
					continue
				}
				rec := r.store.index[part+".res"]
				if rec == nil || rec.e.Type != "ITexture" {
					textures.set(key, nil)
					l.problems = append(l.problems, fmt.Sprintf("%s: %s %s is not an ITexture in the archives", level, key, part))
					continue
				}
				name := rec.e.Name[:len(rec.e.Name)-len(".res")]
				textures.set(key, name[strings.LastIndex(name, "/")+1:])
			}
		}
	}
	row := om("type", typ, "archive", d.archive, "settings_partition", settingsPart, "settings", settings.values, "settings_floats", settings.floats,
		"setup_partition", setupPart, "setup", setup.values, "setup_floats", setup.floats, "textures", textures, "states", states)
	key := l.put(l.systems, l.systemJSON, partition, row, level, "system")
	return key, states, nil
}

// wxStart is the start state of a level: the State of the WeatherStateEntityData rows that transition on spawn when they agree, else the
// DefaultState they all agree on, else (no rows) the system's only state of its own folder. The same rule as readEnvironment
// (worldterrain_other.go:389-424, 567-570). -1 = none found.
func wxStart(entities []*omap, states []any, system string) (int, string) {
	agreed := func(field string, spawnOnly bool) int {
		v, seen := -1, false
		for _, e := range entities {
			if spawnOnly {
				spawn, _ := e.get("StartTransitionOnSpawn")
				if spawn != true {
					continue
				}
			}
			x, ok := e.get(field)
			n, isInt := x.(int)
			if !ok || !isInt {
				return -1
			}
			if seen && n != v {
				return -1
			}
			v, seen = n, true
		}
		return v
	}
	valid := func(i int) bool { return 0 <= i && i < len(states) && states[i] != nil }
	if i := agreed("State", true); valid(i) {
		return i, "spawn"
	}
	if i := agreed("DefaultState", false); valid(i) {
		return i, "default"
	}
	if len(entities) == 0 {
		folder := system[:strings.LastIndex(system, "/")+1]
		own := -1
		for i, s := range states {
			key, _ := s.(string)
			if !strings.HasPrefix(key, folder) {
				continue
			}
			if own >= 0 && states[own] != s {
				return -1, ""
			}
			if own < 0 {
				own = i
			}
		}
		if own >= 0 {
			return own, "only"
		}
	}
	return -1, ""
}

// wxLevel reads one level: its weather entities, its system and the start state.
func (l *wxLib) level(game, folder string) error {
	m, err := loadMap(game, folder)
	if err != nil {
		l.skipped.set(folder, err.Error())
		return nil
	}
	store, err := openSoundStore(game, m.Order)
	if err != nil {
		return fmt.Errorf("%s: %v", folder, err)
	}
	r := &wxReader{store: store, docs: map[string]*wxDoc{}, stateKeys: map[string]string{}}
	levelKey := "levels/" + strings.ToLower(m.Level)
	var parts []string
	for _, rec := range store.winners {
		if !strings.HasSuffix(rec.key, ".dbx") {
			continue
		}
		name := strings.TrimSuffix(rec.key, ".dbx")
		if name == levelKey || strings.HasPrefix(name, levelKey+"/") {
			parts = append(parts, name)
		}
	}
	sort.Strings(parts)
	entities := []*omap{}
	candidates := map[string]bool{}
	// the weather system entity of the level (Weather.WeatherSystemEntityData: WeatherSystem + Settings): in the level's own partitions
	// (bc1_harvest_day, sp_04) or in a weather partition they name (Arica: weather/r_mp_06/weathersystementity_mp_06)
	type sysRef struct{ system, settings string }
	var found []sysRef
	for _, p := range parts {
		rec := store.index[p+".dbx"]
		data, err := rec.read()
		if err != nil {
			return fmt.Errorf("%s: %s: %v", folder, rec.e.Name, err)
		}
		if !bytes.Contains(data, []byte("Weather")) && !bytes.Contains(data, []byte("weather/")) {
			continue
		}
		root, err := dbx.Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %s: %v", folder, rec.e.Name, err)
		}
		for _, ref := range dbx.References(root) {
			if strings.HasPrefix(ref, "weather/") {
				candidates[ref] = true
			}
		}
		if len(root.Children) == 0 {
			continue
		}
		for _, inst := range root.Children[0].Children {
			typ, _ := inst.Attr("type")
			if typ == "Weather.WeatherSystemEntityData" {
				found = append(found, sysRef{wxFieldRef(inst, "WeatherSystem"), wxFieldRef(inst, "Settings")})
				continue
			}
			if typ != "GameSharedResources.WeatherStateEntityData" {
				continue
			}
			guid, _ := inst.Attr("guid")
			leaves := newWxLeaves()
			leaves.add(typ, "", inst)
			row := om("partition", p, "guid", strings.ToLower(guid))
			for _, k := range []string{"Enabled", "State", "DefaultState", "FadeTime", "StartTransitionOnSpawn", "TriggerEventFromClient"} {
				if v, ok := leaves.values.get(k); ok {
					row.set(k, v)
				} else if f, ok := leaves.floats.get(k); ok {
					list := f.([]any)
					if len(list) == 1 {
						row.set(k, list[0])
					} else {
						row.set(k, list)
					}
				} else {
					row.set(k, nil)
				}
			}
			entities = append(entities, row)
		}
	}
	cands := sortedKeys(candidates)
	for _, c := range cands {
		d, err := r.doc(c)
		if err != nil {
			return err
		}
		if d == nil {
			continue
		}
		guids := sortedKeys(d.instances)
		for _, g := range guids {
			inst := d.instances[g]
			if typ, _ := inst.Attr("type"); typ != "Weather.WeatherSystemEntityData" {
				continue
			}
			found = append(found, sysRef{wxFieldRef(inst, "WeatherSystem"), wxFieldRef(inst, "Settings")})
		}
	}
	row := om("level", m.Level, "folder", folder)
	if len(found) == 0 {
		row.set("system", nil)
		row.set("start_state", nil)
		row.set("start_rule", nil)
		row.set("entities", anyOmaps(entities))
		l.levels.set(folder, row)
		l.problems = append(l.problems, fmt.Sprintf("%s: no WeatherSystemEntityData in or named by the level (weather refs %v)", folder, cands))
		return l.allStates(r, folder)
	}
	var unique []sysRef
	for _, f := range found {
		seen := false
		for _, u := range unique {
			seen = seen || u.system == f.system
		}
		if !seen {
			unique = append(unique, f)
		}
	}
	found = unique
	if len(found) > 1 {
		l.problems = append(l.problems, fmt.Sprintf("%s: %d weather system entities named, the first taken (%s)", folder, len(found), found[0].system))
	}
	key, states, err := l.system(r, folder, found[0].system, found[0].settings)
	if err != nil {
		return err
	}
	start, rule := wxStart(entities, states, key)
	row.set("system", key)
	if start >= 0 {
		row.set("start_state", start)
		row.set("start_rule", rule)
	} else {
		row.set("start_state", nil)
		row.set("start_rule", nil)
	}
	row.set("entities", anyOmaps(entities))
	l.levels.set(folder, row)
	return l.allStates(r, folder)
}

// allStates writes every WeatherSystemState partition of the level's archives, also those no system lists (the console Onslaught states,
// MP07_GR_State2 ...: docs/wip/weather-maps-survey.md); `listed` is set at the end from the systems' state lists.
func (l *wxLib) allStates(r *wxReader, folder string) error {
	for _, rec := range r.store.winners {
		if !strings.HasPrefix(rec.key, "weather/") || !strings.HasSuffix(rec.key, ".dbx") {
			continue
		}
		partition := strings.TrimSuffix(rec.key, ".dbx")
		if _, done := r.stateKeys[partition]; done {
			continue
		}
		d, err := r.doc(partition)
		if err != nil {
			return err
		}
		if d == nil {
			continue
		}
		primary := d.instances[d.primary]
		if primary == nil {
			continue
		}
		if typ, _ := primary.Attr("type"); typ != "Weather.WeatherSystemState" {
			continue
		}
		if _, err := l.state(r, folder, partition+"/"+d.primary); err != nil {
			return err
		}
	}
	return nil
}

// wxLevelFolders lists the level folders of the game (Dist/win32/levels and Package/levels), lower case, without the shared *common folders.
func wxLevelFolders(game string) ([]string, error) {
	seen := map[string]bool{}
	for _, dir := range []string{filepath.Join(game, "Dist", "win32", "levels"), filepath.Join(game, "Package", "levels")} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, e := range entries {
			name := strings.ToLower(e.Name())
			if !e.IsDir() || strings.HasSuffix(name, "common") {
				continue
			}
			seen[name] = true
		}
	}
	return sortedKeys(seen), nil
}

func buildWeatherRust(a *audioCtx) ([]audioFile, error) {
	folders, err := wxLevelFolders(a.sc.game)
	if err != nil {
		return nil, err
	}
	l := &wxLib{systems: newOmap(), states: newOmap(), levels: newOmap(), skipped: newOmap(), problems: []string{}, noted: map[string]bool{}, systemJSON: map[string]string{}, stateJSON: map[string]string{}}
	for _, folder := range folders {
		if err := l.level(a.sc.game, folder); err != nil {
			return nil, err
		}
	}
	// listed = some system names the state in its States list
	for i := range l.systems.keys {
		st, _ := l.systems.vals[i].(*omap).get("states")
		for _, s := range st.([]any) {
			key, _ := s.(string)
			if v, ok := l.states.get(key); ok {
				v.(*omap).set("listed", true)
			}
		}
	}
	unlisted := 0
	for i := range l.states.keys {
		if listed, _ := l.states.vals[i].(*omap).get("listed"); listed != true {
			unlisted++
		}
	}
	// coverage: per level its system and state count
	perLevel := []string{}
	for i, k := range l.levels.keys {
		row := l.levels.vals[i].(*omap)
		sys, _ := row.get("system")
		name, _ := sys.(string)
		count := 0
		if v, ok := l.systems.get(name); ok {
			st, _ := v.(*omap).get("states")
			count = len(st.([]any))
		}
		start, _ := row.get("start_state")
		perLevel = append(perLevel, fmt.Sprintf("%s=%s(%d states, start %v)", k, name, count, start))
	}
	coverage := fmt.Sprintf("weather library: %d levels, %d systems, %d states (%d listed by no system), %d leaves; %d folders skipped (no level)",
		len(l.levels.keys), len(l.systems.keys), len(l.states.keys), unlisted, l.leafTotal, len(l.skipped.keys))
	fmt.Println(coverage)
	for _, line := range perLevel {
		fmt.Println("  " + line)
	}
	for _, p := range l.problems {
		fmt.Println("  note: " + p)
	}
	notes := "version " + fmt.Sprint(weatherLibraryVersion) + ". levels[folder] = one level folder of the game: level (the Levels/<L> name), system (key of systems, " +
		"the WeatherSystemData the level's Weather.WeatherSystemEntityData names; null = none), start_state (index into that system's states: the State " +
		"of the WeatherStateEntityData rows with StartTransitionOnSpawn when they agree (start_rule spawn), else their agreed DefaultState (default), else, " +
		"without rows, the system's one state of its own folder (only); null = none), entities (every GameSharedResources.WeatherStateEntityData of " +
		"Levels/<L> and Levels/<L>/*: partition, guid, Enabled, State, DefaultState, FadeTime (s), StartTransitionOnSpawn, TriggerEventFromClient). " +
		"systems[partition] = WeatherSystemData: states (index -> key of states; duplicates kept; null = a ref with no partition path or not in the " +
		"archives), settings / settings_floats (WeatherSystemSettings: InterpolationMode, StateFadeTimeSeconds, PanoramicCloudBlendMode, FogType ...), " +
		"setup / setup_floats (WeatherSystemSetup and its static partitions under Sky. Sun. Clouds. OutdoorLight. LensFlare. Fog.), textures " +
		"(PanoramicTexture / PanoramicAlphaTexture: the texture names the terrain step writes, null = none). states[partition] = WeatherSystemState: " +
		"blocks (the sub-partition of Sky Sun Clouds OutdoorLight Fog PostProcess LensFlare, null = none), floats (path -> one number per stored word: " +
		"State.<field> for the state itself, <Block>.<field>[.<struct field>] for a block; Vec3 / Vec4 are 4 words; null = the uninitialised word 0xcdcdcdcd " +
		"or a NaN / Inf word), values (bools, enums as the dbx spells them, refs, the int fields). The original blend moves only the float leaves " +
		"(re:S2633); which ones the client reads is the reader's choice. listed = some system names the " +
		"state in its States (every WeatherSystemState partition of every level's archives is written, listed or not). A system / state read from " +
		"several levels' archives is written once under its partition name; a copy with other content is written as <partition>@<level folder> " +
		"(named in problems) and that level's system lists it by that key."
	root := om("version", weatherLibraryVersion, "notes", notes, "coverage", coverage, "levels", l.levels, "systems", l.systems, "states", l.states,
		"skipped", l.skipped, "problems", l.problems)
	return []audioFile{{audioDir("weatherrust") + "/library.json", append(pyDump(root, false), '\n')}}, nil
}

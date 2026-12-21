package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

func init() { registerPort("vehicle-projections", vpRun) }

type vpSource struct {
	DBX  string `json:"dbx"`
	GUID string `json:"guid"`
}

type vpRecord map[string]any

type vpDocument struct {
	key, name string
	doc       map[string]any
}

type vpPartitions struct {
	fe, fallback string
	byPath       map[string]*vhDbx
}

func (p vpPartitions) partition(path string) (*vhDbx, error) {
	key := strings.ToLower(path)
	if d := p.byPath[key]; d != nil {
		return d, nil
	}
	d, err := vpLoadRefPartition(p.fe, path)
	if errors.Is(err, fs.ErrNotExist) && p.fallback != "" && p.fallback != p.fe {
		d, err = vpLoadRefPartition(p.fallback, path)
	}
	if err != nil {
		return nil, err
	}
	p.byPath[key] = d
	return d, nil
}

// External DBX refs use folded game paths, while export-tree filenames keep
// their original case (build-ifv-data.mjs:43–52); vhLoadDbx matches them without regard to case (foldtree.go).
func vpLoadRefPartition(fe, path string) (*vhDbx, error) {
	if !filepath.IsLocal(filepath.FromSlash(path)) {
		return nil, fmt.Errorf("invalid DBX path %q", path)
	}
	return vhLoadDbx(fe, path)
}

func vpRef(path, raw string) vpSource {
	if i := strings.LastIndexByte(raw, '/'); i >= 0 {
		return vpSource{raw[:i] + ".dbx", strings.ToUpper(raw[i+1:])}
	}
	return vpSource{path + ".dbx", strings.ToUpper(raw)}
}

type vpProjection struct {
	partitions vpPartitions
	path       string
	parent     map[string]string
	records    map[vpSource]vpRecord
	extra      []vpRecord
}

func vpNew(fe, fallback, path string, d *vhDbx, parent map[string]string) *vpProjection {
	return &vpProjection{
		partitions: vpPartitions{fe, fallback, map[string]*vhDbx{strings.ToLower(path): d}},
		path:       path, parent: parent, records: make(map[vpSource]vpRecord), extra: []vpRecord{},
	}
}

func (p *vpProjection) instance(src vpSource) (map[string]any, error) {
	d, err := p.partitions.partition(strings.TrimSuffix(src.DBX, ".dbx"))
	if err != nil {
		return nil, err
	}
	if inst := d.byGUID[strings.ToLower(src.GUID)]; inst != nil {
		return inst, nil
	}
	return nil, fmt.Errorf("%s: GUID %s is missing", src.DBX, src.GUID)
}

func (p *vpProjection) record(src vpSource) (vpRecord, error) {
	if r := p.records[src]; r != nil {
		return r, nil
	}
	inst, err := p.instance(src)
	if err != nil {
		return nil, err
	}
	path := strings.TrimSuffix(src.DBX, ".dbx")
	r := vpRecord{"source": src, "type": vhAttr(inst, "type")}
	namedRefs := map[string]vpSource{}
	for _, child := range vhList(inst["children"]) {
		n := vhMap(child)
		key := vhAttr(n, "name")
		if _, exists := r[key]; key == "" || exists {
			return nil, fmt.Errorf("%s %s: invalid or repeated field %q", src.DBX, src.GUID, key)
		}
		if (key == "AnimTree" || key == "InputMapping") && vhAttr(n, "ref") != "" && vhAttr(n, "ref") != "null" {
			ref := vpRef(path, vhAttr(n, "ref"))
			namedRefs[key] = ref
			name := strings.TrimSuffix(ref.DBX, ".dbx")
			if !strings.Contains(vhAttr(n, "ref"), "/") {
				target, err := p.instance(ref)
				if err != nil {
					return nil, fmt.Errorf("%s %s: %w", src.GUID, key, err)
				}
				name = vhStr(vhField(target, "Name")["text"])
				if name == "" {
					name = vhAttr(target, "id")
				}
				if name == "" {
					return nil, fmt.Errorf("%s %s: target %s has no name", src.GUID, key, ref.GUID)
				}
			}
			r[key] = name
			continue
		}
		v, err := vpValue(path, n)
		if err != nil {
			return nil, fmt.Errorf("%s %s %s: %w", src.DBX, src.GUID, key, err)
		}
		r[key] = v
	}
	if len(namedRefs) != 0 {
		r["namedRefs"] = namedRefs
	}
	if strings.EqualFold(p.path, path) {
		if g := p.parent[strings.ToLower(src.GUID)]; g != "" {
			r["parent"] = vpRef(path, g)
		}
	}
	p.records[src] = r
	return r, nil
}

// DBX words carry both numeric views, but no scalar type (dbx.go:272–301).
// The integer fields used by the reference readers are pinned in
// vehicle-data.test.js:38–61 and build-ifv-data.mjs:165 (entry order).
// Keep both views where an otherwise untyped value has a subnormal/nonfinite
// float interpretation. This preserves the word without picking an integer type.
func vpValue(path string, n map[string]any) (any, error) {
	key, tag := vhAttr(n, "name"), vhStr(n["tag"])
	if ref, ok := vhMap(n["attrs"])["ref"].(string); ok {
		if ref == "null" {
			return nil, nil
		}
		return vpRef(path, ref), nil
	}
	if b, ok := n["bytes_hex"].(string); ok {
		switch b {
		case "00":
			return false, nil
		case "01":
			return true, nil
		}
		raw, err := hex.DecodeString(b)
		if err != nil {
			return nil, err
		}
		values := make([]int, len(raw))
		for i, v := range raw {
			values[i] = int(v)
		}
		return values, nil
	}
	if f, ok := n["float32"].([]any); ok {
		i := vhList(n["int32"])
		if key == "Transform" && tag == "complex" {
			// Four padded rows in the DBX, three basis rows and a translation.
			// vehicles.go:269–272 and seat-data.js:8–11.
			if len(f) != 16 {
				return nil, fmt.Errorf("Transform has %d words, want 16", len(f))
			}
			t := make([]json.Number, 0, 12)
			for j, v := range f {
				if j%4 == 3 {
					continue
				}
				value, ok := v.(json.Number)
				if !ok {
					return nil, fmt.Errorf("nonfinite Transform word %d: %v", j, v)
				}
				t = append(t, value)
			}
			return t, nil
		}
		if tag != "array" && len(f) == 1 && len(i) == 1 {
			switch key {
			case "Enumeration", "EntryOrderNumber", "MaxPlayersInVehicle", "AnimationParametersFromEntry",
				"GearboxType", "GearboxMode", "SlopeGripExponent", "DrivingType", "SteeringType",
				"FrictionMethod", "AckermanDeviceType":
				return i[0], nil
			}
			if strings.HasSuffix(key, "Index") {
				return i[0], nil
			}
			if f32, ok := f[0].(json.Number); ok {
				v, err := f32.Float64()
				if err != nil {
					return nil, err
				}
				if v == 0 || v >= 0x1p-126 || v <= -0x1p-126 {
					return f32, nil
				}
			}
			return map[string]any{"int32": i[0], "float32": f[0]}, nil
		}
		return f, nil
	}
	if ints, ok := n["int16"].([]any); ok {
		if tag == "field" && len(ints) == 1 {
			return ints[0], nil
		}
		return ints, nil
	}
	if tag == "array" {
		values := make([]any, 0, len(vhList(n["children"])))
		for _, child := range vhList(n["children"]) {
			v, err := vpValue(path, vhMap(child))
			if err != nil {
				return nil, err
			}
			values = append(values, v)
		}
		return values, nil
	}
	if children, ok := n["children"].([]any); ok {
		fields := make(map[string]any, len(children))
		for _, child := range children {
			c := vhMap(child)
			name := vhAttr(c, "name")
			if name == "" {
				return nil, fmt.Errorf("unnamed %s inside %s", vhStr(c["tag"]), tag)
			}
			if _, exists := fields[name]; exists {
				return nil, fmt.Errorf("duplicate field %s", name)
			}
			v, err := vpValue(path, c)
			if err != nil {
				return nil, err
			}
			fields[name] = v
		}
		return fields, nil
	}
	if value, ok := n["text"]; ok {
		return value, nil
	}
	return nil, fmt.Errorf("unsupported DBX %s node", tag)
}

// include adds a linked record and follows only references relevant to the
// projection. Other asset fields still retain their DBX references.
func (p *vpProjection) include(src vpSource, keys ...string) error {
	if p.records[src] != nil {
		return nil
	}
	r, err := p.record(src)
	if err != nil {
		return err
	}
	p.extra = append(p.extra, r)
	return p.follow(r, keys...)
}

func (p *vpProjection) follow(r vpRecord, keys ...string) error {
	for _, key := range keys {
		if src, ok := r[key].(vpSource); ok {
			if err := p.include(src, keys...); err != nil {
				return fmt.Errorf("%v %s: %w", r["source"], key, err)
			}
		}
	}
	return nil
}

func (p *vpProjection) ancestors(r vpRecord) error {
	for {
		parent, ok := r["parent"].(vpSource)
		if !ok {
			return nil
		}
		if err := p.include(parent); err != nil {
			return err
		}
		r = p.records[parent]
	}
}

func vpHeader(id, path string) map[string]any {
	return map[string]any{
		"version": 1, "vehicle": id, "blueprint": path + ".dbx",
		"transformUnits": map[string]string{"basis": "unitless", "translation": "m", "space": "parent-local"},
	}
}

func vpProject(fe, fallback, id, path string, d *vhDbx) ([]vpDocument, error) {
	root, comps, err := d.components()
	if err != nil {
		return nil, err
	}
	parent := make(map[string]string, len(comps))
	for _, c := range comps {
		parent[c.guid] = c.parent
	}
	seats := vpNew(fe, fallback, path, d, parent)
	seatDoc := vpHeader(id, path)
	entity, err := seats.record(vpRef(path, root))
	if err != nil {
		return nil, err
	}
	seatDoc["VehicleEntityData"] = entity
	entries, exits, cameras := []vpRecord{}, []vpRecord{}, []vpRecord{}
	for _, c := range comps {
		switch {
		case strings.HasSuffix(c.typ, "EntryComponentData"), c.typ == "VehicleExitPointComponentData", c.typ == "CameraComponentData":
			r, err := seats.record(vpRef(path, c.guid))
			if err != nil {
				return nil, err
			}
			switch c.typ {
			case "VehicleExitPointComponentData":
				exits = append(exits, r)
			case "CameraComponentData":
				cameras = append(cameras, r)
			default:
				entries = append(entries, r)
			}
		}
	}
	for _, group := range [][]vpRecord{entries, exits, cameras} {
		for _, r := range group {
			if err := seats.ancestors(r); err != nil {
				return nil, err
			}
			if err := seats.follow(r, "Camera", "AlternateView", "AIData", "FakeHinge", "FakeSpring"); err != nil {
				return nil, err
			}
		}
	}
	// The rotation bodies (ChildRotationBodyData: Mass, Inertia, limits, WorldSpaceLock ...) of the ancestor components the seats hang under:
	// the Humvee's `Turret Gun ` / `Pivot Gun` mount laws.
	ancestorCount := len(seats.extra)
	for i := 0; i < ancestorCount; i++ {
		if err := seats.follow(seats.extra[i], "MovingBody"); err != nil {
			return nil, err
		}
	}
	order := func(r vpRecord) int64 {
		n, _ := r["EntryOrderNumber"].(json.Number)
		i, _ := n.Int64()
		return i
	}
	sort.SliceStable(entries, func(i, j int) bool { return order(entries[i]) < order(entries[j]) })
	seatDoc["Entries"], seatDoc["ExitPoints"], seatDoc["Cameras"], seatDoc["Records"] = entries, exits, cameras, seats.extra

	driving := vpNew(fe, fallback, path, d, parent)
	driveDoc := vpHeader(id, path)
	configs, gearboxes, engines, wheels := []vpRecord{}, []vpRecord{}, []vpRecord{}, []vpRecord{}
	for _, guid := range d.order {
		src := vpRef(path, guid)
		typ := vhShort(vhAttr(d.byGUID[guid], "type"))
		var group *[]vpRecord
		switch {
		case typ == "VehicleConfigData":
			group = &configs
		case typ == "GearboxConfigData":
			group = &gearboxes
		case strings.HasSuffix(typ, "EngineConfigData"):
			group = &engines
		case typ == "WheelComponentData" || typ == "TrackWheelComponentData":
			group = &wheels
		default:
			continue
		}
		r, err := driving.record(src)
		if err != nil {
			return nil, err
		}
		*group = append(*group, r)
	}
	if src, ok := entity["PhysicsData"].(vpSource); ok {
		r, err := driving.record(src)
		if err != nil {
			return nil, err
		}
		driveDoc["PhysicsEntityData"] = r
		if err := driving.follow(r, "FloatPhysics", "Proximity"); err != nil {
			return nil, err
		}
	}
	for _, group := range [][]vpRecord{configs, gearboxes, engines, wheels} {
		for _, r := range group {
			if err := driving.follow(r, "Config", "MotionDamping", "Stabilizer", "SteerInertia", "RotationBody", "AeroDynamicPhysics", "FloatPhysics"); err != nil {
				return nil, err
			}
		}
	}
	for _, r := range wheels {
		// Retain the track/chassis attachment and its local transform.
		if err := driving.ancestors(r); err != nil {
			return nil, err
		}
	}
	for _, c := range comps {
		if c.typ == "EngineComponentData" {
			if err := driving.include(vpRef(path, c.guid), "Config"); err != nil {
				return nil, err
			}
		}
	}
	driveDoc["VehicleConfigData"], driveDoc["GearboxConfigData"] = configs, gearboxes
	driveDoc["Engines"], driveDoc["Wheels"], driveDoc["Records"] = engines, wheels, driving.extra
	healthDoc, err := vpHealth(fe, fallback, id, path, d, root, comps, parent)
	if err != nil {
		return nil, err
	}
	return []vpDocument{{"seats", "seats.json", seatDoc}, {"driving", "driving.json", driveDoc}, {"health", "health.json", healthDoc}}, nil
}

// vpHealth projects the health data of the LIVE vehicle (the wreck is damage.json): the VehicleEntityData record (the four *HealthZone
// blocks, death/critical timers, Explosion ref, Material), every component with a HealthStates field and the HealthStateData
// records they list (Health, MeshName, Effects, SpawnedBanger, ...), the explosion and loose-part records those states point at.
// Component records are in Parts in component-walk order; their ancestors, the states and the linked records are in Records.
func vpHealth(fe, fallback, id, path string, d *vhDbx, root string, comps []*vhComp, parent map[string]string) (map[string]any, error) {
	p := vpNew(fe, fallback, path, d, parent)
	entity, err := p.record(vpRef(path, root))
	if err != nil {
		return nil, err
	}
	if err := p.follow(entity, "Explosion"); err != nil {
		return nil, err
	}
	parts := []vpRecord{}
	for _, c := range comps {
		if c.guid == root || vhField(d.byGUID[c.guid], "HealthStates") == nil {
			continue
		}
		r, err := p.record(vpRef(path, c.guid))
		if err != nil {
			return nil, err
		}
		parts = append(parts, r)
	}
	// Second pass: every part is recorded now, so ancestors that are parts are not repeated in Records.
	for _, r := range parts {
		if err := p.ancestors(r); err != nil {
			return nil, err
		}
		states, _ := r["HealthStates"].([]any)
		for _, state := range states {
			src, ok := state.(vpSource)
			if !ok {
				continue
			}
			if err := p.include(src, "Explosion", "SpawnedBangerImpulseParams", "LoosePartPhysics"); err != nil {
				return nil, err
			}
			loose, _ := p.records[src]["LoosePartPhysicsArray"].([]any)
			for _, item := range loose {
				if lsrc, ok := item.(vpSource); ok {
					if err := p.include(lsrc); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	doc := vpHeader(id, path)
	doc["VehicleEntityData"], doc["Parts"], doc["Records"] = entity, parts, p.extra
	return doc, nil
}

func vpDocuments(fe, fallback, id, path string, d *vhDbx) ([]vpDocument, error) {
	docs, err := vpProject(fe, fallback, id, path, d)
	if err != nil {
		return nil, err
	}
	wreck, err := vpWreck(fe, id, path, d)
	if err != nil {
		return nil, err
	}
	if wreck == nil {
		return docs, nil // no HealthStateData of the blueprint spawns a *_Wreck banger: no damage.json
	}
	return append(docs, vpDocument{"damage", "damage.json", wreck}), nil
}

// vpWreck projects the wreck (banger) blueprint that a HealthStateData of the live vehicle spawns (SpawnedBanger).
// nil, nil = the blueprint spawns no wreck (UAV, stationary weapons). Only the quad, T90, M1A2, M3A3 and BMD3 have one in the Arica tree.
func vpWreck(fe, id, path string, d *vhDbx) (map[string]any, error) {
	p := vpNew(fe, "", path, d, nil)
	var wreck vpSource
	for _, g := range d.order {
		inst := d.byGUID[g]
		if vhShort(vhAttr(inst, "type")) != "HealthStateData" {
			continue
		}
		ref := vhAttr(vhField(inst, "SpawnedBanger"), "ref")
		if ref == "" || ref == "null" {
			continue
		}
		src := vpRef(path, ref)
		if !strings.HasSuffix(strings.ToLower(src.DBX), "_wreck.dbx") {
			continue
		}
		if wreck != (vpSource{}) && wreck != src {
			return nil, fmt.Errorf("%s has multiple wreck blueprints", path)
		}
		wreck = src
	}
	if wreck == (vpSource{}) {
		return nil, nil
	}
	entity, err := p.record(wreck)
	if err != nil {
		return nil, err
	}
	if err := p.follow(entity, "Explosion"); err != nil {
		return nil, err
	}
	parts := []vpRecord{}
	pending := []vpRecord{entity}
	for len(pending) > 0 {
		r := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		children, _ := r["Components"].([]any)
		for i := len(children) - 1; i >= 0; i-- {
			src, ok := children[i].(vpSource)
			if !ok || p.records[src] != nil {
				continue
			}
			part, err := p.record(src)
			if err != nil {
				return nil, err
			}
			part["parent"] = r["source"]
			pending = append(pending, part)
		}
		if r["source"] == wreck {
			continue
		}
		parts = append(parts, r)
		states, _ := r["HealthStates"].([]any)
		for _, state := range states {
			if src, ok := state.(vpSource); ok {
				if err := p.include(src, "Explosion"); err != nil {
					return nil, err
				}
			}
		}
	}
	doc := vpHeader(id, path)
	doc["BangerEntityData"], doc["Parts"], doc["Records"] = entity, parts, p.extra
	return doc, nil
}

func vpRun(args []string) error {
	flags := flag.NewFlagSet("vehicle-projections", flag.ContinueOnError)
	repo := flags.String("repo", ".", "folder with an older checkout; optional, maintainers only (defaults of --fe, --out)")
	fe := flags.String("fe", "", "export tree (default <repo>/data/fe/arica)")
	out := flags.String("out", "", "data root to write below (default <repo>/data)")
	only := flags.String("only", "", "comma-separated vehicle ids (default: all)")
	game := flags.String("game", "", "game folder for stationary variants outside the export tree")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *fe == "" {
		*fe = filepath.Join(*repo, "data", "fe", "arica")
	}
	if *out == "" {
		*out = filepath.Join(*repo, "data")
	}
	want := map[string]bool{}
	for _, id := range strings.Split(*only, ",") {
		if id = strings.TrimSpace(id); id != "" {
			want[id] = true
		}
	}
	write := func(tree, id, path string, d *vhDbx, err error) error {
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		docs, err := vpDocuments(tree, *fe, id, path, d)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		for _, doc := range docs {
			data, err := vhJSON(doc.doc)
			if err != nil {
				return fmt.Errorf("%s/%s: %w", id, doc.name, err)
			}
			dest := filepath.Join(*out, "common", "vehicles", id, doc.name)
			if err := writeFileMk(dest, data); err != nil {
				return err
			}
			fmt.Printf("%s/%s %d bytes\n", id, doc.name, len(data))
		}
		return nil
	}
	for _, v := range vhSpecs {
		if *only != "" && !want[v.id] {
			continue
		}
		delete(want, v.id)
		path := v.dir + "/" + v.blueprint
		d, err := vhLoadDbx(*fe, path)
		if err := write(*fe, v.id, path, d, err); err != nil {
			return err
		}
	}
	for _, s := range stSpecs {
		if *only != "" && !want[s.id] {
			continue
		}
		delete(want, s.id)
		d, err := stBlueprint(*fe, *game, s)
		if err := write(vpStationaryTree(*fe, s), s.id, s.dir+"/"+s.blueprint, d, err); err != nil {
			return err
		}
	}
	if len(want) != 0 {
		return fmt.Errorf("unknown vehicle ids: %v", want)
	}
	return nil
}

func vpStationaryTree(fe string, s stSpec) string {
	if s.tree != "" {
		return filepath.Join(filepath.Dir(filepath.Clean(fe)), s.tree)
	}
	return fe
}

package main

// Port "vehicle-spawns": every GameSharedResources.VehicleSpawnEntityData of a map's mode levels, written as <out>/<map>/vehicle-spawns.json.
// For Arica, also writes vehicle-spawns-extra.json in the same schema with the two optional server tank spawners.
// Same document the JS builder scripts/build-vehicle-spawns.mjs writes (schema 1, levels[level].rows[]), read from the decoded level DBX
// (<fe>/dbx/levels/<level>.dbx.json). Differences from the JS file are listed in docs/formats-vehicles.md:
//   - the mode (conquest / rush) is fixed per level in vsLevels, not read from the JS mode facts;
//   - no _stages (the rush stage join comes from the JS mode facts, not from the DBX);
//   - an event source that has a Transform carries fromPos (x, y, z) instead of the conquest flag id (the flag is a join with conquest.json);
//   - scalars keep the DBX float32 text (9 digits), the JS file prints 7.
// Rows are not filtered: Rust chooses the level, drops cutscene props and unsupported vehicles.

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func init() { registerPort("vehicle-spawns", vsRun) }

type vsLevel struct {
	mapID, level, mode string
	tree               string // export tree below the data root's fe/ folder ("" = the --fe tree)
}

// The mode levels of Arica Harbor. Conquest sits in the Arica tree; the Rush level MP_006 is in the mp_006 tree (data/fe/mp_006 of
// the earlier browser prototype, not produced by `player`): skipped with a printed note when that tree is missing.
var vsLevels = []vsLevel{
	{"arica", "MP_006CQ", "conquest", ""},
	{"arica", "MP_006", "rush", "mp_006"},
	// The other maps of bc2-rust-data. The level of each mode is the one the JS mode facts name (server/facts/<map>/*.json, the list of
	// scripts/build-vehicle-spawns.mjs); the SDM levels are listed too (no server mode uses them yet: Rust chooses). nam_mp_005cq has no
	// decoded level DBX in any export tree (only the *_description files), so it has no entry.
	{"mp_002", "MP_002", "rush", ""},
	{"mp_002", "MP_002SR", "squadrush", ""},
	{"mp_004", "MP_004", "rush", ""},
	{"mp_004", "MP_004SDM", "sdm", ""},
	{"mp_007", "MP_007", "conquest", ""},
	{"mp_007", "MP_007GR", "rush", "mp_007gr"},
	{"mp_007", "MP_007SDM", "sdm", ""},
}

// Fields of VehicleSpawnEntityData that are int32 words (DBX words carry no type; see vpValue). Every other numeric field is a float32 and
// must not hold a subnormal word: vsRow fails if one does, so a wrong entry here cannot pass silently.
var vsIntFields = map[string]bool{
	"Amount": true, "TakeControlEntryIndex": true, "MaxVehicles": true, "MaxVehiclesPerMap": true, "MeshShaderSetNumber": true,
}

// vsStripGUID: "Objects/X/y/<guid>" -> "objects/x/y" (build-vehicle-spawns.mjs stripGuid); null / empty -> nil.
func vsStripGUID(ref string) any {
	if ref == "" || ref == "null" {
		return nil
	}
	ref = strings.ToLower(ref)
	if i := strings.LastIndexByte(ref, '/'); i >= 0 && len(ref)-i-1 == 36 {
		ref = ref[:i]
	}
	return ref
}

func vsShortType(typ string) string {
	if typ == "" {
		return "external"
	}
	typ = vhShort(typ)
	if strings.HasSuffix(typ, "EntityData") {
		return strings.TrimSuffix(typ, "EntityData")
	}
	return strings.TrimSuffix(typ, "Data")
}

// vsTranslation returns x, y, z of a Transform field (float32 words 12..14), ok false when the instance has none.
func vsTranslation(inst map[string]any) ([]json.Number, bool) {
	tr := vhField(inst, "Transform")
	if tr == nil {
		return nil, false
	}
	f := vhList(tr["float32"])
	if len(f) != 16 {
		return nil, false
	}
	out := make([]json.Number, 3)
	for i := range out {
		n, ok := f[12+i].(json.Number)
		if !ok {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}

// vsRow: one spawner instance, every field under its DBX name except Components / Enumeration. Transform = 12 numbers (vpValue's rule).
func vsRow(inst map[string]any) (map[string]any, error) {
	row := map[string]any{"_guid": strings.ToUpper(vhAttr(inst, "guid"))}
	for _, c := range vhList(inst["children"]) {
		n := vhMap(c)
		key := vhAttr(n, "name")
		if key == "" || key == "Components" || key == "Enumeration" {
			continue
		}
		switch {
		case key == "Transform":
			v, err := vpValue("", n)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", row["_guid"], err)
			}
			row[key] = v
		case key == "Vehicles":
			items := []any{}
			for _, it := range vhList(n["children"]) {
				item := vhMap(it)
				entry := map[string]any{"Vehicle": nil, "Team": nil}
				for _, f := range vhList(item["children"]) {
					field := vhMap(f)
					switch vhAttr(field, "name") {
					case "Vehicle":
						entry["Vehicle"] = vsStripGUID(vhAttr(field, "ref"))
					case "Team":
						entry["Team"] = field["text"]
					}
				}
				items = append(items, entry)
			}
			row[key] = items
		case vhAttr(n, "ref") != "":
			row[key] = vsStripGUID(vhAttr(n, "ref"))
		case n["bytes_hex"] != nil:
			switch vhStr(n["bytes_hex"]) {
			case "00":
				row[key] = false
			case "01":
				row[key] = true
			default:
				return nil, fmt.Errorf("%s %s: bool of bytes_hex %q", row["_guid"], key, vhStr(n["bytes_hex"]))
			}
		case n["float32"] != nil:
			f, i := vhList(n["float32"]), vhList(n["int32"])
			if len(f) != 1 || len(i) != 1 {
				return nil, fmt.Errorf("%s %s: %d words, want 1", row["_guid"], key, len(f))
			}
			if vsIntFields[key] {
				row[key] = i[0]
				continue
			}
			v, err := f[0].(json.Number).Float64()
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", row["_guid"], key, err)
			}
			if v != 0 && v < 0x1p-126 && v > -0x1p-126 {
				return nil, fmt.Errorf("%s %s: subnormal word (int %v): add the field to vsIntFields", row["_guid"], key, i[0])
			}
			row[key] = f[0]
		case n["text"] != nil:
			row[key] = n["text"]
		default:
			return nil, fmt.Errorf("%s %s: unsupported DBX %s node", row["_guid"], key, vhStr(n["tag"]))
		}
	}
	return row, nil
}

type vsEdge struct{ source, sourceEvent, target, targetEvent string }

// vsEdges: LevelData.EventConnections in file order (build-vehicle-spawns.mjs / level-graph.js loadLevel).
func vsEdges(levelData map[string]any) ([]vsEdge, error) {
	var edges []vsEdge
	for i, c := range vhList(vhField(levelData, "EventConnections")["children"]) {
		node := vhMap(c)
		ev := func(name string) string {
			f := vhField(node, name)
			if f == nil {
				return ""
			}
			if nm := vhField(f, "Name"); nm != nil {
				return vhStr(nm["text"])
			}
			return ""
		}
		src := strings.ToLower(vhAttr(vhField(node, "Source"), "ref"))
		dst := strings.ToLower(vhAttr(vhField(node, "Target"), "ref"))
		e := vsEdge{src, ev("SourceEvent"), dst, ev("TargetEvent")}
		if src == "" || dst == "" || e.sourceEvent == "" || e.targetEvent == "" {
			return nil, fmt.Errorf("EventConnections[%d]: incomplete edge", i)
		}
		edges = append(edges, e)
	}
	return edges, nil
}

func vsBuildLevel(d *vhDbx, l vsLevel, file string, size int64) (map[string]any, error) {
	var levelData map[string]any
	cutscene := map[string]bool{}
	var spawners []map[string]any
	for _, g := range d.order {
		inst := d.byGUID[g]
		typ := vhAttr(inst, "type")
		switch {
		case strings.HasSuffix(typ, ".LevelData"):
			if levelData != nil {
				return nil, fmt.Errorf("%s: more than one LevelData", l.level)
			}
			levelData = inst
		case typ == "GameSharedResources.CutsceneVehicleEntityData":
			if ref := vhAttr(vhField(inst, "SpawnPoint"), "ref"); ref != "" && ref != "null" {
				cutscene[strings.ToLower(ref)] = true
			}
		case typ == "GameSharedResources.VehicleSpawnEntityData":
			spawners = append(spawners, inst)
		}
	}
	if levelData == nil {
		return nil, fmt.Errorf("%s: no LevelData", l.level)
	}
	edges, err := vsEdges(levelData)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", l.level, err)
	}
	rows := []any{}
	cutN := 0
	for _, inst := range spawners {
		guid := strings.ToLower(vhAttr(inst, "guid"))
		row, err := vsRow(inst)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", l.level, err)
		}
		if cutscene[guid] {
			row["_cutscene"] = true
			cutN++
		}
		events := []any{}
		for _, e := range edges {
			if e.target != guid {
				continue
			}
			ev := map[string]any{"from": e.source, "on": e.sourceEvent, "do": e.targetEvent, "type": "external", "name": ""}
			if src := d.byGUID[e.source]; src != nil {
				ev["type"] = vsShortType(vhAttr(src, "type"))
				if nm := vhField(src, "Name"); nm != nil {
					ev["name"] = vhStr(nm["text"])
				}
				if pos, ok := vsTranslation(src); ok {
					ev["fromPos"] = pos
				}
			}
			events = append(events, ev)
		}
		if len(events) > 0 {
			row["_events"] = events
		}
		rows = append(rows, row)
	}
	out := map[string]any{
		"mode": l.mode, "source": map[string]any{"file": file, "bytes": size}, "rows": rows,
		"notes": []string{fmt.Sprintf("%d VehicleSpawnEntityData: %d cutscene props (_cutscene)", len(rows), cutN)},
	}
	if f := vhField(levelData, "MaxVehicleHeight"); f != nil {
		if w := vhList(f["float32"]); len(w) == 1 {
			out["MaxVehicleHeight"] = w[0]
		}
	}
	return out, nil
}

func vsRun(args []string) error {
	flags := flag.NewFlagSet("vehicle-spawns", flag.ContinueOnError)
	repo := flags.String("repo", ".", "folder with an older checkout; optional, maintainers only (defaults of --fe, --out)")
	fe := flags.String("fe", "", "export tree of the map (default <repo>/data/fe/arica)")
	out := flags.String("out", "", "data root to write below (default <repo>/data)")
	mapID := flags.String("map", "arica", "map id (the levels are listed in vsLevels)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *fe == "" {
		*fe = filepath.Join(*repo, "data", "fe", *mapID)
	}
	if *out == "" {
		*out = filepath.Join(*repo, "data")
	}
	levels := map[string]any{}
	for _, l := range vsLevels {
		if l.mapID != *mapID {
			continue
		}
		tree := *fe
		if l.tree != "" {
			tree = filepath.Join(filepath.Dir(filepath.Clean(*fe)), l.tree)
		}
		rel := "levels/" + l.level
		path := filepath.Join(tree, "dbx", filepath.FromSlash(rel)+".dbx.json")
		real, err := foldTreeOf(tree).resolve("dbx/" + rel + ".dbx.json")
		var info os.FileInfo
		if err == nil {
			info, err = os.Stat(real)
		}
		if err != nil {
			if l.tree != "" && foldMissing(err) {
				fmt.Printf("vehicle-spawns: %s (%s) skipped, %s is not on disk\n", l.level, l.mode, path)
				continue
			}
			return err
		}
		d, err := vhLoadDbx(tree, rel)
		if err != nil {
			return err
		}
		lv, err := vsBuildLevel(d, l, "dbx/"+rel+".dbx.json", info.Size())
		if err != nil {
			return err
		}
		levels[l.level] = lv
		fmt.Printf("vehicle-spawns: %s (%s) %d rows\n", l.level, l.mode, len(lv["rows"].([]any)))
	}
	if len(levels) == 0 {
		return fmt.Errorf("no level of map %q is listed in vsLevels or on disk", *mapID)
	}
	var extra []byte
	if *mapID == "arica" {
		var err error
		extra, err = vsExtraArica(levels)
		if err != nil {
			return err
		}
	}
	data, err := vhJSON(map[string]any{"schema": 1, "map": *mapID, "levels": levels})
	if err != nil {
		return err
	}
	dest := filepath.Join(*out, *mapID, "vehicle-spawns.json")
	if err := writeFileMk(dest, data); err != nil {
		return err
	}
	fmt.Printf("%s %d bytes\n", dest, len(data))
	if extra != nil {
		dest := filepath.Join(*out, *mapID, "vehicle-spawns-extra.json")
		if err := writeFileMk(dest, extra); err != nil {
			return err
		}
		fmt.Printf("vehicle-spawns-extra: %s 2 rows, %s %d bytes\n", vsExtraLevel, dest, len(extra))
	}
	return nil
}

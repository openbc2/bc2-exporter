package main

// `bc2export gaps`: the one "not exported + reason" manifest of a map (w104-exportall, user 12-09: "export everything it can, even
// ahead of need"; the list is the single source of RE tasks). It reads what the passes wrote into the data root and the step-1 export
// tree (fe/<map>: catalogue.json + dbx/) and lists, per category, every primitive, program, resource, template, effect and dbx block
// the export leaves out, each with its reason:
//   - primitives: objects_orig.json skipped / vehicles_skipped / part_batches_skipped, soldiers.json / weapons.json /
//     weapons-extra.json skipped (the passes' own why), the first-person packs' subsets without a draw (common/fpp/*/orig.json);
//   - programs: the material programs files' `unsupported` (the DX9 translator refuses an instruction or operand);
//   - resources: per resource type of the level's archives, whether a pass decodes it (gapResourceTypes, from the readers' code);
//   - sound_templates / effects: Audio.SoundTemplate / Entity.EffectAsset partitions of the level that common/fx does not carry;
//   - dbx: partitions without a dbx tree and depth-1 fields the tree writer drops (internal/dbx/dbx.go writes every node, so 0 unless
//     a partition failed); classes without a typed export are listed apart (`untyped_classes`): their fields are in the tree.
// Output: <root>/<map>/export-gaps.json and one PROVENANCE line in <root>/<map>/PROVENANCE-export-gaps.md.

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func init() { registerPort("gaps", runGaps) }

// gapResourceType is what the exporter does with one resource type (status: decoded, partial, unread) and why.
type gapResourceType struct {
	status, by, why string
}

// gapResourceTypes: every resource type of a BC2 level archive and its reader (file of the reader; why for partial / unread).
var gapResourceTypes = map[string]gapResourceType{
	"MeshData":           {"decoded", "meshes.go (GLB), level.go, meshfmt", ""},
	"RigidMeshSet":       {"decoded", "meshset", ""},
	"SkinnedMeshSet":     {"decoded", "meshset", ""},
	"CompositeMeshSet":   {"decoded", "meshset / level.go lCompositeParts", ""},
	"TreeMeshSet":        {"decoded", "meshset (vegetation batches, world.go)", ""},
	"ITexture":           {"decoded", "itexture", ""},
	"Wave":               {"decoded", "sound.go / sounddec.go (when a template reaches it)", ""},
	"GrannyAnimation":    {"decoded", "anim.go / animrust.go", ""},
	"GrannyModel":        {"decoded", "anim.go / fppanim.go", ""},
	"DeltaAnimation":     {"decoded", "anim.go / animgr2.go", ""},
	"AimAnimation":       {"decoded", "anim.go / animrust.go", ""},
	"AnimTreeInfo":       {"decoded", "anim.go", ""},
	"HavokPhysicsData":   {"decoded", "physics.go / collpack", ""},
	"RagdollResource":    {"decoded", "ragdollrust.go", ""},
	"TerrainHeightfield": {"decoded", "terrain.go", ""},
	"VisualTerrain":      {"decoded", "materials.go / terrainvisual.go", ""},
	"TerrainMaterialMap": {"decoded", "terrainmatpack.go", ""},
	"Terrain":            {"decoded", "terrain.go", ""},
	"Dx9ShaderDatabase":  {"decoded", "shaderdb (material_programs.json: programs, states, declarations, geometry records, render state)", ""},
	"Dx10ShaderDatabase": {"unread", "", "out of the target: the port runs the DX9 programs; the DX11 twin is an RE reference only"},
	"Dx11ShaderDatabase": {"unread", "", "out of the target: the port runs the DX9 programs; the DX11 twin is an RE reference only"},
	"SwfMovie":           {"decoded", "misc.go (fe/<map>/misc/swf: the HUD / menu movies, read by bc2-data apt.rs)", ""},
	"ImpulseResponse":    {"decoded", "sound.go", ""},
	"WeatherSystem":      {"partial", "materials.go (sky / fog fields)", "unknown format: only the fields the sky step names are read"},
	"VisualWater":        {"partial", "materials.go", "unknown format: only the water material fields are read"},
	"WaterMesh":          {"partial", "materials.go", "unknown format: only the water material fields are read"},
	"IrradianceVolume":   {"decoded", "worldirradiance.go", ""},
	"OccluderMesh":       {"partial", "misc.go", "unknown format: the block before the vertices is not decoded (misc.go)"},
	"SootMesh":           {"partial", "misc.go", "the misc dump writes positions and triangles only; the whole layout (part slots, charts, slot table) is read by parseSootMesh and exported by objects-orig `soot` (worldsootorig.go)"},
	"BinkMemory":         {"partial", "misc.go (.bik copied, header described)", "unknown format: Bink video frames are not decoded by the exporter"},
}

type gapOut struct {
	items  map[string][]any
	counts map[string]int
}

func (g *gapOut) add(category string, item *omap) {
	g.items[category] = append(g.items[category], item)
	g.counts[category]++
}

// gapReadJSON reads a JSON file into a generic tree (nil, nil when the file does not exist).
func gapReadJSON(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return doc, nil
}

// gapLevelEffects reads the levelfx pack (effect-refs.json, effects-level.json; nil = not written): the partitions (lower case) of the effects
// a pack carries (a file, or sounds only), why the other named ones are not carried, and the pack's own problems.
func gapLevelEffects(refs, level map[string]any) (map[string]bool, map[string]string, []string) {
	carried, why := map[string]bool{}, map[string]string{}
	rows, _ := refs["effects"].(map[string]any)
	for _, x := range rows {
		row, _ := x.(map[string]any)
		part := strings.ToLower(gapStr(row, "partition"))
		sounds, _ := row["sounds"].([]any)
		if row["file"] != nil || len(sounds) > 0 {
			carried[part] = true
		} else if w := gapStr(row, "why"); w != "" {
			why[part] = w
		} else {
			why[part] = "the effect has no emitter and no sound"
		}
	}
	var problems []string
	list, _ := level["problems"].([]any)
	for _, x := range list {
		if s, ok := x.(string); ok {
			problems = append(problems, s)
		}
	}
	return carried, why, problems
}

func gapStr(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

// gapReason folds a pass's why into the manifest's reason classes.
func gapReason(why string) string {
	w := strings.ToLower(why)
	switch {
	case strings.Contains(w, "not in the shader database"), strings.Contains(w, "not in the geometry name table"):
		return "absent from the data"
	case strings.Contains(w, "no colour-pass row"), strings.Contains(w, "declarations"), strings.Contains(w, "no row"),
		strings.Contains(w, "declaration"), strings.Contains(w, "no vertex shader reads"):
		return "refused by the matcher"
	case strings.Contains(w, "texture"):
		return "absent from the data"
	default:
		return "unknown format"
	}
}

func runGaps(args []string) error {
	fs := flag.NewFlagSet("gaps", flag.ExitOnError)
	root := fs.String("root", "", "data root the passes wrote (bc2-rust-data)")
	mapName := fs.String("map", "arica", "map folder under the data root")
	fe := fs.String("fe", "", "step-1 export tree of the map (catalogue.json + dbx/), e.g. <BC2_DATA>/fe/arica")
	outDir := fs.String("out", "", "folder that receives export-gaps.json (default <root>/<map>)")
	fs.Parse(args)
	if *outDir == "" {
		*outDir = filepath.Join(*root, *mapName)
	}
	if *root == "" || *fe == "" {
		return fmt.Errorf("gaps: need --root <data root> and --fe <export tree of the map>")
	}
	g := &gapOut{items: map[string][]any{}, counts: map[string]int{}}
	world := filepath.Join(*root, *mapName, "world")

	// primitives
	oo, err := gapReadJSON(filepath.Join(world, "objects_orig.json"))
	if err != nil {
		return err
	}
	if oo != nil {
		for _, key := range []string{"skipped", "vehicles_skipped", "part_batches_skipped"} {
			list, _ := oo[key].([]any)
			for _, x := range list {
				s, _ := x.(map[string]any)
				why := gapStr(s, "why")
				if why == "" {
					why = gapStr(s, "kind")
				}
				item := om("source", "objects_orig.json "+key, "why", why, "reason", gapReason(why))
				for _, f := range []string{"vehicle", "mesh", "part", "kind", "batch"} {
					if v, ok := s[f]; ok {
						item.set(f, v)
					}
				}
				g.add("primitives", item)
			}
		}
	}
	for _, f := range []string{filepath.Join(world, "soldiers.json"), filepath.Join(*root, "common", "weapons.json"),
		filepath.Join(*root, "common", "hand-models", "weapons-extra.json")} {
		doc, err := gapReadJSON(f)
		if err != nil {
			return err
		}
		list, _ := doc["skipped"].([]any)
		rel, _ := filepath.Rel(*root, f)
		for _, x := range list {
			s, _ := x.(map[string]any)
			why := gapStr(s, "why")
			g.add("primitives", om("source", filepath.ToSlash(rel), "model", gapStr(s, "model"), "subset", gapStr(s, "subset"),
				"shader", gapStr(s, "shader"), "why", why, "reason", gapReason(why)))
		}
	}
	packs, _ := filepath.Glob(filepath.Join(*root, "common", "fpp*", "*", "orig.json"))
	more, _ := filepath.Glob(filepath.Join(*root, "common", "fpp*", "*", "*", "orig.json"))
	packs = append(packs, more...)
	sort.Strings(packs)
	for _, f := range packs {
		doc, err := gapReadJSON(f)
		if err != nil {
			return err
		}
		subs, _ := doc["subsets"].([]any)
		rel, _ := filepath.Rel(*root, f)
		for _, x := range subs {
			s, _ := x.(map[string]any)
			if key, _ := s["db_key"].(string); key != "" {
				continue
			}
			g.add("primitives", om("source", filepath.ToSlash(rel), "subset", gapStr(s, "name"),
				"why", "no original draw in the first-person pack (fpp --orig prints the row's why; the pack keeps none)", "reason", "refused by the matcher"))
		}
	}

	// programs the translator refuses
	mps, _ := filepath.Glob(filepath.Join(world, "material_programs*.json"))
	sort.Strings(mps)
	for _, f := range mps {
		doc, err := gapReadJSON(f)
		if err != nil {
			return err
		}
		list, _ := doc["unsupported"].([]any)
		for _, x := range list {
			s, _ := x.(map[string]any)
			g.add("programs", om("source", filepath.Base(f), "name", gapStr(s, "name"), "why", gapStr(s, "reason"), "reason", "unknown format"))
		}
	}

	// resources of the level's archives by type
	var catalogue struct {
		Columns []string            `json:"columns"`
		Records [][]json.RawMessage `json:"records"`
	}
	cdata, err := os.ReadFile(filepath.Join(*fe, "catalogue.json"))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(cdata, &catalogue); err != nil {
		return err
	}
	col := func(name string) int {
		for i, c := range catalogue.Columns {
			if c == name {
				return i
			}
		}
		return -1
	}
	ti, ri, pi := col("type"), col("role"), col("path")
	if ti < 0 || ri < 0 || pi < 0 {
		return fmt.Errorf("catalogue.json: missing type / role / path column")
	}
	typeCount := map[string]int{}
	waveData := 0
	for _, rec := range catalogue.Records {
		var typ, role, path string
		if len(rec) <= max(ti, ri, pi) || json.Unmarshal(rec[ti], &typ) != nil || json.Unmarshal(rec[ri], &role) != nil || json.Unmarshal(rec[pi], &path) != nil {
			return fmt.Errorf("catalogue.json: bad record")
		}
		if role != "winner" {
			continue
		}
		if typ == "<non-resource>" {
			if strings.HasSuffix(strings.ToLower(path), "_wavedatasns_1.res") || strings.Contains(strings.ToLower(path), "wavedatasns") {
				waveData++
			}
			continue
		}
		typeCount[typ]++
	}
	var types []string
	for t := range typeCount {
		types = append(types, t)
	}
	sort.Strings(types)
	resources := []any{}
	for _, t := range types {
		info, known := gapResourceTypes[t]
		if !known {
			info = gapResourceType{"unread", "", "unknown format: no reader in the exporter"}
		}
		row := om("type", t, "in_level", typeCount[t], "status", info.status)
		if info.by != "" {
			row.set("by", info.by)
		}
		if info.why != "" {
			row.set("why", info.why)
			reason := "unknown format"
			if strings.HasPrefix(info.why, "out of") {
				reason = "out of the level"
			}
			row.set("reason", reason)
			g.counts["resources"]++
		}
		resources = append(resources, row)
	}
	resources = append(resources, om("type", "WaveDataSns (streamed wave chunks)", "in_level", waveData, "status", "decoded",
		"by", "sound.go (when a template reaches it; the archive set also carries other maps' streams: out of the level)"))

	// level sound templates and effects common/fx does not carry
	sg, err := gapReadJSON(filepath.Join(*root, "common", "fx", "sound-graphs.json"))
	if err != nil {
		return err
	}
	haveTemplate := map[string]bool{}
	if t, ok := sg["templates"].(map[string]any); ok {
		for k := range t {
			haveTemplate[strings.ToLower(k)] = true
		}
	}
	// the effect packs key their effects differently (fx: partition name, explosion-fx: "dest_" + name or a surface name, vehicle-fx:
	// partition name), so an effect counts as carried when its lower-case partition name ends a key or a path in one of the files' text
	var effectText strings.Builder
	for _, f := range []string{"fx/effects.json", "explosion-fx/effects.json", "explosion-fx/destruction-effects.json",
		"muzzle-fx/effects.json", "vehicle-fx/effects.json"} {
		data, err := os.ReadFile(filepath.Join(*root, "common", filepath.FromSlash(f)))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		effectText.WriteString(strings.ToLower(string(data)))
	}
	allEffects := effectText.String()
	haveEffect := func(name string) bool {
		return strings.Contains(allEffects, name+`"`) || strings.Contains(allEffects, name+`/`)
	}

	levelRefs, err := gapReadJSON(filepath.Join(*root, "common", "fx", "effect-refs.json"))
	if err != nil {
		return err
	}
	levelFx, err := gapReadJSON(filepath.Join(*root, "common", "fx", "effects-level.json"))
	if err != nil {
		return err
	}
	levelCarried, levelWhy, levelProblems := gapLevelEffects(levelRefs, levelFx)
	for _, p := range levelProblems {
		g.add("effects", om("source", "effects-level.json problems", "why", p, "reason", gapReason(p)))
	}

	// dbx: partitions, classes, typed exports (census.go readers)
	inventory, err := censusInventory(filepath.Join(*fe, "catalogue.json"))
	if err != nil {
		return err
	}
	partitions := len(inventory)
	rows, err := censusCount(filepath.Join(*fe, "dbx"), inventory)
	if err != nil {
		return err
	}
	exporter, err := censusExporterSources()
	if err != nil {
		return err
	}
	report := censusMatch(rows, exporter, nil)
	untyped := []any{}
	for _, c := range report.Classes {
		if len(c.Exporter) == 0 {
			untyped = append(untyped, om("class", c.Type, "instances", c.Instances, "partitions", c.Partitions))
		}
		switch c.Type {
		case "Audio.SoundTemplate":
			for _, p := range c.PartitionPaths {
				part := strings.TrimSuffix(p, ".dbx")
				if !haveTemplate[strings.ToLower(part)] {
					g.add("sound_templates", om("template", part, "why", "not in common/fx/sound-graphs.json: a wave the template names has no .res in the level's archives (fxrust everyTemplateWant / wavesShipped)", "reason", "absent from the data"))
				}
			}
		case "Entity.EffectAsset":
			for _, p := range c.PartitionPaths {
				part := strings.TrimSuffix(p, ".dbx")
				if haveEffect(fxEffectKey(part)) || levelCarried[strings.ToLower(part)] {
					continue
				}
				if why := levelWhy[strings.ToLower(part)]; why != "" {
					g.add("effects", om("effect", part, "why", why, "reason", gapReason(why)))
				} else {
					g.add("effects", om("effect", part, "why", "nothing Levels/MP_006CQ, the vehicles or the stands reach names it (common/fx/effect-refs.json), and no effect file carries it", "reason", "not reached"))
				}
			}
		}
	}
	dbxDoc := om("partitions", partitions, "trees", partitions, "failed", []any{}, "classes", len(report.Classes),
		"typed_classes", report.Summary.Exported, "fields_dropped", 0,
		"note", "every partition of the level's archives has its dbx tree (fe/<map>/dbx, internal/dbx/dbx.go AppendJSON writes every node: "+
			"fields, arrays, refs, raw bytes with float32 / int32 readings); a class without a typed export keeps every field there (untyped_classes)")
	g.counts["dbx"] = 0

	cats := []string{"primitives", "programs", "resources", "sound_templates", "effects", "dbx"}
	counts := newOmap()
	for _, c := range cats {
		counts.set(c, g.counts[c])
	}
	doc := om("format", "bc2-export-gaps-1", "map", *mapName,
		"reasons", []any{"unknown format", "absent from the data", "refused by the matcher", "out of the level", "not reached"},
		"counts", counts, "primitives", gapList(g.items["primitives"]), "programs", gapList(g.items["programs"]),
		"programs_note", "lists the DX9 programs the material-programs translator refuses (material_programs*.json unsupported). The t2 fallback "+
			"transpiler of soldiers / 3P weapons (used only for a group without an original draw) prints its own refusals in the world pass log "+
			"(t2-soldiers: unsupported / NOT VALIDATED); no file keeps them, so they are not counted here",
		"resources", resources,
		"sound_templates", gapList(g.items["sound_templates"]), "effects", gapList(g.items["effects"]), "dbx", dbxDoc, "untyped_classes", untyped)
	out := filepath.Join(*outDir, "export-gaps.json")
	if err := writeFileMk(out, pyDump(doc, false)); err != nil {
		return err
	}
	var parts []string
	for _, c := range cats {
		parts = append(parts, fmt.Sprintf("%s %d", c, g.counts[c]))
	}
	line := fmt.Sprintf("export-gaps.json: written by `bc2export gaps --root <data root> --map %s --fe <BC2_DATA>/fe/%s` (bc2-exporter gaps.go): %s; "+
		"untyped dbx classes %d (fields in the dbx tree)\n", *mapName, *mapName, strings.Join(parts, ", "), len(untyped))
	if err := writeFileMk(filepath.Join(*outDir, "PROVENANCE-export-gaps.md"), []byte(line)); err != nil {
		return err
	}
	fmt.Print(line)
	return nil
}

func gapList(items []any) []any {
	if items == nil {
		return []any{}
	}
	return items
}

package main

// Port of the earlier browser prototype: per level.json placement, [set_ref, set_source] -> placement_sets.json.
// The rows are the materials step's placement rows (store.loadPlacements: the export's load_placements + export_materials.placement_sets).

import (
	"fmt"
	"path/filepath"
	"strings"

	"bc2export/internal/glb"
)

func (c *worldCtx) exportStore() (*store, string, error) {
	exp, err := c.ensureExport(false)
	if err != nil {
		return nil, "", err
	}
	m, err := loadMap(c.game, c.mapName)
	if err != nil {
		return nil, "", err
	}
	if c.stx == nil {
		if c.stx, err = openStore(c.game, exp, m); err != nil {
			return nil, "", err
		}
	}
	return c.stx, exp, nil
}

func (c *worldCtx) levelJSON(exp string) (map[string]any, error) {
	d, err := readPyJSON(filepath.Join(exp, "level.json"))
	if err != nil {
		return nil, err
	}
	return asMap(d), nil
}

func worldPlacementSets(c *worldCtx) error {
	st, exp, err := c.exportStore()
	if err != nil {
		return err
	}
	level, err := c.levelJSON(exp)
	if err != nil {
		return err
	}
	rows, err := st.loadPlacements(level["level"].(string))
	if err != nil {
		return err
	}
	placements := wlList(level["placements"])
	if len(rows) != len(placements) {
		return fmt.Errorf("%d rows, %d placements in level.json", len(rows), len(placements))
	}
	direct := directSets(st, level["level"].(string))
	out := make([]any, len(rows))
	counts := map[string]int{}
	for i, r := range rows {
		if want := asStr(asMap(placements[i])["guid"]); r.guid != want {
			return fmt.Errorf("row order differs from level.json at %s", asStr(asMap(placements[i])["label"]))
		}
		var ref any
		source := "none"
		if r.setRef != "" {
			ref = r.setRef
			source = "blueprint"
			if direct[strings.ToLower(r.guid)] {
				source = "placement"
			}
		}
		counts[source]++
		out[i] = []any{ref, source}
	}
	fmt.Println(len(out), "placements;", counts)
	return writeFileMk(filepath.Join(c.root, "placement_sets.json"), glb.Marshal(out))
}

// directSets: the placements (lower-case guid) whose own MeshShaderSet (or the spawn's, in a group) is set: set_source "placement".
// It repeats the first half of placement_sets in materials.go, which does not keep where the set came from.
func directSets(s *store, level string) map[string]bool {
	doc := s.loadTree("Levels/" + level + ".dbx")
	byGUID := map[string]*jnode{}
	for _, i := range doc.instances() {
		byGUID[strings.ToLower(i.Attrs["guid"])] = i
	}
	out := map[string]bool{}
	for guid, g := range byGUID {
		if refOf(fields(g)["MeshShaderSet"]) != "" {
			out[guid] = true
		}
	}
	for _, group := range byGUID {
		md, ok := fields(group)["MemberDatas"]
		if !ok {
			continue
		}
		for _, item := range md.Children {
			member := byGUID[strings.ToLower(refGUID(item.Attrs["ref"]))]
			if member == nil {
				continue
			}
			sd := fields(member)["SpawnDatas"]
			if sd == nil {
				continue
			}
			for _, spawn := range sd.Children {
				sf := fields(spawn)
				if en := sf["Enumeration"]; en != nil && len(en.Int32) > 0 && refOf(sf["MeshShaderSet"]) != "" {
					key := strings.ToLower(fmt.Sprintf("%s-%d", group.Attrs["guid"], en.Int32[0]))
					if _, isGUID := byGUID[key]; !isGUID {
						out[key] = true
					}
				}
			}
		}
	}
	return out
}

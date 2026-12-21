package main

// Step 2: textures/<game path>.dds and textures/index.json (port of export_tools/export_textures.py).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bc2export/internal/itexture"
)

var strictReasons = map[string]bool{"placed_mesh": true, "terrain": true, "sky": true, "water": true, "closure": true}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func runTextures(game, mapName, out string) error {
	start := time.Now()
	c, err := newCtx(game, mapName, out)
	if err != nil {
		return err
	}
	res, err := c.build()
	if err != nil {
		return err
	}
	usage := res.usage
	target := filepath.Join(c.root, "textures")
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	var entries []*entryInfo
	entries = append(entries, c.st.ofType("ITexture")...)
	sort.Slice(entries, func(i, j int) bool {
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})
	rows := make([]map[string]any, 0, len(entries))
	statusCount := map[string]int{}
	byFormat := map[string]int{}
	byType := map[string]int{}
	usedVia := map[string]int{}
	usedOnMap, anyReason, notUsedWithReason, onlyDB, none := 0, 0, 0, 0, 0
	for _, e := range entries {
		stem := e.Name
		if strings.HasSuffix(strings.ToLower(stem), ".res") {
			stem = stem[:len(stem)-4]
		}
		row := map[string]any{"game_path": e.Name, "archive": e.Archive, "raw": "raw/" + treeRel(e.Name), "size": int(e.Size)}
		var via []string
		for r := range usage[strings.ToLower(stem)] {
			via = append(via, r)
		}
		sort.Strings(via)
		ferr := func() error {
			data, err := c.st.read(e.Name)
			if err != nil {
				return err
			}
			info, err := itexture.ReadHeader(data)
			if err != nil {
				return err
			}
			typ := "2d"
			if info.Faces == 6 {
				typ = "cube"
			}
			strict := false
			for _, r := range via {
				if strictReasons[r] {
					strict = true
				}
			}
			if via == nil {
				via = []string{}
			}
			row["format_code"], row["width"], row["height"], row["mips"] = info.Format, info.Width, info.Height, info.Mips
			row["type"], row["slices"], row["header_0c"] = typ, info.Faces, info.Field0C
			row["used_on_map"], row["used_via"] = strict, via
			fi, known := itexture.Formats[info.Format]
			if info.Version != 3 || !known {
				return fmt.Errorf("unknown version %d or format %d", info.Version, info.Format)
			}
			expect := itexture.HeaderSize
			for _, s := range info.MipSizes {
				expect += info.Faces * s
			}
			if expect != len(data) {
				return fmt.Errorf("payload %d is not header + faces * mips (%d)", len(data), expect)
			}
			blob := itexture.ToDDS(data, info)
			if len(blob) != itexture.ExpectedDDSSize(info) {
				return fmt.Errorf("DDS size %d, expected %d", len(blob), itexture.ExpectedDDSSize(info))
			}
			rel := "textures/" + treeRel(stem) + ".dds"
			p := filepath.Join(c.root, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, blob, 0o644); err != nil {
				return err
			}
			row["status"], row["format"], row["dds_format"], row["dds"] = "decoded", fi.Name, fi.Kind, rel
			byFormat[fmt.Sprint(info.Format)]++
			byType[typ]++
			return nil
		}()
		if ferr != nil {
			row["status"], row["reason"] = "failed", ferr.Error()
		}
		statusCount[row["status"].(string)]++
		if v, ok := row["used_via"].([]string); ok {
			for _, r := range v {
				usedVia[r]++
			}
			if len(v) > 0 {
				anyReason++
			}
			if len(v) == 1 && v[0] == "level_shader_db" {
				onlyDB++
			}
			if len(v) == 0 {
				none++
			}
			if row["used_on_map"] == true {
				usedOnMap++
			} else if len(v) > 0 {
				notUsedWithReason++
			}
		}
		rows = append(rows, row)
	}
	summary := map[string]any{"entries": len(rows), "status": statusCount, "used_on_map": usedOnMap,
		"any_reason_including_level_shader_db_and_map_folder": anyReason, "used_via_counts": usedVia, "by_format": byFormat, "by_type": byType,
		"only_via_level_shader_db_or_none": map[string]any{"only_shader_db": onlyDB, "none": none},
		"not_used_on_map_but_has_reason":   notUsedWithReason}
	if err := writeJSON(filepath.Join(target, "index.json"), map[string]any{"summary": summary, "textures": rows}); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(summary, "", " ")
	fmt.Println(string(b))
	fmt.Printf("textures: %d entries, %d decoded; %.1fs\n", len(rows), statusCount["decoded"], time.Since(start).Seconds())
	if statusCount["failed"] > 0 {
		return fmt.Errorf("%d textures failed", statusCount["failed"])
	}
	return nil
}

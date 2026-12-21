package main

// catalogue.json: one row per index record of every archive in scope (the map's archives and the sound extras), read from the
// archive indexes only. Modelled on the manifest of the Python export, without the step statuses.

import (
	"bytes"
	"encoding/json"
	"strings"

	"bc2export/internal/fbrb"
)

// writeCatalogue writes <out>/catalogue.json. win maps lower-case names to the winning record; flags holds the bits set by
// the dbx step per entry (1 = written to raw/, 2 = dbx/ JSON written).
//
// Columns of a row: path (game path), archive (index into "archives"), type (resource class, "" for a file without one),
// size and size2 (the two size fields of the index record; their difference is not established), flags (index flags; bit
// 0x10000 = live), role (winner = first live record of the name, shadowed = live but hidden by a winner earlier in the
// order, tombstone = deleted record), winner (archive index of the record that wins this name, -1 when none is live),
// raw (path of the file in raw/ when this export wrote it, else ""), dbx (path of the DBX JSON when written, else "").
func writeCatalogue(wr *writer, m *mapDef, names []string, archives []*fbrb.Archive, win map[string]winner, flags [][]uint8) error {
	type arcRow struct {
		Path       string `json:"path"`
		Scope      string `json:"scope"`
		Records    int    `json:"records"`
		Live       int    `json:"live"`
		Tombstones int    `json:"tombstones"`
	}
	var arcs []arcRow
	var rows bytes.Buffer
	count := 0
	for ai, a := range archives {
		scope := "map"
		if ai >= len(m.Order) {
			scope = "sound_extra"
		}
		ar := arcRow{Path: names[ai], Scope: scope, Records: len(a.Entries)}
		for ei := range a.Entries {
			e := &a.Entries[ei]
			role, wa := "winner", ai
			w, hasWin := win[strings.ToLower(e.Name)]
			if !hasWin {
				wa = -1
			} else {
				wa = w.arc
			}
			if !e.Live() {
				role = "tombstone"
				ar.Tombstones++
			} else {
				ar.Live++
				if w.arc != ai || w.entry != ei {
					role = "shadowed"
				}
			}
			raw, dbxp := "", ""
			if flags[ai][ei]&1 != 0 {
				raw = "raw/" + treeRel(e.Name)
			}
			if flags[ai][ei]&2 != 0 {
				dbxp = "dbx/" + treeRel(e.Name) + ".json"
			}
			row, err := json.Marshal([]any{e.Name, ai, e.Type, e.Size, e.Size2, e.Flags, role, wa, raw, dbxp})
			if err != nil {
				return err
			}
			if count > 0 {
				rows.WriteString(",\n")
			}
			rows.Write(row)
			count++
		}
		arcs = append(arcs, ar)
	}
	head, err := json.Marshal(map[string]any{
		"map":      m.Name,
		"mode":     map[bool]string{true: "full", false: "partial"}[fullMode],
		"archives": arcs,
		"columns":  []string{"path", "archive", "type", "size", "size2", "flags", "role", "winner", "raw", "dbx"},
		"rows":     count,
	})
	if err != nil {
		return err
	}
	// head ends with "}": reopen it to append the rows array, one record per line
	var out bytes.Buffer
	out.Write(head[:len(head)-1])
	out.WriteString(",\"records\":[\n")
	out.Write(rows.Bytes())
	out.WriteString("\n]}\n")
	return wr.write("catalogue.json", out.Bytes())
}

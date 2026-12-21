package main

// The combat areas of the Rust port (OpenBC2 docs/formats-combatarea.md, task "expca"):
//   <out>/common/maps/combat-areas.json   levels[level].areas: every CombatAreaTriggerEntityData of the level partition with its Geometry rings and
//                                         SurroundingGeometry rings (AreaGeometryEntityData chains, XZ of the Transform translation).
// Run: bc2export audio --only combatarearust --out <data root>   (reads every level of fxrustLevels, like fxrust).
// Why: the server's revive test (re:S1281, re:S2608) and the deserter rule need the polygons; the export had none.
// Values are read through treeDump (soundlinks.go:283): the dbx fields as the sound-area step reads them (wsPolygon, audioworld2.go:724).

import (
	"fmt"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "combatarearust", dir: "common/maps", build: buildCombatAreaRust})
}

// caRing walks the Next chain of AreaGeometryEntityData from the head. Points = [x, z] of floats 12 and 14 of the Transform (world, y up),
// closed = the chain returns to the head, height = the Height field of the head (a ring has one).
func caRing(insts map[string]*sdNode, head string) (*omap, error) {
	pts := []any{}
	var height any
	closed := false
	seen := map[string]bool{}
	cur := head
	for cur != "" {
		if seen[cur] {
			closed = cur == head
			break
		}
		inst, ok := insts[cur]
		if !ok {
			return nil, fmt.Errorf("geometry %s: chain link %s is not an instance of the level partition", head, cur)
		}
		seen[cur] = true
		data := treeDump(inst)
		tr, ok := data["Transform"].([]any)
		if !ok || len(tr) < 15 {
			return nil, fmt.Errorf("geometry %s: %s has no Transform", head, cur)
		}
		x, okx := tr[12].(float64)
		z, okz := tr[14].(float64)
		if !okx || !okz {
			return nil, fmt.Errorf("geometry %s: %s Transform translation is not numeric", head, cur)
		}
		pts = append(pts, []any{x, z})
		if cur == head {
			height = data["Height"]
		}
		cur = caRefKey(data["Next"])
	}
	return om("head", head, "closed", closed, "height", height, "count", len(pts), "points", pts), nil
}

// caRefKey is the lower-case instance guid of a ref value of the level partition ("" for null / missing).
func caRefKey(v any) string {
	s, _ := v.(string)
	if s == "" || s == "null" || s == "ref:null" {
		return ""
	}
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToLower(s)
}

// caBool turns the dbx bool text of treeDump ("01" = true, "00" = false) into a JSON bool; anything else stays as it is.
func caBool(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	if s == "01" || s == "x01" {
		return true
	}
	if s == "00" || s == "x00" {
		return false
	}
	return v
}

// caRings reads a ref list field (Geometry, SurroundingGeometry): one ring per listed head.
func caRings(insts map[string]*sdNode, data map[string]any, field string) ([]any, error) {
	out := []any{}
	list, _ := data[field].([]any)
	for _, x := range list {
		head := caRefKey(x)
		if head == "" {
			continue
		}
		ring, err := caRing(insts, head)
		if err != nil {
			return nil, err
		}
		out = append(out, ring)
	}
	return out, nil
}

func buildCombatAreaRust(a *audioCtx) ([]audioFile, error) {
	levels := om()
	for _, level := range fxrustLevels {
		ctx := a
		if a.sc.m.Name != level {
			var err error
			ctx, err = newAudioCtx(a.sc.game, level, a.out)
			if err != nil {
				return nil, fmt.Errorf("level %s: %v", level, err)
			}
		}
		_, doc, err := ctx.dbxFile("levels/" + level + ".dbx")
		if err != nil {
			return nil, err
		}
		insts := map[string]*sdNode{}
		var order []string
		for _, i := range doc.Tree[0].Children {
			if i.Tag != "instance" {
				continue
			}
			g := strings.ToLower(i.Attrs["guid"])
			insts[g] = i
			order = append(order, g)
		}
		areas := []any{}
		for _, g := range order {
			in := insts[g]
			if !strings.HasSuffix(in.Attrs["type"], "CombatAreaTriggerEntityData") {
				continue
			}
			data := treeDump(in)
			geometry, err := caRings(insts, data, "Geometry")
			if err != nil {
				return nil, fmt.Errorf("level %s: area %s: %v", level, g, err)
			}
			surrounding, err := caRings(insts, data, "SurroundingGeometry")
			if err != nil {
				return nil, fmt.Errorf("level %s: area %s: %v", level, g, err)
			}
			allowed := []any{}
			if list, ok := data["AllowedVehicles"].([]any); ok {
				allowed = list
			}
			areas = append(areas, om("guid", in.Attrs["guid"], "name", data["Name"], "enabled", caBool(data["Enabled"]), "team", data["Team"],
				"useTeamRestriction", caBool(data["UseTeamRestriction"]), "timeToReturn", data["TimeToReturn"], "isAiAllowedOutside", caBool(data["IsAiAllowedOutside"]),
				"deserterProjectile", data["DeserterProjectile"], "allowedVehicles", allowed, "geometry", geometry, "surrounding", surrounding))
		}
		levels.set(level, om("source", "dbx/levels/"+level+".dbx.json", "areas", areas))
	}
	notes := "levels[level].areas[] = one CombatAreaTriggerEntityData of the level partition (instance type ends in CombatAreaTriggerEntityData): " +
		"guid, name, enabled, team (the Team enum as the dbx spells it), useTeamRestriction, timeToReturn (s), isAiAllowedOutside, deserterProjectile (a ref, or the string \"null\" for none), " +
		"allowedVehicles (refs as the dbx writes them: vehicles that may leave the area), geometry / surrounding = the rings of the Geometry / SurroundingGeometry ref lists " +
		"(one ring per listed head; the ring = the Next chain of AreaGeometryEntityData from the head). A ring = {head (guid), closed (the chain returns to the head), " +
		"height (Height of the head; 0 = no vertical test), count, points: [[x, z]...]} with x, z = floats 12 and 14 of the instance Transform (world metres, y up; 9 significant digits as the dbx floats). " +
		"A level without a CombatAreaTriggerEntityData has areas []. The engine tests inside Geometry or SurroundingGeometry (re:S0840), enabled areas only; a point outside both is outside the combat area."
	root := om("version", 1, "notes", notes, "levels", levels)
	return []audioFile{{audioDir("combatarearust") + "/combat-areas.json", append(pyDump(root, true), '\n')}}, nil
}

package main

import (
	"fmt"
	"strings"

	"bc2export/internal/dbx"
)

// seatVehicles includes the exported vehicle roster and vehicle references in the level
// partitions, including spawn lists and placed stationary weapons.
func (a *arCtx) seatVehicles(m *mapDef) (map[string]bool, error) {
	vehicles := map[string]bool{}
	for _, v := range vhSpecs {
		vehicles[strings.ToLower(v.dir+"/"+v.blueprint+".dbx")] = true
	}
	for _, v := range stSpecs {
		vehicles[strings.ToLower(v.dir+"/"+v.blueprint+".dbx")] = true
	}
	level := "levels/" + strings.ToLower(m.Level)
	terrain := "levels/" + strings.ToLower(m.Terrain)
	collect := func(root *dbx.Node) {
		for _, path := range dbx.References(root) {
			if strings.HasPrefix(path, "objects/vehicles/") || strings.HasPrefix(path, "objects/weapons/stationary/") {
				vehicles[path+".dbx"] = true
			}
		}
	}
	for _, e := range a.ms.all {
		path := strings.ToLower(e.Name)
		if !strings.HasSuffix(path, ".dbx") ||
			(path != level+".dbx" && path != terrain+".dbx" &&
				!strings.HasPrefix(path, level+"/") && !strings.HasPrefix(path, terrain+"/")) {
			continue
		}
		root, err := a.dbxRoot(strings.TrimSuffix(e.Name, ".dbx"))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name, err)
		}
		collect(root)
	}
	// Arica's vehicle-spawns export also includes Rush (MP_006). Its level
	// partition is separate from MP_006CQ, but the seat assets are shared.
	if m.Name == mapFolder("arica") && a.ms.info(terrain+".dbx") == nil {
		for _, mode := range vsLevels {
			if mode.tree == "" || mode.mapID != "arica" {
				continue
			}
			other, err := loadMap(a.game, mode.level)
			if err != nil {
				return nil, err
			}
			st, err := openStore(a.game, a.scratch, other)
			if err != nil {
				return nil, err
			}
			path := "Levels/" + other.Level + ".dbx"
			data, err := st.read(path)
			if err != nil {
				return nil, err
			}
			root, err := dbx.Parse(data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			collect(root)
		}
	}
	return vehicles, nil
}

// seatTrees uses the same component walk as vpProject for seats.json, including hidden seats.
func (a *arCtx) seatTrees(m *mapDef) (map[string]bool, error) {
	vehicles, err := a.seatVehicles(m)
	if err != nil {
		return nil, err
	}
	trees := map[string]bool{}
	for _, e := range a.ms.all {
		if !vehicles[strings.ToLower(e.Name)] {
			continue
		}
		data, err := a.read(e.Name)
		if err != nil {
			return nil, err
		}
		root, err := dbx.Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name, err)
		}
		if len(newArDbx(a, root).instances("GameSharedResources.VehicleEntityData")) == 0 {
			continue
		}
		var doc map[string]any
		if err := vhDecodeJSON(e.Name, dbx.AppendJSON(nil, root, e.Name, e.Archive), &doc); err != nil {
			return nil, err
		}
		d := vhParseDbx(doc)
		_, comps, err := d.components()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name, err)
		}
		for _, c := range comps {
			if !strings.HasSuffix(c.typ, "EntryComponentData") {
				continue
			}
			ref := vhAttr(vhField(d.byGUID[c.guid], "AnimTree"), "ref")
			if ref == "" || ref == "null" {
				continue
			}
			src := vpRef(strings.TrimSuffix(e.Name, ".dbx"), ref)
			for name := strings.TrimSuffix(src.DBX, ".dbx"); name != "" && !trees[strings.ToLower(name)]; {
				t, err := a.tree(name)
				if err != nil {
					return nil, fmt.Errorf("%s entry %s: %w", e.Name, c.guid, err)
				}
				trees[strings.ToLower(name)] = true
				name = t.base
			}
		}
	}
	return trees, nil
}

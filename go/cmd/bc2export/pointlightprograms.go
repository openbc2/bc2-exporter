package main

// The one-point-light programs of the vehicle draws for the Rust port (OpenBC2 w120-contact, spec w119-fxspec section 6 "Repair glow"):
//   <map>/world/point-light-programs.json
// objects_orig.json `vehicles` (worldvehiclesorig.go) names the row of each vehicle primitive as {db, db_key, vs}, the colour-pass row of
// that vertex program without a point light (sightRowEligible: flag bytes 0, 8, 14 = 00 and byte 39 = 02). The database holds the same row
// with one point light under the same key but flag bytes 8 and 14 = 01: the pixel program to draw with while a light touches the vehicle.
// Its program text, states and layout are in material_programs*.json already; this file says which variant it is.
//   bc2export point-light-programs --map arica --out <data root>     (after objects-orig and material-programs)

import (
	"flag"
	"fmt"
	"path/filepath"
	"strings"
)

func init() { registerPort("point-light-programs", runPointLightPrograms) }

const pointLightNotes = "rows: one per distinct draw {db, db_key, vs} of objects_orig.json vehicles (db \"\" = the map's own material_programs.json). base_ps = the pixel program drawn without a light; " +
	"ps / ps_state / vs_state / flags = the variant of the same db_key and vs with one point light (variants[] of material_programs*.json; same vertex program). " +
	"registers = the pixel shader constant registers pos (pointLightPos0), color (pointLightColor0), radius (pointLightRadius0); null = the program takes no light (it equals or ignores it: keep base_ps). " +
	"primitives = the number of vehicles entries the row draws."

type plVariant struct {
	Ps       int    `json:"ps"`
	Vs       int    `json:"vs"`
	Geometry string `json:"geometry"`
	Flags    string `json:"flags"`
	PsState  int    `json:"ps_state"`
	VsState  int    `json:"vs_state"`
}

type plConstant struct {
	Name string `json:"name"`
	Reg  int    `json:"reg"`
}

type plDB struct {
	Materials []struct {
		Name     string      `json:"name"`
		Variants []plVariant `json:"variants"`
	} `json:"materials"`
	Programs []struct {
		Name      string       `json:"name"`
		Constants []plConstant `json:"constants"`
	} `json:"programs"`
}

// plLit is the flags40 of a row with flag bytes 8 and 14 (the point-light keys) set.
func plLit(flags string) string {
	if len(flags) != 80 {
		return ""
	}
	return flags[:16] + "01" + flags[18:28] + "01" + flags[30:]
}

func runPointLightPrograms(args []string) error {
	fs := flag.NewFlagSet("point-light-programs", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id (arica)")
	out := fs.String("out", "", "data root; reads and writes <out>/<map>/world/")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("point-light-programs: --out <data root> is required")
	}
	dir := filepath.Join(*out, *mapName, "world")
	var objects struct {
		Vehicles []struct {
			Vehicle string `json:"vehicle"`
			Draw    struct {
				DB    string `json:"db"`
				DBKey string `json:"db_key"`
				Vs    int    `json:"vs"`
			} `json:"draw"`
		} `json:"vehicles"`
		Databases []struct {
			DB       string `json:"db"`
			Programs string `json:"programs"`
		} `json:"databases"`
	}
	if err := leRead(filepath.Join(dir, "objects_orig.json"), &objects); err != nil {
		return err
	}
	dbs := map[string]*plDB{"": {}}
	if err := leRead(filepath.Join(dir, "material_programs.json"), dbs[""]); err != nil {
		return err
	}
	for _, d := range objects.Databases {
		dbs[d.DB] = &plDB{}
		if err := leRead(filepath.Join(dir, d.Programs), dbs[d.DB]); err != nil {
			return err
		}
	}

	type key struct {
		db, dbKey string
		vs        int
	}
	var order []key
	primitives := map[key]int{}
	vehicles := map[key][]any{}
	for _, v := range objects.Vehicles {
		k := key{v.Draw.DB, v.Draw.DBKey, v.Draw.Vs}
		if primitives[k] == 0 {
			order = append(order, k)
		}
		primitives[k]++
		list := vehicles[k]
		if len(list) == 0 || list[len(list)-1] != v.Vehicle {
			vehicles[k] = append(list, v.Vehicle)
		}
	}

	rows := []any{}
	lit, unlit, same := 0, 0, 0
	for _, k := range order {
		db := dbs[k.db]
		if db == nil {
			return fmt.Errorf("point-light-programs: %s: no database %q", k.dbKey, k.db)
		}
		var base, light *plVariant
		for m := range db.Materials {
			if !strings.EqualFold(db.Materials[m].Name, k.dbKey) {
				continue
			}
			variants := db.Materials[m].Variants
			for i := range variants {
				v := &variants[i]
				if base == nil && v.Vs == k.vs && v.Geometry == "Standard" && sightRowEligible(v.Flags) {
					base = v
				}
			}
			for i := range variants {
				v := &variants[i]
				if base != nil && light == nil && v.Vs == k.vs && v.Geometry == "Standard" && v.Flags == plLit(base.Flags) {
					light = v
				}
			}
		}
		if base == nil || light == nil {
			return fmt.Errorf("point-light-programs: %s vs %d: base row %v, point-light row %v", k.dbKey, k.vs, base != nil, light != nil)
		}
		found := map[string]int{}
		program := fmt.Sprintf("ps%d", light.Ps)
		have := false
		for _, p := range db.Programs {
			if p.Name != program {
				continue
			}
			have = true
			for _, c := range p.Constants {
				if strings.HasPrefix(c.Name, "pointLight") {
					found[c.Name] = c.Reg
				}
			}
		}
		if !have {
			return fmt.Errorf("point-light-programs: %s: %s is not translated", k.dbKey, program)
		}
		var registers any
		switch len(found) {
		case 0:
			unlit++
			if light.Ps == base.Ps {
				same++
			}
		case 3:
			registers = om("pos", found["pointLightPos0"], "color", found["pointLightColor0"], "radius", found["pointLightRadius0"])
			lit++
		default:
			return fmt.Errorf("point-light-programs: %s: %s reads %v", k.dbKey, program, found)
		}
		rows = append(rows, om("db", k.db, "db_key", k.dbKey, "vs", k.vs, "base_ps", base.Ps, "ps", light.Ps, "ps_state", light.PsState, "vs_state", light.VsState,
			"flags", light.Flags, "registers", registers, "vehicles", vehicles[k], "primitives", primitives[k]))
	}
	path := filepath.Join(dir, "point-light-programs.json")
	if err := writeFileMk(path, append(pyDump(om("version", 1, "map", *mapName, "notes", pointLightNotes, "rows", rows), true), '\n')); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d rows for %d vehicle primitives: %d take the light, %d do not (%d of those the base pixel program)\n", path, len(rows), len(objects.Vehicles), lit, unlit, same)
	return nil
}

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

const vsExtraLevel = "MP_006CQ"

func vsExtraArica(levels map[string]any) ([]byte, error) {
	level := vhMap(levels[vsExtraLevel])
	if level == nil {
		return nil, fmt.Errorf("vehicle-spawns-extra: missing level %s", vsExtraLevel)
	}

	common := map[string]any{
		"Enabled":                         true,                  // [U] spawns-arica.js:31
		"Amount":                          0,                     // [U] spawns-arica.js:32
		"InitializedSpawnDelay":           json.Number("600"),    // [U] JS final: server/vehicle-system.js:69 TANK_DELAYS (replay evidence; spawns-arica.js:36 keeps 300)
		"SpawnDelay":                      json.Number("600"),    // [U] spawns-arica.js:39
		"AllowMulipleSpawn":               false,                 // [U] spawns-arica.js:40
		"Immortal":                        false,                 // [U] spawns-arica.js:41
		"FakeImmortal":                    false,                 // [U] spawns-arica.js:42
		"AutoSpawn":                       true,                  // [U] spawns-arica.js:43
		"SpawnVehicleFromBeginning":       true,                  // [U] spawns-arica.js:44
		"RespawnRange":                    json.Number("15"),     // [U] spawns-arica.js:45
		"SpawnAreaRadius":                 json.Number("2.5"),    // [U] spawns-arica.js:46
		"KeepAliveRadius":                 json.Number("50"),     // [U] spawns-arica.js:47
		"TimeUntilAbandoned":              json.Number("10"),     // [U] spawns-arica.js:48
		"TimeUntilAbandonedIsDestroyed":   json.Number("10"),     // [U] spawns-arica.js:49
		"ApplyDamageToAbandondedVehicles": false,                 // [U] spawns-arica.js:52
		"WreckDuration":                   json.Number("0"),      // [U] spawns-arica.js:53
		"MaxVehicles":                     1,                     // [U] spawns-arica.js:54
		"MaxVehiclesPerMap":               4,                     // [U] spawns-arica.js:55
		"SnapToSurface":                   true,                  // [U] spawns-arica.js:56
		"DestroyVehiclesOnDisable":        false,                 // [U] spawns-arica.js:57
		"SetTeamOnSpawn":                  false,                 // [U] spawns-arica.js:58
		"EffectedByImpulse":               true,                  // [U] spawns-arica.js:59
		"EnterRestriction":                "eerOnlyPrimaryEntry", // [U] spawns-arica.js:60
	}
	tanks := []struct {
		name       string
		sourceLine int
		team       string
		transform  [12]json.Number
	}{
		{
			name:       "RUSVictory Tank01 V",
			sourceLine: 72,
			team:       "Team2",                                                                                                                // [U] spawns-arica.js:72
			transform:  [12]json.Number{"0.7313537", "0", "0.6819984", "0", "1", "0", "-0.6819984", "0", "0.7313537", "71.9", "63.5", "-32.9"}, // Rotation [U], position observed, spawns-arica.js:73.
		},
		{
			name:       "USVictory Tank01 V",
			sourceLine: 75,
			team:       "Team1",                                                                                                                    // [U] spawns-arica.js:75
			transform:  [12]json.Number{"-0.4226183", "0", "0.9063078", "0", "1", "0", "-0.9063078", "0", "-0.4226183", "310.5", "101.7", "275.0"}, // Rotation [U], position observed, spawns-arica.js:76.
		},
	}
	unknown := append(slices.Collect(maps.Keys(common)), "Team", "Transform")
	slices.Sort(unknown)

	cutscene := map[string]map[string]any{}
	for _, v := range vhList(level["rows"]) {
		row := vhMap(v)
		if row["_cutscene"] == true {
			cutscene[vhStr(row["Name"])] = row
		}
	}
	rows := make([]map[string]any, 0, len(tanks))
	for _, tank := range tanks {
		base := cutscene[tank.name]
		if base == nil {
			return nil, fmt.Errorf("vehicle-spawns-extra: %s is missing cutscene row %q", vsExtraLevel, tank.name)
		}
		row := maps.Clone(base)
		delete(row, "_cutscene")
		delete(row, "_events")
		maps.Copy(row, common)
		row["Team"] = tank.team
		row["Transform"] = tank.transform
		row["_ours"] = true
		row["_source"] = fmt.Sprintf("earlier browser prototype, spawns-arica.js:%d", tank.sourceLine)
		row["_from_row"] = base["_guid"]
		row["_unknown"] = unknown
		rows = append(rows, row)
	}

	return vhJSON(map[string]any{
		"schema": 1,
		"map":    "arica",
		"levels": map[string]any{
			vsExtraLevel: map[string]any{
				"mode": "conquest",
				"rows": rows,
				"notes": []string{
					"These rows are our server option. The original Arica Conquest level has no gameplay tanks. The captures ran on a modded server. See re:S2638.",
				},
			},
		},
	})
}

package main

// The step table of `bc2export player`: this table is the truth (first copied from the earlier browser prototype).
// {out} = data root. The weapon tables the fpp / anim3p steps read are embedded in the exe; `player --repo <older checkout>`
// (optional dev override) is appended to those steps only when given (playerArgv).
// A step lists the step ids it `needs` (what it reads under {out}); the table order is a valid serial order (needs come first).
// Per-map steps come from playerMaps + playerMapSteps; the exceptions (nam_mp_002cq export chain, arica / oasis extras) are explicit rows.

import "strings"

// playerMap: a map id and the suffix of its step ids ("" for arica: world-go, collision-pack, ...).
type playerMap struct{ id, sfx string }

var playerMaps = []playerMap{
	{"arica", ""}, {"oasis", "-oasis"}, {"mp_004", "-mp004"}, {"nam_mp_002cq", "-nam002"}, {"mp_001", "-mp001"}, {"mp_007", "-mp007"}, {"mp_002", "-mp002"},
	{"mp_005", "-mp005"}, {"mp_003", "-mp003"}, {"mp_009cq", "-mp009cq"}, {"mp_012cq", "-mp012cq"}, {"mp_008", "-mp008"}, {"mp_sp_005cq", "-mpsp005cq"}, {"bc1_harvest_day_cq", "-harvestcq"}, {"nam_mp_003cq", "-nam003"},
}

// playerNoGame: subcommands that read only {out} (no --game flag).
var playerNoGame = map[string]bool{
	"collpack": true, "destruction-chunks": true, "world-lod": true, "sky-clouds": true, "sky-cloud-planes": true, "vehicle-wrecks": true, "vehicles": true, "vehicle-spawns": true, "minimap": true,
	"world-collision": true, "collision-meta": true, "destruction-pack": true, "rush": true,
	"conquest": true, "ladders": true, "pane-crosswalk": true, "point-light-programs": true, "collapse-areas": true, "world-shadow-proxy": true, "gaps": true, "bot-bake": true, "flag-pack": true, "sensor-sweep": true, "parachute": true, "grenade-model": true, "gadget-pack": true, "flag-anim": true, "c4-model": true, "motionsensor-model": true, "flag-material": true, "mcom-model": true,
}

// row is one step written short: id, map id ("common" = always run), needs (space-separated ids), command line (subcommand first;
// the token ” is an empty argument).
type row [4]string

func (r row) step() playerStep {
	a := strings.Fields(r[3])
	for i := range a {
		if a[i] == "''" {
			a[i] = ""
		}
	}
	return playerStep{id: r[0], mapID: r[1], needs: strings.Fields(r[2]), sub: a[0], args: a[1:], game: !playerNoGame[a[0]]}
}

func rows(rs ...row) []playerStep {
	out := make([]playerStep, len(rs))
	for i, r := range rs {
		out[i] = r.step()
	}
	return out
}

// playerMapSteps: the steps every map has. fe-<map> (the export tree, with the sound export), the world
// pack, then the collision / destruction packs reading both.
func playerMapSteps(m playerMap) []playerStep {
	x, id := m.sfx, m.id
	fe := "fe-" + strings.TrimPrefix(x, "-")
	worldOnly := "objects,terrain,placement_sets,effects"
	var s []playerStep
	switch id {
	case "arica":
		fe = "fe-arica"
		worldOnly = "gadgets,soldiers," + worldOnly // soldiers and gadgets are built for Arica only
	case "nam_mp_002cq":
		// own export chain (no sound / meshes / anim export for Vietnam): dbx -> level -> physics, terrain; textures for the decals
		const o = " --map nam_mp_002cq --out {out}/fe/nam_mp_002cq"
		s = rows(
			row{"fe-nam002-dbx", id, "", "dbx" + o},
			row{"fe-nam002-level", id, "fe-nam002-dbx", "level" + o},
			row{"fe-nam002-textures", id, "fe-nam002-dbx", "textures" + o},
			row{"fe-nam002-physics", id, "fe-nam002-level", "physics" + o},
			row{"fe-nam002-terrain", id, "fe-nam002-level", "terrain" + o},
			row{"fe-nam002-sound", id, "fe-nam002-dbx", "sound" + o}, // decoded WAVs the gateway serves at /map/sounds/extra/
		)
		fe = "fe-nam002-physics fe-nam002-terrain"
	}
	if id != "nam_mp_002cq" {
		s = append(s, row{fe, id, "", "all --map " + id + " --out {out}/fe/" + id}.step())
	}
	world, coll := "world-go"+x, "collision-pack"+x
	// 2026-11-24: no world-collision / collision-meta rows (the old voxel collision.json / collision.bin): the pane crosswalk reads the pack and the
	// world glass only, nothing else read them. The subcommands stay for a manual run (tests/support/legacy-ground.js of the game, test-only).
	return append(s, rows(
		worldRow(world, id, fe, worldOnly),
		row{coll, id, fe, "collpack --map " + id + " --out {out}"},
		row{"destruction-pack" + x, id, coll + " " + world + " " + fe, "destruction-pack --map " + id + " --out {out}"},
	)...)
}

// playerSteps is the whole table in serial order.
var playerSteps = playerTable()

func playerTable() []playerStep {
	const (
		audio  = "audio --map arica --out {out} --only "
		fpp    = "fpp --map arica --out {out}"
		anim3p = "anim3p --map arica --out {out} --world {out}/arica/world --only "
		gm     = " --fe {out}/fe/arica --world {out}/arica/world --out {out}" // gadget / flag models: read the Arica tree and world pack
		gmNeed = "fe-arica world-go"
	)
	var t []playerStep
	t = append(t, playerMapSteps(playerMaps[0])...)
	// Arica extras
	t = append(t, rows(
		// The Arica Rush level (MP_006): Rush facts and vehicle spawns read its DBX; vehicles read shader rows from materials.json.
		row{"fe-mp006", "arica", "", "dbx --map mp_006 --out {out}/fe/mp_006"},
		row{"fe-mp006-materials", "arica", "fe-mp006", "materials --map mp_006 --out {out}/fe/mp_006"},
		row{"world-sounds", "arica", "", audio + "world-sounds"},
		row{"terrain-material", "arica", "", audio + "terrain-material"}, // terrain physics material per 0.5 m cell (terrainmatpack.go): vehicle ground dust
		row{"destruction-chunks", "arica", "fe-arica", "destruction-chunks --map arica --out {out}"},
		row{"world-lod", "arica", "world-go fe-arica", "world-lod --map arica --out {out} --all"},
		row{"sky-clouds", "arica", "fe-arica", "sky-clouds --map arica --data {out}"},
		row{"sky-cloud-planes", "arica", "fe-arica", "sky-cloud-planes --map arica --data {out}"},
		row{"vehicle-wrecks", "arica", "world-go fe-arica", "vehicle-wrecks --map arica --data {out}"},
		row{"minimap-arica", "arica", "fe-arica", "minimap --map arica --data {out}"},
		row{"destruction-audio", "arica", "destruction-pack", audio + "destruction"}, // reads arica/destruction/parts.json
		// Former Node tools (nodeport*.go). Ladders and the crosswalk read the collision pack; the crosswalk also reads world glass.
		row{"conquest", "arica", "fe-arica", "conquest --map arica --out {out}"},
		row{"rush", "arica", "fe-mp006", "rush --map arica --out {out}"},
		row{"ladders", "arica", "collision-pack", "ladders --map arica --out {out}"},
		row{"pane-crosswalk", "arica", "collision-pack world-go", "pane-crosswalk --map arica --out {out}"},
	)...)
	// common (always run)
	t = append(t, rows(
		row{"fx-data", "common", "", audio + "fx"},
		row{"muzzle-fx", "common", "fx-data", audio + "muzzle-fx"},
		row{"weapons-go", "common", "fe-arica", "world --map arica --out {out} --fe {out}/fe/arica --only weapons"},
		row{"hand-models", "common", "fe-arica", "world --map arica --out {out} --fe {out}/fe/arica --only hand-models"},
		row{"menu-music", "common", "", audio + "menu-music"},
		row{"hud-icons", "common", "", audio + "hud-icons"},
		row{"killcam-icons", "common", "", audio + "killcam-icons"},
		row{"objective-icons", "common", "", audio + "objective-icons"},
		row{"mcom", "common", "", audio + "mcom"},
		row{"scope-reticles", "common", "", audio + "scope"},
		row{"screen-fx-assets", "common", "", audio + "screen-fx"},
		row{"fpp-ladder", "common", "", fpp + " --only ladder"},
		row{"fpp-sprint", "common", "", fpp + " --only sprint"},
		row{"fpp-camera-deltas", "common", "", fpp + " --only camera-deltas"},
		row{"fpp-go", "common", "", fpp},
		row{"optic-pack", "common", "", fpp + " --only optic"},
		row{"fpp-textures", "common", "", fpp + " --only fpp-textures"},
		row{"fpp-arms", "common", "", fpp + " --only arms"}, // arm geometry sets + the arm normal maps: the page does not start without them
		// the grenade pack of audio-go reads arica/world/sounds.json + sounds/ (the world-sounds pack)
		row{"audio-go", "common", "world-sounds", audio + "conquest,defib,combat,motionsensor,c4,parachute,audio-data,announcer,bullet-flyby,drone-radio,grenade,incoming-vo,launcher,reload,weaponextra,award,dart,mortar-beep,powertool,spot-click,uav"},
		// award pictures (ranks, pins, insignias, unlock pictures); awardart clears common/awards but keeps ranks-sb.*, so the scoreboard strip comes after it
		row{"awards", "common", "", "awardart --out {out}"},
		row{"scoreboard-ranks", "common", "awards", audio + "scoreboard-ranks"},
		row{"soldier-vo", "common", "audio-go", audio + "soldier-vo"},
		row{"flag-pack", "common", gmNeed, "flag-pack" + gm},
		row{"flag-anim", "common", "flag-pack " + gmNeed, "flag-anim" + gm},
		row{"flag-material", "common", gmNeed, "flag-material" + gm},
		row{"sensor-sweep", "common", gmNeed, "sensor-sweep" + gm},
		row{"parachute", "common", gmNeed, "parachute" + gm},
		row{"grenade-model", "common", gmNeed, "grenade-model" + gm},
		row{"gadget-pack", "common", gmNeed, "gadget-pack" + gm},
		row{"c4-model", "common", "gadget-pack " + gmNeed, "c4-model" + gm},
		row{"motionsensor-model", "common", "gadget-pack " + gmNeed, "motionsensor-model" + gm},
		// Vehicle packs share the textures directory. Write the stationary pack after vehicles.
		row{"vehicles", "common", "fe-arica fe-mp006-materials", "vehicles --fe {out}/fe/arica --out {out}"},
		row{"stationary", "common", "fe-arica fe-mp006-materials vehicles", "stationary --fe {out}/fe/arica --out {out}"},
		row{"vehicle-spawns", "arica", "fe-arica fe-mp006", "vehicle-spawns --map arica --fe {out}/fe/arica --out {out}"}, // spawner rows of the mode levels (vehiclespawns.go)
		row{"gadget-textures", "common", "fpp-go motionsensor-model", fpp + " --only textures"},
		// anim3p reads arica/world/soldiers.json
		row{"locomotion", "common", "world-go", anim3p + "locomotion"},
		row{"death-3p", "common", "world-go", anim3p + "death-3p"},
		row{"ladder-3p", "common", "world-go", anim3p + "ladder-3p"},
		row{"melee-3p", "common", "world-go", anim3p + "melee-3p"},
		row{"parachute-3p", "common", "world-go", anim3p + "parachute-3p"},
		row{"weapon-3p", "common", "world-go", anim3p + "weapon-3p"},
		row{"handitems-3p", "common", "weapon-3p world-go", anim3p + "handitems-3p"},
		// rocket compares its files with the served copies in fpp/, launcher-audio/, fx/ when they exist: after their writers
		row{"rocket-pack", "common", "audio-go fx-data gadget-pack fpp-go gadget-textures", audio + "rocket"},
		row{"explosion-fx", "common", "fx-data destruction-pack audio-go", audio + "explosion-fx"},
		row{"ambient-fx", "arica", "explosion-fx", audio + "ambient-fx"},
		row{"vehicle-fx", "common", "", audio + "vehicle-fx"}, // vehicle damage-state / part / wreck effects (vehiclefx.go)
		// animsound reads common/wa3p/*/wa.json, common/fpp/*/poses.json, common/loco-layer-rif.json
		row{"animsound", "common", "weapon-3p handitems-3p locomotion fpp-go", audio + "animsound"},
	)...)
	// set B (the Rust port data folder), after everything it reads
	t = append(t, rustRows()...)
	// the other maps
	for _, m := range playerMaps[1:] {
		t = append(t, playerMapSteps(m)...)
		if m.id == "oasis" {
			t = append(t, rows(
				row{"world-lod-oasis", "oasis", "world-go-oasis fe-oasis", "world-lod --map oasis --out {out}"},
				row{"minimap-oasis", "oasis", "fe-oasis", "minimap --map oasis --data {out}"},
			)...)
		}
	}
	// --dev: standalone files read only by engine dev scripts / tests (`world` builds what the game needs in process)
	dev := rows(
		row{"objmat-arica", "arica", "fe-arica", "t2-objects --map arica --fe {out}/fe/arica --out {out}/arica/world/objmat.json"},
		row{"soldiermat-arica", "arica", "", "t2-soldiers --map arica --out {out}/arica/world/soldiermat.json"},
		row{"objmat-oasis", "oasis", "fe-oasis", "t2-objects --map oasis --fe {out}/fe/oasis --out {out}/oasis/world/objmat.json"},
		row{"mcom-model", "mp_004", "fe-mp004 world-go-mp004", "mcom-model --fe {out}/fe/mp_004 --world {out}/mp_004/world --out {out}"}, // the M-COM crate LOD0 for maps whose world has none (mcommodel.go)
		row{"shader-dump", "common", "fe-arica", "shader-dump --map arica --out {out}/common/shader_dump --material '' --summary --materials-json {out}/fe/arica/materials.json"},
		row{"weaponmat", "common", "weapons-go", "t2-weapons --weapons {out}/common/weapons.json --out {out}/common/weaponmat.json"},
	)
	for i := range dev {
		dev[i].dev = true
	}
	t = append(t, dev...)
	for i := range t {
		t[i].mb = playerDefaultMB
		if mb, ok := playerStepMB[t[i].id]; ok {
			t[i].mb = mb
		}
	}
	return t
}

// worldRow is the world step of one map: it reuses the map's export tree (<out>/fe/<map>) when the fe step writes a full one.
// Vietnam's chain has no materials / meshes / anim, so its world step keeps its own export and does not wait for the tree.
func worldRow(name, id, fe, only string) row {
	if id == "nam_mp_002cq" {
		return row{name, id, "", "world --map " + id + " --out {out} --only " + only}
	}
	return row{name, id, fe, "world --map " + id + " --out {out} --fe {out}/fe/" + id + " --only " + only}
}

// playerDefaultMB is the planned memory peak of a step that playerStepMB does not list.
const playerDefaultMB = 600

// playerStepMB: the planned memory peaks (MB) of the steps above playerDefaultMB (player runs each step with this Go memory limit
// and keeps the plans of the steps running at once within --memory). Measured on Windows, each step alone, with the run's inflate
// folder (rawpool.go); docs/wip/exp-mem-1-report.md.
var playerStepMB = map[string]int{
	"fe-arica": 900, "world-go": 1100, "world-sounds": 1200, "soldier-vo": 700,
	"rust-material-programs": 1100, "rust-objects-orig": 1300, "rust-anim": 800, "rust-winner-clips": 1000, "rust-gaps": 700,
	// the steps that walk every level (their archives do not fit the inflate folder): the pool in memory (1 GB) and what they collect;
	// a limit at 2 GB costs them no time (rust-fx 4.7 GB without one)
	"rust-fx": 2048, "rust-weather": 2400, "rust-weatherfx": 2048, "rust-levelfx": 1900,
}

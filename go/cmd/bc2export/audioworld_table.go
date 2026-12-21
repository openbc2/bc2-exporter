package main

// The selection the former replay of the browser prototype (arica_24min.json) made for tools/build_sounds.py, frozen: it is the only input of the world-sounds
// pack that is not read from the game archives. Taken from the prototype's world sounds (source: a recorded 24-minute replay): the weapon keys that had a
// fire sound entry (SoldierWeaponData Name), the level and
// the vehicle models of the replay. Keyed by the map id of the run.

type wsMapSel struct {
	source  string
	level   string      // Levels/<L> partition of the level the replay ran on
	weapons []string    // SoldierWeaponData Name, sorted
	models  []string    // vehicle models of the replay (sorted)
}

var wsSelections = map[string]wsMapSel{
	"arica": {
		source:  "arica_24min.json",
		level:   "Levels/MP_006CQ",
		weapons: []string{"40mmgl", "9A91", "AEK971", "AKS74u", "AN94", "AUG", "G3", "GOL", "Garand", "M16k", "M1911", "M24", "M249", "M2CG", "M416", "M60", "M9", "M9-3", "M95", "M95k", "MG3", "MG36", "MG3k", "MP412", "MP443", "NS2000", "PKM", "PP2000", "QBU88", "QJU88", "RPG7", "S20K", "SCAR", "SV98", "SVU", "UMP", "UMPk", "VSS", "XM8", "XM8C"},
		models:  []string{"m1a2", "quadbike", "t90", "uav_helicopter", "uav_station"},
	},
}

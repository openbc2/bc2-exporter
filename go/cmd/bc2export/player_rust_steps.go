package main

// The step rows of set B of `bc2export player`: the Rust port's data folder (BC2_RUST_DATA, written to {rust}). Set A (the rows of
// player_steps.go, BC2_DATA, written to {out}) comes first; these rows read A's export tree and world pack (--fe {out}/fe/arica,
// --world-pack {out}/arica/world) and write their own files, some of them the same names as A's in newer / richer form (the Rust
// readers prefer B's copy, docs/wip/w159-release-data-map.md of OpenBC2). Table order is a valid serial order, as in playerTable.
//   {rust}  data root of set B (default <out>/rust)       {work}  scratch folder inside it, deleted after a full run
// How the table was found: each row is the command the 25-odd by-hand runs of bc2-rust-data used (commands named in the PROVENANCE files,
// in the OpenBC2 reports docs/wip/*-report.md, and in the "Run:" comments of the writers); the order is the order of their reads.
// bot-bake (the Rust tool that writes the nav / exposure / perches / cover files) is the last row.

// rustRows returns the set B rows, every one marked rust (dropped by --no-rust).
func rustRows() []playerStep {
	const (
		audio = "audio --map arica --out {rust} --only "
		fe    = " --fe {out}/fe/arica"
		wp    = " --world-pack {out}/arica/world"
		fpp   = "fpp --map arica --out {rust} --orig {work}/shader_dump"
		a3    = "anim3p --map arica --out {rust} --world {rust}/arica/world --only "
	)
	rs := rows(
		// 1. the original DX9 shader database as text: every --orig step reads it (one dump, written once here instead of by each step)
		row{"rust-shader-dump", "common", "", "shader-dump --map arica --out {work}/shader_dump --material /"},
		// 2. translated programs
		row{"rust-post-programs", "common", "", "post-programs --map arica --out {rust}"},
		row{"rust-material-programs", "arica", "", "material-programs --map arica --out {rust}"},
		row{"rust-shader-map", "arica", "rust-material-programs", "shader-map --map arica --out {rust}/arica/world/shader_map.json"},
		// the cube maps the materials name themselves, all six faces (materialcubes.go): <rust>/common/material-cubes/
		row{"rust-material-cubes", "common", "rust-material-programs", "material-cubes --out {rust}"},
		// 3. world: soldiers, terrain (with the environment), the weapon and gadget models, hand models; then the original object draws
		row{"rust-world", "arica", "fe-arica", "world --map arica --out {rust}" + fe + " --only soldiers,terrain,weapons,hand-models,gadgets"},
		row{"rust-objects-orig", "arica", "world-go fe-arica rust-material-programs", "world --map arica --out {rust}" + fe + wp + " --only objects-orig,visual-mods,irradiance"},
		row{"rust-point-light-programs", "arica", "rust-objects-orig", "point-light-programs --map arica --out {rust}"},
		// 4. collision, destruction
		row{"rust-collision-pack", "arica", "fe-arica", "collpack --map arica --out {rust}" + fe},
		row{"rust-destruction-pack", "arica", "collision-pack world-go fe-arica", "destruction-pack --map arica --out {rust} --in {out}" + fe},
		row{"rust-destruction-chunks", "arica", "fe-arica", "destruction-chunks --map arica --out {rust}" + fe},
		row{"rust-destruction-audio", "arica", "rust-destruction-pack", audio + "destruction"},
		row{"rust-collapse-areas", "arica", "rust-collision-pack rust-destruction-pack fe-arica", "collapse-areas --map arica --out {rust} --in {rust}" + fe},
		row{"rust-props", "arica", "rust-destruction-pack", audio + "explosiverust,proprust"},
		row{"rust-bangers", "arica", "rust-collision-pack rust-props", audio + "bangers"},
		row{"rust-reverb", "arica", "", audio + "reverbrust"},
		// the weather library: every weather system / state of every installed level (common/weather/library.json, weatherrust.go)
		row{"rust-weather", "common", "", audio + "weatherrust"},
		// the simple extracts of extracts.json (winter sounds, the MP_007 snow ground textures, ...): one list, one step (extracts.go)
		row{"extracts", "common", "", "extracts --map arica --out {rust}"},
		// the two snowy firs of MP_007 with their own programs, read from the mp_007 level archives (wintertrees.go): <rust>/weather/trees/
		row{"winter-trees", "common", "", "winter-trees --out {rust}"},
		row{"rust-shadow-proxy", "arica", "world-go fe-arica", "world-shadow-proxy --map arica --out {rust}" + fe + " --world {out}/arica/world"},
		row{"rust-vehicle-spawns", "arica", "fe-arica fe-mp006", "vehicle-spawns --map arica --out {rust}" + fe},
		row{"rust-pane-crosswalk", "arica", "collision-pack world-go fe-arica", "pane-crosswalk --map arica --out {rust} --in {out}" + fe},
		// 4b. the small packs set A also holds, written into B as well (the Rust readers take B's copy when it has one); fx before fxrust: both write common/fx
		row{"rust-packs", "common", "", audio + "bullet-flyby,fx,hud-icons,killcam-icons,muzzle-fx,objective-icons,scope,screen-fx,vehicle-fx,weaponextra,scoreboard-ranks"},
		// 5. effects, projectiles, gadgets, sight variants, strings (common/fx is written by several packs: fxrust first)
		row{"rust-fx", "common", "rust-packs", audio + "fxrust,projrust,gadgetrust,gadgetmodelrust,contact-sounds,fakephysicsrust,weaponcamerarust,vehicle-sounds,combatarearust,opticrust,specrust,locrust,ui-sting"},
		row{"rust-levelfx", "common", "rust-fx", audio + "levelfx"},
		// the weather effects and sounds of other levels as assets (common/fx/weather-effects.json, weather-sounds.json, weatherfx.go)
		row{"rust-weatherfx", "common", "rust-levelfx", audio + "weatherfx"},
		row{"rust-levelfx-events", "common", "rust-levelfx rust-collapse-areas", audio + "levelfx-events"},
		row{"rust-explosion-fx", "common", "rust-fx rust-destruction-pack", audio + "explosion-fx"},
		// 6. soldier animation, ragdoll, first-person packs with the original draws, vehicles
		row{"rust-anim", "common", "", "anim-rust --map arica --out {rust}"},
		row{"rust-winner-clips", "common", "", "anim-clips --match Ru_SmokeIdle,Sitting0_Loop,CS_33_redford,AI_RelaxedSalute --out {rust}/common/anim --pack-name winner-clips"},
		row{"rust-ragdoll", "common", "", "ragdoll-rust --map arica --out {rust}"},
		row{"rust-fpp", "common", "rust-shader-dump", fpp},
		row{"rust-fpp-parts", "common", "rust-fpp", fpp + " --only textures,fpp-textures,optic,ladder,swim,sprint,zoomfire,camera-deltas,arms"},
		row{"rust-anim3p", "common", "rust-world rust-fpp-parts", a3 + "locomotion,death-3p,ladder-3p,melee-3p,parachute-3p,weapon-3p,handitems-3p"},
		row{"rust-animsound", "common", "rust-anim3p rust-fpp-parts", audio + "animsound"},
		row{"rust-vehicles", "common", "fe-arica fe-mp006-materials", "vehicles" + fe + " --out {rust}"},
		row{"rust-stationary", "common", "fe-arica fe-mp006-materials rust-vehicles", "stationary" + fe + " --out {rust}"},
		row{"rust-vehicle-projections", "common", "fe-arica rust-vehicles", "vehicle-projections" + fe + " --out {rust}"},
		// 7. what was not exported (the gaps file reads everything above, A's export tree and the vehicles it lists), then the bots
		row{"rust-gaps", "arica", "fe-arica rust-objects-orig rust-point-light-programs rust-world rust-fpp-parts rust-anim3p rust-animsound rust-vehicles rust-levelfx-events rust-explosion-fx rust-bangers rust-packs", "gaps --map arica --root {rust}" + fe},
		row{"bot-bake", "arica", "rust-world rust-collision-pack rust-destruction-pack rust-pane-crosswalk rust-vehicle-spawns conquest ladders", "bot-bake --map arica --data {out} --rust-data {rust}"},
	)
	for i := range rs {
		rs[i].rust = true
		// export-gaps.json: no step and no game reads it
		rs[i].report = rs[i].id == "rust-gaps"
	}
	return rs
}

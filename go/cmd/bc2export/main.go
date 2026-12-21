// bc2export reads the game folder of Battlefield Bad Company 2 and writes data for the engine.
// Step 1: FBRB archives and binary DBX -> JSON.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

const defaultGame = `C:\Program Files\EA Games\Battlefield Bad Company 2`

// helpText is the whole help: the player usage first, then the developer commands.
func helpText() string {
	return playerHelp() + "\nDeveloper commands (each takes its own flags):\n" + devHelp + "\n"
}

func playerHelp() string {
	return "LAST SQUAD exporter " + version + ": reads your own Battlefield: Bad Company 2 install and writes the data folder the browser game at https://bc2.dev uses. No game files are included in this program.\n" + `
Usage: bc2export.exe                (same as: bc2export.exe player)
       bc2export.exe player [--game <BC2 folder>] [--out <folder>] [--maps arica]
       bc2export.exe --version | --help

Player options:
  --game <folder>   your Battlefield: Bad Company 2 folder (default: found automatically: EA registry key, Steam libraries,
                    C:\Program Files\EA Games\Battlefield Bad Company 2)
  --out <folder>    the data folder to write (default: LastSquadData next to this program): set A = this folder (BC2_DATA, the browser
                    game: pick it in the game page), set B = <folder>/rust (BC2_RUST_DATA, the Rust game)
  --rust-out <dir>  put set B somewhere else;  --no-rust   write set A only
  --bot-bake <file> the bot-bake program, the last step (default: next to this program, then PATH);  --no-bot-bake   skip it
  macOS / Linux: the game folder is looked for inside Wine, CrossOver and Whisky bottles (below drive_c of every prefix)
  --maps <list>     maps to export: arica (default), or a comma list / all
  --jobs N          steps run at once (default: half the CPU cores; 1 = one after another with live output)
  --only id,id      run only these steps;  --from id   resume at a step;  --keep-going   go on after a failed step
  --dry-run         print the steps and the detected game folder, run nothing
`
}

const devHelp = `(every export command takes --full: raw/ gets every archive entry and the steps read it from there; default = partial:
          raw/ gets only the files outside readers open, the steps read the archives; dbx also writes catalogue.json)
  --map takes any level folder of the game (mp_002, nam_mp_002cq, ...) or the aliases arica / oasis; sound decodes
  maps/<folder>-sound-used.txt, or without one the shared game list + the WAVs the level reaches (--all-sound: everything)
  bc2export dbx --game <dir> --map arica --out <dir> [--workers N]
  bc2export rush --map <id> --out <data root> [--fe <export tree>] [--mode rush|squadrush]   (Rush facts from decoded level DBX)
  bc2export textures --game <dir> --map arica --out <dir>      (needs the dbx output in <dir>)
  bc2export materials --game <dir> --map arica --out <dir>
  bc2export meshes --game <dir> --map arica --out <dir>        (needs the dbx output in <dir>)
  bc2export level --game <dir> --map arica --out <dir>         (needs the dbx output in <dir>; writes level.json)
  bc2export misc --game <dir> --map arica --out <dir>          (needs the dbx output in <dir>; writes misc/)
  bc2export terrain --game <dir> --map arica --out <dir>       (needs the dbx output and level.json in <dir>; writes terrain/)
  bc2export physics --game <dir> --map arica --out <dir>       (needs the dbx output in <dir>; writes physics/)
  bc2export anim --game <dir> --map arica --out <dir>          (needs the dbx output in <dir>; writes anim/)
  bc2export all --game <dir> --map arica --out <dir> [--workers N] [--all-sound]   (every step above in order: dbx ... sound)
  bc2export sound --game <dir> --map arica --out <dir> [--limit N] [--only text] [--all-sound]   (decodes the used list only unless --all-sound; needs the dbx output and level.json in <dir>; writes sound/)
  bc2export audio --game <dir> --map arica --out <data root> [--only <pack>,...] [--world <dir with sounds.json + sounds/ of the world-sounds pack: default <data root>/<map>/world; grenade pack only>] (packs: see audio*.go registrations)   (audio packs -> <data root>/<pack folder: common/<pack>-audio/ by default>, straight from the game archives; needs no other step)
  bc2export post-programs --game <dir> --map arica --out <data root> [--only post,env] [--asm <dir>]   (the original post-process, sky and fog shaders as translated statement programs -> <data root>/common/post_programs.json (startup-00.fbrb, DX9) and <data root>/<map>/world/env_programs.json (level Dx9_Single.res, Environment* materials); needs no other step; --asm also writes each program's disassembly text)
  bc2export material-programs --game <dir> --map arica --out <data root> [--asm <dir>]   (every level DX9 material PS / VS (Dx9_Single.res, all db.lists rows) as whole translated statement programs -> <data root>/<map>/world/material_programs.json)
  bc2export world --game <dir> --map arica --out <data root> [--only gadgets,soldiers,terrain,objects,weapons,...]   (world data -> <data root>/<map>/world/, straight from the game archives: soldiermat / objmat / weaponmat are built in process, destruction configs and replay kill keys are embedded; needs no other step)
  bc2export fpp --game <dir> --map arica --out <data root> [--weapon <id>,...] [--only <part>,...] [--workers N]   (first-person weapon packs -> <data root>/common/fpp/<id>/ + PROVENANCE-fpp-<id>.md, straight from the game archives; the weapon tables are embedded)
  bc2export anim3p --game <dir> --map arica --out <data root> [--only locomotion,death-3p,ladder-3p,melee-3p,parachute-3p,weapon-3p,handitems-3p] [--world <folder with soldiers.json>]   (third-person animation packs -> <data root>/common/, straight from the game archives; the weapon table is embedded)
  bc2export anim-rust [--game <dir>] --out <data root> [--map arica] [--workers N]   (soldier animation export of the Rust port -> <data root>/common/anim/{clips.json,clips.bin,trees.json,masks.json,skeleton.json} + common/soldier-collision.json, straight from the game archives; needs no other step and no JS manifests)
  bc2export ragdoll-rust [--game <dir>] --out <data root> [--map arica]   (soldier ragdoll of the Rust port: the 14 bodies + 13 constraints of Characters/Ragdolls/ragdoll01.res -> <data root>/common/ragdoll/ragdoll01.json, straight from the game archives; stops unless every joint pivot pair coincides to 1e-5 m)
  bc2export shader-dump --game <dir> --map arica --out <dir> [--material SUBSTR ...] [--endswith S] [--exclude S] [--mark SUBSTR=LABEL] [--summary] [--shader-dir <dir>] [--materials-json <file>]   (DX9 shader database text dump, straight from the game archives)
  bc2export t2-objects --game <dir> --map arica|oasis --out <objmat.json> [--validation <objmat_validation.json>] [--trials 12]   (world-object material meta, straight from the game folder; needs the shader dump)
  bc2export t2-soldiers --game <dir> --map arica --out <soldiermat.json> [--validation <soldiermat_validation.json>] [--trials 30]   (soldier material meta, straight from the game folder; needs the shader dump)
  bc2export t2-weapons --game <dir> --out <weaponmat.json> [--validation <weaponmat_validation.json>] --weapons <weapons.json> [--maps arica,oasis] [--trials 12]   (weapon material meta, straight from the game folder; the models come from weapons.json; needs the shader dumps)`

func usage() {
	fmt.Fprint(os.Stderr, helpText())
	os.Exit(2)
}

// version is set by the release build: -ldflags "-X main.version=v0.1.0".
var version = "dev"

// noArgRun: started without arguments (double-click): the player export with defaults; the console waits for Enter at the end.
var noArgRun bool

// waitEnter keeps a double-clicked console window open.
func waitEnter() {
	fmt.Print("\nPress Enter to close ")
	bufio.NewReader(os.Stdin).ReadString('\n')
}

func main() {
	if len(os.Args) == 1 {
		noArgRun = true
		os.Args = append(os.Args, "player")
	} else {
		switch os.Args[1] {
		case "-h", "--help", "-help", "help":
			fmt.Print(helpText())
			os.Exit(0)
		case "--version", "-version", "version":
			fmt.Println("bc2export " + version)
			os.Exit(0)
		}
	}
	// --full (any command): write every archive entry to raw/ and read the later steps' inputs from there.
	// Default (partial): raw/ gets only the files readers outside the exporter open; later steps read the archives.
	args := []string{os.Args[0]}
	for _, a := range os.Args[1:] {
		if a == "--full" || a == "-full" {
			fullMode = true
			continue
		}
		args = append(args, a)
	}
	os.Args = args
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "dbx":
		fs := flag.NewFlagSet("dbx", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "output folder")
		workers := fs.Int("workers", 0, "worker goroutines (default: CPU count)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runExport(*game, *mapName, *out, *workers)
	case "meshes":
		fs := flag.NewFlagSet("meshes", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "export folder (holds raw/ and dbx/ of step 1; receives the output)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runMeshes(*game, *mapName, *out)
	case "textures", "materials":
		fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "export folder (holds raw/ and dbx/ of step 1; receives the output)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		if os.Args[1] == "textures" {
			err = runTextures(*game, *mapName, *out)
		} else {
			err = runMaterials(*game, *mapName, *out)
		}
	case "level", "misc":
		fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "export folder (holds raw/ and dbx/ of step 1; receives the output)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		if os.Args[1] == "level" {
			err = runLevel(*game, *mapName, *out)
		} else {
			err = runMisc(*game, *mapName, *out)
		}
	case "terrain":
		fs := flag.NewFlagSet("terrain", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "export folder (holds raw/ and dbx/ of step 1 and level.json; receives terrain/)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runTerrain(*game, *mapName, *out)
	case "physics":
		fs := flag.NewFlagSet("physics", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "export folder (holds raw/ and dbx/ of step 1; receives physics/)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runPhysics(*game, *mapName, *out)
	case "anim":
		fs := flag.NewFlagSet("anim", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "export folder (holds raw/ and dbx/ of step 1; receives anim/)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runAnim(*game, *mapName, *out)
	case "sound":
		fs := flag.NewFlagSet("sound", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "export folder (holds raw/ and dbx/ of step 1 and level.json; receives sound/)")
		limit := fs.Int("limit", 0, "decode only the first N tasks (test runs; no impulse responses)")
		only := fs.String("only", "", "decode only the tasks whose game path contains this text (test runs)")
		allSound := fs.Bool("all-sound", false, "decode every WAV (default: only the used list, maps/<map>-sound-used.txt; the rest is listed in index.json)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runSound(*game, *mapName, *out, soundOpts{limit: *limit, only: *only, allSound: *allSound})
	case "all":
		fs := flag.NewFlagSet("all", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "output folder")
		workers := fs.Int("workers", 0, "worker goroutines of the dbx step (default: CPU count)")
		allSound := fs.Bool("all-sound", false, "decode every WAV, not only the used list")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runAll(*game, *mapName, *out, *workers, *allSound)
	case "shader-dump":
		err = runShaderDump(os.Args[2:])
	case "t2-soldiers":
		err = runT2Soldiers(os.Args[2:])
	case "t2-objects":
		err = runT2Objects(os.Args[2:])
	case "t2-weapons":
		err = runT2Weapons(os.Args[2:])
	case "collpack":
		err = runCollPack(os.Args[2:])
	case "audio":
		fs := flag.NewFlagSet("audio", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "data root (receives common/<pack>-audio/)")
		only := fs.String("only", "", "comma-separated packs (default: all)")
		world := fs.String("world", "", "world folder with sounds.json + sounds/ (default <out>/<map>/world, written by --only world-sounds; grenade pack only)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		if *world == "" {
			// the world-sounds pack of this data root (bc2export audio --only world-sounds)
			*world = filepath.Join(*out, mapIDOf(*mapName), "world")
		}
		err = runAudio(*game, *mapName, *out, *only, *world)
	case "post-programs":
		err = runPostPrograms(os.Args[2:])
	case "material-programs":
		err = runMaterialPrograms(os.Args[2:])
	case "shader-map":
		err = runShaderMap(os.Args[2:])
	case "world":
		fs := flag.NewFlagSet("world", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "data root (receives <map>/world/)")
		only := fs.String("only", "", "comma-separated tools (default: all)")
		fe := fs.String("fe", "", "finished export tree of this map to read (bc2export all; default: export into a scratch folder)")
		pack := fs.String("world-pack", "", "objects-orig, visual-mods: folder with the world.json / world.bin the game reads")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		err = runWorld(*game, *mapName, *out, *only, *fe, *pack)
	case "anim3p":
		fs := flag.NewFlagSet("anim3p", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "data root (receives common/)")
		only := fs.String("only", "", "comma-separated parts: locomotion, death-3p, ladder-3p, melee-3p, parachute-3p, weapon-3p, handitems-3p (default: all)")
		world := fs.String("world", "", "folder with soldiers.json (skeleton, run-clip bone set; default <out>/<map>/world, written by bc2export world --only soldiers)")
		repo := fs.String("repo", "", "optional dev override: folder whose scripts/weapon-manifest.json is read (default: the embedded copy)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		if *world == "" {
			*world = filepath.Join(*out, mapIDOf(*mapName), "world")
		}
		err = runAnim3p(*game, *mapName, *out, *world, *repo, *only)
	case "fpp":
		fs := flag.NewFlagSet("fpp", flag.ExitOnError)
		game := fs.String("game", defaultGame, "game folder")
		mapName := fs.String("map", "arica", "map definition")
		out := fs.String("out", "", "data root (receives common/fpp/<id>/)")
		weapon := fs.String("weapon", "", "comma-separated weapon ids (default: all)")
		repo := fs.String("repo", "", "optional dev override: folder whose scripts/*.json weapon tables are read (default: the embedded copies)")
		workers := fs.Int("workers", 0, "weapons built at once (default 4)")
		only := fs.String("only", "", "build these parts instead of the weapon packs: textures, fpp-textures, optic, ladder, sprint (comma list)")
		fs.StringVar(&FppOrigDump, "orig", "", "shader dump folder of the map (written when empty): weapon / arms packs also get orig.json + orig.bin, textures in the shared common/fpp/orig_textures/ (original DX9 draws, for the Rust port)")
		fs.Parse(os.Args[2:])
		if *out == "" {
			usage()
		}
		if *only != "" {
			err = runFppParts(*game, *mapName, *out, *repo, *only)
		} else {
			err = runFpp(*game, *mapName, *out, *repo, *weapon, *workers)
		}
	default:
		if run, ok := ports[os.Args[1]]; ok { // self-registered builder ports (ports.go)
			err = run(os.Args[2:])
		} else {
			usage()
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		if noArgRun {
			waitEnter()
		}
		os.Exit(1)
	}
	if noArgRun {
		waitEnter()
	}
}

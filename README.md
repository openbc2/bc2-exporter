# bc2export: the data command for a player

`bc2export player` reads your own Battlefield: Bad Company 2 install and writes the two data folders the games use. No EA files are
shipped; everything is made from your copy.

| set | folder | used by |
|---|---|---|
| A | `<out>` | the browser game (bc2.dev) and the Rust game / server (`BC2_DATA`) |
| B | `<out>/rust` | the Rust game / server (`BC2_RUST_DATA`) |

The last step, `bot-bake`, is a Rust program (repo OpenBC2, not public yet (coming): `crates/bc2-server`, bin `bot-bake`) that writes the bot navigation files
into set B. Before starting the export, `player` checks `--bot-bake <file>`, the directory containing `bc2export`, its `bin/`
subdirectory, the sibling `../bin/`, then PATH.

## The one command

Windows (PowerShell or cmd, in the folder that holds `bc2export.exe` and `bot-bake.exe`):

    bc2export.exe player --out C:\LastSquadData

macOS (Terminal, in the folder that holds `bc2export` and `bot-bake`):

    ./bc2export player --out ~/LastSquadData

Then start the game with `BC2_DATA=<out>` and `BC2_RUST_DATA=<out>/rust` (the start scripts of the release do this).

The game folder is found automatically:

* Windows: the EA registry key, Steam libraries, `C:\Program Files (x86)\EA Games\Battlefield Bad Company 2`.
* macOS (and Linux): inside Wine-style prefixes, below `drive_c` of each one: `~/.wine`, `~/.local/share/wineprefixes/*`,
  CrossOver bottles (`~/Library/Application Support/CrossOver/Bottles/*`), Whisky bottles
  (`~/Library/Containers/com.isaacmarovitz.Whisky/Bottles/*`), and the `WINEPREFIX` variable. In each: `Program Files` and
  `Program Files (x86)`, then `EA Games`, `Origin Games` or `Steam/steamapps/common`, folder `Battlefield Bad Company 2`.
  On macOS, the search also includes the bottle directory set in CrossOver preferences. For Steam, it also checks libraries listed
  in `steamapps/libraryfolders.vdf` using the bottle's drive mappings.
* Not found: the message lists every place that was looked at. `--game <folder>` always wins (the folder that holds
  `Dist/win32/package.mft`).

## Options

    --game <folder>     the BC2 folder (default: found automatically)
    --out <folder>      set A (default: LastSquadData next to the program); set B goes to <folder>/rust
    --rust-out <dir>    put set B somewhere else            --no-rust       write set A only (the browser game's folder)
    --bot-bake <file>   the bot-bake program                --no-bot-bake   skip the last step
    --jobs N            steps at once (default: half the cores; 1 = one after another with live output)
    --memory GB         memory the steps running at once may use together (default 4; more = faster on a big machine)
    --only id,id        run only these steps, up to date or not (the steps they need are taken as done)
    --from id           run the steps from this one on, up to date or not    --keep-going    go on after a failed step
    --force             run every step, also those that are up to date
    --dry-run           print the steps, whether each would run and why, and the detected game folder; run nothing
    --keep-export       keep the whole export tree fe/arica (default: delete what no game reads)

A full run without `--only` / `--from` deletes the shader dump in set B's `_work` folder. Export tree cleanup also removes unused files
from `fe/<map>` and preserves any set B output stored there.

## Running it again

Run the same command again into the same `--out` folder (for example after getting a newer exporter): only the steps whose code
changed run, with the steps that need them; the others are up to date and skipped. A run that was stopped (a crash, Ctrl+C, a
failed step) goes on where it stopped. The end of the run lists every step that ran and why, and the number of skipped steps:

    == ran world-go in 81.2s (changed: code)
    == ran fe-arica in 40.1s (restored: world-go reads its files)
    == up to date (skipped): 93 steps

How it decides (`player_stamp.go`): after a step succeeds, `<out>/.bc2export/steps/<id>.json` records its key, a hash of

* the step's code: its subcommand (and audio packs) with everything they reach, as listed in `go/cmd/bc2export/stepcode_gen.go`,
  plus the code every step runs and the Go version;
* its command line (with the folders), the game folder's `Dist` and `Package` (path, size and time of every file), `--repo` and the
  bot-bake program;
* the keys of the steps it needs: a step whose key changes makes every step that needs it run too.

`<out>/.bc2export/files.json` lists every output file with its size and time: a file that was deleted or changed by hand makes the
steps that wrote it run again. The export trees `fe/<map>` and `_work`, deleted after a full run, are made again only when a step
that reads them has to run. `--force` runs everything; deleting `<out>/.bc2export` does the same. `--only <id>` after a full run
does not bring the trimmed export tree back: a step that reads `fe/<map>` needs a run without `--only` (or `--keep-export` once).

For developers: `stepcode_gen.go` is generated (`go generate` in `go/cmd/bc2export`, or `go run ./cmd/stepcode` in `go/`).
`go test` fails while it is stale, so a code change cannot reach a release without changing the keys of the steps it affects.

## How long, how big (measured 2026-12-12, Windows, 12 cores / 64 GB, `--jobs 6`, Arica only)

Full run, one command, nothing cached: **7 min 48 s** (99 steps; the step times add up to 39 min, 6 at a time). Output **2.2 GB in
21 452 files**:

| folder | size |
|---|---|
| `<out>/fe` (the part of the export tree the games read) | 308 MB |
| `<out>/arica` + `<out>/common` (set A) | 250 MB + 407 MB |
| `<out>/rust` (set B) | 1.3 GB |

With `--keep-export` set A also keeps the whole export tree (about 1.5 GB more). Set B alone on a finished set A takes about 7 min.
During the run add about 0.5 GB for the shader dump and up to 3 GB for `<out>/_inflate` (both deleted at the end). Memory (measured
2026-12-21, 106 steps without bot-bake): the default `--memory 4` peaks at about 3.9 GB for all the steps together and takes about 10 min;
`--memory 8` peaks at 5.9 GB and takes about 6.5 min.

## Adding an original sound or texture

A plain "take this original sound wave (or texture) and write it as <file>" is one line of `go/cmd/bc2export/extracts.json`, no Go
code. The list is built into the program (`go:embed`); the step `extracts` (set B) reads it and writes the files and one manifest per
set. Rows are grouped in sets; a set has a folder (`dir`, below set B), a `manifest` file name, and rows of one kind:

    {"kind": "wave",    "src": "Sound/UI/Some_Wave", "out": "waves/some.opus", "mix": "stereo"}
    {"kind": "wave",    "src": "Sound/Folder/Wind/*", "out": "waves/", "mix": "stereo"}      every wave below the prefix, files named by the wave
    {"kind": "wave",    "src": "Sound/UI/Alarm_Wave", "out": "waves/alarm.opus", "template": "Sound/SimpleSound"}   + the template's loudness fields in the manifest row
    {"kind": "texture", "src": "MP007_Snow02", "out": "MP007_Snow02.dds"}                      (a texture set names its level, e.g. "mp_007")

`mix` is `keep` (default, mono / stereo only) or `stereo` (a 6-channel wave is folded to 2 with the original mixer's matrix).
An unknown kind, a source that is not in the game, or two rows writing the same file stops the step with an error naming the row.
To try a list without rebuilding: `bc2export player --only extracts --extracts my.json --out <folder>` (or `bc2export extracts --extracts
my.json --out <set B folder>`); the file's bytes are part of the step's key, so a changed list reruns just that step.

## Notes

* The two sets overlap on purpose: the same exporter writes some of the same files into both (weapons, vehicles, collision pack,
  soldiers, terrain ...). Set B's copies are the richer ones (original shader draws, seats, damage, ...), the Rust readers prefer them.
* `player_steps.go` (set A rows) and `player_rust_steps.go` (set B rows, `rust-*`, and `bot-bake`) are the step table. Each step is this
  program run with its own subcommand, so any step can be run alone: `bc2export player --only rust-fpp --out ... `.
* Memory: each step has a planned peak (`playerStepMB` in `player_steps.go`, measured); it runs with that Go memory limit, and the
  scheduler starts a step only while the plans of the running steps fit in `--memory`. The steps share the inflated game archives
  through `<out>/_inflate` (at most 3 GB, deleted at the end) instead of each holding them in memory.

## Legal

Part of OpenBC2, an unofficial fan project. It is not affiliated with, endorsed or sponsored by Electronic Arts Inc. or DICE.
Battlefield and Bad Company are trademarks of their respective owners. This tool ships no game files; it reads your own copy.

Licence: GPL-3.0-or-later (`LICENSE`); contributions with a DCO sign-off (`git commit -s`), as in the OpenBC2 repo (coming).

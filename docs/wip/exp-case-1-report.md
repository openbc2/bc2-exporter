# EXP-CASE-1: the player export on a case-sensitive file system

Result: `bc2export player --no-bot-bake --memory 8` runs to the end on Linux (WSL Ubuntu 24.04, ext4), 106 of 106 steps. The sha256 of all
32879 output files (without `.bc2export/`) equals a Windows export of the same commit, by relative path (path case included): 0 differences.
Lists: scratchpad `expcase/sha-win.txt`, `sha-linux.txt` (kept; the output trees are deleted).

## Root causes
1. The game names one folder in several cases ("Levels" / "levels", "Objects" / "objects"; the archives of different patches differ). Windows
   and macOS merge them (first writer wins, so the case of a folder depended on the write order). Linux made two folders: the reader
   asked for `levels/MP_006CQ.dbx.json`, the file lay in `Levels/`; collpack and vehicle-projections found two `objects` folders.
2. A reference of the game differs in case from the archive entry it points to (`textures/Menu/minimap/icons0.dds`, `Objects/Weapons`,
   `anim/Characters/Skeletons/ske01.json`, `physics/Objects/...`, `meshes/Objects/...`).
3. Not a case problem, found on the way: `gaps` and `census` read the exporter's own Go source from the path baked in at build time
   (`runtime.Caller`). That fails for any exe run away from its build tree (the cross-built Linux exe, a downloaded exe): `rust-gaps`
   failed.

## Fix
- `foldtree.go`: ONE lookup (`foldTree.resolve`, `readFoldFile`, `foldPath`; cached listings, one re-list on a miss). An exact name wins;
  two names that differ only in case are an error naming both; missing = `fs.ErrNotExist`. It replaces the two private copies
  (`cpSources.resolve` of collpack, `vpLoadRefPartition` of vehicle-projections; `cpSources` is now a thin wrapper).
- `treeRel` (export.go): `safeRel` with lower-case directories, used for every path of the export tree that is written and read back by an
  archive name (raw, dbx, textures, meshes, anim, physics, terrain, misc, level). The folder exists in one case, so what is written and
  what is read agree on every system, and the Windows result no longer depends on the write order. `safeRel` stays for names that carry
  meaning in the output (the sound packs cut the `sound/wav/Sound/` prefix; lower-casing it first changed ~200 pack file names).
- Readers that open a tree file by a game reference use the lookup: levels (conquest, vehicle-spawns, collapse areas, world dbx docs), the
  vehicle / stationary glb, physics, textures, skeleton / pose / weapon folders, map assets, gadget models.
- `gaps` / `census`: the source comes from the exe (`//go:embed *.go`, `census.go`), one reader (`censusReadFS`) for the folder and the embed.
  `internal/stepcode` skips its own generated file when it hashes an embed pattern (else it never settles).
- Game folder search on Linux / macOS (`gamedir_other.go`): the Wine / CrossOver / Whisky prefixes as before, plus the Steam client libraries
  of the user (`~/.steam/steam`, `~/.local/share/Steam`, Flatpak Steam, macOS Steam; libraryfolders.vdf followed), then the default
  folder. A place that is not there is listed in the "not found" message with the `--game` hint.

## Differences to the Windows output of the commit before
Directories under the export tree are now lower case (`dbx/Levels/...` -> `dbx/levels/...`; file names keep their case); manifests that
list those paths say the same. Windows and macOS read both the same (case-insensitive); a Linux reader must look files up case-insensitively
(openbc2: not touched). Output of `gaps` / `census` now carries the embedded source, so it changes with every source change (as before).

## Checks
- `go test ./...` green, `go vet ./...` only the three known `unsafe.Pointer` notes of internal/opusenc, `bash tools/re-guard.sh` ok.
- New tests: `foldtree_test.go` (exact hit, case-only hit, exact wins over a twin, ambiguous names both, missing, written after the first
  listing; the twin cases skip on a case-insensitive disk) and `TestTreeRel`.
- CI (`.github/workflows/ci.yml`) only tests: left alone.

## Not done / notes
- Run times: Linux 12.4 min (`--jobs 4`), Windows 11 min, both with `--no-bot-bake --memory 8`, while the other ran at the same time.
- bot-bake (a Rust tool) was not run on Linux (`--no-bot-bake`).
- New facts about the original: none.

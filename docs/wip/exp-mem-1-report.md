# EXP-MEM-1: player export memory (2026-12-21)

Goal: the whole `bc2export player` run under about 4 GB, output byte-identical.

## Where the memory went

* `payloadPool` (rawpool.go) kept every archive it inflated for the whole process. The steps that walk every level (`rust-weather`,
  `rust-fx`, `rust-weatherfx`, `rust-levelfx`) inflated all compressed archives (14.6 GB) and held them, while they read only tens of
  MB of entries from them. The per-map steps held 1 to 3 GB of level archives each, and every step process inflated its own copy.
* `fxrust` held all 4556 decoded WAVs (about 900 MB) until the end, although it writes Opus only.
* `fpp` opened the level mesh archive once per weapon and worker (`levels/mp_common`, 560 MB inflated, four at a time).
* GOGC 100 lets a heap grow to twice its live size; six such steps at once gave 32 GB.

## What changed

* `fbrb.Payload` can read from an inflated file on disk (`InflateTo`, `OpenInflated`) as well as from memory.
* rawpool.go: a run-wide inflate folder (`BC2EXPORT_INFLATE_DIR`, set by `player` to `<out>/_inflate`, at most 3 GB, deleted at the end).
  Steps read their entries from it with ReadAt, instead of each step inflating into memory. Archives beyond the 3 GB budget go to the
  in-memory pool, now capped at 1 GiB. It drops the least recently used payload and keeps copies of the entries already read from it
  (256 MB, first in, first out), so a walker step does not inflate the same archive again (without the copies `mp_common` was inflated
  34 times).
* soundstore.go reads through the pool (`pool.entry`), no per-archive payload pinned.
* audio.go `prepareOpus`: fxrust drops each WAV once encoded and keeps its size and sha256.
* fpp.go reads the mesh archive through the pool.
* player: the `heavy` flag is now `mb`, a planned peak per step (`playerStepMB`, default 600). A step starts only while the planned
  peaks of the running steps fit in `--memory` (default 4 GB). A step planned above the budget runs alone. Each step runs with
  `GOMEMLIMIT=<mb>MiB` unless the user set GOMEMLIMIT or GOGC. `--list-json` writes `mb` instead of `heavy`.
* audioloopfields.go: the loop index walks the sound partitions in name order. On main, `common/rocket/flight.json` (+ its PROVENANCE
  byte count) took the `offset` of whichever template the map order gave first; two main runs differed there.

## Per step (Windows peak working set MB / s, each step alone)

| step | main | branch |
|---|---|---|
| rust-weather | 15339 / 68.8 | 3450 / 52.7 (2387 / 50.6 at its 2.4 GB limit) |
| rust-fx | 11064 / 108.0 | 4722 / 97.1 (2141 / 101.9 at 2 GB) |
| rust-weatherfx | 7629 / 34.8 | 3185 / 33.4 (2057 / 32.9 at 2 GB) |
| rust-world | 4509 / 172.2 | 595 / 139.2 |
| weapons-go | 4435 / 120.2 | 510 / 109.4 |
| rust-fpp | 4311 / 16.8 | 214 / 10.1 |
| rust-levelfx | 3918 / 33.3 | 1826 / 28.0 |
| fpp-go | 3630 / 17.9 | 99 / 1.3 |
| rust-objects-orig | 3524 / 50.6 | 1228 / 42.2 |
| world-go | 3199 / 89.4 | 1012 / 81.7 |
| fe-arica | 2541 / 40.8 | 861 / 41.7 |
| world-sounds | 2454 / 14.4 | 1157 / 9.9 |
| rust-anim | 2333 / 9.9 | 761 / 4.6 |

Sum of all step times alone: 1295.7 s on main, 864.6 s on the branch. The "branch" column ran without a limit; the values in brackets
ran under GOMEMLIMIT (the limit the player sets), which costs those steps no time. A limit near the live heap does cost time
(world-go at 1000 MiB: 238 s instead of 89).

## Whole run (`player --jobs 6 --no-bot-bake`, Windows, 12 cores / 64 GB; tree peak = summed working set of all processes)

| run | tree peak | wall |
|---|---|---|
| main (two runs) | 31981 / 31817 MB | 443.9 / 422.2 s |
| branch `--memory 4` (default, two runs) | 3796 / 3914 MB | 592.9 / 606.4 s |
| branch `--memory 8` | 5926 MB | 392.3 s |

## Byte compare (sha256 of all 32879 files)

* branch (default) = main run 1: all files identical.
* branch vs main run 2: only `common/rocket/flight.json` and `common/PROVENANCE-rocket.md` differ. That is main's own run-to-run
  difference (main 1 vs main 2 differ in exactly those two), fixed above.
* branch `--memory 4` = branch `--memory 8` = branch repeat run: identical.

## Not measured / notes

* bot-bake was skipped (`--no-bot-bake`); it is not a Go step.
* Measured on Windows only. On Linux (WSL ext4) the run fails on case: `world effects` asks for `dbx/levels/MP_006CQ.dbx.json` and
  collpack reports an ambiguous case-insensitive path. That is a separate exporter bug on case-sensitive file systems.
* Below 4 GB: the walker steps hold the 1 GiB pool plus the entries they collect (about 2 GB live); a lower budget would need them to
  read the level archives in order of their files rather than by asset.

# EXP-LIST-1: simple extracts as rows of one JSON list

## What changed
- `go/cmd/bc2export/extracts.json` (go:embed) + `extracts.go`: one step `extracts` (set B, `extracts --map arica --out {rust}`) reads the list and writes
  files and one manifest per set. `--extracts <file>` on `extracts` and on `player` overrides the embedded list.
- Migrated: `winter-sounds` (audio pack + step `rust-winter-sounds`, 47 wind waves as one `*` row, 4 beds, the alarm with its template fields; mix `stereo` =
  the original mixer's 6 to 2 matrix) and `snow-textures` (port + step, 9 MP_007 textures). Removed: audiowintersounds.go, snowtextures.go
  (the mixer, the template reader and the manifest row writer moved into extracts.go, no second copy).
- Sets: a wave set's manifest is `{version, files}` (winter-sounds.json), a texture set's `{version, notes, level, textures}` (snow-textures.json): same bytes as before.
- Validation (`parseExtracts`, no game data): bad JSON / unknown field, version, unknown kind, mixed kinds in one set, bad path, wrong extension, unknown mix,
  template without `template_key`, two rows (or sets) writing the same file; at run time a missing source, a texture name that is not unique, two waves of a `*` row on one file. Errors name set + row.
- Step key: the embedded list is hashed in the step's code unit (`port:extracts`, stepcode follows the go:embed var; checked: a changed byte changes the hash);
  an override list adds the sha256 of its bytes to the step's inputs (`stepInputs.extracts`), so a changed list reruns only this step.
- Left alone (real logic, own manifest / provenance shapes): ui-sting, spot-click, mortar-beep, menu-music (WAV, own archive), all other audio packs; texture steps with
  conversion logic (hud-icons, killcam-icons, objective-icons, awardart ...). ui-sting / spot-click / mortar-beep write hudConfig-field maps, sha256 lists and
  PROVENANCE tables that the generic manifest does not model; moving them would change their files.
- Set A rows are not supported: the step writes below the set B root only (both migrated sets were set B).

## Proof
1. Full `player --no-bot-bake --memory 8`, main build (c8eae0c) vs branch build: sha256 of all files except `.bc2export/`: 32879 files each, `diff sha-main.txt sha-branch.txt` empty = identical
   (sha lists: scratchpad `explist/sha-main.txt`, `sha-branch.txt`; trees deleted).
2. Test list = embedded list + a set `test-wave` (Sound/UI/Pickup_Weapon_01_Wave -> common/extract-test/pickup.opus), `player ... --extracts list-test.json` into the finished branch tree:
   `== ran extracts in 26.9s (changed: command line, extracts)` / `== up to date (skipped): 104 steps`; `rust/common/extract-test/pickup.opus` (10612 bytes) + `test.json` written.
3. `go test ./...` ok, `go vet ./...` only the three known unsafe.Pointer notes (opusenc), `tools/re-guard.sh` ok.
   Tests: `extracts_test.go` (validation table without game data, embedded list valid, list digest changes the step key, argv, manifest row, stereo mix).

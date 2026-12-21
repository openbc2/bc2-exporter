# EXP-PUBLIC-1 report

- .gitignore: added `*.exe`, `.claude/`.
- References to the private browser prototype: 78 lines in 59 files -> 0 (the last one, the `_source` note in vehiclespawns_extra.go, now names "earlier browser prototype").
  (`row["_source"]` is written into vehicle-spawns output; changing it changes output, so it is left for the maintainer to decide).
  Comments now say "the earlier browser prototype". The `--repo` flag (player, stationary, vehicles, vehicle projections,
  gadget models, fpp, anim3p) keeps its behaviour; help text is "folder with an older checkout; optional, maintainers only".
  The shsurvey testdata gen scripts point at `../prototype/tools/shader_survey`. No dead code path found.
- Other private names: the old name of the game repo (about 70 comment lines, one `census --rust` help/error string) -> `OpenBC2`.
  No reverse-engineering tool names or private repo names (only the word "decompose"), no e-mails, IPs, personal names or home paths.
  Remaining JS file names in comments (client/props-physics.js etc.) name prototype files without repo name; left.
- README: OpenBC2 repo marked "(coming)"; bc2.dev kept (main.go / player.go runtime messages still print bc2.dev, unchanged).
- go vet: 3 unsafe.Pointer notes in opusenc (cbuf.go:42, encoder.go:67, 71) left. They convert uintptr addresses of
  C-heap memory (ccgo libc malloc / tls.Alloc) to Go pointers; no safe rewrite exists without hiding the pattern. Not touched.
- Code changed: only help-text / error strings (flag descriptions, fpp error) -> `go generate` refreshed stepcode_gen.go. Export outputs unchanged;
  opusenc untouched, so no byte comparison needed.
- Proof: go build ok, go test ./... ok, re-guard ok.

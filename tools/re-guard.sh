#!/usr/bin/env bash
# Fails when tracked files carry reverse-engineering traces of the original exe.
# Evidence from the original game's executable lives in the private RE store; code and docs cite it only as re:Sxxxx.
# Checks: Ghidra auto names (FUN_ / DAT_ / LAB_ / PTR_ / thunk_), exe virtual addresses (0x00400000-0x02ffffff, also written 0x1xxxxxx / 0x2xxxxxx),
# paths into the old docs/re/ folder, RE report names (*-re.md, w<N>-...-report, weather-exe-report), tool names used as evidence (Ghidra, frida, x64dbg), the private RE repo name and unresolved re:SITE placeholders.
# Usage: bash tools/re-guard.sh [--untracked]   (--untracked also checks new files not yet added)
# Runs on macOS (bash 3.2, BSD tools) and Git Bash; git grep does the matching, so no GNU grep flags are needed.
set -u
cd "$(dirname "$0")/.." && cd "$(git rev-parse --show-toplevel)" || exit 2

extra=""
if [ "${1:-}" = "--untracked" ]; then
  extra="--untracked"
fi

# Files that may name the patterns: this guard itself.
skip=(":(exclude)tools/re-guard.sh")

# Known non-addresses that fall in the exe range (path:hex), one per line.
allow='go/cmd/bc2export/collpack.go:0x004e4942
go/cmd/bc2export/audiofxpacks_test.go:0x004e4942
go/cmd/bc2export/mapassets_wrecks.go:0x00ff0000
go/cmd/bc2export/levelfx.go:0x007fffff
go/cmd/bc2export/projrust.go:0x007fffff
go/internal/shaderdb/shaderdb.go:0x1000000
go/internal/shaderdb/shaderdb_test.go:0x1000000'

nb='(^|[^A-Za-z0-9_])'
checks=(
  "Ghidra auto name|${nb}(FUN|DAT|LAB|PTR|thunk)_[0-9A-Fa-f]{6,8}"
  "exe virtual address|${nb}0x(00[4-9A-Fa-f][0-9A-Fa-f]{5}|0[12][0-9A-Fa-f]{6}|[12][0-9A-Fa-f]{6})([^0-9A-Za-z_]|$)"
  "path into the old docs/re/|(^|[^/A-Za-z0-9_-])docs/re/"
  "RE report name|(^|[^A-Za-z0-9_-])([a-z0-9-]+-re\.md|w[0-9]+-[a-z0-9-]*re[a-z0-9-]*-report|weather-exe-report)"
  "tool named as evidence|(^|[^A-Za-z0-9_])([Ff]rida|Ghidra|x64dbg)([^A-Za-z0-9_]|$)"
  "private RE repo|(^|[^A-Za-z0-9_-])bc2-re([^A-Za-z0-9_-]|$)"
  "unresolved citation placeholder|re:SITE[0-9]"
)

fail=0
for c in "${checks[@]}"; do
  name="${c%%|*}"
  pat="${c#*|}"
  hits="$(git grep -n -I -E $extra -e "$pat" -- . "${skip[@]}" 2>/dev/null || true)"
  if [ -n "$hits" ]; then
    # drop allowlisted path:hex pairs
    while IFS= read -r a; do
      [ -z "$a" ] && continue
      p="${a%%:*}"
      h="${a#*:}"
      hits="$(printf '%s\n' "$hits" | awk -v p="$p" -v h="$h" 'index($0, p ":") != 1 || index($0, h) == 0')"
    done <<EOF
$allow
EOF
  fi
  if [ -n "$hits" ]; then
    echo "re-guard: $name (cite original-exe evidence as re:Sxxxx instead):"
    printf '%s\n' "$hits" | head -40
    n="$(printf '%s\n' "$hits" | wc -l | tr -d ' ')"
    echo "  ($n line(s))"
    fail=1
  fi
done

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "re-guard: ok"

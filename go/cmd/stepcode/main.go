// stepcode writes go/cmd/bc2export/stepcode_gen.go, the code fingerprint of every export step (internal/stepcode). Run from
// go/cmd/bc2export by `go generate` (player_stamp.go), or: go run ./cmd/stepcode [<main package folder>] from go/.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"bc2export/internal/stepcode"
)

func main() {
	dir := "."
	if len(os.Args) > 1 {
		dir = os.Args[1]
	} else if _, err := os.Stat(filepath.Join("cmd", "bc2export")); err == nil {
		dir = filepath.Join("cmd", "bc2export")
	}
	src, err := stepcode.Generate(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "stepcode:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(filepath.Join(dir, stepcode.GenFile), src, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "stepcode:", err)
		os.Exit(1)
	}
}

package main

// Go ports of the earlier browser prototype build-vehicle-wrecks.js and build-minimap-data.js (Go-only plan step 4).
// Shared helpers: ordered JSON like JSON.stringify(v, null, 1), argument parsing, write / --check. PROVENANCE*.md are not written.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func init() {
	registerPort("sky-clouds", maRunSkyClouds)
	registerPort("vehicle-wrecks", maRunVehicleWrecks)
	registerPort("minimap", maRunMinimap)
}

// maKV / maObj: object with JavaScript insertion order. Values: nil, string, int, float64, []any, maObj.
type maKV struct {
	K string
	V any
}
type maObj []maKV

func maSha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// maStringify is JSON.stringify(v, null, 1).
func maStringify(v any) string {
	var b strings.Builder
	maWrite(&b, v, 0)
	return b.String()
}

func maWrite(b *strings.Builder, v any, depth int) {
	ind := func(d int) { b.WriteString("\n"); b.WriteString(strings.Repeat(" ", d)) }
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			ind(depth + 1)
			maWrite(b, e, depth+1)
		}
		ind(depth)
		b.WriteByte(']')
	case maObj:
		if len(x) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, e := range x {
			if i > 0 {
				b.WriteByte(',')
			}
			ind(depth + 1)
			cpJsString(b, e.K)
			b.WriteString(": ")
			maWrite(b, e.V, depth+1)
		}
		ind(depth)
		b.WriteByte('}')
	default:
		cpCanon(b, v)
	}
}

type maArgs struct {
	mapID, data, out string
	check            bool
}

func maParse(name string, args []string) (maArgs, error) {
	a := maArgs{mapID: "arica", data: "data"}
	for i := 0; i < len(args); i++ {
		next := func() string {
			i++
			if i >= len(args) {
				return ""
			}
			return args[i]
		}
		switch args[i] {
		case "--map":
			a.mapID = next()
		case "--data":
			a.data = next()
		case "--out":
			a.out = next()
		case "--check":
			a.check = true
		default:
			return a, fmt.Errorf("%s: unknown argument %q (use --map <id> --data <dir> --out <dir> --check)", name, args[i])
		}
	}
	if a.out == "" {
		a.out = a.data
	}
	return a, nil
}

type maFile struct {
	path string // under the out dir
	data []byte
}

// maEmit writes the files (or compares them with the disk under --check, exit status 1 on a difference).
func maEmit(name string, a maArgs, files []maFile) error {
	if a.check {
		bad := 0
		for _, f := range files {
			disk, err := os.ReadFile(filepath.Join(a.out, f.path))
			if err != nil || !bytes.Equal(disk, f.data) {
				fmt.Fprintf(os.Stderr, "DIFFERENT: %s\n", f.path)
				bad++
			}
		}
		if bad > 0 {
			return fmt.Errorf("%s check failed (%d file(s))", name, bad)
		}
		fmt.Printf("%s OK (%d files)\n", name, len(files))
		return nil
	}
	total := 0
	for _, f := range files {
		p := filepath.Join(a.out, f.path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, f.data, 0o644); err != nil {
			return err
		}
		total += len(f.data)
	}
	fmt.Printf("%s: wrote %d files (%d bytes)\n", name, len(files), total)
	return nil
}

// maSrc names an input file below the export tree (no size / hash is pinned; the outputs list the measured ones).
type maSrc struct {
	rel string
}

func maReadSrc(root string, p maSrc) ([]byte, error) {
	buf, err := readFoldFile(root, p.rel)
	if err != nil {
		if foldMissing(err) {
			return nil, fmt.Errorf("source %s: missing", p.rel)
		}
		return nil, fmt.Errorf("source %s: %v", p.rel, err)
	}
	return buf, nil
}

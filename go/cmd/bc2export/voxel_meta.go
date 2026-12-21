package main

// Port of the earlier browser prototype (+ server/collision-meta.js deriveMeta/buildMetaBytes):
// data/<map>/collision.json (the world collision.json with `glassBatches` replaced by source fingerprints, `derived` and `glass`)
// and the byte copy data/<map>/collision.bin. PROVENANCE.md is not written, and the reference validation of the JS (decodeCollision
// geometry sample) is not ported: the output bytes do not depend on it.
//   bc2export collision-meta --map <id> --data <data root> [--out <data root>]

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func init() { registerPort("collision-meta", vxRunCollisionMeta) }

var vxSourceFiles = []string{"collision.json", "collision.bin", "world.json", "world.bin", "destruction.json", "destruction.bin", "terrain.json", "terrain.bin"}

func vxRunCollisionMeta(args []string) error {
	fs := flag.NewFlagSet("collision-meta", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id")
	data := fs.String("data", "", "data root with <map>/world/*")
	out := fs.String("out", "", "output data root (default = -data)")
	fs.Parse(args)
	if *data == "" {
		return fmt.Errorf("collision-meta: --data <data root> is required")
	}
	if *out == "" {
		*out = *data
	}
	src := filepath.Join(*data, *mapName, "world")
	files := map[string][]byte{}
	for _, n := range vxSourceFiles {
		b, err := os.ReadFile(filepath.Join(src, n))
		if err != nil {
			return fmt.Errorf("data/%s is not usable: %v", *mapName, err)
		}
		files[n] = b
	}
	text, err := vxDeriveMeta(files, *mapName)
	if err != nil {
		return fmt.Errorf("data/%s is not usable: %v", *mapName, err)
	}
	dir := filepath.Join(*out, *mapName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "collision.bin"), files["collision.bin"], 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "collision.json"), []byte(text), 0o644)
}

func vxDeriveMeta(files map[string][]byte, mapID string) (string, error) {
	var world vxWorldJSON
	if err := json.Unmarshal(files["world.json"], &world); err != nil {
		return "", fmt.Errorf("world.json: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(files["collision.json"]))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return "", fmt.Errorf("collision.json: not an object")
	}
	var b strings.Builder
	b.WriteByte('{')
	n := 0
	sawSource := false
	var version, mapV string
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return "", err
		}
		key := kt.(string)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return "", err
		}
		var cb bytes.Buffer
		if err := json.Compact(&cb, raw); err != nil {
			return "", err
		}
		switch key {
		case "version":
			version = cb.String()
		case "map":
			mapV = cb.String()
		}
		if key == "glassBatches" {
			continue
		}
		if n > 0 {
			b.WriteByte(',')
		}
		n++
		if key == "source" {
			sawSource = true
			if version != "2" || mapV != `"`+mapID+`"` {
				return "", fmt.Errorf("collision.json: expected version 2 / map %s", mapID)
			}
			b.WriteString(`"source":{"tool":`)
			b.Write(cb.Bytes())
			b.WriteString(`,"files":{`)
			for i, name := range vxSourceFiles {
				sum := sha256.Sum256(files[name])
				if i > 0 {
					b.WriteByte(',')
				}
				fmt.Fprintf(&b, `"%s":{"size":%d,"sha256":"%s"}`, name, len(files[name]), hex.EncodeToString(sum[:]))
			}
			b.WriteString(`}},"derived":{"schema":2,"by":"scripts/build-collision-meta.js"},"glass":{"batches":{`)
			first := true
			for id, batch := range world.Batches {
				if !batch.Glass {
					continue
				}
				if !first {
					b.WriteByte(',')
				}
				first = false
				fmt.Fprintf(&b, `"%d":{"mesh":`, id)
				cpJsString(&b, batch.Mesh)
				fmt.Fprintf(&b, `,"vertices":%d,"indices":%d,"instances":%d}`, batch.Vertices, batch.Indices, len(batch.Instances))
			}
			b.WriteString(`}}`)
			continue
		}
		cpJsString(&b, key)
		b.WriteByte(':')
		b.Write(cb.Bytes())
	}
	if !sawSource {
		return "", fmt.Errorf("collision.json: no `source` field to replace")
	}
	b.WriteByte('}')
	return b.String(), nil
}

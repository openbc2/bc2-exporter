package main

// shader-map: links a captured DX11 pixel shader (md5 of its bytecode, first 10 hex = the RenderDoc dump hash of
// OpenBC2 tools/rdc) to the level's material rows and the DX9 shaders of the same rows, so a captured draw
// finds its material (world.json `materials[].key` ends with the material name) and its DX9 program.
//
//	bc2export shader-map --game <dir> --map arica --out <file.json>

import (
	"crypto/md5"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"bc2export/internal/shaderdb"
)

func runShaderMap(args []string) error {
	fs := flag.NewFlagSet("shader-map", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	mapName := fs.String("map", "arica", "map definition")
	out := fs.String("out", "", "output json file")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	m, err := loadMap(*game, *mapName)
	if err != nil {
		return err
	}
	st, err := openStore(*game, "", m)
	if err != nil {
		return err
	}
	dbs := map[string]*shaderdb.DB{}
	for _, v := range []string{"Dx9", "Dx11"} {
		data, err := st.read(fmt.Sprintf("Levels/%s/Shaders/%s_Single.res", m.Level, v))
		if err != nil {
			return err
		}
		if dbs[v], err = shaderdb.Parse(data); err != nil {
			return fmt.Errorf("%s: %v", v, err)
		}
	}
	d9, d11 := dbs["Dx9"], dbs["Dx11"]
	names := map[[16]byte]string{}
	for _, nh := range d11.Materials {
		names[nh.Hash] = nh.Name
	}
	type keyID struct {
		mat, frag, geo [16]byte
		flags          [40]byte
	}
	dx9Row := map[keyID]int{}
	for i, k := range d9.Keys {
		dx9Row[keyID{k.Material, k.Fragment, k.Geometry, k.Flags}] = i
	}
	rows := map[string][]any{}
	for i, k := range d11.Keys {
		if i >= len(d11.Solutions) {
			break
		}
		sol := d11.Solutions[i]
		if sol.Ps < 0 || sol.Ps >= len(d11.Ps) {
			continue
		}
		h := md5.Sum(d11.Ps[sol.Ps].Code)
		hash := hex.EncodeToString(h[:])[:10]
		row := om("material", names[k.Material], "dx11_row", i, "dx11_ps", sol.Ps, "flags", hex.EncodeToString(k.Flags[:]))
		if j, ok := dx9Row[keyID{k.Material, k.Fragment, k.Geometry, k.Flags}]; ok && j < len(d9.Solutions) {
			row.set("dx9_row", j)
			row.set("dx9_ps", d9.Solutions[j].Ps)
			row.set("dx9_vs", d9.Solutions[j].Vs)
		} else {
			// No Dx9 key with the same flags: list the material's Dx9 rows of the same fragment (the flags differ per API).
			// Terrain (PatchMaskShaders): the Dx9 rows use another fragment (MainBuffer, height from a vertex stream instead of the DX11 VS heightmap fetch),
			// so with no same-fragment row every row of the material is listed (`fragment_differs`).
			alt := []any{}
			for _, same := range []bool{true, false} {
				for _, j := range d9.Lists[k.Material] {
					if int(j) < len(d9.Solutions) && (d9.Keys[j].Fragment == k.Fragment) == same {
						alt = append(alt, om("dx9_row", int(j), "dx9_ps", d9.Solutions[j].Ps, "dx9_vs", d9.Solutions[j].Vs, "flags", hex.EncodeToString(d9.Keys[j].Flags[:])))
					}
				}
				if len(alt) > 0 {
					if !same {
						row.set("fragment_differs", true)
					}
					break
				}
			}
			row.set("dx9_same_material", alt)
		}
		rows[hash] = append(rows[hash], row)
	}
	keys := make([]string, 0, len(rows))
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	doc := om("format", "bc2-shader-map-1", "map", *mapName, "level", m.Level,
		"note", "key = md5(DX11 ps bytecode)[:10]; rows = Dx11 shader db keys using it (keys parallel solutions) and the Dx9 row with the same material / fragment / geometry / flags")
	byHash := om()
	for _, k := range keys {
		byHash.set(k, rows[k])
	}
	doc.set("ps", byHash)
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(*out, pyDump(doc, true), 0o644); err != nil {
		return err
	}
	fmt.Printf("shader-map: %d DX11 pixel shaders, %d rows -> %s\n", len(keys), len(d11.Keys), *out)
	return nil
}

package main

// irradiance (world tool, only when named in --only; needs --fe): the irradiance volumes of the placed buildings, for the Rust port
// (OpenBC2 bc2-data `irradiance.rs`). Output <out>/<map>/world/irradiance.json + irradiance.bin.
//
// Data [C]: every level.json placement (in file order = the level's object order) whose mesh has a `<mesh>_Irradiance.res`; the resource
// is read by parseIrradiance. Readers in the game: re:S2636.
//   volumes[]:    mesh, min / max (the box in the placement's frame, m), dims (cells x, y, z), offset (first cell in irradiance.bin)
//   placements[]: volume (index), label, matrix (16 f32: rows right / up / forward / translation; the pad lanes written 0, 0, 0, 1)
//   irradiance.bin: one u8 per cell, cell (x, y, z) at offset + x + dims.x * (y + dims.y * z).

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// parseIrradiance is the one reader of an `_Irradiance.res`: f32 min[3], f32 max[3], u32 dims[3], then one u8 per cell.
func parseIrradiance(d []byte) (bounds []float64, dims []int, cells []byte, err error) {
	if len(d) < 36 {
		return nil, nil, nil, fmt.Errorf("%d bytes", len(d))
	}
	bounds = f32s(d, 0, 6)
	dims = u32s(d, 24, 3)
	if 36+dims[0]*dims[1]*dims[2] != len(d) {
		return nil, nil, nil, fmt.Errorf("36 + %v != %d", dims, len(d))
	}
	return bounds, dims, d[36:], nil
}

func worldIrradiance(c *worldCtx) error {
	if c.fe == "" {
		return fmt.Errorf("irradiance needs --fe (the export tree with level.json)")
	}
	level, err := c.levelJSON(c.fe)
	if err != nil {
		return err
	}
	volumes, placements := []any{}, []any{}
	index := map[string]int{}
	var bin []byte
	for _, x := range wlList(level["placements"]) {
		p := asMap(x)
		mesh := strings.ToLower(asStr(p["mesh"]))
		if mesh == "" || !c.st.has(mesh+"_Irradiance.res") {
			continue
		}
		at, ok := index[mesh]
		if !ok {
			raw, err := c.st.read(mesh + "_Irradiance.res")
			if err != nil {
				return err
			}
			bounds, dims, cells, err := parseIrradiance(raw)
			if err != nil {
				return fmt.Errorf("%s: %v", mesh, err)
			}
			at = len(volumes)
			index[mesh] = at
			volumes = append(volumes, map[string]any{"mesh": mesh, "min": irrF32(bounds[:3]), "max": irrF32(bounds[3:]), "dims": dims, "offset": len(bin)})
			bin = append(bin, cells...)
		}
		src := []float64{}
		for _, v := range wlList(p["matrix"]) {
			switch n := v.(type) {
			case float64:
				src = append(src, n)
			case int:
				src = append(src, float64(n))
			}
		}
		if len(src) != 16 {
			return fmt.Errorf("%s: matrix of %d numbers", asStr(p["label"]), len(src))
		}
		src[3], src[7], src[11], src[15] = 0, 0, 0, 1 // the dbx pad lanes
		placements = append(placements, map[string]any{"volume": at, "label": asStr(p["label"]), "matrix": irrF32(src)})
	}
	doc := map[string]any{"version": 1, "volumes": volumes, "placements": placements}
	if err := writeJSON(filepath.Join(c.root, "irradiance.json"), doc); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(c.root, "irradiance.bin"), bin, 0o644); err != nil {
		return err
	}
	fmt.Printf("irradiance: %d volumes, %d placements, %d cells\n", len(volumes), len(placements), len(bin))
	return nil
}

func irrF32(v []float64) []float32 {
	out := []float32{}
	for _, x := range v {
		out = append(out, float32(x))
	}
	return out
}

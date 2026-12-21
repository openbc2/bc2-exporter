package main

// The terrain-material pack: data/<map>/world/terrain-material.{bin,json}. The terrain's physics material per 0.5 m cell (the original
// Terrains/<T>/<T>-MaterialMap.res, decoded by decodeMaterialMap like the terrain step, names = the file's own name table = the
// TerrainMaterialMapAsset MaterialNames), so the client can ask "which material is the ground here" the way the game does (wheel / track
// dust: MaterialRelationVehicleData of the vehicle material x this material). Grid frame = the central heightfield tile (the terrain step's
// material_map "world": Arica cell (col,row) covers x = -1024 + col/2, z = -1024 + row/2). Outside it: no material (-1).
// bin: per row (res rows, z ascending): u16 run count, then runs of (u8 material index, u16 length); runs cover the res columns exactly.
// Used by shared/terrain-material.js (client/vehicle-dust.js).

import (
	"encoding/binary"
	"fmt"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "terrain-material", dir: "<map>/world", build: buildTerrainMaterial})
}

func buildTerrainMaterial(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	m := a.sc.m
	if m.Terrain == "" {
		return nil, fmt.Errorf("terrain-material: map %s has no terrain", m.Name)
	}
	prefix := "Terrains/" + m.Terrain + "/"
	var central *tHeight
	for _, r := range a.sc.store.ofType("TerrainHeightfield") {
		if !strings.HasPrefix(strings.ToLower(r.e.Name), strings.ToLower(prefix)) {
			continue
		}
		d, err := r.read()
		if err != nil {
			return nil, err
		}
		t, err := newHeight(r.e.Name, d)
		if err != nil {
			return nil, err
		}
		if central == nil || t.res > central.res {
			central = t
		}
	}
	if central == nil {
		return nil, fmt.Errorf("terrain-material: no heightfield tiles under %s", prefix)
	}
	if central.lo[0] != central.lo[2] || central.hi[0]-central.lo[0] != central.hi[2]-central.lo[2] {
		return nil, fmt.Errorf("terrain-material: central tile is not square: %v .. %v", central.lo, central.hi)
	}
	lo, size := central.lo[0], central.hi[0]-central.lo[0]
	name := prefix + m.Terrain + "-MaterialMap.res"
	rec := a.sc.store.index[strings.ToLower(name)]
	if rec == nil {
		return nil, fmt.Errorf("terrain-material: %s missing", name)
	}
	raw, err := rec.read()
	if err != nil {
		return nil, err
	}
	res, _, blocks, names, _, err := decodeMaterialMap(raw)
	if err != nil {
		return nil, err
	}
	grid, err := newMaterialGrid(blocks, res, lo, size)
	if err != nil {
		return nil, err
	}
	full := grid.full()
	var bin []byte
	hist := make([]int, 16)
	runs := 0
	for row := 0; row < res; row++ {
		line := full[row*res : (row+1)*res]
		var rowRuns [][2]int
		for c := 0; c < res; {
			v, n := line[c], 1
			for c+n < res && line[c+n] == v && n < 65535 {
				n++
			}
			rowRuns = append(rowRuns, [2]int{int(v), n})
			hist[v&15] += n
			c += n
		}
		bin = binary.LittleEndian.AppendUint16(bin, uint16(len(rowRuns)))
		for _, r := range rowRuns {
			bin = append(bin, byte(r[0]))
			bin = binary.LittleEndian.AppendUint16(bin, uint16(r[1]))
		}
		runs += len(rowRuns)
	}
	cells := om()
	for i, n := range names {
		cells.set(n, hist[i])
	}
	nameList := make([]any, len(names))
	for i, n := range names {
		nameList[i] = n
	}
	meta := om("version", 1, "source", name, "res", res, "lo", lo, "size", size, "cell_m", size/float64(res), "names", nameList, "cells", cells, "runs", runs,
		"bin", "terrain-material.bin", "format", "per row (z ascending, row = floor((z - lo) / cell_m)): u16 run count, runs of (u8 material index into names, u16 length) covering the res columns (x ascending, col = floor((x - lo) / cell_m)); outside [lo, lo + size): no material",
		"bin_bytes", len(bin), "bin_sha256", sha256Hex(bin))
	body := []byte(jsStringify(meta, 1) + "\n")
	dir := packDir(audioPack{name: "terrain-material"}, a.mapID)
	return []audioFile{{dir + "/terrain-material.bin", bin}, {dir + "/terrain-material.json", body}}, nil
}

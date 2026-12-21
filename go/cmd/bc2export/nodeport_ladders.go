package main

// ladders.json of one map: port of the earlier browser prototype (buildLadders + main) and shared/ladders.js validLadders.
// Input: <in>/<map>/collision-pack.bin through dpOpenPack (destrpack_pack.go, the exporter's one reader of the pack; writer: collpack.go,
// layout: shared/collision/pack.js header comment). Instance record = 20 words (matrix f32[0..11], asset u32[12], partBase u32[13],
// flags u32[14]); mesh record = 16 words (aabb f32[8..13]); entity kind = flags bits 4-6, Ladder = 2 (collpack.go cpEntityKinds).

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
)

const (
	ldStackXZ    = 0.3
	ldStackY     = 0.2
	ldHalfWidth  = 0.25
	ldKindLadder = 2
)

type ldLadder struct {
	inst                           int
	part                           []int
	x, z, bottom, top, nx, nz, yaw float64
	run                            int
	runBottom, runTop              float64
	asset                          string
}

// ldBuild is buildLadders(bytes, mapId): the ladder list (instance order) with its runs.
func ldBuild(pack *dpPack) (list []*ldLadder, runs int, assets map[string]int) {
	inst, instF := pack.u32("inst.records"), pack.f32("inst.records")
	meshF := pack.f32("mesh.records")
	n := len(inst) / dpInstWords
	for i := 0; i < n; i++ {
		o := i * dpInstWords
		flags := inst[o+14]
		if (flags>>4)&7 != ldKindLadder {
			continue
		}
		ai := int(inst[o+12])
		if ai >= len(pack.h.Assets) {
			cpFail("ladders: inst %d: asset %d out of range", i, ai)
		}
		a := pack.h.Assets[ai]
		mi, ok := a.Mesh["h"]
		if !ok || !(mi >= 0) {
			cpFail("ladders: ladder inst %d: asset %s has no soldier mesh", i, a.Path)
		}
		mo := int(mi) * dpMeshWords
		if mo+14 > len(meshF) {
			cpFail("ladders: inst %d: mesh %v out of range", i, mi)
		}
		var m [12]float64
		for k := range m {
			m[k] = float64(instF[o+k])
		}
		var aabb [6]float64
		for k := range aabb {
			aabb[k] = float64(meshF[mo+8+k])
		}
		length := jsHypot(m[6], m[8])
		if !(length > 0.5) {
			cpFail("ladders: ladder inst %d: row 2 has no horizontal part", i)
		}
		nx, nz := m[6]/length, m[8]/length
		// footprint centre: the box centre (local x, z mid) through the matrix
		lx, lz := (aabb[0]+aabb[3])/2, (aabb[2]+aabb[5])/2
		l := &ldLadder{
			inst:   i,
			x:      npR4(float64(lx*m[0]) + float64(lz*m[6]) + m[9]),
			z:      npR4(float64(lx*m[2]) + float64(lz*m[8]) + m[11]),
			bottom: npR4(m[10]),
			top:    npR4(m[10] + aabb[4]),
			nx:     npR4(nx),
			nz:     npR4(nz),
			yaw:    npR4(math.Atan2(nx, nz)),
			asset:  a.Path,
		}
		base := int(inst[o+13])
		for k := range a.Parts {
			l.part = append(l.part, base+k)
		}
		list = append(list, l)
	}
	// vertically stacked ladders -> one run (union-find over the list)
	par := make([]int, len(list))
	for i := range par {
		par[i] = i
	}
	var find func(i int) int
	find = func(i int) int {
		if par[i] != i {
			par[i] = find(par[i])
		}
		return par[i]
	}
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			a, b := list[i], list[j]
			if jsHypot(a.x-b.x, a.z-b.z) > ldStackXZ {
				continue
			}
			if math.Abs(a.top-b.bottom) <= ldStackY || math.Abs(b.top-a.bottom) <= ldStackY {
				par[find(j)] = find(i)
			}
		}
	}
	ids := map[int]int{}
	ext := map[int][2]float64{}
	for i, l := range list {
		root := find(i)
		if _, ok := ids[root]; !ok {
			ids[root] = len(ids)
		}
		e, ok := ext[root]
		if !ok {
			e = [2]float64{math.Inf(1), math.Inf(-1)}
		}
		e[0], e[1] = math.Min(e[0], l.bottom), math.Max(e[1], l.top)
		ext[root] = e
	}
	assets = map[string]int{}
	for i, l := range list {
		r := find(i)
		l.run, l.runBottom, l.runTop = ids[r], ext[r][0], ext[r][1]
		assets[l.asset]++
	}
	return list, len(ids), assets
}

// ldValid is validLadders (shared/ladders.js): sorted by inst, parts present, top above bottom, unit normal.
func ldValid(list []*ldLadder) bool {
	prev := -1
	for _, l := range list {
		if l.inst <= prev {
			return false
		}
		prev = l.inst
		if len(l.part) == 0 || !(l.top > l.bottom) || math.Abs(jsHypot(l.nx, l.nz)-1) > 1e-3 {
			return false
		}
	}
	return true
}

func ldDoc(f *npFlags, bytes []byte) string {
	list, _, _ := ldBuild(dpOpenPack(bytes))
	if !ldValid(list) {
		cpFail("ladders: %s: ladder table failed validLadders", f.mapID)
	}
	rows := npArr{}
	for _, l := range list {
		parts := npArr{}
		for _, p := range l.part {
			parts = append(parts, p)
		}
		rows = append(rows, npObj{
			{"inst", l.inst}, {"part", parts}, {"x", l.x}, {"z", l.z}, {"bottom", l.bottom}, {"top", l.top}, {"nx", l.nx}, {"nz", l.nz}, {"yaw", l.yaw},
			{"halfWidth", ldHalfWidth}, {"run", l.run}, {"runBottom", l.runBottom}, {"runTop", l.runTop},
		})
	}
	return npJSON(npObj{{"schema", 1}, {"map", f.mapID}, {"ladders", rows}}, true) + "\n"
}

func runLadders(args []string) error {
	f, err := npParse("ladders", args)
	if err != nil {
		return err
	}
	bytes, err := os.ReadFile(filepath.Join(f.in, f.mapID, "collision-pack.bin"))
	if err != nil {
		return fmt.Errorf("ladders not usable: %v", err)
	}
	var text string
	if err := npSafe(func() { text = ldDoc(f, bytes) }); err != nil {
		return fmt.Errorf("ladders not usable: %v", err)
	}
	if err := npWriteFile(f, "ladders.json", text); err != nil {
		return err
	}
	fmt.Printf("ladders: %s: %d bytes -> %s/ladders.json\n", f.mapID, len(text), filepath.Join(f.out, f.mapID))
	return nil
}

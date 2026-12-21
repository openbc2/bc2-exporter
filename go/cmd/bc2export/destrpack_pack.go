package main

// Destruction pack port: reader of the collision pack (shared/collision/pack.js openPack) and the breakables table
// (shared/breakables.js breakableParts / partBoxes) with the GAME_CONFIG.breakables rule.

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"strings"
)

const (
	dpInstWords   = 20
	dpMeshWords   = 16
	dpFixedHeader = 64
	dpNoPart      = uint32(1 << 28)
)

type dpPackPart struct {
	Name      *string `json:"name"`
	Material  int     `json:"material"`
	InitialOn bool    `json:"initialOn"`
	States    []struct {
		Health float64 `json:"health"`
		Mesh   *string `json:"mesh"`
	} `json:"states"`
}

type dpPackAsset struct {
	Path        string             `json:"path"`
	Blueprints  []string           `json:"blueprints"`
	EntityTypes []string           `json:"entityTypes"`
	Mesh        map[string]float64 `json:"mesh"`
	Parts       []dpPackPart       `json:"parts"`
}

type dpPackHeader struct {
	Policy struct {
		BulletSet string `json:"bulletSet"`
	} `json:"policy"` // shared/collision/pack.js setRoles reads policy.bulletSet
	Assets    []dpPackAsset `json:"assets"`
	Materials []struct {
		Name string `json:"name"`
	} `json:"materials"`
	Counts struct {
		PartSlots int `json:"partSlots"`
	} `json:"counts"`
	Sections []struct {
		Name   string `json:"name"`
		Type   string `json:"type"`
		Count  int    `json:"count"`
		Offset int    `json:"offset"`
	} `json:"sections"`
}

type dpPack struct {
	h         dpPackHeader
	raw       []byte
	dataStart int
	u32c      map[string][]uint32
	f32c      map[string][]float32
	u16c      map[string][]uint16
}

func dpOpenPack(b []byte) *dpPack {
	if len(b) < dpFixedHeader || string(b[:8]) != "BC2COLPK" {
		cpFail("collision pack: bad magic")
	}
	if binary.LittleEndian.Uint32(b[8:]) != 2 {
		cpFail("collision pack: schema")
	}
	hb := int(binary.LittleEndian.Uint32(b[12:]))
	p := &dpPack{raw: b, dataStart: dpFixedHeader + ((hb + 7) &^ 7), u32c: map[string][]uint32{}, f32c: map[string][]float32{}, u16c: map[string][]uint16{}}
	if err := json.Unmarshal(b[dpFixedHeader:dpFixedHeader+hb], &p.h); err != nil {
		cpFail("collision pack: header: %v", err)
	}
	return p
}

func (p *dpPack) section(name string) (off, count int) {
	for _, s := range p.h.Sections {
		if s.Name == name {
			return p.dataStart + s.Offset, s.Count
		}
	}
	cpFail("collision pack: no section %s", name)
	return 0, 0
}

func (p *dpPack) u32(name string) []uint32 {
	if v, ok := p.u32c[name]; ok {
		return v
	}
	off, n := p.section(name)
	v := make([]uint32, n)
	for i := range v {
		v[i] = binary.LittleEndian.Uint32(p.raw[off+4*i:])
	}
	p.u32c[name] = v
	return v
}

func (p *dpPack) f32(name string) []float32 {
	if v, ok := p.f32c[name]; ok {
		return v
	}
	off, n := p.section(name)
	v := make([]float32, n)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(p.raw[off+4*i:]))
	}
	p.f32c[name] = v
	return v
}

func (p *dpPack) u16(name string) []uint16 {
	if v, ok := p.u16c[name]; ok {
		return v
	}
	off, n := p.section(name)
	v := make([]uint16, n)
	for i := range v {
		v[i] = binary.LittleEndian.Uint16(p.raw[off+2*i:])
	}
	p.u16c[name] = v
	return v
}

// dpPartBoxes: local boxes [minX..maxZ] of every part of an asset over all its collision meshes (nil for a part without triangles).
func dpPartBoxes(p *dpPack, ai int) [][]float64 {
	a := p.h.Assets[ai]
	boxes := make([][]float64, len(a.Parts))
	rec, verts, idx, triSub, subs := p.u32("mesh.records"), p.f32("mesh.vertices"), p.u32("mesh.indices"), p.u16("mesh.triSubpart"), p.u32("mesh.subparts")
	for _, mf := range a.Mesh {
		if !(mf >= 0) {
			continue
		}
		o := int(mf) * dpMeshWords
		vFirst, tFirst, tCount, sFirst := int(rec[o]), int(rec[o+2]), int(rec[o+3]), int(rec[o+6])
		for t := 0; t < tCount; t++ {
			w0 := subs[(sFirst+int(triSub[tFirst+t]))*2]
			part := int(w0 & 0xffff)
			if w0&dpNoPart != 0 || part >= len(boxes) {
				continue
			}
			b := boxes[part]
			if b == nil {
				b = []float64{math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1), math.Inf(-1)}
				boxes[part] = b
			}
			for c := 0; c < 3; c++ {
				vi := (vFirst + int(idx[(tFirst+t)*3+c])) * 3
				for k := 0; k < 3; k++ {
					v := float64(verts[vi+k])
					if v < b[k] {
						b[k] = v
					}
					if v > b[k+3] {
						b[k+3] = v
					}
				}
			}
		}
	}
	return boxes
}

// ---- GAME_CONFIG.breakables (shared/game-config.js) ---------------------------------------------------------------

var (
	dpBrMaterials = []string{"Wood_Fragile", "Wood_Furniture"}
	// Bullet x <material> DamageProtectionMultiplier of dpBrMaterials [C Materials_Win32 of every exported level; the game holds the full table in
	// shared/collision/bullet-relation.js]. The collision pack no longer carries the relation rows (2026-11-24).
	dpBrBulletProt  = map[string]float64{"Wood_Fragile": 1, "Wood_Furniture": 1}
	dpBrExclude     = []string{"cover_concretehigh_01", "jerseybarrier"}
	dpBrMelee       = []string{"ChickenWire", "ChickenWire_Opaque"}
	dpBrExMaterials = []string{"Wood_Banger"}
	dpBrExBrick     = []string{"objects/objects/buildingblocks/buildingblocks_garage_door_havok"}
	dpBrAttAssets   = []string{"buildings/house_07_12x12/", "buildings/ind_factory/ind_factory_havok"}
	dpBrAttMats     = []string{"RazorWire", "Wood_Seethrough", "Wood"}
	dpBrWrecks      = []string{"objects/objects/scrapcontainer/", "street_objects/dumpster_01/", "objects/storesign02/storesign02_havok", "objects/objects/boxpallet_large/", "objects/objects/boxpallet_large_tarp/", "objects/cabinetlarge_metal/", "constructionfence_01/constructionfence_01_havok", "constructionfence_01/constructionfence_01_end_havok", "objects/fencerickety_01/", "objects/fencerickety_01_x4/", "objects/fencericketypole_01/"}
	dpBrExplosive   = []string{"street_objects/oildrumexplosive_t01v01_br_dy/", "objects/explosivecrate/", "objects/heattank/", "objects/propanetank/"}
)

func dpIn(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func dpAnyContains(path string, frags []string) bool {
	for _, x := range frags {
		if strings.Contains(path, x) {
			return true
		}
	}
	return false
}

type dpEntry struct {
	instance, part, asset, parts int
	material                     string
	x, y, z                      float64
	box                          []float64
}

type dpTable struct {
	list      []dpEntry
	slotIndex []int32
	inst      []uint32
	p         *dpPack
}

func (t *dpTable) index(instance, part int) int {
	n := len(t.inst) / dpInstWords
	if instance < 0 || instance >= n || part < 0 {
		return -1
	}
	a := t.p.h.Assets[t.inst[instance*dpInstWords+12]]
	if part >= len(a.Parts) {
		return -1
	}
	return int(t.slotIndex[int(t.inst[instance*dpInstWords+13])+part])
}

func dpMaxHealth(p dpPackPart) float64 {
	m := math.Inf(-1)
	for _, s := range p.States {
		if s.Health > m {
			m = s.Health
		}
	}
	return m
}

func dpHasState0(p dpPackPart, meshEmpty bool) bool { // some health 0 state whose mesh === '' (true) / !== '' (false)
	for _, s := range p.States {
		if s.Health == 0 && ((s.Mesh != nil && *s.Mesh == "") == meshEmpty) {
			return true
		}
	}
	return false
}

func dpHasAnyState0(p dpPackPart) bool {
	for _, s := range p.States {
		if s.Health == 0 {
			return true
		}
	}
	return false
}

func dpPartName(p dpPackPart) string {
	if p.Name == nil {
		return ""
	}
	return *p.Name
}

type dpPick struct {
	part   int
	health float64
	box    []float64
}

// dpBreakableParts is breakableParts(pack, GAME_CONFIG.breakables): only the fields the destruction pack reads.
func dpBreakableParts(p *dpPack) *dpTable {
	h := &p.h
	inst := p.u32("inst.records")
	f := p.f32("inst.records")
	n := len(inst) / dpInstWords
	t := &dpTable{inst: inst, p: p, slotIndex: make([]int32, h.Counts.PartSlots)}
	for i := range t.slotIndex {
		t.slotIndex[i] = -1
	}
	excluded := func(path string) bool { return dpAnyContains(path, dpBrExclude) }
	push := func(i int, ai int, b dpPick, material string) {
		o := i * dpInstWords
		var box []float64
		if b.box != nil {

			box = append([]float64{}, b.box...)
		}
		t.slotIndex[int(inst[o+13])+b.part] = int32(len(t.list))
		t.list = append(t.list, dpEntry{instance: i, part: b.part, asset: ai, parts: len(h.Assets[ai].Parts), material: material, x: float64(f[o+9]), y: float64(f[o+10]), z: float64(f[o+11]), box: box})
	}
	// first pass: materials of the rule with a bullet protection
	type perAsset struct {
		out   []dpPick
		mats  []string
		boxes [][]float64
	}
	first := make([]*perAsset, len(h.Assets))
	for ai, a := range h.Assets {
		if excluded(a.Path) {
			continue
		}
		var A perAsset
		for pi, part := range a.Parts {
			alive := dpMaxHealth(part)
			mat := h.Materials[part.Material].Name
			if dpIn(dpBrMaterials, mat) && part.InitialOn && alive > 0 && dpBrBulletProt[mat] > 0 && dpHasState0(part, true) {
				A.out = append(A.out, dpPick{part: pi, health: alive})
				A.mats = append(A.mats, mat)
			}
		}
		if len(A.out) > 0 {
			A.boxes = dpPartBoxes(p, ai)
			first[ai] = &A
		}
	}
	for i := 0; i < n; i++ {
		ai := int(inst[i*dpInstWords+12])
		if A := first[ai]; A != nil {
			for k, b := range A.out {
				b.box = A.boxes[b.part]
				push(i, ai, b, A.mats[k])
			}
		}
	}
	// appended passes
	appendPass := func(pick func(mat, path string, part dpPackPart, alive float64) bool, destroyedOk func(dpPackPart) bool, extraOf func(a dpPackAsset, part dpPackPart) bool) {
		extra := make([]*perAsset, len(h.Assets))
		for ai, a := range h.Assets {
			if excluded(a.Path) {
				continue
			}
			var A perAsset
			for pi, part := range a.Parts {
				alive := dpMaxHealth(part)
				mat := h.Materials[part.Material].Name
				if pick(mat, a.Path, part, alive) && part.InitialOn && alive > 0 && destroyedOk(part) {
					if extraOf != nil && !extraOf(a, part) {
						continue
					}
					A.out = append(A.out, dpPick{part: pi, health: alive})
					A.mats = append(A.mats, mat)
				}
			}
			if len(A.out) > 0 {
				A.boxes = dpPartBoxes(p, ai)
				extra[ai] = &A
			}
		}
		for i := 0; i < n; i++ {
			o := i * dpInstWords
			ai := int(inst[o+12])
			if A := extra[ai]; A != nil {
				for k, b := range A.out {
					if t.slotIndex[int(inst[o+13])+b.part] < 0 {
						b.box = A.boxes[b.part]
						push(i, ai, b, A.mats[k])
					}
				}
			}
		}
	}
	defOK := func(part dpPackPart) bool { return dpHasState0(part, true) }
	appendPass(func(m, _ string, _ dpPackPart, _ float64) bool { return dpIn(dpBrMelee, m) }, defOK, nil)
	appendPass(func(m, path string, _ dpPackPart, _ float64) bool {
		return dpIn(dpBrExMaterials, m) || (m == "Brick" && dpAnyContains(path, dpBrExBrick))
	}, defOK, nil)
	appendPass(func(m, _ string, part dpPackPart, alive float64) bool {
		return m == "Brick" && alive >= 100 && alive <= 500 && !dpHasState0(part, false) && !strings.HasPrefix(strings.ToLower(dpPartName(part)), "ruin")
	}, defOK, nil)
	appendPass(func(m, path string, _ dpPackPart, _ float64) bool {
		return dpIn(dpBrAttMats, m) && dpAnyContains(path, dpBrAttAssets)
	}, defOK, nil)
	wreckOn := func(a dpPackAsset, part dpPackPart, anyState bool) []int {
		var want string
		found := false
		for _, s := range part.States {
			if s.Health == 0 {
				if s.Mesh != nil {
					want = *s.Mesh
				}
				found = true
				break
			}
		}
		_ = found
		want = strings.ToLower(want)
		var on []int
		if want != "" || !anyState {
			for qi, q := range a.Parts {
				if !q.InitialOn && strings.ToLower(dpPartName(q)) == want {
					on = append(on, qi)
				}
			}
		}
		return on
	}
	appendPass(func(_, path string, _ dpPackPart, _ float64) bool { return dpAnyContains(path, dpBrWrecks) },
		func(part dpPackPart) bool { return dpHasState0(part, false) },
		func(a dpPackAsset, part dpPackPart) bool { return len(wreckOn(a, part, false)) > 0 })
	appendPass(func(_, path string, _ dpPackPart, _ float64) bool { return dpAnyContains(path, dpBrExplosive) },
		dpHasAnyState0,
		func(a dpPackAsset, part dpPackPart) bool { return true })
	return t
}

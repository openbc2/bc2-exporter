package main

// Collision pack: objects the level does not place but a capture point spawns (Conquest flag poles).
//
// Data [C]: every GameSharedResources.CapturePointEntityData of the level dbx (dbx/levels/<level>.dbx.json) with a non-null `CapturePoint` names a
// StaticModelEntityData (Arica A / B / C: Objects/Objects/MP_Flagpole/MP_Flagpole, Havok body MP_FlagPole_Mobile_01_Havok; the two bases have null).
// These are not level placements, so level.json does not list them. Transform [P]: the object's own Transform (identity for MP_Flagpole) composed
// with the capture point's Transform; the PartComponentData offset (0, 0.933, 0) is NOT applied (no placement applies part transforms, and with it the
// sandbag ring would float 0.7-0.9 m above the ground at A / B / C; without it the hull base sits 3-26 cm into the terrain). The native spawn code is
// not read [U]. Report: an earlier research report of the browser prototype
//
// Pack layout: these instances come AFTER every level placement (instance source kind cpSourceCapturePoint, guid = the capture point entity guid,
// ascending among themselves), so the instance ids and part slots of the placements stay put.

import (
	"math"
	"sort"
	"strings"
)

const cpSourceCapturePoint = 5 // instance flags bits 0-2; shared/collision/pack.js SOURCE_CAPTURE_POINT

// cpCapturePointObjects: the spawned objects as resolved placements (Source "CapturePoint"), sorted by guid. A map without the level dbx or without
// capture point objects yields none.
func cpCapturePointObjects(src *cpSources, ms cpMapSource, bpCache map[string]*cpBlueprint) []cpResolved {
	data, ok := src.find("dbx/levels/" + ms.level + ".dbx.json")
	if !ok {
		return nil
	}
	idx := cpIndexPartition(data)
	var out []cpResolved
	for _, cp := range idx.ordered {
		if cp.attr("type") != "GameSharedResources.CapturePointEntityData" {
			continue
		}
		ref, st := cp.ref("CapturePoint")
		if st != 2 {
			continue
		}
		name, _ := cp.text("Name")
		m := cpAssetGuidRe.FindStringIndex(ref)
		if m == nil {
			cpFail("capture point %s: CapturePoint ref without guid: %s", name, ref)
		}
		bpPath, objGuid := ref[:m[0]], strings.ToLower(ref[m[0]+1:])
		// the ref names the blueprint's Object (the StaticModelEntityData); read its own Transform
		bdata, ok := src.find("dbx/" + bpPath + ".dbx.json")
		if !ok {
			cpFail("capture point %s: blueprint dbx missing: %s", name, bpPath)
		}
		bidx := cpIndexPartition(bdata)
		objRef, ost := bidx.primary.ref("Object")
		if ost != 2 || strings.ToLower(objRef) != objGuid {
			cpFail("capture point %s: %s is not the Object of blueprint %s", name, objGuid, bpPath)
		}
		obj := bidx.byGuid[objGuid]
		if obj == nil {
			cpFail("capture point %s: Object %s not in its partition", name, objGuid)
		}
		world := cpTransform16(cp, "capture point "+name)
		local := cpTransform16(obj, bpPath)
		matrix := cpCompose(local, world)
		bp := bpCache[bpPath]
		if bp == nil {
			bp = cpResolveBlueprint(src, bpPath)
			bpCache[bpPath] = bp
		}
		switch bp.cls {
		case "ok":
		case "nophys":
			continue
		default:
			cpFail("capture point %s object %s in class FAIL: %s", name, bpPath, bp.reason)
		}
		p := &cpPlacement{Guid: cp.attr("guid"), Source: "CapturePoint", Matrix: matrix[:], Blueprint: bpPath, Label: "CapturePoint " + name}
		out = append(out, cpResolved{p, cpParseGuid(p.Guid), bp})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].g.hex < out[j].g.hex })
	return out
}

// cpTransform16: a dbx LinearTransform (16 float32, rows right / up / forward / translation, 4th column unused) as a row-major 4x4 with the 4th column 0 0 0 1.
func cpTransform16(n *cpNode, what string) [16]float64 {
	f := n.field("Transform")
	if f == nil || len(f.Float32) != 16 {
		cpFail("%s: Transform is not 16 floats", what)
	}
	var m [16]float64
	for r := 0; r < 4; r++ {
		for c := 0; c < 3; c++ {
			v := float64(f.Float32[r*4+c])
			if math.IsNaN(v) || math.IsInf(v, 0) {
				cpFail("%s: Transform is not finite", what)
			}
			m[r*4+c] = v
		}
	}
	m[15] = 1
	return m
}

// cpCompose: row-vector convention (p' = p * A * B): the local transform a applied first, then b. Rounded through float32 like the dbx source.
func cpCompose(a, b [16]float64) [16]float64 {
	var m [16]float64
	for r := 0; r < 4; r++ {
		for c := 0; c < 4; c++ {
			s := 0.0
			for k := 0; k < 4; k++ {
				s += a[r*4+k] * b[k*4+c]
			}
			m[r*4+c] = float64(float32(s))
		}
	}
	return m
}

package main

// The Tracer Dart pack: data/common/dart/ + data/common/PROVENANCE-dart.md. The projectile mesh of the sidearm tracerdartgun, served at /map/dart/ by the
// generic pack route. The chain is walked from the dbx: TracerDartGun_Firing -> PrimaryFire -> Shot.ProjectileData (TracerDartEntityData) -> Mesh.
// Mesh: the GLB of Render.RigidMeshAsset TracerDartGun_Projectile_Mesh, made in memory by the mesh step (meshGLB of audiorocket.go) -> float32 positions /
// normals / uv0 + uint16 indices (same layout as the rocket pack). The mesh has no shader set in its dbx (one surface shader BrushedMetal with no texture
// and no parameter in materials.json), so there is no colour texture: the client colours it [P].

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "dart", dir: "common/dart", build: buildDart, extra: []string{"common/PROVENANCE-dart.md"}})
}

func buildDart(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	var chain [][3]string
	link := func(from, field, to string) { chain = append(chain, [3]string{from, field, to}) }

	fby, _ := a.rkLoad("Objects/Weapons/Handheld/TracerDartGun/TracerDartGun_Firing.dbx")
	firingData := fby.first("GameSharedResources.WeaponFiringData")
	fn := fby.must(rkRef(sdFields(firingData)["PrimaryFire"]))
	link("TracerDartGun_Firing (WeaponFiringData)", "PrimaryFire", fn.Attrs["type"]+" "+fn.Attrs["guid"])
	shot := sdFields(sdFields(fn)["Shot"])
	proj := fby.must(rkRef(shot["ProjectileData"]))
	if proj.Attrs["type"] != "GameSharedResources.TracerDartEntityData" {
		rkFail("projectile is not a TracerDartEntityData")
	}
	P := sdFields(proj)
	meshRef := rkRef(P["Mesh"])
	link("FiringFunctionData", "Shot.ProjectileData", proj.Attrs["type"]+" "+proj.Attrs["guid"])
	link("TracerDartEntityData", "Mesh", meshRef)
	link("TracerDartEntityData", "TrailEffect", rkRef(P["TrailEffect"])+" (not baked here)")
	link("TracerDartEntityData", "TransmissionEffect", rkRef(P["TransmissionEffect"])+" (the sticky light, not baked here)")
	const meshStem = "Objects/Weapons/Projectiles/TracerDartGun/TracerDartGun_Projectile_Mesh"
	if rkStrip(meshRef) != strings.ToLower(meshStem) {
		rkFail("dbx chain: unexpected mesh %s", meshRef)
	}
	mby, _ := a.rkLoad(meshStem + ".dbx")
	meshAsset := mby.by[strings.ToLower(rkGuid(meshRef))]
	if meshAsset == nil || meshAsset.Attrs["type"] != "Render.RigidMeshAsset" || rkText(sdFields(meshAsset)["Name"]) != meshStem {
		rkFail("dbx: %s.dbx is not the referenced mesh", meshStem)
	}
	glbData := a.meshGLB(meshStem)
	mesh := glbMesh(glbData)
	if mesh.gamePath != meshStem {
		rkFail("glb: wrong asset")
	}
	nv, ni := len(mesh.pos)/3, len(mesh.idx)
	for _, v := range mesh.idx {
		if int(v) >= nv {
			rkFail("glb: index out of range")
		}
	}
	if ni%3 != 0 || len(mesh.nrm) != nv*3 || len(mesh.uv) != nv*2 {
		rkFail("glb: inconsistent counts")
	}
	inf := math.Inf(1)
	b := [6]float64{inf, inf, inf, -inf, -inf, -inf}
	for i := 0; i < len(mesh.pos); i += 3 {
		for c := 0; c < 3; c++ {
			v := float64(mesh.pos[i+c])
			b[c], b[3+c] = math.Min(b[c], v), math.Max(b[3+c], v)
		}
	}
	var bin []byte
	for _, f := range [][]float32{mesh.pos, mesh.nrm, mesh.uv} {
		for _, v := range f {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
		}
	}
	for _, v := range mesh.idx {
		bin = binary.LittleEndian.AppendUint16(bin, v)
	}
	bnd := make([]any, 6)
	for i := range bnd {
		bnd[i] = r6(b[i])
	}
	model := om("vertices", nv, "indices", ni, "triangles", ni/3, "positionOffset", 0, "normalOffset", nv*12, "uvOffset", nv*24, "indexOffset", nv*32, "bounds", bnd)
	js := om("version", 1, "name", "TracerDartGun_Projectile_Mesh", "assetGuid", meshAsset.Attrs["guid"], "source", "meshes/"+meshStem+".glb",
		"coordinates", "metres, Y up, game frame as exported (no recentring, no axis swap); LOD0 only, the ZOnly primitive is dropped. Which end is the tip is read off bounds (the client does not assume it).",
		"layout", "bin = float32 positions (3/vertex), float32 normals (3/vertex, unit), float32 uv0 (2/vertex), uint16 indices, little endian",
		"model", model, "subset", mesh.subset,
		"files", []any{om("name", "dart.bin", "bytes", len(bin), "sha256", sha256Hex(bin))})
	jsB := []byte(jsStringify(js, 1) + "\n")

	var rows []string
	for _, c := range chain {
		rows = append(rows, fmt.Sprintf("| %s | %s | %s |", c[0], c[1], c[2]))
	}
	prov := bt(fmt.Sprintf(`# dart pack provenance

Derived. Regenerate: §bc2export audio --only dart§ (bc2-exporter). Reason: presentation of the Tracer Dart (sidearm tracerdartgun) in the world. Served at /map/dart/.

## Reference chain (field -> target)

| from | field | target |
|---|---|---|
%s

## Inputs

| input (read-only) | bytes | sha256 | output |
|---|---|---|---|
| §meshes/%s.glb§ | %d | §%s§ | dart.json / dart.bin (made in memory) |

Projection (not a byte copy): dart.json / dart.bin (glb geometry, %d vertices, %d triangles).

## Not available / not extracted
- no colour texture: the mesh has no shader set in its dbx; the materials.json entry (surface shader BrushedMetal) lists no texture and no parameter. The client colours it (inferred).
- TrailEffect (FX_Tracer_DartGun) and TransmissionEffect (FX_TracerDartGun_StickyLight) are not baked here.
`, strings.Join(rows, "\n"), meshStem, len(glbData), sha256Hex(glbData), nv, ni/3))
	return []audioFile{{"common/dart/dart.bin", bin}, {"common/dart/dart.json", jsB}, {"common/PROVENANCE-dart.md", []byte(prov)}}, nil
}

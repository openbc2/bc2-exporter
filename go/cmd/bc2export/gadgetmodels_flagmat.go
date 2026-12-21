package main

// flag-material: the extra data of the flag pole's sandbag material (MP_FlagPole_Mobile_01 .../sandbags, ps_0580 / ps_1935, vs_0956), see gadgetmodels_flags.go.
// Writes <out>/common/flags/{flag-material.json, flag-material.bin, flag-ocrgb.dds, flag-dt-sandbags.dds, flag-dt-cloth.dds}.
// vs_0956 passes v3.zwxy -> v5 and v4.xy -> v6: v5.xy (OcRGB) = GLB TEXCOORD_1 (already in flags.bin), v5.zw (Dt_Sandbags) = TEXCOORD_0, v6.xy (Dt_Cloth_01, x10 in the pixel shader) = TEXCOORD_2 (== TEXCOORD_0 on the sandbag subset, checked here).
// The bin holds the TEXCOORD_0 set for the merged pole vertex order of flag-pack (metal, then sandbags).

import "fmt"

func init() { registerPort("flag-material", gmRunFlagMaterial) }

func gmRunFlagMaterial(args []string) error {
	a, err := gmParse("flag-material", args)
	if err != nil {
		return err
	}
	const poleSrc = "meshes/Objects/Objects/MP_FlagPole_Mobile_01/MP_FlagPole_Mobile_01_Mesh.glb"
	poleSubsets := []string{"lod0|MP_FlagPole_Mobile_01_MP_FlagPole_Mobile_01_Metal", "lod0|MP_FlagPole_Mobile_01_MP_FlagPole_Mobile_01_Sandbags"}
	textures := [][2]string{
		{"flag-ocrgb.dds", "textures/Objects/Objects/MP_FlagPole_Mobile_01/Textures/MP_FlagPole_Mobile_01_OcRGB.dds"},
		{"flag-dt-sandbags.dds", "textures/Objects/Objects/BarrierSandbag_1/Textures/Dt_Sandbags.dds"},
		{"flag-dt-cloth.dds", "textures/Textures/_GENERAL/Dt_Cloth_01.dds"},
	}
	var srcs []gmSrc
	b, err := gmReadSrc(a.fe, poleSrc, &srcs)
	if err != nil {
		return err
	}
	g, err := gmReadGlb(b)
	if err != nil {
		return err
	}
	var parts []*gmGeom
	for i, s := range poleSubsets {
		p, err := gmGrab(g, s, "TEXCOORD_0")
		if err != nil {
			return err
		}
		if i == 1 { // the sandbag subset: TEXCOORD_2 (the cloth detail UV, v4.xy) must equal TEXCOORD_0
			q, err := gmGrab(g, s, "TEXCOORD_2")
			if err != nil {
				return err
			}
			if string(gmF32Bytes(p.uv)) != string(gmF32Bytes(q.uv)) {
				return fmt.Errorf("sandbag TEXCOORD_2 differs from TEXCOORD_0")
			}
		}
		parts = append(parts, p)
	}
	pole, err := gmMerge(parts)
	if err != nil {
		return err
	}
	var blob gmBlob
	js := gmO("version", 1, "vertices", len(pole.positions)/3)
	js.set("uvDetailOffset", blob.put(gmF32Bytes(pole.uv)))
	js.set("uvDetail", "TEXCOORD_0 of the pole, merged order of flag-pack (metal, sandbags): Dt_Sandbags (v5.zw) and, x10, Dt_Cloth_01 (v6.xy); the OcRGB unwrap (v5.xy) is flags.json pole uv (TEXCOORD_1)")
	out := []gmOut{}
	var files []any
	for _, t := range textures {
		d, err := gmReadSrc(a.fe, t[1], &srcs)
		if err != nil {
			return err
		}
		files = append(files, gmO("name", t[0], "bytes", len(d), "sha256", gmSha(d), "source", t[1]))
		out = append(out, gmOut{"flags/" + t[0], d})
	}
	js.set("textures", gmO("ocrgb", "flag-ocrgb.dds", "sandbags", "flag-dt-sandbags.dds", "cloth", "flag-dt-cloth.dds"))
	js.set("source", gmSrcJSON(srcs))
	js.set("files", files)
	out = append(out, gmOut{"flags/flag-material.json", gmJSON(js)}, gmOut{"flags/flag-material.bin", blob.b})
	return gmWriteAll(a, "flag-material", out)
}

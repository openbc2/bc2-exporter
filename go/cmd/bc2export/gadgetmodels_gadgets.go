package main

// grenade-model, gadget-pack, c4-model, motionsensor-model (see gadgetmodels.go).

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// ---- grenade-model

func gmRunGrenade(args []string) error {
	a, err := gmParse("grenade-model", args)
	if err != nil {
		return err
	}
	files, err := gmGrenade(a)
	if err != nil {
		return err
	}
	return gmWriteAll(a, "grenade-model", files)
}

func gmGrenade(a gmArgs) ([]gmOut, error) {
	const texSrc = "textures/Textures/Weapons/Handheld/HandGrenade/HandGrenade_C.dds"
	defs := []struct {
		key, glb string
		texture  any
	}{
		{"hand", "meshes/Objects/Weapons/Projectiles/HandGrenade/HandGrenade_Mesh.glb", "HandGrenade_C.dds"},
		{"launcher", "meshes/Objects/Weapons/Projectiles/M203Grenade/M203Grenade_mb.glb", nil},
	}
	meta := gmO()
	var blob gmBlob
	for _, d := range defs {
		raw, err := gmRead(a.fe, d.glb)
		if err != nil {
			return nil, err
		}
		g, err := gmReadGlb(raw)
		if err != nil {
			return nil, err
		}
		var prim *gmPrim
	find:
		for mi := range g.doc.Meshes {
			for pi := range g.doc.Meshes[mi].Primitives {
				p := &g.doc.Meshes[mi].Primitives[pi]
				if _, ok := p.Attributes["TEXCOORD_0"]; !gmExtraBool(p.Extras, "zonly") && ok {
					prim = p
					break find
				}
			}
		}
		if prim == nil {
			return nil, fmt.Errorf("%s: no textured lod0 primitive", d.key)
		}
		pos, err := g.floats(prim.Attributes["POSITION"])
		if err != nil {
			return nil, err
		}
		nor, err := g.floats(prim.Attributes["NORMAL"])
		if err != nil {
			return nil, err
		}
		uv0, err := g.floats(prim.Attributes["TEXCOORD_0"])
		if err != nil {
			return nil, err
		}
		ia, err := g.acc(*prim.Indices)
		if err != nil {
			return nil, err
		}
		if ia.ct != 5123 {
			return nil, fmt.Errorf("%s: uint16 indices expected", d.key)
		}
		uv := make([]float32, len(uv0)) // flipV: v' = 1 - v in float32
		for i := 0; i < len(uv0); i += 2 {
			uv[i] = uv0[i]
			uv[i+1] = float32(1 - float64(uv0[i+1]))
		}
		idx := make([]uint16, len(ia.u))
		for i, v := range ia.u {
			idx[i] = uint16(v)
		}
		b6 := gmBounds6(pos)
		var shader any
		if s, ok := prim.Extras["shader"].(string); ok {
			shader = s
		}
		m := gmO("vertices", len(pos)/3, "indices", len(idx), "shader", shader, "texture", d.texture,
			"bounds", gmO("min", gmFloats(b6[:3]), "max", gmFloats(b6[3:])), "source", d.glb)
		m.set("positionOffset", blob.put(gmF32Bytes(pos)))
		m.set("normalOffset", blob.put(gmF32Bytes(nor)))
		m.set("uvOffset", blob.put(gmF32Bytes(uv)))
		m.set("indexOffset", blob.put(gmU16Bytes(idx)))
		meta.set(d.key, m)
	}
	modelJSON := gmJSON(gmO("version", 1, "coordinates", "game frame, metres, Y up", "uv", "v flipped (1 - glb v), top-left origin for DDS", "models", meta))
	tex, err := gmRead(a.fe, texSrc)
	if err != nil {
		return nil, err
	}
	type named struct {
		name string
		b    []byte
	}
	list := []named{{"model.bin", blob.b}, {"model.json", modelJSON}, {"HandGrenade_C.dds", tex}}
	var out []gmOut
	for _, f := range list {
		out = append(out, gmOut{"grenade-model/" + f.name, f.b})
	}
	return out, nil
}

// ---- gadget bake (bakeGadget)

// gmBakeGadget is bakeGadget on decoded arrays: -> json object (version .. texture) and the bin.
func gmBakeGadget(pos, nor, uv []float32, index []uint16, texture string) (*gmObj, *gmObj, []byte, error) {
	vertices, indices := len(pos)/3, len(index)
	if vertices < 3 || vertices > 65535 || indices < 3 || indices%3 != 0 {
		return nil, nil, nil, fmt.Errorf("gadget: no usable model")
	}
	bounds := gmBounds6(pos)
	uvb := []float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for i := 0; i < len(uv); i += 2 {
		u, v := float64(uv[i]), float64(uv[i+1])
		uvb[0], uvb[1] = math.Min(uvb[0], u), math.Min(uvb[1], v)
		uvb[2], uvb[3] = math.Max(uvb[2], u), math.Max(uvb[3], v)
	}
	var blob gmBlob
	model := gmO("vertices", vertices, "indices", indices)
	model.set("positionOffset", blob.put(gmF32Bytes(pos)))
	model.set("normalOffset", blob.put(gmF32Bytes(nor)))
	model.set("uvOffset", blob.put(gmF32Bytes(uv)))
	model.set("indexOffset", blob.put(gmU16Bytes(index)))
	model.set("bounds", gmR5s(bounds))
	model.set("uvBounds", gmR5s(uvb))
	model.set("restLift", gmR5(-bounds[1])+0)
	js := gmO("version", 1,
		"coordinates", "metres, Y up, centred on the origin; restLift = -bounds.y0: add it to the box position so the lowest vertex rests on it",
		"uv", "uv0 exactly as exported (glTF top-left, v down); NOT flipped; DDS row 0 = v 0",
		"model", model, "texture", texture)
	return js, model, blob.b, nil
}

type gmGadgetMeta struct {
	Models map[string]struct {
		Vertices       int     `json:"vertices"`
		Indices        int     `json:"indices"`
		Texture        *string `json:"texture"`
		PositionsOff   *int    `json:"positions_offset"`
		NormalsOff     *int    `json:"normals_offset"`
		UvsOff         *int    `json:"uvs_offset"`
		IndicesOff     *int    `json:"indices_offset"`
	} `json:"models"`
}

// gmBakeFromBin is bakeGadget(meta, bin, name).
func gmBakeFromBin(meta *gmGadgetMeta, bin []byte, name string) (*gmObj, *gmObj, []byte, error) {
	m, ok := meta.Models[name]
	if !ok || m.Vertices < 3 || m.Vertices > 65535 || m.Indices < 3 || m.Indices%3 != 0 {
		return nil, nil, nil, fmt.Errorf("gadgets.json: no usable %s model", name)
	}
	chk := func(off *int, bytes int, key string) (int, error) {
		if off == nil || *off < 0 || *off%4 != 0 || *off+bytes > len(bin) {
			return 0, fmt.Errorf("gadgets.bin: %s out of range", key)
		}
		return *off, nil
	}
	po, err := chk(m.PositionsOff, m.Vertices*12, "positions_offset")
	if err != nil {
		return nil, nil, nil, err
	}
	no, err := chk(m.NormalsOff, m.Vertices*12, "normals_offset")
	if err != nil {
		return nil, nil, nil, err
	}
	uo, err := chk(m.UvsOff, m.Vertices*8, "uvs_offset")
	if err != nil {
		return nil, nil, nil, err
	}
	io, err := chk(m.IndicesOff, m.Indices*4, "indices_offset")
	if err != nil {
		return nil, nil, nil, err
	}
	f32 := func(off, n int) []float32 {
		o := make([]float32, n)
		for i := range o {
			o[i] = math.Float32frombits(binary.LittleEndian.Uint32(bin[off+4*i:]))
		}
		return o
	}
	idx := make([]uint16, m.Indices)
	for i := range idx {
		v := binary.LittleEndian.Uint32(bin[io+4*i:])
		if int(v) >= m.Vertices {
			return nil, nil, nil, fmt.Errorf("gadgets.bin: index out of range")
		}
		idx[i] = uint16(v)
	}
	tex := "AmmoBox_01.dds"
	if m.Texture != nil {
		tex = *m.Texture
	}
	return gmBakeGadget(f32(po, m.Vertices*3), f32(no, m.Vertices*3), f32(uo, m.Vertices*2), idx, tex)
}

func gmLoadGadgets(a gmArgs, srcs *[]gmSrc) (*gmGadgetMeta, []byte, error) {
	mb, err := gmReadSrc(a.world, "gadgets.json", srcs)
	if err != nil {
		return nil, nil, err
	}
	var meta gmGadgetMeta
	if err := json.Unmarshal(mb, &meta); err != nil {
		return nil, nil, err
	}
	bin, err := gmReadSrc(a.world, "gadgets.bin", srcs)
	return &meta, bin, err
}

// ---- gadget-pack

func gmRunGadgetPack(args []string) error {
	a, err := gmParse("gadget-pack", args)
	if err != nil {
		return err
	}
	var srcs []gmSrc
	meta, gbin, err := gmLoadGadgets(a, &srcs)
	if err != nil {
		return err
	}
	dds, err := gmReadSrc(a.world, "gadget_textures/AmmoBox_01.dds", &srcs)
	if err != nil {
		return err
	}
	var out []gmOut
	for _, m := range []struct{ name, file string }{{"ammo", "ammobox"}, {"medkit", "medkit"}} {
		js, _, bin, err := gmBakeFromBin(meta, gbin, m.name)
		if err != nil {
			return err
		}
		if js.v[len(js.v)-1] != "AmmoBox_01.dds" {
			return fmt.Errorf("gadgets: %s uses %v, expected the shared AmmoBox_01.dds", m.name, js.v[len(js.v)-1])
		}
		js.set("source", gmSrcJSON(srcs))
		js.set("files", []any{gmO("name", "AmmoBox_01.dds", "bytes", len(dds), "sha256", gmSha(dds))})
		out = append(out, gmOut{"gadgets/" + m.file + ".json", gmJSON(js)}, gmOut{"gadgets/" + m.file + ".bin", bin})
	}
	out = append(out, gmOut{"gadgets/AmmoBox_01.dds", dds})
	return gmWriteAll(a, "gadget-pack", out)
}

// ---- c4-model

func gmRunC4(args []string) error {
	a, err := gmParse("c4-model", args)
	if err != nil {
		return err
	}
	var srcs []gmSrc
	meta, gbin, err := gmLoadGadgets(a, &srcs)
	if err != nil {
		return err
	}
	dds, err := gmReadSrc(a.world, "gadget_textures/C4_Explosives_D.dds", &srcs)
	if err != nil {
		return err
	}
	js, _, bin, err := gmBakeFromBin(meta, gbin, "c4")
	if err != nil {
		return err
	}
	if js.v[len(js.v)-1] != "C4_Explosives_D.dds" {
		return fmt.Errorf("c4 model names %v", js.v[len(js.v)-1])
	}
	js.set("source", gmSrcJSON(srcs))
	js.set("files", []any{gmO("name", "C4_Explosives_D.dds", "bytes", len(dds), "sha256", gmSha(dds))})
	return gmWriteAll(a, "c4-model", []gmOut{{"gadgets/c4.json", gmJSON(js)}, {"gadgets/c4.bin", bin}, {"gadgets/C4_Explosives_D.dds", dds}})
}

// ---- motionsensor-model

func gmRunMotionSensor(args []string) error {
	a, err := gmParse("motionsensor-model", args)
	if err != nil {
		return err
	}
	sources := []struct{ file string }{
		{"meshes/Objects/Weapons/Projectiles/MotionSensor/MotionSensor_Projectile_Mesh.glb"},
		{"textures/Textures/_Weapons/OcRGB_MotionSensor.dds"},
		{"textures/Textures/_Weapons/Nm_MotionSensor.dds"},
	}
	var srcs []gmSrc
	var data [][]byte
	for _, s := range sources {
		d, err := gmReadSrc(a.fe, s.file, &srcs)
		if err != nil {
			return err
		}
		data = append(data, d)
	}
	g, err := gmReadGlb(data[0])
	if err != nil {
		return err
	}
	var prims []*gmPrim
	for mi := range g.doc.Meshes {
		for pi := range g.doc.Meshes[mi].Primitives {
			p := &g.doc.Meshes[mi].Primitives[pi]
			lod, ok := gmExtraNum(p.Extras, "lod")
			zo, zok := p.Extras["zonly"].(bool)
			if ok && lod == 0 && zok && !zo {
				prims = append(prims, p)
			}
		}
	}
	if len(prims) != 1 {
		return fmt.Errorf("expected one LOD0 non-ZOnly primitive, found %d", len(prims))
	}
	p := prims[0]
	pos, err := g.floats(p.Attributes["POSITION"])
	if err != nil {
		return err
	}
	nor, err := g.floats(p.Attributes["NORMAL"])
	if err != nil {
		return err
	}
	uv0, err := g.floats(p.Attributes["TEXCOORD_0"])
	if err != nil {
		return err
	}
	uv1, err := g.floats(p.Attributes["TEXCOORD_1"])
	if err != nil {
		return err
	}
	ia, err := g.acc(*p.Indices)
	if err != nil {
		return err
	}
	nv := len(pos) / 3
	if len(nor) != nv*3 || len(uv0) != nv*2 || len(uv1) != nv*2 || len(ia.u)%3 != 0 {
		return fmt.Errorf("attribute counts differ")
	}
	idx := make([]uint16, len(ia.u))
	for i, v := range ia.u {
		if int(v) >= nv {
			return fmt.Errorf("gadgets.bin: index out of range")
		}
		idx[i] = uint16(v)
	}
	js, model, bin, err := gmBakeGadget(pos, nor, uv0, idx, "OcRGB_MotionSensor.dds")
	if err != nil {
		return err
	}
	uv1Offset := len(bin)
	bin = append(bin, gmF32Bytes(uv1)...)
	b1 := []float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	for i := 0; i < len(uv1); i += 2 {
		u, v := float64(uv1[i]), float64(uv1[i+1])
		b1[0], b1[1] = math.Min(b1[0], u), math.Min(b1[1], v)
		b1[2], b1[3] = math.Max(b1[2], u), math.Max(b1[3], v)
	}
	model.set("uv1Offset", uv1Offset)
	model.set("uv1Bounds", gmR5s(b1))
	var subset, shader any = p.Extras["subset"], p.Extras["shader"]
	var triangles any = p.Extras["triangles"]
	if f, ok := triangles.(float64); ok {
		triangles = f
	}
	js.set("materials", []any{gmO("subset", subset, "shader", shader, "triangles", triangles, "textures", gmO(
		"sampler_Texture", "Nm_MotionSensor (set A = TEXCOORD_0)",
		"sampler_Texture2", "OcRGB_MotionSensor (set B = TEXCOORD_1)",
		"sampler_Texture15", "Nm_General_004",
		"sampler_Texture4", "EnvMap_Color01",
		"sampler_Texture7", "BrushedMetal",
		"sampler_Texture6", "DirtMaskRGB"))})
	js.set("source", gmSrcJSON(srcs))
	js.set("files", []any{
		gmO("name", "OcRGB_MotionSensor.dds", "bytes", srcs[1].bytes, "sha256", srcs[1].sha),
		gmO("name", "Nm_MotionSensor.dds", "bytes", srcs[2].bytes, "sha256", srcs[2].sha)})
	return gmWriteAll(a, "motionsensor-model", []gmOut{
		{"gadgets/motionsensor.json", gmJSON(js)}, {"gadgets/motionsensor.bin", bin},
		{"gadgets/OcRGB_MotionSensor.dds", data[1]}, {"gadgets/Nm_MotionSensor.dds", data[2]}})
}

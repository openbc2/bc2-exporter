package main

// parachute (build-parachute-pack.js), see gadgetmodels.go. The clip bake is the anim3p one (bakeClip of build-locomotion-pack.js).

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

func gmRunParachute(args []string) error {
	a, err := gmParse("parachute", args)
	if err != nil {
		return err
	}
	const dir = "Objects/Vehicles/Beach/Gen_Parachute"
	const maxBin = 4 * 1024 * 1024
	type clipDef struct {
		name, rel string
		loop      bool
	}
	clipDefs := []clipDef{
		{"deploy", "anim/" + dir + "/Animations/Parachute_Deploy.json", false},
		{"idle", "anim/" + dir + "/Animations/Parachute_Idle.json", true},
		{"land", "anim/" + dir + "/Animations/Parachute_Land.json", false},
	}
	textures := [][2]string{
		{"textures/Parachute_AO.dds", "textures/" + dir + "/Textures/Parachute_AO.dds"},
		{"textures/Dt_Cloth_01.dds", "textures/Textures/_GENERAL/Dt_Cloth_01.dds"},
		{"textures/Dt_Dirt_002.dds", "textures/Textures/_GENERAL/Dt_Dirt_002.dds"},
	}
	sections := []struct {
		name, subset, shader, detail string
	}{
		{"fabric", "lod0|mesh|meshShape_Fabric", dir + "/Shaders/Fabric", "textures/Dt_Cloth_01.dds"},
		{"metal", "lod0|mesh|meshShape_Metal", dir + "/Shaders/Metal", "textures/Dt_Dirt_002.dds"},
	}
	var srcs []gmSrc

	// skeleton
	sb, err := gmReadSrc(a.fe, "anim/"+dir+"/Parachute_Ske.json", &srcs)
	if err != nil {
		return err
	}
	var skeDoc struct {
		Tree struct {
			Skeletons []struct {
				Bones []struct {
					Name      string `json:"Name"`
					Parent    int    `json:"ParentIndex"`
					Transform struct {
						Position    []float64 `json:"position"`
						Orientation []float64 `json:"orientation"`
						ScaleShear  []float64 `json:"scale_shear"`
					} `json:"Transform"`
					Inverse []float64 `json:"InverseWorldTransform"`
				} `json:"Bones"`
			} `json:"Skeletons"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(sb, &skeDoc); err != nil {
		return err
	}
	if len(skeDoc.Tree.Skeletons) != 1 {
		return fmt.Errorf("expected 1 skeleton, got %d", len(skeDoc.Tree.Skeletons))
	}
	bones := skeDoc.Tree.Skeletons[0].Bones
	nb := len(bones)
	a3b := make([]a3Bone, nb)
	for i, b := range bones {
		s := b.Transform.ScaleShear
		for _, k := range []int{0, 4, 8} {
			if math.Abs(s[k]-1) > 1e-6 {
				return fmt.Errorf("bone %s has scale/shear", b.Name)
			}
		}
		for _, k := range []int{1, 2, 3, 5, 6, 7} {
			if math.Abs(s[k]) > 1e-6 {
				return fmt.Errorf("bone %s has scale/shear", b.Name)
			}
		}
		a3b[i] = a3Bone{Name: b.Name, Position: b.Transform.Position, Orientation: b.Transform.Orientation}
	}

	// mesh
	mb, err := gmReadSrc(a.fe, "meshes/"+dir+"/Gen_Parachute_Mesh.glb", &srcs)
	if err != nil {
		return err
	}
	g, err := gmReadGlb(mb)
	if err != nil {
		return err
	}
	var lod0Bones []any
	for _, n := range g.doc.Nodes {
		if lod, ok := gmExtraNum(n.Extras, "lod"); ok && lod == 0 {
			if bm, ok := n.Extras["bones"].(map[string]any); ok {
				lod0Bones, _ = bm["indices"].([]any)
			}
			break
		}
	}
	type section struct {
		pos, nor, uv0, uv1 []float32
		joints, weights    []byte
		index              *gmAcc
	}
	secs := make([]section, len(sections))
	for si, def := range sections {
		var p *gmPrim
		for mi := range g.doc.Meshes {
			for pi := range g.doc.Meshes[mi].Primitives {
				q := &g.doc.Meshes[mi].Primitives[pi]
				if s, _ := q.Extras["subset"].(string); s == def.subset && p == nil {
					p = q
				}
			}
		}
		if p == nil {
			return fmt.Errorf("GLB has no primitive %s", def.subset)
		}
		var palette []int
		for _, v := range p.Extras["bone_palette"].([]any) {
			palette = append(palette, int(v.(float64)))
		}
		for _, v := range palette {
			if v < 0 || v >= nb {
				return fmt.Errorf("%s: bone palette out of range", def.name)
			}
		}
		local, err := g.acc(p.Attributes["_BONE_INDEX_0"])
		if err != nil {
			return err
		}
		weights, err := g.acc(p.Attributes["_BONE_WEIGHT_0"])
		if err != nil {
			return err
		}
		s := &secs[si]
		s.joints = make([]byte, len(local.u))
		for i, l := range local.u {
			if int(l) >= len(palette) {
				return fmt.Errorf("%s: local joint %d outside palette", def.name, l)
			}
			s.joints[i] = byte(palette[l])
		}
		s.weights = make([]byte, len(weights.u))
		for i, w := range weights.u {
			s.weights[i] = byte(w)
		}
		for v := 0; v+3 < len(weights.u); v += 4 {
			if weights.u[v]+weights.u[v+1]+weights.u[v+2]+weights.u[v+3] != 255 {
				return fmt.Errorf("%s: weights of vertex %d do not sum to 255", def.name, v/4)
			}
		}
		if s.pos, err = g.floats(p.Attributes["POSITION"]); err != nil {
			return err
		}
		if s.index, err = g.acc(*p.Indices); err != nil {
			return err
		}
		for _, i := range s.index.u {
			if int(i) >= len(s.pos)/3 {
				return fmt.Errorf("%s: index out of range", def.name)
			}
		}
		if s.nor, err = g.floats(p.Attributes["NORMAL"]); err != nil {
			return err
		}
		if s.uv0, err = g.floats(p.Attributes["TEXCOORD_0"]); err != nil {
			return err
		}
		if s.uv1, err = g.floats(p.Attributes["TEXCOORD_1"]); err != nil {
			return err
		}
	}
	for _, v := range lod0Bones {
		if f, _ := v.(float64); f < 0 || int(f) >= nb {
			return fmt.Errorf("lod0 bone list out of range")
		}
	}

	// clips
	baked := make([]*a3Baked, len(clipDefs))
	for ci, cd := range clipDefs {
		cb, err := gmReadSrc(a.fe, cd.rel, &srcs)
		if err != nil {
			return err
		}
		cl := &a3Clip{}
		if err := json.Unmarshal(cb, cl); err != nil {
			return err
		}
		b, err := a3Bake(cl, a3b, a3BakeOpts{})
		if err != nil {
			return err
		}
		if len(b.tracks.order) != nb {
			return fmt.Errorf("%s: %d tracks, expected %d", cd.name, len(b.tracks.order), nb)
		}
		baked[ci] = b
	}

	// layoutPack
	var blob gmBlob
	secJ := make([]any, len(sections))
	for si, def := range sections {
		s := secs[si]
		var idxBytes []byte
		if s.index.ct == 5123 {
			u := make([]uint16, len(s.index.u))
			for i, v := range s.index.u {
				u[i] = uint16(v)
			}
			idxBytes = gmU16Bytes(u)
		} else {
			idxBytes = gmU32Bytes(s.index.u)
		}
		o := gmO("name", def.name, "shader", def.shader, "textures", gmO("ao", "textures/Parachute_AO.dds", "detail", def.detail),
			"vertices", len(s.pos)/3, "indices", len(s.index.u), "bounds", gmR5s(gmBounds6(s.pos)))
		o.set("positionOffset", blob.put(gmF32Bytes(s.pos)))
		o.set("normalOffset", blob.put(gmF32Bytes(s.nor)))
		o.set("uv0Offset", blob.put(gmF32Bytes(s.uv0)))
		o.set("uv1Offset", blob.put(gmF32Bytes(s.uv1)))
		o.set("jointOffset", blob.put(s.joints))
		o.set("weightOffset", blob.put(s.weights))
		o.set("indexOffset", blob.put(idxBytes))
		o.set("uvSets", gmO("uv0", "TEXCOORD_0 (tiling detail uv)", "uv1", "TEXCOORD_1 (0..1 unwrap of Parachute_AO)"))
		secJ[si] = o
	}
	bind := make([]float32, 0, nb*7)
	inv := make([]float32, 0, nb*16)
	boneJ := make([]any, nb)
	for i, b := range bones {
		for _, v := range b.Transform.Position {
			bind = append(bind, float32(v))
		}
		for _, v := range b.Transform.Orientation {
			bind = append(bind, float32(v))
		}
		for _, v := range b.Inverse {
			inv = append(inv, float32(v))
		}
		boneJ[i] = gmO("name", b.Name, "parent", b.Parent)
	}
	skelJ := gmO("bones", boneJ)
	skelJ.set("bindLocalOffset", blob.put(gmF32Bytes(bind)))
	skelJ.set("inverseBindOffset", blob.put(gmF32Bytes(inv)))
	anims := gmO()
	for ci, cd := range clipDefs {
		b := baked[ci]
		offs := map[int]int{}
		for _, bone := range b.tracks.order { // offsets follow the insertion order of the Map
			v := b.tracks.m[bone]
			f := make([]float32, len(v))
			for i, x := range v {
				f[i] = float32(x)
			}
			offs[bone] = blob.put(gmF32Bytes(f))
		}
		keys := append([]int(nil), b.tracks.order...)
		sort.Ints(keys) // integer keys of a JS object: ascending
		tr := gmO()
		for _, k := range keys {
			tr.set(fmt.Sprint(k), offs[k])
		}
		anims.set(cd.name, gmO("duration", b.duration, "frames", b.frames, "loop", cd.loop, "tracks", tr, "loop_translation", gmFloats(b.loopT)))
	}
	if len(blob.b) > maxBin {
		return fmt.Errorf("parachute.bin too large (%d B)", len(blob.b))
	}
	files := map[string][]byte{}
	var texJ []any
	for _, t := range textures {
		b, err := gmReadSrc(a.fe, t[1], &srcs)
		if err != nil {
			return err
		}
		files[t[0]] = b
		texJ = append(texJ, gmO("name", t[0], "bytes", len(b), "sha256", gmSha(b), "source", t[1]))
	}
	js := gmO("version", 1, "bake_fps", a3BakeFPS, "stride", 7,
		"meta", gmO("parachuteOffset3p", []any{0.0, -0.48, 0.0}, "parachuteOffset1p", []any{0.0, -0.35, 0.0},
			"offsetNote", "(inferred) ParachuteData offsets, the mesh offset from the soldier origin; stored, not applied"),
		"fabricColor", nil, "sections", secJ, "skeleton", skelJ, "animations", anims,
		"source", gmSrcJSON(srcs), "files", texJ)
	jsonBuf := gmJSON(js)
	files["parachute.json"] = jsonBuf
	files["parachute.bin"] = blob.b
	var out []gmOut
	for n, b := range files {
		out = append(out, gmOut{"parachute/" + n, b})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return gmWriteAll(a, "parachute", out)
}

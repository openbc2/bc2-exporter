package main

// The flags pack (port of scripts/build-flag-pack.js): data/common/flags/{flags.json, flags.bin, flag-{neutral,us,rus}.dds, PROVENANCE.md}.
// Capture-flag objects for Conquest: the pole mesh (MP_FlagPole_Mobile_01 LOD0: metal + sandbag ring merged, positions / normals /
// uv1 / uint16 index) and the cloth mesh (Flag_US LOD1, bind pose); the three cloth meshes share geometry (checked). Meshes: the
// GLBs of the mesh step made in memory (meshGLB of audiorocket.go); textures: the DDS byte copies (texDDS). flag-anim.{bin,json}
// of the same folder (build-flag-anim.py) is not part of this pack.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "flags", dir: "common/flags", build: buildFlags})
}

type fgGlb struct {
	doc rkGlb
	bin []byte
}

func fgRead(buf []byte) *fgGlb {
	if len(buf) < 28 || binary.LittleEndian.Uint32(buf) != 0x46546c67 {
		rkFail("not a GLB")
	}
	jl := int(binary.LittleEndian.Uint32(buf[12:]))
	g := &fgGlb{bin: buf[20+jl+8:]}
	if err := json.Unmarshal(buf[20:20+jl], &g.doc); err != nil {
		panic(err)
	}
	return g
}

// accessor returns the values as float64 (float32 / uint16 / uint32 data, tightly packed or strided).
func (g *fgGlb) accessor(i int) (vals []float64, comp int) {
	a := g.doc.Accessors[i]
	v := g.doc.BufferViews[a.BufferView]
	comps := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
	width := 0
	switch a.ComponentType {
	case 5126, 5125:
		width = 4
	case 5123:
		width = 2
	}
	if comps == 0 || width == 0 {
		rkFail("accessor %d: unsupported %s/%d", i, a.Type, a.ComponentType)
	}
	start := v.ByteOffset + a.ByteOffset
	stride := v.ByteStride
	if stride == 0 {
		stride = comps * width
	}
	vals = make([]float64, a.Count*comps)
	for n := 0; n < a.Count; n++ {
		for c := 0; c < comps; c++ {
			at := start + n*stride + c*width
			switch a.ComponentType {
			case 5126:
				vals[n*comps+c] = float64(math.Float32frombits(binary.LittleEndian.Uint32(g.bin[at:])))
			case 5123:
				vals[n*comps+c] = float64(binary.LittleEndian.Uint16(g.bin[at:]))
			default:
				vals[n*comps+c] = float64(binary.LittleEndian.Uint32(g.bin[at:]))
			}
		}
	}
	return vals, comps
}

type fgGeom struct {
	pos, nrm, uv []float32
	idx          []uint16
	ranges       []any
}

func (g *fgGlb) grab(subset, uvAttr string) *fgGeom {
	for _, m := range g.doc.Meshes {
		for _, p := range m.Primitives {
			if s, _ := p.Extras["subset"].(string); s != subset {
				continue
			}
			f32 := func(i int) []float32 {
				v, _ := g.accessor(i)
				out := make([]float32, len(v))
				for k := range v {
					out[k] = float32(v[k])
				}
				return out
			}
			out := &fgGeom{pos: f32(p.Attributes["POSITION"]), nrm: f32(p.Attributes["NORMAL"]), uv: f32(p.Attributes[uvAttr])}
			iv, _ := g.accessor(p.Indices)
			for _, x := range iv {
				if x > 65535 {
					rkFail("index above uint16")
				}
				out.idx = append(out.idx, uint16(x))
			}
			return out
		}
	}
	rkFail("GLB has no primitive %s", subset)
	return nil
}

func fgMerge(parts []*fgGeom) *fgGeom {
	nv, ni := 0, 0
	for _, p := range parts {
		nv += len(p.pos) / 3
		ni += len(p.idx)
	}
	if nv > 65535 {
		rkFail("merged geometry has %d vertices (uint16 index)", nv)
	}
	out := &fgGeom{}
	v := 0
	for _, p := range parts {
		n := len(p.pos) / 3
		if len(p.nrm) != n*3 || len(p.uv) != n*2 {
			rkFail("attribute length mismatch")
		}
		out.pos, out.nrm, out.uv = append(out.pos, p.pos...), append(out.nrm, p.nrm...), append(out.uv, p.uv...)
		for _, x := range p.idx {
			if int(x) >= n {
				rkFail("index out of range")
			}
			out.idx = append(out.idx, uint16(int(x)+v))
		}
		out.ranges = append(out.ranges, om("firstIndex", len(out.idx)-len(p.idx), "indexCount", len(p.idx), "firstVertex", v, "vertexCount", n))
		v += n
	}
	return out
}

func fgBounds(pos []float32) []any {
	b := [6]float64{math.Inf(1), math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for i := 0; i < len(pos); i += 3 {
		for c := 0; c < 3; c++ {
			v := float64(pos[i+c])
			b[c], b[3+c] = math.Min(b[c], v), math.Max(b[3+c], v)
		}
	}
	out := make([]any, 6)
	for i := range b {
		out[i] = math.Floor(b[i]*1e5+0.5) / 1e5
	}
	return out
}

func buildFlags(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	type srcRow struct {
		file, sha string
		bytes     int
	}
	var source []srcRow
	readGlbStem := func(stem string) *fgGlb {
		b := a.meshGLB(stem)
		source = append(source, srcRow{"meshes/" + stem + ".glb", sha256Hex(b), len(b)})
		return fgRead(b)
	}
	const poleStem = "Objects/Objects/MP_FlagPole_Mobile_01/MP_FlagPole_Mobile_01_Mesh"
	const clothStem = "Objects/Gameplay/Flag_US/Flag_US_Mesh"
	poleSubsets := []string{"lod0|MP_FlagPole_Mobile_01_MP_FlagPole_Mobile_01_Metal", "lod0|MP_FlagPole_Mobile_01_MP_FlagPole_Mobile_01_Sandbags"}
	const clothSubset = "lod1|Flag|FlagShape_FlagShader"
	poleGlb := readGlbStem(poleStem)
	pole := fgMerge([]*fgGeom{poleGlb.grab(poleSubsets[0], "TEXCOORD_1"), poleGlb.grab(poleSubsets[1], "TEXCOORD_1")})
	cloth := fgMerge([]*fgGeom{readGlbStem(clothStem).grab(clothSubset, "TEXCOORD_0")})
	for _, stem := range []string{"Objects/Gameplay/Flag_RUS/Flag_RUS_Mesh", "Objects/Gameplay/Flag_Neutral/Flag_Neutral_Mesh"} {
		o := fgMerge([]*fgGeom{readGlbStem(stem).grab(clothSubset, "TEXCOORD_0")})
		if len(o.idx) != len(cloth.idx) || len(o.pos) != len(cloth.pos) {
			rkFail("%s geometry differs from the US cloth", stem)
		}
		for i := range o.pos {
			if o.pos[i] != cloth.pos[i] {
				rkFail("%s geometry differs from the US cloth", stem)
			}
		}
	}
	// layout: every block 4-byte aligned
	var bin bytes.Buffer
	put := func(vals any) int {
		off := bin.Len()
		switch x := vals.(type) {
		case []float32:
			for _, v := range x {
				binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
			}
		case []uint16:
			for _, v := range x {
				binary.Write(&bin, binary.LittleEndian, v)
			}
		}
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		return off
	}
	describe := func(g *fgGeom) *omap {
		o := om("vertices", len(g.pos)/3, "indices", len(g.idx))
		o.set("positionOffset", put(g.pos))
		o.set("normalOffset", put(g.nrm))
		o.set("uvOffset", put(g.uv))
		o.set("indexOffset", put(g.idx))
		o.set("bounds", fgBounds(g.pos))
		return o
	}
	poleJ := describe(pole)
	poleJ.set("sections", pole.ranges)
	poleJ.set("sectionNames", []any{"metal", "sandbags"})
	poleJ.set("uvSet", "TEXCOORD_1 (unwrap of MP_FlagPole_Mobile_01_OcRGB; the texture is NOT shipped: it is packed data, not albedo)")
	clothJ := describe(cloth)
	clothJ.set("textures", om("neutral", "flag-neutral.dds", "us", "flag-us.dds", "rus", "flag-rus.dds"))
	clothJ.set("uvSet", "TEXCOORD_0")
	type tex struct{ name, path string }
	var texData [][]byte
	texs := []tex{{"flag-neutral.dds", "Textures/Street_Objects/Flag_Neutral_C"}, {"flag-us.dds", "Textures/Street_Objects/Flag_US_C"}, {"flag-rus.dds", "Textures/Street_Objects/Flag_RUS_C"}}
	var fileRows []any
	for _, t := range texs {
		d, err := a.texDDS(t.path)
		if err != nil {
			return nil, err
		}
		texData = append(texData, d)
		rel := "textures/" + t.path + ".dds"
		source = append(source, srcRow{rel, sha256Hex(d), len(d)})
		fileRows = append(fileRows, om("name", t.name, "bytes", len(d), "sha256", sha256Hex(d), "source", rel))
	}
	var srcJ []any
	for _, s := range source {
		srcJ = append(srcJ, om("file", s.file, "bytes", s.bytes, "sha256", s.sha))
	}
	js := []byte(jsStringify(om("version", 1, "pole", poleJ, "cloth", clothJ, "source", srcJ, "files", fileRows), 1) + "\n")
	var lines []string
	for _, s := range source {
		lines = append(lines, fmt.Sprintf("  - §%s§ %d B sha256 §%s§", s.file, s.bytes, s.sha))
	}
	bounds := clothJ.mustGet("bounds").([]any)
	prov := bt(fmt.Sprintf(`# flags pack provenance (§bc2export audio --only flags§)

- Sources (read from the game archives; paths below the export tree, sha256 in flags.json §source§):
%s
- flags.bin: pole = MP_FlagPole_Mobile_01 LOD0 metal (945 tris) + sandbags (786 tris) merged, %d vertices / %d triangles, uv = TEXCOORD_1 (0..1 unwrap, §MP_FlagPole_Mobile_01_OcRGB§); detail layers (Dt_*, normal atlases) skipped.
  cloth = Flag_US LOD1 (237 tris, %d vertices), bind pose (no skinning), uv = TEXCOORD_0; Flag_RUS / Flag_Neutral cloth geometry verified identical. The cloth hangs along -z with the hoisted edge on the pole axis.
- Textures: byte copies of the export DDS (256x256 DXT1), see flags.json §files§.
- Frame: export game frame (metres, Y up), object origin = the capture point transform; pole spans y -2.02..+4.256, cloth bounds y %s..%s.
- Placement, hoist law and heights are (inferred / unverified); nothing here is a measured game value. Deterministic: no clock.
`, strings.Join(lines, "\n"), len(pole.pos)/3, len(pole.idx)/3, len(cloth.pos)/3, jsNum(bounds[1].(float64)), jsNum(bounds[4].(float64))))
	dir := audioDir("flags")
	for i, t := range texs {
		files = append(files, audioFile{dir + "/" + t.name, texData[i]})
	}
	files = append(files, audioFile{dir + "/flags.json", js}, audioFile{dir + "/flags.bin", bin.Bytes()}, audioFile{dir + "/PROVENANCE.md", []byte(prov)})
	return files, nil
}

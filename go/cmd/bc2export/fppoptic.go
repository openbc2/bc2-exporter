package main

// fpp part "optic": data/common/fpp-optics/{kobra,acog}/ (port of scripts/build-optic-pack.js). The sight glb is the meshes
// step's glb of the one stem (as for the arms), the textures are the DDS decode of the game's ITexture.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"

	"bc2export/internal/glb"
)

type fppOpticSpec struct {
	id, tag, glbStem  string
	bodyTex, bodyName string
	subsets           []string
	triangles         []int
	roles             [][2]string // shader-name suffix -> role
	note              string
}

const (
	fppGlassTex = "Textures/Weapons/Shared/ScopeGlass_D"
	fppOpticCap = 2 * 1024 * 1024
)

var fppOptics = []fppOpticSpec{
	{id: "kobra", tag: "B2", glbStem: "Objects/Weapons/Unlock/RU_Scope_RedDot_Kobra/RU_Scope_RedDot_Kobra_Mesh",
		bodyTex: "Objects/Weapons/Unlock/RU_Scope_RedDot_Kobra/Textures/T_RU_Scope_RedDot_Kobra_D", bodyName: "T_RU_Scope_RedDot_Kobra_D.dds",
		subsets: []string{"jntWpn_10__Standard", "jntWpn_10__Glass", "jntWpn_10_Reddot1"}, triangles: []int{1426, 16, 16},
		roles: [][2]string{{"_standard", "body"}, {"_glass", "glass"}, {"_reddot", "dot"}}},
	{id: "acog", tag: "B4", glbStem: "Objects/Weapons/Unlock/ACOG_4X/US_ACOG_4X_Mesh",
		bodyTex: "Objects/Weapons/Unlock/ACOG_4X/Textures/ACOG_4X_DOS", bodyName: "ACOG_4X_DOS.dds",
		subsets: []string{"jntWpn_10_ACOG4X_Standard", "jntWpn_10_ACOG_4X_Glass", "jntWpn_10_ACOG_RedDot"}, triangles: []int{1761, 16, 4},
		roles: [][2]string{{"_standard", "body"}, {"_glass", "glass"}, {"_reddot", "chevron"}}},
}

const fppOpticBone, fppOpticBoneIndex = "jntWpn_10", 35

type fppOpticSub struct {
	name, role, shader string
	pos, nrm, uv0      []float32
	joints             []uint16
	weights            []uint8
	idx                []uint32
}

// fppOpticSubsets reads the rigid jntWpn_10 subsets of the sight glb (lod 0, no ZOnly pass).
func fppOpticSubsets(data []byte, sk *fppSkeleton, o *fppOpticSpec) ([]*fppOpticSub, error) {
	jc, bin, err := glb.Chunks(data)
	if err != nil {
		return nil, err
	}
	var meta struct {
		Accessors   []fppAccessor `json:"accessors"`
		BufferViews []struct {
			Buffer     int `json:"buffer"`
			ByteOffset int `json:"byteOffset"`
			ByteStride int `json:"byteStride"`
		} `json:"bufferViews"`
		Meshes []struct {
			Primitives []struct {
				Attributes map[string]int `json:"attributes"`
				Indices    int            `json:"indices"`
				Extras     struct {
					Lod         int    `json:"lod"`
					Zonly       bool   `json:"zonly"`
					BonePalette []int  `json:"bone_palette"`
					Subset      string `json:"subset"`
					Shader      string `json:"shader"`
				} `json:"extras"`
			} `json:"primitives"`
		} `json:"meshes"`
		Nodes []struct {
			Extras *struct {
				Lod   *int `json:"lod"`
				Bones *struct {
					Indices []int    `json:"indices"`
					Hashes  []uint32 `json:"hashes"`
				} `json:"bones"`
			} `json:"extras"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(jc, &meta); err != nil {
		return nil, err
	}
	if sk.bones[fppOpticBoneIndex].name != fppOpticBone {
		return nil, fmt.Errorf("skeleton does not have jntWpn_10 at 35")
	}
	acc := func(index int) ([]float64, error) {
		a := meta.Accessors[index]
		view := meta.BufferViews[a.BufferView]
		if a.Sparse != nil || a.Normalized || view.Buffer != 0 {
			return nil, fmt.Errorf("accessor feature")
		}
		width := map[int]int{5126: 4, 5121: 1, 5123: 2, 5125: 4}[a.ComponentType]
		size := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
		stride := view.ByteStride
		if stride == 0 {
			stride = width * size
		}
		off := view.ByteOffset + a.ByteOffset
		if width == 0 || size == 0 || (a.Count > 0 && off+(a.Count-1)*stride+width*size > len(bin)) {
			return nil, fmt.Errorf("accessor range")
		}
		out := make([]float64, 0, a.Count*size)
		for i := 0; i < a.Count; i++ {
			for k := 0; k < size; k++ {
				p := off + i*stride + k*width
				switch a.ComponentType {
				case 5126:
					out = append(out, float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[p:]))))
				case 5121:
					out = append(out, float64(bin[p]))
				case 5123:
					out = append(out, float64(binary.LittleEndian.Uint16(bin[p:])))
				default:
					out = append(out, float64(binary.LittleEndian.Uint32(bin[p:])))
				}
			}
		}
		return out, nil
	}
	lod := -1
	for i, n := range meta.Nodes {
		if n.Extras != nil && n.Extras.Lod != nil && *n.Extras.Lod == 0 {
			lod = i
			break
		}
	}
	if lod < 0 || meta.Nodes[lod].Extras.Bones == nil {
		return nil, fmt.Errorf("no lod 0 node")
	}
	mp := meta.Nodes[lod].Extras.Bones
	for k, i := range mp.Indices {
		if fppHname(sk.bones[i].name) != mp.Hashes[k] {
			return nil, fmt.Errorf("bone hash table")
		}
	}
	var subs []*fppOpticSub
	for _, mesh := range meta.Meshes {
		for _, p := range mesh.Primitives {
			e := p.Extras
			if e.Lod != 0 || e.Zonly {
				continue
			}
			if len(e.BonePalette) != 1 || e.BonePalette[0] != fppOpticBoneIndex {
				return nil, fmt.Errorf("%s: not rigid on jntWpn_10", e.Subset)
			}
			local, err := acc(p.Attributes["_BONE_INDEX_0"])
			if err != nil {
				return nil, err
			}
			weights, err := acc(p.Attributes["_BONE_WEIGHT_0"])
			if err != nil {
				return nil, err
			}
			for r := 0; r < len(weights); r += 4 {
				if weights[r]+weights[r+1]+weights[r+2]+weights[r+3] != 255 {
					return nil, fmt.Errorf("%s: weights / palette", e.Subset)
				}
			}
			tail := strings.ToLower(e.Shader[strings.LastIndex(e.Shader, "/")+1:])
			role := ""
			for _, r := range o.roles {
				if strings.HasSuffix(tail, r[0]) {
					role = r[1]
					break
				}
			}
			if role == "" {
				return nil, fmt.Errorf("unknown shader %s", e.Shader)
			}
			uvAttr := "TEXCOORD_0"
			if role == "body" {
				uvAttr = "TEXCOORD_1"
			}
			f32 := func(index int) ([]float32, error) {
				v, err := acc(index)
				if err != nil {
					return nil, err
				}
				r := make([]float32, len(v))
				for i, x := range v {
					r[i] = float32(x)
				}
				return r, nil
			}
			s := &fppOpticSub{name: e.Subset, role: role, shader: e.Shader}
			if s.pos, err = f32(p.Attributes["POSITION"]); err != nil {
				return nil, err
			}
			if s.nrm, err = f32(p.Attributes["NORMAL"]); err != nil {
				return nil, err
			}
			if s.uv0, err = f32(p.Attributes[uvAttr]); err != nil {
				return nil, err
			}
			for i, l := range local {
				if l != 0 {
					return nil, fmt.Errorf("%s: weights / palette", e.Subset)
				}
				_ = i
				s.joints = append(s.joints, uint16(fppOpticBoneIndex))
			}
			for _, w := range weights {
				s.weights = append(s.weights, uint8(w))
			}
			ix, err := acc(p.Indices)
			if err != nil {
				return nil, err
			}
			for _, v := range ix {
				s.idx = append(s.idx, uint32(v))
			}
			subs = append(subs, s)
		}
	}
	if len(subs) != len(o.subsets) || len(subs) > 3 {
		return nil, fmt.Errorf("subset set changed")
	}
	for i, s := range subs {
		n := len(s.pos) / 3
		if s.name != o.subsets[i] || s.tris() != o.triangles[i] || len(s.nrm) != 3*n || len(s.uv0) != 2*n || len(s.joints) != 4*n || len(s.weights) != 4*n || len(s.idx)%3 != 0 {
			return nil, fmt.Errorf("subset set changed (%s)", s.name)
		}
		for _, ix := range s.idx {
			if int(ix) >= n {
				return nil, fmt.Errorf("%s: index out of range", s.name)
			}
		}
	}
	return subs, nil
}

func (s *fppOpticSub) tris() int { return len(s.idx) / 3 }

func fppArrMeta(a map[string]any) *omap {
	return om("byteOffset", a["byteOffset"], "byteLength", a["byteLength"], "componentType", a["componentType"], "components", a["components"], "count", a["count"])
}

func fppPartOptic(c *fppCtx, out, repo string) ([]fppOut, error) {
	var res []fppOut
	for i := range fppOptics {
		o := &fppOptics[i]
		c.mu.Lock()
		data, err := fppGlbOf(c.store, o.glbStem)
		c.mu.Unlock()
		if err != nil {
			return nil, err
		}
		subs, err := fppOpticSubsets(data, c.sk, o)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", o.id, err)
		}
		if c.orig != nil {
			// the original draws: the same glb read again with its source vertex records (fppGlbGeometry), subsets in the order of subs
			raw, err := fppGlbGeometry(data, "weapon", c.sk, -1, -1, true)
			if err != nil {
				return nil, fmt.Errorf("%s orig: %w", o.id, err)
			}
			if len(raw) != len(subs) {
				return nil, fmt.Errorf("%s orig: %d subsets, geometry has %d", o.id, len(raw), len(subs))
			}
			for i := range raw {
				if raw[i].name != subs[i].name || len(raw[i].pos) != len(subs[i].pos) {
					return nil, fmt.Errorf("%s orig: subset %d is %s, geometry has %s", o.id, i, raw[i].name, subs[i].name)
				}
			}
			fppSetStem(raw, o.glbStem)
			for _, s := range raw {
				s.sight = true
			}
			dir := filepath.Join(out, "common", "fpp-optics", o.id)
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, err
			}
			drawn, total, err := c.orig.writePackTex(dir, raw, "../../fpp/orig_textures")
			if err != nil {
				return nil, err
			}
			fmt.Printf("optic %s: orig draws %d of %d subsets\n", o.id, drawn, total)
		}
		body, err := c.ddsOf(o.bodyTex)
		if err != nil {
			return nil, err
		}
		glass, err := c.ddsOf(fppGlassTex)
		if err != nil {
			return nil, err
		}
		bin := &fppBin{}
		var meta []any
		for _, s := range subs {
			m := om("name", s.name, "role", s.role, "shader_reference", s.shader)
			m.set("positions", fppArrMeta(bin.f32(s.pos, 3)))
			m.set("normals", fppArrMeta(bin.f32(s.nrm, 3)))
			m.set("uv0", fppArrMeta(bin.f32(s.uv0, 2)))
			m.set("joints", fppArrMeta(bin.arr("H", 2, 4, len(s.joints), func(i int) { bin.b = binary.LittleEndian.AppendUint16(bin.b, s.joints[i]) })))
			m.set("weights", fppArrMeta(bin.arr("B", 1, 4, len(s.weights), func(i int) { bin.b = append(bin.b, s.weights[i]) })))
			m.set("indices", fppArrMeta(bin.arr("I", 4, 1, len(s.idx), func(i int) { bin.b = binary.LittleEndian.AppendUint32(bin.b, s.idx[i]) })))
			meta = append(meta, m)
		}
		geo := om("format", "bc2-fpp-optic-1", "binary", "geometry.bin", "endianness", "little", "optic", o.id, "bone", fppOpticBone, "boneIndex", fppOpticBoneIndex,
			"space", "Original ske01 model coordinates (as the weapon packs); rigid on jntWpn_10, whose per-weapon clip offset places the sight on the weapon. Same skinning as t02b-offline-skin-1.",
			"textures", om("body", o.bodyName, "glass", "ScopeGlass_D.dds"), "subsets", meta)
		files := []fppOut{{"geometry.json", []byte(jsStringify(geo, 2) + "\n")}, {"geometry.bin", bin.b}, {o.bodyName, body}, {"ScopeGlass_D.dds", glass}}
		total := 0
		var rows []string
		for _, f := range files {
			total += len(f.data)
			rows = append(rows, fmt.Sprintf("| %s | %d | `%s` |", f.rel, len(f.data), sha256Of(f.data)))
			res = append(res, fppOut{"common/fpp-optics/" + o.id + "/" + f.rel, f.data})
		}
		if total > fppOpticCap {
			return nil, fmt.Errorf("%s: pack too large %d", o.id, total)
		}
		var srows []string
		for _, s := range subs {
			srows = append(srows, fmt.Sprintf("| %s | %s | `%s` | %d | %d |", s.name, s.role, s.shader, len(s.pos)/3, s.tris()))
		}
		md := fmt.Sprintf("# fpp-optic %s provenance (%s)\n\nDerived. Regenerate: `bc2export fpp --only optic`. Client-only optic choice (?optic=%s), presentation only, never a gameplay input.\nInputs: the game archives (ske01, %s, the DDS decode of %s and %s), read-only.\n\n## Outputs (data/common/fpp-optics/%s/)\n| file | bytes | sha256 |\n|---|---|---|\n%s\n\nTotal %d bytes (cap %d).\n\n## Subsets (lod 0, ZOnly pass excluded; rigid on jntWpn_10 = ske01 bone %d)\n| subset | role | shader reference | vertices | triangles |\n|---|---|---|---|---|\n%s\n",
			o.id, o.tag, o.id, o.glbStem, o.bodyTex, fppGlassTex, o.id, strings.Join(rows, "\n"), total, fppOpticCap, fppOpticBoneIndex, strings.Join(srows, "\n"))
		if c.orig != nil {
			md += "\nOriginal draws (`--orig <shader dump>`): orig.json / orig.bin (format bc2-fpp-orig-2, subsets in geometry.json order; rows chosen by origDraws.sightRow: colour-pass Standard row, the declaration that reads the most of the records), textures in the shared common/fpp/orig_textures (orig.json texture_dir ../../fpp/orig_textures).\n"
		}
		res = append(res, fppOut{"common/PROVENANCE-fpp-optic-" + o.id + ".md", []byte(md)})
	}
	return res, nil
}


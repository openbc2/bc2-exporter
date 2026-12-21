package main

// fpp: the geometry of a pack: the FP arms and (for a weapon without an archive mesh, e.g. the knife) the weapon mesh come from
// the meshes step's glb written for the one stem (exportStem, unchanged), read back in memory; every other weapon mesh is
// decoded from its archive MeshData with internal/meshfmt (port of glb_geometry / one_mesh_geometry of the Python).

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bc2export/internal/glb"
	"bc2export/internal/meshfmt"
)

// fppSub is one subset (positions / normals 3 per vertex, uv arrays 2 per vertex, joints / weights 4 per vertex).
type fppSub struct {
	source, name, shader string
	pos, nrm             []float32
	uvNames              []string
	uvs                  [][]float32
	joints               []uint16
	weights              []uint8
	idx                  []uint32
	// the original draw's inputs (origdraw.go): mesh stem (db key = stem/shader), source vertex records, layout offsets
	stem      string
	raw       []byte
	rawStride int
	uvOffs    []int
	normalOff int
	sight     bool // a sight subset (fppoptic.go): its row is chosen by origDraws.sightRow
	bones     int  // MeshData Subset.FieldU8 (bones per vertex), 0 when not known
}

func fppSetStem(subs []*fppSub, stem string) {
	for _, s := range subs {
		s.stem = stem
	}
}

func (s *fppSub) tris() int { return len(s.idx) / 3 }

const (
	fppArmStem      = "Characters/RUS/RUS_FP_Arms/RUS_FP_ArmStandard_Mesh"
	fppArmTriangles = 4058
	fppArmSubsets   = 3
)

// fppGlbOf runs the meshes step's exportStem for one stem into a temp folder and returns the glb bytes.
func fppGlbOf(s *store, stem string) ([]byte, error) {
	lod := s.info(stem + "_lod0_data.res")
	set := s.info(stem + ".res")
	if lod == nil || set == nil {
		return nil, fmt.Errorf("mesh %s: not in the archives", stem)
	}
	tmp, err := os.MkdirTemp("", "bc2export-fpp-glb-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	c := &meshCtx{out: tmp, w: &writer{root: tmp, dirs: map[string]bool{}}, raw: true}
	job := &meshJob{stem: set.Name[:len(set.Name)-4], lods: map[int]string{0: lod.Name}, kind: set.Type, hasKind: true}
	res := c.exportStem(s, job)
	if res.status != "decoded" {
		return nil, fmt.Errorf("mesh %s: glb export %s", stem, res.status)
	}
	return os.ReadFile(filepath.Join(tmp, "meshes", filepath.FromSlash(treeRel(job.stem))+".glb"))
}

type fppAccessor struct {
	BufferView    int    `json:"bufferView"`
	ByteOffset    int    `json:"byteOffset"`
	ComponentType int    `json:"componentType"`
	Count         int    `json:"count"`
	Type          string `json:"type"`
	Normalized    bool   `json:"normalized"`
	Sparse        any    `json:"sparse"`
}

type fppGlbMeta struct {
	Accessors   []fppAccessor `json:"accessors"`
	BufferViews []struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteStride int `json:"byteStride"`
	} `json:"bufferViews"`
	Meshes []struct {
		Primitives []struct {
			Attributes json.RawMessage `json:"attributes"`
			Indices    int             `json:"indices"`
			Extras     struct {
				Zonly       bool   `json:"zonly"`
				BonePalette []int  `json:"bone_palette"`
				Subset      string `json:"subset"`
				Shader      string `json:"shader"`
				RawVertices *int   `json:"raw_vertices"`
				RawStride   int    `json:"raw_stride"`
				AttrMap     map[string]struct {
					Offset *int `json:"offset"`
				} `json:"attribute_map"`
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

// fppAttrOrder is the attribute names of a primitive in file order (dict order of the Python: it fixes the order of the uv arrays in geometry.bin).
func fppAttrOrder(raw json.RawMessage) ([]string, map[string]int, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, nil, err
	}
	var keys []string
	vals := map[string]int{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		var v int
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		keys = append(keys, t.(string))
		vals[t.(string)] = v
	}
	return keys, vals, nil
}

// fppGlbGeometry is glb_geometry: every non-ZOnly primitive; source "arms" or "weapon".
func fppGlbGeometry(data []byte, source string, sk *fppSkeleton, triangles, subsets int, multiBone bool) ([]*fppSub, error) {
	jsonChunk, bin, err := glb.Chunks(data)
	if err != nil {
		return nil, err
	}
	var meta fppGlbMeta
	if err := json.Unmarshal(jsonChunk, &meta); err != nil {
		return nil, err
	}
	accessor := func(index int) ([]float64, int, error) {
		// an index out of the file's tables (the raw-vertex accessor of an extras entry is read from the file, not checked by anything else) is an error
		if index < 0 || index >= len(meta.Accessors) {
			return nil, 0, fmt.Errorf("accessor %d: not in the file (%d accessors)", index, len(meta.Accessors))
		}
		a := meta.Accessors[index]
		if a.BufferView < 0 || a.BufferView >= len(meta.BufferViews) {
			return nil, 0, fmt.Errorf("accessor %d: buffer view %d not in the file (%d views)", index, a.BufferView, len(meta.BufferViews))
		}
		view := meta.BufferViews[a.BufferView]
		if a.Sparse != nil || a.Normalized || view.Buffer != 0 {
			return nil, 0, fmt.Errorf("accessor %d: sparse / normalized / buffer", index)
		}
		width := map[int]int{5126: 4, 5121: 1, 5123: 2, 5125: 4}[a.ComponentType]
		size := map[string]int{"SCALAR": 1, "VEC2": 2, "VEC3": 3, "VEC4": 4}[a.Type]
		if width == 0 || size == 0 {
			return nil, 0, fmt.Errorf("accessor %d: type", index)
		}
		stride := view.ByteStride
		if stride == 0 {
			stride = width * size
		}
		off := view.ByteOffset + a.ByteOffset
		if a.Count < 0 || off < 0 || stride < 0 || (a.Count > 0 && off+(a.Count-1)*stride+width*size > len(bin)) {
			return nil, 0, fmt.Errorf("accessor %d: past the buffer", index)
		}
		out := make([]float64, 0, a.Count*size)
		for i := 0; i < a.Count; i++ {
			at := off + i*stride
			for k := 0; k < size; k++ {
				p := at + k*width
				switch a.ComponentType {
				case 5126:
					out = append(out, float64(math.Float32frombits(binary.LittleEndian.Uint32(bin[p:]))))
				case 5121:
					out = append(out, float64(bin[p]))
				case 5123:
					out = append(out, float64(binary.LittleEndian.Uint16(bin[p:])))
				case 5125:
					out = append(out, float64(binary.LittleEndian.Uint32(bin[p:])))
				}
			}
		}
		return out, size, nil
	}
	lod := -1
	for i, n := range meta.Nodes {
		if n.Extras != nil && n.Extras.Lod != nil && *n.Extras.Lod == 0 {
			lod = i
			break
		}
	}
	if lod < 0 || meta.Nodes[lod].Extras.Bones == nil {
		return nil, fmt.Errorf("no lod 0 node with bones")
	}
	mp := meta.Nodes[lod].Extras.Bones
	for i, bi := range mp.Indices {
		if bi < 0 || bi >= len(sk.bones) || fppHname(sk.bones[bi].name) != mp.Hashes[i] {
			return nil, fmt.Errorf("lod bone map does not match ske01")
		}
	}
	var out []*fppSub
	for _, mesh := range meta.Meshes {
		for _, p := range mesh.Primitives {
			if p.Extras.Zonly {
				continue
			}
			keys, attrs, err := fppAttrOrder(p.Attributes)
			if err != nil {
				return nil, err
			}
			palette := p.Extras.BonePalette
			for _, i := range palette {
				if i < 0 || i >= len(sk.bones) {
					return nil, fmt.Errorf("palette bone")
				}
			}
			local, _, err := accessor(attrs["_BONE_INDEX_0"])
			if err != nil {
				return nil, err
			}
			weights, _, err := accessor(attrs["_BONE_WEIGHT_0"])
			if err != nil {
				return nil, err
			}
			sub := &fppSub{source: source, name: p.Extras.Subset, shader: p.Extras.Shader}
			if len(local) != len(weights) {
				return nil, fmt.Errorf("joint / weight counts")
			}
			for r := 0; r < len(local); r += 4 {
				sum := 0.0
				for k := 0; k < 4; k++ {
					sum += weights[r+k]
					if int(local[r+k]) >= len(palette) {
						return nil, fmt.Errorf("joint index past the palette")
					}
				}
				if sum != 255 {
					return nil, fmt.Errorf("weights do not sum to 255")
				}
			}
			if source == "weapon" && !multiBone {
				ok := len(palette) == 1 && strings.HasPrefix(p.Extras.Subset, sk.bones[palette[0]].name+"_")
				for r := 0; ok && r < len(local); r += 4 {
					ok = local[r] == 0 && weights[r] == 255
				}
				if !ok {
					return nil, fmt.Errorf("rigid single-bone weapon subset %s", p.Extras.Subset)
				}
			}
			f32s := func(name string) ([]float32, error) {
				v, _, err := accessor(attrs[name])
				if err != nil {
					return nil, err
				}
				o := make([]float32, len(v))
				for i, x := range v {
					o[i] = float32(x)
				}
				return o, nil
			}
			if sub.pos, err = f32s("POSITION"); err != nil {
				return nil, err
			}
			if sub.nrm, err = f32s("NORMAL"); err != nil {
				return nil, err
			}
			for _, k := range keys {
				if strings.HasPrefix(k, "TEXCOORD_") {
					u, err := f32s(k)
					if err != nil {
						return nil, err
					}
					sub.uvNames = append(sub.uvNames, k)
					sub.uvs = append(sub.uvs, u)
				}
			}
			for r := 0; r < len(local); r++ {
				sub.joints = append(sub.joints, uint16(palette[int(local[r])]))
				sub.weights = append(sub.weights, uint8(weights[r]))
			}
			ix, _, err := accessor(p.Indices)
			if err != nil {
				return nil, err
			}
			for _, v := range ix {
				sub.idx = append(sub.idx, uint32(v))
			}
			if p.Extras.RawVertices != nil && p.Extras.RawStride > 0 {
				rv, _, err := accessor(*p.Extras.RawVertices)
				if err != nil {
					return nil, err
				}
				if len(rv) == p.Extras.RawStride*len(sub.pos)/3 {
					sub.raw, sub.rawStride = make([]byte, len(rv)), p.Extras.RawStride
					for i, v := range rv {
						sub.raw[i] = byte(v)
					}
				}
				for k, a := range p.Extras.AttrMap {
					if _, ok := attrs[k]; ok && a.Offset != nil && (strings.HasPrefix(k, "TEXCOORD_") || strings.HasPrefix(k, "_UV1D_")) {
						sub.uvOffs = append(sub.uvOffs, *a.Offset)
					}
				}
				sort.Ints(sub.uvOffs)
				if a, ok := p.Extras.AttrMap["NORMAL"]; ok && a.Offset != nil {
					sub.normalOff = *a.Offset
				}
			}
			out = append(out, sub)
		}
	}
	n := 0
	for _, s := range out {
		n += s.tris()
	}
	if triangles >= 0 && (n != triangles || len(out) != subsets) { // triangles < 0: the caller (the arms part) takes the counts as read and checks them against its own table
		return nil, fmt.Errorf("%s geometry: %d subsets / %d triangles, expected %d / %d", source, len(out), n, subsets, triangles)
	}
	return out, nil
}

// fppMeshGeometry is one_mesh_geometry: a skinned weapon mesh straight from its mesh set + lod0 MeshData.
func fppMeshGeometry(set, data []byte, sk *fppSkeleton) (subs []*fppSub, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("weapon mesh: %v", r)
		}
	}()
	ms := meshfmt.ParseMeshSet(set, "SkinnedMeshSet")
	md := meshfmt.ParseMeshData(data)
	if len(ms.Lods) < 1 || md.MeshType != 1 { // lod 0 is read with its own lod0 MeshData; a set that lists more lods (the Thompson: 4) has only its first one used
		panic("expected at least one lod and mesh type 1")
	}
	lod := &ms.Lods[0]
	for i, bi := range lod.BoneIndices {
		if int(bi) >= len(sk.bones) || fppHname(sk.bones[bi].name) != lod.BoneHashes[i] {
			panic("lod bone map does not match ske01")
		}
	}
	for si := range md.Subsets {
		sb := &md.Subsets[si]
		if strings.Contains(strings.ToLower(sb.Name), "zonly") {
			continue
		}
		tris, start, _ := meshfmt.SubsetView(data, md, sb)
		lay := meshfmt.DetectLayout(data, md, sb, start)
		if sb.FieldU8 < 1 || sb.FieldU8 > 4 || lay.Normal < 0 { // FieldU8 = bone influences per vertex: 1..4 use the one index / weight block read below (the binoculars Rubber subset has 4; the weight-sum gate still checks it)
			panic("subset field_u8 / normal")
		}
		off := map[string]int{}
		for _, f := range lay.Fields {
			off[f.Name] = f.Offset
		}
		sub := &fppSub{source: "weapon", name: sb.Name, shader: lod.Variations[0].Shaders[si], rawStride: sb.Stride, normalOff: lay.Normal, bones: sb.FieldU8}
		sub.raw = append([]byte(nil), data[start:start+sb.Verts*sb.Stride]...)
		for _, uv := range lay.UVSlots {
			sub.uvOffs = append(sub.uvOffs, uv.Off)
			sub.uvNames = append(sub.uvNames, fmt.Sprintf("source_offset_%d_%s", uv.Off, uv.Kind))
			sub.uvs = append(sub.uvs, make([]float32, 0, sb.Verts*2))
		}
		for i := 0; i < sb.Verts; i++ {
			at := start + i*sb.Stride
			bi, wi := off["bone_index_0"], off["bone_weight_0"]
			sum := 0
			for k := 0; k < 4; k++ {
				j := int(data[at+bi+k])
				if j >= len(sb.Palette) {
					panic("joint index past the palette")
				}
				sub.joints = append(sub.joints, uint16(sb.Palette[j]))
				sub.weights = append(sub.weights, data[at+wi+k])
				sum += int(data[at+wi+k])
			}
			if sum != 255 {
				panic("weights do not sum to 255")
			}
			n, ok := fppNormalize(meshfmt.Half3(data, at+lay.Normal))
			if !ok {
				panic("zero normal")
			}
			sub.nrm = append(sub.nrm, float32(n[0]), float32(n[1]), float32(n[2]))
			for ui, uv := range lay.UVSlots {
				switch uv.Kind {
				case "half2":
					sub.uvs[ui] = append(sub.uvs[ui], float32(meshfmt.HalfAt(data, at+uv.Off)), float32(meshfmt.HalfAt(data, at+uv.Off+2)))
				case "float2":
					sub.uvs[ui] = append(sub.uvs[ui], float32(meshfmt.F32At(data, at+uv.Off)), float32(meshfmt.F32At(data, at+uv.Off+4)))
				default:
					panic("uv kind " + uv.Kind)
				}
			}
		}
		for _, p := range meshfmt.ReadPositions(data, start, sb, lay.PosKind) {
			sub.pos = append(sub.pos, float32(p[0]), float32(p[1]), float32(p[2]))
		}
		for _, t := range tris {
			sub.idx = append(sub.idx, uint32(t[0]), uint32(t[1]), uint32(t[2]))
		}
		subs = append(subs, sub)
	}
	return subs, nil
}

// fppNormalize is the Python norm(): x / sqrt(sum(x*x)) with the compensated sum, ok = false when the length is <= 1e-12.
func fppNormalize(v [3]float64) ([3]float64, bool) {
	n := math.Sqrt(meshfmt.PySum([]float64{v[0] * v[0], v[1] * v[1], v[2] * v[2]}))
	if !(n > 1e-12) {
		return v, false
	}
	return [3]float64{v[0] / n, v[1] / n, v[2] / n}, true
}

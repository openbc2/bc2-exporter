// Package meshfmt reads MeshData (*_lodN_data.res) and mesh-set resources and detects vertex layouts, as
// export_tools/mesh_format.py does. Out-of-range reads panic (the Python struct.error); callers recover per subset.
package meshfmt

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"sort"

	"bc2export/internal/glb"
)

var le = binary.LittleEndian

// Error is a ValueError of the Python code.
type Error string

func (e Error) Error() string { return string(e) }

func fail(format string, a ...any) { panic(Error(fmt.Sprintf(format, a...))) }

func u16(d []byte, o int) int { return int(le.Uint16(d[o:])) }
func u32(d []byte, o int) int { return int(le.Uint32(d[o:])) }

// Half decodes an IEEE half float by its bits.
func Half(h uint16) float64 {
	sign := 1.0
	if h&0x8000 != 0 {
		sign = -1
	}
	e := int(h>>10) & 0x1f
	m := int(h & 0x3ff)
	switch e {
	case 0:
		return sign * float64(m) * math.Ldexp(1, -24)
	case 31:
		if m == 0 {
			return sign * math.Inf(1)
		}
		return math.NaN()
	}
	return sign * math.Ldexp(float64(1024+m), e-25)
}

// HalfAt reads a half at a byte offset.
func HalfAt(d []byte, o int) float64 { return Half(le.Uint16(d[o:])) }

// Half3 is struct "<3e".
func Half3(d []byte, o int) [3]float64 {
	return [3]float64{HalfAt(d, o), HalfAt(d, o+2), HalfAt(d, o+4)}
}

// Half4 is struct "<4e".
func Half4(d []byte, o int) [4]float64 {
	return [4]float64{HalfAt(d, o), HalfAt(d, o+2), HalfAt(d, o+4), HalfAt(d, o+6)}
}

// F32At reads a float32 widened to float64.
func F32At(d []byte, o int) float64 { return float64(math.Float32frombits(le.Uint32(d[o:]))) }

// PySum is Python 3.12+ sum() over floats (Neumaier compensated summation, starting from int 0).
func PySum(xs []float64) float64 {
	var f, c float64
	for _, x := range xs {
		t := f + x
		if math.Abs(f) >= math.Abs(x) {
			c += float64(f-t) + x
		} else {
			c += float64(x-t) + f
		}
		f = t
	}
	if c != 0 && !math.IsInf(c, 0) && !math.IsNaN(c) {
		f += c
	}
	return f
}

// Vector helpers; every product is rounded on its own (no fused multiply-add).
func Dot(a, b [3]float64) float64 {
	return float64(a[0]*b[0]) + float64(a[1]*b[1]) + float64(a[2]*b[2])
}

func Cross(a, b [3]float64) [3]float64 {
	return [3]float64{float64(a[1]*b[2]) - float64(a[2]*b[1]), float64(a[2]*b[0]) - float64(a[0]*b[2]), float64(a[0]*b[1]) - float64(a[1]*b[0])}
}

func Sub(a, b [3]float64) [3]float64 { return [3]float64{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }

// Norm returns false when the length is not > 0.
func Norm(a [3]float64) ([3]float64, bool) {
	length := math.Sqrt(Dot(a, a))
	if length > 0 {
		return [3]float64{a[0] / length, a[1] / length, a[2] / length}, true
	}
	return [3]float64{}, false
}

// Subset is one subset record of a MeshData header.
type Subset struct {
	Name                      string
	Prims, Verts, First, VOff int
	Stride, PrimType, FieldU8 int
	Palette                   []int
}

// MeshData is the parsed header; the buffers stay raw.
type MeshData struct {
	MeshType, HeaderU16        int
	Subsets                    []Subset
	HeaderTail                 []byte
	VBSize, IBSize, IndexWidth int
	VBOffset, IBOffset         int
}

func cstr(data []byte, pos int) (string, int) {
	end := bytes.IndexByte(data[pos:], 0)
	if end < 0 {
		fail("substring not found")
	}
	return glb.Latin1(data[pos : pos+end]), pos + end + 1
}

// ParseMeshData is parse_meshdata.
func ParseMeshData(data []byte) *MeshData {
	meshType := u32(data, 0)
	header := u16(data, 4)
	count := int(data[6])
	pos := 7
	md := &MeshData{MeshType: meshType, HeaderU16: header}
	for i := 0; i < count; i++ {
		var name string
		name, pos = cstr(data, pos)
		sb := Subset{Name: name, Prims: u32(data, pos), Verts: u32(data, pos+4), First: u32(data, pos+8), VOff: u32(data, pos+12)}
		sb.Stride, sb.PrimType, sb.FieldU8 = int(data[pos+16]), int(data[pos+17]), int(data[pos+18])
		paletteN, paletteN2 := int(data[pos+19]), u16(data, pos+20)
		pos += 22
		if paletteN != paletteN2 {
			fail("palette counts differ in %s", name)
		}
		for j := 0; j < paletteN; j++ {
			sb.Palette = append(sb.Palette, u16(data, pos+2*j))
		}
		pos += 2 * paletteN
		md.Subsets = append(md.Subsets, sb)
	}
	limit := len(data) - 12
	if pos+(1<<20) < limit {
		limit = pos + (1 << 20)
	}
	for cand := pos; cand < limit; cand++ {
		vb, ib, fmtv := u32(data, cand), u32(data, cand+4), u32(data, cand+8)
		if (fmtv == 0 || fmtv == 1) && cand+12+vb+ib == len(data) {
			md.HeaderTail = data[pos:cand]
			md.VBSize, md.IBSize = vb, ib
			md.IndexWidth = 2
			if fmtv != 0 {
				md.IndexWidth = 4
			}
			md.VBOffset, md.IBOffset = cand+12, cand+12+vb
			return md
		}
	}
	fail("geometry payload not found")
	return nil
}

// SubsetView returns the triangles relative to the subset's first vertex, the byte offset of that vertex and base.
func SubsetView(data []byte, md *MeshData, sb *Subset) (tris [][3]int, start, base int) {
	width := md.IndexWidth
	n := sb.Prims * 3
	idx := make([]int, n)
	off := md.IBOffset + sb.First*width
	if off < 0 || off+n*width > len(data) {
		fail("unpack_from requires a buffer of at least %d bytes", off+n*width)
	}
	for i := range idx {
		if width == 2 {
			idx[i] = u16(data, off+2*i)
		} else {
			idx[i] = u32(data, off+4*i)
		}
	}
	if n > 0 {
		mx, mn := idx[0], idx[0]
		for _, v := range idx {
			if v > mx {
				mx = v
			}
			if v < mn {
				mn = v
			}
		}
		if mx >= sb.Verts {
			base = mn
			if mx-base >= sb.Verts {
				fail("index range too wide in %s", sb.Name)
			}
		}
	}
	start = md.VBOffset + sb.VOff + base*sb.Stride
	tris = make([][3]int, 0, sb.Prims)
	for i := 0; i < n; i += 3 {
		tris = append(tris, [3]int{idx[i] - base, idx[i+1] - base, idx[i+2] - base})
	}
	return
}

// PositionKind is half4 when w (bytes 6-8) is +-1 for at least 90% of a sample.
func PositionKind(data []byte, start int, sb *Subset) string {
	step := sb.Verts / 512
	if step < 1 {
		step = 1
	}
	marks, total := 0, 0
	for i := 0; i < sb.Verts; i += step {
		total++
		o := start + i*sb.Stride + 6
		if o+2 <= len(data) && (data[o] == 0 && (data[o+1] == 0x3c || data[o+1] == 0xbc)) {
			marks++
		}
	}
	if total > 0 && float64(marks)/float64(total) >= 0.9 {
		return "half4"
	}
	return "float3"
}

// ReadPositions is read_positions.
func ReadPositions(data []byte, start int, sb *Subset, kind string) [][3]float64 {
	out := make([][3]float64, sb.Verts)
	for i := range out {
		o := start + i*sb.Stride
		if kind == "half4" {
			out[i] = Half3(data, o)
		} else {
			out[i] = [3]float64{F32At(data, o), F32At(data, o+4), F32At(data, o+8)}
		}
	}
	return out
}

// Field is one byte range of a vertex.
type Field struct {
	Offset, Size int
	Name, Format string
}

// UVSlot is one UV candidate.
type UVSlot struct {
	Off  int
	Kind string
}

// Layout is the detected vertex layout; offsets that are None in Python are -1.
type Layout struct {
	Stride                                     int
	PosKind                                    string
	Normal, Tangent, Binormal, PartSlot, Color int
	UVSlots                                    []UVSlot
	Fields                                     []Field
}

const (
	unitEps   = 0.03
	halfLimit = 4096.0
)

func finite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

// DetectLayout is detect_layout.
func DetectLayout(data []byte, md *MeshData, sb *Subset, start int) *Layout {
	stride, verts := sb.Stride, sb.Verts
	posKind := PositionKind(data, start, sb)
	posSize := 12
	if posKind == "half4" {
		posSize = 8
	}
	step := verts / 2048
	if step < 1 {
		step = 1
	}
	var rows [][]byte
	for i := 0; i < verts; i += step {
		a, b := start+i*stride, start+(i+1)*stride
		if b > len(data) {
			b = len(data)
		}
		if a > b {
			a = b
		}
		rows = append(rows, data[a:b])
	}
	posFmt := "float3"
	if posKind == "half4" {
		posFmt = "half4"
	}
	fields := []Field{{0, posSize, "position", posFmt}}
	claimed := map[int]bool{}
	for i := 0; i < posSize; i++ {
		claimed[i] = true
	}
	take := func(off, size int, name, f string) {
		fields = append(fields, Field{off, size, name, f})
		for i := off; i < off+size; i++ {
			claimed[i] = true
		}
	}
	isZero := func(off, size int) bool {
		for _, r := range rows {
			if off+size > len(r) {
				return false
			}
			for _, c := range r[off : off+size] {
				if c != 0 {
					return false
				}
			}
		}
		return true
	}
	// 1. Skinned
	if md.MeshType == 1 {
		blocks := 1
		if sb.FieldU8 > 4 {
			blocks = 2
		}
		for i := 0; i < blocks; i++ {
			take(posSize+i*4, 4, fmt.Sprintf("bone_index_%d", i), "uint8x4")
		}
		for i := 0; i < blocks; i++ {
			name := fmt.Sprintf("bone_weight_%d", i)
			if blocks != 1 {
				name = fmt.Sprintf("bone_weight_raw_%d", i)
			}
			take(posSize+(blocks+i)*4, 4, name, "uint8x4")
		}
	}
	// 2. Unit half4 vectors
	var vectors []int
	n := float64(len(rows))
	for off := posSize; off < stride-7; off += 8 {
		if claimed[off] || claimed[off+4] {
			continue
		}
		unit, wone, grey := 0, 0, 0
		for _, r := range rows {
			v := Half4(r, off)
			x, y, z, w := v[0], v[1], v[2], v[3]
			if !(finite(x) && finite(y) && finite(z)) {
				continue
			}
			if math.Abs(float64(float64(float64(x*x)+float64(y*y))+float64(z*z))-1) < unitEps {
				unit++
			}
			if math.Abs(w) == 1 {
				wone++
			}
			if x == y && y == z {
				grey++
			}
		}
		if float64(unit)/n >= 0.9 && float64(wone)/n >= 0.9 && float64(grey)/n < 0.99 {
			vectors = append(vectors, off)
		}
	}
	roles := map[string]int{"normal": -1, "tangent": -1, "binormal": -1}
	if len(vectors) > 0 {
		roles["normal"] = vectors[0]
		for _, off := range vectors[1:] {
			if roles["tangent"] < 0 {
				xs := make([]float64, len(rows))
				for i, r := range rows {
					xs[i] = math.Abs(Dot(Half3(r, roles["normal"]), Half3(r, off)))
				}
				if PySum(xs)/n < 0.1 {
					roles["tangent"] = off
				}
			} else if roles["binormal"] < 0 {
				xs := make([]float64, len(rows))
				for i, r := range rows {
					xs[i] = math.Abs(Dot(Cross(Half3(r, roles["normal"]), Half3(r, roles["tangent"])), Half3(r, off)))
				}
				if PySum(xs)/n > 0.9 {
					roles["binormal"] = off
				}
			}
		}
	}
	var realVectors []int
	for _, name := range []string{"normal", "tangent", "binormal"} {
		if roles[name] >= 0 {
			realVectors = append(realVectors, roles[name])
		}
	}
	for _, name := range []string{"normal", "tangent", "binormal"} {
		if roles[name] >= 0 {
			take(roles[name], 8, name, "half4")
		}
	}
	// 3. Grey half4 block right before the first vector
	res := &Layout{Stride: stride, PosKind: posKind, Normal: roles["normal"], Tangent: roles["tangent"], Binormal: roles["binormal"], PartSlot: -1, Color: -1}
	if len(realVectors) > 0 && realVectors[0]-8 >= posSize && !claimed[realVectors[0]-8] && !isZero(realVectors[0]-8, 8) {
		off := realVectors[0] - 8
		ok := true
		for _, r := range rows {
			v := Half4(r, off)
			if !(finite(v[0]) && finite(v[1]) && finite(v[2]) && finite(v[3])) || !(v[0] == v[1] && v[1] == v[2]) {
				ok = false
				break
			}
		}
		if ok {
			res.Color = off
			take(off, 8, "color", "half4")
		}
	}
	// 4. Part id
	if (md.MeshType == 2 || md.MeshType == 4) && len(sb.Palette) > 0 {
		palette := map[int]bool{}
		for _, p := range sb.Palette {
			palette[p] = true
		}
		bestOff, bestN, bestZero := -1, 0, false
		for off := posSize; off < stride-3; off += 4 {
			if claimed[off] {
				continue
			}
			seen := map[byte]bool{}
			okAll := true
			for i := 0; i < verts; i++ {
				o := start + i*stride + off
				b := data[o : o+4]
				if b[0] != b[1] || b[1] != b[2] || b[2] != b[3] || !palette[int(b[0])] {
					okAll = false
					break
				}
				seen[b[0]] = true
			}
			if !okAll {
				continue
			}
			zero := len(seen) == 1 && seen[0]
			if bestOff < 0 || len(seen) > bestN || (len(seen) == bestN && !zero && bestZero) {
				bestOff, bestN, bestZero = off, len(seen), zero
			}
		}
		if bestOff >= 0 && !(bestZero && len(palette) == 1) {
			res.PartSlot = bestOff
			take(bestOff, 4, "part_id", "uint8x4")
		}
	}
	// 5. Tree float4 blocks
	tailFloats := map[int]bool{}
	if md.MeshType == 4 && stride >= 64 {
		for o := stride - 16; o < stride; o += 8 {
			tailFloats[o] = true
		}
		before := res.PartSlot
		if before >= 0 && before-16 >= posSize {
			free := true
			for o := before - 16; o < before; o++ {
				if claimed[o] {
					free = false
				}
			}
			if free {
				if isZero(before-16, 16) {
					for o := before - 16; o < before; o += 4 {
						take(o, 4, fmt.Sprintf("zero_%d", o), "zero")
					}
				} else {
					take(before-16, 16, fmt.Sprintf("float4_%d", before-16), "float4")
				}
			}
		}
	}
	// 6. The rest, slot by slot
	off := posSize
	for off < stride {
		if claimed[off] {
			off += 4
			continue
		}
		if tailFloats[off] && off+8 <= stride && !isZero(off, 8) {
			res.UVSlots = append(res.UVSlots, UVSlot{off, "float2"})
			take(off, 8, fmt.Sprintf("uv_%d", off), "float2")
			off += 8
			continue
		}
		if isZero(off, 4) {
			take(off, 4, fmt.Sprintf("zero_%d", off), "zero")
			off += 4
			continue
		}
		okHalf := true
		for _, r := range rows {
			a, b := HalfAt(r, off), HalfAt(r, off+2)
			if !(finite(a) && math.Abs(a) <= halfLimit && finite(b) && math.Abs(b) <= halfLimit) {
				okHalf = false
				break
			}
		}
		if okHalf {
			res.UVSlots = append(res.UVSlots, UVSlot{off, "half2"})
			take(off, 4, fmt.Sprintf("uv_%d", off), "half2")
		} else {
			take(off, 4, fmt.Sprintf("slot_%d", off), "raw4")
		}
		off += 4
	}
	sort.SliceStable(fields, func(i, j int) bool { return fields[i].Offset < fields[j].Offset })
	res.Fields = fields
	return res
}

// Part is one part record of a composite or tree set.
type Part struct {
	Hash   uint32
	Name   string
	Bounds [6]float64
	Linear [9]float64
	Transl [3]float64
	Matrix []float64
}

func parsePart(data []byte, pos int) (Part, int) {
	p := Part{Hash: le.Uint32(data[pos:])}
	p.Name, pos = cstr(data, pos+4)
	var v [18]float64
	for i := range v {
		v[i] = F32At(data, pos+4*i)
	}
	copy(p.Bounds[:], v[:6])
	copy(p.Linear[:], v[6:15])
	copy(p.Transl[:], v[15:18])
	return p, pos + 72
}

// Variation is one shader variation of a set LOD.
type Variation struct {
	Reference string
	Shaders   []string
}

// SetLod is one LOD record of a mesh set.
type SetLod struct {
	Flag0, NSub     int
	Variations      []Variation
	Bounds          [6]float64
	SizeField, Zero uint32
	Parts           []Part
	PartMasks       []*big.Int
	BoneIndices     []uint32 // Skinned sets only
	BoneHashes      []uint32
	HasBones        bool
	BillboardShader *string
}

// MeshSet is the parsed mesh set.
type MeshSet struct {
	LodSettings string
	Lods        []SetLod
}

// ParseMeshSet is parse_meshset; kind is the resource type ("" when unknown). Panics unless every byte is consumed.
func ParseMeshSet(data []byte, kind string) *MeshSet {
	lodSettings, pos := cstr(data, 5)
	lodCount := u32(data, pos)
	pos += 4
	ms := &MeshSet{LodSettings: lodSettings}
	for index := 0; index < lodCount; index++ {
		lod := SetLod{Flag0: int(data[pos]), NSub: int(data[pos+1])}
		nvar := int(data[pos+2])
		pos += 3
		for v := 0; v < nvar; v++ {
			var ref string
			ref, pos = cstr(data, pos)
			shaders := make([]string, 0, lod.NSub)
			for s := 0; s < lod.NSub; s++ {
				var sh string
				sh, pos = cstr(data, pos)
				shaders = append(shaders, sh)
			}
			lod.Variations = append(lod.Variations, Variation{ref, shaders})
		}
		for i := range lod.Bounds {
			lod.Bounds[i] = F32At(data, pos+4*i)
		}
		lod.SizeField, lod.Zero = le.Uint32(data[pos+24:]), le.Uint32(data[pos+28:])
		pos += 32
		if kind == "SkinnedMeshSet" {
			n := u32(data, pos)
			pos += 4
			lod.HasBones = true
			for i := 0; i < n; i++ {
				lod.BoneIndices = append(lod.BoneIndices, le.Uint32(data[pos+4*i:]))
			}
			for i := 0; i < n; i++ {
				lod.BoneHashes = append(lod.BoneHashes, le.Uint32(data[pos+4*n+4*i:]))
			}
			pos += 8 * n
		} else {
			pos++ // u8_a
			if kind == "CompositeMeshSet" || kind == "TreeMeshSet" {
				n := u32(data, pos)
				pos += 4
				for i := 0; i < n; i++ {
					var p Part
					p, pos = parsePart(data, pos)
					lod.Parts = append(lod.Parts, p)
				}
				for s := 0; s < lod.NSub; s++ {
					mask := new(big.Int)
					for shift := 0; shift < 6; shift++ {
						w := new(big.Int).SetUint64(uint64(le.Uint32(data[pos+4*shift:])))
						mask.Or(mask, w.Lsh(w, uint(32*shift)))
					}
					lod.PartMasks = append(lod.PartMasks, mask)
					pos += 24
				}
			}
			if kind == "TreeMeshSet" {
				var bs string
				bs, pos = cstr(data, pos)
				lod.BillboardShader = &bs
				_ = data[pos+3]
				pos += 4
			}
		}
		ms.Lods = append(ms.Lods, lod)
	}
	if pos != len(data) {
		fail("%d bytes left at %d", len(data)-pos, pos)
	}
	return ms
}

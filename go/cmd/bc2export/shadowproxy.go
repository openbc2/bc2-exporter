package main

// bc2export world-shadow-proxy: the LOD1 geometry the original's shadow pass draws for vegetation (wave 48; capture evidence re:S2637:
// the Acacia trees appear in the shadow pass only as the 45-triangle `Acacia_Shadow_01`
// primitive of their `lod1` root, never as their lod0 crown).
// Which batches: every world batch whose GLB has a `lod1` primitive (not ZOnly, initial state) with `shadow` in its shader or subset name
// (Acacia_Shadow_01, PalmTree_Shadow, MEBushLeaves_Shadow, Shadow_Trees_1/2 ...). Of such a batch ALL lod1 primitives are exported (the palms'
// lod1 keeps Bark / Cut / BarkTop beside the shadow primitive, and the shadow pass draws those too). The Rust consumer chooses
// (bc2-data shadow_proxy.rs); this writer filters nothing else.
// Geometry as the world pack: part matrices baked (wlPrim.derived), int8 normals, uv0 = the GLB TEXCOORD_0 (half2 at game vertex offset 24).
// Textures: the subset's `sampler_Texture` (else `sampler_Texture2` unless it is TestNoise2) of materials.json; a DXT3 / DXT5 file is copied,
// an uncompressed 8 bit file (R8: the Acacia and snow shadow masks) is written as DXT5 with the byte in the alpha block (the colour block is
// zero): the Rust side reads the alpha of a BC3 texture and draws no R8 format. DXT1 (bark) is no cut-out: no texture is written.
// Output: <to>/proxy.json + proxy.bin (+ textures/<n>.dds). The batch shape (mesh, category, subsets{first,count,map}, vertices, indices,
// *_offset) is the world.json batch shape, so the reader shares bc2-data world.rs `build_mesh`.

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func init() { registerPort("world-shadow-proxy", runWorldShadowProxy) }

type spSubset struct {
	Name   string `json:"name"`
	Shader string `json:"shader"`
	First  int    `json:"first"`
	Count  int    `json:"count"`
	Map    *int   `json:"map"`
}

type spBatch struct {
	Mesh            string     `json:"mesh"`
	Category        string     `json:"category"`
	Lod             int        `json:"lod"`
	Instances       int        `json:"world_instances"`
	Vertices        int        `json:"vertices"`
	Indices         int        `json:"indices"`
	PositionsOffset int        `json:"positions_offset"`
	NormalsOffset   int        `json:"normals_offset"`
	Uv0Offset       int        `json:"uv0_offset"`
	IndicesOffset   int        `json:"indices_offset"`
	Subsets         []spSubset `json:"subsets"`
}

type spTexture struct {
	File         string `json:"file"`
	Path         string `json:"path"`
	Format       string `json:"format"`
	SourceFormat string `json:"source_format"`
}

type spDoc struct {
	Version  int         `json:"version"`
	Note     string      `json:"note"`
	Map      string      `json:"map"`
	Bytes    int         `json:"bytes"`
	Sha256   string      `json:"sha256"`
	Textures []spTexture `json:"textures"`
	Batches  []spBatch   `json:"batches"`
	// Skipped lists the meshes that have a shadow primitive but could not be exported (reason per mesh).
	Skipped []string `json:"skipped"`
}

type spMaterials struct {
	Meshes map[string]struct {
		Subsets map[string]struct {
			Textures map[string]string `json:"textures"`
		} `json:"subsets"`
	} `json:"meshes"`
}

func runWorldShadowProxy(args []string) error {
	fs := flag.NewFlagSet("world-shadow-proxy", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id")
	out := fs.String("out", "", "data root: reads <out>/fe/<map> and <out>/<map>/world, writes <out>/<map>/shadow-proxy")
	fe := fs.String("fe", "", "export tree root (default <out>/fe/<map>)")
	world := fs.String("world", "", "world pack folder (default <out>/<map>/world)")
	to := fs.String("to", "", "output folder (default <out>/<map>/shadow-proxy)")
	fs.Parse(args)
	if *out == "" {
		usage()
	}
	feRoot, worldDir, dest := *fe, *world, *to
	if feRoot == "" {
		feRoot = filepath.Join(*out, "fe", *mapName)
	}
	if worldDir == "" {
		worldDir = filepath.Join(*out, *mapName, "world")
	}
	if dest == "" {
		dest = filepath.Join(*out, *mapName, "shadow-proxy")
	}
	t0 := time.Now()
	var doc *spDoc
	var bin []byte
	var textures map[string][]byte
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				if e, ok := r.(cpErr); ok {
					err = fmt.Errorf("%s", string(e))
					return
				}
				panic(r)
			}
		}()
		doc, bin, textures, err = spBuild(newCpSources(feRoot), worldDir, *mapName)
		return err
	}()
	if err != nil {
		return fmt.Errorf("world-shadow-proxy: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dest, "textures"), 0o755); err != nil {
		return err
	}
	js, err := json.MarshalIndent(doc, "", " ")
	if err != nil {
		return err
	}
	js = append(js, '\n')
	if err := os.WriteFile(filepath.Join(dest, "proxy.json"), js, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dest, "proxy.bin"), bin, 0o644); err != nil {
		return err
	}
	for name, data := range textures {
		if err := os.WriteFile(filepath.Join(dest, "textures", name), data, 0o644); err != nil {
			return err
		}
	}
	verts, subsets := 0, 0
	for _, b := range doc.Batches {
		verts += b.Vertices
		subsets += len(b.Subsets)
	}
	fmt.Printf("world-shadow-proxy: %s: %d meshes, %d subsets, %d vertices, %d textures, %d skipped; proxy.bin %d B; %d ms\n",
		*mapName, len(doc.Batches), subsets, verts, len(doc.Textures), len(doc.Skipped), len(bin), time.Since(t0).Milliseconds())
	return nil
}

func spHasShadow(prims []*wlPrim) bool {
	for _, p := range prims {
		if strings.Contains(strings.ToLower(p.shader+" "+p.subset), "shadow") {
			return true
		}
	}
	return false
}

func spBuild(src *cpSources, worldDir, mapName string) (*spDoc, []byte, map[string][]byte, error) {
	wj, err := os.ReadFile(filepath.Join(worldDir, "world.json"))
	if err != nil {
		return nil, nil, nil, err
	}
	var world wlWorld
	if err := json.Unmarshal(wj, &world); err != nil {
		return nil, nil, nil, fmt.Errorf("world.json: %v", err)
	}
	var mats spMaterials
	if raw, ok := src.find("materials.json"); ok {
		if err := json.Unmarshal(raw, &mats); err != nil {
			return nil, nil, nil, fmt.Errorf("materials.json: %v", err)
		}
	}
	doc := &spDoc{Version: 1, Map: mapName, Batches: []spBatch{}, Textures: []spTexture{}, Skipped: []string{}}
	doc.Note = "LOD1 primitives of the world batches whose GLB lod1 root has a shadow primitive (the geometry the original's shadow pass draws for those trees / bushes). " +
		"Batch shape = world.json batches (positions baked with the part matrices, int8 normals, uv0 = TEXCOORD_0). subsets[].map indexes `textures` (DXT3 / DXT5 alpha = the cut-out), null = opaque."
	pk := &wlPacker{}
	texIndex := map[string]int{}
	texFiles := map[string][]byte{}
	done := map[string]bool{}
	// batches in world order, one entry per mesh name
	for bi := range world.Batches {
		b := &world.Batches[bi]
		if b.Category == "invisible" || wlTruthy(b.Glass) || done[b.Mesh] {
			continue
		}
		glbPath := src.resolve("meshes/" + b.Mesh + ".glb")
		if glbPath == "" {
			continue
		}
		data, err := os.ReadFile(glbPath)
		if err != nil {
			return nil, nil, nil, err
		}
		glb := wlReadGlb(data)
		prims := wlLodPrimitives(glb, 1)
		if !spHasShadow(prims) {
			continue
		}
		done[b.Mesh] = true
		var kept []*wlPrim
		for _, p := range prims {
			if p.prim.Extras.InitialState != nil && !*p.prim.Extras.InitialState {
				continue
			}
			kept = append(kept, p)
		}
		sb := spBatch{Mesh: b.Mesh, Category: b.Category, Lod: 1}
		for _, other := range world.Batches {
			if other.Mesh == b.Mesh && !wlTruthy(other.Glass) {
				sb.Instances += len(other.Instances)
			}
		}
		var positions, uv []float32
		var normals []int8
		var indices []uint32
		for _, p := range kept {
			d := p.derived()
			uvAcc, ok := p.prim.Attributes["TEXCOORD_0"]
			if !ok {
				doc.Skipped = append(doc.Skipped, b.Mesh+": primitive "+p.subset+" has no TEXCOORD_0")
				continue
			}
			uvs := glb.accessor(uvAcc)
			base := len(positions) / 3
			for i, v := range d.used {
				for c := 0; c < 3; c++ {
					positions = append(positions, float32(d.world[i][c]))
					normals = append(normals, int8(d.int8[i][c]))
				}
				uv = append(uv, float32(uvs[v*2]), float32(uvs[v*2+1]))
			}
			first := len(indices)
			for _, ix := range d.index {
				indices = append(indices, uint32(base+ix))
			}
			sub := spSubset{Name: p.subset, Shader: p.shader, First: first, Count: len(d.index)}
			// only the shadow primitives are alpha-tested (capture 7865: the lod1 Bark / Cut / BarkTop draws of the palms use the depth-only PS or a noise-only fade PS)
			if tex := spTexturePath(&mats, b.Mesh, p.prim.Extras.Subset); tex != "" && strings.Contains(strings.ToLower(p.shader+" "+p.subset), "shadow") {
				idx, err := spAddTexture(src, doc, texIndex, texFiles, tex)
				if err != nil {
					doc.Skipped = append(doc.Skipped, fmt.Sprintf("%s: %s: %v", b.Mesh, p.subset, err))
				} else if idx >= 0 {
					sub.Map = &idx
				}
			}
			sb.Subsets = append(sb.Subsets, sub)
		}
		if len(indices) == 0 {
			doc.Skipped = append(doc.Skipped, b.Mesh+": no lod1 triangles")
			continue
		}
		sb.Vertices = len(positions) / 3
		sb.Indices = len(indices)
		sb.PositionsOffset = pk.put(wlF32Bytes(positions))
		sb.NormalsOffset = pk.put(wlI8Bytes(normals))
		sb.Uv0Offset = pk.put(wlF32Bytes(uv))
		sb.IndicesOffset = pk.put(wlU32Bytes(indices))
		doc.Batches = append(doc.Batches, sb)
	}
	sort.SliceStable(doc.Batches, func(i, j int) bool { return doc.Batches[i].Mesh < doc.Batches[j].Mesh })
	sum := sha256.Sum256(pk.bin)
	doc.Bytes = len(pk.bin)
	doc.Sha256 = hex.EncodeToString(sum[:])
	return doc, pk.bin, texFiles, nil
}

// spTexturePath: the texture the primitive's subset samples for its alpha: `sampler_Texture`, else `sampler_Texture2` when that is no noise map.
func spTexturePath(m *spMaterials, mesh, subset string) string {
	entry, ok := m.Meshes[strings.ToLower(mesh)]
	if !ok {
		return ""
	}
	sub, ok := entry.Subsets[subset]
	if !ok {
		return ""
	}
	for _, key := range []string{"sampler_Texture", "sampler_Texture2"} {
		if t := sub.Textures[key]; t != "" && !strings.HasSuffix(strings.ToLower(t), "testnoise2") {
			return t
		}
	}
	return ""
}

// spAddTexture returns the index in doc.Textures of the (re-encoded) DDS of the texture path; -1 = no cut-out texture (an opaque format).
func spAddTexture(src *cpSources, doc *spDoc, index map[string]int, files map[string][]byte, path string) (int, error) {
	if i, ok := index[path]; ok {
		return i, nil
	}
	file := src.resolve("textures/" + path + ".dds")
	if file == "" {
		index[path] = -1
		return -1, fmt.Errorf("texture %s not in the export", path)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return -1, err
	}
	if len(raw) < 128 || string(raw[:4]) != "DDS " {
		return -1, fmt.Errorf("texture %s: not a DDS", path)
	}
	fourcc := string(raw[84:88])
	var out []byte
	var source string
	switch {
	case fourcc == "DXT3" || fourcc == "DXT5":
		out, source = raw, fourcc
	case fourcc == "DXT1":
		// the jungle / autumn shadow masks are grey DXT1 files: the green channel (6 bit, the most precise) becomes the alpha
		out, source = spLevelsToDxt5(raw, spDxt1Green(raw)), "DXT1"
	case binary.LittleEndian.Uint32(raw[80:]) != 4 && binary.LittleEndian.Uint32(raw[88:]) == 8:
		out, source = spR8ToDxt5(raw), "R8"
	default:
		index[path] = -1
		return -1, fmt.Errorf("texture %s: unsupported format (fourcc %q, %d bit)", path, fourcc, binary.LittleEndian.Uint32(raw[88:]))
	}
	i := len(doc.Textures)
	name := fmt.Sprintf("%d.dds", i)
	format := "DXT5"
	if fourcc == "DXT3" {
		format = "DXT3"
	}
	doc.Textures = append(doc.Textures, spTexture{File: name, Path: path, Format: format, SourceFormat: source})
	files[name] = out
	index[path] = i
	return i, nil
}

// spLevelsToDxt5 / spR8ToDxt5 re-encode an uncompressed 8 bit DDS (all mips) as DXT5: per 4x4 block the alpha endpoints are the block's max / min and every
// texel takes the nearest of the 8 interpolated values; the colour block is zero. Texels outside the image (blocks of the 2x2 / 1x1 mips) repeat the edge.
func spR8ToDxt5(raw []byte) []byte {
	height := int(binary.LittleEndian.Uint32(raw[12:]))
	width := int(binary.LittleEndian.Uint32(raw[16:]))
	mips := int(binary.LittleEndian.Uint32(raw[28:]))
	if mips < 1 {
		mips = 1
	}
	var levels [][]byte
	off := 128
	w, h := width, height
	for m := 0; m < mips && off+w*h <= len(raw); m++ {
		levels = append(levels, raw[off:off+w*h])
		off += w * h
		w, h = max(w/2, 1), max(h/2, 1)
	}
	return spLevelsToDxt5(raw, levels)
}

// spDxt1Green decodes every mip of a DXT1 DDS to its green channel (one byte per texel, level sizes as in the file).
func spDxt1Green(raw []byte) [][]byte {
	height := int(binary.LittleEndian.Uint32(raw[12:]))
	width := int(binary.LittleEndian.Uint32(raw[16:]))
	mips := int(binary.LittleEndian.Uint32(raw[28:]))
	if mips < 1 {
		mips = 1
	}
	var levels [][]byte
	off := 128
	w, h := width, height
	for m := 0; m < mips; m++ {
		bw, bh := (w+3)/4, (h+3)/4
		if off+bw*bh*8 > len(raw) {
			break
		}
		level := make([]byte, w*h)
		for by := 0; by < bh; by++ {
			for bx := 0; bx < bw; bx++ {
				at := off + (by*bw+bx)*8
				c0 := int(binary.LittleEndian.Uint16(raw[at:]))
				c1 := int(binary.LittleEndian.Uint16(raw[at+2:]))
				bits := binary.LittleEndian.Uint32(raw[at+4:])
				g0, g1 := (c0>>5&63)*255/63, (c1>>5&63)*255/63
				var g [4]int
				g[0], g[1] = g0, g1
				if c0 > c1 {
					g[2], g[3] = (2*g0+g1)/3, (g0+2*g1)/3
				} else {
					g[2], g[3] = (g0+g1)/2, 0
				}
				for k := 0; k < 16; k++ {
					x, y := bx*4+k%4, by*4+k/4
					if x < w && y < h {
						level[y*w+x] = byte(g[bits>>(2*uint(k))&3])
					}
				}
			}
		}
		levels = append(levels, level)
		off += bw * bh * 8
		w, h = max(w/2, 1), max(h/2, 1)
	}
	return levels
}

// spLevelsToDxt5 writes the DXT5 file for the mip levels (one byte per texel); the size and mip count come from the source header.
func spLevelsToDxt5(raw []byte, levels [][]byte) []byte {
	height := int(binary.LittleEndian.Uint32(raw[12:]))
	width := int(binary.LittleEndian.Uint32(raw[16:]))
	mips := len(levels)
	blocks := func(w, h int) int { return ((w + 3) / 4) * ((h + 3) / 4) }
	hdr := make([]byte, 128)
	copy(hdr, "DDS ")
	le := binary.LittleEndian
	le.PutUint32(hdr[4:], 124)
	le.PutUint32(hdr[8:], 0x000A1007) // CAPS | HEIGHT | WIDTH | PIXELFORMAT | MIPMAPCOUNT | LINEARSIZE
	le.PutUint32(hdr[12:], uint32(height))
	le.PutUint32(hdr[16:], uint32(width))
	le.PutUint32(hdr[20:], uint32(blocks(width, height)*16))
	le.PutUint32(hdr[28:], uint32(mips))
	le.PutUint32(hdr[76:], 32) // pixel format size
	le.PutUint32(hdr[80:], 4)  // DDPF_FOURCC
	copy(hdr[84:], "DXT5")
	le.PutUint32(hdr[108:], 0x401008) // COMPLEX | TEXTURE | MIPMAP
	out := hdr
	w, h := width, height
	for m := 0; m < mips; m++ {
		level := levels[m]
		for by := 0; by < (h+3)/4; by++ {
			for bx := 0; bx < (w+3)/4; bx++ {
				var px [16]int
				lo, hi := 255, 0
				for k := 0; k < 16; k++ {
					x, y := bx*4+k%4, by*4+k/4
					if x >= w {
						x = w - 1
					}
					if y >= h {
						y = h - 1
					}
					v := int(level[y*w+x])
					px[k] = v
					if v < lo {
						lo = v
					}
					if v > hi {
						hi = v
					}
				}
				// a0 > a1: codes 2..7 interpolate (8 - k) a0 + (k - 1) a1 over 7
				var table [8]int
				table[0], table[1] = hi, lo
				for k := 2; k < 8; k++ {
					table[k] = ((8-k)*hi + (k-1)*lo + 3) / 7
				}
				var bits uint64
				if hi != lo {
					for k := 0; k < 16; k++ {
						best, bestErr := 0, 1<<30
						for c := 0; c < 8; c++ {
							d := px[k] - table[c]
							if d < 0 {
								d = -d
							}
							if d < bestErr {
								best, bestErr = c, d
							}
						}
						bits |= uint64(best) << (3 * uint(k))
					}
				}
				block := make([]byte, 16)
				block[0], block[1] = byte(hi), byte(lo)
				for k := 0; k < 6; k++ {
					block[2+k] = byte(bits >> (8 * uint(k)))
				}
				out = append(out, block...)
			}
		}
		w, h = max(w/2, 1), max(h/2, 1)
	}
	return out
}

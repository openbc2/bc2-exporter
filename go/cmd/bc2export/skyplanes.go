package main

// sky-cloud-planes: the two textures of Arica's smoke-column billboards (the level's three SmokePillar_01 placements, the
// "cloud plane" draw of the engine's client/render/cloud-plane.js) -> <out>/arica/sky-clouds/plane-colour.png, plane-warp.png.
// Replaces the engine's committed assets/sky-clouds/*.png (once read from a RenderDoc capture) with a decode of the game's own
// textures from the export tree <data>/fe/arica.
// Join: materials.json shaders[<mesh>/<shader> db key].textures_by_register: register 0 = colour + alpha (DXT5), register 1 =
// warp (DXT1); the same registers the capture's pixel shader reads (t0, t1).
// Mip 1 is written (256x256 and 128x128): the size the capture had bound, so the picture is the one the engine was tuned on.
// PNG = the raw 8-bit values of the DXT data (sRGB-encoded; the client reads them as sRGB), no ancillary chunks.

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

func init() { registerPort("sky-cloud-planes", spRun) }

const (
	spShaderKey = "Terrains/MP_006/Props/Smoke/SmokePillar_01_Mesh/terrains/mp_006/props/smoke/shaders/smokepillar"
	spMip       = 1
)

// spPlanes: register of the shader -> output file and expected format.
var spPlanes = []struct {
	reg, out, fourCC string
}{
	{"0", "arica/sky-clouds/plane-colour.png", "DXT5"},
	{"1", "arica/sky-clouds/plane-warp.png", "DXT1"},
}

// spAlphaW6 / spAlphaW4: BC3 alpha palette entries 2.. of the 6-step mode (a0 > a1) and of the 4-step mode as
// (a0 * (1024 - w) + a1 * w + bias) >> 10. Fitted, not derived: the smallest fixed-point form that every (index, a0, a1) of the
// capture's readback of this texture follows (6634 distinct triples; the format's nominal k/7 and k/5 differ from the GPU's
// result by up to 6/255). Good for reproducing that picture; not a general BC3 decoder.
var (
	spAlphaW6 = [6][2]int{{144, 488}, {289, 518}, {446, 504}, {578, 518}, {735, 504}, {879, 488}}
	spAlphaW4 = [4][2]int{{192, 512}, {385, 514}, {639, 540}, {832, 480}}
)

// spDecodeMip decodes one mip of a DXT1 / DXT5 DDS (no cube, no DX10 header) to RGBA8 the way the GPU of the capture did
// (D3D11 readback of the BC1 / BC3 texture, NVIDIA): the committed PNGs of the engine are reproduced value for value.
// Colour: end points r, b = 5 bits * 22 * 3 / 8, g = 6 bits replicated; the two inner colours r, b = (2 c0 + c1) * 22 / 8 on
// the 5-bit values, g = (256 g0 + d / 4 + 128 + 80 d) / 256 with d = g1 - g0 on the 8-bit values. Alpha: spAlphaW.
// DXT1 blocks with c0 <= c1 (3-colour mode: mean + transparent black) are refused: the two textures have none, so that mode
// was never compared with the capture.
func spDecodeMip(dds []byte, mip int) (*rgbaImage, error) {
	if len(dds) < 128 || string(dds[:4]) != "DDS " {
		return nil, fmt.Errorf("not a DDS")
	}
	le := binary.LittleEndian
	h, w, mips, cc := int(le.Uint32(dds[12:])), int(le.Uint32(dds[16:])), int(le.Uint32(dds[28:])), string(dds[84:88])
	blk := 8
	switch cc {
	case "DXT1":
	case "DXT5":
		blk = 16
	default:
		return nil, fmt.Errorf("fourCC %q, expected DXT1 or DXT5", cc)
	}
	if w <= 0 || h <= 0 || w > 8192 || h > 8192 || mip < 0 || mip >= max(1, mips) {
		return nil, fmt.Errorf("unexpected header (%dx%d, %d mips, mip %d asked)", w, h, mips, mip)
	}
	off := 128
	for m := 0; m < mip; m++ {
		off += max(1, (w>>m+3)/4) * max(1, (h>>m+3)/4) * blk
	}
	w, h = max(1, w>>mip), max(1, h>>mip)
	bw, bh := (w+3)/4, (h+3)/4
	if len(dds) < off+bw*bh*blk {
		return nil, fmt.Errorf("file too short for mip %d", mip)
	}
	img := &rgbaImage{w, h, make([]byte, w*h*4)}
	for by := 0; by < bh; by++ {
		for bx := 0; bx < bw; bx++ {
			p := off + (by*bw+bx)*blk
			al := [8]int{255, 255, 255, 255, 255, 255, 255, 255}
			var abits uint64
			if blk == 16 {
				a0, a1 := int(dds[p]), int(dds[p+1])
				al[0], al[1] = a0, a1
				if a0 > a1 {
					for i, wt := range spAlphaW6 {
						al[i+2] = (a0*(1024-wt[0]) + a1*wt[0] + wt[1]) >> 10
					}
				} else {
					for i, wt := range spAlphaW4 {
						al[i+2] = (a0*(1024-wt[0]) + a1*wt[0] + wt[1]) >> 10
					}
					al[6], al[7] = 0, 255
				}
				for i := 0; i < 6; i++ {
					abits |= uint64(dds[p+2+i]) << (8 * i)
				}
				p += 8
			}
			v0, v1 := int(le.Uint16(dds[p:])), int(le.Uint16(dds[p+2:]))
			if blk == 8 && v0 <= v1 {
				return nil, fmt.Errorf("DXT1 block in 3-colour mode (not supported)")
			}
			var pal [4][3]int
			for k, sh := range [3]int{11, 5, 0} {
				if k == 1 { // green, 6 bits
					g0, g1 := v0>>5&63, v1>>5&63
					g0, g1 = g0<<2|g0>>4, g1<<2|g1>>4
					mix := func(a, b int) int { d := b - a; return (256*a + d>>2 + 128 + d*80) / 256 }
					pal[0][k], pal[1][k], pal[2][k], pal[3][k] = g0, g1, mix(g0, g1), mix(g1, g0)
					continue
				}
				c0, c1 := v0>>sh&31, v1>>sh&31
				pal[0][k], pal[1][k], pal[2][k], pal[3][k] = 3*c0*22/8, 3*c1*22/8, (2*c0+c1)*22/8, (2*c1+c0)*22/8
			}
			bits := le.Uint32(dds[p+4:])
			for py := 0; py < 4; py++ {
				for px := 0; px < 4; px++ {
					x, y := bx*4+px, by*4+py
					if x >= w || y >= h {
						continue
					}
					i := py*4 + px
					c, a := pal[(bits>>(2*i))&3], al[0]
					if blk == 16 {
						a = al[(abits>>(3*i))&7]
					}
					d := (y*w + x) * 4
					img.pix[d], img.pix[d+1], img.pix[d+2], img.pix[d+3] = byte(c[0]), byte(c[1]), byte(c[2]), byte(a)
				}
			}
		}
	}
	return img, nil
}

func spRun(args []string) error {
	a, err := maParse("sky-cloud-planes", args)
	if err != nil {
		return err
	}
	if a.mapID != "arica" {
		return fmt.Errorf("sky-cloud-planes: only arica")
	}
	root := filepath.Join(a.data, "fe", "arica")
	buf, err := os.ReadFile(filepath.Join(root, "materials.json"))
	if err != nil {
		return fmt.Errorf("sky-cloud-planes: %v", err)
	}
	var mats struct {
		Shaders map[string]struct {
			Tex map[string]struct {
				Path string `json:"path"`
			} `json:"textures_by_register"`
		} `json:"shaders"`
	}
	if err := json.Unmarshal(buf, &mats); err != nil {
		return fmt.Errorf("sky-cloud-planes: materials.json: %v", err)
	}
	sh, ok := mats.Shaders[spShaderKey]
	if !ok {
		return fmt.Errorf("sky-cloud-planes: materials.json has no shader %s", spShaderKey)
	}
	var files []maFile
	for _, pl := range spPlanes {
		rel := sh.Tex[pl.reg].Path
		if rel == "" {
			return fmt.Errorf("sky-cloud-planes: shader %s has no texture in register %s", spShaderKey, pl.reg)
		}
		dds, err := maReadSrc(root, maSrc{rel: "textures/" + rel + ".dds"})
		if err != nil {
			return fmt.Errorf("sky-cloud-planes: %v", err)
		}
		if len(dds) < 128 || string(dds[84:88]) != pl.fourCC {
			return fmt.Errorf("sky-cloud-planes: %s: expected a %s DDS", rel, pl.fourCC)
		}
		img, err := spDecodeMip(dds, spMip)
		if err != nil {
			return fmt.Errorf("sky-cloud-planes: %s: %v", rel, err)
		}
		files = append(files, maFile{pl.out, encodePng(img.w, img.h, img.pix)})
	}
	return maEmit("sky-cloud-planes", a, files)
}

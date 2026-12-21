package main

// bc2export awardart: the award pictures of the original game as a small PNG pack, data/common/awards/.
// Source: ondemand_awards-00.fbrb of Dist/win32/async (889 entries) and Package/async (DLC subset: big / thumbs of dp / di).
// These archives are in no level chain, so the level-driven steps never see them. Every entry is an ITexture (DXT5, 1 mip) with a
// 64-byte "RES\x02ITexture" wrapper in front of the normal 0x5C header: stripped here, then itexture.ReadHeader + a plain BC3 decode.
// Output: {pins,insignias,stars,ranks,thumbs/{pins,insignias}} (big/ only with --big)/<lowercase stem>.png and misc/<stem>.png for the root files
// (token, popup_*, dt1-3, gradient), plus the unlock pictures {weapons,items}/size1/<name> and specializations/<spec_*>/size1/<name>
// (weapons / items / specializations at size1 only: the picture of an unlocked item). manifest.json is keyed by the lower-case game path stem (awards/images/pins/p01), the same
// string the client gets from MP_Awards ImageName.toLowerCase(); no hashes. Weapon size2/3, vehicle / level / loadscreen pictures of the
// same archive are counted, not written. Which picture belongs to which award is game data (MP_Awards), not decided here.

import (
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"bc2export/internal/fbrb"
	"bc2export/internal/itexture"
)

func init() { registerPort("awardart", runAwardArt) }

const awardWrapper = 64

// awardArchives: Dist first, Package adds what is missing (relative to the game folder).
var awardArchives = []string{
	"Dist/win32/async/ondemand_awards-00.fbrb",
	"Package/async/ondemand_awards-00.fbrb",
}

// awardOut maps a lower-case stem (awards/images/...) to its family and the output file below common/awards/ ("" = not exported).
func awardOut(stem string, big bool) (family, file string) {
	rest, ok := strings.CutPrefix(stem, "awards/images/")
	if !ok {
		return "", ""
	}
	parts := strings.Split(rest, "/")
	if parts[0] == "big" && !big {
		return "other:big", ""
	}
	switch parts[0] {
	case "pins", "insignias", "stars", "ranks", "big":
		if len(parts) == 2 {
			return parts[0], rest + ".png"
		}
	case "thumbs":
		if len(parts) == 3 {
			return "thumbs", rest + ".png"
		}
	case "weapons", "items":
		// unlock pictures: only size1 (the picture of an unlocked item: hudConfig Collectibles.Weapons[].Texture)
		if len(parts) == 3 && parts[1] == "size1" {
			return parts[0], rest + ".png"
		}
	case "specializations":
		if len(parts) == 4 && parts[2] == "size1" {
			return parts[0], rest + ".png"
		}
	default:
		if len(parts) == 1 {
			return "misc", "misc/" + rest + ".png"
		}
	}
	return "other:" + parts[0], ""
}

// decodeBC3 decodes a DXT5 image (4x4 blocks of 16 bytes: 8 alpha bytes, then a BC1 colour half) to straight RGBA8, row 0 on top.
// Standard decode: 565 end points expanded by bit replication, 4-colour mode always (as D3D does for BC3), 8-value alpha ramp.
func decodeBC3(data []byte, w, h int) ([]byte, error) {
	bw, bh := (w+3)/4, (h+3)/4
	if w <= 0 || h <= 0 || len(data) < bw*bh*16 {
		return nil, fmt.Errorf("BC3 %dx%d: %d bytes", w, h, len(data))
	}
	out := make([]byte, w*h*4)
	le := binary.LittleEndian
	for by := 0; by < bh; by++ {
		for bx := 0; bx < bw; bx++ {
			p := (by*bw + bx) * 16
			a0, a1 := int(data[p]), int(data[p+1])
			var al [8]int
			al[0], al[1] = a0, a1
			if a0 > a1 {
				for i := 1; i <= 6; i++ {
					al[1+i] = ((7-i)*a0 + i*a1 + 3) / 7
				}
			} else {
				for i := 1; i <= 4; i++ {
					al[1+i] = ((5-i)*a0 + i*a1 + 2) / 5
				}
				al[6], al[7] = 0, 255
			}
			var abits uint64
			for i := 0; i < 6; i++ {
				abits |= uint64(data[p+2+i]) << (8 * i)
			}
			c0, c1 := int(le.Uint16(data[p+8:])), int(le.Uint16(data[p+10:]))
			exp := func(c int) [3]int {
				r, g, b := c>>11&31, c>>5&63, c&31
				return [3]int{r<<3 | r>>2, g<<2 | g>>4, b<<3 | b>>2}
			}
			var pal [4][3]int
			pal[0], pal[1] = exp(c0), exp(c1)
			for k := 0; k < 3; k++ {
				pal[2][k] = (2*pal[0][k] + pal[1][k]) / 3
				pal[3][k] = (pal[0][k] + 2*pal[1][k]) / 3
			}
			bits := le.Uint32(data[p+12:])
			for i := 0; i < 16; i++ {
				x, y := bx*4+i%4, by*4+i/4
				if x >= w || y >= h {
					continue
				}
				c := pal[bits>>(2*i)&3]
				d := (y*w + x) * 4
				out[d], out[d+1], out[d+2], out[d+3] = byte(c[0]), byte(c[1]), byte(c[2]), byte(al[abits>>(3*i)&7])
			}
		}
	}
	return out, nil
}

func runAwardArt(args []string) error {
	fs := flag.NewFlagSet("awardart", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	fs.String("map", "arica", "ignored (the archives are level independent)")
	out := fs.String("out", "", "data root (receives common/awards/)")
	big := fs.Bool("big", false, "also write the 512 px big/ family (off: 128 px is enough)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("awardart: --out <data root> is required")
	}
	start := time.Now()
	root := filepath.Join(*out, "common", "awards")
	// clear the folder but keep ranks-sb.* (written by the scoreboard-ranks pack, scoreboardranks.go)
	if ents, err := os.ReadDir(root); err == nil {
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), "ranks-sb.") {
				continue
			}
			if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
				return err
			}
		}
	}
	seen := map[string]bool{}
	skipped := map[string]int{}
	counts := map[string]int{}
	m := om()
	total, files := 0, 0
	type pic struct {
		stem string
		rec  *omap
	}
	var pics []pic
	for _, rel := range awardArchives {
		a, err := fbrb.Open(filepath.Join(*game, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		pl, err := a.OpenPayload()
		if err != nil {
			return err
		}
		added := 0
		for i := range a.Entries {
			e := &a.Entries[i]
			if !e.Live() || e.Type != "ITexture" {
				continue
			}
			stem := strings.TrimSuffix(strings.ToLower(e.Name), ".res")
			if seen[stem] {
				continue
			}
			seen[stem] = true
			family, file := awardOut(stem, *big)
			if file == "" {
				if family != "" {
					skipped[strings.TrimPrefix(family, "other:")]++
				}
				continue
			}
			png, w, h, err := awardPNG(pl, e)
			if err != nil {
				pl.Close()
				return fmt.Errorf("%s: %s: %w", rel, e.Name, err)
			}
			dst := filepath.Join(root, filepath.FromSlash(file))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				pl.Close()
				return err
			}
			if err := os.WriteFile(dst, png, 0o644); err != nil {
				pl.Close()
				return err
			}
			pics = append(pics, pic{stem, om("file", file, "w", w, "h", h, "source", rel, "entry", e.Name)})
			counts[family]++
			total += len(png)
			files++
			added++
		}
		pl.Close()
		fmt.Printf("awardart: %s: %d entries, %d pictures taken\n", rel, len(a.Entries), added)
	}
	sort.Slice(pics, func(i, j int) bool { return pics[i].stem < pics[j].stem })
	for _, p := range pics {
		m.set(p.stem, p.rec)
	}
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), []byte(jsStringify(m, 1)+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("awardart: by family:%s\n", countList(counts))
	fmt.Printf("awardart: not exported (other families):%s\n", countList(skipped))
	fmt.Printf("awardart: %d files, %d PNG bytes, %.1fs -> %s\n", files, total, time.Since(start).Seconds(), root)
	return nil
}

func countList(m map[string]int) string {
	k := make([]string, 0, len(m))
	for f := range m {
		k = append(k, f)
	}
	sort.Strings(k)
	var b strings.Builder
	for _, f := range k {
		fmt.Fprintf(&b, " %s=%d", f, m[f])
	}
	return b.String()
}

// awardPNG reads one wrapped DXT5 ITexture entry and returns it as a PNG.
func awardPNG(pl *fbrb.Payload, e *fbrb.Entry) (png []byte, w, h int, err error) {
	raw, err := pl.Read(e)
	if err != nil {
		return nil, 0, 0, err
	}
	if len(raw) < awardWrapper || string(raw[:3]) != "RES" || string(raw[4:12]) != "ITexture" {
		return nil, 0, 0, fmt.Errorf("no RES wrapper")
	}
	tex := raw[awardWrapper:]
	in, err := itexture.ReadHeader(tex)
	if err != nil {
		return nil, 0, 0, err
	}
	if in.Format != 2 || in.Faces != 1 || len(in.MipSizes) == 0 || len(tex) < itexture.HeaderSize+in.MipSizes[0] {
		return nil, 0, 0, fmt.Errorf("format %d, faces %d: expected one DXT5 face", in.Format, in.Faces)
	}
	rgba, err := decodeBC3(tex[itexture.HeaderSize:], in.Width, in.Height)
	if err != nil {
		return nil, 0, 0, err
	}
	return encodePng(in.Width, in.Height, rgba), in.Width, in.Height, nil
}

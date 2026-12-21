package main

// bc2export audio --only scoreboard-ranks: data/common/awards/ranks-sb.png (+ ranks-sb.json), the small rank sprites of the original
// end-of-round scoreboard (Menu/eor_scoreboard, atlas Menu/eor_scoreboard_textures_Win32). Source report: docs/reports/bc2-award-rank-art-2026-11-24.md
// section 4. The Apt clip that holds the rank frames (labels rank_1..rank_50, rank_101 = skull) shows one 23x23 shape per frame; that
// shape's textured geometry record names the atlas image id (UITextureAtlasInfo.TextureFile), atlas_meta gives its pixel rect.
// Everything is joined by game keys (frame label -> image id), never by a hash. Output: one strip of 51 cells of 23x23, cell 0 = rank_101
// (the skull, shown for rank 0 [P]), cell n = rank_n (n = 1..50); straight alpha RGBA.
// It lives next to the awardart files but is written by this pack (awardart keeps ranks-sb.* when it clears the folder).

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	sbRankCell  = 23
	sbRankCells = 51
)

func init() {
	registerAudioPack(audioPack{name: "scoreboard-ranks", dir: "common/awards", build: buildScoreboardRanks})
}

func sbLabel(cell int) string {
	if cell == 0 {
		return "rank_101"
	}
	return "rank_" + strconv.Itoa(cell)
}

// sbRankImages reads the Apt movie: the sprite that has a frame labelled rank_101 -> label -> the image id of the textured shape the
// frame places. Index 0 = rank_101, index n = rank_n.
func sbRankImages(a *aptFile) (ids [sbRankCells]int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("eor_scoreBoard.apt: %v", r)
		}
	}()
	want := map[string]int{}
	for n := 0; n < sbRankCells; n++ {
		want[sbLabel(n)] = n
	}
	for i := range ids {
		ids[i] = -1
	}
	for id := 1; id < a.charCount; id++ {
		c := a.char(id)
		if c == nil || !c.hasFrames {
			continue
		}
		fr := a.frames(id)
		found := false
		for _, f := range fr {
			for _, it := range f.items {
				if it.typ == "label" && it.name == "rank_101" {
					found = true
				}
			}
		}
		if !found {
			continue
		}
		for _, f := range fr {
			label := ""
			for _, it := range f.items {
				if it.typ == "label" {
					label = it.name
				}
			}
			cell, ok := want[label]
			if !ok {
				continue
			}
			for _, it := range f.items {
				if it.typ == "place" && it.hasChar {
					if t := kcShapeTexture(a, it.character); t >= 0 && ids[cell] < 0 {
						ids[cell] = t
					}
				}
			}
		}
		for n, t := range ids {
			if t < 0 {
				return ids, fmt.Errorf("frame label %s: no textured shape", sbLabel(n))
			}
		}
		return ids, nil
	}
	return ids, fmt.Errorf("no sprite has a frame labelled rank_101")
}

// cutRankStrip copies the 23x23 rects of ids (cell order) from img into one strip. A premultiplied-looking atlas (every partial-alpha
// pixel has max(rgb) <= alpha + 2) is converted to straight alpha; the kind found is returned.
func cutRankStrip(img *rgbaImage, rects map[int][4]int, ids []int) (strip *rgbaImage, kind string, err error) {
	strip = &rgbaImage{w: sbRankCell * len(ids), h: sbRankCell, pix: make([]byte, sbRankCell*len(ids)*sbRankCell*4)}
	pre, straight := 0, 0
	for ci, id := range ids {
		r, ok := rects[id]
		if !ok {
			return nil, "", fmt.Errorf("image %d not in atlas_meta", id)
		}
		if r[2] != sbRankCell || r[3] != sbRankCell || r[0] < 0 || r[1] < 0 || r[0]+r[2] > img.w || r[1]+r[3] > img.h {
			return nil, "", fmt.Errorf("image %d: rect %v is not a 23x23 cell inside the %dx%d atlas", id, r, img.w, img.h)
		}
		visible := 0
		for y := 0; y < sbRankCell; y++ {
			for x := 0; x < sbRankCell; x++ {
				s := ((r[1]+y)*img.w + r[0] + x) * 4
				d := (y*strip.w + ci*sbRankCell + x) * 4
				copy(strip.pix[d:d+4], img.pix[s:s+4])
				al := int(img.pix[s+3])
				if al > 0 {
					visible++
				}
				if al == 0 || al == 255 {
					continue
				}
				if max(int(img.pix[s]), int(img.pix[s+1]), int(img.pix[s+2])) <= al+2 {
					pre++
				} else {
					straight++
				}
			}
		}
		if visible == 0 {
			return nil, "", fmt.Errorf("image %d: cell %d is fully transparent", id, ci)
		}
	}
	kind = "mixed"
	switch {
	case pre+straight == 0:
		kind = "unknown"
	case pre >= 9*straight:
		kind = "premultiplied"
	case straight >= 9*pre:
		kind = "straight"
	}
	if kind == "premultiplied" {
		for o := 0; o < len(strip.pix); o += 4 {
			if al := int(strip.pix[o+3]); al > 0 && al < 255 {
				for k := 0; k < 3; k++ {
					strip.pix[o+k] = byte(min(255, (int(strip.pix[o+k])*255+al/2)/al))
				}
			}
		}
	}
	return strip, kind, nil
}

func buildScoreboardRanks(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	dds, e := a.texDDS("Menu/eor_scoreboard_textures_Win32/atlas0")
	if e != nil {
		return nil, e
	}
	_, mdoc, e := a.dbxFile("Menu/eor_scoreboard_textures_Win32/atlas_meta.dbx")
	if e != nil {
		return nil, e
	}
	swfRec := a.sc.store.index["menu/eor_scoreboard.res"]
	if swfRec == nil {
		return nil, fmt.Errorf("source misc/swf/Menu/eor_scoreboard: missing")
	}
	swf, e := swfRec.read()
	if e != nil {
		return nil, e
	}
	parts, e := bigfFiles(swf)
	if e != nil {
		return nil, e
	}
	var aptB, geoB []byte
	for k, v := range parts {
		switch strings.ToLower(k) {
		case "eor_scoreboard.apt":
			aptB = v
		case "eor_scoreboard.geo":
			geoB = v
		}
	}
	if aptB == nil || geoB == nil {
		return nil, fmt.Errorf("source eor_scoreBoard.apt / .geo: missing in the SWF")
	}
	img, e := decodeDxt5(dds)
	if e != nil {
		return nil, fmt.Errorf("eor_scoreboard atlas: %v", e)
	}
	rects := scAtlasRects(mdoc, img.w, img.h) // TextureWidth / TextureHeight of atlas_meta are 0: the DDS size scales the UVs
	idArr, e := sbRankImages(newApt(aptB, geoB))
	if e != nil {
		return nil, e
	}
	ids := idArr[:]
	strip, kind, e := cutRankStrip(img, rects, ids)
	if e != nil {
		return nil, e
	}
	cells := om()
	for ci, id := range ids {
		r := rects[id]
		cells.set(strconv.Itoa(ci), om("label", sbLabel(ci), "image", id, "rect", []any{r[0], r[1], r[2], r[3]}))
	}
	manifest := om("version", 1, "image", "ranks-sb.png", "cell", sbRankCell, "cells", sbRankCells, "width", strip.w, "height", strip.h,
		"alpha", "straight", "sourceAlpha", kind,
		"note", "cell 0 = frame rank_101 (skull, used for rank 0 (inferred)); cell n = frame rank_n, n = 1..50 (frame labels of the rank clip in Menu/eor_scoreboard, its shape -> UITextureAtlasInfo.TextureFile)",
		"atlas", "Menu/eor_scoreboard_textures_Win32/atlas0 (DXT5)", "meta", "Menu/eor_scoreboard_textures_Win32/atlas_meta.dbx",
		"apt", "Menu/eor_scoreboard/eor_scoreBoard.apt + .geo", "regenerate", "bc2export audio --only scoreboard-ranks", "cellsDetail", cells)
	dir := audioDir("scoreboard-ranks")
	return []audioFile{{dir + "/ranks-sb.png", encodePng(strip.w, strip.h, strip.pix)}, {dir + "/ranks-sb.json", []byte(jsStringify(manifest, 1) + "\n")}}, nil
}

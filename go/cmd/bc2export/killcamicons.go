package main

// The killcam-icons pack: data/common/killcam/{killcam-atlas.png, manifest.json, PROVENANCE.md}, served at /map/killcam/<name>.
// The texture atlas of the original killcam panel (Scaleform/Apt movie Menu/mp_killcam): kit icons (engineer / assault / medic / recon),
// the health cross, the NEMESIS stamp and two unplaced strips. Same pattern as hud-icons: the atlas comes from the game archives, the
// pixel rects from atlas_meta (UITextureAtlasInfo, TextureFile = image id), the names from the Apt movie (kit_icon frame labels,
// placements of sprite play_now_mc). The atlas is DXT5 (2048x64): decoded here and written as an RGBA PNG (straight alpha), so the
// client draws it with drawImage and has no DXT5 decoder. Which of our kits shows which frame is game code (client/killcam-icons.js).

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "killcam-icons", dir: "common/killcam", build: buildKillcamIcons})
}

// kcSources: the inputs, as paths of the old export tree (PROVENANCE rows).
var kcSources = []string{
	"textures/Menu/mp_killcam_textures_Win32/atlas0.dds",
	"dbx/Menu/mp_killcam_textures_Win32/atlas_meta.dbx.json",
	"misc/swf/Menu/mp_killcam/mp_killcam.apt",
	"misc/swf/Menu/mp_killcam/mp_killcam.geo",
}

// kcShapeTexture is the atlas image id of a shape's textured geometry record (kind 5), -1 when it has none.
func kcShapeTexture(a *aptFile, shape int) int {
	c := a.char(shape)
	if c == nil || c.typ != 1 {
		return -1
	}
	for _, r := range a.geometry(shape) {
		if r.kind == 5 {
			return r.texture
		}
	}
	return -1
}

// kcSpriteTexture: the image of the first textured shape placed in frame 0 of a sprite (one level deep), -1 when none.
func kcSpriteTexture(a *aptFile, sprite int) int {
	fr := a.frames(sprite)
	if len(fr) == 0 {
		return -1
	}
	for _, it := range fr[0].items {
		if it.typ == "place" && it.hasChar {
			if t := kcShapeTexture(a, it.character); t >= 0 {
				return t
			}
		}
	}
	return -1
}

// kcNames reads the names of the atlas images from the movie: the sprite that places `kit_icon` (play_now_mc) gives
// kit_icon -> its frame labels -> shape -> image, the textured shape placed directly in that sprite = the health picture
// (unnamed, between health_text's column edges), nemsis_mc -> its shape -> the stamp.
func kcNames(a *aptFile) (kits *omap, health, nemesis int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("mp_killcam.apt: %v", r)
		}
	}()
	health, nemesis = -1, -1
	for id := 1; id < a.charCount; id++ {
		c := a.char(id)
		if c == nil || !c.hasFrames {
			continue
		}
		fr := a.frames(id)
		if len(fr) == 0 {
			continue
		}
		var kitSprite, nemSprite = -1, -1
		var direct []int
		for _, it := range fr[0].items {
			if it.typ != "place" || !it.hasChar {
				continue
			}
			switch {
			case it.hasName && it.name == "kit_icon":
				kitSprite = it.character
			case it.hasName && it.name == "nemsis_mc":
				nemSprite = it.character
			case !it.hasName:
				if t := kcShapeTexture(a, it.character); t >= 0 {
					direct = append(direct, t)
				}
			}
		}
		if kitSprite < 0 {
			continue
		}
		kits = om()
		label := ""
		for _, f := range a.frames(kitSprite) {
			for _, it := range f.items {
				if it.typ == "label" {
					label = it.name
				}
			}
			for _, it := range f.items {
				if it.typ == "place" && it.hasChar && label != "" {
					if t := kcShapeTexture(a, it.character); t >= 0 && !kits.has(label) {
						kits.set(label, t)
					}
				}
			}
		}
		if len(direct) != 1 {
			return nil, -1, -1, fmt.Errorf("sprite %d places %d textured shapes directly, expected 1 (the health picture)", id, len(direct))
		}
		health = direct[0]
		if nemSprite >= 0 {
			nemesis = kcSpriteTexture(a, nemSprite)
		}
		return kits, health, nemesis, nil
	}
	return nil, -1, -1, fmt.Errorf("no sprite places kit_icon")
}

func buildKillcamIcons(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	type kcRead struct {
		bytes int
		sha   string
	}
	read := map[string]kcRead{}
	note := func(path string, data []byte) { read[path] = kcRead{len(data), sha256Hex(data)} }
	dds, e := a.texDDS("Menu/mp_killcam_textures_Win32/atlas0")
	if e != nil {
		return nil, e
	}
	note(kcSources[0], dds)
	mjs, mdoc, e := a.dbxFile("Menu/mp_killcam_textures_Win32/atlas_meta.dbx")
	if e != nil {
		return nil, e
	}
	note(kcSources[1], mjs)
	swfRec := a.sc.store.index["menu/mp_killcam.res"]
	if swfRec == nil {
		return nil, fmt.Errorf("source misc/swf/Menu/mp_killcam: missing")
	}
	swf, e := swfRec.read()
	if e != nil {
		return nil, e
	}
	parts, e := bigfFiles(swf)
	if e != nil {
		return nil, e
	}
	aptB, geoB := parts["mp_killcam.apt"], parts["mp_killcam.geo"]
	if aptB == nil || geoB == nil {
		return nil, fmt.Errorf("source misc/swf/Menu/mp_killcam/mp_killcam.apt / .geo: missing in the SWF")
	}
	note(kcSources[2], aptB)
	note(kcSources[3], geoB)

	img, e := decodeDxt5(dds)
	if e != nil {
		return nil, fmt.Errorf("killcam atlas: %v", e)
	}
	rects := scAtlasRects(mdoc, img.w, img.h) // TextureWidth / TextureHeight of atlas_meta are 0: the DDS size scales the UVs
	if len(rects) == 0 {
		return nil, fmt.Errorf("atlas_meta: no UITextureAtlasInfo")
	}
	kits, health, nemesis, e := kcNames(newApt(aptB, geoB))
	if e != nil {
		return nil, e
	}
	kitImage := func(k string) int { v, _ := kits.get(k); return v.(int) }
	for _, k := range kits.keys {
		if _, ok := rects[kitImage(k)]; !ok {
			return nil, fmt.Errorf("kit frame %s: image %d not in atlas_meta", k, kitImage(k))
		}
	}
	if len(kits.keys) == 0 {
		return nil, fmt.Errorf("kit_icon has no labelled textured frames")
	}
	if _, ok := rects[health]; !ok {
		return nil, fmt.Errorf("health picture: image %d not in atlas_meta", health)
	}

	// alpha convention over the icon rects (kits + health; the black strips look premultiplied whatever they are), as hud-icons;
	// a premultiplied-looking atlas is converted to straight alpha for the PNG
	pre, straight := 0, 0
	iconIDs := []int{health}
	for _, k := range kits.keys {
		iconIDs = append(iconIDs, kitImage(k))
	}
	for _, id := range iconIDs {
		r := rects[id]
		for j := r[1]; j < r[1]+r[3]; j++ {
			for i := r[0]; i < r[0]+r[2]; i++ {
				o := (j*img.w + i) * 4
				al := int(img.pix[o+3])
				if al == 0 || al == 255 {
					continue
				}
				if max(int(img.pix[o]), int(img.pix[o+1]), int(img.pix[o+2])) <= al+2 {
					pre++
				} else {
					straight++
				}
			}
		}
	}
	kind := "mixed"
	switch {
	case pre+straight == 0:
		kind = "unknown"
	case pre >= 9*straight:
		kind = "premultiplied"
	case straight >= 9*pre:
		kind = "straight"
	}
	if kind == "premultiplied" {
		for o := 0; o < len(img.pix); o += 4 {
			if al := int(img.pix[o+3]); al > 0 && al < 255 {
				for k := 0; k < 3; k++ {
					img.pix[o+k] = byte(min(255, (int(img.pix[o+k])*255+al/2)/al))
				}
			}
		}
	}
	png := encodePng(img.w, img.h, img.pix)

	ids := make([]int, 0, len(rects))
	for id := range rects {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	images := om()
	for _, id := range ids {
		r := rects[id]
		images.set(strconv.Itoa(id), []any{r[0], r[1], r[2], r[3]})
	}
	names := om("health", health)
	if nemesis >= 0 {
		names.set("nemesis", nemesis)
	}
	var fileRows []any
	var rows []string
	for _, p := range kcSources {
		q := read[p]
		name := p[strings.LastIndex(p, "/")+1:]
		fileRows = append(fileRows, om("name", name, "bytes", q.bytes, "sha256", q.sha, "source", "EXP/"+p))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | EXP/%s |", name, q.bytes, q.sha, p))
	}
	manifest := []byte(jsStringify(om("version", 1, "image", "killcam-atlas.png", "width", img.w, "height", img.h, "alpha", "straight", "sourceAlpha", kind,
		"images", images, "kits", kits, "named", names, "files", fileRows), 1) + "\n")
	var kitLines []string
	for _, k := range kits.keys {
		kitLines = append(kitLines, fmt.Sprintf("%s = %d", k, kitImage(k)))
	}
	prov := bt(fmt.Sprintf(`# data/common/killcam provenance

Generated by §bc2export audio --only killcam-icons§ (bc2-exporter, killcamicons.go; deterministic, no timestamps). Derived data for the killcam panel (client/killcam-view.js via client/killcam-icons.js). Served at §/map/killcam/<name>§.
Sources: the game archives (EXP/<path> below = the path of the same file in the export tree); sizes and hashes are measured in this run, nothing is compared with a pin.

- §killcam-atlas.png§: Menu/mp_killcam_textures_Win32/atlas0 (%dx%d DXT5, 1 mip) decoded to RGBA8. Partial-alpha pixels inside the kit and health rects: %d premultiplied-looking, %d straight-looking => source %s; the PNG is drawn as straight alpha%s (P: the dark outline pixels count as premultiplied-looking by this test; the white bodies read straight, and the straight decode looks right on the panel grey).
- §manifest.json§: §images§ = atlas image id (UITextureAtlasInfo.TextureFile) -> [x, y, w, h] pixels (%d images; UV x DDS size, exact integers, a fractional edge fails the build);
  §kits§ = kit_icon frame label -> image id (frame labels of the sprite placed as kit_icon, its shape's textured record): %s;
  §named§ = health [C image of the only textured shape placed directly in play_now_mc, inside the HEALTH column; P: that it is the health picture, it is unnamed] and nemesis (the shape of nemsis_mc).
- Not placed on any timeline (ActionScript may attach them) (unverified): the dark grunge strip and the 3 px line (the two widest images). The light value fills of the movie are flat colours (white alpha 0.4 / 0.6), no texture .
- Not in this atlas: the rank picture (star_img is a white 150x150 placeholder filled at run time ; rank emblems / weapon stars are in Menu/ranktextures_shared_textures_Win32, what feeds star_img is (unverified)); the UI font (TextManagerComponent names Eurostile LT Std with no glyphs ).

| file | bytes | sha256 | source |
|---|---|---|---|
%s
`, img.w, img.h, pre, straight, kind, map[bool]string{true: " (converted)", false: " (bytes unchanged)"}[kind == "premultiplied"], len(ids), strings.Join(kitLines, ", "), strings.Join(rows, "\n")))
	dir := audioDir("killcam-icons")
	return []audioFile{{dir + "/killcam-atlas.png", png}, {dir + "/manifest.json", manifest}, {dir + "/PROVENANCE.md", []byte(prov)}}, nil
}

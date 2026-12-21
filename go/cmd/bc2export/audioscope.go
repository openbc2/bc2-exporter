package main

// The scope pack (port of scripts/build-scope-reticles.js): data/common/scope/{reticles.json, redpoint.png,
// rpg7-glyphs.png, sniper-glyphs.png, launcher-glyphs.png, crosshair-glyphs.png, PROVENANCE.md} + common/PROVENANCE-scope.md.
// The full-screen scope pictures of the original: every reticle kind is decoded from the Apt clips (hud_crosshair.apt / .geo) of the
// SwfMovie resource Menu/hud_crosshair (BIGF split in memory) with the atlas0 glyph cuts and the blur.dds feather ramp, all from the
// game archives, verified against the pins of the JS builder.
// PNG files: the pixels equal the JS output, the deflate stream (Go zlib level 9 vs Node zlib level 9) may differ byte-wise.

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "scope", dir: "common/scope", build: buildScope, extra: []string{"common/PROVENANCE-scope.md"}})
}

// ---- Apt reader (scripts/lib/apt-reader.js)

const aptSig = 0x09876543

type aptFile struct {
	d, geo                       []byte
	movie, frameCount, framesPtr int
	charCount, charsPtr          int
	width, height                int
	geoIndex                     map[int][2]int
	chars                        map[int]*aptChar
}

type aptChar struct {
	id, offset, typ int
	kind            string
	frameCount      int
	framesPtr       int
	hasFrames       bool
}

type aptItem struct {
	typ                                   string
	name                                  string
	frame, depth, character               int
	matrix                                [6]float64
	color                                 uint32
	hasMatrix, hasColor, hasChar, hasName bool
}

type aptFrame struct {
	index int
	items []*aptItem
}

func newApt(apt, geo []byte) *aptFile {
	if len(apt) < 9 || string(apt[:9]) != "Apt Data:" {
		rkFail("not an Apt file")
	}
	a := &aptFile{d: apt, geo: geo, chars: map[int]*aptChar{}}
	a.movie = -1
	for o := 0; o+8 <= len(apt); o += 4 {
		if a.u32(o) == 9 && a.u32(o+4) == aptSig {
			a.movie = o
			break
		}
	}
	if a.movie < 0 {
		rkFail("no Movie character")
	}
	m := a.movie
	a.frameCount, a.framesPtr, a.charCount, a.charsPtr, a.width, a.height = a.u32(m+8), a.u32(m+12), a.u32(m+20), a.u32(m+24), a.u32(m+28), a.u32(m+32)
	return a
}

func (a *aptFile) u32(o int) int { return int(binary.LittleEndian.Uint32(a.d[o:])) }
func (a *aptFile) i32(o int) int { return int(int32(binary.LittleEndian.Uint32(a.d[o:]))) }
func (a *aptFile) f32(o int) float64 {
	return float64(math.Float32frombits(binary.LittleEndian.Uint32(a.d[o:])))
}
func (a *aptFile) str(o int) string {
	if o == 0 {
		return ""
	}
	e := bytes.IndexByte(a.d[o:], 0)
	return string(a.d[o : o+e])
}

var aptKinds = map[int]string{1: "shape", 5: "sprite", 7: "image"}

func (a *aptFile) char(id int) *aptChar {
	if c, ok := a.chars[id]; ok {
		return c
	}
	if id < 0 || id >= a.charCount {
		return nil
	}
	o := a.movie
	if id != 0 {
		o = a.u32(a.charsPtr + 4*id)
	}
	if o == 0 {
		return nil
	}
	t := a.u32(o)
	c := &aptChar{id: id, offset: o, typ: t, kind: aptKinds[t]}
	if t == 5 {
		c.frameCount, c.framesPtr, c.hasFrames = a.u32(o+8), a.u32(o+12), true
	}
	a.chars[id] = c
	return c
}

func (a *aptFile) item(o int) *aptItem {
	t := a.u32(o)
	switch t {
	case 2:
		return &aptItem{typ: "label", name: a.str(a.u32(o + 4)), frame: a.u32(o + 12)}
	case 3:
		flags := a.u32(o + 4)
		it := &aptItem{typ: "place", depth: a.i32(o + 8), character: a.i32(o + 12)}
		for i := range it.matrix {
			it.matrix[i] = a.f32(o + 16 + 4*i)
		}
		it.color = uint32(a.u32(o + 40))
		it.hasMatrix, it.hasColor, it.hasChar = flags&4 != 0, flags&8 != 0, flags&2 != 0
		if flags&0x20 != 0 {
			it.name, it.hasName = a.str(a.u32(o+52)), true
		}
		return it
	case 4:
		return &aptItem{typ: "remove", depth: a.i32(o + 4)}
	}
	return &aptItem{typ: "other"}
}

func (a *aptFile) frames(id int) []aptFrame {
	count, ptr := a.frameCount, a.framesPtr
	if id != 0 {
		c := a.char(id)
		if c == nil || !c.hasFrames {
			return nil
		}
		count, ptr = c.frameCount, c.framesPtr
	}
	var out []aptFrame
	for i := 0; i < count; i++ {
		n, p := a.u32(ptr+8*i), a.u32(ptr+8*i+4)
		f := aptFrame{index: i}
		for k := 0; k < n; k++ {
			f.items = append(f.items, a.item(a.u32(p+4*k)))
		}
		out = append(out, f)
	}
	return out
}

func (a *aptFile) labels() map[string]int {
	m := map[string]int{}
	for _, f := range a.frames(0) {
		for _, it := range f.items {
			if it.typ == "label" {
				m[it.name] = it.frame
			}
		}
	}
	return m
}

type aptRec struct {
	kind    int
	color   uint32
	tris    [][6]float64
	matrix  [16]float64
	texture int
}

func (a *aptFile) geometry(shapeID int) []aptRec {
	g := a.geo
	gu := func(o int) int { return int(binary.LittleEndian.Uint32(g[o:])) }
	gf := func(o int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(g[o:]))) }
	if a.geoIndex == nil {
		a.geoIndex = map[int][2]int{}
		cnt, tab := gu(0x18), gu(0x1c)
		for i := 0; i < cnt; i++ {
			a.geoIndex[gu(tab+12*i)] = [2]int{gu(tab + 12*i + 4), gu(tab + 12*i + 8)}
		}
	}
	e, ok := a.geoIndex[shapeID]
	if !ok {
		rkFail("no geometry for shape %d", shapeID)
	}
	var recs []aptRec
	for i := 0; i < e[0]; i++ {
		r := gu(e[1] + 4*i)
		rec := aptRec{kind: gu(r)}
		n, ptr := gu(r+4), gu(r+8)
		rec.color = uint32(gu(r + 12))
		if rec.kind == 1 || rec.kind == 5 {
			for t := 0; t < n; t++ {
				var tri [6]float64
				for k := range tri {
					tri[k] = gf(ptr + 24*t + 4*k)
				}
				rec.tris = append(rec.tris, tri)
			}
			if rec.kind == 5 {
				for k := range rec.matrix {
					rec.matrix[k] = gf(r + 16 + 4*k)
				}
				rec.texture = gu(r + 80)
			}
		}
		recs = append(recs, rec)
	}
	return recs
}

type m23 [6]float64

var aptIdent = m23{1, 0, 0, 1, 0, 0}

func aptMul(a, b m23) m23 {
	return m23{a[0]*b[0] + a[2]*b[1], a[1]*b[0] + a[3]*b[1], a[0]*b[2] + a[2]*b[3], a[1]*b[2] + a[3]*b[3],
		a[0]*b[4] + a[2]*b[5] + a[4], a[1]*b[4] + a[3]*b[5] + a[5]}
}

func aptApply(m m23, x, y float64) [2]float64 {
	return [2]float64{m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]}
}

func unpackColor(w uint32) [4]float64 {
	return [4]float64{float64((w>>16)&255) / 255, float64((w>>8)&255) / 255, float64(w&255) / 255, float64(w>>24) / 255}
}

type aptInst struct {
	path   []string
	shape  *aptChar
	matrix m23
	color  uint32
	tint   [4]float64
}

func (a *aptFile) flatten(id, frame int, matrix m23, path []string, depth, childFrame int, tint [4]float64) []aptInst {
	type placement struct {
		it     aptItem
		matrix m23
		color  uint32
	}
	list := map[int]*placement{}
	for _, f := range a.frames(id) {
		if f.index > frame {
			break
		}
		for _, it := range f.items {
			switch it.typ {
			case "remove":
				delete(list, it.depth)
			case "place":
				prev := list[it.depth]
				if it.hasChar {
					list[it.depth] = &placement{*it, it.matrix, it.color}
				} else if prev != nil {
					n := *prev
					if it.hasMatrix {
						n.matrix = it.matrix
					}
					if it.hasColor {
						n.color = it.color
					}
					list[it.depth] = &n
				}
			}
		}
	}
	var depths []int
	for d := range list {
		depths = append(depths, d)
	}
	sort.Ints(depths)
	var out []aptInst
	for _, d := range depths {
		p := list[d]
		c := a.char(p.it.character)
		if c == nil {
			continue
		}
		m := aptMul(matrix, p.matrix)
		name := fmt.Sprintf("#%d", p.it.character)
		if p.it.hasName && p.it.name != "" {
			name = p.it.name
		}
		where := append(append([]string(nil), path...), name)
		t := tint
		if p.it.hasColor {
			u := unpackColor(p.color)
			for i := range t {
				t[i] = u[i] * tint[i]
			}
		}
		switch {
		case c.kind == "shape":
			out = append(out, aptInst{where, c, m, p.color, t})
		case c.kind == "sprite" && depth < 12:
			out = append(out, a.flatten(p.it.character, childFrame, m, where, depth+1, childFrame, t)...)
		}
	}
	return out
}

// ---- decode

func r4(n float64) float64 { return math.Floor(n*1e4+0.5) / 1e4 }

type scGlyph struct {
	texture        int
	tint           [4]float64
	rect           [4]int
	orient         string
	sx, sy, dw, dh int
}

type scGlyphs struct {
	list []*scGlyph
	idx  map[string]*scGlyph
}

type scPrim struct {
	o   *omap
	key string // tex prims: glyph key
}

type scClip struct {
	prims     []scPrim
	character int
	instances int
}

func scCss(c [4]float64) string {
	return fmt.Sprintf("rgba(%d,%d,%d,%s)", int(math.Floor(c[0]*255+0.5)), int(math.Floor(c[1]*255+0.5)), int(math.Floor(c[2]*255+0.5)), jsNum(r4(c[3])))
}

func jsJoin(v [4]float64) string {
	p := make([]string, 4)
	for i := range v {
		p[i] = jsNum(v[i])
	}
	return strings.Join(p, ",")
}

func (a *aptFile) decodeClip(name string, rects map[int][4]int, glyphs *scGlyphs, childFrame int, rootPlacement bool) *scClip {
	label, ok := a.labels()[name]
	if !ok {
		rkFail("%s: no root frame label", name)
	}
	var place *aptItem
	for _, it := range a.frames(0)[label].items {
		if it.typ == "place" && it.hasChar {
			place = it
			break
		}
	}
	if place == nil {
		rkFail("%s: root frame places no character", name)
	}
	matrix := aptIdent
	if rootPlacement {
		matrix = m23{place.matrix[0], place.matrix[1], place.matrix[2], place.matrix[3], place.matrix[4] - float64(a.width)/2, place.matrix[5] - float64(a.height)/2}
	}
	insts := a.flatten(place.character, 0, matrix, nil, 0, childFrame, [4]float64{1, 1, 1, 1})
	clip := &scClip{character: place.character, instances: len(insts)}
	for _, inst := range insts {
		for _, rec := range a.geometry(inst.shape.id) {
			pts := make([][3][2]float64, len(rec.tris))
			x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
			area := 0.0
			for i, t := range rec.tris {
				for k := 0; k < 3; k++ {
					pts[i][k] = aptApply(inst.matrix, t[2*k], t[2*k+1])
					x0, x1 = math.Min(x0, pts[i][k][0]), math.Max(x1, pts[i][k][0])
					y0, y1 = math.Min(y0, pts[i][k][1]), math.Max(y1, pts[i][k][1])
				}
				p, q, r := pts[i][0], pts[i][1], pts[i][2]
				area += math.Abs((q[0]-p[0])*(r[1]-p[1])-(r[0]-p[0])*(q[1]-p[1])) / 2
			}
			isRect := math.Abs(area-(x1-x0)*(y1-y0)) <= 1e-3
			switch rec.kind {
			case 1:
				u := unpackColor(rec.color)
				var c [4]float64
				for i := range c {
					c[i] = u[i] * inst.tint[i]
				}
				black := c[0] == 0 && c[1] == 0 && c[2] == 0 && c[3] == 1
				var o *omap
				if isRect {
					o = om("shape", "rect", "x", r4(x0), "y", r4(y0), "w", r4(x1-x0), "h", r4(y1-y0))
				} else {
					tris := []any{}
					for _, p := range pts {
						tris = append(tris, []any{r4(p[0][0]), r4(p[0][1]), r4(p[1][0]), r4(p[1][1]), r4(p[2][0]), r4(p[2][1])})
					}
					o = om("shape", "poly", "tris", tris)
				}
				if !black {
					o.set("color", scCss(c))
				}
				clip.prims = append(clip.prims, scPrim{o: o})
			case 5:
				m := rec.matrix
				rc, ok := rects[rec.texture]
				if !ok || rc[2] == 0 {
					rkFail("%s: image %d is not in the atlas meta", name, rec.texture)
				}
				aw, ah := float64(rc[2]), float64(rc[3])
				corner := map[string][2]float64{}
				for t, tri := range rec.tris {
					for k := 0; k < 3; k++ {
						x, y := tri[2*k], tri[2*k+1]
						u, v := x*m[0]+y*m[4]+m[12], x*m[1]+y*m[5]+m[13]
						cu, cv := -1, -1
						if math.Abs(u) < 0.1 {
							cu = 0
						} else if math.Abs(u-aw) < 0.1 {
							cu = 1
						}
						if math.Abs(v) < 0.1 {
							cv = 0
						} else if math.Abs(v-ah) < 0.1 {
							cv = 1
						}
						if cu < 0 || cv < 0 {
							rkFail("%s: shape %d does not cover its whole atlas image (texel %s, %s)", name, inst.shape.id, jsNum(u), jsNum(v))
						}
						corner[fmt.Sprintf("%d%d", cu, cv)] = pts[t][k]
					}
				}
				if len(corner) != 4 {
					rkFail("%s: shape %d is not a quad", name, inst.shape.id)
				}
				o := corner["00"]
				eu := [2]float64{corner["10"][0] - o[0], corner["10"][1] - o[1]}
				ev := [2]float64{corner["01"][0] - o[0], corner["01"][1] - o[1]}
				const tol = 1e-2
				uH := math.Abs(eu[1]) < tol && math.Abs(ev[0]) < tol
				uV := math.Abs(eu[0]) < tol && math.Abs(ev[1]) < tol
				if !uH && !uV {
					rkFail("%s: shape %d is rotated by a non-right angle", name, inst.shape.id)
				}
				sg := func(v float64) string {
					if v > 0 {
						return "+"
					}
					return "-"
				}
				orient := "v" + sg(eu[1]) + sg(ev[0])
				if uH {
					orient = "h" + sg(eu[0]) + sg(ev[1])
				}
				u := unpackColor(rec.color)
				var tint [4]float64
				for i := range tint {
					tint[i] = u[i] * inst.tint[i]
				}
				key := fmt.Sprintf("%d|%s|%s", rec.texture, jsJoin(tint), orient)
				if glyphs.idx[key] == nil {
					g := &scGlyph{texture: rec.texture, tint: tint, rect: rc, orient: orient}
					glyphs.idx[key] = g
					glyphs.list = append(glyphs.list, g)
				}
				clip.prims = append(clip.prims, scPrim{o: om("shape", "tex", "key", key, "x", r4(x0), "y", r4(y0), "w", r4(x1-x0), "h", r4(y1-y0)), key: key})
			default:
				rkFail("%s: unsupported geometry kind %d in shape %d", name, rec.kind, inst.shape.id)
			}
		}
	}
	return clip
}

type scPix struct {
	w, h int
	pix  []byte
}

// glyphSheet is glyphSheet(glyphs, prims, atlas, src): the prims of all clips (in order) with tex prims resolved; returns the PNG and size.
func glyphSheet(glyphs *scGlyphs, prims []scPrim, atlas *rgbaImage, src string) (out []any, png []byte, sw, sh int) {
	dims := func(g *scGlyph) (int, int) {
		if g.orient[0] == 'v' {
			return g.rect[3], g.rect[2]
		}
		return g.rect[2], g.rect[3]
	}
	sheetW, sheetH := 1, 0
	for _, g := range glyphs.list {
		w, h := dims(g)
		sheetW += w + 1
		sheetH = max(sheetH, h)
	}
	sheetH += 2
	rgba := make([]byte, sheetW*sheetH*4)
	cx := 1
	for _, g := range glyphs.list {
		ax, ay, aw, ah := g.rect[0], g.rect[1], g.rect[2], g.rect[3]
		dw, dh := dims(g)
		g.sx, g.sy, g.dw, g.dh = cx, 1, dw, dh
		o := g.orient
		for j := 0; j < dh; j++ {
			for i := 0; i < dw; i++ {
				var u, v int
				if o[0] == 'h' {
					u, v = i, j
					if o[1] != '+' {
						u = aw - 1 - i
					}
					if o[2] != '+' {
						v = ah - 1 - j
					}
				} else {
					u, v = j, i
					if o[1] != '+' {
						u = aw - 1 - j
					}
					if o[2] != '+' {
						v = ah - 1 - i
					}
				}
				s := ((ay+v)*atlas.w + ax + u) * 4
				d := ((1+j)*sheetW + cx + i) * 4
				for c := 0; c < 3; c++ {
					rgba[d+c] = byte(int(math.Floor(float64(atlas.pix[s+c])*g.tint[c] + 0.5)))
				}
				rgba[d+3] = byte(int(math.Floor(float64(atlas.pix[s+3])*g.tint[3] + 0.5)))
			}
		}
		cx += dw + 1
	}
	for _, p := range prims {
		if p.key == "" {
			out = append(out, p.o)
			continue
		}
		g := glyphs.idx[p.key]
		x, _ := p.o.get("x")
		y, _ := p.o.get("y")
		w, _ := p.o.get("w")
		h, _ := p.o.get("h")
		out = append(out, om("shape", "tex", "src", src, "sheetW", sheetW, "sheetH", sheetH, "sx", g.sx, "sy", g.sy, "sw", g.dw, "sh", g.dh, "x", x, "y", y, "w", w, "h", h))
	}
	return out, encodePng(sheetW, sheetH, rgba), sheetW, sheetH
}

func encodePng(w, h int, rgba []byte) []byte {
	var out bytes.Buffer
	out.Write([]byte{137, 80, 78, 71, 13, 10, 26, 10})
	chunk := func(typ string, data []byte) {
		var l [4]byte
		binary.BigEndian.PutUint32(l[:], uint32(len(data)))
		out.Write(l[:])
		out.WriteString(typ)
		out.Write(data)
		c := crc32.NewIEEE()
		c.Write([]byte(typ))
		c.Write(data)
		binary.BigEndian.PutUint32(l[:], c.Sum32())
		out.Write(l[:])
	}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8], ihdr[9] = 8, 6
	chunk("IHDR", ihdr)
	raw := make([]byte, (w*4+1)*h)
	for j := 0; j < h; j++ {
		copy(raw[j*(w*4+1)+1:], rgba[j*w*4:(j+1)*w*4])
	}
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestCompression)
	zw.Write(raw)
	zw.Close()
	chunk("IDAT", z.Bytes())
	chunk("IEND", nil)
	return out.Bytes()
}

// ---- the pack

// scSources: the inputs by key, as paths of the old export tree (PROVENANCE text).
var scSources = map[string]struct {
	path string
}{
	"blur":  {"textures/Textures/Weapons/Handheld/Scope/blur.dds"},
	"atlas": {"textures/Menu/hud_crosshair_textures_Win32/atlas0.dds"},
	"apt":   {"misc/swf/Menu/hud_crosshair/hud_crosshair.apt"},
	"geo":   {"misc/swf/Menu/hud_crosshair/hud_crosshair.geo"},
	"meta":  {"dbx/Menu/hud_crosshair_textures_Win32/atlas_meta.dbx.json"},
}

var scSourceText = map[string]string{
	"rl_rpg7":      "geometry of the Apt clip of root frame label rl_rpg7 (single static frame) of Menu/hud_crosshair, decoded from the Apt data: black bars + digit sprites around the centre; (inferred) that this frame is the one shown while zoomed (the clip has no frame states, show / hide is script) and that the placement colour is a multiplicative tint",
	"rl_cg":        "geometry of the Apt clip of root frame label rl_cg (char 161, single static frame) of Menu/hud_crosshair (MEC_at_CarlGustaf Hud.CrosshairTypeId), decoded like rl_rpg7: range ladder lines + digit sprites; (inferred) this frame is the one shown while zoomed (script show / hide) and that the placement colour is a multiplicative tint",
	"rl_m136":      "geometry of the Apt clip of root frame label rl_m136 (char 164, single static frame) of Menu/hud_crosshair (US_at_M136 Hud.CrosshairTypeId), decoded like rl_rpg7; (inferred) same two assumptions as rl_rpg7",
	"sni_sv98":     "geometry of the Apt clip of root frame label sni_sv98 (clip sniperCross, char 191, frame 0) of Menu/hud_crosshair: bars, ticks, post, chevron outlines (poly), digit sprites; (inferred) frame 0 = the resting picture (frame 1 stops, frames 19..29 are the recoil timeline) and the placement colour is a multiplicative tint; agrees with the (inferred) 1080p capture measurements within about 1.5 stage units except the tick tops (appendix 2 of the research report)",
	"sni_m24":      "geometry of the Apt clip of root frame label sni_m24 (clip sniperCross, char 189, frame 0): thin + thick cross, 16 dot sprites (atlas image 187 at 6 stage units, rotated as placed); (inferred) frame 0 = the resting picture, placement colour = multiplicative tint",
	"sni_m95":      "Apt clip of root frame label sni_m95 (char 192, frame 0), decoded like sni_m24; no weapon uses it yet; (inferred) frame 0 = resting picture",
	"sni_qbu":      "Apt clip of root frame label sni_qbu (char 193, frame 0); no weapon uses it yet; (inferred) frame 0 = resting picture",
	"sni_svu":      "Apt clip of root frame label sni_svu (char 194, frame 0); no weapon uses it yet; (inferred) frame 0 = resting picture",
	"sni_vss":      "Apt clip of root frame label sni_vss (char 195, frame 0); no weapon uses it yet; (inferred) frame 0 = resting picture",
	"sni_gol":      "Apt clip of root frame label sni_gol (char 197, frame 0): lines + wedge polygons, extent far past the screen (about +-1140 x -910..1095 stage units); no weapon uses it yet; (inferred) frame 0 = resting picture",
	"ch_launcher":  "Apt clip of root frame label launcher (char 68 > 67 > shape 66, root placement (640, 387)): black 30 % shadow + white 70 % glyph, static (no child names, one frame); the same graphic is on screen in frame launcher_v (no placement of its own); (inferred) what spreads with CrosshairScaleMin/Max (1..3) and the opacity 1..0.1 is ActionScript, not decoded",
	"ch_shotgun":   "Apt clip of root frame label shotgun (char 65 > dev 64 > ring 63 > shape 62, atlas image 61 at tint 0x65 = 40 %, scale 1.781 x root 1.193): the ring quad is 68 stage units (32 x 1.781 x 1.193), the 2.5 ChScale application is ActionScript (unverified); (inferred) the visible ring is ~94 % of the quad; the ring size rule is ActionScript (unverified) (client/crosshair.js sizes it from the pellet cone)",
	"ch_mortar":    "atlas images placed by the root frame label mortar (char 140 cross: chevrons a0 / a1 / a2 = shape 138 -> image 137, arc #129 = shape 128 -> image 127, hold fill vehhealth1 / vehhealth2 > statusbar = shape 123 -> image 122 behind the masks vehStatusMask1 / 2, noShoot = shape 116 -> image 61), cut untinted; x / y = 0, w / h = the image size; placement, tints and the mask animation are ActionScript / client/mortar-reticle.js",
	"redpoint":     "atlas sprite TextureFile 112; on-screen scale (inferred): drawn about 29 px wide at 1080p (red tint to about 12 px from the centre, measured on the original capture), plain alpha, opacity 0.85; the decoded Apt frame is kept as redpoint_apt (not used)",
	"redpoint_apt": "Apt clip of root frame label redpoint (char 186): child `redpoint` (char 115) at scale 0.5 offset (0, 5), its frame 1 places TextureFile 112 twice (laserdot_gfx x1.27, laserdot_gfx2 x0.41: 40.75 and 13.0 stage units wide, centre (0, 2.375)); the `dev` child (4 bars at +-20) skipped (inferred: debug name, the original MG36 capture shows no lines); (inferred) child frame 1 is the shown state, plain alpha, opacity unknown; data only, not used",
}

func scAtlasRects(doc *sdDoc, width, height int) map[int][4]int {
	rects := map[int][4]int{}
	for _, inst := range doc.Tree[0].Children {
		if inst.Tag != "instance" || inst.Attrs["type"] != "UI.UITextureAtlasInfo" {
			continue
		}
		f := sdFields(inst)
		id, err := strconv.Atoi(sdText(f["TextureFile"]))
		var v [4]float64
		for i, k := range []string{"MinU", "MaxU", "MinV", "MaxV"} {
			x, ok := sdNum(f[k])
			if !ok {
				err = fmt.Errorf("x")
			}
			v[i] = x
		}
		if err != nil {
			rkFail("atlas_meta: bad UITextureAtlasInfo")
		}
		raw := [4]float64{v[0] * float64(width), v[1] * float64(width), v[2] * float64(height), v[3] * float64(height)}
		var r [4]int
		for i := range raw {
			r[i] = int(math.Floor(raw[i] + 0.5))
			if math.Abs(raw[i]-float64(r[i])) >= 1e-3 {
				rkFail("atlas_meta: image %d has a fractional edge", id)
			}
		}
		rects[id] = [4]int{r[0], r[2], r[1] - r[0], r[3] - r[2]}
	}
	return rects
}

func buildScope(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	pinned := func(key string, data []byte) []byte { return data } // no size / sha256 gate
	must := func(b []byte, e error) []byte {
		if e != nil {
			panic(e)
		}
		return b
	}
	blurDds := pinned("blur", must(a.texDDS("Textures/Weapons/Handheld/Scope/blur")))
	atlasDds := pinned("atlas", must(a.texDDS("Menu/hud_crosshair_textures_Win32/atlas0")))
	swfRec := a.sc.store.index["menu/hud_crosshair.res"]
	if swfRec == nil {
		return nil, fmt.Errorf("source misc/swf/Menu/hud_crosshair: missing")
	}
	swf := must(swfRec.read())
	parts, e := bigfFiles(swf)
	if e != nil {
		return nil, e
	}
	aptB := pinned("apt", parts["hud_crosshair.apt"])
	geoB := pinned("geo", parts["hud_crosshair.geo"])
	metaJs, metaDoc, e := a.dbxFile("Menu/hud_crosshair_textures_Win32/atlas_meta.dbx")
	if e != nil {
		return nil, e
	}
	pinned("meta", metaJs)

	atlasTex := must2(decodeDxt5(atlasDds))
	blurTex := must2(decodeDxt5(blurDds))
	// feather ramp
	var alpha []any
	var al []float64
	for row := 400; row < 512; row++ {
		v := blurTex.pix[(row*blurTex.w+blurTex.w/2)*4+3]
		alpha = append(alpha, int(v))
		al = append(al, float64(v))
	}
	edgeV, found := 0.0, false
	for i := 1; i < len(al); i++ {
		if al[i-1] < 128 && al[i] >= 128 {
			edgeV, found = (float64(400+i-1)+(128-al[i-1])/(al[i]-al[i-1]))/512, true
			break
		}
	}
	if !found {
		rkFail("blur ramp never crosses 50 %%")
	}
	feather := om("v0", 400.0/512, "vStep", 1.0/512, "edgeV", r4(edgeV), "alpha", alpha,
		"source", "EXP/textures/Textures/Weapons/Handheld/Scope/blur.dds column 256 alpha, V = row / 512 ; edgeV = 50 % crossing (inferred)")

	// redpoint sprite
	const rx, ry, rw, rh = 243, 161, 64, 64
	spix := make([]byte, rw*rh*4)
	I := make([]float64, rw*rh)
	for j := 0; j < rh; j++ {
		for i := 0; i < rw; i++ {
			s, d := ((ry+j)*atlasTex.w+rx+i)*4, (j*rw+i)*4
			copy(spix[d:d+4], atlasTex.pix[s:s+4])
			I[j*rw+i] = math.Max(0, float64(spix[d])-(float64(spix[d+1])+float64(spix[d+2]))/2) * float64(spix[d+3]) / 255
		}
	}
	cx, cy := float64(rw-1)/2, float64(rh-1)/2
	sum, cnt := make([]float64, rw), make([]float64, rw)
	radius := func(i, j int) int {
		return min(rw-1, int(math.Floor(math.Hypot(float64(i)-cx, float64(j)-cy)+0.5)))
	}
	for j := 0; j < rh; j++ {
		for i := 0; i < rw; i++ {
			r := radius(i, j)
			sum[r] += I[j*rw+i]
			cnt[r]++
		}
	}
	peak := 0.0
	prof := make([]float64, rw)
	for r := range prof {
		if cnt[r] != 0 {
			prof[r] = sum[r] / cnt[r]
		}
		peak = math.Max(peak, prof[r])
	}
	r15 := 0
	for r := 0; r < rw; r++ {
		if prof[r] >= 0.15*peak {
			r15 = r
		}
	}
	if !(peak > 20) || r15 < 2 {
		rkFail("redpoint sprite: no red glow found in the atlas rect")
	}
	white := 0
	for r := 0; r < rw; r++ {
		g, n := 0.0, 0.0
		for j := 0; j < rh; j++ {
			for i := 0; i < rw; i++ {
				if radius(i, j) == r {
					g += (float64(spix[(j*rw+i)*4+1]) + float64(spix[(j*rw+i)*4+2])) / 2
					n++
				}
			}
		}
		if n != 0 && g/n >= 190 {
			white = r
		} else if r > 0 {
			break
		}
	}
	spriteStage := math.Floor(float64(rw)*(4.5/2/1.5)/math.Max(1, float64(white))*100+0.5) / 100

	rects := scAtlasRects(metaDoc, atlasTex.w, atlasTex.h)
	// reticles
	slice := func(sheetPrims []any, from, n int) []any { return sheetPrims[from : from+n] }
	newGlyphs := func() *scGlyphs { return &scGlyphs{idx: map[string]*scGlyph{}} }
	// rpg7
	apt := newApt(aptB, geoB)
	gl := newGlyphs()
	d := apt.decodeClip("rl_rpg7", rects, gl, 0, false)
	rpg7Prims, rpg7Png, rw7, rh7 := glyphSheet(gl, d.prims, atlasTex, "rpg7-glyphs.png")
	rpg7Char, rpg7Inst := d.character, d.instances
	// sniper
	apt = newApt(aptB, geoB)
	gl = newGlyphs()
	sniLabels := []string{"sni_m24", "sni_sv98", "sni_m95", "sni_qbu", "sni_svu", "sni_vss", "sni_gol"}
	dec := map[string]*scClip{}
	var all []scPrim
	for _, n := range sniLabels {
		dec[n] = apt.decodeClip(n, rects, gl, 0, false)
		all = append(all, dec[n].prims...)
	}
	sniPrims, sniPng, sw, sh := glyphSheet(gl, all, atlasTex, "sniper-glyphs.png")
	kinds := map[string][]any{}
	o := 0
	for _, n := range sniLabels {
		kinds[n] = slice(sniPrims, o, len(dec[n].prims))
		o += len(dec[n].prims)
	}
	// redpoint_apt
	rl := apt.labels()["redpoint"]
	var rplace *aptItem
	for _, it := range apt.frames(0)[rl].items {
		if it.typ == "place" && it.hasChar {
			rplace = it
			break
		}
	}
	sprites := []any{}
	for _, inst := range apt.flatten(rplace.character, 0, aptIdent, nil, 0, 1, [4]float64{1, 1, 1, 1}) {
		if len(inst.path) > 0 && inst.path[0] == "dev" {
			continue
		}
		for _, rec := range apt.geometry(inst.shape.id) {
			if rec.kind != 5 || rec.texture != 112 {
				rkFail("redpoint: unexpected geometry kind %d texture %d in shape %d", rec.kind, rec.texture, inst.shape.id)
			}
			minx, maxx, miny, maxy := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
			for _, t := range rec.tris {
				for k := 0; k < 3; k++ {
					p := aptApply(inst.matrix, t[2*k], t[2*k+1])
					minx, maxx, miny, maxy = math.Min(minx, p[0]), math.Max(maxx, p[0]), math.Min(miny, p[1]), math.Max(maxy, p[1])
				}
			}
			w, h := maxx-minx, maxy-miny
			if math.Abs(rec.matrix[12]-32) > 1e-6 || math.Abs(rec.matrix[13]-32) > 1e-6 || math.Abs(w-h) > 1e-3 {
				rkFail("redpoint: sprite is not a centred square at a uniform scale")
			}
			for _, v := range inst.tint {
				if v != 1 {
					rkFail("redpoint: unexpected placement tint")
				}
			}
			sprites = append(sprites, om("shape", "sprite", "src", "redpoint.png", "x", r4((maxx+minx)/2), "y", r4((maxy+miny)/2), "size", r4(w), "opacity", 1))
		}
	}
	// launcher
	apt = newApt(aptB, geoB)
	gl = newGlyphs()
	lLabels := []string{"rl_cg", "rl_m136"}
	all, dec = nil, map[string]*scClip{}
	for _, n := range lLabels {
		dec[n] = apt.decodeClip(n, rects, gl, 0, false)
		all = append(all, dec[n].prims...)
	}
	lPrims, lPng, lw, lh := glyphSheet(gl, all, atlasTex, "launcher-glyphs.png")
	o = 0
	for _, n := range lLabels {
		kinds[n] = slice(lPrims, o, len(dec[n].prims))
		o += len(dec[n].prims)
	}
	lInst := [2]int{dec["rl_cg"].instances, dec["rl_m136"].instances}
	lChar := [2]int{dec["rl_cg"].character, dec["rl_m136"].character}
	// crosshair
	apt = newApt(aptB, geoB)
	gl = newGlyphs()
	cLabels := []string{"launcher", "shotgun"}
	all, dec = nil, map[string]*scClip{}
	for _, n := range cLabels {
		dec[n] = apt.decodeClip(n, rects, gl, 0, true)
		all = append(all, dec[n].prims...)
	}
	cPrims, cPng, cw, ch := glyphSheet(gl, all, atlasTex, "crosshair-glyphs.png")
	o = 0
	for _, n := range cLabels {
		kinds["ch_"+n] = slice(cPrims, o, len(dec[n].prims))
		o += len(dec[n].prims)
	}
	// mortar: the atlas images that the root frame `mortar` places (arc 127, hold fill 122, chevron 137, noShoot ring 61), cut UNTINTED
	// (the movie's ActionScript sets their alpha / masks at run time); placement and animation live in client/mortar-reticle.js.
	apt = newApt(aptB, geoB)
	gl = newGlyphs()
	mLabel, ok := apt.labels()["mortar"]
	if !ok {
		rkFail("mortar: no root frame label")
	}
	var mPlace *aptItem
	for _, it := range apt.frames(0)[mLabel].items {
		if it.typ == "place" && it.hasChar {
			mPlace = it
			break
		}
	}
	if mPlace == nil {
		rkFail("mortar: root frame places no character")
	}
	var mPrims []scPrim
	var mIDs []int
	for _, inst := range apt.flatten(mPlace.character, 0, aptIdent, nil, 0, 0, [4]float64{1, 1, 1, 1}) {
		for _, rec := range apt.geometry(inst.shape.id) {
			if rec.kind != 5 {
				continue
			}
			rc, ok := rects[rec.texture]
			if !ok || rc[2] == 0 {
				rkFail("mortar: image %d is not in the atlas meta", rec.texture)
			}
			key := fmt.Sprintf("%d|1,1,1,1|h++", rec.texture)
			if gl.idx[key] != nil {
				continue
			}
			g := &scGlyph{texture: rec.texture, tint: [4]float64{1, 1, 1, 1}, rect: rc, orient: "h++"}
			gl.idx[key] = g
			gl.list = append(gl.list, g)
			mIDs = append(mIDs, rec.texture)
			mPrims = append(mPrims, scPrim{o: om("shape", "tex", "x", 0, "y", 0, "w", rc[2], "h", rc[3]), key: key})
		}
	}
	mOut, mPng, mw, mh := glyphSheet(gl, mPrims, atlasTex, "mortar-glyphs.png")
	for i, p := range mOut {
		p.(*omap).set("image", mIDs[i])
	}
	kinds["ch_mortar"] = mOut

	kind := func(key string, prims []any) *omap { return om("source", scSourceText[key], "primitives", prims) }
	kindsJ := om(
		"sni_sv98", kind("sni_sv98", kinds["sni_sv98"]), "sni_m24", kind("sni_m24", kinds["sni_m24"]), "sni_m95", kind("sni_m95", kinds["sni_m95"]),
		"sni_qbu", kind("sni_qbu", kinds["sni_qbu"]), "sni_svu", kind("sni_svu", kinds["sni_svu"]), "sni_vss", kind("sni_vss", kinds["sni_vss"]), "sni_gol", kind("sni_gol", kinds["sni_gol"]),
		"rl_rpg7", kind("rl_rpg7", rpg7Prims), "rl_cg", kind("rl_cg", kinds["rl_cg"]), "rl_m136", kind("rl_m136", kinds["rl_m136"]),
		"ch_launcher", kind("ch_launcher", kinds["ch_launcher"]), "ch_shotgun", kind("ch_shotgun", kinds["ch_shotgun"]),
		"ch_mortar", kind("ch_mortar", kinds["ch_mortar"]),
		"redpoint", kind("redpoint", []any{om("shape", "sprite", "src", "redpoint.png", "x", 0, "y", 0, "size", spriteStage, "opacity", 0.85)}),
		"redpoint_apt", kind("redpoint_apt", sprites))
	reticles := []byte(jsStringify(om("version", 1, "stage", om("w", 1280, "h", 720), "pxPerUnit1080", 1.5, "feather", feather, "kinds", kindsJ), 1) + "\n")
	redpointPng := encodePng(rw, rh, spix)
	src := func(k string) string { return "EXP/" + scSources[k].path }
	prov := bt(fmt.Sprintf(`# data/common/scope provenance

Generated by §bc2export audio --only scope§ (bc2-exporter; deterministic, no timestamps). Derived data for the full-screen scope picture (client/scope-overlay.js). Served at §/map/scope/<name>§.
Sources: the game archives (EXP/<path> below = the path of the same file in the export tree). Nothing is compared with a pin; the sizes and hashes listed are measured in this run.

- §reticles.json§: primitives per kind in HUD stage units (1280 x 720; 1 unit = H / 720 px, 1.5 px at 1080p) around the screen centre, plus the feather ramp.
  - sni_sv98: %s.
  - sni_m24: %s.
  - sni_m95 / sni_qbu / sni_svu / sni_vss / sni_gol: decoded the same way (frame 0 of clip sniperCross, chars 192 / 193 / 194 / 195 / 197), data only, no weapon yet.
  - rl_cg: %s.
  - rl_m136: %s.
  - ch_launcher: %s.
  - ch_shotgun: %s.
  - redpoint_apt: %s.
  - redpoint: %s (sprite halo radius %d px, white core radius %d px of %d, drawn %s stage units wide).
  - feather: %d alpha samples of the blur.dds ramp (rows 400..511 of column 256), edge V %s.
  - The screenshots that the (inferred) numbers come from are the user's own captures (named in the report, not copied).
- §rpg7-glyphs.png§: %dx%d RGBA sheet of the digit sprites of rl_rpg7 (Apt char %d, %d shape instances), cut from atlas0.dds by the atlas_meta rects, tinted as placed; the bars and digit placements come from hud_crosshair.apt / .geo.
- §sniper-glyphs.png§: %dx%d RGBA sheet of the digit and dot sprites of the sniper reticles (atlas0.dds cuts by the atlas_meta rects, tinted and oriented as placed).
- §launcher-glyphs.png§: %dx%d RGBA sheet of the digit sprites of rl_cg (Apt char %d, %d shape instances) and rl_m136 (char %d, %d instances), same decode as rl_rpg7.
- §crosshair-glyphs.png§: %dx%d RGBA sheet of the shotgun ring (atlas image 61, tinted 40 %% as placed) for the hip crosshair (client/crosshair.js).
- §redpoint.png§: %dx%d RGBA cut from atlas0.dds at (%d, %d) (TextureFile 112), own DXT5 decoder + PNG writer.
- §mortar-glyphs.png§: %dx%d RGBA sheet of the atlas images placed by the root frame §mortar§ (kind ch_mortar: one prim per image, field §image§ = the atlas image id), untinted; the recon mortar reticle (client/mortar-reticle.js) places them.

| file | bytes | sha256 | source |
|---|---|---|---|
| blur.dds | %d | %s | %s |
| atlas0.dds | %d | %s | %s |
| hud_crosshair.apt | %d | %s | %s |
| hud_crosshair.geo | %d | %s | %s |
| atlas_meta.dbx.json | %d | %s | %s |
`, scSourceText["sni_sv98"], scSourceText["sni_m24"], scSourceText["rl_cg"], scSourceText["rl_m136"], scSourceText["ch_launcher"], scSourceText["ch_shotgun"], scSourceText["redpoint_apt"],
		scSourceText["redpoint"], r15, white, rw, jsNum(spriteStage), len(alpha), jsNum(r4(edgeV)),
		rw7, rh7, rpg7Char, rpg7Inst, sw, sh, lw, lh, lChar[0], lInst[0], lChar[1], lInst[1], cw, ch, rw, rh, rx, ry, mw, mh,
		len(blurDds), sha256Hex(blurDds), src("blur"), len(atlasDds), sha256Hex(atlasDds), src("atlas"), len(aptB), sha256Hex(aptB), src("apt"),
		len(geoB), sha256Hex(geoB), src("geo"), len(metaJs), sha256Hex(metaJs), src("meta")))
	dir := audioDir("scope")
	return []audioFile{{dir + "/reticles.json", reticles}, {dir + "/redpoint.png", redpointPng}, {dir + "/rpg7-glyphs.png", rpg7Png}, {dir + "/sniper-glyphs.png", sniPng},
		{dir + "/launcher-glyphs.png", lPng}, {dir + "/crosshair-glyphs.png", cPng}, {dir + "/mortar-glyphs.png", mPng}, {dir + "/PROVENANCE.md", []byte(prov)},
		{"common/PROVENANCE-scope.md", []byte(prov)}}, nil
}

func must2(img *rgbaImage, err error) *rgbaImage {
	if err != nil {
		panic(err)
	}
	return img
}

package main

// The objective-icons pack: the original world / HUD icons of Conquest flags and Rush M-COM stations.
//   data/common/minimap/icons0.dds           byte copy of the HUD icon atlas Menu/minimap/icons0 (1024x512 BGRA8). The maps whose
//                                             minimap step was not run (mp_004, mp_007, ...) had no copy, so every client user of
//                                             /map/minimap/icons0.dds (spot arrows, gadget icons, flag / station markers) fell back to
//                                             drawn stand-ins there; /map/<pack>/<file> tries data/<map>/ first, then data/common/.
//   data/common/objective-icons/rush-crates.png   the Rush HUD layer atlas (Menu/hudlayer_mp_goldrush, DXT5) decoded to RGBA (straight alpha)
//   data/common/objective-icons/manifest.json     icon groups (icons_data.dbx: frame rects, size, frame rate, blink frames), the hud_root
//                                                 UINametag rows of those icons, and the goldrush crate frame labels -> atlas rect
//   data/common/objective-icons/PROVENANCE.md
// Served at /map/objective-icons/<name> and /map/minimap/icons0.dds. Which icon the client shows for which state is game code
// (client/objective-icons.js).

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func init() {
	registerAudioPack(audioPack{name: "objective-icons", dir: "common/objective-icons", build: buildObjectiveIcons, extra: []string{"common/minimap/icons0.dds"}})
}

var oiSources = []string{
	"textures/Menu/minimap/icons0.dds",
	"dbx/Menu/minimap/icons_data.dbx.json",
	"dbx/Menu/hud_root.dbx.json",
	"textures/Menu/hudlayer_mp_goldrush_textures_Win32/atlas0.dds",
	"dbx/Menu/hudlayer_mp_goldrush_textures_Win32/atlas_meta.dbx.json",
	"misc/swf/Menu/hudlayer_mp_goldrush/hudlayer_mp_goldrush.apt",
	"misc/swf/Menu/hudlayer_mp_goldrush/hudlayer_mp_goldrush.geo",
}

// oiGroups: the icon groups (UIAnimatedTextureGroup.Icon) the pack describes.
var oiGroups = []string{
	"UIHudIcon_ConquestFlagNeutral", "UIHudIcon_ConquestFlagFriendly", "UIHudIcon_ConquestFlagEnemy",
	"UIHudIcon_ConquestFlagFriendlyUncap", "UIHudIcon_ConquestFlagEnemyUncap",
	"UIHudIcon_ObjectiveAttacker", "UIHudIcon_ObjectiveDefender", "UIHudIcon_PrimaryObjective", "UIHudIcon_PrimaryObjectiveLarge",
	"UIHudIcon_NeutralFlagAttacker", "UIHudIcon_FriendlyFlagAttacker", "UIHudIcon_EnemyFlagAttacker",
	"UIHudIcon_MPObjectiveArrow", "UIHudIcon_StickOnBorderPrimaryObjective",
}

// oiCrateLabels: the frame labels of the goldrush crate clips (crateA / crateB, gotoAndStop by state).
var oiCrateLabels = []string{"active", "bluebroken", "redwhole", "redbroken"}

func oiInt(n *sdNode) int {
	if n == nil || len(n.Int32) == 0 {
		return 0
	}
	return int(n.Int32[0])
}

func oiFloats(n *sdNode) []float64 {
	var out []float64
	if n == nil {
		return out
	}
	for _, v := range n.Float32 {
		f, _ := v.(float64)
		out = append(out, f)
	}
	return out
}

func oiBool(n *sdNode) bool { return n != nil && n.BytesHex != nil && *n.BytesHex != "00" }

// oiInstances: guid (lower case) -> instance of a dbx document.
func oiInstances(doc *sdDoc) map[string]*sdNode {
	out := map[string]*sdNode{}
	for _, t := range doc.Tree {
		for _, inst := range t.Children {
			if inst.Tag == "instance" {
				out[strings.ToLower(inst.Attrs["guid"])] = inst
			}
		}
	}
	return out
}

func oiRefs(n *sdNode) []string {
	var out []string
	if n == nil {
		return out
	}
	for _, c := range n.Children {
		if r := c.Attrs["ref"]; r != "" {
			out = append(out, strings.ToLower(r))
		}
	}
	return out
}

// oiCrateImages: frame label -> atlas image id of the goldrush crate clip (the sprite whose frame labels hold all oiCrateLabels;
// per label the LAST textured shape placed in that label's run of frames, directly or one sprite deep). Measured: clip 18, frames
// 0 active (image 8) | 1 bluebroken (8), 2 (11) | 3 redwhole (13), 4 (13) | 5 redbroken (16); the first frame of the bluebroken run
// still places the whole square (char 10, maybe a transition frame (unverified)), its last one the slashed square: the run's last image is
// taken as the state's picture (inferred from the pictures: "broken" = the marked variant).
func oiCrateImages(a *aptFile) (out map[string]int, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("hudlayer_mp_goldrush.apt: %v", r)
		}
	}()
	texOf := func(ch int) int {
		if t := kcShapeTexture(a, ch); t >= 0 {
			return t
		}
		return kcSpriteTexture(a, ch)
	}
	for id := 1; id < a.charCount; id++ {
		c := a.char(id)
		if c == nil || !c.hasFrames {
			continue
		}
		fr := a.frames(id)
		have := map[string]bool{}
		for _, f := range fr {
			for _, it := range f.items {
				if it.typ == "label" {
					have[it.name] = true
				}
			}
		}
		all := true
		for _, l := range oiCrateLabels {
			all = all && have[l]
		}
		if !all {
			continue
		}
		out = map[string]int{}
		label := ""
		for _, f := range fr {
			for _, it := range f.items {
				if it.typ == "label" {
					label = it.name
				}
			}
			for _, it := range f.items {
				if it.typ == "place" && it.hasChar && label != "" {
					if t := texOf(it.character); t >= 0 {
						out[label] = t
					}
				}
			}
		}
		for _, l := range oiCrateLabels {
			if _, ok := out[l]; !ok {
				return nil, fmt.Errorf("crate clip %d: label %s places no textured shape", id, l)
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("no sprite has the frame labels %s", strings.Join(oiCrateLabels, " / "))
}

func buildObjectiveIcons(a *audioCtx) (files []audioFile, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	type oiRead struct {
		bytes int
		sha   string
	}
	read := map[string]oiRead{}
	note := func(path string, data []byte) { read[path] = oiRead{len(data), sha256Hex(data)} }

	// ---- icons0 atlas + icon groups
	const aw, ah = 1024, 512
	icons, e := a.texDDS("Menu/minimap/icons0")
	if e != nil {
		return nil, e
	}
	note(oiSources[0], icons)
	u32 := func(o int) int {
		return int(uint32(icons[o]) | uint32(icons[o+1])<<8 | uint32(icons[o+2])<<16 | uint32(icons[o+3])<<24)
	}
	if len(icons) < 128+aw*ah*4 || u32(12) != ah || u32(16) != aw || u32(88) != 32 || u32(84) != 0 {
		return nil, fmt.Errorf("icons0.dds: not %dx%d uncompressed 32 bpp", aw, ah)
	}
	djs, ddoc, e := a.dbxFile("Menu/minimap/icons_data.dbx")
	if e != nil {
		return nil, e
	}
	note(oiSources[1], djs)
	inst := oiInstances(ddoc)
	groups := map[string]*sdNode{}
	for _, n := range inst {
		if n.Attrs["type"] == "UI.UIAnimatedTextureGroup" {
			if name := sdText(sdFields(n)["Icon"]); name != "" {
				groups[name] = n
			}
		}
	}
	rectOf := func(ref string) []any {
		fr := inst[ref]
		if fr == nil {
			rkFail("icons_data: frame %s missing", ref)
		}
		uv := oiFloats(sdFields(fr)["UVRect"])
		if len(uv) != 4 {
			rkFail("icons_data: frame %s has no UVRect", ref)
		}
		px := []float64{uv[0] * aw, uv[1] * ah, uv[2] * aw, uv[3] * ah}
		r := make([]int, 4)
		for i, v := range px {
			r[i] = int(v + 0.5)
			if d := v - float64(r[i]); d > 1e-3 || d < -1e-3 {
				rkFail("icons_data: frame %s has a fractional edge", ref)
			}
		}
		return []any{r[0], r[1], r[2] - r[0], r[3] - r[1]} // x, y, w, h
	}
	iconRows := om()
	for _, name := range oiGroups {
		g := groups[name]
		if g == nil {
			return nil, fmt.Errorf("icons_data: group %s missing", name)
		}
		f := sdFields(g)
		var frames, blink []any
		for _, r := range oiRefs(f["Frames"]) {
			frames = append(frames, rectOf(r))
		}
		for _, r := range oiRefs(f["BlinkFrames"]) {
			blink = append(blink, rectOf(r))
		}
		iconRows.set(name, om("width", oiInt(f["Width"]), "height", oiInt(f["Height"]), "frameRate", oiInt(f["FrameRate"]),
			"rotation", oiBool(f["Rotation"]), "stickOnBorder", oiBool(f["StickOnBorder"]), "frames", frames, "blinkFrames", blink))
	}

	// ---- hud_root nametag rows of those icons
	hjs, hdoc, e := a.dbxFile("Menu/hud_root.dbx")
	if e != nil {
		return nil, e
	}
	note(oiSources[2], hjs)
	tagRows := om()
	var tagNames []string
	for _, n := range oiInstances(hdoc) {
		if n.Attrs["type"] != "UI.UINametag" {
			continue
		}
		f := sdFields(n)
		icon := sdText(f["Icon"])
		if _, ok := groups[icon]; !ok || iconRows.has(icon) == false {
			continue
		}
		tagNames = append(tagNames, icon)
	}
	sort.Strings(tagNames)
	byIcon := map[string]*sdNode{}
	for _, n := range oiInstances(hdoc) {
		if n.Attrs["type"] == "UI.UINametag" {
			byIcon[sdText(sdFields(n)["Icon"])] = n
		}
	}
	num := func(n *sdNode) float64 { v, _ := sdNum(n); return v }
	vec := func(n *sdNode, k int) []any {
		v := oiFloats(n)
		out := make([]any, 0, k)
		for i := 0; i < k && i < len(v); i++ {
			out = append(out, v[i])
		}
		return out
	}
	for _, icon := range tagNames {
		f := sdFields(byIcon[icon])
		tagRows.set(icon, om("iconFadeDistance", num(f["IconFadeDistance"]), "iconMaxDistance", num(f["IconMaxDistance"]),
			"textFadeDistance", num(f["TextFadeDistance"]), "textMaxDistance", num(f["TextMaxDistance"]),
			"healthFadeDistance", num(f["HealthFadeDistance"]), "healthMaxDistance", num(f["HealthMaxDistance"]),
			"textColor", vec(f["TextColor"], 3), "textColorCB", vec(f["TextColor_CB"], 3), "textOffset", vec(f["TextOffset"], 2), "iconOffset", vec(f["IconOffset"], 2)))
	}

	// ---- goldrush HUD layer: crate frames
	gdds, e := a.texDDS("Menu/hudlayer_mp_goldrush_textures_Win32/atlas0")
	if e != nil {
		return nil, e
	}
	note(oiSources[3], gdds)
	mjs, mdoc, e := a.dbxFile("Menu/hudlayer_mp_goldrush_textures_Win32/atlas_meta.dbx")
	if e != nil {
		return nil, e
	}
	note(oiSources[4], mjs)
	swfRec := a.sc.store.index["menu/hudlayer_mp_goldrush.res"]
	if swfRec == nil {
		return nil, fmt.Errorf("source misc/swf/Menu/hudlayer_mp_goldrush: missing")
	}
	swf, e := swfRec.read()
	if e != nil {
		return nil, e
	}
	parts, e := bigfFiles(swf)
	if e != nil {
		return nil, e
	}
	aptB, geoB := parts["hudlayer_mp_goldrush.apt"], parts["hudlayer_mp_goldrush.geo"]
	if aptB == nil || geoB == nil {
		return nil, fmt.Errorf("source hudlayer_mp_goldrush.apt / .geo: missing in the SWF")
	}
	note(oiSources[5], aptB)
	note(oiSources[6], geoB)
	img, e := decodeDxt5(gdds)
	if e != nil {
		return nil, fmt.Errorf("goldrush atlas: %v", e)
	}
	rects := scAtlasRects(mdoc, img.w, img.h)
	crates, e := oiCrateImages(newApt(aptB, geoB))
	if e != nil {
		return nil, e
	}
	crateRows := om()
	for _, l := range oiCrateLabels {
		r, ok := rects[crates[l]]
		if !ok {
			return nil, fmt.Errorf("crate frame %s: image %d not in atlas_meta", l, crates[l])
		}
		crateRows.set(l, om("image", crates[l], "rect", []any{r[0], r[1], r[2], r[3]}))
	}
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
	png := encodePng(img.w, img.h, img.pix)

	var fileRows []any
	var rows []string
	for _, p := range oiSources {
		q := read[p]
		name := p[strings.LastIndex(p, "/")+1:]
		fileRows = append(fileRows, om("name", name, "bytes", q.bytes, "sha256", q.sha, "source", "EXP/"+p))
		rows = append(rows, fmt.Sprintf("| %s | %d | %s | EXP/%s |", name, q.bytes, q.sha, p))
	}
	manifest := []byte(jsStringify(om("version", 1, "atlas", om("file", "/map/minimap/icons0.dds", "width", aw, "height", ah, "format", "BGRA8"),
		"icons", iconRows, "nametags", tagRows,
		"crates", om("image", "rush-crates.png", "width", img.w, "height", img.h, "frames", crateRows, "images", images),
		"files", fileRows), 1) + "\n")
	var crateLines []string
	for _, l := range oiCrateLabels {
		crateLines = append(crateLines, fmt.Sprintf("%s = %d", l, crates[l]))
	}
	prov := bt(fmt.Sprintf(`# data/common/objective-icons provenance

Generated by §bc2export audio --only objective-icons§ (bc2-exporter, objectiveicons.go; deterministic, no timestamps). Derived data for the Conquest flag / Rush M-COM markers and HUD icons (client/objective-icons.js). Served at §/map/objective-icons/<name>§; the pack also writes §data/common/minimap/icons0.dds§ (served at §/map/minimap/icons0.dds§ on every map without its own minimap folder).
Sources: the game archives (EXP/<path> below = the path of the same file in the export tree); sizes and hashes are measured in this run, nothing is compared with a pin.

- §../minimap/icons0.dds§: byte copy of Menu/minimap/icons0 (1024x512, uncompressed BGRA8; the same bytes as data/<map>/minimap/icons0.dds of the minimap step).
- §manifest.json§ §icons§: per UIAnimatedTextureGroup of icons_data.dbx (%d groups): Width / Height / FrameRate / Rotation / StickOnBorder and the Frames / BlinkFrames rects [x, y, w, h] in icons0 pixels (UVRect x 1024 / 512, exact integers; a fractional edge fails the build).
- §manifest.json§ §nametags§: the hud_root.dbx UI.UINametag rows of those icons (%d): icon / text / health fade and max distances, text colours (normal and colour-blind), text and icon offsets.
- §rush-crates.png§: Menu/hudlayer_mp_goldrush_textures_Win32/atlas0 (%dx%d DXT5) decoded to RGBA8, drawn as straight alpha (bytes unchanged). §crates.frames§ = frame label of the crate clip (crateA / crateB of the Rush HUD layer, gotoAndStop by state) -> atlas image id and rect: %s. §crates.images§ = every atlas image (UITextureAtlasInfo, UV x DDS size).
- (inferred) active = the defenders' whole crate (no "bluewhole" label exists); which game state picks which label is ActionScript (unverified).

| file | bytes | sha256 | source |
|---|---|---|---|
%s
`, len(oiGroups), len(tagNames), img.w, img.h, strings.Join(crateLines, ", "), strings.Join(rows, "\n")))
	dir := audioDir("objective-icons")
	return []audioFile{{"common/minimap/icons0.dds", icons}, {dir + "/rush-crates.png", png}, {dir + "/manifest.json", manifest}, {dir + "/PROVENANCE.md", []byte(prov)}}, nil
}

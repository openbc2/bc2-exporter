package main

// `bc2export anim-rust --game <dir> --out <root>`: the soldier animation export of the Rust port, straight from the game archives
// (no --repo / JS manifests, no world step): <root>/common/anim/{clips.json,clips.bin,trees.json,masks.json,skeleton.json} and
// <root>/common/soldier-collision.json. Clips are baked like the anim3p packs (a3Bake / a3BakeDelta / aimGrid, 30 fps, stride 7)
// but keyed by game path; the trees are the removed anim-catalogue step (exporter 6ebeb39) plus the .res node blend times
// and the map vehicles' seat trees.

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bc2export/internal/dbx"
)

func init() { registerPort("anim-rust", runAnimRust) }

type arCtx struct {
	game, scratch string
	ms, ws        *store // map archives, then Dist/win32/async/weapon
	sk            *fppSkeleton
	bones         []a3Bone
	aim           *a3Ctx // aimGrid only (world = ske01)
	trees         map[string]*arTree
}

func (a *arCtx) info(name string) *entryInfo {
	if e := a.ms.info(name); e != nil {
		return e
	}
	return a.ws.info(name)
}

func (a *arCtx) read(name string) ([]byte, error) {
	if a.ms.info(name) != nil {
		return a.ms.read(name)
	}
	return a.ws.read(name)
}

// canon is the game path (archive spelling, no extension) of a dbx ref "<partition>/<guid>"; "" for null.
func (a *arCtx) canon(ref string) string {
	if ref == "" || ref == "null" {
		return ""
	}
	part := refPartition(ref)
	if e := a.info(part + ".res"); e != nil {
		return strings.TrimSuffix(e.Name, ".res")
	}
	if e := a.info(part + ".dbx"); e != nil {
		return strings.TrimSuffix(e.Name, ".dbx")
	}
	return "?" + part
}

func (a *arCtx) dbxRoot(name string) (*dbx.Node, error) {
	e := a.info(name + ".dbx")
	if e == nil {
		return nil, fmt.Errorf("dbx %s not in the archives", name)
	}
	data, err := a.read(e.Name)
	if err != nil {
		return nil, err
	}
	return dbx.Parse(data)
}

// ---- trees (anim-catalogue of 6ebeb39 + .res node header)

type arNode struct {
	typ, parent       int
	blendIn, blendOut float32
	handsIk           *arHandsIk      // type 16 WeaponHandsIk only
	playback          *arClipPlayback // type 1 AnimationNode only
}

type arClipPlayback struct {
	Node                 int               `json:"node"`
	LoopMode             uint32            `json:"loop_mode"`
	ReentryMode          uint32            `json:"reentry_mode"`
	ScaledTimeParameter  int16             `json:"scaled_time_parameter"`
	PhaseOutputParameter int16             `json:"phase_output_parameter"`
	TimeRecord           *arClipTimeRecord `json:"time_record,omitempty"`
}

type arClipTimeRecord struct {
	Duration         float32 `json:"duration"`
	Mode3Denominator float32 `json:"mode_3_denominator"`
	Mode4Denominator float32 `json:"mode_4_denominator"`
}

// arClipTimeTable locates the 16-byte time records in part 2. AnimationNode's
// lookup indexes the table by the compiled animation index (re:S1006, re:S2597).
func arClipTimeTable(d []byte, base uint32) []byte {
	img := d[20:]
	start := int64(binary.LittleEndian.Uint32(d[8:]))
	end := start + int64(binary.LittleEndian.Uint32(d[12:]))
	if start+8 > end || end > int64(len(img)) {
		return nil
	}
	table := int64(binary.LittleEndian.Uint32(img[start:])) - int64(base)
	count := int64(binary.LittleEndian.Uint32(img[start+4:]))
	if table < start+8 || table+16*count > end {
		return nil
	}
	return img[table : table+16*count]
}

func arReadClipPlayback(node int, data, timeTable []byte) *arClipPlayback {
	u32 := binary.LittleEndian.Uint32
	u16 := binary.LittleEndian.Uint16
	p := &arClipPlayback{
		Node:                 node,
		LoopMode:             u32(data[0x24:]),
		ReentryMode:          u32(data[0x28:]),
		ScaledTimeParameter:  int16(u16(data[0x30:])),
		PhaseOutputParameter: int16(u16(data[0x32:])),
	}
	index := int64(u32(data[0x20:]))
	if index < int64(len(timeTable)/16) {
		row := timeTable[index*16:]
		values := [3]float32{
			math.Float32frombits(u32(row)),
			math.Float32frombits(u32(row[4:])),
			math.Float32frombits(u32(row[8:])),
		}
		if arFinite(values[:]) {
			p.TimeRecord = &arClipTimeRecord{Duration: values[0], Mode3Denominator: values[1], Mode4Denominator: values[2]}
		}
	}
	return p
}

// arHandsIk is the data block of a type 16 WeaponHandsIk node (re:S0129, re:S0279): per hand a 3x4 LocalPosition in the frame of the
// weapon bone (SoldierIKData WeaponBoneIndex 10 = jntWpn_1), row-vector order [r00 r01 r02 r10 r11 r12 r20 r21 r22 tx ty tz], the u16
// child node (the HandsIKPose clip), the 3x4 WeaponBoneDelta in the same order and the two flag bytes.
type arHandsIk struct {
	hands                 []arHandIk
	child                 int
	weaponBoneDelta       [12]float32
	enableWeaponDelta     bool
	enableWeaponAnimation bool
}

type arHandIk struct {
	hand          int // HandIndex: SoldierIKData Hands order, 0 = LeftHand, 1 = RightHand
	localPosition [12]float32
}

// arRows reads 4 rows of (x, y, z, pad) at image offset at: 3 rotation rows and the translation row of a 3x4.
func arRows(img []byte, at int) [12]float32 {
	var out [12]float32
	for r := 0; r < 4; r++ {
		for c := 0; c < 3; c++ {
			out[r*3+c] = math.Float32frombits(binary.LittleEndian.Uint32(img[at+r*16+c*4:]))
		}
	}
	return out
}

func arFinite(v []float32) bool {
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
	}
	return true
}

// arReadHandsIk reads the WeaponHandsIk node block at image offset o. Layout re:S0129, re:S2598 (the original reads these offsets), the same
// as in the earlier browser prototype (its deleted hand-IK extraction script): +0x20 + i*0x50
// hand entry {4 rows of (x, y, z, pad 0xcdcdcdcd) = 3 rotation rows + translation row, u32 HandIndex at +0x40}, +0xc0 u32 hand count
// (at most 2: two entries fit before +0xc0), +0xc4 u16 child node, +0xd0 WeaponBoneDelta (4 rows of x, y, z, pad), +0x114 byte
// EnableWeaponDelta, +0x115 byte EnableWeaponAnimation (re:S0279 "+0x114 / +0x115 = 1 / 1").
func arReadHandsIk(img []byte, o int) (*arHandsIk, error) {
	if o < 0 || o+0x118 > len(img) {
		return nil, fmt.Errorf("hands IK node outside the image")
	}
	count := binary.LittleEndian.Uint32(img[o+0xc0:])
	if count > 2 {
		return nil, fmt.Errorf("hands IK node: %d hands", count)
	}
	h := &arHandsIk{child: int(binary.LittleEndian.Uint16(img[o+0xc4:]))}
	for i := 0; i < int(count); i++ {
		at := o + 0x20 + i*0x50
		hand := arHandIk{hand: int(binary.LittleEndian.Uint32(img[at+0x40:])), localPosition: arRows(img, at)}
		if !arFinite(hand.localPosition[:]) {
			return nil, fmt.Errorf("hands IK node: non-finite LocalPosition")
		}
		h.hands = append(h.hands, hand)
	}
	h.weaponBoneDelta = arRows(img, o+0xd0)
	if !arFinite(h.weaponBoneDelta[:]) {
		return nil, fmt.Errorf("hands IK node: non-finite WeaponBoneDelta")
	}
	h.enableWeaponDelta = img[o+0x114] != 0
	h.enableWeaponAnimation = img[o+0x115] != 0
	return h, nil
}

// arRelease is the hands-IK part of one clip-info record of a compiled AnimTreeInfo .res (one record per Control, same order). mode =
// record +0x40 (re:S1002, re:S2599): 1 = every hand held (v 1), 2 = every hand released (v 0), 3 / 4 = per-hand
// windows (re:S1009, re:S1008). hands[i] = the windows of HandIndex i (0 LeftHand, 1 RightHand), each (a, b, c, d) in normalised
// clip time: v = 1 outside (a, d), ramps 1 -> 0 over a..b, 0 over b..c, 0 -> 1 over c..d. duration = the part 2 entry of the same index
// (seconds, the clip's length).
type arRelease struct {
	mode     int
	duration float32
	hands    [][][4]float32
}

// arReadRelease reads the clip-info records of a compiled AnimTreeInfo .res. Header (as arReadRes): base = u32 +4, image = file[20:],
// u32 +8 / +12 / +16 = byte sizes of the image's three parts (their sum = the image length on all 180 exported trees). Part 2 at image
// offset size1 = {u32 ptr, u32 count} + count x 16 bytes, float +0 = clip duration (re:S0127, re:S2600). Part 3 at size1 + size2 = {u32 ptr,
// u32 count} + count x 0x60-byte records (re:S1006: record = table + index * 0x60; replacement tables of a SpecificAnimTreeData can
// remap an index at run time, not followed here). Record +0x14 = u32 count (+0x24, at most 2 = the two hand slots) {u32 ptr, u32 n}
// pairs, one per HandIndex (re:S1009, re:S1010: the loop index is the hand of the strength record); ptr -> n x (a, b, c, d) f32.
// Pointers are image offsets + base. The record count must equal the tree's Control count (record i = Control i).
func arReadRelease(d []byte, controls int) ([]*arRelease, error) {
	if len(d) < 20 {
		return nil, fmt.Errorf("short .res")
	}
	base := binary.LittleEndian.Uint32(d[4:])
	img := d[20:]
	size1 := int(binary.LittleEndian.Uint32(d[8:]))
	size2 := int(binary.LittleEndian.Uint32(d[12:]))
	size3 := int(binary.LittleEndian.Uint32(d[16:]))
	if size1 < 0 || size2 < 0 || size3 < 0 || size1+size2+size3 != len(img) {
		return nil, fmt.Errorf("part sizes %d + %d + %d != image %d", size1, size2, size3, len(img))
	}
	u32 := func(o int) (uint32, bool) {
		if o < 0 || o+4 > len(img) {
			return 0, false
		}
		return binary.LittleEndian.Uint32(img[o:]), true
	}
	// image offset of a pointer, with room for n bytes behind it
	at := func(ptr uint32, n int) (int, bool) {
		o := int(int64(ptr) - int64(base))
		if o < 0 || n < 0 || o+n > len(img) {
			return 0, false
		}
		return o, true
	}
	ptr2, ok1 := u32(size1)
	n2, ok2 := u32(size1 + 4)
	ptr3, ok3 := u32(size1 + size2)
	n3, ok4 := u32(size1 + size2 + 4)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return nil, fmt.Errorf("part headers outside the image")
	}
	if int(n2) != controls || int(n3) != controls {
		return nil, fmt.Errorf("%d durations / %d records for %d controls", n2, n3, controls)
	}
	durations, ok5 := at(ptr2, int(n2)*16)
	records, ok6 := at(ptr3, int(n3)*0x60)
	if !ok5 || !ok6 {
		return nil, fmt.Errorf("record tables outside the image")
	}
	out := make([]*arRelease, int(n3))
	for i := range out {
		rec := records + i*0x60
		mode := int(binary.LittleEndian.Uint32(img[rec+0x40:]))
		if mode == 0 {
			continue
		}
		r := &arRelease{mode: mode, duration: math.Float32frombits(binary.LittleEndian.Uint32(img[durations+i*16:]))}
		if mode == 3 || mode == 4 {
			hands := int(binary.LittleEndian.Uint32(img[rec+0x24:]))
			if hands > 2 {
				return nil, fmt.Errorf("record %d: %d hand curves", i, hands)
			}
			for k := 0; k < hands; k++ {
				ptr := binary.LittleEndian.Uint32(img[rec+0x14+8*k:])
				n := int(binary.LittleEndian.Uint32(img[rec+0x18+8*k:]))
				if n > 64 {
					return nil, fmt.Errorf("record %d hand %d: %d windows", i, k, n)
				}
				windows := [][4]float32{}
				if n > 0 {
					o, ok := at(ptr, n*16)
					if !ok {
						return nil, fmt.Errorf("record %d hand %d: windows outside the image", i, k)
					}
					for q := 0; q < n; q++ {
						var w [4]float32
						for c := 0; c < 4; c++ {
							w[c] = math.Float32frombits(binary.LittleEndian.Uint32(img[o+q*16+c*4:]))
						}
						if !arFinite(w[:]) {
							return nil, fmt.Errorf("record %d hand %d: non-finite window", i, k)
						}
						windows = append(windows, w)
					}
				}
				r.hands = append(r.hands, windows)
			}
		}
		out[i] = r
	}
	return out, nil
}

type arControl struct {
	node          int
	clip, infl    string
	nodeType, par int
	release       *arRelease // nil = record mode 0 or no records read
}

type arTree struct {
	name, base, typ string
	nodeCount       int
	nodes           []arNode
	nodesFrom       string
	controls        []arControl
	aim             []map[string]any
	aimRows         []*arObj // aim.json rows, one per aim control
	replacement     []string
	effectMaps      []string
	baked           bool // its clips are in clips.json
}

// arReadRes reads the node headers of a compiled AnimTreeInfo .res. Layout: JS scripts/anim-tree-dump.py:3-7 (base = u32 at +4,
// image = file[20:], node count = image u32 +4, node offsets = image u32 +16+4i minus base) and :24 (type = word 0, BlendIn arF32 +0xc,
// BlendOut arF32 +0x10, parent = high half of word 5); blend semantics re:S0127 / re:S0281.
func arReadRes(d []byte) ([]arNode, error) {
	if len(d) < 40 {
		return nil, fmt.Errorf("short .res")
	}
	base, img := binary.LittleEndian.Uint32(d[4:]), d[20:]
	u := func(o int) (uint32, bool) {
		if o < 0 || o+4 > len(img) {
			return 0, false
		}
		return binary.LittleEndian.Uint32(img[o:]), true
	}
	nu, _ := u(4)
	n := int(nu)
	if n <= 0 || 16+4*n > len(img) {
		return nil, fmt.Errorf("bad node count %d", n)
	}
	timeTable := arClipTimeTable(d, base)
	out := make([]arNode, n)
	for i := range out {
		w, _ := u(16 + 4*i)
		o := int(int64(w) - int64(base))
		typ, ok1 := u(o)
		bi, ok2 := u(o + 12)
		bo, ok3 := u(o + 16)
		w5, ok4 := u(o + 20)
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return nil, fmt.Errorf("node %d outside the image", i)
		}
		out[i] = arNode{typ: int(typ), parent: int(w5 >> 16), blendIn: math.Float32frombits(bi), blendOut: math.Float32frombits(bo)}
		switch typ {
		case 1:
			end, _ := u(o + 4)
			if int64(end)-int64(w) >= 0x34 && o+0x34 <= len(img) {
				out[i].playback = arReadClipPlayback(i, img[o:o+0x34], timeTable)
			}
		case 16:
			h, err := arReadHandsIk(img, o)
			if err != nil {
				return nil, fmt.Errorf("node %d: %w", i, err)
			}
			out[i].handsIk = h
		}
	}
	return out, nil
}

func (a *arCtx) tree(name string) (*arTree, error) {
	k := strings.ToLower(name)
	if t, ok := a.trees[k]; ok {
		return t, nil
	}
	e := a.info(name + ".dbx")
	if e == nil {
		return nil, fmt.Errorf("dbx %s not in the archives", name)
	}
	data, err := a.read(e.Name)
	if err != nil {
		return nil, err
	}
	root, err := dbx.Parse(data)
	if err != nil {
		return nil, err
	}
	doc := &jdoc{}
	if err := json.Unmarshal(dbx.AppendJSON(nil, root, e.Name, e.Archive), doc); err != nil {
		return nil, err
	}
	t := &arTree{name: strings.TrimSuffix(e.Name, ".dbx")}
	a.trees[k] = t
	var result *jnode
	for _, in := range doc.instances() {
		switch in.Attrs["type"] {
		case "Animation.SpecificAnimTreeData", "Animation.AnimTreeData":
			if t.typ == "" {
				t.typ = in.Attrs["type"]
				f := fields(in)
				t.base = a.canon(refOf(f["AnimTree"]))
				for _, it := range f["ReplacmentAnimations"].childrenOrNil() {
					t.replacement = append(t.replacement, a.canon(refOf(it)))
				}
			}
		case "Animation.ResultAnimTreeData":
			if result == nil {
				result = in
			}
		}
	}
	if result == nil {
		return t, fmt.Errorf("%s: no ResultAnimTreeData", name)
	}
	f := fields(result)
	if v := acInts(f["NodeCount"]); len(v) == 1 {
		t.nodeCount = v[0]
	}
	var list []string
	for _, it := range f["AnimationList"].childrenOrNil() {
		list = append(list, a.canon(refOf(it)))
	}
	for _, ct := range f["Controls"].childrenOrNil() {
		cf := fields(ct)
		ai, ni := acInts(cf["AnimationIndex"]), acInts(cf["NodeIndex"])
		if len(ai) != 1 || len(ni) != 1 || ai[0] < 0 || ai[0] >= len(list) {
			return t, fmt.Errorf("%s: bad Control", name)
		}
		t.controls = append(t.controls, arControl{node: ni[0], clip: list[ai[0]], infl: a.canon(refOf(cf["InfluenceMap"]))})
	}
	byGUID := map[string]*jnode{}
	for _, in := range doc.instances() {
		byGUID[strings.ToLower(in.Attrs["guid"])] = in
	}
	for _, ct := range f["AimControls"].childrenOrNil() {
		cf := fields(ct)
		m := map[string]any{"animation": a.canon(refOf(cf["Animation"]))}
		if v := acInts(cf["NodeIndex"]); len(v) == 1 {
			m["node"] = v[0]
		}
		if r := refOf(cf["InfluenceMap"]); r != "" {
			m["influence_map"] = a.canon(r)
		}
		t.aim = append(t.aim, m)
		t.aimRows = append(t.aimRows, a.arAimRow(cf, byGUID))
	}
	for _, it := range f["EffectInfluenceMaps"].childrenOrNil() {
		t.effectMaps = append(t.effectMaps, a.canon(refOf(it)))
	}
	if rb, err := a.read(t.name + ".res"); err == nil {
		if nodes, err := arReadRes(rb); err == nil {
			t.nodes, t.nodesFrom = nodes, t.name
		}
		// the hands-IK records come from the tree's own .res only (record i = this tree's Control i)
		release, err := arReadRelease(rb, len(t.controls))
		if err != nil {
			fmt.Fprintf(os.Stderr, "anim-rust: %s: hands_release not read: %v\n", t.name, err)
		} else {
			for i := range t.controls {
				t.controls[i].release = release[i]
			}
		}
	}
	for i := range t.controls {
		n := t.controls[i].node
		if n >= 0 && n < len(t.nodes) {
			t.controls[i].nodeType, t.controls[i].par = t.nodes[n].typ, t.nodes[n].parent
		} else {
			t.controls[i].nodeType, t.controls[i].par = -1, -1
		}
	}
	return t, nil
}

func (n *jnode) childrenOrNil() []*jnode {
	if n == nil {
		return nil
	}
	return n.Children
}

func acInts(n *jnode) []int {
	if n == nil {
		return nil
	}
	out := make([]int, len(n.Int32))
	for i, v := range n.Int32 {
		out[i] = int(v)
	}
	return out
}

// arTreeWanted: the catalogue's tree set (Objects/Weapons/Handheld/** and Characters/AnimTree/*, no facial / kit joints / generated).
func arTreeWanted(e *entryInfo) bool {
	l := strings.ToLower(e.Name)
	if !strings.HasSuffix(l, ".dbx") || !strings.Contains(l, "animtree") {
		return false
	}
	if strings.Contains(l, "/facial/") || strings.Contains(l, "/kitjoints/") || strings.Contains(l, "/generated/") {
		return false
	}
	return strings.HasPrefix(l, "objects/weapons/handheld/") || strings.HasPrefix(l, "characters/animtree/")
}

// arKind: "1p" / "3p" from the file name of the tree, else "other".
func arKind(name string) string {
	base := strings.ToLower(name[strings.LastIndex(name, "/")+1:])
	switch {
	case strings.Contains(base, "1p"):
		return "1p"
	case strings.Contains(base, "3p"):
		return "3p"
	}
	return "other"
}

// ---- clips

type arClip struct {
	path, typ  string
	delta, aim bool
	baked      *a3Baked
	grid       map[int][]float64
	consts     map[int][]float64 // the grid's code 0 tracks (aim.json)
	err        string
}

func (a *arCtx) bakeClip(path string) *arClip {
	c := &arClip{path: path}
	e := a.info(path + ".res")
	if e == nil {
		c.typ, c.err = "missing", "not in the archives"
		return c
	}
	c.typ = e.Type
	data, err := a.read(e.Name)
	if err != nil {
		c.err = err.Error()
		return c
	}
	switch e.Type {
	case "AimAnimation":
		c.aim = true
		g, err := a.aim.aimGrid(data)
		if err != nil {
			c.err = err.Error()
		} else if g == nil {
			c.err = "not a 25-pose grid"
			if am, err := a3DecodeAim(data, a.bones); err == nil {
				c.err = fmt.Sprintf("%d poses, not a 25-pose grid", am.poseCount)
			}
		}
		c.grid = g
		if g != nil {
			c.consts, _ = a.aim.aimConstants(data)
		}
		return c
	case "GrannyAnimation", "DeltaAnimation":
	default:
		c.err = "not an animation resource"
		return c
	}
	c.delta = e.Type == "DeltaAnimation"
	res := animProcessGr2(a.scratch, e.Name, e.Type, data)
	if res.err != "" {
		c.err = res.err
		return c
	}
	file := filepath.Join(a.scratch, filepath.FromSlash(res.output))
	b, err := os.ReadFile(file)
	os.Remove(file)
	if err != nil {
		c.err = err.Error()
		return c
	}
	cl := &a3Clip{}
	if err := json.Unmarshal(b, cl); err != nil {
		c.err = err.Error()
		return c
	}
	if c.delta {
		c.baked, err = a3BakeDelta(cl, a.bones)
	} else {
		c.baked, err = a3Bake(cl, a.bones, a3BakeOpts{})
	}
	if err != nil {
		c.err = err.Error()
	}
	return c
}

var arClipsFormat = []string{
	"clips.bin = little-endian arF32 stream, no header. Offsets in clips.json count floats (byte offset = 4 * offset).",
	"clip = { type: GrannyAnimation | DeltaAnimation | AimAnimation, delta, aim, duration (s), frames, loop_translation [x,y,z], tracks { ske01 bone index: float offset }, static [bone index] }.",
	"clip.static = bones whose track is constant (every frame equal as f32): their track holds ONE frame (7 floats) at its offset.",
	"track = frames x stride (7) floats (1 x 7 when static), frame-major: px py pz qx qy qz qw, bone-local (parent space); quaternions normalised, hemisphere-continuous frame to frame.",
	"GrannyAnimation: sampled at bake_fps (30): frames = max(2, round(duration * 30) + 1), frame f at t = duration * f / (frames - 1); bones without a track keep the ske01 bind pose (skeleton.json); tracks keyed by ske01 bone name, names outside ske01 dropped (anim3p a3Bake).",
	"DeltaAnimation (delta: true): baked against identity (rest position 0, rotation 0,0,0,1), q.w >= 0, tracks that never move (|q.xyz| and 10 * |p| <= 1e-4) dropped (a3BakeDelta); applied bone-local T = base * (weighted delta), re:S0128.",
	"AimAnimation (aim: true): 25 frames = the 25 grid poses (5 pitch x 5 yaw, +-60 deg in 30 deg steps, neutral pose 12; decoder anim3p_small.go a3DecodeAim), quaternions hemisphere-aligned to pose 12; constant tracks (code 0) dropped; duration = 24 / 30 is nominal.",
	"loop_translation: the GR2 track group LoopTranslation (root travel per loop), [0,0,0] when absent and for deltas / aim grids.",
}

// ---- generic dbx values (skeleton / collision dumps)

// arVal: ordered JSON object.
type arObj struct {
	keys []string
	vals []any
}

func (o *arObj) set(k string, v any) { o.keys = append(o.keys, k); o.vals = append(o.vals, v) }

func (o *arObj) get(k string) any {
	for i, x := range o.keys {
		if x == k {
			return o.vals[i]
		}
	}
	return nil
}

func (o *arObj) MarshalJSON() ([]byte, error) {
	b := []byte{'{'}
	for i, k := range o.keys {
		if i > 0 {
			b = append(b, ',')
		}
		kb, _ := json.Marshal(k)
		b = append(b, kb...)
		b = append(b, ':')
		vb, err := json.Marshal(o.vals[i])
		if err != nil {
			return nil, err
		}
		b = append(b, vb...)
	}
	return append(b, '}'), nil
}

// arF32 marshals as the shortest decimal that reads back to the same float32.
type arF32 float32

func (f arF32) MarshalJSON() ([]byte, error) {
	v := float64(f)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return []byte(`"` + strconv.FormatFloat(v, 'g', -1, 32) + `"`), nil
	}
	return []byte(strconv.FormatFloat(v, 'g', -1, 32)), nil
}

// arNum: a 4-byte dbx value carries no type (dbx.go writes float32 and int32 views). Rule: exponent bits 0 (non-zero) or 255 = int32
// (a denormal / NaN is never an authored float), else float32; 0 = 0.
func arNum(bits uint32) any {
	if bits&0x7fffffff == 0 { // 0, -0
		return 0
	}
	if e := bits >> 23 & 0xff; e == 0 || e == 0xff {
		return int32(bits)
	}
	return arF32(math.Float32frombits(bits))
}

type arDbx struct {
	a      *arCtx
	byGUID map[string]*dbx.Node
	seen   map[*dbx.Node]bool
}

func newArDbx(a *arCtx, root *dbx.Node) *arDbx {
	d := &arDbx{a: a, byGUID: map[string]*dbx.Node{}, seen: map[*dbx.Node]bool{}}
	for _, p := range root.Children {
		for _, in := range p.Children {
			if g, ok := in.Attr("guid"); ok {
				d.byGUID[strings.ToLower(g)] = in
			}
		}
	}
	return d
}

func (d *arDbx) instances(typ string) []*dbx.Node {
	var out []*dbx.Node
	for _, in := range d.byGUID {
		if t, _ := in.Attr("type"); t == typ {
			out = append(out, in)
		}
	}
	sort.Slice(out, func(i, j int) bool { g1, _ := out[i].Attr("guid"); g2, _ := out[j].Attr("guid"); return g1 < g2 })
	return out
}

// value converts a node: refs into the same partition are inlined, other refs become "<game path>/<guid>".
func (d *arDbx) value(n *dbx.Node) any {
	if ref, ok := n.Attr("ref"); ok {
		if ref == "null" || ref == "" {
			return nil
		}
		if !strings.Contains(ref, "/") {
			if in := d.byGUID[strings.ToLower(ref)]; in != nil && !d.seen[in] {
				d.seen[in] = true
				v := d.value(in)
				delete(d.seen, in)
				return v
			}
			return ref
		}
		return d.a.canon(ref) + "/" + refGUID(ref)
	}
	switch n.Kind {
	case dbx.KindStr:
		return n.Text
	case dbx.KindBytes:
		if len(n.Raw) == 1 { // bool
			return n.Raw[0] != 0
		}
		return fmt.Sprintf("%x", n.Raw)
	case dbx.KindRaw:
		var vals []any
		for i := 0; i < n.Count; i++ {
			switch n.Width {
			case 4:
				vals = append(vals, arNum(binary.BigEndian.Uint32(n.Raw[4*i:])))
			case 2:
				vals = append(vals, int16(binary.BigEndian.Uint16(n.Raw[2*i:])))
			case 1:
				vals = append(vals, n.Raw[i] != 0)
			}
		}
		// vec3s stored as 4 floats with 0xCDCDCDCD padding: one [x,y,z], or a list of them
		if n.Width == 4 && n.Count%4 == 0 && n.Count > 0 && arPadded(n.Raw) {
			if n.Count == 4 {
				return vals[:3]
			}
			var vs []any
			for i := 0; i < n.Count; i += 4 {
				vs = append(vs, vals[i:i+3])
			}
			return vs
		}
		if n.Tag == "field" && len(vals) == 1 {
			return vals[0]
		}
		return vals
	}
	if n.Tag == "array" {
		out := []any{}
		for _, c := range n.Children {
			out = append(out, d.value(c))
		}
		return out
	}
	o := &arObj{}
	if t, ok := n.Attr("type"); ok {
		o.set("$type", t)
	}
	if id, ok := n.Attr("id"); ok {
		o.set("$id", id)
	}
	for _, c := range n.Children {
		name, _ := c.Attr("name")
		o.set(name, d.value(c))
	}
	return o
}

// ---- command

func runAnimRust(args []string) error {
	fs := flag.NewFlagSet("anim-rust", flag.ExitOnError)
	game := fs.String("game", "", "game folder (default: found automatically)")
	mapName := fs.String("map", "arica", "map whose archives are read first (the weapon archives follow)")
	out := fs.String("out", "", "data root (receives common/anim/ and common/soldier-collision.json)")
	workers := fs.Int("workers", 0, "clip bake goroutines (default: CPU count)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("anim-rust: --out is required")
	}
	gameDir, _, err := findGame(*game)
	if err != nil {
		return err
	}
	t0 := time.Now()
	m, err := loadMap(gameDir, *mapName)
	if err != nil {
		return err
	}
	a, err := newArCtx(gameDir, m)
	if err != nil {
		return err
	}
	defer os.RemoveAll(a.scratch)
	files := map[string][]byte{}

	// trees
	seats, err := a.seatTrees(m)
	if err != nil {
		return err
	}
	var names []string
	have := map[string]bool{}
	for _, st := range []*store{a.ms, a.ws} {
		for _, e := range st.all {
			k := strings.ToLower(e.Name)
			if (arTreeWanted(e) || strings.HasSuffix(k, ".dbx") && seats[strings.TrimSuffix(k, ".dbx")]) && !have[k] {
				have[k] = true
				names = append(names, strings.TrimSuffix(e.Name, ".dbx"))
			}
		}
	}
	sort.Strings(names)
	var trees []*arTree
	var failed []any
	for _, n := range names {
		t, err := a.tree(n)
		if err != nil {
			failed = append(failed, map[string]any{"tree": n, "error": err.Error()})
			continue
		}
		trees = append(trees, t)
	}
	// nodes of a tree without its own .res: the base tree's
	for _, t := range trees {
		if t.nodes == nil && t.base != "" {
			if bt, err := a.tree(t.base); err == nil && bt.nodes != nil {
				t.nodes, t.nodesFrom = bt.nodes, bt.name
			}
		}
	}

	// Clips for the seat trees and the 3P soldier and kit weapon trees, including their bases.
	lo, err := arLoadout(a)
	if err != nil {
		return fmt.Errorf("loadout: %w", err)
	}
	reach := map[string]bool{}
	for _, ts := range lo.weapons {
		for _, t := range ts {
			reach[strings.ToLower(t)] = true
		}
	}
	for _, t := range trees {
		if reach[strings.ToLower(t.name)] && t.base != "" {
			reach[strings.ToLower(t.base)] = true
		}
	}
	want := map[string]string{}
	for _, t := range trees {
		l := strings.ToLower(t.name)
		if !seats[l] && (arKind(t.name) != "3p" || (!strings.HasPrefix(l, "characters/animtree/") && !reach[l])) {
			continue
		}
		t.baked = true
		for _, c := range t.controls {
			want[strings.ToLower(c.clip)] = c.clip
		}
		for _, m := range t.aim {
			if p, _ := m["animation"].(string); p != "" {
				want[strings.ToLower(p)] = p
			}
		}
	}
	var paths []string
	for _, p := range want {
		if p != "" && !strings.HasPrefix(p, "?") {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	clips := make([]*arClip, len(paths))
	nw := *workers
	if nw <= 0 {
		nw = runtime.NumCPU()
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < nw; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				clips[i] = a.bakeClip(paths[i])
			}
		}()
	}
	for i := range paths {
		next <- i
	}
	close(next)
	wg.Wait()
	tClips := time.Since(t0)

	clipsJSON, clipsBin, nClips, nFrames, clipErrs := arClipsFiles(clips)
	files["anim/clips.json"], files["anim/clips.bin"] = clipsJSON, clipsBin
	clipInfo := map[string]*arClip{}
	for _, c := range clips {
		clipInfo[strings.ToLower(c.path)] = c
	}

	b, err := arTreesJSON(a, trees, failed, clipInfo, lo)
	if err != nil {
		return err
	}
	files["anim/trees.json"] = b

	aimJSON, nAimGrids, nAimRows, err := arAimJSON(trees, clips)
	if err != nil {
		return err
	}
	files["anim/aim.json"] = aimJSON
	fmt.Printf("[anim-rust] aim.json: %d grids with constants, %d control rows\n", nAimGrids, nAimRows)

	masks, nMasks, err := arMasks(a)
	if err != nil {
		return fmt.Errorf("masks: %w", err)
	}
	files["anim/masks.json"] = masks

	skel, err := arSkeleton(a)
	if err != nil {
		return fmt.Errorf("skeleton: %w", err)
	}
	files["anim/skeleton.json"] = skel

	coll, err := arCollision(a)
	if err != nil {
		return fmt.Errorf("soldier-collision: %w", err)
	}
	files["soldier-collision.json"] = coll

	total := 0
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		p := filepath.Join(*out, "common", filepath.FromSlash(k))
		if err := writeFileMk(p, files[k]); err != nil {
			return err
		}
		total += len(files[k])
		fmt.Printf("[anim-rust] %-28s %d bytes\n", "common/"+k, len(files[k]))
	}
	for _, e := range clipErrs {
		fmt.Println("[anim-rust] clip skipped:", e)
	}
	for _, f := range failed {
		fmt.Printf("[anim-rust] tree failed: %v\n", f)
	}
	fmt.Printf("[anim-rust] clips %d | frames %d | trees %d | masks %d | bytes %d | ms %d (bake %d)\n",
		nClips, nFrames, len(trees), nMasks, total, time.Since(t0).Milliseconds(), tClips.Milliseconds())
	return nil
}

func newArCtx(game string, m *mapDef) (*arCtx, error) {
	scratch, err := os.MkdirTemp("", "bc2-anim-rust-*")
	if err != nil {
		return nil, err
	}
	a := &arCtx{game: game, scratch: scratch, trees: map[string]*arTree{}}
	if a.ms, err = openStore(game, scratch, m); err != nil {
		return nil, err
	}
	if a.ws, err = openAnimWeaponStore(game, scratch); err != nil {
		return nil, err
	}
	if a.sk, err = fppLoadSkeleton(a.ms); err != nil {
		return nil, err
	}
	for _, b := range a.sk.bones {
		a.bones = append(a.bones, a3Bone{Name: b.name, Position: append([]float64(nil), b.pos[:]...), Orientation: append([]float64(nil), b.ori[:]...)})
	}
	a.aim = &a3Ctx{world: &a3World{bones: a.bones}}
	return a, nil
}

func arClipsFiles(clips []*arClip) (js, bin []byte, n, frames int, errs []string) {
	var binBuf bytes.Buffer
	sink := newArClipSink(&binBuf)
	for _, c := range clips {
		if c.err != "" {
			errs = append(errs, c.path+" ("+c.typ+"): "+c.err)
			continue
		}
		sink.add(c)
	}
	return sink.finish(), binBuf.Bytes(), sink.n, sink.frames, errs
}

// arClipSink writes the clips.json text and streams the clips.bin floats (arClipsFormat), so a long run need not hold every
// baked clip in memory.
type arClipSink struct {
	sb      strings.Builder
	bin     io.Writer
	floats  int // floats written so far = the offset of the next track
	first   bool
	n       int
	frames  int
	scratch []byte
}

func newArClipSink(bin io.Writer) *arClipSink {
	s := &arClipSink{bin: bin, first: true}
	fm, _ := json.Marshal(arClipsFormat)
	s.sb.WriteString(`{"version":1,"bake_fps":30,"stride":7,"bones":147,"format":` + string(fm) + `,"clips":{`)
	return s
}

// add appends one baked clip (c.err == "").
func (s *arClipSink) add(c *arClip) {
	var dur float64
	var fr int
	loop := []float64{0, 0, 0}
	var tracks map[int][]float64
	if c.aim {
		fr, dur = a3AimPoses, float64(a3AimPoses-1)/a3BakeFPS
		tracks = c.grid
	} else {
		dur, fr = c.baked.duration, c.baked.frames
		if !c.delta && len(c.baked.loopT) == 3 {
			loop = c.baked.loopT
		}
		tracks = c.baked.tracks.m
	}
	bones := make([]int, 0, len(tracks))
	for k := range tracks {
		bones = append(bones, k)
	}
	sort.Ints(bones)
	if !s.first {
		s.sb.WriteByte(',')
	}
	s.first = false
	s.sb.WriteString("\n" + a3Str(c.path) + `:{"type":` + a3Str(c.typ) + `,"delta":` + strconv.FormatBool(c.delta) + `,"aim":` + strconv.FormatBool(c.aim) +
		`,"duration":` + a3Num(dur) + `,"frames":` + strconv.Itoa(fr) + `,"loop_translation":` + a3Floats(loop) + `,"tracks":{`)
	var static []int
	for j, bone := range bones {
		if j > 0 {
			s.sb.WriteByte(',')
		}
		s.sb.WriteString(`"` + strconv.Itoa(bone) + `":` + strconv.Itoa(s.floats))
		v := tracks[bone]
		if arConstTrack(v) {
			static = append(static, bone)
			v = v[:a3Stride]
		}
		s.writeFloats(v)
	}
	s.sb.WriteString(`},"static":[` + a3Join(static) + "]}")
	s.n++
	s.frames += fr
}

func (s *arClipSink) writeFloats(v []float64) {
	s.scratch = s.scratch[:0]
	for _, x := range v {
		s.scratch = binary.LittleEndian.AppendUint32(s.scratch, math.Float32bits(float32(x)))
	}
	s.bin.Write(s.scratch)
	s.floats += len(v)
}

func (s *arClipSink) finish() []byte {
	s.sb.WriteString("\n}}\n")
	return []byte(s.sb.String())
}

// arConstTrack: every frame equals frame 0 as float32 (stored once, lossless).
func arConstTrack(v []float64) bool {
	for i := a3Stride; i < len(v); i++ {
		if float32(v[i]) != float32(v[i%a3Stride]) {
			return false
		}
	}
	return true
}

func arTreesJSON(a *arCtx, trees []*arTree, failed []any, clipInfo map[string]*arClip, lo *arLoad) ([]byte, error) {
	var sb strings.Builder
	notes := []string{
		"one entry per anim tree dbx of Characters/AnimTree/* and Objects/Weapons/Handheld/** (no Facial, KitJoints, Generated), plus map vehicle seat trees and their bases; kind from the file name (1p / 3p / other)",
		"nodes[i] = [type, parent, blend_in, blend_out] of node i of the compiled AnimTreeInfo .res (JS scripts/anim-tree-dump.py:3-7,24): type 1..26 as re:S0126 (1 Animation, 2 If, 3 Selector, 4 WeightFactor, 5 Aim, 6 EnumeratedSwitch, 7 AutoEndingEnumeratedSwitch, 8 TripleState, 9 TimeSynchronizer, 10 TimeSynchronizerToParent, 11 Movement, 12 Movement4Way, 13 Transition, 14 PingPong, 15 AutoEndingLoop, 16 WeaponHandsIk, 17 GenericHandsIk, 18 BoneToBoneIk, 19 TimeController, 20 ProceduralLeaning, 21 Lerp, 22 Turn, 23 RandomSelector, 24 SelectorByPose, 25 XorSelector, 26 Ragdoll); parent = high u16 of word 5 (65535 = none, the root); blend_in / blend_out = f32 at node +0xc / +0x10, seconds, cosine fader 0.5*(1+sin(pi*t - pi/2)) (re:S0127, re:S0281)",
		"nodes_from: the tree whose .res gave the nodes (a tree without its own .res takes its base tree's)",
		"controls = ResultAnimTreeData.Controls {node, clip game path, influence_map game path or null, delta (clip is a DeltaAnimation), base_clip (only when the base tree plays another clip at that node)}; a node can have several controls; a weapon tree's list already holds its replacement clips (the template fallback is resolved)",
		"aim_controls = ResultAnimTreeData.AimControls (AimAnimation clips); baked = controls and aim controls selected for baking (map vehicle seat trees, Characters/AnimTree 3P trees, 3P trees the kit weapons reach and their base trees)",
		"kits: Objects/Soldiers/{RU,US}/[UPG_]{Assault,Demolition,Recon,Support} -> the Objects/Weapons/Handheld partitions the kit dbx references; weapons: weapon partition -> anim trees its dbx references (followed through referenced handheld partitions, 2 levels)",
		"conditions (If / Selector / switch parameter lists, re:S0237-S0239) are not exported",
		"hands_ik (version 2) = every type 16 WeaponHandsIk node of the .res nodes (re:S0129, re:S0279; the 1P weapon trees have one, node 279): {node, child (u16 +0xc4, the HandsIKPose clip node), hands [{hand = HandIndex (0 LeftHand, 1 RightHand, SoldierIKData Hands order), local_position = 3x4 at +0x20 + i*0x50}], weapon_bone_delta = 3x4 at +0xd0, enable_weapon_delta (byte +0x114), enable_weapon_animation (byte +0x115)}; a 3x4 is 12 floats in row-vector order [r00 r01 r02 r10 r11 r12 r20 r21 r22 tx ty tz] in the frame of the weapon bone (WeaponBoneIndex 10 = jntWpn_1), metres; from the same .res as nodes (nodes_from)",
		"controls[i].hands_release (version 3; absent = record mode 0, or the tree's own .res has no records) = clip-info record i of the tree's own .res (record i = Control i): {mode (record +0x40; 1 every hand held, 2 every hand released, 3 / 4 per-hand windows; re:S1002), duration (s, .res part 2 entry i), hands [HandIndex 0 LeftHand, 1 RightHand] = list of windows [a, b, c, d] in normalised clip time (mode 3 / 4)}. Hold v of a hand at time t (re:S1008): 1 outside every (a, d); in the first window with a < t < d: (b - t) / (b - a) for t < b, 0 for b <= t <= c, (t - c) / (d - c) for t > c. Per frame each hand's strength (from 1) = clamp(strength - (1 - v) * clip weight, 0, 1) over the playing clips with weight >= 0.01 (re:S1009, re:S1010)",
		"clip_playback: type 1 nodes from nodes_from, joined to controls by node. Raw loop_mode (+0x24: 0 clamp, 1 wrap, 2 inherit) and reentry_mode (+0x28: 0 disables the frame-gap reset, 1 enables it, 2 inherit). scaled_time_parameter (+0x30) supplies a positive duration override in seconds; phase_output_parameter (+0x32) receives the current phase. Negative parameter indices are unbound (re:S0127). Optional time_record is from part 2 of nodes_from, at the compiled animation index (+0x20): duration in seconds, then the denominators used by time-state modes 3 and 4 (re:S1006). Runtime animation replacement can remap this record.",
	}
	nb, _ := json.Marshal(notes)
	sb.WriteString(`{"version":3,"notes":` + string(nb) + `,"trees":[`)
	for ti, t := range trees {
		if ti > 0 {
			sb.WriteByte(',')
		}
		var baseCtl map[int][]string
		if t.base != "" {
			if bt, err := a.tree(t.base); err == nil {
				baseCtl = map[int][]string{}
				for _, bc := range bt.controls {
					baseCtl[bc.node] = append(baseCtl[bc.node], bc.clip)
				}
			}
		}
		hdr := &arObj{}
		hdr.set("tree", t.name)
		hdr.set("kind", arKind(t.name))
		hdr.set("baked", t.baked)
		hdr.set("type", t.typ)
		hdr.set("base_tree", nilIfEmpty(t.base))
		hdr.set("node_count", t.nodeCount)
		hdr.set("nodes_from", nilIfEmpty(t.nodesFrom))
		hdr.set("effect_influence_maps", t.effectMaps)
		hdr.set("replacement_list", t.replacement)
		hdr.set("aim_controls", t.aim)
		hdr.set("hands_ik", arHandsIkJSON(t.nodes))
		playback := []*arClipPlayback{}
		for _, n := range t.nodes {
			if n.playback != nil {
				playback = append(playback, n.playback)
			}
		}
		hdr.set("clip_playback", playback)
		hb, err := json.Marshal(hdr)
		if err != nil {
			return nil, err
		}
		sb.WriteString("\n" + strings.TrimSuffix(string(hb), "}") + `,"nodes":[`)
		for i, n := range t.nodes {
			if i > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, "[%d,%d,%s,%s]", n.typ, n.parent, strconv.FormatFloat(float64(n.blendIn), 'g', -1, 32), strconv.FormatFloat(float64(n.blendOut), 'g', -1, 32))
		}
		sb.WriteString(`],"controls":[`)
		seen := map[int]int{}
		for i, c := range t.controls {
			if i > 0 {
				sb.WriteByte(',')
			}
			row := &arObj{}
			row.set("node", c.node)
			row.set("clip", c.clip)
			row.set("influence_map", nilIfEmpty(c.infl))
			typ := ""
			if ci := clipInfo[strings.ToLower(c.clip)]; ci != nil {
				typ = ci.typ
			} else if e := a.info(c.clip + ".res"); e != nil {
				typ = e.Type
			}
			row.set("delta", typ == "DeltaAnimation")
			if c.release != nil {
				row.set("hands_release", arReleaseJSON(c.release))
			}
			if baseCtl != nil {
				k := seen[c.node]
				seen[c.node]++
				if bl := baseCtl[c.node]; k < len(bl) && !strings.EqualFold(bl[k], c.clip) {
					row.set("base_clip", bl[k])
				}
			}
			rb, _ := json.Marshal(row)
			sb.WriteString("\n" + string(rb))
		}
		sb.WriteString("]}")
	}
	fb, _ := json.Marshal(failed)
	kb, _ := json.Marshal(lo.kits)
	wb, _ := json.Marshal(lo.weapons)
	sb.WriteString("\n],\"kits\":" + string(kb) + ",\n\"weapons\":" + string(wb) + ",\n\"failed_trees\":" + string(fb) + "}\n")
	return []byte(sb.String()), nil
}

// arHandsIkJSON: the trees.json `hands_ik` rows of the type 16 nodes (empty list when the tree has none).
func arHandsIkJSON(nodes []arNode) []any {
	f12 := func(v [12]float32) []arF32 {
		out := make([]arF32, 12)
		for i, x := range v {
			out[i] = arF32(x)
		}
		return out
	}
	out := []any{}
	for i, n := range nodes {
		if n.handsIk == nil {
			continue
		}
		hands := []any{}
		for _, h := range n.handsIk.hands {
			row := &arObj{}
			row.set("hand", h.hand)
			row.set("local_position", f12(h.localPosition))
			hands = append(hands, row)
		}
		o := &arObj{}
		o.set("node", i)
		o.set("child", n.handsIk.child)
		o.set("hands", hands)
		o.set("weapon_bone_delta", f12(n.handsIk.weaponBoneDelta))
		o.set("enable_weapon_delta", n.handsIk.enableWeaponDelta)
		o.set("enable_weapon_animation", n.handsIk.enableWeaponAnimation)
		out = append(out, o)
	}
	return out
}

// arReleaseJSON: the trees.json `hands_release` object of one control.
func arReleaseJSON(r *arRelease) *arObj {
	hands := [][][4]arF32{}
	for _, windows := range r.hands {
		list := [][4]arF32{}
		for _, w := range windows {
			list = append(list, [4]arF32{arF32(w[0]), arF32(w[1]), arF32(w[2]), arF32(w[3])})
		}
		hands = append(hands, list)
	}
	o := &arObj{}
	o.set("mode", r.mode)
	o.set("duration", arF32(r.duration))
	o.set("hands", hands)
	return o
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func arPadded(raw []byte) bool {
	for i := 12; i+4 <= len(raw); i += 16 {
		if binary.BigEndian.Uint32(raw[i:]) != 0xCDCDCDCD {
			return false
		}
	}
	return true
}

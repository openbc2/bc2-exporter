package main

// Port of the earlier browser prototype (+ soldier_kits.py): eight soldier models (team x kit) with baked clips and seats ->
// soldiers.json, soldiers.bin, soldier_textures/. The T2 material meta (soldiermat.json) is built in process (t2SoldiersBuild); --t2 overrides it.

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"bc2export/internal/meshfmt"
	"bc2export/internal/shaderdb"
	"bc2export/internal/shsurvey"
)

// worldSoldierSeatMaps are the further maps searched for vehicle blueprints and seat clips after the map itself (the PBL is only in MP_004,
// the Cobra and Humvee in Oasis).
var worldSoldierSeatMaps = []string{"oasis", "mp_004"}

const (
	solSkeleton    = "Characters/Skeletons/ske01"
	solBakeFPS     = 30
	solDeathFolder = "Characters/Animations/BSet_Rif/3P"
)

var solAnimations = [][2]string{
	{"run", "Characters/Animations/BSet_Rif/3P/RunForward"},
	{"idle", "Characters/Animations/BSet_Rif/3P/StandIdle"},
}

var solDeathClips = []struct {
	name  string
	clips []string
}{
	{"standing", []string{"Death_Standing_1", "Death_Standing_2", "Death_Standing_3", "Death_Standing_4", "Death_Standing_5", "Death_Standing_6",
		"Death_Standing_8", "Death_Standing_9", "Death_Standing_10", "Death_Standing_11"}},
	{"knife", []string{"Death_StandingKnife01", "Death_StandingKnife02", "Death_StandingKnife03", "Death_StandingKnife04"}},
	{"crouch", []string{"Death_CrouchKnife01", "Death_CrouchKnife02", "Death_CrouchKnife03"}},
}

var solClipSets = []string{"Rif", "Hg", "AT", "Hgr"}

var solClipStates = [][2]string{{"run", "RunForward"}, {"idle", "StandIdle"}, {"crouch_idle", "CrouchIdle"}, {"shuffle", "ShuffleFwd"}}

var solStrafe = []struct {
	state, clip string
	axis, sign  int
}{
	{"run_back", "RunBackward", 2, -1}, {"run_left", "RunLeft1", 0, 1}, {"run_right", "RunRight1", 0, -1},
	{"shuffle_back", "ShuffleBwd", 2, -1}, {"shuffle_left", "ShuffleLeft1", 0, 1}, {"shuffle_right", "ShuffleRight1", 0, -1},
}

// solStrafe2 are the alternate strafe clips (Left2 / Right2), baked after solStrafe so every older clip keeps its place.
var solStrafe2 = []struct {
	state, clip, fallback string
	axis, sign            int
}{
	{"run_left2", "RunLeft2", "run_left", 0, 1}, {"run_right2", "RunRight2", "run_right", 0, -1},
	{"shuffle_left2", "ShuffleLeft2", "shuffle_left", 0, 1}, {"shuffle_right2", "ShuffleRight2", "shuffle_right", 0, -1},
}

var (
	solNotCharacterColour = regexp.MustCompile(`(?i)(_nm?$|^nm_|_s$|occlusion|^ocrgb|mask|^msk_|dirtmap|detail|camo|noise)`)
	solNotDrawn           = regexp.MustCompile(`(?i)(glass|visor|eyelash|eyelahes)`)
	solGearSubset         = regexp.MustCompile(`(?i)^(kitJoint\d+)_(RPG7|M136)`)
)

var solKits = []string{"assault", "demolition", "recon", "support"}
var solKitFiles = map[string]string{"assault": "Assault", "demolition": "Demolition", "recon": "Recon", "support": "Support"}
var solTeams = []string{"RU", "US"}

// ---- sums as Python 3.12+ does them

func solSum(vals ...float64) float64 {
	var s animSum
	for _, v := range vals {
		s.add(v)
	}
	return s.result()
}

// ---- curves and baking

type solCurve struct {
	format          string
	size, degree    int
	knots, controls []float64
}

func solCurveOf(v any) *solCurve {
	d := asMap(asMap(v)["CurveData"])
	return &solCurve{format: asStr(d["format"]), size: omInt(d["dimension"]), degree: omInt(d["degree"]),
		knots: solFloats(d["knots"]), controls: solFloats(d["controls"])}
}

func solSlice(v []float64, a, b int) []float64 {
	a, b = max(0, min(a, len(v))), max(0, min(b, len(v)))
	return v[a:b]
}

// sample is sample_curve: constants, identity, or a B-spline whose control i ends at knot i.
func (cv *solCurve) sample(t float64, fallback, identity []float64) []float64 {
	if cv.format == "DaIdentity" && identity != nil {
		return identity
	}
	if cv.format == "DaIdentity" || len(cv.controls) == 0 {
		return fallback
	}
	size := cv.size
	if len(cv.knots) == 0 {
		return solSlice(cv.controls, 0, size)
	}
	count := len(cv.knots)
	degree := cv.degree
	span := count - 1
	for k := 0; k < count; k++ {
		if t <= cv.knots[k] {
			span = k
			break
		}
	}
	if count == 1 || degree == 0 {
		return solSlice(cv.controls, span*size, (span+1)*size)
	}
	knot := func(i int) float64 { return cv.knots[max(0, min(i-1, count-1))] }
	control := func(i int) []float64 {
		i = max(0, min(i, count-1))
		return solSlice(cv.controls, i*size, (i+1)*size)
	}
	points := make([][]float64, degree+1)
	for j := range points {
		points[j] = append([]float64(nil), control(span-degree+j)...)
	}
	for r := 1; r <= degree; r++ {
		for j := degree; j >= r; j-- {
			index := span - degree + j
			low, high := knot(index), knot(index+degree-r+1)
			alpha := 1.0
			if high > low {
				alpha = (t - low) / (high - low)
			}
			prev, cur := points[j-1], points[j]
			next := make([]float64, min(len(prev), len(cur)))
			for i := range next {
				a, b := prev[i], cur[i]
				next[i] = a + float64((b-a)*alpha)
			}
			points[j] = next
		}
	}
	return points[degree]
}

func solNormalised(v []float64) []float64 {
	sq := make([]float64, len(v))
	for i, x := range v {
		sq[i] = x * x
	}
	length := math.Sqrt(solSum(sq...))
	if length == 0 {
		length = 1.0
	}
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = x / length
	}
	return out
}

type solBone struct {
	name     string
	parent   int
	position []float64
	orient   []float64
	doc      map[string]any
}

type solBaked struct {
	duration any
	frames   int
	order    []int // bone numbers in track order
	tracks   map[int][]float64
	loop     any
}

// bake is bake(): the clip sampled at 30 fps as local bone poses [px py pz qx qy qz qw] per frame.
func solBake(doc map[string]any, bones []solBone, literalIdentity bool) (*solBaked, error) {
	tree := asMap(doc["tree"])
	anims := wlList(tree["Animations"])
	groups := wlList(tree["TrackGroups"])
	if len(anims) == 0 || len(groups) == 0 {
		return nil, fmt.Errorf("clip without animation or track group")
	}
	durationV := asMap(anims[0])["Duration"]
	duration := pyF(durationV)
	frames := max(2, int(math.RoundToEven(duration*solBakeFPS))+1)
	byName := map[string]int{}
	for n, b := range bones {
		byName[b.name] = n
	}
	group := asMap(groups[0])
	res := &solBaked{duration: durationV, frames: frames, tracks: map[int][]float64{}, loop: group["LoopTranslation"]}
	var zero, ident []float64
	if literalIdentity {
		zero, ident = []float64{0, 0, 0}, []float64{0, 0, 0, 1}
	}
	for _, tv := range wlList(group["TransformTracks"]) {
		track := asMap(tv)
		number, ok := byName[asStr(track["Name"])]
		if !ok {
			continue
		}
		if _, seen := res.tracks[number]; seen {
			continue
		}
		pos, ori := solCurveOf(track["PositionCurve"]), solCurveOf(track["OrientationCurve"])
		values := make([]float64, 0, frames*7)
		var previous []float64
		for frame := 0; frame < frames; frame++ {
			t := duration * float64(frame) / float64(frames-1)
			position := pos.sample(t, bones[number].position, zero)
			orientation := solNormalised(ori.sample(t, bones[number].orient, ident))
			if previous != nil {
				prods := make([]float64, 0, 4)
				for i := 0; i < len(previous) && i < len(orientation); i++ {
					prods = append(prods, previous[i]*orientation[i])
				}
				if solSum(prods...) < 0 {
					for i := range orientation {
						orientation[i] = -orientation[i]
					}
				}
			}
			previous = orientation
			values = append(values, position...)
			values = append(values, orientation...)
		}
		res.order = append(res.order, number)
		res.tracks[number] = values
	}
	return res, nil
}

func (b *solBaked) trackSet() map[int]bool {
	s := map[int]bool{}
	for k := range b.tracks {
		s[k] = true
	}
	return s
}

func solSameSet(a, b map[int]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// ---- kits (soldier_kits.py)

type solKit struct {
	category string
	meshes   []string
	gear     [][2]string // mesh game path, bone
	defaults []string
	unlocks  []string
}

func solInstanceOf(doc any, typ string) (map[string]any, error) {
	for _, part := range dbxTree(doc) {
		for _, ch := range wlList(asMap(part)["children"]) {
			if m := asMap(ch); asStr(asMap(m["attrs"])["type"]) == typ {
				return m, nil
			}
		}
	}
	return nil, fmt.Errorf("no instance of %s", typ)
}

func solFieldMap(inst map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, ch := range wlList(inst["children"]) {
		c := asMap(ch)
		if t := c["tag"]; t == "field" || t == "array" || t == "complex" {
			out[asStr(asMap(c["attrs"])["name"])] = c
		}
	}
	return out
}

func solSubMap(item any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, ch := range wlList(asMap(item)["children"]) {
		c := asMap(ch)
		out[asStr(asMap(c["attrs"])["name"])] = c
	}
	return out
}

func solRefAttr(n map[string]any) string { return asStr(asMap(n["attrs"])["ref"]) }

func solPartitionOf(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[:i]
	}
	return ref
}

func (e *solExport) readKit(team, kit string, meshPaths map[string]string) (*solKit, error) {
	doc, err := e.dbxDoc("Objects/Soldiers/" + team + "/" + kit)
	if err != nil {
		return nil, err
	}
	inst, err := solInstanceOf(doc, "GameSharedResources.SoldierEntityData")
	if err != nil {
		return nil, err
	}
	entity := solFieldMap(inst)
	k := &solKit{category: asStr(entity["Category"]["text"])}
	for _, item := range wlList(entity["Meshes3p"]["children"]) {
		sub := solSubMap(item)
		path, ok := meshPaths[solPartitionOf(solRefAttr(sub["Mesh"]))]
		if !ok {
			return nil, fmt.Errorf("%s/%s: mesh %s not in the mesh index", team, kit, solRefAttr(sub["Mesh"]))
		}
		k.meshes = append(k.meshes, path)
	}
	for _, item := range wlList(entity["HidableMeshParts"]["children"]) {
		sub := solSubMap(item)
		ref := solRefAttr(sub["WeaponMesh"])
		if ref == "null" {
			continue
		}
		path, ok := meshPaths[solPartitionOf(ref)]
		if !ok {
			return nil, fmt.Errorf("%s/%s: gear mesh %s not in the mesh index", team, kit, ref)
		}
		k.gear = append(k.gear, [2]string{path, asStr(sub["BoneName"]["text"])})
	}
	for _, item := range wlList(entity["Weapons"]["children"]) {
		if r := solRefAttr(asMap(item)); r != "null" {
			k.defaults = append(k.defaults, r)
		}
	}
	for _, item := range wlList(entity["WeaponUnlocks"]["children"]) {
		k.unlocks = append(k.unlocks, solRefAttr(solSubMap(item)["Weapon"]))
	}
	return k, nil
}

func solFolderOf(ref string) (string, error) {
	parts := strings.Split(ref, "/")
	for i, p := range parts {
		if p == "handheld" && i+1 < len(parts) {
			if parts[i+1] == "beach" && i+2 < len(parts) {
				return parts[i+1] + "/" + parts[i+2], nil
			}
			return parts[i+1], nil
		}
	}
	return "", fmt.Errorf("weapon ref %s has no handheld folder", ref)
}

type solWeaponRow struct {
	kit     string // "" = None
	folders []string
}

var solCategoryKit = map[string]string{"KCAssault": "assault", "KCDemolition": "demolition", "KCRecon": "recon", "KCSupport": "support"}

// weaponInstances is read_instances reduced to what weapon_kits uses: kill key (Name) -> files of its SoldierWeaponData instances.
func (e *solExport) weaponInstances() (map[string][]string, error) {
	found := map[string][]string{}
	const prefix = "objects/weapons/"
	for _, info := range e.ctx.st.all {
		low := strings.ToLower(info.Name)
		if !strings.HasPrefix(low, prefix) || !strings.HasSuffix(low, ".dbx") {
			continue
		}
		raw, err := e.ctx.st.read(info.Name)
		if err != nil || !strings.HasPrefix(string(raw[:min(8, len(raw))]), "{binary}") || !strings.Contains(string(raw), "SoldierWeaponData") {
			continue
		}
		doc, err := solDbxDecode(raw, info)
		if err != nil {
			return nil, err
		}
		file := info.Name[len(prefix):]
		for _, part := range dbxTree(doc) {
			for _, ch := range wlList(asMap(part)["children"]) {
				inst := asMap(ch)
				if asStr(asMap(inst["attrs"])["type"]) != "GameSharedResources.SoldierWeaponData" {
					continue
				}
				fm := map[string]map[string]any{}
				for _, c := range wlList(inst["children"]) {
					cm := asMap(c)
					if t := cm["tag"]; t == "field" || t == "array" {
						fm[asStr(asMap(cm["attrs"])["name"])] = cm
					}
				}
				name, ok := fm["Name"]["text"].(string)
				if !ok {
					return nil, fmt.Errorf("%s: SoldierWeaponData without Name", info.Name)
				}
				found[name] = append(found[name], file)
			}
		}
	}
	return found, nil
}

func solKeyFolder(file string) string {
	parts := strings.Split(file, "/")
	folder := strings.ToLower(parts[1])
	if folder == "beach" {
		return folder + "/" + strings.ToLower(parts[2])
	}
	return folder
}

// ---- primitives

type solPrim struct {
	stem, subset, shader string
	positions, normals   []float64
	slots                map[int][]float64
	colourSlot           int
	hasColour            bool
	joints               []int
	weights              []float64
	indices              []int
	uvOffsets            []int
	normalOffset         int
	program              int // -1: none
	colour               int // -1: None
	gear                 string
	raw                  []byte // source vertex records (rawStride bytes each), GLB vertex order
	rawStride            int
	geo                  t2sGeoReq // the name-table subset key and bones per vertex (rowByGeometry)
}

// solElemSlots: per vertex the original vertex declaration as solElemSlots float4 by usage index (D3D9 expansion, missing lanes 0,0,0,1).
const solElemSlots = 10 // the max usage index of a Standard row's stream-0 declaration is 9 (re:S2630)

var solElemBytes = map[string]int{"FLOAT1": 4, "FLOAT2": 8, "FLOAT3": 12, "FLOAT4": 16, "FLOAT16_2": 4, "FLOAT16_4": 8, "UBYTE4": 4, "UBYTE4N": 4,
	"D3DCOLOR": 4, "SHORT2": 4, "SHORT4": 8, "SHORT2N": 4, "SHORT4N": 8, "USHORT2N": 4, "USHORT4N": 8}

// solDecodeElement is the D3D9 declaration type expansion of one element at o (missing lanes 0, 0, 0, 1).
func solDecodeElement(d []byte, o int, typ string) ([4]float64, error) {
	v := [4]float64{0, 0, 0, 1}
	u16 := func(k int) float64 { return float64(binary.LittleEndian.Uint16(d[o+2*k:])) }
	s16 := func(k int) float64 { return float64(int16(binary.LittleEndian.Uint16(d[o+2*k:]))) }
	n := map[string]int{"FLOAT1": 1, "FLOAT2": 2, "FLOAT3": 3, "FLOAT4": 4, "FLOAT16_2": 2, "FLOAT16_4": 4, "UBYTE4": 4, "UBYTE4N": 4,
		"D3DCOLOR": 4, "SHORT2": 2, "SHORT4": 4, "SHORT2N": 2, "SHORT4N": 4, "USHORT2N": 2, "USHORT4N": 4}[typ]
	if n == 0 {
		return v, fmt.Errorf("vertex element type %s not supported", typ)
	}
	for k := 0; k < n; k++ {
		switch typ {
		case "FLOAT1", "FLOAT2", "FLOAT3", "FLOAT4":
			v[k] = meshfmt.F32At(d, o+4*k)
		case "FLOAT16_2", "FLOAT16_4":
			v[k] = meshfmt.HalfAt(d, o+2*k)
		case "UBYTE4":
			v[k] = float64(d[o+k])
		case "UBYTE4N":
			v[k] = float64(d[o+k]) / 255
		case "D3DCOLOR":
			v[k] = float64(d[o+[4]int{2, 1, 0, 3}[k]]) / 255
		case "SHORT2", "SHORT4":
			v[k] = s16(k)
		case "SHORT2N", "SHORT4N":
			v[k] = s16(k) / 32767
		case "USHORT2N", "USHORT4N":
			v[k] = u16(k) / 65535
		}
	}
	return v, nil
}

func (e *solExport) loadPrimitives(stem string, stats *int) ([]*solPrim, error) {
	doc, bin, err := e.glbMesh(stem)
	if err != nil {
		return nil, err
	}
	nodes := wlList(omGet(doc, "nodes"))
	var lod0 any
	for _, i := range wlList(omGet(wlList(omGet(doc, "scenes"))[0], "nodes")) {
		if omGet(nodes[omInt(i)], "name") == "lod0" {
			lod0 = nodes[omInt(i)]
		}
	}
	if lod0 == nil {
		return nil, fmt.Errorf("%s: no lod0 root", stem)
	}
	var list []any
	for _, i := range wlList(omGet(lod0, "children")) {
		list = append(list, nodes[omInt(i)])
	}
	if len(list) == 0 {
		list = []any{lod0}
	}
	var result []*solPrim
	for _, node := range list {
		meshIdx := omGet(node, "mesh")
		if meshIdx == nil {
			continue
		}
		for _, pv := range wlList(omGet(wlList(omGet(doc, "meshes"))[omInt(meshIdx)], "primitives")) {
			extras := omGet(pv, "extras")
			extrasMap, _ := extras.(*omap)
			subsetFull := asStr(omGet(extras, "subset"))
			if strings.Contains(strings.ToLower(subsetFull), "zonly") {
				continue
			}
			attrs := omGet(pv, "attributes")
			acc := func(name string) ([]float64, error) { return solAccessor(doc, bin, omInt(omGet(attrs, name))) }
			positions, err := acc("POSITION")
			if err != nil {
				return nil, err
			}
			count := len(positions) / 3
			var normals []float64
			if omGet(attrs, "NORMAL") != nil {
				if normals, err = acc("NORMAL"); err != nil {
					return nil, err
				}
			} else {
				for i := 0; i < count; i++ {
					normals = append(normals, 0.0, 1.0, 0.0)
				}
			}
			idx, err := solAccessor(doc, bin, omInt(omGet(pv, "indices")))
			if err != nil {
				return nil, err
			}
			boneIndex, err := acc("_BONE_INDEX_0")
			if err != nil {
				return nil, err
			}
			boneWeight, err := acc("_BONE_WEIGHT_0")
			if err != nil {
				return nil, err
			}
			var skeletonIDs []int
			for _, v := range wlList(omGet(extras, "bone_palette")) {
				skeletonIDs = append(skeletonIDs, omInt(v))
			}
			attrMap, _ := omGet(extras, "attribute_map").(*omap)
			if attrMap == nil {
				return nil, fmt.Errorf("%s: no attribute_map", stem)
			}
			slots := map[int][]float64{}
			// TEXCOORD_ entries first (a stable sort on "not startswith TEXCOORD_")
			for pass := 0; pass < 2; pass++ {
				for i, name := range attrMap.keys {
					if strings.HasPrefix(name, "TEXCOORD_") != (pass == 0) {
						continue
					}
					if !(strings.HasPrefix(name, "TEXCOORD_") || strings.HasPrefix(name, "_UV1D_")) {
						continue
					}
					off := omGet(attrMap.vals[i], "offset")
					if off == nil || omGet(attrs, name) == nil {
						continue
					}
					o := omInt(off)
					if _, ok := slots[o]; !ok {
						if slots[o], err = acc(name); err != nil {
							return nil, err
						}
					}
				}
			}
			colourSlot, hasColour := 0, false
			var uvOffsets []int
			for o := range slots {
				uvOffsets = append(uvOffsets, o)
			}
			sort.Ints(uvOffsets)
			if f := omGet(omGet(attrMap, "TANGENT"), "follows_uv_offset"); f != nil {
				if _, ok := slots[omInt(f)]; ok {
					colourSlot, hasColour = omInt(f), true
				}
			}
			if !hasColour && len(uvOffsets) > 0 {
				colourSlot, hasColour = uvOffsets[0], true
			}
			joints := make([]int, 0, count*4)
			weights := make([]float64, 0, count*4)
			for v := 0; v < count; v++ {
				rowI, rowW := boneIndex[v*4:v*4+4], boneWeight[v*4:v*4+4]
				total := solSum(rowW...)
				if total == 0 {
					total = 1.0
				}
				for k := 0; k < 4; k++ {
					joints = append(joints, skeletonIDs[int(rowI[k])])
					weights = append(weights, rowW[k]/total)
				}
			}
			*stats += count
			iv := make([]int, len(idx))
			for i, v := range idx {
				iv[i] = int(v)
			}
			shader := "None"
			if s, ok := omGet(extras, "shader").(string); ok {
				shader = s
			}
			var raw []byte
			rawStride := 0
			if ri := omGet(extras, "raw_vertices"); ri != nil {
				vals, err := solAccessor(doc, bin, omInt(ri))
				if err != nil {
					return nil, err
				}
				rawStride = omInt(omGet(extras, "raw_stride"))
				if rawStride <= 0 || len(vals) != rawStride*count {
					return nil, fmt.Errorf("%s: raw vertices %d bytes, stride %d, %d vertices", stem, len(vals), rawStride, count)
				}
				raw = make([]byte, len(vals))
				for i, v := range vals {
					raw[i] = byte(v)
				}
			}
			result = append(result, &solPrim{stem: stem, subset: subsetFull[strings.LastIndex(subsetFull, "|")+1:], shader: shader,
				positions: positions, normals: normals, slots: slots, colourSlot: colourSlot, hasColour: hasColour,
				joints: joints, weights: weights, indices: iv, uvOffsets: uvOffsets,
				normalOffset: omInt(omGet(omGet(attrMap, "NORMAL"), "offset")), program: -1, colour: -1, raw: raw, rawStride: rawStride,
				geo: t2sGeoOf(stem, extrasMap)})
		}
	}
	return result, nil
}

// ---- the T2 material meta

type solPrograms struct {
	doc                       *omap
	lib                       *solTextures
	programs, materials       map[string]int
	programsOut, materialsOut []any
	slotsOf                   map[int][]int // programs_out index -> slot offsets
	keyOf                     map[string]string
}

func newSolPrograms(b []byte, lib *solTextures) (*solPrograms, error) {
	v, err := solParseOrdered(b)
	if err != nil {
		return nil, err
	}
	doc := v.(*omap)
	any1 := false
	progs := omGet(doc, "programs").(*omap)
	for _, p := range progs.vals {
		if _, ok := p.(*omap).get("validated"); ok {
			any1 = true
		}
	}
	if !any1 {
		return nil, fmt.Errorf("soldiermat.json has no validation result: run tools/soldier_materials.py")
	}
	return &solPrograms{doc: doc, lib: lib, programs: map[string]int{}, materials: map[string]int{}, slotsOf: map[int][]int{}, keyOf: matKeyIndex(ojMap(omGet(doc, "keys")))}, nil
}

// materialFor is Programs.material_for: the index into the materials list, or -1 and why not.
func (p *solPrograms) materialFor(dbKey string, uvOffsets []int, normalOffset int) (int, string, error) {
	offs := make([]string, len(uvOffsets))
	for i, o := range uvOffsets {
		offs[i] = strconv.Itoa(o)
	}
	entry, _ := omGet(omGet(p.doc, "keys"), dbKey+"#"+strings.Join(offs, ",")+"#"+strconv.Itoa(normalOffset)).(*omap)
	if entry == nil {
		return -1, "not in soldiermat.json", nil
	}
	matID, ok := entry.get("material")
	if !ok {
		return -1, "program unsupported", nil
	}
	material := omGet(omGet(p.doc, "materials"), matID.(string)).(*omap)
	progID := omGet(material, "program").(string)
	program := omGet(omGet(p.doc, "programs"), progID).(*omap)
	if v, _ := omGet(program, "validated").(bool); !v {
		return -1, "program not validated", nil
	}
	texs := omGet(material, "textures").(*omap)
	for _, t := range texs.vals {
		if !p.lib.has(t.(string)) || !p.lib.loadable(t.(string)) {
			return -1, "texture not loadable", nil
		}
	}
	if _, ok := p.materials[matID.(string)]; !ok {
		if _, ok := p.programs[progID]; !ok {
			p.programs[progID] = len(p.programsOut)
			var slots []int
			for _, s := range wlList(omGet(program, "slots")) {
				slots = append(slots, omInt(s))
			}
			p.slotsOf[len(p.programsOut)] = slots
			p.programsOut = append(p.programsOut, om("id", progID, "statements", omGet(program, "statements"), "outputs", omGet(program, "outputs"),
				"slots", omGet(program, "slots"), "world", omGet(program, "world"), "registers", omGet(program, "registers")))
		}
		p.materials[matID.(string)] = len(p.materialsOut)
		tex := newOmap()
		for i, r := range texs.keys {
			n, err := p.lib.use(texs.vals[i].(string))
			if err != nil {
				return -1, "", err
			}
			tex.set(r, n)
		}
		p.materialsOut = append(p.materialsOut, om("id", matID, "key", p.matKey(matID.(string)), "program", p.programs[progID], "textures", tex, "srgb", omGet(material, "srgb")))
	}
	return p.materials[matID.(string)], "", nil
}

// drawOf is the original draw of a primitive from soldiermat.json keys: the db.vs index of the row the client draws its subset with,
// that row's vertex declaration (stream 0) and render state; vs -1 and why when there is none.
func (p *solPrograms) drawOf(dbKey string, uvOffsets []int, normalOffset int) (int, []any, any, string) {
	offs := make([]string, len(uvOffsets))
	for i, o := range uvOffsets {
		offs[i] = strconv.Itoa(o)
	}
	entry, _ := omGet(omGet(p.doc, "keys"), dbKey+"#"+strings.Join(offs, ",")+"#"+strconv.Itoa(normalOffset)).(*omap)
	if entry == nil {
		return -1, nil, nil, "no t2-soldiers key"
	}
	if omGet(entry, "vs_db") == nil {
		why := "no row"
		if u := omGet(entry, "unsupported"); u != nil {
			why = asStr(u)
		}
		return -1, nil, nil, why
	}
	return omInt(omGet(entry, "vs_db")), wlList(omGet(entry, "decl")), omGet(entry, "state"), ""
}

// solDirectSample is one texture read of a generated program: tx(uT<register>,<u>,<v>).
var (
	solSampleCall   = regexp.MustCompile(`tx\(uT(\d+),([^,()]+),([^,()]+)\)`)
	solSampleDirect = regexp.MustCompile(`^s(\d+)\.x,s(\d+)\.y$`)
)

// sampleSlot is the uv offset at which the original program of a primitive reads the texture `path`, or -1. A primitive drawn without its program
// (not validated, texture not loadable) shows one picked texture; the original reads it with the uv set its shader names, which is not always the set
// the tangent follows (hand grenades on the US vests: tangent set 40, HandGrenade_C read at 44; with 40 the smiley tile of the pin tab covers every
// body segment). Only a plain read counts (tx(uT<r>,s<o>.x,s<o>.y), every read of that texture at the same offset): a scaled read (s40*15 detail
// tiles) or two offsets leave the caller's choice.
func (p *solPrograms) sampleSlot(dbKey string, uvOffsets []int, normalOffset int, path string) int {
	offs := make([]string, len(uvOffsets))
	for i, o := range uvOffsets {
		offs[i] = strconv.Itoa(o)
	}
	entry, _ := omGet(omGet(p.doc, "keys"), dbKey+"#"+strings.Join(offs, ",")+"#"+strconv.Itoa(normalOffset)).(*omap)
	if entry == nil {
		return -1
	}
	matID, ok := entry.get("material")
	if !ok {
		return -1
	}
	material, _ := omGet(omGet(p.doc, "materials"), matID.(string)).(*omap)
	if material == nil {
		return -1
	}
	texs, _ := omGet(material, "textures").(*omap)
	progID, _ := omGet(material, "program").(string)
	program, _ := omGet(omGet(p.doc, "programs"), progID).(*omap)
	if texs == nil || program == nil {
		return -1
	}
	registers := map[string]bool{}
	for i, r := range texs.keys {
		if t, _ := texs.vals[i].(string); strings.EqualFold(t, path) {
			registers[r] = true
		}
	}
	slot := -1
	for _, st := range wlList(omGet(program, "statements")) {
		text, _ := st.(string)
		for _, m := range solSampleCall.FindAllStringSubmatch(text, -1) {
			if !registers[m[1]] {
				continue
			}
			d := solSampleDirect.FindStringSubmatch(m[2] + "," + m[3])
			if d == nil || d[1] != d[2] {
				return -1
			}
			o, _ := strconv.Atoi(d[1])
			if slot >= 0 && slot != o {
				return -1
			}
			slot = o
		}
	}
	return slot
}

// ---- the build

type solBuild struct {
	out          []float32
	indexOut     []uint32
	lib          *solTextures
	programs     *solPrograms
	shaders      map[string]*material // lower-case db key -> shader
	exports      []*solExport
	skeleton     []solBone
	animated     map[int]bool
	animations   *omap
	vertexTotals int
	skipped      []any // primitives without an original draw: {model, subset, shader, why}
}

func (b *solBuild) appendTracks(baked *solBaked) *omap {
	tracks := newOmap()
	for _, bone := range baked.order {
		tracks.set(strconv.Itoa(bone), len(b.out))
		for _, v := range baked.tracks[bone] {
			b.out = append(b.out, float32(v))
		}
	}
	return tracks
}

func (b *solBuild) characterColour(shader *material) (int, string, error) {
	if shader == nil {
		return -1, "", nil
	}
	var candidates, named []string
	for _, k := range shader.TexOrder {
		path := shader.Textures[k]
		if !(b.lib.has(path) && b.lib.loadable(path)) {
			continue
		}
		if solNotCharacterColour.MatchString(path[strings.LastIndex(path, "/")+1:]) {
			continue
		}
		candidates = append(candidates, path)
		if strings.HasSuffix(strings.ToLower(path), "_c") {
			named = append(named, path)
		}
	}
	pick := ""
	switch {
	case len(named) > 0:
		pick = named[0]
	case len(candidates) > 0:
		pick = candidates[0]
	default:
		return -1, "", nil
	}
	n, err := b.lib.use(pick)
	return n, pick, err
}

func (b *solBuild) buildModel(e *solExport, name string, kit *solKit) (*omap, error) {
	var prims []*solPrim
	vertexStats := 0
	for _, mesh := range kit.meshes {
		ps, err := e.loadPrimitives(mesh, &vertexStats)
		if err != nil {
			return nil, err
		}
		prims = append(prims, ps...)
	}
	gearModels := map[string]string{}
	for _, g := range kit.gear {
		m := g[0][strings.LastIndex(g[0], "/")+1:]
		gearModels[g[1]] = strings.ToLower(strings.TrimSuffix(m, "_Mesh3p"))
	}
	wanted := map[int]bool{}
	var kept []*solPrim
	for _, p := range prims {
		why := solNotDrawn.MatchString(p.shader + " " + p.subset)
		material := -1
		if !why {
			m, _, err := b.programs.materialFor(p.stem+"/"+p.shader, p.uvOffsets, p.normalOffset)
			if err != nil {
				return nil, err
			}
			material = m
		}
		if why {
			continue
		}
		p.program = material
		if material < 0 {
			c, path, err := b.characterColour(b.shaders[strings.ToLower(p.stem+"/"+p.shader)])
			if err != nil {
				return nil, err
			}
			p.colour = c
			if c >= 0 {
				// the picked texture is drawn with the uv set the original program reads it with
				o := b.programs.sampleSlot(p.stem+"/"+p.shader, p.uvOffsets, p.normalOffset, path)
				if _, ok := p.slots[o]; ok && o >= 0 {
					p.colourSlot, p.hasColour = o, true
				}
			}
		} else {
			for _, o := range b.programs.slotsOf[omInt(omGet(b.programs.materialsOut[material], "program"))] {
				wanted[o] = true
			}
		}
		if g := solGearSubset.FindStringSubmatch(p.subset); g != nil {
			p.gear = gearModels[g[1]]
		}
		kept = append(kept, p)
	}
	var slotOffsets []int
	for o := range wanted {
		slotOffsets = append(slotOffsets, o)
	}
	sort.Ints(slotOffsets)
	totals := 0
	base := map[*solPrim]int{}
	for _, p := range kept {
		base[p] = totals
		totals += len(p.positions) / 3
	}
	push := func(vals []float64) {
		for _, v := range vals {
			b.out = append(b.out, float32(v))
		}
	}
	layout := om("vertices", totals, "positions", len(b.out))
	for _, p := range kept {
		push(p.positions)
	}
	layout.set("normals", len(b.out))
	for _, p := range kept {
		push(p.normals)
	}
	layout.set("uvs", len(b.out))
	for _, p := range kept {
		if p.hasColour {
			push(p.slots[p.colourSlot])
		} else {
			push(make([]float64, 2*(len(p.positions)/3)))
		}
	}
	layout.set("joints", len(b.out))
	for _, p := range kept {
		for _, j := range p.joints {
			b.out = append(b.out, float32(j))
		}
	}
	layout.set("weights", len(b.out))
	for _, p := range kept {
		push(p.weights)
	}
	slots := newOmap()
	layout.set("slots", slots)
	for _, o := range slotOffsets {
		slots.set(strconv.Itoa(o), len(b.out))
		for _, p := range kept {
			if v, ok := p.slots[o]; ok {
				push(v)
			} else {
				push(make([]float64, 2*(len(p.positions)/3)))
			}
		}
	}
	// the original vertex records as the row's declaration expands them (solElemSlots float4 per vertex, by usage index);
	// zero for a primitive without a matched row; every texture of its material goes into soldier_textures
	vsOf := map[*solPrim]int{}
	stateOf := map[*solPrim]any{}
	layout.set("elements", len(b.out))
	for _, p := range kept {
		n := len(p.positions) / 3
		el := make([]float64, solElemSlots*4*n)
		vs, decl, state, why := b.programs.drawOf(p.stem+"/"+p.shader, p.uvOffsets, p.normalOffset)
		ok := vs >= 0
		if ok && p.raw == nil {
			ok, why = false, "no source vertex records"
		}
		for _, d := range decl {
			if !ok {
				break
			}
			off, idx, typ := omInt(omGet(d, "offset")), omInt(omGet(d, "index")), asStr(omGet(d, "type"))
			// one why-line per refused element (w103 E2b): which test failed
			if asStr(omGet(d, "usage")) != "TEXCOORD" {
				ok, why = false, fmt.Sprintf("declaration element at %d is %s, not TEXCOORD", off, asStr(omGet(d, "usage")))
				break
			}
			if idx < 0 || idx >= solElemSlots {
				ok, why = false, fmt.Sprintf("declaration element TEXCOORD%d at %d: usage index past the %d element slots", idx, off, solElemSlots)
				break
			}
			sz := solElemBytes[typ]
			if sz == 0 {
				ok, why = false, fmt.Sprintf("declaration element TEXCOORD%d at %d: unknown type %s", idx, off, typ)
				break
			}
			if off+sz > p.rawStride {
				ok, why = false, fmt.Sprintf("declaration element TEXCOORD%d %s at %d: past the %d-byte record", idx, typ, off, p.rawStride)
				break
			}
			for v := 0; v < n && ok; v++ {
				x, err := solDecodeElement(p.raw, v*p.rawStride+off, typ)
				if err != nil {
					ok, why = false, fmt.Sprintf("declaration element TEXCOORD%d at %d: %v", idx, off, err)
					break
				}
				copy(el[(v*solElemSlots+idx)*4:], x[:])
			}
		}
		if !ok {
			fmt.Printf("  soldiers: %s %s/%s (%s): no original draw: %s\n", name, p.stem, p.shader, p.geo.subsetKey, why)
			b.skipped = append(b.skipped, om("model", name, "subset", p.geo.subsetKey, "shader", p.stem+"/"+p.shader, "why", why))
		}
		if ok {
			vsOf[p] = vs
			stateOf[p] = state
			if sh := b.shaders[strings.ToLower(p.stem+"/"+p.shader)]; sh != nil {
				for _, k := range sh.TexOrder {
					if t := sh.Textures[k]; b.lib.has(t) && b.lib.loadable(t) {
						if _, err := b.lib.use(t); err != nil {
							return nil, err
						}
					}
				}
			}
		} else {
			el = make([]float64, solElemSlots*4*n)
		}
		push(el)
	}

	// materials of the model in order of first use, then index sets (main and gear) sorted by material
	type matKey struct {
		kind string
		n    int
	}
	var materials []any
	materialOf := map[matKey]int{}
	materialIndex := func(p *solPrim) int {
		key := matKey{"fallback", p.colour}
		if p.program >= 0 {
			key = matKey{"program", p.program}
		}
		if i, ok := materialOf[key]; ok {
			return i
		}
		materialOf[key] = len(materials)
		if p.program >= 0 {
			materials = append(materials, om("kind", "program", "material", p.program))
		} else if p.colour >= 0 {
			materials = append(materials, om("kind", "fallback", "map", p.colour))
		} else {
			materials = append(materials, om("kind", "fallback", "map", nil))
		}
		return materialOf[key]
	}
	gearSet := map[string]bool{}
	for _, p := range kept {
		gearSet[p.gear] = true
	}
	var gears []string
	for g := range gearSet {
		gears = append(gears, g)
	}
	sort.Strings(gears) // "" (None) sorts first
	parts := newOmap()
	for _, gear := range gears {
		groupOf := map[int][]*solPrim{}
		for _, p := range kept {
			if p.gear == gear {
				m := materialIndex(p)
				groupOf[m] = append(groupOf[m], p)
			}
		}
		first := len(b.indexOut)
		var groups []any
		var order []int
		for m := range groupOf {
			order = append(order, m)
		}
		sort.Ints(order)
		for _, m := range order {
			begin := len(b.indexOut)
			var draws []any
			for _, p := range groupOf[m] {
				at := len(b.indexOut)
				for _, i := range p.indices {
					b.indexOut = append(b.indexOut, uint32(i+base[p]))
				}
				if vs, ok := vsOf[p]; ok {
					d := om("first", at-first, "count", len(p.indices), "db_key", p.stem+"/"+p.shader, "vs", vs)
					if st := stateOf[p]; st != nil {
						d.set("state", st)
					}
					draws = append(draws, d)
				}
			}
			g := om("first", begin-first, "count", len(b.indexOut)-begin, "material", m)
			if draws != nil {
				g.set("draws", draws)
			}
			groups = append(groups, g)
		}
		var hide any
		key := "main"
		if gear != "" {
			hide, key = gear, "gear"
		}
		parts.set(key, om("first_index", first, "indices", len(b.indexOut)-first, "groups", groups, "hide_when", hide))
	}
	// a replaced "gear" part keeps its position but not its count in the sum (sum over parts.values())
	sum := 0
	for _, v := range parts.vals {
		sum += omInt(omGet(v, "indices"))
	}
	us := strings.Split(name, "_")
	var stems []string
	stems = append(stems, kit.meshes...)
	description := om("team", us[0], "kit", us[1], "stems", stems, "triangles", sum/3, "materials", materials)
	for i, k := range layout.keys {
		description.set(k, layout.vals[i])
	}
	for i, k := range parts.keys {
		description.set(k, parts.vals[i])
	}
	b.vertexTotals += vertexStats
	return description, nil
}

func worldSoldiers(c *worldCtx) error {
	// sources: this map, then the seat maps
	main := newSolExport(c)
	exports := []*solExport{main}
	for _, name := range worldSoldierSeatMaps {
		m, err := loadMap(c.game, name)
		if err != nil {
			return err
		}
		if strings.EqualFold(m.Name, mapFolder(c.mapName)) {
			continue
		}
		st, err := openStore(c.game, c.tmp, m)
		if err != nil {
			return err
		}
		tmp := filepath.Join(c.tmp, "seat_"+name)
		if err := os.MkdirAll(tmp, 0o755); err != nil {
			return err
		}
		exports = append(exports, newSolExport(&worldCtx{game: c.game, mapName: name, st: st, tmp: tmp}))
	}

	skDoc, err := main.animDoc(solSkeleton)
	if err != nil {
		return err
	}
	var bones []solBone
	skeletons := wlList(asMap(skDoc["tree"])["Skeletons"])
	for _, bv := range wlList(asMap(skeletons[0])["Bones"]) {
		bm := asMap(bv)
		tr := asMap(bm["Transform"])
		bones = append(bones, solBone{name: asStr(bm["Name"]), parent: omInt(bm["ParentIndex"]), position: solFloats(tr["position"]),
			orient: solFloats(tr["orientation"]), doc: bm})
	}

	// shaders of materials.json: the compiled materials of the level's shader database
	m, err := loadMap(c.game, c.mapName)
	if err != nil {
		return err
	}
	dbData, err := c.st.read(fmt.Sprintf("Levels/%s/Shaders/Dx9_Single.res", m.Level))
	if err != nil {
		return err
	}
	db, err := shaderdb.Parse(dbData)
	if err != nil {
		return err
	}
	mats, err := compileMaterials(db, map[string]any{})
	if err != nil {
		return err
	}
	shaders := map[string]*material{}
	for _, mt := range mats {
		shaders[strings.ToLower(mt.Name)] = mt
	}

	lib, err := newSolTextures(c.st, filepath.Join(c.root, "soldier_textures"))
	if err != nil {
		return err
	}
	var solmat []byte
	{
		// built in process: kits and meshes of this run, shader dump shared with the objects part (c.tmp/t2dump)
		dumpDir := filepath.Join(c.tmp, "t2dump")
		if ents, derr := os.ReadDir(dumpDir); derr != nil || len(ents) == 0 {
			if err := runShaderDump([]string{"--game", c.game, "--map", c.mapName, "--out", dumpDir, "--material", "/"}); err != nil {
				return err
			}
		}
		survey := shsurvey.NewSurvey(shsurvey.NewDump(os.DirFS(dumpDir)))
		out, err := t2SoldiersBuild(c, survey, 30)
		if err != nil {
			return fmt.Errorf("soldiermat: %w", err)
		}
		solmat = out.MatJSON
	}
	programs, err := newSolPrograms(solmat, lib)
	if err != nil {
		return err
	}

	// mesh index: game paths by lower case
	meshPaths := map[string]string{}
	for _, e := range c.st.ofType("MeshData") {
		if mt := lodFile.FindStringSubmatch(e.Name); mt != nil {
			if _, ok := meshPaths[strings.ToLower(mt[1])]; !ok {
				meshPaths[strings.ToLower(mt[1])] = mt[1]
			}
		}
	}
	allKits := map[string]*solKit{}
	var allKitKeys []string
	for _, team := range solTeams {
		for _, kit := range solKits {
			for _, up := range []bool{false, true} {
				name := solKitFiles[kit]
				if up {
					name = "UPG_" + name
				}
				k, err := main.readKit(team, name, meshPaths)
				if err != nil {
					return err
				}
				allKits[team+"/"+name] = k
				allKitKeys = append(allKitKeys, team+"/"+name)
			}
		}
	}
	weaponKits, weaponKeys, err := main.weaponKits(allKits, allKitKeys)
	if err != nil {
		return err
	}

	b := &solBuild{lib: lib, programs: programs, shaders: shaders, exports: exports, skeleton: bones, animations: newOmap()}
	models, kits := newOmap(), newOmap()
	for _, team := range solTeams {
		for _, kit := range solKits {
			name := team + "_" + kit
			d, err := b.buildModel(main, name, allKits[team+"/"+solKitFiles[kit]])
			if err != nil {
				return err
			}
			models.set(name, d)
			kits.set(team+"/"+kit, name)
		}
	}

	for _, a := range solAnimations {
		doc, err := main.animDoc(a[1])
		if err != nil {
			return err
		}
		baked, err := solBake(doc, bones, false)
		if err != nil {
			return err
		}
		b.animations.set(a[0], om("duration", baked.duration, "frames", baked.frames, "tracks", b.appendTracks(baked), "loop_translation", baked.loop))
		if a[0] == "run" {
			b.animated = baked.trackSet()
		}
	}
	bakeChecked := func(path, label string) (*solBaked, error) {
		doc, err := main.animDoc(path)
		if err != nil {
			return nil, err
		}
		baked, err := solBake(doc, bones, false)
		if err != nil {
			return nil, err
		}
		if !solSameSet(baked.trackSet(), b.animated) {
			return nil, fmt.Errorf("%s animates other bones than the run clip", label)
		}
		return baked, nil
	}
	for _, group := range solDeathClips {
		for _, name := range group.clips {
			baked, err := bakeChecked(solDeathFolder+"/"+name, name)
			if err != nil {
				return err
			}
			b.animations.set(name, om("duration", baked.duration, "frames", baked.frames, "tracks", b.appendTracks(baked), "loop_translation", baked.loop))
		}
	}
	clipSets := newOmap()
	setStates := map[string]*omap{}
	for _, set := range solClipSets {
		states := newOmap()
		setStates[set] = states
		clipSets.set(set, states)
		for _, st := range solClipStates {
			if set == "Rif" && (st[0] == "run" || st[0] == "idle") {
				states.set(st[0], st[0])
				continue
			}
			baked, err := bakeChecked(fmt.Sprintf("Characters/Animations/BSet_%s/3P/%s", set, st[1]), set+" "+st[1])
			if err != nil {
				return err
			}
			name := set + "/" + st[0]
			b.animations.set(name, om("duration", baked.duration, "frames", baked.frames, "tracks", b.appendTracks(baked), "loop_translation", baked.loop))
			states.set(st[0], name)
		}
	}
	for _, set := range solClipSets {
		for _, sd := range solStrafe {
			path := fmt.Sprintf("Characters/Animations/BSet_%s/3P/%s", set, sd.clip)
			forward := "shuffle"
			if strings.HasPrefix(sd.state, "run") {
				forward = "run"
			}
			if !main.hasAnim(path) {
				v, _ := setStates[set].get(forward)
				setStates[set].set(sd.state, v)
				continue
			}
			baked, err := bakeChecked(path, set+" "+sd.clip)
			if err != nil {
				return err
			}
			tr, _ := baked.loop.([]any)
			if len(tr) != 3 {
				return fmt.Errorf("%s %s: no root motion", set, sd.clip)
			}
			t := solFloats(tr)
			if t[sd.axis]*float64(sd.sign) <= 0.5*math.Hypot(math.Hypot(t[0], t[1]), t[2]) || math.Abs(t[1]) > 1e-3 {
				return fmt.Errorf("%s %s: root motion %v does not point where %s says", set, sd.clip, t, sd.state)
			}
			name := set + "/" + sd.state
			b.animations.set(name, om("duration", baked.duration, "frames", baked.frames, "tracks", b.appendTracks(baked), "loop_translation", baked.loop))
			setStates[set].set(sd.state, name)
		}
	}

	seats, err := b.buildSeats()
	if err != nil {
		return err
	}
	// alternate strafe clips go after the seats so every older clip keeps its place in the bin
	for _, set := range solClipSets {
		for _, sd := range solStrafe2 {
			path := fmt.Sprintf("Characters/Animations/BSet_%s/3P/%s", set, sd.clip)
			if !main.hasAnim(path) {
				v, _ := setStates[set].get(sd.fallback)
				setStates[set].set(sd.state, v)
				continue
			}
			baked, err := bakeChecked(path, set+" "+sd.clip)
			if err != nil {
				return err
			}
			tr, _ := baked.loop.([]any)
			if len(tr) != 3 {
				return fmt.Errorf("%s %s: no root motion", set, sd.clip)
			}
			t := solFloats(tr)
			if t[sd.axis]*float64(sd.sign) <= 0.5*math.Hypot(math.Hypot(t[0], t[1]), t[2]) || math.Abs(t[1]) > 1e-3 {
				return fmt.Errorf("%s %s: root motion %v does not point where %s says", set, sd.clip, t, sd.state)
			}
			name := set + "/" + sd.state
			b.animations.set(name, om("duration", baked.duration, "frames", baked.frames, "tracks", b.appendTracks(baked), "loop_translation", baked.loop))
			setStates[set].set(sd.state, name)
		}
	}

	skeleton := make([]any, len(bones))
	for i, bo := range bones {
		tr := asMap(bo.doc["Transform"])
		skeleton[i] = om("name", bo.name, "parent", bo.doc["ParentIndex"], "position", tr["position"], "orientation", tr["orientation"],
			"inverse", bo.doc["InverseWorldTransform"])
	}
	wk := newOmap()
	for _, key := range weaponKeys {
		if k := weaponKits[key].kit; k != "" {
			wk.set(key, k)
		} else {
			wk.set(key, nil)
		}
	}
	death := newOmap()
	for _, g := range solDeathClips {
		death.set(g.name, g.clips)
	}
	meta := om("version", 4, "skeleton", skeleton, "models", models, "kits", kits, "animations", b.animations, "textures", lib.listed,
		"programs", programs.programsOut, "materials", programs.materialsOut, "prelude", omGet(programs.doc, "prelude"),
		"weapon_kits", wk, "kit_defaults", solKitDefaults(allKits, weaponKits, weaponKeys), "bake_fps", solBakeFPS,
		"indices_offset", len(b.out)*4, "death_clips", death, "clip_sets", clipSets, "seats", seats)
	// w104: the element block's float4 slots per vertex and the primitives left without an original draw (with why)
	meta.set("slots", solElemSlots)
	skipped := b.skipped
	if skipped == nil {
		skipped = []any{}
	}
	meta.set("skipped", skipped)
	fmt.Printf("soldiers: %d primitives without an original draw\n", len(skipped))
	if err := writeFileMk(filepath.Join(c.root, "soldiers.json"), pyDump(meta, false)); err != nil {
		return err
	}
	bin := make([]byte, 0, len(b.out)*4+len(b.indexOut)*4)
	for _, f := range b.out {
		bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
	}
	for _, i := range b.indexOut {
		bin = binary.LittleEndian.AppendUint32(bin, i)
	}
	if err := writeFileMk(filepath.Join(c.root, "soldiers.bin"), bin); err != nil {
		return err
	}
	for _, k := range models.keys {
		if omInt(omGet(models.vals[models.idx[k]], "triangles")) == 0 {
			return fmt.Errorf("model %s is empty", k)
		}
	}
	fmt.Printf("soldiers: %d vertices, %d textures, %d programs, %d materials, bin %.1f MB\n", b.vertexTotals, len(lib.listed),
		len(programs.programsOut), len(programs.materialsOut), float64(len(bin))/1e6)
	return nil
}

// weaponKits is weapon_kits(): key -> kit (or "") and folders, plus the keys in sorted order.
func (e *solExport) weaponKits(allKits map[string]*solKit, allKitKeys []string) (map[string]*solWeaponRow, []string, error) {
	byFolder := map[string]map[string]bool{}
	for _, key := range allKitKeys {
		entry := allKits[key]
		kit := solCategoryKit[entry.category]
		for _, ref := range append(append([]string{}, entry.defaults...), entry.unlocks...) {
			f, err := solFolderOf(ref)
			if err != nil {
				return nil, nil, err
			}
			if byFolder[f] == nil {
				byFolder[f] = map[string]bool{}
			}
			byFolder[f][kit] = true
		}
	}
	instances, err := e.weaponInstances()
	if err != nil {
		return nil, nil, err
	}
	var keys []string
	for k := range instances {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	result := map[string]*solWeaponRow{}
	for _, key := range keys {
		set := map[string]bool{}
		for _, f := range instances[key] {
			set[solKeyFolder(f)] = true
		}
		var folders []string
		for f := range set {
			folders = append(folders, f)
		}
		sort.Strings(folders)
		union := map[string]bool{}
		missing := false
		for _, f := range folders {
			k, ok := byFolder[f]
			if !ok {
				missing = true
				break
			}
			for kit := range k {
				union[kit] = true
			}
		}
		row := &solWeaponRow{folders: folders}
		if !missing && len(union) == 1 {
			for kit := range union {
				row.kit = kit
			}
		}
		result[key] = row
	}
	return result, keys, nil
}

func solKitDefaults(allKits map[string]*solKit, table map[string]*solWeaponRow, keys []string) *omap {
	result := newOmap()
	for _, kit := range solKits {
		entry := allKits["RU/"+solKitFiles[kit]]
		if len(entry.defaults) == 0 {
			continue
		}
		folder, err := solFolderOf(entry.defaults[0])
		if err != nil {
			continue
		}
		var cands []string
		for _, k := range keys {
			row := table[k]
			if len(row.folders) == 1 && row.folders[0] == folder && !strings.Contains(k, "_") && !strings.Contains(k, " ") {
				cands = append(cands, k)
			}
		}
		sort.SliceStable(cands, func(i, j int) bool { return len(cands[i]) < len(cands[j]) })
		if len(cands) > 0 {
			result.set(kit, cands[0])
		}
	}
	return result
}

func (p *solPrograms) matKey(id string) string {
	if k, ok := p.keyOf[id]; ok {
		return k
	}
	return id
}

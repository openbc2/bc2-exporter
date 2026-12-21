package main

// conquest.json of one map: port of the earlier browser prototype (build + main). Reads <fe>/dbx/levels/<level>.dbx.json, the
// level's instance tree written by the dbx export (a JSON tree: tree[0].children = instances {attrs{guid,type}, children = fields
// {attrs{name | ref}, text, float32[], int32[], children = array items}}). Floats in the tree are the float32 values printed shortest, read here
// as doubles exactly as JS reads them (no cast to float32).

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type cqNode struct {
	Tag      string            `json:"tag"`
	Attrs    map[string]string `json:"attrs"`
	Text     *string           `json:"text"`
	BytesHex *string           `json:"bytes_hex"`
	BEHex    *string           `json:"be_hex"`
	Float32  []cqNum           `json:"float32"`
	Int32    []cqNum           `json:"int32"`
	Children []*cqNode         `json:"children"`
}

type cqFile struct {
	Tree []*cqNode `json:"tree"`
}

const (
	cqTCap   = "GameSharedResources.CapturePointEntityData"
	cqTSpawn = "GameSharedResources.SoldierSpawnEntityData"
	cqTAlt   = "GameSharedResources.AlternateSpawnEntityData"
	cqTAabb  = "Entity.AabbGeometryEntityData"
	cqTArea  = "Entity.AreaGeometryEntityData"
	cqTVeh   = "GameSharedResources.VehicleSpawnEntityData"
	cqTSph   = "Entity.SphereGeometryEntityData"
)

// build-conquest.js field / text / f32 / i32 / refs
func cqField(n *cqNode, name string) *cqNode {
	if n == nil {
		return nil
	}
	for _, c := range n.Children {
		if c != nil && c.Attrs["name"] == name {
			return c
		}
	}
	return nil
}

func cqText(n *cqNode, name string) string {
	if f := cqField(n, name); f != nil && f.Text != nil {
		return *f.Text
	}
	return ""
}

func cqF32(n *cqNode, name string) []float64 {
	f := cqField(n, name)
	if f == nil {
		return nil
	}
	out := make([]float64, len(f.Float32))
	for i, v := range f.Float32 {
		out[i] = float64(v)
	}
	return out
}

// cqF32n is f32(...) where the caller reads index need-1: a short array is a corrupt tree, not an undefined.
func cqF32n(n *cqNode, name string, need int) []float64 {
	v := cqF32(n, name)
	if len(v) < need {
		cpFail("conquest: field %s has %d floats, need %d", name, len(v), need)
	}
	return v
}

func cqRefs(n *cqNode, name string) []string {
	f := cqField(n, name)
	if f == nil {
		return nil
	}
	out := make([]string, 0, len(f.Children))
	for _, c := range f.Children {
		out = append(out, strings.ToLower(c.Attrs["ref"]))
	}
	return out
}

func cqTeamIndex(t string) int {
	switch t {
	case "Team1":
		return 0
	case "Team2":
		return 1
	}
	return -1
}

var cqLetterRe = regexp.MustCompile(`^([A-D])(?::|$)`)

// letterOf / flagId of build-conquest.js: the MapMarker Sid wins, then Name, LocationName, ControlPointName.
func cqLetterOf(s string) string {
	if m := cqLetterRe.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

func cqFlagID(name, location, control, sid string) string {
	for _, s := range []string{sid, name, location, control} {
		if l := cqLetterOf(s); l != "" {
			return l
		}
	}
	return ""
}

// cqBaseBox: BASE_BOX_SOURCES (spawn squares measured in recorded rounds, NOT from the dbx).
type cqBaseBox struct {
	team           int
	name           string
	x0, x1, z0, z1 float64
	y0, y1         float64
}

var cqBaseBoxes = map[string]struct {
	boxes  []cqBaseBox
	source string
}{
	"arica": {
		boxes: []cqBaseBox{
			{0, "US (south)", 201, 210, 209, 220, 87, 92},
			{1, "RU (north)", 157.5, 163.5, 3.7, 9.4, 70.5, 73.4},
		},
		source: "derived from recorded rounds, NOT from the dbx",
	},
}

func cqPoint(t []float64) npObj {
	return npObj{{"x", npR3(t[12])}, {"y", npR3(t[13])}, {"z", npR3(t[14])}}
}

// cqBuild is build() of build-conquest.js: the flags (sorted by id) and the bases (sorted by team) of a level's instance list.
func cqBuild(items []*cqNode) (flags, bases npArr) {
	byGuid := map[string]*cqNode{}
	for _, c := range items {
		if g := c.Attrs["guid"]; g != "" {
			byGuid[strings.ToLower(g)] = c
		}
	}
	get := func(g, typ string) *cqNode {
		c := byGuid[g]
		if c == nil || c.Attrs["type"] != typ {
			cpFail("conquest: ref %s: expected %s", g, typ)
		}
		return c
	}
	// spawnsOf: ground points of every soldier spawner of a point, per team, in file order (vehicle spawners are skipped)
	spawnsOf := func(cp *cqNode) npObj {
		out := [2]npArr{{}, {}}
		for _, g := range cqRefs(cp, "Spawners") {
			if n := byGuid[g]; n != nil && n.Attrs["type"] == cqTVeh {
				continue
			}
			sp := get(g, cqTSpawn)
			teamName := cqText(sp, "Team")
			team := cqTeamIndex(teamName)
			var teams []int
			switch {
			case team >= 0:
				teams = []int{team}
			case teamName == "TeamNeutral": // MP_007 flag B: one neutral spawner serves whichever team holds the flag
				teams = []int{0, 1}
			default:
				cpFail("conquest: spawner %s: team %s", g, teamName)
			}
			for _, a := range cqRefs(sp, "AlternativeSpawnPoints") {
				t := cqF32n(get(a, cqTAlt), "Transform", 15)
				for _, k := range teams {
					out[k] = append(out[k], cqPoint(t))
				}
			}
		}
		return npObj{{"team0", out[0]}, {"team1", out[1]}}
	}
	boxOf := func(n *cqNode) npObj {
		gt, ge := cqF32n(n, "Transform", 15), cqF32n(n, "Extents", 3)
		return npObj{
			{"centre", npObj{{"x", npR3(gt[12])}, {"y", npR3(gt[13])}, {"z", npR3(gt[14])}}},
			{"extents", npNums(npR3(ge[0]), npR3(ge[1]), npR3(ge[2]))},
			{"axes", npArr{
				npNums(npR6(gt[0]), npR6(gt[1]), npR6(gt[2])),
				npNums(npR6(gt[4]), npR6(gt[5]), npR6(gt[6])),
				npNums(npR6(gt[8]), npR6(gt[9]), npR6(gt[10])),
			}},
		}
	}
	type row struct {
		key string // flag id, or the base's team as text
		obj npObj
	}
	var fl []row
	var bs []row
	baseTeam := map[int]int{}
	for _, cp := range items {
		if cp.Attrs["type"] != cqTCap {
			continue
		}
		name, owner := cqText(cp, "Name"), cqText(cp, "InitialOwnerTeam")
		sid := ""
		if f := cqField(cp, "MapMarker"); f != nil {
			if mk := strings.ToLower(f.Attrs["ref"]); mk != "" && mk != "null" && byGuid[mk] != nil {
				sid = cqText(byGuid[mk], "Sid")
			}
		}
		id := cqFlagID(name, cqText(cp, "LocationName"), cqText(cp, "ControlPointName"), sid)
		var index any
		if f := cqField(cp, "Index"); f != nil && len(f.Int32) > 0 {
			index = int(f.Int32[0])
		}
		t := cqF32n(cp, "Transform", 15)
		if id == "" {
			o := npObj{{"id", name}, {"team", cqTeamIndex(owner)}}
			if index != nil {
				o = append(o, npField{"index", index})
			}
			o = append(o, cqPoint(t)...)
			o = append(o, npField{"spawns", spawnsOf(cp)})
			baseTeam[len(bs)] = cqTeamIndex(owner)
			bs = append(bs, row{"", o})
			continue
		}
		// capture geometry: none (MP_003 flag B, MP_005 flag C sphere), several boxes (MP_007), one box, or an AreaGeometry polygon (Oasis)
		var geo []string
		for _, g := range cqRefs(cp, "Geometry") {
			if n := byGuid[g]; n == nil || n.Attrs["type"] != cqTSph {
				geo = append(geo, g)
			}
		}
		var gNode *cqNode
		if len(geo) > 0 {
			gNode = byGuid[geo[0]]
			if gNode == nil {
				cpFail("conquest: flag %s: geometry %s missing", name, geo[0])
			}
		}
		var shape npObj
		switch {
		case len(geo) == 0:
		case len(geo) > 1:
			boxes := npArr{}
			for _, g := range geo {
				boxes = append(boxes, boxOf(get(g, cqTAabb)))
			}
			shape = npObj{{"boxes", boxes}}
		case gNode.Attrs["type"] == cqTAabb:
			shape = npObj{{"box", boxOf(gNode)}}
		default:
			points := npArr{}
			seen := map[*cqNode]bool{}
			n := get(geo[0], cqTArea)
			for n != nil && !seen[n] {
				seen[n] = true
				pt := cqF32n(n, "Transform", 15)
				points = append(points, npObj{{"x", npR3(pt[12])}, {"y", npR3(pt[13])}, {"z", npR3(pt[14])}})
				var next *cqNode
				if f := cqField(n, "Next"); f != nil {
					if r := strings.ToLower(f.Attrs["ref"]); r != "" && r != "null" {
						next = get(r, cqTArea)
					}
				}
				n = next
			}
			shape = npObj{{"area", npObj{{"height", npR3(cqF32n(gNode, "Height", 1)[0])}, {"points", points}}}}
		}
		// the flag's name is its LocationName text (the Name when that field has no text at all)
		flagName := name
		if f := cqField(cp, "LocationName"); f != nil && f.Text != nil {
			flagName = *f.Text
		}
		o := npObj{{"id", id}, {"name", flagName}}
		if index != nil {
			o = append(o, npField{"index", index})
		}
		o = append(o, npField{"initialOwner", cqTeamIndex(owner)})
		o = append(o, cqPoint(t)...)
		o = append(o, npField{"yaw", npR6(math.Atan2(t[8], t[10]))}, npField{"captureRadius", npR3(cqF32n(cp, "CaptureRadius", 1)[0])})
		o = append(o, shape...)
		o = append(o, npField{"spawns", spawnsOf(cp)})
		fl = append(fl, row{id, o})
	}
	sort.SliceStable(fl, func(i, j int) bool { return fl[i].key < fl[j].key })
	order := make([]int, len(bs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return baseTeam[order[i]] < baseTeam[order[j]] })
	ids := ""
	for _, r := range fl {
		ids += r.key
	}
	if (ids != "ABC" && ids != "ABCD") || len(bs) != 2 {
		if ids == "" {
			ids = "none"
		}
		cpFail("conquest: expected flags A-C or A-D + 2 bases, got %s + %d", ids, len(bs))
	}
	for _, r := range fl {
		flags = append(flags, r.obj)
	}
	for _, i := range order {
		bases = append(bases, bs[i].obj)
	}
	return flags, bases
}

// cqDoc reads the level file and builds the whole conquest.json text (JSON.stringify(data, null, 1) + "\n").
func cqDoc(f *npFlags) string {
	path := filepath.Join(f.fe, "dbx", "levels", f.m.level+".dbx.json")
	raw, err := readFoldFile(f.fe, "dbx/levels/"+f.m.level+".dbx.json")
	if err != nil {
		cpFail("conquest: %v", err)
	}
	var file cqFile
	if err := json.Unmarshal(raw, &file); err != nil {
		cpFail("conquest: %s: %v", path, err)
	}
	if len(file.Tree) == 0 || file.Tree[0] == nil {
		cpFail("conquest: %s has no tree", path)
	}
	flags, bases := cqBuild(file.Tree[0].Children)
	doc := npObj{
		{"schema", 1},
		{"source", npObj{{"file", "dbx/levels/" + f.m.level + ".dbx.json"}, {"bytes", len(raw)}, {"sha256", npSha(raw)}}},
		{"teams", npArr{"US (Team1)", "RU (Team2)"}},
		{"flags", flags},
		{"bases", bases},
	}
	if bb, ok := cqBaseBoxes[f.mapID]; ok {
		boxes := npArr{}
		for _, b := range bb.boxes {
			boxes = append(boxes, npObj{{"team", b.team}, {"name", b.name}, {"x0", b.x0}, {"x1", b.x1}, {"z0", b.z0}, {"z1", b.z1}, {"y0", b.y0}, {"y1", b.y1}})
		}
		doc = append(doc, npField{"baseBoxes", boxes}, npField{"baseBoxesSource", bb.source})
	}
	return npJSON(doc, true) + "\n"
}

func runConquest(args []string) error {
	f, err := npParse("conquest", args)
	if err != nil {
		return err
	}
	var text string
	if err := npSafe(func() { text = cqDoc(f) }); err != nil {
		return err
	}
	if err := npWriteFile(f, "conquest.json", text); err != nil {
		return err
	}
	fmt.Printf("conquest: %s: %d bytes -> %s/conquest.json\n", f.mapID, len(text), filepath.Join(f.out, f.mapID))
	return nil
}

// cqNum is one float of a float32 / int32 array of the dbx tree: a number, or the string "NaN" the export writes for a NaN (read as NaN,
// like JS arithmetic on that string would give).
type cqNum float64

func (n *cqNum) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		*n = cqNum(math.NaN())
		return nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return err
	}
	*n = cqNum(v)
	return nil
}

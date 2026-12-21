package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Real-input tests: BC2_NODEPORT_DATA = a data root holding the files of the JS tools (the earlier browser prototype/data): <root>/fe/arica/dbx/levels,
// <root>/arica/collision-pack.bin, <root>/arica/world/world.{json,bin}, and the JS outputs conquest.json / ladders.json / pane-crosswalk.json.
// Skipped when the variable is not set. The Go output must equal the JS file byte for byte (logged as "equal").
func npRealRoot(t *testing.T) *npFlags {
	root := os.Getenv("BC2_NODEPORT_DATA")
	if root == "" {
		t.Skip("BC2_NODEPORT_DATA not set")
	}
	f, err := npParse("test", []string{"--out", root})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func npCompare(t *testing.T, f *npFlags, name, got string) {
	want, err := os.ReadFile(filepath.Join(f.in, f.mapID, name))
	if err != nil {
		t.Skipf("no oracle %s: %v", name, err)
	}
	if got != string(want) {
		n := 0
		for n < len(got) && n < len(want) && got[n] == want[n] {
			n++
		}
		t.Fatalf("%s differs from the JS file at byte %d (got %d bytes, want %d)", name, n, len(got), len(want))
	}
	t.Logf("%s equal (%d bytes)", name, len(got))
}

func TestNodeportConquestReal(t *testing.T) {
	f := npRealRoot(t)
	var text string
	if err := npSafe(func() { text = cqDoc(f) }); err != nil {
		t.Fatal(err)
	}
	npCompare(t, f, "conquest.json", text)
}

func TestNodeportLaddersReal(t *testing.T) {
	f := npRealRoot(t)
	b, err := os.ReadFile(filepath.Join(f.in, f.mapID, "collision-pack.bin"))
	if err != nil {
		t.Skip(err)
	}
	var text string
	if err := npSafe(func() { text = ldDoc(f, b) }); err != nil {
		t.Fatal(err)
	}
	npCompare(t, f, "ladders.json", text)
}

func TestNodeportPaneCrosswalkReal(t *testing.T) {
	f := npRealRoot(t)
	var in [3][]byte
	for i, n := range []string{"collision-pack.bin", "world/world.json", "world/world.bin"} {
		b, err := os.ReadFile(filepath.Join(f.in, f.mapID, filepath.FromSlash(n)))
		if err != nil {
			t.Skip(err)
		}
		in[i] = b
	}
	var text string
	if err := npSafe(func() { text = pcDoc(f, in[0], in[1], in[2]) }); err != nil {
		t.Fatal(err)
	}
	npCompare(t, f, "pane-crosswalk.json", text)
}

// ---- synthetic tests of rules that can break silently ------------------------------------------------------------------------------

func TestNodeportJsNumbers(t *testing.T) {
	// Math.round: halves go up, also below zero
	for in, want := range map[float64]float64{2.5: 3, -2.5: -2, 0.49999999999999994: 0, -0.2: 0, 1.4999: 1} {
		if got := npRound(in); got != want {
			t.Errorf("npRound(%v) = %v, want %v", in, got, want)
		}
	}
	// toFixed(4): a tie (0.03125 is exact in binary) goes to the larger n; -0 prints 0
	for in, want := range map[float64]float64{0.03125: 0.0313, -0.03125: -0.0313, 1.23454: 1.2345, -0.00001: 0} {
		if got := npR4(in); got != want {
			t.Errorf("npR4(%v) = %v, want %v", in, got, want)
		}
	}
	if s := cpJsNum(npR4(-0.00001)); s != "0" {
		t.Errorf("-0 printed as %q", s)
	}
	if got := jsHypot(3, 4); got != 5 {
		t.Errorf("hypot(3,4) = %v", got)
	}
	if got := jsHypot(0, 0, 0); got != 0 {
		t.Errorf("hypot(0,0,0) = %v", got)
	}
	if got := jsHypot(1, 1, 1); math.Abs(got-math.Sqrt(3)) > 1e-15 {
		t.Errorf("hypot(1,1,1) = %v", got)
	}
}

func TestNodeportJsonWriter(t *testing.T) {
	v := npObj{{"a", 1}, {"b", npArr{}}, {"c", npObj{}}, {"d", npArr{0.5, nil, true, "x\"y"}}, {"e", npObj{{"k", math.NaN()}}}}
	if got, want := npJSON(v, false), `{"a":1,"b":[],"c":{},"d":[0.5,null,true,"x\"y"],"e":{"k":null}}`; got != want {
		t.Errorf("compact:\n got %s\nwant %s", got, want)
	}
	want := "{\n \"a\": 1,\n \"b\": [],\n \"c\": {},\n \"d\": [\n  0.5,\n  null,\n  true,\n  \"x\\\"y\"\n ],\n \"e\": {\n  \"k\": null\n }\n}"
	if got := npJSON(v, true); got != want {
		t.Errorf("pretty:\n got %q\nwant %q", got, want)
	}
}

// the flag letter: MapMarker Sid first, then Name, LocationName, ControlPointName (build-conquest.js flagId)
func TestNodeportFlagID(t *testing.T) {
	cases := []struct{ name, loc, ctl, sid, want string }{
		{"A", "", "", "", "A"},
		{"A: Rooftop", "", "", "", "A"},
		{"MP_01_Factory", "C: Factory", "", "", "C"},
		{"Spawn", "Spawn", "A", "", "A"},
		{"B: Camp", "C", "C", "C", "C"}, // NAM_MP_003CQ: the Sid wins over the Name
		{"Russian Deployment", "Russian Deployment", "Russian Deployment", "", ""},
		{"E", "", "", "", ""},
	}
	for _, c := range cases {
		if got := cqFlagID(c.name, c.loc, c.ctl, c.sid); got != c.want {
			t.Errorf("cqFlagID(%q,%q,%q,%q) = %q, want %q", c.name, c.loc, c.ctl, c.sid, got, c.want)
		}
	}
}

// a tiny level: flags sorted by id, bases by team, a neutral spawner serves both teams, a vehicle spawner is skipped, wrong flag set fails
func TestNodeportConquestSmall(t *testing.T) {
	tr := func(x, y, z float64) string {
		return `{"attrs":{"name":"Transform"},"float32":[1,0,0,0,0,1,0,0,0,0,1,0,` + f64s(x) + `,` + f64s(y) + `,` + f64s(z) + `,0]}`
	}
	fld := func(name, text string) string { return `{"attrs":{"name":"` + name + `"},"text":"` + text + `"}` }
	arr := func(name string, refs ...string) string {
		s := `{"attrs":{"name":"` + name + `"},"children":[`
		for i, r := range refs {
			if i > 0 {
				s += ","
			}
			s += `{"attrs":{"ref":"` + r + `"}}`
		}
		return s + `]}`
	}
	inst := func(guid, typ string, kids ...string) string {
		return `{"attrs":{"guid":"` + guid + `","type":"` + typ + `"},"children":[` + strings.Join(kids, ",") + `]}`
	}
	cp := func(guid, name, owner string, spawners ...string) string {
		return inst(guid, cqTCap, fld("Name", name), tr(1, 2, 3), fld("InitialOwnerTeam", owner), arr("Spawners", spawners...), arr("Geometry"),
			`{"attrs":{"name":"CaptureRadius"},"float32":[10]}`, `{"attrs":{"name":"Index"},"int32":[1]}`)
	}
	items := []string{
		cp("C1", "C", "Neutral", "sp-n", "veh"), cp("A1", "A", "Neutral"), cp("B1", "B", "Neutral"),
		cp("BASE2", "Russian", "Team2"), cp("BASE1", "US", "Team1"),
		inst("SP-N", cqTSpawn, fld("Team", "TeamNeutral"), arr("AlternativeSpawnPoints", "alt")),
		inst("VEH", cqTVeh),
		inst("ALT", cqTAlt, tr(7.12345, 8, 9)),
	}
	read := func(items []string) ([]*cqNode, error) {
		var file cqFile
		err := json.Unmarshal([]byte(`{"tree":[{"children":[`+strings.Join(items, ",")+`]}]}`), &file)
		return file.Tree[0].Children, err
	}
	nodes, err := read(items)
	if err != nil {
		t.Fatal(err)
	}
	var flags, bases npArr
	if err := npSafe(func() { flags, bases = cqBuild(nodes) }); err != nil {
		t.Fatal(err)
	}
	got := npJSON(npArr{flags, bases}, false)
	if i, j := strings.Index(got, `"id":"A"`), strings.Index(got, `"id":"C"`); i < 0 || j < i {
		t.Errorf("flags not sorted by id: %s", got)
	}
	if i, j := strings.Index(got, `"id":"US"`), strings.Index(got, `"id":"Russian"`); i < 0 || j < i {
		t.Errorf("bases not sorted by team: %s", got)
	}
	if want := `"spawns":{"team0":[{"x":7.123,"y":8,"z":9}],"team1":[{"x":7.123,"y":8,"z":9}]}`; !strings.Contains(got, want) {
		t.Errorf("neutral spawner does not serve both teams (rounded to 1 mm, vehicle skipped): %s", got)
	}
	nodes, _ = read(items[1:]) // flags B, C missing C: two flags + 2 bases
	if err := npSafe(func() { cqBuild(nodes) }); err == nil || !strings.Contains(err.Error(), "expected flags") {
		t.Errorf("wrong flag set accepted: %v", err)
	}
}

func f64s(v float64) string { return cpJsNum(v) }

// glass pieces: triangles sharing a corner (welded to 1 mm) are one piece named by its lowest vertex; separate quads are two pieces
func TestNodeportGlassPieces(t *testing.T) {
	pos := []float32{0, 0, 0, 1, 0, 0, 1, 1, 0, 0, 1, 0, 5, 0, 0, 6, 0, 0, 6, 1, 0, 5, 1, 0, 1.0004, 1, 0}
	idx := []uint32{0, 1, 2, 0, 2, 3, 4, 5, 6, 4, 6, 7}
	got := pcGlassPieces(pos, idx)
	if want := []int32{0, 0, 4, 4}; len(got) != 4 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Errorf("labels %v, want %v", got, want)
	}
	// vertex 8 lies 0.4 mm from vertex 2: welded, so a triangle on it joins the first piece
	got = pcGlassPieces(pos, []uint32{0, 1, 2, 8, 3, 0})
	if got[0] != 0 || got[1] != 0 {
		t.Errorf("weld to a millimetre failed: %v", got)
	}
}

// testCentroid: planar boxes are exact sideways (+1 mm) and grown 8 cm along the normal; the offset is the plane distance
func TestNodeportTestCentroid(t *testing.T) {
	fr := &pcFrame{n: pcV{0, 0, 1}, u: pcV{1, 0, 0}, v: pcV{0, 1, 0}, lo: pcV{0, 0, 0}, hi: pcV{2, 2, 0}, planar: true}
	for _, c := range []struct {
		p      pcV
		inside bool
		off    float64
	}{
		{pcV{1, 1, 0.05}, true, 0.05}, {pcV{1, 1, 0.09}, false, 0.09}, {pcV{2.0005, 1, 0}, true, 0}, {pcV{2.01, 1, 0}, false, 0}, {pcV{1, 1, -0.08}, true, 0.08},
	} {
		in, off := pcTestCentroid(fr, c.p)
		if in != c.inside || math.Abs(off-c.off) > 1e-12 {
			t.Errorf("%v: inside %v off %v, want %v %v", c.p, in, off, c.inside, c.off)
		}
	}
	fr.planar = false // a non planar part grows by 8 cm in every direction
	if in, _ := pcTestCentroid(fr, pcV{2.07, 1, 0}); !in {
		t.Error("non planar: 7 cm sideways is inside")
	}
}

func TestNodeportBulletRoles(t *testing.T) {
	a := dpPackAsset{Mesh: map[string]float64{"h": 3, "c": -1, "e": -1}}
	if r := pcBulletRoles("e", a); len(r) != 1 || r[0] != "h" {
		t.Errorf("e policy without an e mesh: %v", r)
	}
	a.Mesh["e"] = 5
	if r := pcBulletRoles("e+h", a); len(r) != 2 || r[0] != "e" || r[1] != "h" {
		t.Errorf("e+h: %v", r)
	}
	if err := npSafe(func() { pcBulletRoles("x", a) }); err == nil {
		t.Error("unknown bulletSet accepted")
	}
}

func TestNodeportLadderValid(t *testing.T) {
	ok := &ldLadder{inst: 3, part: []int{1}, bottom: 1, top: 5, nx: 0, nz: 1}
	if !ldValid([]*ldLadder{ok}) {
		t.Error("good ladder rejected")
	}
	for name, l := range map[string]*ldLadder{
		"no parts":   {inst: 4, bottom: 1, top: 5, nz: 1},
		"flat":       {inst: 4, part: []int{1}, bottom: 5, top: 5, nz: 1},
		"not a unit": {inst: 4, part: []int{1}, bottom: 1, top: 5, nz: 0.5},
		"unsorted":   {inst: 3, part: []int{1}, bottom: 1, top: 5, nz: 1},
	} {
		if ldValid([]*ldLadder{ok, l}) {
			t.Errorf("%s accepted", name)
		}
	}
}

// corrupt input is an error, never a panic
func TestNodeportCorruptInput(t *testing.T) {
	f := &npFlags{mapID: "arica", m: npMaps["arica"]}
	if err := npSafe(func() { ldDoc(f, []byte("BC2COLPK-short")) }); err == nil {
		t.Error("short pack accepted")
	}
	if err := npSafe(func() { pcDoc(f, []byte("junk"), []byte("{}"), nil) }); err == nil {
		t.Error("junk pack accepted")
	}
	if _, err := npParse("conquest", []string{"--out", "x", "--map", "nowhere"}); err == nil {
		t.Error("unknown map accepted")
	}
}

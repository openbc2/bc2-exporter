package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAnimSumIsCompensated(t *testing.T) {
	// Python 3.12+: sum([0.1] * 10) == 1.0 (plain addition gives 0.9999999999999999)
	var s animSum
	for i := 0; i < 10; i++ {
		s.add(0.1)
	}
	if got := s.result(); got != 1.0 {
		t.Fatalf("sum = %v, want 1.0", got)
	}
}

func TestAnimDist(t *testing.T) {
	// math.dist((0,0,0), (1,2,2)) == 3.0 exactly
	if got := animDist([]float64{0, 0, 0}, []float64{1, 2, 2}); got != 3.0 {
		t.Fatalf("dist = %v, want 3", got)
	}
	if got := animDist([]float64{1, 1, 1}, []float64{1, 1, 1}); got != 0 {
		t.Fatalf("dist = %v, want 0", got)
	}
}

func TestAnimJF(t *testing.T) {
	if got := animJF(0.123456789012); got != 0.1234568 {
		t.Fatalf("jf = %v", got)
	}
	if got := animJF(math.Float64frombits(0x8000000000000000)); !math.Signbit(got) {
		t.Fatalf("jf(-0.0) lost its sign")
	}
}

func TestAnimGuidLike(t *testing.T) {
	if !animGuidLike("4999014e-15ce-49ac-9e6d-019c8dd143f0") {
		t.Fatal("guid rejected")
	}
	if animGuidLike("null") || animGuidLike("4999014e-15ce-49ac-9e6d-019c8dd143fz") {
		t.Fatal("non-guid accepted")
	}
}

func TestOrdCounterKeepsFirstAppearanceOrder(t *testing.T) {
	c := newOrdCounter()
	c.addN("b", 1)
	c.addN("a", 0)
	c.addN("b", 2)
	if len(c.keys) != 2 || c.keys[0] != "b" || c.n["b"] != 3 || c.n["a"] != 0 {
		t.Fatalf("counter = %v %v", c.keys, c.n)
	}
}

func TestG2QuatIdentity(t *testing.T) {
	// a 15-bit smallest-three quaternion whose three stored components are zero decodes to a unit quaternion
	scales := [4]float64{1, 1, 1, 1}
	offsets := [4]float64{0, 0, 0, 0}
	q, rest, _ := g2Quat(0, 0, 0, &scales, &offsets, 0x8000)
	if rest != 1.0 || q[0] != 1.0 {
		t.Fatalf("q = %v rest = %v", q, rest)
	}
}

func TestAnimRustQuadSeatTrees(t *testing.T) {
	game, _, err := findGame("")
	if err != nil {
		t.Skip("game folder not found")
	}
	out := t.TempDir()
	if err := runAnimRust([]string{"--game", game, "--map", "arica", "--out", out}); err != nil {
		t.Fatal(err)
	}
	read := func(name string, into any) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(out, "common", "anim", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, into); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var trees struct {
		Trees []struct {
			Tree     string
			Baked    bool
			Nodes    [][4]float64
			Controls []struct{ Clip string }
		}
	}
	var clips struct {
		Clips map[string]struct{ Frames int }
	}
	read("trees.json", &trees)
	read("clips.json", &clips)

	const treeDir = "objects/vehicles/land/quadbike/"
	const clipDir = "Animations/Vehicles/Land/Quadbike/"
	want := map[string][]string{
		treeDir + "quadbike_driveranimtree": {
			clipDir + "DriverDeath", clipDir + "DriverLeaning", clipDir + "DriverX",
			clipDir + "DriverY", clipDir + "DriverZ", clipDir + "HandsIkPose",
			"Characters/Animations/3P/RagDollPose_Body",
		},
		treeDir + "quadbike_passengeranimtree": {
			clipDir + "Passenger1Death", clipDir + "Passenger1Idle", "Animations/Faces/Generic/dead_pose1",
		},
	}
	for _, tree := range trees.Trees {
		name := strings.ToLower(tree.Tree)
		expected, ok := want[name]
		if !ok {
			continue
		}
		delete(want, name)
		if !tree.Baked || len(tree.Nodes) == 0 {
			t.Errorf("%s: baked = %t, %d nodes", name, tree.Baked, len(tree.Nodes))
		}
		referenced := map[string]bool{}
		for _, control := range tree.Controls {
			referenced[control.Clip] = true
		}
		if len(referenced) != len(expected) {
			t.Errorf("%s: %d distinct clips, want %d", name, len(referenced), len(expected))
		}
		for _, path := range expected {
			if !referenced[path] || clips.Clips[path].Frames == 0 {
				t.Errorf("%s: missing control or baked frames for %s", name, path)
			}
		}
	}
	for name := range want {
		t.Errorf("missing tree %s", name)
	}
}

package main

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

// Counts of the gadget model / sound files (task 0F): BC2_GADGET_DATA=<data root> go test -run TestGadgetModels -v ./cmd/bc2export (skipped without it).
func TestGadgetModels(t *testing.T) {
	root := os.Getenv("BC2_GADGET_DATA")
	if root == "" {
		t.Skip("BC2_GADGET_DATA not set")
	}
	dir := filepath.Join(root, "common", "gadgets")
	bin, err := os.ReadFile(filepath.Join(dir, "gadgets.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if string(bin[:8]) != "BC2PMSH1" {
		t.Fatalf("magic %q", bin[:8])
	}
	hl := int(binary.LittleEndian.Uint32(bin[8:]))
	var head struct {
		Meshes map[string]struct {
			Vertices       int       `json:"vertices"`
			Indices        int       `json:"indices"`
			Triangles      int       `json:"triangles"`
			PositionOffset int       `json:"positionOffset"`
			NormalOffset   int       `json:"normalOffset"`
			UvOffset       int       `json:"uvOffset"`
			Uv1Offset      *int      `json:"uv1Offset"`
			IndexOffset    int       `json:"indexOffset"`
			Bounds         []float64 `json:"bounds"`
			Parts          []struct {
				IndexStart int `json:"indexStart"`
				IndexCount int `json:"indexCount"`
			} `json:"parts"`
		} `json:"meshes"`
	}
	if err := json.Unmarshal(bin[12:12+hl], &head); err != nil {
		t.Fatal(err)
	}
	want := map[string][3]int{ // vertices, triangles, parts
		"ammobox": {496, 277, 1}, "medkit": {494, 277, 1}, "c4": {2453, 2236, 4}, "at_mine": {2691, 2018, 1},
		"motionsensor": {342, 210, 1}, "mortarstrike": {883, 802, 1}, "tracerdartgun": {226, 250, 1},
	}
	if len(head.Meshes) != len(want) {
		t.Fatalf("meshes %d, want %d", len(head.Meshes), len(want))
	}
	blob := bin[12+hl:]
	for id, w := range want {
		m, ok := head.Meshes[id]
		if !ok {
			t.Fatalf("mesh %s missing", id)
		}
		if m.Vertices != w[0] || m.Triangles != w[1] || len(m.Parts) != w[2] || m.Indices != 3*w[1] {
			t.Fatalf("%s: vertices %d triangles %d parts %d", id, m.Vertices, m.Triangles, len(m.Parts))
		}
		// the offsets lie inside the blob, normals are unit, indices stay below the vertex count, parts tile the index run
		if m.IndexOffset+2*m.Indices > len(blob) || m.Uv1Offset == nil || *m.Uv1Offset+8*m.Vertices > len(blob) {
			t.Fatalf("%s: offsets outside the blob", id)
		}
		for i := 0; i < m.Vertices; i++ {
			o := m.NormalOffset + 12*i
			x := float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[o:])))
			y := float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[o+4:])))
			z := float64(math.Float32frombits(binary.LittleEndian.Uint32(blob[o+8:])))
			if l := math.Sqrt(x*x + y*y + z*z); math.Abs(l-1) > 0.01 {
				t.Fatalf("%s: normal %d has length %v", id, i, l)
			}
		}
		for i := 0; i < m.Indices; i++ {
			if int(binary.LittleEndian.Uint16(blob[m.IndexOffset+2*i:])) >= m.Vertices {
				t.Fatalf("%s: index %d out of range", id, i)
			}
		}
		next := 0
		for _, p := range m.Parts {
			if p.IndexStart != next {
				t.Fatalf("%s: parts do not tile the index run", id)
			}
			next += p.IndexCount
		}
		if next != m.Indices {
			t.Fatalf("%s: parts cover %d of %d indices", id, next, m.Indices)
		}
	}
	// the C4 brick is not centred (restLift negative), the ammo box is
	if b := head.Meshes["c4"].Bounds; !(b[1] > 0) {
		t.Fatalf("c4 bounds %v", b)
	}
	var js struct {
		NoModel  []string `json:"noModel"`
		Textures []struct {
			File string `json:"file"`
		} `json:"textures"`
		Unreadable []any `json:"unreadableTextures"`
		Models     map[string]struct {
			RestLift float64 `json:"restLift"`
		} `json:"models"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "gadget-models.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &js); err != nil {
		t.Fatal(err)
	}
	if len(js.NoModel) != 2 || len(js.Models) != 7 || len(js.Textures) != 14 || len(js.Unreadable) != 0 {
		t.Fatalf("noModel %v models %d textures %d unreadable %d", js.NoModel, len(js.Models), len(js.Textures), len(js.Unreadable))
	}
	if js.Models["c4"].RestLift >= 0 || js.Models["ammobox"].RestLift <= 0 {
		t.Fatalf("restLift c4 %v ammobox %v", js.Models["c4"].RestLift, js.Models["ammobox"].RestLift)
	}
	for _, tx := range js.Textures {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(tx.File))); err != nil {
			t.Fatal(err)
		}
	}

	// sounds: 17 templates added to the graph (19 rows: two were there already), rows per gadget, the FFD+0xf0 key of 16 weapons
	var gs struct {
		Rows []struct {
			Gadget   string `json:"gadget"`
			Kind     string `json:"kind"`
			Template string `json:"template"`
			InGraph  bool   `json:"inGraph"`
		} `json:"rows"`
	}
	raw, err = os.ReadFile(filepath.Join(root, "common", "fx", "gadget-sounds.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &gs); err != nil {
		t.Fatal(err)
	}
	var graph struct {
		Templates map[string]json.RawMessage `json:"templates"`
	}
	raw, err = os.ReadFile(filepath.Join(root, "common", "fx", "sound-graphs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &graph); err != nil {
		t.Fatal(err)
	}
	waves, templates := 0, 0
	for _, r := range gs.Rows {
		if r.Kind == "wave" {
			waves++
			continue
		}
		templates++
		if _, ok := graph.Templates[r.Template]; !ok {
			t.Fatalf("%s: template %s is not in sound-graphs.json", r.Gadget, r.Template)
		}
	}
	if templates != 19 || waves != 3 {
		t.Fatalf("gadget-sounds rows: %d templates %d waves", templates, waves)
	}
	var w struct {
		Weapons map[string]struct {
			Sound struct {
				EndTemplate *string `json:"endTemplate"`
			} `json:"sound"`
		} `json:"weapons"`
	}
	raw, err = os.ReadFile(filepath.Join(root, "common", "fx", "weapons.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &w); err != nil {
		t.Fatal(err)
	}
	ends := 0
	for id, row := range w.Weapons {
		if row.Sound.EndTemplate == nil {
			continue
		}
		ends++
		if _, ok := graph.Templates[*row.Sound.EndTemplate]; !ok {
			t.Fatalf("%s: end template %s is not in sound-graphs.json", id, *row.Sound.EndTemplate)
		}
	}
	if ends != 16 {
		t.Fatalf("weapons with an end template: %d, want 16", ends)
	}
}

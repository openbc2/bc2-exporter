package main

// visual-mods (world tool, only when named in --only; needs --fe): the visual transform modifiers of the static world objects, for the
// Rust port (OpenBC2 bc2-data `visual_mods.rs`, render gpu.rs spin step). Output <out>/<map>/world/visual_modifiers.json.
//
// Data [C]: every GameSharedResources.StaticModelEntityData of the export tree's dbx (<fe>/dbx/**/*.dbx.json) whose array
// `VisualTransformModifiers` is not empty; its items are refs to instances of the same partition, in list order (the Rust side composes
// them in that order). Three classes exist in the Arica tree (19 objects):
//   Entity.PingPongRotationVisualTransformModifierData: UseRandomTiming (byte), RotationAxis (raX / raY / raZ), MinAngleInDegrees,
//     MaxAngleInDegrees, Frequency (f32)  -> radar dish, objective dish, wires, window hatches, barn door, crane, propeller (2nd)
//   Entity.RotationVisualTransformModifierData: UseRandomTiming, RotationAxis, DegreesPerSecond (f32), IsStaticRotation (byte)
//     -> wind generator propeller (1st), MarkV ship (2nd)
//   Entity.LinearMovementVisualTransformModifierData: UseRandomTiming, MinOffset / MaxOffset (Vec3: 4 floats, the 4th is padding), Frequency
//     -> distant ships (destroyer, destroyer big, MarkV 1st)
// Any other class is an error (a new class must be read, not dropped).
// Key: the object's `Mesh` ref stem (".../<name>_mesh", lower case), the same string as a world.json batch `mesh`. A mesh stem that a
// StaticModelEntityData WITHOUT modifiers also uses is listed in `shared_mesh` (the Rust side cannot tell those placements apart).
// Coverage (stdout and `coverage` in the file): per object the modifier count and, with --world-pack, the world.json batches and
// placements of its mesh (0 = not placed on this map's world).

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type vmModifier struct {
	Type            string      `json:"type"`
	UseRandomTiming bool        `json:"use_random_timing"`
	Axis            string      `json:"axis,omitempty"`
	MinDeg          *float64    `json:"min_deg,omitempty"`
	MaxDeg          *float64    `json:"max_deg,omitempty"`
	Frequency       *float64    `json:"frequency,omitempty"`
	DegreesPerSec   *float64    `json:"degrees_per_second,omitempty"`
	IsStatic        *bool       `json:"is_static_rotation,omitempty"`
	MinOffset       *[3]float64 `json:"min_offset,omitempty"`
	MaxOffset       *[3]float64 `json:"max_offset,omitempty"`
}

type vmObject struct {
	Blueprint string       `json:"blueprint"`
	Mesh      string       `json:"mesh"`
	Modifiers []vmModifier `json:"modifiers"`
}

type vmCoverage struct {
	Mesh       string `json:"mesh"`
	Modifiers  int    `json:"modifiers"`
	Batches    int    `json:"batches"`
	Placements int    `json:"placements"`
}

func vmF32(n *cpNode, name string) (float64, error) {
	f := n.field(name)
	if f == nil || len(f.Float32) != 1 {
		return 0, fmt.Errorf("field %s is not a single float32", name)
	}
	return float64(float32(float64(f.Float32[0]))), nil
}

func vmBool(n *cpNode, name string) (bool, error) {
	f := n.field(name)
	if f == nil || f.BytesHex == nil {
		return false, fmt.Errorf("field %s is not a bool", name)
	}
	switch *f.BytesHex {
	case "01":
		return true, nil
	case "00":
		return false, nil
	}
	return false, fmt.Errorf("field %s: bytes_hex %s", name, *f.BytesHex)
}

func vmVec3(n *cpNode, name string) (*[3]float64, error) {
	f := n.field(name)
	if f == nil || len(f.Float32) < 3 {
		return nil, fmt.Errorf("field %s is not a Vec3", name)
	}
	v := [3]float64{}
	for i := 0; i < 3; i++ {
		v[i] = float64(float32(float64(f.Float32[i])))
	}
	return &v, nil
}

func vmAxis(n *cpNode) (string, error) {
	text, ok := n.text("RotationAxis")
	if !ok {
		return "", fmt.Errorf("no RotationAxis")
	}
	switch text {
	case "raX":
		return "x", nil
	case "raY":
		return "y", nil
	case "raZ":
		return "z", nil
	}
	return "", fmt.Errorf("RotationAxis %q", text)
}

// vmRead: one modifier instance.
func vmRead(in *cpNode) (vmModifier, error) {
	m := vmModifier{}
	random, err := vmBool(in, "UseRandomTiming")
	if err != nil {
		return m, err
	}
	m.UseRandomTiming = random
	typ := in.attr("type")
	switch typ {
	case "Entity.PingPongRotationVisualTransformModifierData":
		m.Type = "ping_pong_rotation"
		if m.Axis, err = vmAxis(in); err != nil {
			return m, err
		}
		lo, err1 := vmF32(in, "MinAngleInDegrees")
		hi, err2 := vmF32(in, "MaxAngleInDegrees")
		fr, err3 := vmF32(in, "Frequency")
		for _, e := range []error{err1, err2, err3} {
			if e != nil {
				return m, e
			}
		}
		m.MinDeg, m.MaxDeg, m.Frequency = &lo, &hi, &fr
	case "Entity.RotationVisualTransformModifierData":
		m.Type = "rotation"
		if m.Axis, err = vmAxis(in); err != nil {
			return m, err
		}
		dps, err1 := vmF32(in, "DegreesPerSecond")
		static, err2 := vmBool(in, "IsStaticRotation")
		for _, e := range []error{err1, err2} {
			if e != nil {
				return m, e
			}
		}
		m.DegreesPerSec, m.IsStatic = &dps, &static
	case "Entity.LinearMovementVisualTransformModifierData":
		m.Type = "linear_movement"
		lo, err1 := vmVec3(in, "MinOffset")
		hi, err2 := vmVec3(in, "MaxOffset")
		fr, err3 := vmF32(in, "Frequency")
		for _, e := range []error{err1, err2, err3} {
			if e != nil {
				return m, e
			}
		}
		m.MinOffset, m.MaxOffset, m.Frequency = lo, hi, &fr
	default:
		return m, fmt.Errorf("unknown modifier class %s", typ)
	}
	return m, nil
}

// vmScan: the objects with modifiers of one dbx file, and every mesh stem a StaticModelEntityData without modifiers uses.
func vmScan(data []byte, rel string) (objects []vmObject, plain []string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%s: %v", rel, r)
		}
	}()
	part := cpIndexPartition(data)
	for _, in := range part.ordered {
		if !strings.HasSuffix(in.attr("type"), ".StaticModelEntityData") {
			continue
		}
		ref, st := in.ref("Mesh")
		if st != 2 {
			continue
		}
		stem, ok := cpoStem(ref)
		if !ok {
			return nil, nil, fmt.Errorf("%s: Mesh ref without guid: %s", rel, ref)
		}
		stem = strings.ToLower(stem)
		items, _ := in.items("VisualTransformModifiers")
		if len(items) == 0 {
			plain = append(plain, stem)
			continue
		}
		obj := vmObject{Blueprint: strings.TrimSuffix(rel, ".dbx.json"), Mesh: stem}
		for _, item := range items {
			guid := strings.ToLower(item.attr("ref"))
			target := part.byGuid[guid]
			if target == nil {
				return nil, nil, fmt.Errorf("%s: modifier %s not in the partition", rel, guid)
			}
			m, err := vmRead(target)
			if err != nil {
				return nil, nil, fmt.Errorf("%s %s: %v", rel, guid, err)
			}
			obj.Modifiers = append(obj.Modifiers, m)
		}
		objects = append(objects, obj)
	}
	return objects, plain, nil
}

func worldVisualMods(c *worldCtx) error {
	if c.fe == "" {
		return fmt.Errorf("visual-mods needs --fe (the export tree with dbx/)")
	}
	root := filepath.Join(c.fe, "dbx")
	var objects []vmObject
	plain := map[string]bool{}
	files := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".dbx.json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !strings.Contains(string(data), "StaticModelEntityData") {
			return nil
		}
		files++
		rel, _ := filepath.Rel(root, path)
		found, plainStems, err := vmScan(data, filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		objects = append(objects, found...)
		for _, s := range plainStems {
			plain[s] = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	sort.Slice(objects, func(i, j int) bool { return objects[i].Blueprint < objects[j].Blueprint })
	// world.json batches / placements per mesh (coverage only)
	type batchCount struct{ batches, placements int }
	placed := map[string]*batchCount{}
	if c.pack != "" {
		wj, err := os.ReadFile(filepath.Join(c.pack, "world.json"))
		if err != nil {
			return err
		}
		var world struct {
			Batches []struct {
				Mesh      string `json:"mesh"`
				Instances []int  `json:"instances"`
			} `json:"batches"`
		}
		if err := json.Unmarshal(wj, &world); err != nil {
			return fmt.Errorf("world.json: %v", err)
		}
		for _, b := range world.Batches {
			k := placed[b.Mesh]
			if k == nil {
				k = &batchCount{}
				placed[b.Mesh] = k
			}
			k.batches++
			k.placements += len(b.Instances)
		}
	}
	coverage := []vmCoverage{}
	shared := []string{}
	nPlaced, nPlacements := 0, 0
	for _, o := range objects {
		cv := vmCoverage{Mesh: o.Mesh, Modifiers: len(o.Modifiers)}
		if k := placed[o.Mesh]; k != nil {
			cv.Batches, cv.Placements = k.batches, k.placements
			nPlaced++
			nPlacements += k.placements
		}
		coverage = append(coverage, cv)
		if plain[o.Mesh] {
			shared = append(shared, o.Mesh)
		}
		fmt.Printf("  visual-mods: %s: %d modifiers, %d batches, %d placements\n", o.Blueprint, cv.Modifiers, cv.Batches, cv.Placements)
	}
	doc := map[string]any{"version": 1, "objects": objects, "shared_mesh": shared, "coverage": coverage}
	if err := writeJSON(filepath.Join(c.root, "visual_modifiers.json"), doc); err != nil {
		return err
	}
	fmt.Printf("visual-mods: %d dbx files with StaticModelEntityData, %d objects with modifiers, %d placed in world.json (%d placements), %d meshes shared with a plain object\n",
		files, len(objects), nPlaced, nPlacements, len(shared))
	return nil
}

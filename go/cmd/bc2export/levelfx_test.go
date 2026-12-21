package main

import (
	"encoding/json"
	"testing"
)

func lfxTestField(tag string, attrs map[string]string, children ...*sdNode) *sdNode {
	return &sdNode{Tag: tag, Attrs: attrs, Children: children}
}

// The path of a ref inside lists and groups, and the group it stands in (the offset / rotation of a fire effect).
func TestLfxVisit(t *testing.T) {
	effect := lfxTestField("field", map[string]string{"name": "Effect", "ref": "FX/A/GUID"})
	entry := lfxTestField("complex", map[string]string{}, effect)
	inst := lfxTestField("instance", map[string]string{},
		lfxTestField("field", map[string]string{"name": "Other", "ref": "null"}),
		lfxTestField("array", map[string]string{"name": "FireEffects1p"}, lfxTestField("complex", map[string]string{}), entry))
	n := 0
	lfxVisit(inst, "", nil, func(ref, path string, in *sdNode) {
		n++
		if ref != "FX/A/GUID" || path != "FireEffects1p[1].Effect" || in != entry {
			t.Errorf("ref %s path %s entry %v", ref, path, in)
		}
	})
	if n != 1 {
		t.Errorf("%d refs", n)
	}
}

func TestLfxFields(t *testing.T) {
	m4 := []any{1.0, 0.0, 0.0, b2Junk, 0.0, 1.0, 0.0, b2Junk, 0.0, 0.0, 1.0, b2Junk, 7.0, 8.0, 9.0, b2Junk}
	n := lfxTestField("instance", nil,
		&sdNode{Tag: "complex", Attrs: map[string]string{"name": "Transform"}, Float32: m4},
		&sdNode{Tag: "field", Attrs: map[string]string{"name": "CompositeMeshPartIndex"}, Float32: []any{"NaN"}, Int32: []int64{-1}},
		&sdNode{Tag: "array", Attrs: map[string]string{"name": "CompositeMeshPartNames"}, Float32: []any{-6.5e-28}, Int32: []int64{-1840259815}},
		&sdNode{Tag: "field", Attrs: map[string]string{"name": "Local", "ref": "0A7955E5-F4F5-4BD2-9EBD-6B0B1147F688"}})
	got := string(pyDump(fullFields(n, nil), false))
	want := string(pyDump(om("transform", []any{1.0, 0.0, 0.0, 0.0, 1.0, 0.0, 0.0, 0.0, 1.0, 7.0, 8.0, 9.0},
		"compositeMeshPartIndex", -1, "compositeMeshPartNames", []any{int64(0x924fdd19)}), false))
	if got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// The pack above the reader's limit is an error, not a file the client refuses.
func TestLfxEffectsLimit(t *testing.T) {
	docs := map[string]*omap{"a": om("emitters", []any{})}
	if _, _, _, err := lfxEffects(docs, map[string]map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	var many []any
	for i := 0; i <= levelFxMaxEmitters; i++ {
		many = append(many, om("template", om(), "processors", om()))
	}
	docs["b"] = om("emitters", many)
	if _, _, _, err := lfxEffects(docs, map[string]map[string]bool{}); err == nil {
		t.Error("an effect above the emitter limit passed")
	}
}

// The gaps manifest: an effect is carried when a pack has its emitters or it has sounds; being named is not enough.
func TestGapLevelEffects(t *testing.T) {
	var refs, level map[string]any
	if err := json.Unmarshal([]byte(`{"effects":{"a":{"partition":"FX/A","file":"effects-level.json","sounds":[]},
		"b":{"partition":"FX/B","file":null,"sounds":[{}]},"c":{"partition":"FX/C","file":null,"sounds":[],"why":"no root entity"}}}`), &refs); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{"problems":["x"]}`), &level); err != nil {
		t.Fatal(err)
	}
	carried, why, problems := gapLevelEffects(refs, level)
	if !carried["fx/a"] || !carried["fx/b"] || carried["fx/c"] || why["fx/c"] != "no root entity" || len(problems) != 1 {
		t.Errorf("%v %v %v", carried, why, problems)
	}
}

// effects.json keeps the short key of a name two effects share.
func TestLfxEffectKey(t *testing.T) {
	table := &lfxTable{effects: map[string]string{}, home: map[string]string{"fx_a": "fx/one/fx_a"}}
	if k := table.effectKey("FX/Two/FX_A"); k != "fx/two/fx_a" {
		t.Errorf("other effect: %s", k)
	}
	if k := table.effectKey("FX/One/FX_A"); k != "fx_a" {
		t.Errorf("home effect: %s", k)
	}
}

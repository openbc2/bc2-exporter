package main

import (
	"encoding/binary"
	"math"
	"testing"

	"bc2export/internal/dbx"
)

func wxRaw(name string, words ...uint32) *dbx.Node {
	raw := make([]byte, 4*len(words))
	for i, w := range words {
		binary.BigEndian.PutUint32(raw[4*i:], w)
	}
	return &dbx.Node{Tag: "field", Attrs: []dbx.Attr{{Key: "name", Val: name}}, Kind: dbx.KindRaw, Count: len(words), Width: 4, Raw: raw}
}

func f32w(f float32) uint32 { return math.Float32bits(f) }

// The flattening of a weather instance: floats per word (the Vec3 pad word and NaN are null), the named int fields as ints, bools, enums,
// refs (null ref = nil), nested structs by path, Name / MemoryReportGroup left out.
func TestWxLeavesFlatten(t *testing.T) {
	inst := &dbx.Node{Tag: "instance", Kind: dbx.KindElem, Children: []*dbx.Node{
		{Tag: "field", Attrs: []dbx.Attr{{Key: "name", Val: "Name"}}, Kind: dbx.KindStr, Text: "Weather/X/States/Y"},
		wxRaw("ViewDistance", f32w(250)),
		wxRaw("HaloColor", f32w(0.5), f32w(0.25), f32w(1), 0xcdcdcdcd),
		wxRaw("Junk", 0x7fc00000),
		wxRaw("BloomFlareCount", 4),
		{Tag: "field", Attrs: []dbx.Attr{{Key: "name", Val: "ApplyFog"}}, Kind: dbx.KindBytes, Raw: []byte{1}},
		{Tag: "field", Attrs: []dbx.Attr{{Key: "name", Val: "DofBlurFilter"}}, Kind: dbx.KindStr, Text: "BfGaussian9Pixels"},
		{Tag: "field", Attrs: []dbx.Attr{{Key: "ref", Val: "null"}, {Key: "name", Val: "LensFlare"}}, Kind: dbx.KindStr},
		{Tag: "complex", Attrs: []dbx.Attr{{Key: "name", Val: "PanoramicCloudLayer"}}, Kind: dbx.KindElem, Children: []*dbx.Node{wxRaw("Rotation", f32w(306.746))}},
	}}
	l := newWxLeaves()
	l.add("Weather.DynamicLensFlareData", "Sky.", inst)
	if _, ok := l.values.get("Sky.Name"); ok {
		t.Fatal("Name must be left out")
	}
	vd, _ := l.floats.get("Sky.ViewDistance")
	if got := vd.([]any); len(got) != 1 || got[0] != float64(250) {
		t.Fatalf("ViewDistance %v", got)
	}
	halo, _ := l.floats.get("Sky.HaloColor")
	if got := halo.([]any); len(got) != 4 || got[0] != 0.5 || got[3] != nil {
		t.Fatalf("HaloColor %v", got)
	}
	junk, _ := l.floats.get("Sky.Junk")
	if got := junk.([]any); got[0] != nil {
		t.Fatalf("NaN word %v", got)
	}
	if v, _ := l.values.get("Sky.BloomFlareCount"); v != 4 {
		t.Fatalf("BloomFlareCount %v", v)
	}
	if v, _ := l.values.get("Sky.ApplyFog"); v != true {
		t.Fatalf("ApplyFog %v", v)
	}
	if v, _ := l.values.get("Sky.DofBlurFilter"); v != "BfGaussian9Pixels" {
		t.Fatalf("DofBlurFilter %v", v)
	}
	if v, ok := l.values.get("Sky.LensFlare"); !ok || v != nil {
		t.Fatalf("LensFlare %v %v", v, ok)
	}
	if _, ok := l.floats.get("Sky.PanoramicCloudLayer.Rotation"); !ok {
		t.Fatal("nested struct leaf missing")
	}
}

// The start state: the spawn entities' State, else the agreed DefaultState, else (no entities) the system's one state of its own folder.
func TestWxStart(t *testing.T) {
	states := []any{"weather/default/states/default", "weather/default/states/nolighting", "weather/r_mp_06/states/day_1", "weather/r_mp_06/states/day_1",
		"weather/r_mp_06/states/mp06_default", "weather/r_mp_06/states/mp06_us_win", "weather/r_mp_06/states/mp06_ru_win"}
	arica := []*omap{
		om("State", 4, "DefaultState", 0, "StartTransitionOnSpawn", true),
		om("State", 6, "DefaultState", 0, "StartTransitionOnSpawn", false),
		om("State", 5, "DefaultState", 0, "StartTransitionOnSpawn", false),
	}
	if i, rule := wxStart(arica, states, "weather/r_mp_06/weathersystem_mp_06"); i != 4 || rule != "spawn" {
		t.Fatalf("arica: %d %s", i, rule)
	}
	noSpawn := []*omap{om("State", 5, "DefaultState", 2, "StartTransitionOnSpawn", false), om("State", 6, "DefaultState", 2, "StartTransitionOnSpawn", false)}
	if i, rule := wxStart(noSpawn, states, "weather/r_mp_06/weathersystem_mp_06"); i != 2 || rule != "default" {
		t.Fatalf("default: %d %s", i, rule)
	}
	disagree := []*omap{om("State", 5, "DefaultState", 2, "StartTransitionOnSpawn", false), om("State", 6, "DefaultState", 3, "StartTransitionOnSpawn", false)}
	if i, _ := wxStart(disagree, states, "weather/r_mp_06/weathersystem_mp_06"); i != -1 {
		t.Fatalf("disagreeing defaults: %d", i)
	}
	only := []any{"weather/default/states/default", "weather/bc1_oasis/states/day"}
	if i, rule := wxStart(nil, only, "weather/bc1_oasis/weathersystem_bc1_oasis_weather"); i != 1 || rule != "only" {
		t.Fatalf("only: %d %s", i, rule)
	}
}

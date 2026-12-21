package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

func sgTestPort(wire int64) *b3Inst {
	return &b3Inst{typ: "Audio.SoundNodePort", f: &b3Obj{keys: []string{"WireIndex"}, m: map[string]any{"WireIndex": b3FI{0, wire}}}}
}

func sgTestInst(typ string, kv ...any) *b3Inst {
	f := &b3Obj{m: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		k := kv[i].(string)
		f.keys = append(f.keys, k)
		f.m[k] = kv[i+1]
	}
	return &b3Inst{typ: typ, f: f}
}

// Start (wire 0) and IsFirstPerson (wire 1) are received into slots 2 / 3; a DeMux selects on slot 3 and triggers on slot 2;
// its output 1 (wire 5) starts a sampler. A second sampler reads slot 2 directly.
func TestSoundGraphGate(t *testing.T) {
	inst := map[string]*b3Inst{
		"tmpl":   sgTestInst("Audio.SoundTemplate", "PublicParameters", []any{b3Ref("pfp")}, "PublicEvents", []any{b3Ref("pstart")}),
		"pfp":    sgTestInst("Audio.SoundGraphParameter", "Name", "IsFirstPerson", "WireIndex", b3FI{0, 1}),
		"pstart": sgTestInst("Audio.SoundGraphEvent", "Name", "Start", "WireIndex", b3FI{0, 0}),
		"o2":     sgTestPort(2), "o3": sgTestPort(3), "o4": sgTestPort(4), "o5": sgTestPort(5),
		"re1":  sgTestInst("Audio.ReceiveEntry", "Out", b3Ref("o2"), "Source", b3Ref("pstart")),
		"re2":  sgTestInst("Audio.ReceiveEntry", "Out", b3Ref("o3"), "Source", b3Ref("pfp")),
		"out0": sgTestInst("Audio.DeMuxOutput", "Trigger", b3Ref("o4")),
		"out1": sgTestInst("Audio.DeMuxOutput", "Trigger", b3Ref("o5")),
		"dm":   sgTestInst("Audio.DeMuxNode", "Value", b3Ref("o3"), "Trigger", b3Ref("o2"), "Outputs", []any{b3Ref("out0"), b3Ref("out1")}),
		"g1":   sgTestInst("Audio.SamplerGroup", "Trigger", b3Ref("o5")),
		"g2":   sgTestInst("Audio.SamplerGroup", "Trigger", b3Ref("o2")),
	}
	g := &b3Graph{inst: inst, order: []string{"tmpl", "pfp", "pstart", "re1", "re2", "dm", "out0", "out1", "g1", "g2"}}
	gate := g.gateFn(inst["tmpl"])
	o, ok := gate(inst["g1"]).(*omap)
	if !ok {
		t.Fatalf("g1 has no gate")
	}
	if p, _ := o.get("param"); p != "IsFirstPerson" {
		t.Fatalf("param %v", p)
	}
	if i, _ := o.get("index"); i != 1 {
		t.Fatalf("index %v", i)
	}
	if gate(inst["g2"]) != nil {
		t.Fatalf("g2 must have no gate")
	}
}

func TestSoundGraphGatedRow(t *testing.T) {
	row := sgGated(nil, om("role", "close"))
	if row.has("gate") || row.has("trigger") {
		t.Fatalf("no gate expected")
	}
	row = sgGated(om("trigger", "Stop"), om("role", "close"))
	if row.has("gate") || !row.has("trigger") {
		t.Fatalf("Stop trigger without DeMux")
	}
}

func TestVehicleSoundGraph(t *testing.T) {
	if !gameValid(defaultGame) {
		t.Skip("game folder not found")
	}
	a, err := newAudioCtx(defaultGame, "arica", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	horns := om()
	r, err := graphVehicleRefs(a, horns)
	if err != nil {
		t.Fatal(err)
	}
	file, err := r.graphVehicleFile(nil, horns)
	if err != nil {
		t.Fatal(err)
	}
	var pack struct {
		Counts    struct{ Templates int }
		Templates map[string]struct{ Nodes []map[string]any }
		Horns     map[string]struct {
			RateOfFire            float64 `json:"rate_of_fire"`
			WaitForTriggerRelease bool    `json:"wait_for_trigger_release"`
		}
	}
	if err := json.Unmarshal(file.data, &pack); err != nil {
		t.Fatal(err)
	}
	// 12 + the Humvee's engine templates (vhSpecs gained humvee)
	if n := len(pack.Templates); n != 14 || pack.Counts.Templates != n {
		t.Fatalf("vehicle templates = %d, counts.templates = %d, want 14", n, pack.Counts.Templates)
	}
	humvee := pack.Horns["humvee"]
	if horn := pack.Horns["quadbike"]; horn.RateOfFire != 225 || !horn.WaitForTriggerRelease || humvee.RateOfFire != 300 || len(pack.Horns) != 2 {
		t.Fatalf("unexpected Arica horn firing rows: %v", pack.Horns)
	}
	if _, ok := pack.Templates["Sound/Vehicles/Land/Horns/Quadbike_Horn_01"]; !ok {
		t.Fatal("quad horn template missing")
	}
	// The quad's dbx has a slew limiter and a DeltaGroup with two wired ports.
	quad := pack.Templates["Sound/Vehicles/Land/QuadBike/QuadBike_Full"]
	for _, wantJSON := range []string{
		`{"type":"ParameterFilterLinearNode","Name":"Smooth Throttle",
		  "In":{"wire":99,"value":1,"kind":"param"},"Out":{"wire":43,"value":0,"kind":"param"},
		  "AttackSpeed":{"wire":-1,"value":4,"kind":"param"},"ReleaseSpeed":{"wire":-1,"value":3,"kind":"param"}}`,
		`{"type":"DeltaNode","Name":"Delta","Deltas":[{"type":"DeltaGroup",
		  "In":{"wire":41,"value":0,"kind":"param"},"Delta":{"wire":42,"value":0,"kind":"param"}}]}`,
	} {
		var want map[string]any
		if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
			t.Fatal(err)
		}
		var got map[string]any
		for _, node := range quad.Nodes {
			if node["type"] == want["type"] && node["Name"] == want["Name"] {
				got = node
				break
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("QuadBike %s: got %v, want %v", want["Name"], got, want)
		}
	}
}

package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestAnimRustPKMPlayback(t *testing.T) {
	game, _, err := findGame("")
	if err != nil {
		t.Skip("game folder not found")
	}
	m, err := loadMap(game, "arica")
	if err != nil {
		t.Fatal(err)
	}
	a, err := newArCtx(game, m)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(a.scratch) })
	const name = "Objects/Weapons/Handheld/RU_lmg_PKM/RU_lmg_PKM_AnimTree1P"
	tree, err := a.tree(name)
	if err != nil {
		t.Fatal(err)
	}
	data, err := arTreesJSON(a, []*arTree{tree}, nil, nil, &arLoad{})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Trees []struct {
			NodesFrom string `json:"nodes_from"`
			Controls  []struct {
				Node int
				Clip string
			}
			Playback []struct {
				Node                 int
				LoopMode             *uint32            `json:"loop_mode"`
				ReentryMode          *uint32            `json:"reentry_mode"`
				ScaledTimeParameter  *int16             `json:"scaled_time_parameter"`
				PhaseOutputParameter *int16             `json:"phase_output_parameter"`
				TimeRecord           map[string]float32 `json:"time_record"`
			} `json:"clip_playback"`
		}
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Trees) != 1 || doc.Trees[0].NodesFrom != name {
		t.Fatalf("expected the PKM tree's own nodes in trees.json, got %d trees (source %q)", len(doc.Trees), tree.nodesFrom)
	}
	const clip = "Characters/Animations/1P/1P_RandomDelta"
	randomDelta := make(map[int]bool)
	for _, control := range doc.Trees[0].Controls {
		if control.Clip == clip {
			randomDelta[control.Node] = true
		}
	}
	want := map[int]bool{132: true, 137: true, 141: true, 145: true, 244: true, 249: true, 253: true, 257: true}
	for _, p := range doc.Trees[0].Playback {
		if !want[p.Node] {
			continue
		}
		delete(want, p.Node)
		if !randomDelta[p.Node] {
			t.Errorf("node %d: no control for %s", p.Node, clip)
		}
		if p.LoopMode == nil || *p.LoopMode != 1 || p.ReentryMode == nil || *p.ReentryMode != 2 {
			t.Errorf("node %d: want loop_mode=1 and reentry_mode=2", p.Node)
		}
		if p.ScaledTimeParameter == nil || *p.ScaledTimeParameter != -1 || p.PhaseOutputParameter == nil || *p.PhaseOutputParameter != -1 {
			t.Errorf("node %d: want both float parameter bindings unbound (-1)", p.Node)
		}
		if got := p.TimeRecord["duration"]; got != 20.000002 {
			t.Errorf("node %d: duration = %g, want 20.000002", p.Node, got)
		}
		for _, field := range []string{"mode_3_denominator", "mode_4_denominator"} {
			if got, ok := p.TimeRecord[field]; !ok || got != 0 {
				t.Errorf("node %d: %s = %g (present=%t), want 0", p.Node, field, got, ok)
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("missing playback rows for nodes %v", want)
	}
}

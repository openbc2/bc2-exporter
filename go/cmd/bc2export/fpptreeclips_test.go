package main

import (
	"reflect"
	"testing"
)

func TestFppAdditionalTreeClips(t *testing.T) {
	const run = "Animations/Weapons/Handheld/Example/1P/1P_RunDelta"
	const idle = "Animations/Weapons/Handheld/Example/1P/1P_Idle"
	refs := fppTreeClipRefs([]*arTree{
		{controls: []arControl{{clip: run, node: 51}, {clip: "Shared/Run", node: 49}, {clip: "?Missing/Clip", node: 72}}},
		{controls: []arControl{{clip: "animations/weapons/handheld/example/1p/1p_rundelta.res", node: 49}, {clip: run, node: 51}},
			replacement: []string{idle}},
	})
	game := map[string]*entryInfo{
		fppClipPathKey(run) + ".res":  {Name: run + ".res", Type: "DeltaAnimation"},
		fppClipPathKey(idle) + ".res": {Name: idle + ".res", Type: "GrannyAnimation"},
	}
	got, skipped := fppAdditionalTreeClips(refs, map[string]bool{"shared/run": true}, func(name string) *entryInfo {
		return game[name]
	})
	want := []zfRes{{Name: idle + ".res"}, {Name: run + ".res", Delta: true, Nodes: []int{49, 51}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("clips = %+v, want %+v", got, want)
	}
	if want := []string{"missing/clip (no resource in the map or weapon archives)"}; !reflect.DeepEqual(skipped, want) {
		t.Fatalf("skipped = %v, want %v", skipped, want)
	}
}

package main

import (
	"math"
	"testing"
)

func TestWsRematrix(t *testing.T) {
	six := make([]int16, 6)
	// one impulse per channel: swresample's default 5.1 -> stereo matrix (FL FR FC LFE BL BR), float output, no normalisation
	want := [6][2]float64{{1, 0}, {0, 1}, {math.Sqrt2 / 2, math.Sqrt2 / 2}, {0, 0}, {math.Sqrt2 / 2, 0}, {0, math.Sqrt2 / 2}}
	for c := 0; c < 6; c++ {
		for i := range six {
			six[i] = 0
		}
		six[c] = 16384
		out, err := wsRematrix(six, 6, 2)
		if err != nil {
			t.Fatal(err)
		}
		for k := 0; k < 2; k++ {
			if got := float64(out[k]) / 0.5; math.Abs(got-want[c][k]) > 1e-6 {
				t.Errorf("channel %d -> out %d: %v, want %v", c, k, got, want[c][k])
			}
		}
	}
	m, _ := wsRematrix([]int16{16384, 16384}, 2, 1) // f32 output of ffmpeg: no normalisation, .7071 per channel
	if got := float64(m[0]) / 0.5; math.Abs(got-math.Sqrt2) > 1e-6 {
		t.Errorf("2 -> 1: %v", got)
	}
	if _, err := wsRematrix(make([]int16, 8), 4, 2); err == nil {
		t.Error("4 -> 2 channels must be refused")
	}
}

func TestWsHelpers(t *testing.T) {
	if wsSecondLast("sound/ambients/fire_rumble/abc") != "fire_rumble" {
		t.Error("wsSecondLast")
	}
	if whole, lp := wsClassify("LtForward", nil, 44100); !whole || lp != nil {
		t.Error("whole-file loop")
	}
	if whole, lp := wsClassify("LtForward", &[2]int{44100, 88200}, 44100); whole || lp == nil || *lp != [2]int{48000, 96000} {
		t.Errorf("segment loop: %v %v", whole, lp)
	}
	if got := wsPyList([]string{"A", "B"}); got != "['A', 'B']" {
		t.Error(got)
	}
	if wsOpusName("sound/wav/Sound/Ambients/x/Y_Wave.wav", 2) != "s2__Ambients__x__Y_Wave.opus" {
		t.Error("wsOpusName")
	}
	for _, sel := range wsSelections {
		if len(sel.weapons) == 0 || sel.level == "" {
			t.Error("frozen selection incomplete")
		}
	}
}

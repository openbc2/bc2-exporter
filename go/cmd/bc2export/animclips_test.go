package main

import "testing"

func TestAnimClipsMatch(t *testing.T) {
	pats, err := acParsePatterns("Ru_SmokeIdle_0[12], ai_relaxedsalute ,")
	if err != nil {
		t.Fatal(err)
	}
	if len(pats) != 2 {
		t.Fatalf("patterns = %d, want 2", len(pats))
	}
	yes := []string{
		"Animations/Cutscenes/ROME/Sp02/Russian_Smoker/3p/Ru_SmokeIdle_01",
		"Animations/Sp01/AI_RelaxedSalute.res",
	}
	no := []string{"Animations/Cutscenes/Ru_SmokeIdle_03", "Animations/AI_RelaxedWave"}
	for _, n := range yes {
		if !acMatches(pats, n) {
			t.Errorf("%s should match", n)
		}
	}
	for _, n := range no {
		if acMatches(pats, n) {
			t.Errorf("%s should not match", n)
		}
	}
	if _, err := acParsePatterns("("); err == nil {
		t.Error("bad regexp accepted")
	}
	if _, err := acParsePatterns(" , "); err == nil {
		t.Error("empty pattern list accepted")
	}
}

func TestAnimClipsSoldierRule(t *testing.T) {
	core := []int{1, 2, 3}
	if !acIsSoldier(core, func(b int) bool { return true }) {
		t.Error("clip with all core bones must be a soldier")
	}
	if acIsSoldier(core, func(b int) bool { return b != 2 }) {
		t.Error("clip missing a core bone (legs / hips) must be left out")
	}
	if acIsSoldier([]int{1, -1}, func(int) bool { return true }) {
		t.Error("unknown core bone must not pass")
	}
}

func TestAnimClipsTravel(t *testing.T) {
	bones := []a3Bone{
		{Name: "grannyRootBone", Position: []float64{0, 0, 0}, Orientation: []float64{0, 0, 0, 1}},
		{Name: "Hips", Position: []float64{0, 1, 0}, Orientation: []float64{0, 0, 0, 1}},
	}
	// hips move 3 m in x and 4 m in z, 2 m up (vertical is not travel)
	tracks := map[int][]float64{1: {0, 1, 0, 0, 0, 0, 1, 3, 3, 4, 0, 0, 0, 1}}
	if got := acTravel(bones, tracks, 2, 0, 1); got < 4.99 || got > 5.01 {
		t.Errorf("travel = %v, want 5", got)
	}
}

func TestAnimClipsHipsScale(t *testing.T) {
	if acHipsScale(1.03) != 1 || acHipsScale(0.9) != 1 {
		t.Error("a hips height in metres must stay")
	}
	if acHipsScale(79) != 0.01 {
		t.Error("a hips height of 79 is centimetres")
	}
	v := []float64{100, 200, 300, 0, 0, 0, 1, 10, 20, 30, 0, 0, 0, 1}
	acScaleTrack(v, 0.01)
	if v[0] != 1 || v[1] != 2 || v[2] != 3 || v[6] != 1 || v[7] != 0.1 || v[13] != 1 {
		t.Errorf("scaled track = %v", v)
	}
}

package main

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestPlayerExtractsStep(t *testing.T) {
	sel, err := playerSelect(playerSteps, "", "extracts", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(sel) != 1 || !sel[0].rust || sel[0].mapID != "common" {
		t.Fatalf("want one common set B step, got %+v", sel)
	}
	got := playerArgv(sel, "OUT", "RUST", "GAME", "", "")[0]
	want := []string{"extracts", "--map", "arica", "--out", "RUST", "--game", "GAME"}
	if !slices.Equal(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
	got = playerArgv(sel, "OUT", "RUST", "GAME", "", "list.json")[0]
	want = []string{"extracts", "--map", "arica", "--out", "RUST", "--extracts", "list.json", "--game", "GAME"}
	if !slices.Equal(got, want) {
		t.Fatalf("argv with the override = %q, want %q", got, want)
	}
}

// the override list is part of the step's key, so a changed list reruns the step
func TestExtractsListIsPartOfTheKey(t *testing.T) {
	sel, err := playerSelect(playerSteps, "", "extracts", "", false)
	if err != nil {
		t.Fatal(err)
	}
	keys := func(digest string) string {
		k, err := playerKeys(sel, playerArgv(sel, "/o", "/o/rust", "/g", "", "list.json"), stepInputs{game: "g", extracts: digest}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return k[0].Key
	}
	if keys("a") == keys("b") || keys("a") != keys("a") {
		t.Fatal("the key must follow the digest of the override list")
	}
}

func TestEmbeddedExtractsListIsValid(t *testing.T) {
	list, err := parseExtracts(extractsDefault)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, s := range list.Sets {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"winter-sounds", "snow-textures", "humvee-desert"}) {
		t.Fatalf("sets = %v", names)
	}
}

func TestExtractsValidation(t *testing.T) {
	const good = `{"kind":"wave","src":"Sound/UI/A_Wave","out":"waves/a.opus"}`
	list := func(rows string) string {
		return `{"version":1,"sets":[{"name":"s","dir":"common/x","manifest":"m.json","rows":[` + rows + `]}]}`
	}
	cases := []struct{ name, json, want string }{
		{"ok", list(good), ""},
		{"not json", `{"version":`, "bad list"},
		{"unknown field", list(`{"kind":"wave","src":"a","out":"a.opus","colour":"red"}`), "unknown field"},
		{"wrong version", `{"version":2,"sets":[]}`, "version 2"},
		{"no sets", `{"version":1,"sets":[]}`, "no sets"},
		{"unknown kind", list(good + `,{"kind":"video","src":"Sound/UI/B","out":"waves/b.opus"}`), `set s row 2 (src "Sound/UI/B"): unknown kind "video"`},
		{"same out twice", list(good + `,{"kind":"wave","src":"Sound/UI/B_Wave","out":"waves/A.opus"}`), `set s row 2 (src "Sound/UI/B_Wave") writes`},
		{"mixed kinds", list(good + `,{"kind":"texture","src":"Tex","out":"t.dds"}`), "one manifest, one kind"},
		{"out escapes", list(`{"kind":"wave","src":"a","out":"../a.opus"}`), "relative path"},
		{"wrong extension", list(`{"kind":"wave","src":"a","out":"a.wav"}`), "must end in .opus"},
		{"unknown mix", list(`{"kind":"wave","src":"a","out":"a.opus","mix":"quad"}`), `unknown mix "quad"`},
		{"template without key", list(`{"kind":"wave","src":"a","out":"a.opus","template":"Sound/SimpleSound"}`), "template_key"},
		{"folder row needs slash", list(`{"kind":"wave","src":"Sound/*","out":"waves"}`), "folder ending in /"},
		{"texture set without level", list(`{"kind":"texture","src":"Tex","out":"t.dds"}`), "needs its level"},
		{"manifest collides", list(`{"kind":"wave","src":"a","out":"../x/m.json"}`), "relative path"},
	}
	for _, c := range cases {
		_, err := parseExtracts([]byte(c.json))
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v, want it to contain %q", c.name, err, c.want)
		}
	}
	// two sets writing the same path
	two := `{"version":1,"sets":[{"name":"a","dir":"d","manifest":"m.json","rows":[{"kind":"wave","src":"x","out":"w.opus"}]},` +
		`{"name":"b","dir":"d","manifest":"n.json","rows":[{"kind":"wave","src":"y","out":"W.opus"}]}]}`
	if _, err := parseExtracts([]byte(two)); err == nil || !strings.Contains(err.Error(), "writes too") {
		t.Errorf("two sets, one file: %v", err)
	}
}

func TestExtractWaveRow(t *testing.T) {
	const wind = "Sound/Big_World/Snow/Big_World_Snow_Wind/Example"
	const alarm = "Sound/UI/Game_Conquest_CriticalTicketLevel_Wave"
	rows := []any{
		extractWaveRow("waves/"+fxWaveFile(wind+"_Wave"), wind+"_WaveDataSns_1.res",
			waveInfo{Channels: 6, Rate: 32000, Frames: 40000}, 2, 0.75, nil, "alarm"),
		extractWaveRow("waves/"+fxWaveFile(alarm), alarm+".res",
			waveInfo{Channels: 2, Rate: 24000, Frames: 111270}, 2, 1, om("template", "Sound/SimpleSound", "loudness", 80, "bus", "DirectOut"), "alarm"),
	}
	var manifest struct {
		Version int
		Files   []struct {
			File           string
			GamePath       string `json:"game_path"`
			SourceChannels int    `json:"source_channels"`
			Channels       int
			DownmixRule    string   `json:"downmix_rule"`
			DownmixGain    *float64 `json:"downmix_gain"`
			SampleRate     int      `json:"sample_rate"`
			Seconds        float64
			Alarm          *struct {
				Template string
				Loudness float64
				Bus      string
			}
		}
	}
	if err := json.Unmarshal([]byte(jsStringify(om("version", 1, "files", rows), 1)), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Version != 1 || len(manifest.Files) != 2 {
		t.Fatalf("manifest = %+v", manifest)
	}
	bed, a := manifest.Files[0], manifest.Files[1]
	if bed.File != "waves/Big_World__Snow__Big_World_Snow_Wind__Example_Wave.opus" || bed.GamePath != wind+"_WaveDataSns_1.res" ||
		bed.SourceChannels != 6 || bed.Channels != 2 || bed.DownmixRule != extractsDownmixRule || bed.DownmixGain == nil || *bed.DownmixGain != 0.75 ||
		bed.SampleRate != 32000 || bed.Seconds != 1.25 || bed.Alarm != nil {
		t.Errorf("wind row = %+v", bed)
	}
	if a.File != "waves/UI__Game_Conquest_CriticalTicketLevel_Wave.opus" || a.GamePath != alarm+".res" ||
		a.SourceChannels != 2 || a.Channels != 2 || a.DownmixRule != "" || a.DownmixGain != nil ||
		a.SampleRate != 24000 || a.Seconds != 4.636 ||
		a.Alarm == nil || a.Alarm.Template != "Sound/SimpleSound" || a.Alarm.Loudness != 80 || a.Alarm.Bus != "DirectOut" {
		t.Errorf("alarm row = %+v, template = %+v", a, a.Alarm)
	}
}

func TestExtractsStereo(t *testing.T) {
	stereo, gain := extractsStereo([]int16{1000, 1000, -1000, 2000, -2000, 32767})
	if !slices.Equal(stereo, []int16{3707, -2293}) || gain != 1 {
		t.Fatalf("mix = %v, gain = %g", stereo, gain)
	}
	stereo, gain = extractsStereo([]int16{
		1000, 0, -1000, 0, 0, 0,
		32767, 32767, 0, 32767, 0, 0,
	})
	if want := 32767 / (32767 + 0.707*32767 + 32767); !slices.Equal(stereo, []int16{369, -369, 32767, 8558}) || math.Abs(gain-want) > 1e-12 {
		t.Fatalf("peak-limited mix = %v, gain = %g", stereo, gain)
	}
}

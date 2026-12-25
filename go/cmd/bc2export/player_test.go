package main

import (
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

// The ids the engine's build system and docs name; a change here is a rename to do on purpose.
const playerWantIDs = `ambient-fx animsound audio-go awards bot-bake c4-model collision-pack collision-pack-harvestcq collision-pack-mp001 collision-pack-mp002 collision-pack-mp003 collision-pack-mp004 collision-pack-mp005 collision-pack-mp007 collision-pack-mp008 collision-pack-mp009cq collision-pack-mp012cq collision-pack-mpsp005cq collision-pack-nam002 collision-pack-nam003 collision-pack-oasis conquest death-3p destruction-audio destruction-chunks destruction-pack destruction-pack-harvestcq destruction-pack-mp001 destruction-pack-mp002 destruction-pack-mp003 destruction-pack-mp004 destruction-pack-mp005 destruction-pack-mp007 destruction-pack-mp008 destruction-pack-mp009cq destruction-pack-mp012cq destruction-pack-mpsp005cq destruction-pack-nam002 destruction-pack-nam003 destruction-pack-oasis explosion-fx extracts fe-arica fe-harvestcq fe-mp001 fe-mp002 fe-mp003 fe-mp004 fe-mp005 fe-mp006 fe-mp006-materials fe-mp007 fe-mp008 fe-mp009cq fe-mp012cq fe-mpsp005cq fe-nam002-dbx fe-nam002-level fe-nam002-physics fe-nam002-sound fe-nam002-terrain fe-nam002-textures fe-nam003 fe-oasis flag-anim flag-material flag-pack fpp-arms fpp-camera-deltas fpp-go fpp-ladder fpp-sprint fpp-textures fx-data gadget-pack gadget-textures grenade-model hand-models handitems-3p hud-icons killcam-icons ladder-3p ladders locomotion mcom mcom-model melee-3p menu-music minimap-arica minimap-oasis motionsensor-model muzzle-fx objective-icons objmat-arica objmat-oasis optic-pack pane-crosswalk parachute parachute-3p rocket-pack rush rust-anim rust-anim3p rust-animsound rust-bangers rust-collapse-areas rust-collision-pack rust-destruction-audio rust-destruction-chunks rust-destruction-pack rust-explosion-fx rust-fpp rust-fpp-parts rust-fx rust-gaps rust-levelfx rust-levelfx-events rust-material-cubes rust-material-programs rust-objects-orig rust-packs rust-pane-crosswalk rust-point-light-programs rust-post-programs rust-props rust-ragdoll rust-reverb rust-shader-dump rust-shader-map rust-shadow-proxy rust-stationary rust-vehicle-projections rust-vehicle-spawns rust-vehicles rust-weather rust-weatherfx rust-winner-clips rust-world scope-reticles scoreboard-ranks screen-fx-assets sensor-sweep shader-dump sky-cloud-planes sky-clouds soldier-vo soldiermat-arica stationary terrain-material vehicle-fx vehicle-spawns vehicle-wrecks vehicles weapon-3p weaponmat weapons-go winter-trees world-go world-go-harvestcq world-go-mp001 world-go-mp002 world-go-mp003 world-go-mp004 world-go-mp005 world-go-mp007 world-go-mp008 world-go-mp009cq world-go-mp012cq world-go-mpsp005cq world-go-nam002 world-go-nam003 world-go-oasis world-lod world-lod-oasis world-sounds`

func TestPlayerTable(t *testing.T) {
	at := map[string]int{}
	var ids []string
	for i, s := range playerSteps {
		if _, dup := at[s.id]; dup {
			t.Errorf("step id %s twice", s.id)
		}
		at[s.id] = i
		ids = append(ids, s.id)
	}
	sort.Strings(ids)
	if got := strings.Join(ids, " "); got != playerWantIDs {
		t.Errorf("step ids changed:\n got %s\nwant %s", got, playerWantIDs)
	}
	// every need exists and comes earlier in the table: the table order is a serial order, so there is no cycle
	for i, s := range playerSteps {
		for _, n := range s.needs {
			j, ok := at[n]
			switch {
			case !ok:
				t.Errorf("%s needs unknown step %s", s.id, n)
			case j >= i:
				t.Errorf("%s needs %s, which comes later in the table", s.id, n)
			case playerSteps[j].dev && !s.dev:
				t.Errorf("%s needs the dev step %s", s.id, n)
			case playerSteps[j].report: // a failed one is never done: the step would wait and be left out
				t.Errorf("%s needs the report step %s", s.id, n)
			}
		}
	}
}

// A full run trims the export trees fe/<map>; a trimmed tree is restored only for a step that names a writer of it in its needs.
// So every step whose arguments read a tree names (directly) a step that writes into that tree. A report step names it too,
// for the order only: nothing is restored for it (TestPlayerPlanReport).
func TestPlayerTreeNeeds(t *testing.T) {
	const prefix = "{out}/fe/"
	tree := func(arg string) string {
		m, _, _ := strings.Cut(strings.TrimPrefix(arg, prefix), "/")
		return prefix + m
	}
	writes := map[string]string{} // step id -> the tree its --out is in
	for _, s := range playerSteps {
		for i := 1; i < len(s.args); i++ {
			if s.args[i-1] == "--out" && strings.HasPrefix(s.args[i], prefix) {
				writes[s.id] = tree(s.args[i])
			}
		}
	}
	reads := 0
	for _, s := range playerSteps {
		for i, a := range s.args {
			if !strings.HasPrefix(a, prefix) || (i > 0 && s.args[i-1] == "--out") {
				continue
			}
			reads++
			named := false
			for _, n := range s.needs {
				if writes[n] == tree(a) {
					named = true
				}
			}
			if !named {
				t.Errorf("%s reads %s but needs no step that writes it: %q", s.id, a, s.needs)
			}
		}
	}
	if reads == 0 {
		t.Fatal("no step reads an export tree: the test checks nothing")
	}
}

// A failed report step is a warning: the steps after it run, the run ends without an error, and it gets no stamp.
// The steps run this test binary: it exits 0 when no test matches and fails on a flag it does not know.
func TestPlayerRunReportFails(t *testing.T) {
	sel := []playerStep{
		{id: "report", report: true, mb: playerDefaultMB},
		{id: "later", mb: playerDefaultMB},
	}
	argv := [][]string{{"-no-such-flag"}, {"-test.run=^$"}}
	var stamped []string
	hooks := playerHooks{done: func(i int, t0, t1 time.Time) { stamped = append(stamped, sel[i].id) }}
	if err := playerRun(os.Args[0], sel, argv, 1, 4096, false, hooks); err != nil {
		t.Fatalf("a failed report step failed the run: %v", err)
	}
	if !slices.Equal(stamped, []string{"later"}) {
		t.Errorf("stamped %q, want only the later step", stamped)
	}
	// the same failure of another step fails the run
	sel[0].report = false
	err := playerRun(os.Args[0], sel, argv, 1, 4096, false, playerHooks{})
	if err == nil || !strings.Contains(err.Error(), "report") {
		t.Errorf("error %v, want the failed step named", err)
	}
}

// A report step never restores a trimmed export tree: it is left out, and runs when the tree is there.
func TestPlayerPlanReport(t *testing.T) {
	sel := []playerStep{
		{id: "fe", sub: "all", args: []string{"--out", "{out}/fe/arica"}},
		{id: "reader", sub: "world", args: []string{"--out", "{out}"}, needs: []string{"fe"}},
		{id: "report", sub: "gaps", needs: []string{"fe"}, report: true},
	}
	done := mustKeys(t, sel, stepInputs{}, nil)
	trimmedFe := *done[0]
	trimmedFe.Trimmed = true
	old := func(st *stepStamp) *stepStamp {
		c := *st
		c.Key = "old"
		return &c
	}
	for _, c := range []struct {
		name    string
		stamps  []*stepStamp
		want    []planAction
		leftOut bool
	}{
		{"tree trimmed, report changed", []*stepStamp{&trimmedFe, done[1], old(done[2])}, []planAction{planSkip, planSkip, planSkip}, true},
		{"tree trimmed, a reader restores it", []*stepStamp{&trimmedFe, old(done[1]), old(done[2])}, []planAction{planRestore, planRun, planRun}, false},
		{"tree there", []*stepStamp{done[0], done[1], old(done[2])}, []planAction{planSkip, planSkip, planRun}, false},
	} {
		act, why := playerPlan(sel, planInput{want: done, stamps: c.stamps, forced: make([]bool, 3), damaged: make([]string, 3), restore: make([]string, 3)})
		if !slices.Equal(act, c.want) {
			t.Errorf("%s: actions %v, want %v", c.name, act, c.want)
		}
		if got := act[2] == planSkip && why[2] != ""; got != c.leftOut {
			t.Errorf("%s: report reason %q", c.name, why[2])
		}
	}
	for _, s := range playerSteps {
		if s.report != (s.id == "rust-gaps") {
			t.Errorf("%s: report = %v", s.id, s.report)
		}
	}
}

func TestPlayerWinnerClips(t *testing.T) {
	sel, err := playerSelect(playerSteps, "arica", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sel {
		if s.id != "rust-winner-clips" {
			continue
		}
		if !s.rust || s.mapID != "common" || len(s.needs) != 0 {
			t.Errorf("winner clips must be a common set B step without dependencies: %+v", s)
		}
		got := playerArgv([]playerStep{s}, "OUT", "RUST", "GAME", "", "")[0]
		// --pack-name sets the base name for both winner-clips.json and winner-clips.bin.
		want := []string{"anim-clips", "--match", "Ru_SmokeIdle,Sitting0_Loop,CS_33_redford,AI_RelaxedSalute",
			"--out", "RUST/common/anim", "--pack-name", "winner-clips", "--game", "GAME"}
		if !slices.Equal(got, want) {
			t.Errorf("winner clips args = %q, want %q", got, want)
		}
		return
	}
	t.Fatal("rust-winner-clips missing from the default player selection")
}

// The Rush M-COM crate is part of the default selection (the game draws no crate without it) and needs no other map or export tree.
func TestPlayerMcomModel(t *testing.T) {
	sel, err := playerSelect(playerSteps, "arica", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sel {
		if s.id != "mcom-model" {
			continue
		}
		if s.rust || s.report || len(s.needs) != 0 {
			t.Errorf("mcom-model must be a set A step that reads only the game folder: %+v", s)
		}
		got := playerArgv([]playerStep{s}, "OUT", "RUST", "GAME", "", "")[0]
		if want := []string{"mcom-model", "--out", "OUT", "--game", "GAME"}; !slices.Equal(got, want) {
			t.Errorf("mcom-model args = %q, want %q", got, want)
		}
		return
	}
	t.Fatal("mcom-model missing from the default player selection")
}

// Every --maps selection holds the needs of its steps, with and without --dev.
func TestPlayerMapsClosed(t *testing.T) {
	sets := []string{"all", "", "oasis,mp_001"}
	for _, m := range playerMaps {
		sets = append(sets, m.id)
	}
	for _, maps := range sets {
		for _, dev := range []bool{false, true} {
			sel, err := playerSelect(playerSteps, maps, "", "", dev)
			if err != nil {
				t.Fatal(err)
			}
			in := map[string]bool{}
			for _, s := range sel {
				in[s.id] = true
				if s.dev && !dev {
					t.Errorf("--maps %q: dev step %s selected without --dev", maps, s.id)
				}
			}
			for _, s := range sel {
				for _, n := range s.needs {
					if !in[n] {
						t.Errorf("--maps %q dev=%v: %s needs %s, which is not selected", maps, dev, s.id, n)
					}
				}
			}
		}
	}
	if _, err := playerSelect(playerSteps, "nowhere", "", "", false); err == nil {
		t.Error("unknown map accepted")
	}
	if sel, _ := playerSelect(playerSteps, "all", "weaponmat,fx-data", "", false); len(sel) != 2 {
		t.Errorf("--only with a dev step: %d steps, want 2", len(sel))
	}
}

// --repo is an optional dev override: no step names it by default, and when given it lands on the fpp / anim3p steps only.
func TestPlayerRepoOptional(t *testing.T) {
	for _, repo := range []string{"", "R"} {
		for i, a := range playerArgv(playerSteps, "OUT", "RUST", "GAME", repo, "") {
			s, line := playerSteps[i], " "+strings.Join(a, " ")+" "
			want := repo != "" && (s.sub == "fpp" || s.sub == "anim3p")
			if got := strings.Contains(line, " --repo "); got != want {
				t.Errorf("repo %q: step %s: %s", repo, s.id, line)
			}
			if strings.Contains(line, "{") {
				t.Errorf("step %s: unfilled placeholder: %s", s.id, line)
			}
		}
	}
	for _, s := range playerSteps {
		if s.id == "shader-dump" && !s.dev {
			t.Error("shader-dump is a dev step (no player step reads the dump)")
		}
	}
}

// Packs and parts that exist as subcommands but are on purpose not a player step. Anything else that is registered must be named by a row:
// a pack run by hand into the dev data folder and forgotten here is missing from every player's export (2026-11-27: arms, dart, awards).
var playerNotListed = map[string]string{
	"audio:flags":           "the flag-pack subcommand writes the same common/flags pack",
	"audio:fxrust":          "Rust-port shot-feel pack (bc2-rust-data common/fx); not in the player export",
	"audio:levelfx":         "Rust-port level effects pack (bc2-rust-data common/fx/effects-level.json, effect-refs.json; reads the fxrust pack); not in the player export",
	"audio:levelfx-events":  "Rust-port level effect events (bc2-rust-data common/fx/level-events.json; reads the levelfx pack); not in the player export",
	"audio:vehicle-sounds":  "Rust-port vehicle sound graph pack (common/fx/vehicle-sounds.json)",
	"audio:projrust":        "Rust-port projectiles pack (bc2-rust-data common/projectiles; run together with fxrust, which writes its common/fx additions); not in the player export",
	"audio:gadgetrust":      "Rust-port gadget entity data pack (bc2-rust-data common/gadgets/gadgets.json; run together with fxrust and projrust); not in the player export",
	"audio:combatarearust":  "Rust-port combat-area rings (bc2-rust-data common/maps/combat-areas.json); not in the player export",
	"audio:opticrust":       "Rust-port sight variants pack (bc2-rust-data common/optics/optics.json); not in the player export",
	"audio:specrust":        "Rust-port soldier specializations pack (bc2-rust-data common/specializations); not in the player export",
	"audio:explosiverust":   "Rust-port server prop definitions (bc2-rust-data <map>/destruction/explosive-props.json)",
	"audio:gadgetmodelrust": "Rust-port placed gadget models pack (bc2-rust-data common/gadgets/gadgets.bin, gadget-models.json, textures/); not in the player export",
}

func TestPlayerCoversPacks(t *testing.T) {
	named := map[string]bool{}
	for _, s := range playerSteps {
		for i, a := range s.args {
			if a == "--only" && i+1 < len(s.args) && (s.sub == "audio" || s.sub == "fpp") {
				for _, n := range strings.Split(s.args[i+1], ",") {
					named[s.sub+":"+n] = true
				}
			}
		}
	}
	check := func(key string) {
		if !named[key] && playerNotListed[key] == "" {
			t.Errorf("%s is registered but no player step runs it (add a row in player_steps.go, or a reason in playerNotListed)", key)
		}
	}
	for _, p := range audioPacks {
		check("audio:" + p.name)
	}
	for _, p := range fppParts {
		check("fpp:" + p.name)
	}
}

// Every planned peak names a step of the table (a misspelt id would silently fall back to the default), and a step planned above
// the default --memory would run alone.
func TestPlayerStepMB(t *testing.T) {
	have := map[string]int{}
	for _, s := range playerSteps {
		have[s.id] = s.mb
	}
	for id, mb := range playerStepMB {
		if got, ok := have[id]; !ok || got != mb {
			t.Errorf("playerStepMB %s: step %v, planned %d MB in the table", id, ok, got)
		}
		if mb <= playerDefaultMB || mb > 4096 {
			t.Errorf("playerStepMB %s: %d MB, want above %d and at most the default --memory", id, mb, playerDefaultMB)
		}
	}
}

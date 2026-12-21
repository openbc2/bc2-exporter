package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bc2export/internal/stepcode"
)

// The generated fingerprint table must match the code: a stale one would let a player keep data of old code.
func TestStepCodeCurrent(t *testing.T) {
	want, err := stepcode.Generate(".")
	if err != nil {
		t.Fatal(err)
	}
	have, err := os.ReadFile(stepcode.GenFile)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(bytes.ReplaceAll(have, []byte("\r\n"), []byte("\n")), want) {
		t.Fatalf("%s is stale: run `go generate` in go/cmd/bc2export (or `go run ./cmd/stepcode` in go/)", stepcode.GenFile)
	}
}

// Every step of the table has a code fingerprint (its subcommand, and its audio packs, are units of the table).
func TestStepCodeEveryStep(t *testing.T) {
	for _, s := range playerSteps {
		if _, err := stepCode(s); err != nil {
			t.Error(err)
		}
	}
	a, _ := stepCode(playerStep{id: "a", sub: "audio", args: []string{"--only", "fx"}})
	b, _ := stepCode(playerStep{id: "b", sub: "audio", args: []string{"--only", "muzzle-fx"}})
	if a == "" || a == b {
		t.Fatalf("audio packs share a fingerprint: %q %q", a, b)
	}
}

// a small table: fe (scratch, export tree) <- world <- pack; snd needs nothing; all read the game
func testSteps() []playerStep {
	return []playerStep{
		{id: "fe", sub: "all", args: []string{"--out", "{out}/fe/arica"}, game: true},
		{id: "world", sub: "world", args: []string{"--out", "{out}"}, needs: []string{"fe"}, game: true},
		{id: "pack", sub: "collpack", args: []string{"--out", "{out}"}, needs: []string{"world"}},
		{id: "snd", sub: "audio", args: []string{"--only", "fx"}, game: true},
	}
}

func testArgv(sel []playerStep) [][]string {
	return playerArgv(sel, "/o", "/o/rust", "/game", "", "")
}

func testPlan(t *testing.T, sel []playerStep, want, stamps []*stepStamp, mod func(*planInput)) []string {
	t.Helper()
	in := planInput{want: want, stamps: stamps, forced: make([]bool, len(sel)), damaged: make([]string, len(sel)), restore: make([]string, len(sel))}
	if mod != nil {
		mod(&in)
	}
	act, _ := playerPlan(sel, in)
	var out []string
	for i, a := range act {
		switch a {
		case planRun:
			out = append(out, sel[i].id)
		case planRestore:
			out = append(out, sel[i].id+"(restore)")
		}
	}
	return out
}

func mustKeys(t *testing.T, sel []playerStep, in stepInputs, disk map[string]*stepStamp) []*stepStamp {
	t.Helper()
	k, err := playerKeys(sel, testArgv(sel), in, disk)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestPlayerPlan(t *testing.T) {
	sel := testSteps()
	in := stepInputs{game: "g1"}
	done := mustKeys(t, sel, in, nil) // the stamps of a finished run
	check := func(name string, got []string, want ...string) {
		t.Helper()
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: runs %q, want %q", name, got, want)
		}
	}

	// stamps match: nothing runs
	check("up to date", testPlan(t, sel, done, done, nil))
	// no stamps: everything runs
	check("first run", testPlan(t, sel, done, make([]*stepStamp, 4), nil), "fe", "world", "pack", "snd")
	// --force
	check("force", testPlan(t, sel, done, done, func(p *planInput) { p.forced = []bool{true, true, true, true} }), "fe", "world", "pack", "snd")

	// a changed input (the game folder): the steps that read the game, and the steps that need them
	g2 := mustKeys(t, sel, stepInputs{game: "g2"}, nil)
	check("game changed", testPlan(t, sel, g2, done, nil), "fe", "world", "pack", "snd")

	// a changed need: world's command line changes, so world and pack (its key holds world's) run, fe and snd do not
	sel2 := testSteps()
	sel2[1].args = []string{"--out", "{out}", "--extra"}
	w2 := mustKeys(t, sel2, in, nil)
	if w2[2].Key == done[2].Key {
		t.Fatal("pack's key does not hold world's")
	}
	check("need changed", testPlan(t, sel2, w2, done, nil), "world", "pack")

	// an interrupted run: pack has no stamp; only pack runs
	cut := append([]*stepStamp{}, done...)
	cut[2] = nil
	check("interrupted", testPlan(t, sel, done, cut, nil), "pack")

	// the export tree was trimmed: fe stays up to date until a step that reads it runs, then it is restored without
	// making its other readers run
	trimmed := append([]*stepStamp{}, done...)
	fe := *done[0]
	fe.Trimmed = true
	trimmed[0] = &fe
	check("trimmed, nothing to do", testPlan(t, sel, done, trimmed, nil))
	check("trimmed, world changed", testPlan(t, sel2, w2, trimmed, nil), "fe(restore)", "world", "pack")
	check("trimmed, --keep-export", testPlan(t, sel, done, trimmed, func(p *planInput) { p.restoreAll = true }), "fe(restore)")
	// files of the export tree gone: restore only
	check("tree files gone", testPlan(t, sel, done, done, func(p *planInput) { p.restore[0] = "restored: file gone" }), "fe(restore)")
	// a file of world gone: world and pack run
	check("world damaged", testPlan(t, sel, done, done, func(p *planInput) { p.damaged[1] = "file gone" }), "world", "pack")
}

func TestPlayerKeysMissingNeed(t *testing.T) {
	sel := testSteps()[1:2] // world alone (--only world): its need fe counts with fe's stamp on disk
	a := mustKeys(t, sel, stepInputs{game: "g"}, nil)
	b := mustKeys(t, sel, stepInputs{game: "g"}, map[string]*stepStamp{"fe": {ID: "fe", Key: "k"}})
	if a[0].Needs["fe"] != "missing" || b[0].Needs["fe"] != "k" || a[0].Key == b[0].Key {
		t.Fatalf("needs %v / %v", a[0].Needs, b[0].Needs)
	}
}

func TestPlayerCheckOutputs(t *testing.T) {
	roots := newPlayerRoots(filepath.FromSlash("/o"), filepath.FromSlash("/o/rust"))
	if roots.b != "" || roots.work != "A:rust/_work/" {
		t.Fatalf("roots %+v", roots)
	}
	stamps := map[string]*stepStamp{
		"world": {ID: "world", Start: 100e9, End: 110e9},
		"snd":   {ID: "snd", Start: 200e9, End: 210e9},
	}
	scratch := map[string]bool{"fe": true}
	prev := map[string]fileRec{
		"A:arica/world/a.json":   {Size: 1, Mtime: 105e9, Owners: []string{"world"}},
		"A:arica/world/b.json":   {Size: 1, Mtime: 105e9, Owners: []string{"world"}},
		"A:common/fx/x.json":     {Size: 1, Mtime: 205e9, Owners: []string{"snd"}},
		"A:fe/arica/dbx/l.json":  {Size: 1, Mtime: 5e9, Owners: []string{"fe", "snd"}},
		"A:rust/_work/dump.txt":  {Size: 1, Mtime: 5e9, Owners: []string{"shader"}},
		"A:common/fx/other.json": {Size: 1, Mtime: 205e9, Owners: []string{"snd"}},
	}
	cur := map[string]fileRec{
		"A:arica/world/a.json":   {Size: 1, Mtime: 105e9},
		"A:arica/world/b.json":   {Size: 2, Mtime: 107e9}, // rewritten inside world's window: world's own
		"A:common/fx/x.json":     {Size: 1, Mtime: 300e9}, // changed by something outside any window
		"A:common/fx/other.json": {Size: 1, Mtime: 205e9},
	}
	damaged, restore := checkOutputs(prev, cur, stamps, nil, scratch, roots)
	if len(damaged) != 1 || !strings.Contains(damaged["snd"], "common/fx/x.json") {
		t.Errorf("damaged %v", damaged)
	}
	if len(restore) != 1 || restore["fe"] == "" {
		t.Errorf("restore %v", restore)
	}
	// the same after snd ran again in this run: its files are its own business
	damaged, _ = checkOutputs(prev, cur, stamps, map[string]bool{"snd": true}, scratch, roots)
	if len(damaged) != 0 {
		t.Errorf("damaged after snd ran: %v", damaged)
	}
	// owners of new files come from the run windows; unchanged files keep theirs
	got := attribute(prev, map[string]fileRec{"A:new.bin": {Size: 3, Mtime: 201e9}, "A:arica/world/a.json": {Size: 1, Mtime: 105e9}}, stamps)
	if strings.Join(got["A:new.bin"].Owners, ",") != "snd" || strings.Join(got["A:arica/world/a.json"].Owners, ",") != "world" {
		t.Errorf("attribute %v", got)
	}
}

// A stamp written and read back; a stamp file that does not parse is no stamp.
func TestPlayerStampFiles(t *testing.T) {
	out := t.TempDir()
	st := &stepStamp{ID: "world", Key: "k1", Start: 1, End: 2, Trimmed: true}
	if err := writeJSONAtomic(stampPath(out, "world"), st); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stampPath(out, "broken"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := loadStamps(out)
	if len(m) != 1 || m["world"].Key != "k1" || !m["world"].Trimmed {
		t.Fatalf("stamps %v", m)
	}
}

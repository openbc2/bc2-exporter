package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindBotBake(t *testing.T) {
	f := filepath.Join(t.TempDir(), botBakeName())
	if err := os.WriteFile(f, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := findBotBake(f)
	if err != nil || got != f {
		t.Fatalf("explicit: %q %v", got, err)
	}
	if _, err := findBotBake(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Error("a missing --bot-bake file was accepted")
	}
}

func TestFindBotBakeSearchOrder(t *testing.T) {
	root := t.TempDir()
	exporter := filepath.Join(root, "exporter")
	exe := filepath.Join(exporter, "bc2export")
	binOnPath := filepath.Join(root, "on-path")
	t.Setenv("PATH", binOnPath)
	name := botBakeName()
	paths := []string{
		filepath.Join(root, "explicit", name),
		filepath.Join(exporter, name),
		filepath.Join(exporter, "bin", name),
		filepath.Join(root, "bin", name),
		filepath.Join(binOnPath, name),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	explicit := paths[0]
	for _, want := range paths {
		got, err := findBotBakeFrom(explicit, exe)
		if err != nil || got != want {
			t.Fatalf("got %q (%v), want %q", got, err, want)
		}
		explicit = ""
		if err := os.Remove(want); err != nil {
			t.Fatal(err)
		}
	}
	_, err := findBotBakeFrom("", exe)
	if err == nil {
		t.Fatal("found a bot-bake after removing all candidates")
	}
	tried := append(paths[1:4:4], name+" on PATH", "--no-bot-bake")
	for _, want := range tried {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q: %v", want, err)
		}
	}
}

// bot-bake is the last row and reads what the rows before it write.
func TestBotBakeIsLast(t *testing.T) {
	rs := rustRows()
	if last := rs[len(rs)-1]; last.sub != "bot-bake" || last.game {
		t.Errorf("last set B row is %s (game flag %v)", last.id, last.game)
	}
}

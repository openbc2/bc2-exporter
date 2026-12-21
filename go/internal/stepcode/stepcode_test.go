package stepcode

import (
	"os"
	"path/filepath"
	"testing"
)

// a tiny main package: two ports sharing a helper, an audio pack, a main switch case, and a method reached through fmt
const testMain = `package main

import (
	"fmt"
	"os"
)

var ports = map[string]func([]string) error{}

func registerPort(name string, run func([]string) error) { ports[name] = run }

type audioPack struct {
	name  string
	build func() string
}

func registerAudioPack(p audioPack) {}

func init() { registerPort("one", runOne) }
func init() { registerPort("two", runTwo) }
func init() { registerAudioPack(audioPack{name: "pack", build: buildPack}) }

type label struct{ s string }

func (l label) String() string { return "LABEL" }

func shared() string { return "shared" }

func runOne(args []string) error { fmt.Println(shared(), label{}); return nil }
func runTwo(args []string) error { fmt.Println("two"); return nil }
func buildPack() string          { return "pack" }

func main() {
	switch os.Args[1] {
	case "cmd":
		fmt.Println("cmd")
	default:
		ports[os.Args[1]](nil)
	}
}
`

func hashesOf(t *testing.T, src string) (string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module bc2export\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.sum"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	core, units, err := Hashes(dir)
	if err != nil {
		t.Fatal(err)
	}
	return core, units
}

func TestHashes(t *testing.T) {
	core, base := hashesOf(t, testMain)
	for _, u := range []string{"port:one", "port:two", "audio:pack", "cmd:cmd"} {
		if base[u] == "" {
			t.Fatalf("unit %s missing: %v", u, base)
		}
	}
	changed := func(name, from, to string, want ...string) {
		t.Helper()
		src := replaceOnce(t, testMain, from, to)
		c2, u2 := hashesOf(t, src)
		var got []string
		if c2 != core {
			got = append(got, "core")
		}
		for u, h := range base {
			if u2[u] != h {
				got = append(got, u)
			}
		}
		if len(got) != len(want) {
			t.Errorf("%s: changed %v, want %v", name, got, want)
			return
		}
		for _, w := range want {
			found := false
			for _, g := range got {
				found = found || g == w
			}
			if !found {
				t.Errorf("%s: changed %v, want %v", name, got, want)
			}
		}
	}
	changed("comment", "func shared()", "// a comment\nfunc shared()")
	changed("helper", `return "shared"`, `return "shared!"`, "port:one")
	changed("method via fmt", `return "LABEL"`, `return "label"`, "port:one")
	changed("pack", `return "pack"`, `return "pack!"`, "audio:pack")
	changed("case", `fmt.Println("cmd")`, `fmt.Println("cmd!")`, "cmd:cmd")
	changed("main outside the cases", "default:\n\t\tports", "default:\n\t\t_ = 1\n\t\tports", "core")
}

func replaceOnce(t *testing.T, s, from, to string) string {
	t.Helper()
	for i := 0; i+len(from) <= len(s); i++ {
		if s[i:i+len(from)] == from {
			return s[:i] + to + s[i+len(from):]
		}
	}
	t.Fatalf("%q not in the test source", from)
	return ""
}

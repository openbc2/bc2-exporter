package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFoldTreeResolve(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"dbx/levels/MP_006CQ.dbx.json", "dbx/objects/Crate.dbx.json", "dbx/objects/crate.DBX.json", "dbx/other/A.txt"} {
		p := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	twins := true // a case-insensitive disk (Windows, macOS) keeps one of the two files that differ in case only
	if ents, err := os.ReadDir(filepath.Join(root, "dbx", "objects")); err != nil || len(ents) != 2 {
		twins = false
	}
	tr := foldTreeOf(root)
	t.Run("exact hit", func(t *testing.T) {
		b, err := tr.readFile("dbx/levels/MP_006CQ.dbx.json")
		if err != nil || string(b) != "dbx/levels/MP_006CQ.dbx.json" {
			t.Fatalf("%q %v", b, err)
		}
	})
	t.Run("case-only hit", func(t *testing.T) {
		b, err := tr.readFile("Dbx/Levels/mp_006cq.DBX.JSON")
		if err != nil || string(b) != "dbx/levels/MP_006CQ.dbx.json" {
			t.Fatalf("%q %v", b, err)
		}
	})
	t.Run("exact name wins over a case-only twin", func(t *testing.T) {
		if !twins {
			t.Skip("case-insensitive disk")
		}
		b, err := tr.readFile("dbx/objects/Crate.dbx.json")
		if err != nil || string(b) != "dbx/objects/Crate.dbx.json" {
			t.Fatalf("%q %v", b, err)
		}
	})
	t.Run("ambiguous", func(t *testing.T) {
		if !twins {
			t.Skip("case-insensitive disk")
		}
		_, err := tr.readFile("dbx/objects/CRATE.dbx.json")
		// the two names differ in the extension too, so this one is a single case-only hit of Crate.dbx.json
		if err != nil {
			t.Fatalf("%v", err)
		}
		_, err = tr.readFile("dbx/objects/CRATE.DBX.JSON")
		if err == nil || !strings.Contains(err.Error(), "Crate.dbx.json") || !strings.Contains(err.Error(), "crate.DBX.json") {
			t.Fatalf("want an error naming both names, got %v", err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		_, err := tr.readFile("dbx/levels/nothing.json")
		if !foldMissing(err) {
			t.Fatalf("want not-exist, got %v", err)
		}
	})
	t.Run("written after the first listing", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(root, "dbx", "levels", "Late.json"), []byte("late"), 0o644); err != nil {
			t.Fatal(err)
		}
		b, err := tr.readFile("dbx/levels/late.json")
		if err != nil || string(b) != "late" {
			t.Fatalf("%q %v", b, err)
		}
	})
}

func TestTreeRel(t *testing.T) {
	cases := map[string]string{
		"Levels/Foo.dbx":       "levels/Foo.dbx", // directories in lower case, the file name keeps its case
		"levels/foo.dbx":       "levels/foo.dbx",
		"Objects/A/B\\C?D.dbx": "objects/a/b/C_D.dbx",
		"x/Con.txt/y":          "x/con.txt_/y",
		"File.dbx":             "File.dbx",
	}
	for in, want := range cases {
		if got := treeRel(in); got != want {
			t.Errorf("treeRel(%q) = %q, want %q", in, got, want)
		}
	}
	if got := safeRel("Sound/wav/Sound/X.wav"); got != "Sound/wav/Sound/X.wav" {
		t.Errorf("safeRel keeps the case: %q", got)
	}
}

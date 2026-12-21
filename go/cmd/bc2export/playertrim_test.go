package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPlayerTrimAllPreservesRustOut(t *testing.T) {
	for _, tt := range []struct {
		name, rust string
	}{
		{"default", "out/rust"},
		{"outside", "elsewhere"},
		{"inside map", "out/fe/arica/rust"},
		{"map root", "out/fe/arica"},
		{"map ancestor", "out/fe"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			out := filepath.Join(root, "out")
			export := filepath.Join(out, "fe", "arica")
			rust := filepath.Join(root, filepath.FromSlash(tt.rust))
			nav := filepath.Join(rust, "arica", "nav-grid.bin")
			empty := filepath.Join(rust, "empty")
			work := filepath.Join(export, "rust-extra", "working.bin")
			kept := filepath.Join(export, "textures", "textures", "_ATLAS", "normal.bin")
			for _, file := range []string{nav, work, kept} {
				writeTrimFixture(t, file)
			}
			if err := os.Mkdir(empty, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := playerTrimAll(out, rust, []playerStep{{mapID: "arica"}}); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{nav, empty, kept} {
				if _, err := os.Stat(file); err != nil {
					t.Error(err)
				}
			}
			_, err := os.Stat(work)
			if tt.name == "map root" || tt.name == "map ancestor" {
				if err != nil {
					t.Error(err)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("working file should have been removed: %v", err)
			}
		})
	}
}

func TestPlayerTrimAllPreservesRustOutThroughSymlink(t *testing.T) {
	out := t.TempDir()
	export := filepath.Join(out, "fe", "arica")
	nav := filepath.Join(export, "rust", "arica", "nav-grid.bin")
	writeTrimFixture(t, nav)
	work := filepath.Join(export, "working.bin")
	writeTrimFixture(t, work)
	link := filepath.Join(out, "rust-link")
	if err := os.Symlink(filepath.Join(export, "rust"), link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("cannot create directory symlink: %v", err)
		}
		t.Fatal(err)
	}
	if err := playerTrimAll(out, link, []playerStep{{mapID: "arica"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(nav); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("working file should have been removed: %v", err)
	}
}

func TestPlayerTrimHelpersPreservesRustOut(t *testing.T) {
	out := t.TempDir()
	helper := filepath.Join(out, "fe", "mp_006")
	rust := filepath.Join(helper, "rust")
	nav := filepath.Join(rust, "arica", "nav-grid.bin")
	level := filepath.Join(helper, "dbx", "levels", "MP_006.dbx.json")
	blueprint := filepath.Join(helper, "dbx", "objects", "objects", "mpobjective", "mpobjective.dbx.json")
	materials := filepath.Join(helper, "materials.json")
	for _, file := range []string{nav, level, blueprint, materials} {
		writeTrimFixture(t, file)
	}
	if err := playerTrimHelpers(out, rust); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{nav, level, blueprint} {
		if _, err := os.Stat(file); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(materials); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("helper materials should have been removed: %v", err)
	}
}

func writeTrimFixture(t *testing.T, file string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

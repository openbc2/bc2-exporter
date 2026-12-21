package main

import (
	"os"
	"testing"
)

func TestSafeRel(t *testing.T) {
	cases := map[string]string{
		"Levels/Foo.dbx": "Levels/Foo.dbx",
		"a\\b/c?d.dbx":   "a/b/c_d.dbx",
		"x/Con.txt/y":    "x/Con.txt_/y",
		"dir /file. ":    "dir/file",
		"a//b":           "a/b",
	}
	for in, want := range cases {
		if got := safeRel(in); got != want {
			t.Errorf("safeRel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLoadMap(t *testing.T) {
	if _, err := os.Stat(defaultGame); err != nil {
		t.Skip("no game folder")
	}
	m, err := loadMap(defaultGame, "arica")
	if err != nil || len(m.Order) != 19 || len(m.SoundExtra) != 4 || m.Level != "MP_006CQ" || m.Terrain != "MP_006" || m.Name != "mp_006cq" {
		t.Fatalf("%+v %v", m, err)
	}
}

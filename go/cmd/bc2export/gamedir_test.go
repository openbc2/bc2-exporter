package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The case tests look at the path returned, not at whether it opens: Windows and macOS open either spelling.
func TestGamePathTakesTheCaseOfTheDisk(t *testing.T) {
	for _, tt := range []struct{ name, onDisk, asked string }{
		{"lower-case install", "dist/win32/package.mft", "Dist/win32/package.mft"},
		{"mixed case", "DIST/Win32/Package.mft", "Dist/win32/package.mft"},
		{"as the game spells it", "Dist/win32/package.mft", "Dist/win32/package.mft"},
		{"archive below the folder", "dist/win32/levels/mp_006cq/level-00.fbrb", "Dist/win32/levels/MP_006CQ/level-00.fbrb"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			game := t.TempDir()
			file := filepath.Join(game, filepath.FromSlash(tt.onDisk))
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if got := filepath.ToSlash(gamePath(game, tt.asked)); got != filepath.ToSlash(game)+"/"+tt.onDisk {
				t.Errorf("gamePath = %q, want the disk's %q", got, tt.onDisk)
			}
			if tt.asked == "Dist/win32/package.mft" && !gameValid(game) {
				t.Error("gameValid refused the folder")
			}
		})
	}
}

func TestVdfLibraryPaths(t *testing.T) {
	for _, tt := range []struct {
		name, text string
		want       []string
	}{
		{"old flat format", `"LibraryFolders"
{
	"TimeNextStatsReport"		"1600000000"
	"ContentStatsID"		"-1234567890"
	"1"		"D:\\SteamLibrary"
	"2"		"E:\\Games\\Steam"
}
`, []string{`D:\SteamLibrary`, `E:\Games\Steam`}},
		{"nested format with apps", `"libraryfolders"
{
	"contentstatsid"		"42"
	"0"
	{
		"path"		"C:\\Program Files (x86)\\Steam"
		"label"		""
		"totalsize"		"0"
		"apps"
		{
			"228980"		"455561157"
			"24960"		"7996461123"
		}
	}
	"1"
	{
		"path"		"/mnt/games/SteamLibrary"
		"apps"
		{
		}
	}
}
`, []string{`C:\Program Files (x86)\Steam`, "/mnt/games/SteamLibrary"}},
		{"CRLF, comment, empty path", "\"libraryfolders\"\r\n{\r\n // \"9\" \"no\"\r\n \"0\"\r\n {\r\n  \"path\" \"\"\r\n }\r\n}\r\n", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := vdfLibraryPaths(tt.text); !slices.Equal(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

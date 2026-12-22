package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCrossOverBottleDirPreferences(t *testing.T) {
	t.Setenv("WINEPREFIX", "")
	home := t.TempDir()
	custom := filepath.Join(home, "Games [external]", "Bottles")
	install := filepath.FromSlash("drive_c/Program Files/EA Games/Battlefield Bad Company 2")
	want := filepath.Join(custom, "BC2", install)
	fakeGame(t, want)
	for _, value := range []string{"  " + custom + "\r\n", "~/Games [external]/Bottles\n"} {
		dir := crossOverBottleDir(home, func() ([]byte, error) { return []byte(value), nil })
		got, ok := firstValid(wineCandidatesWithBottleDir(home, dir))
		if dir != custom || !ok || got.dir != want || !strings.HasPrefix(got.from, "CrossOver bottle (preferences)") {
			t.Errorf("BottleDir %q resolved to %q and found %+v, want %q", value, dir, got, want)
		}
	}

	fallback := filepath.Join(home, "Library", "Application Support", "CrossOver", "Bottles", "Default", install)
	fakeGame(t, fallback)
	dir := crossOverBottleDir(home, func() ([]byte, error) {
		return []byte(custom), errors.New("defaults read failed")
	})
	got, ok := firstValid(wineCandidatesWithBottleDir(home, dir))
	if dir != "" || !ok || got.dir != fallback {
		t.Errorf("after defaults failed, got dir %q and candidate %+v, want %q", dir, got, fallback)
	}
}

func TestWineCandidatesSteamLibraries(t *testing.T) {
	t.Setenv("WINEPREFIX", "")
	for _, tt := range []struct {
		name, programFiles, library, vdfPath string
	}{
		{"drive C", "Program Files", "Games/Steam Library", `C:\\Games\\Steam Library`},
		{"mapped drive", "Program Files (x86)", "Games/Steam Library", `S:\\Games\\Steam Library`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			bottle := filepath.Join(home, "Library", "Application Support", "CrossOver", "Bottles", "Steam")
			driveC := filepath.Join(bottle, "drive_c")
			drive := driveC
			if tt.name == "mapped drive" {
				if runtime.GOOS == "windows" {
					t.Skip("Wine's s: symlink requires a Unix filename")
				}
				mappings := filepath.Join(bottle, "dosdevices")
				if err := os.MkdirAll(mappings, 0o755); err != nil {
					t.Fatal(err)
				}
				drive = filepath.Join(mappings, "s:")
				if err := os.Symlink(t.TempDir(), drive); err != nil {
					t.Fatal(err)
				}
			}
			steamapps := filepath.Join(driveC, tt.programFiles, "Steam", "steamapps")
			if err := os.MkdirAll(steamapps, 0o755); err != nil {
				t.Fatal(err)
			}
			vdf := "\"libraryfolders\"\n{\n\t\"0\"\n\t{\n\t\t\"path\"\t\"" + tt.vdfPath + "\"\n\t}\n}\n"
			if err := os.WriteFile(filepath.Join(steamapps, "libraryfolders.vdf"), []byte(vdf), 0o644); err != nil {
				t.Fatal(err)
			}
			want := steamGameDir(filepath.Join(drive, filepath.FromSlash(tt.library)))
			fakeGame(t, want)
			got, ok := firstValid(wineCandidates(home))
			if !ok || got.dir != want || !strings.Contains(got.from, "Steam library") {
				t.Errorf("got %+v ok=%v, want %q", got, ok, want)
			}
		})
	}
}

// fakeGame makes the files gameValid looks for (no game data: one empty file).
func fakeGame(t *testing.T, dir string) {
	t.Helper()
	p := filepath.Join(dir, "Dist", "win32", "package.mft")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// firstValid is what findGame does with a candidate list: the first folder gameValid accepts.
func firstValid(c []gameCand) (gameCand, bool) {
	for _, x := range c {
		if gameValid(x.dir) {
			return x, true
		}
	}
	return gameCand{}, false
}

func TestWineCandidatesFinds(t *testing.T) {
	t.Setenv("WINEPREFIX", "")
	for _, tc := range []struct{ name, prefix, install, label string }{
		{"wine", ".wine", "Program Files (x86)/EA Games/Battlefield Bad Company 2", "Wine prefix"},
		{"crossover", "Library/Application Support/CrossOver/Bottles/Origin/", "Program Files (x86)/Origin Games/Battlefield Bad Company 2", "CrossOver bottle"},
		{"whisky", "Library/Containers/com.isaacmarovitz.Whisky/Bottles/8C1F-77/", "Program Files/EA Games/Battlefield Bad Company 2", "Whisky bottle"},
		{"steam in wine", ".local/share/wineprefixes/bc2", "Program Files (x86)/Steam/steamapps/common/Battlefield Bad Company 2", "Wine prefix"},
	} {
		home := t.TempDir()
		want := filepath.Join(home, filepath.FromSlash(tc.prefix), "drive_c", filepath.FromSlash(tc.install))
		fakeGame(t, want)
		got, ok := firstValid(wineCandidates(home))
		if !ok || got.dir != want || !strings.HasPrefix(got.from, tc.label) {
			t.Errorf("%s: got %+v ok=%v, want %s (%s)", tc.name, got, ok, want, tc.label)
		}
	}
}

func TestWineCandidatesNothingListsPlaces(t *testing.T) {
	t.Setenv("WINEPREFIX", "")
	home := t.TempDir()
	// a prefix without the game, and a bottle without drive_c
	if err := os.MkdirAll(filepath.Join(home, ".wine", "drive_c", "Program Files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "Library", "Application Support", "CrossOver", "Bottles", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := wineCandidates(home)
	if _, ok := firstValid(c); ok {
		t.Fatal("found a game in an empty home")
	}
	var text []string
	for _, x := range c {
		text = append(text, x.from+" "+x.dir)
	}
	all := strings.Join(text, "\n")
	for _, want := range []string{".wine", "CrossOver", "Whisky", "Origin Games", "Steam"} {
		if !strings.Contains(all, want) {
			t.Errorf("the places tried never name %q:\n%s", want, all)
		}
	}
}

func TestFindGameExplicitWinsAndMessage(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "My BC2")
	fakeGame(t, dir)
	got, from, err := findGame(dir)
	if err != nil || got != dir || from != "--game" {
		t.Fatalf("--game: %q %q %v", got, from, err)
	}
	_, _, err = findGame(filepath.Join(t.TempDir(), "nope"))
	if err == nil || !strings.Contains(err.Error(), "not a Battlefield") {
		t.Errorf("bad --game: %v", err)
	}
}

func TestFindGameInsideTheNamedFolder(t *testing.T) {
	top := filepath.Join(t.TempDir(), "Games", "Battlefield Bad Company 2")
	nested := filepath.Join(top, "Battlefield Bad Company 2")
	fakeGame(t, nested)
	got, from, err := findGame(top)
	if err != nil || got != nested || from != "found inside --game" {
		t.Fatalf("one level down: %q %q %v", got, from, err)
	}
	got, _, err = findGame(filepath.Dir(top))
	if err != nil || got != nested {
		t.Fatalf("two levels down: %q %v", got, err)
	}
}

func TestBadGameFolderSaysWhatItHolds(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "Instance-bc2"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, _, err := findGame(dir)
	if err == nil || !strings.Contains(err.Error(), "BFBC2Game.exe no") || !strings.Contains(err.Error(), "Instance-bc2") {
		t.Errorf("server-only folder: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "BFBC2Game.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = findGame(dir)
	if err == nil || !strings.Contains(err.Error(), "not complete") {
		t.Errorf("game without Dist: %v", err)
	}
}

func TestDefaultOutInAPackage(t *testing.T) {
	pkg := t.TempDir()
	tools := filepath.Join(pkg, "tools")
	if err := os.MkdirAll(tools, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := defaultOut(tools); got != filepath.Join(tools, "LastSquadData") {
		t.Errorf("tools folder without the game: %q", got)
	}
	if err := os.WriteFile(filepath.Join(pkg, "probe.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := defaultOut(tools); got != filepath.Join(pkg, "data") {
		t.Errorf("package: %q", got)
	}
}

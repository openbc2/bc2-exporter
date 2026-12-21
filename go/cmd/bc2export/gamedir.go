package main

// Game folder detection for the player export: --game, then the places a Windows install of Battlefield: Bad Company 2 usually is.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// gameCand is one place to look: where it came from (for the messages) and the folder.
type gameCand struct{ from, dir string }

// gameValid: the folder holds what every step reads first (loadMap reads Dist/win32/package.mft, the archives are listed in it).
func gameValid(dir string) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(dir, "Dist", "win32", "package.mft"))
	return err == nil && !st.IsDir()
}

// findGame returns the game folder to use and how it was found. explicit: the --game value ("" = detect).
// On failure the error lists every place tried.
func findGame(explicit string) (dir, from string, err error) {
	if explicit != "" {
		if gameValid(explicit) {
			return explicit, "--game", nil
		}
		return "", "", fmt.Errorf("--game \"%s\" is not a Battlefield: Bad Company 2 folder (Dist\\win32\\package.mft not found in it)", explicit)
	}
	cands := gameCandidates()
	seen := map[string]bool{}
	var tried []string
	for _, c := range cands {
		key := strings.ToLower(filepath.Clean(c.dir))
		if seen[key] {
			continue
		}
		seen[key] = true
		if gameValid(c.dir) {
			return c.dir, c.from, nil
		}
		tried = append(tried, fmt.Sprintf("  %s: %s", c.from, c.dir))
	}
	msg := "Battlefield: Bad Company 2 was not found. Places tried:\n"
	if len(tried) == 0 {
		msg += "  (none on this system)\n"
	} else {
		msg += strings.Join(tried, "\n") + "\n"
	}
	msg += gameHint()
	return "", "", fmt.Errorf("%s", msg)
}

var vdfPathRe = regexp.MustCompile(`^\s*"(path|\d+)"\s+"((?:[^"\\]|\\.)*)"`)

// steamLibraries reads the library folders of a Steam install (steamapps/libraryfolders.vdf, old and new format).
func steamLibraries(steamPath string) []string {
	libs := []string{steamPath}
	b, err := os.ReadFile(filepath.Join(steamPath, "steamapps", "libraryfolders.vdf"))
	if err != nil {
		return libs
	}
	for _, line := range strings.Split(string(b), "\n") {
		if m := vdfPathRe.FindStringSubmatch(line); m != nil {
			p := strings.ReplaceAll(m[2], `\\`, `\`)
			if p != "" {
				libs = append(libs, filepath.FromSlash(p))
			}
		}
	}
	return libs
}

// steamCandidates: the BC2 folder inside every Steam library.
func steamCandidates(steamPath string) []gameCand {
	var out []gameCand
	for _, l := range steamLibraries(filepath.FromSlash(steamPath)) {
		out = append(out, gameCand{"Steam library", steamGameDir(l)})
	}
	return out
}

func steamGameDir(library string) string {
	return filepath.Join(library, "steamapps", "common", "Battlefield Bad Company 2")
}

// gameHint is the last line of the "not found" message: how to name the folder.
func gameHint() string {
	if runtime.GOOS == "windows" {
		return `If it is installed somewhere else, run: bc2export.exe player --game "D:\Games\Battlefield Bad Company 2"`
	}
	return `If it is installed somewhere else (the folder that holds Dist/win32/package.mft; in a Wine / CrossOver / Whisky bottle it is below the bottle's drive_c), run: ./bc2export player --game "/path/to/Battlefield Bad Company 2"`
}

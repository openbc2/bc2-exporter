package main

// Game folder detection for the player export: --game, then the places a Windows install of Battlefield: Bad Company 2 usually is.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// gameCand is one place to look: where it came from (for the messages) and the folder.
type gameCand struct{ from, dir string }

// gameValid: the folder holds what every step reads first (loadMap reads Dist/win32/package.mft, the archives are listed in it).
func gameValid(dir string) bool {
	if dir == "" {
		return false
	}
	st, err := os.Stat(gamePath(dir, "Dist/win32/package.mft"))
	return err == nil && !st.IsDir()
}

// gamePath is the path of rel (slash separated) below the game folder as the disk spells it: an install may hold dist/win32 in lower
// case and Linux file systems are case-sensitive. Every file of the install is opened through it. Only the folders on the way are
// listed. What is not there comes back as the plain join, so the caller's open fails and says so.
func gamePath(game, rel string) string { return foldPath(game, rel) }

// findGame returns the game folder to use and how it was found. explicit: the --game value ("" = detect).
// On failure the error lists every place tried.
func findGame(explicit string) (dir, from string, err error) {
	if explicit != "" {
		if gameValid(explicit) {
			return explicit, "--game", nil
		}
		if inside := gameInside(explicit); inside != "" {
			return inside, "found inside --game", nil
		}
		return "", "", fmt.Errorf("--game \"%s\" is not a Battlefield: Bad Company 2 folder (Dist\\win32\\package.mft not found in it)\n%s", explicit, gameSeen(explicit))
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

// gameInside: the game folder one or two levels below dir ("" = none). A hand-made install often sits in a folder of the same name
// inside the one the player names. Folders are read in name order; the first hit wins.
func gameInside(dir string) string {
	for _, a := range subFolders(dir) {
		one := filepath.Join(dir, a)
		if gameValid(one) {
			return one
		}
		for _, b := range subFolders(one) {
			if two := filepath.Join(one, b); gameValid(two) {
				return two
			}
		}
	}
	return ""
}

// subFolders: the names of the folders in dir (none when dir cannot be read).
func subFolders(dir string) []string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// gameSeen says what a refused --game folder holds, so the player can tell which folder he named.
func gameSeen(dir string) string {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "That folder does not exist. Check the spelling and the quotes around the path."
	}
	exe := "no"
	if _, err := os.Stat(gamePath(dir, "BFBC2Game.exe")); err == nil {
		exe = "yes"
	}
	dist := "no"
	if st, err := os.Stat(gamePath(dir, "Dist")); err == nil && st.IsDir() {
		dist = "yes"
	}
	subs := subFolders(dir)
	const show = 12
	list := "(none)"
	if len(subs) > show {
		list = strings.Join(subs[:show], ", ") + fmt.Sprintf(", ... (%d more)", len(subs)-show)
	} else if len(subs) > 0 {
		list = strings.Join(subs, ", ")
	}
	msg := fmt.Sprintf("In that folder: BFBC2Game.exe %s, a Dist folder %s. Folders in it: %s\n", exe, dist, list)
	switch {
	case exe == "yes" && dist == "no":
		msg += "The game program is there but its data (the Dist folder) is not: the install is not complete."
	case exe == "no":
		msg += "Name the folder that holds BFBC2Game.exe and a Dist folder (a server-only folder does not work)."
	default:
		msg += "The Dist folder is there but Dist\\win32\\package.mft is not: the install is not complete."
	}
	return msg
}

// vdfTokenRe: one token of Steam's text format: a comment, a quoted string (with backslash escapes) or a brace.
var vdfTokenRe = regexp.MustCompile(`//[^\n]*|"(?:[^"\\]|\\.)*"|[{}]`)

// vdfLibraryPaths picks the library folders out of libraryfolders.vdf. Old format: "1" "D:\\SteamLibrary" directly in the root block.
// Current format: "path" in the numbered block of each library. The "apps" blocks hold "<appid>" "<bytes>" pairs, which are no paths.
func vdfLibraryPaths(text string) []string {
	var paths []string
	depth := 0
	key, haveKey := "", false
	for _, token := range vdfTokenRe.FindAllString(text, -1) {
		switch {
		case token == "{":
			depth++
			haveKey = false
		case token == "}":
			depth--
			haveKey = false
		case strings.HasPrefix(token, "//"):
		case !haveKey:
			key, haveKey = token[1:len(token)-1], true
		default:
			haveKey = false
			_, notNumber := strconv.Atoi(key)
			oldEntry := depth == 1 && notNumber == nil
			newEntry := depth == 2 && strings.EqualFold(key, "path")
			value := strings.ReplaceAll(token[1:len(token)-1], `\\`, `\`)
			if (oldEntry || newEntry) && value != "" {
				paths = append(paths, value)
			}
		}
	}
	return paths
}

// steamLibraries reads the library folders of a Steam install (steamapps/libraryfolders.vdf, old and new format).
func steamLibraries(steamPath string) []string {
	libs := []string{steamPath}
	b, err := os.ReadFile(filepath.Join(steamPath, "steamapps", "libraryfolders.vdf"))
	if err != nil {
		return libs
	}
	for _, p := range vdfLibraryPaths(string(b)) {
		libs = append(libs, filepath.FromSlash(p))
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
		return `If it is installed somewhere else, name the folder that holds BFBC2Game.exe: export-data.cmd --game "D:\Games\Battlefield Bad Company 2"  (or bc2export.exe player --game "...")`
	}
	return `If it is installed somewhere else (the folder that holds Dist/win32/package.mft; in a Wine / CrossOver / Whisky bottle it is below the bottle's drive_c), run: ./bc2export player --game "/path/to/Battlefield Bad Company 2"`
}

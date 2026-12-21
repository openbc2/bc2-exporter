//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

// steamHomes: where a Steam client keeps its files below the home folder (Linux: the two symlinked places and the Flatpak one; macOS).
// Steam libraries listed in libraryfolders.vdf (another disk, a Proton / Wine run of the Windows game) are followed by steamCandidates.
var steamHomes = []string{
	".steam/steam",
	".local/share/Steam",
	".var/app/com.valvesoftware.Steam/.local/share/Steam",
	"Library/Application Support/Steam",
}

// gameCandidates: no registry here; the Wine / CrossOver / Whisky prefixes below the home folder (gamedir_wine.go), the Steam libraries
// of this user, then the default folder. The player can always pass --game.
func gameCandidates() []gameCand {
	home, _ := os.UserHomeDir()
	c := wineCandidates(home)
	if home != "" {
		for _, s := range steamHomes {
			if st, err := os.Stat(filepath.Join(home, filepath.FromSlash(s))); err == nil && st.IsDir() {
				c = append(c, steamCandidates(filepath.Join(home, filepath.FromSlash(s)))...)
			}
		}
	}
	return append(c, gameCand{"default folder", defaultGame})
}

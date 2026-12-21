package main

// Game folder search inside Wine-style prefixes (macOS and Linux): a Windows install of Battlefield: Bad Company 2 lives below the
// prefix's drive_c. Used by gamedir_other.go (every system but Windows); the search itself takes the home folder as an argument so the
// test can build a fake home in a temp folder.

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// winePrefixPatterns: where Wine-style prefixes (the folders holding drive_c) are, relative to the home folder, with their label.
// A pattern with a * matches one folder per prefix (bottle).
var winePrefixPatterns = []gameCand{
	{"Wine prefix", ".wine"},
	{"Wine prefix", ".local/share/wineprefixes/*"},
	{"CrossOver bottle", "Library/Application Support/CrossOver/Bottles/*"},
	{"Whisky bottle", "Library/Containers/com.isaacmarovitz.Whisky/Bottles/*"},
	{"Whisky bottle (old place)", "Library/Application Support/com.isaacmarovitz.Whisky/Bottles/*"},
}

// wineInstallDirs: the folders of a BC2 install below drive_c (EA Desktop / EA app / Origin / retail disc installer, Steam).
var wineInstallDirs = []string{
	"Program Files/EA Games/Battlefield Bad Company 2",
	"Program Files (x86)/EA Games/Battlefield Bad Company 2",
	"Program Files/Origin Games/Battlefield Bad Company 2",
	"Program Files (x86)/Origin Games/Battlefield Bad Company 2",
	"Program Files/Steam/steamapps/common/Battlefield Bad Company 2",
	"Program Files (x86)/Steam/steamapps/common/Battlefield Bad Company 2",
	"Program Files/EA Games/Battlefield Bad Company 2 Digital",
	"Program Files (x86)/EA Games/Battlefield Bad Company 2 Digital",
}

func wineCandidates(home string) []gameCand {
	if home == "" {
		return nil
	}
	var bottleDir string
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("/usr/bin/defaults", "read", "com.codeweavers.CrossOver", "BottleDir")
		bottleDir = crossOverBottleDir(home, cmd.Output)
	}
	return wineCandidatesWithBottleDir(home, bottleDir)
}

func crossOverBottleDir(home string, readDefaults func() ([]byte, error)) string {
	output, err := readDefaults()
	if err != nil {
		return ""
	}
	dir := strings.TrimSpace(string(output))
	if dir == "~" {
		return home
	}
	if strings.HasPrefix(dir, "~/") {
		return filepath.Join(home, filepath.FromSlash(dir[2:]))
	}
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir)
	}
	return ""
}

// wineCandidatesWithBottleDir lists existing prefixes and records patterns with no matches for the diagnostic.
func wineCandidatesWithBottleDir(home, bottleDir string) []gameCand {
	var out []gameCand
	envPrefix := os.Getenv("WINEPREFIX")
	type prefix struct{ label, dir string }
	var prefixes []prefix
	if envPrefix != "" {
		prefixes = append(prefixes, prefix{"WINEPREFIX", envPrefix})
	}
	var patterns []gameCand
	for _, p := range winePrefixPatterns {
		patterns = append(patterns, gameCand{p.from, filepath.Join(home, filepath.FromSlash(p.dir))})
	}
	if bottleDir != "" {
		patterns = append(patterns, gameCand{"CrossOver bottle (preferences)", filepath.Join(bottleDir, "*")})
	}
	for _, p := range patterns {
		matches := []string{p.dir}
		if filepath.Base(p.dir) == "*" {
			parent := filepath.Dir(p.dir)
			entries, _ := os.ReadDir(parent)
			matches = nil
			for _, entry := range entries {
				matches = append(matches, filepath.Join(parent, entry.Name()))
			}
		}
		before := len(prefixes)
		for _, m := range matches {
			if st, err := os.Stat(filepath.Join(m, "drive_c")); err == nil && st.IsDir() {
				prefixes = append(prefixes, prefix{p.from, m})
			}
		}
		if len(prefixes) == before {
			out = append(out, gameCand{p.from + " (none found)", filepath.Join(p.dir, "drive_c")})
		}
	}
	for _, p := range prefixes {
		for _, d := range wineInstallDirs {
			out = append(out, gameCand{p.label + " " + p.dir, filepath.Join(p.dir, "drive_c", filepath.FromSlash(d))})
		}
		for _, programFiles := range []string{"Program Files (x86)", "Program Files"} {
			steam := filepath.Join(p.dir, "drive_c", programFiles, "Steam")
			libraries := steamLibraries(steam)
			for _, library := range libraries[1:] { // the default library is already in wineInstallDirs
				dir := wineDrivePath(p.dir, library)
				if dir != "" {
					out = append(out, gameCand{p.label + " Steam library", steamGameDir(dir)})
				}
			}
		}
	}
	return out
}

// wineDrivePath maps an absolute Windows path through the bottle's drive mappings.
func wineDrivePath(prefix, windowsPath string) string {
	windowsPath = strings.ReplaceAll(windowsPath, `\`, "/")
	if len(windowsPath) < 3 || windowsPath[1:3] != ":/" {
		return ""
	}
	letter := strings.ToLower(windowsPath[:1])
	if letter < "a" || letter > "z" {
		return ""
	}
	drive := filepath.Join(prefix, "dosdevices", letter+":")
	if letter == "c" {
		if _, err := os.Lstat(drive); os.IsNotExist(err) || runtime.GOOS == "windows" {
			drive = filepath.Join(prefix, "drive_c")
		}
	}
	// Clean against the drive root first so .. cannot escape the drive mapping.
	rel := strings.TrimPrefix(path.Clean(windowsPath[2:]), "/")
	return filepath.Join(drive, filepath.FromSlash(rel))
}

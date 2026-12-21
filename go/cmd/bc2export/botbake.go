package main

// bot-bake, the last step of `bc2export player`: the bot navigation files (nav-grid, nav-levels, exposure, perches, cover points) are
// baked by the Rust tool bot-bake (OpenBC2 crates/bc2-server/src/bin/bot-bake.rs, arica/botbake.rs:1-8), because they come from
// the Rust collision kernel: this program runs it. The step is `bc2export bot-bake --map arica --data <set A> --rust-data <set B>`; the
// program is found via --bot-bake <path> of `player`, beside bc2export, in its bin/ or ../bin/, then on PATH.
// bot-bake writes <set B>/<map>/{nav-grid(-open).bin,
// nav-levels(-open).bin, nav-door-cells.json, exposure(-open).bin, perches(-open).json, cover-points.bin}; it reads set A's world pack,
// conquest.json and ladders.json, and set B's collision pack, destruction pack, pane crosswalk.

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func init() { registerPort("bot-bake", runBotBake) }

// botBakeEnv carries the program path from `player` to its bot-bake step (a child process of the same exe).
const botBakeEnv = "BC2EXPORT_BOT_BAKE"

func botBakeName() string {
	if runtime.GOOS == "windows" {
		return "bot-bake.exe"
	}
	return "bot-bake"
}

func findBotBake(explicit string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return findBotBakeFrom(explicit, exe)
}

func findBotBakeFrom(explicit, exe string) (string, error) {
	if explicit != "" {
		if st, err := os.Stat(explicit); err != nil || st.IsDir() {
			return "", fmt.Errorf("--bot-bake %q is not a file", explicit)
		}
		return filepath.Abs(explicit)
	}
	name := botBakeName()
	var tried []string
	if exe != "" {
		dir := filepath.Dir(exe)
		tried = []string{
			filepath.Join(dir, name),
			filepath.Join(dir, "bin", name),
			filepath.Join(dir, "..", "bin", name),
		}
	}
	for _, p := range tried {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return filepath.Abs(p)
	}
	tried = append(tried, name+" on PATH")
	return "", fmt.Errorf("%s not found. Places tried:\n  %s\n"+
		"  To build it: cargo build --release -p bc2-server --bin bot-bake (repo openbc2), then pass --bot-bake <path>.\n"+
		"  Or add --no-bot-bake now and run later: %s --data <set A> --rust-data <set B> --map arica", name, strings.Join(tried, "\n  "), name)
}

func runBotBake(args []string) error {
	fs := flag.NewFlagSet("bot-bake", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id")
	data := fs.String("data", "", "set A (BC2_DATA)")
	rust := fs.String("rust-data", "", "set B (BC2_RUST_DATA); the bot files are written to <set B>/<map>/")
	bin := fs.String("bin", "", "the bot-bake program (default: $"+botBakeEnv+", next to this program, bin/, ../bin/, PATH)")
	fs.Parse(args)
	if *data == "" || *rust == "" {
		return fmt.Errorf("bot-bake: need --data <set A> and --rust-data <set B>")
	}
	if *bin == "" {
		*bin = os.Getenv(botBakeEnv)
	}
	path, err := findBotBake(*bin)
	if err != nil {
		return err
	}
	cmd := exec.Command(path, "--data", *data, "--rust-data", *rust, "--map", *mapName)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("bot-bake: %v", err)
	}
	return nil
}

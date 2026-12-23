package main

// bc2export player: the one command of a player. Runs every export step the game client reads (the Go-only plan, step 2) into one
// data root: <out>/fe/<map> (export trees, partial), <out>/<map>/..., <out>/common/...
//
//   bc2export player [--out <data root>] [--game <dir>] [--repo <older checkout, maintainers only; optional>] [--maps arica,oasis,...] [--jobs N] [--memory GB] [--dev]
//                    [--only id,id] [--from id] [--keep-going] [--keep-export] [--dry-run] [--list-json]
//
// Each step is this same exe run with its own subcommand (playerSteps in player_steps.go), so every step keeps its own flags and a crash
// stays inside one step. A step starts when the steps it needs are done; --jobs steps run at once while their planned peaks (mb) fit in --memory, --jobs 1
// is the table order with live output. Arica and the common steps always run (the gadget / animation / audio steps read the Arica
// tree). --only / --from pick steps without their needs (those are taken as already done). Set B (the Rust port data, <out>/rust, rows rust-* of player_rust_steps.go)
// follows set A; bot-bake (the Rust tool, botbake.go) is the last step. conquest, ladders and pane-crosswalk are steps (nodeport*.go). --no-rust: set A only.

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func init() { registerPort("player", runPlayer) }

type playerStep struct {
	id, mapID, sub string
	game           bool     // takes --game
	args           []string // after the subcommand; {out} is filled in
	needs          []string // step ids that must be done first
	mb             int      // planned memory peak in MB: the step's Go memory limit and its share of --memory (playerStepMB)
	dev            bool     // dev-only output, run with --dev (or when named in --only)
	rust           bool     // writes set B ({rust}); dropped by --no-rust
	report         bool     // writes a report nothing reads: a failure is a warning, and no trimmed export tree is restored for it
}

// playerSelect picks the steps of a run, in table order. maps: comma list or "all"; only: comma list of ids ("" = all); from: first id.
func playerSelect(steps []playerStep, maps, only, from string, dev bool) ([]playerStep, error) {
	want := map[string]bool{"common": true, "arica": true}
	known := map[string]bool{}
	for _, m := range playerMaps {
		known[m.id] = true
	}
	all := maps == "all"
	for _, m := range strings.Split(maps, ",") {
		if m = strings.TrimSpace(m); m != "" && !all {
			if !known[m] {
				return nil, fmt.Errorf("player: unknown map %q for --maps", m)
			}
			want[m] = true
		}
	}
	have := map[string]bool{}
	for _, s := range steps {
		have[s.id] = true
	}
	ids := map[string]bool{}
	for _, id := range strings.Split(only, ",") {
		if id = strings.TrimSpace(id); id != "" {
			if !have[id] {
				return nil, fmt.Errorf("player: unknown step %q for --only", id)
			}
			ids[id] = true
		}
	}
	var sel []playerStep
	started := from == ""
	for _, s := range steps {
		if !started && s.id == from {
			started = true
		}
		if !started || (len(ids) > 0 && !ids[s.id]) || (!all && !want[s.mapID]) || (s.dev && !dev && !ids[s.id]) {
			continue
		}
		sel = append(sel, s)
	}
	if !started {
		return nil, fmt.Errorf("player: unknown step %q for --from", from)
	}
	return sel, nil
}

// playerFill puts the data roots into a step argument: {out} = set A, {rust} = set B, {work} = scratch folder inside B.
func playerFill(x, out, rust string) string {
	x = strings.ReplaceAll(x, "{out}", out)
	x = strings.ReplaceAll(x, "{work}", filepath.Join(rust, playerWorkDir))
	return strings.ReplaceAll(x, "{rust}", rust)
}

// playerWorkDir is the scratch folder of set B (the shader dump the --orig steps read); a full run deletes it at the end.
const playerWorkDir = "_work"

// playerArgv is the command line of every step: {out} {rust} {work} filled in, --repo (the optional dev override) only on the fpp / anim3p
// steps, the ones that read the weapon tables, and --game where the step takes it.
func playerArgv(sel []playerStep, out, rust, game, repo, extracts string) [][]string {
	argv := make([][]string, len(sel))
	for i, s := range sel {
		a := []string{s.sub}
		for _, x := range s.args {
			a = append(a, playerFill(x, out, rust))
		}
		if repo != "" && (s.sub == "fpp" || s.sub == "anim3p") {
			a = append(a, "--repo", repo)
		}
		if extracts != "" && s.sub == "extracts" {
			a = append(a, "--extracts", extracts)
		}
		if s.game {
			a = append(a, "--game", game)
		}
		argv[i] = a
	}
	return argv
}

// defaultOut: where the data goes without --out. In a game package this program sits in tools/ next to the game (probe.exe), which
// reads the "data" folder next to itself (OpenBC2 bc2-data package.rs apply_package_defaults); anywhere else: LastSquadData next to it.
func defaultOut(exeDir string) string {
	if strings.EqualFold(filepath.Base(exeDir), "tools") {
		pkg := filepath.Dir(exeDir)
		for _, game := range []string{"probe.exe", "probe"} {
			if st, err := os.Stat(filepath.Join(pkg, game)); err == nil && !st.IsDir() {
				return filepath.Join(pkg, "data")
			}
		}
	}
	return filepath.Join(exeDir, "LastSquadData")
}

func runPlayer(args []string) error {
	fs := flag.NewFlagSet("player", flag.ExitOnError)
	game := fs.String("game", "", "Battlefield: Bad Company 2 folder (default: found automatically)")
	out := fs.String("out", "", "data folder to write (default: in a game package the data folder the game reads, else LastSquadData next to this program)")
	repo := fs.String("repo", "", "optional dev override: folder whose scripts/*.json weapon tables the fpp / anim3p steps read (default: the embedded copies)")
	maps := fs.String("maps", "", "comma-separated map ids besides arica (oasis, mp_004, nam_mp_002cq, mp_001, mp_007, mp_002), or all (default: arica; all with --dev)")
	only := fs.String("only", "", "comma-separated step ids (default: all selected); their needs are not run")
	from := fs.String("from", "", "start at this step id of the table order (resume after a failure)")
	jobs := fs.Int("jobs", max(1, runtime.NumCPU()/2), "steps run at once (1 = one after another, live output)")
	memory := fs.Float64("memory", 4, "GB the steps running at once may use together (the sum of their planned peaks; a step planned above it runs alone)")
	dev := fs.Bool("dev", false, "also write the dev-only files (objmat, soldiermat, weaponmat, shader dump)")
	keep := fs.Bool("keep-going", false, "go on after a failed step; steps that need it are skipped (default: stop)")
	keepExport := fs.Bool("keep-export", false, "keep the whole export tree fe/<map> (default: a full run without --dev deletes what the game does not read)")
	dry := fs.Bool("dry-run", false, "print the steps with their needs and exit")
	listJSON := fs.Bool("list-json", false, "print the selected steps as JSON (id, map, args, needs, mb, dev) and exit")
	rustOut := fs.String("rust-out", "", "data folder of set B, the Rust port (default: <out>/rust)")
	noRust := fs.Bool("no-rust", false, "write set A only (the folder the browser game uses); default: both sets")
	noBake := fs.Bool("no-bot-bake", false, "skip the last step (bot-bake, the Rust tool that writes the bot navigation files)")
	botBake := fs.String("bot-bake", "", "the bot-bake program (default: next to this program, bin/, ../bin/, then PATH)")
	extracts := fs.String("extracts", "", "development override: the extract list (extracts.json) the extracts step reads (default: the embedded copy)")
	force := fs.Bool("force", false, "run every selected step, also those whose stamp says they are up to date")
	fs.Parse(args)
	if *maps == "" {
		*maps = "arica"
		if *dev {
			*maps = "all"
		}
	}
	if !*listJSON {
		fmt.Println("LAST SQUAD exporter " + version)
	}
	if *out == "" && !*listJSON {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("player: cannot find this program's folder (%v): give --out <folder>", err)
		}
		*out = defaultOut(filepath.Dir(exe))
	}
	if *listJSON {
		if *game == "" {
			*game = defaultGame // the JSON lists the command lines only; no detection, nothing else on stdout
		}
	} else {
		dir, from, err := findGame(*game)
		switch {
		case err == nil:
			*game = dir
			fmt.Printf("Game folder: %s (%s)\n", dir, from)
		case *dry:
			fmt.Println("Game folder: NOT FOUND (a real run stops here)")
			fmt.Println(err)
			if *game == "" {
				*game = defaultGame
			}
		default:
			return err
		}
		fmt.Printf("Output folder: %s\n", *out)
		if !*noRust {
			b := *rustOut
			if b == "" {
				b = filepath.Join(*out, "rust")
			}
			fmt.Printf("Set B folder: %s\n", b)
		}
	}
	steps := playerSteps
	if *noRust {
		steps = nil
		for _, s := range playerSteps {
			if !s.rust {
				steps = append(steps, s)
			}
		}
	}
	sel, err := playerSelect(steps, *maps, *only, *from, *dev)
	if err != nil {
		return err
	}
	if *noBake {
		var keep []playerStep
		for _, s := range sel {
			if s.sub != "bot-bake" {
				keep = append(keep, s)
			}
		}
		sel = keep
	}
	absOut, absRust := "{out}", "{rust}"
	if *out != "" {
		absOut, _ = filepath.Abs(*out)
		absRust = filepath.Join(absOut, "rust")
	}
	if *rustOut != "" {
		absRust, _ = filepath.Abs(*rustOut)
	}
	argv := playerArgv(sel, absOut, absRust, *game, *repo, *extracts)
	if *listJSON {
		type js struct {
			ID    string   `json:"id"`
			Map   string   `json:"map"`
			Args  []string `json:"args"`
			Needs []string `json:"needs"`
			MB    int      `json:"mb"`
			Dev   bool     `json:"dev"`
		}
		list := make([]js, len(sel))
		for i, s := range sel {
			list[i] = js{s.id, s.mapID, argv[i], append([]string{}, s.needs...), s.mb, s.dev}
		}
		b, err := json.MarshalIndent(list, "", " ")
		if err != nil {
			return err
		}
		fmt.Println(string(b))
		return nil
	}
	// a --repo override without the engine json would fail the fpp / anim3p steps one by one deep in the run
	if *repo != "" && !*dry {
		if _, err := os.Stat(filepath.Join(*repo, "scripts", "weapon-manifest.json")); err != nil {
			return fmt.Errorf("player: --repo %q holds no scripts/weapon-manifest.json (leave --repo out to use the embedded tables)", *repo)
		}
	}
	// bot-bake is the last step of a long run: find the program now, not after the export
	var in stepInputs
	for _, s := range sel {
		if s.sub == "bot-bake" {
			bin, err := findBotBake(*botBake)
			if err != nil {
				if *dry {
					in.botBake = "not found"
					continue
				}
				return err
			}
			os.Setenv(botBakeEnv, bin) // the step (a child of this program) reads it
			fmt.Printf("bot-bake: %s\n", bin)
			in.botBake = fileDigest(bin)
		}
	}
	// what decides whether a step is up to date (player_stamp.go)
	if in.game, err = gameDigest(*game); err != nil {
		if !*dry {
			return fmt.Errorf("player: reading the game folder: %w", err)
		}
		in.game = "not found"
	}
	if *extracts != "" {
		data, err := os.ReadFile(*extracts)
		if err != nil {
			return fmt.Errorf("player: --extracts: %w", err)
		}
		in.extracts = sha256Hex(data)
	}
	if *repo != "" {
		if in.repo, err = treeDigest(filepath.Join(*repo, "scripts")); err != nil {
			return err
		}
	}
	trim := !*dev && !*keepExport && *only == "" && *from == "" // the export trees are trimmed after the run
	fullEnd := *only == "" && *from == ""                     // set B's _work folder is deleted after the run
	roots := newPlayerRoots(absOut, absRust)
	scratch := map[string]bool{}
	for _, s := range playerSteps {
		if scratchKind(s) != "" {
			scratch[s.id] = true
		}
	}
	stamps := loadStamps(absOut)
	want, err := playerKeys(sel, argv, in, stamps)
	if err != nil {
		return err
	}
	prevFiles := loadFiles(absOut)
	cur, err := roots.walk()
	if err != nil {
		return err
	}
	damaged, restore := checkOutputs(prevFiles, cur, stamps, nil, scratch, roots)
	planFor := func(stamps map[string]*stepStamp, damaged, restore map[string]string) ([]planAction, []string) {
		pin := planInput{want: want, stamps: make([]*stepStamp, len(sel)), forced: make([]bool, len(sel)),
			damaged: make([]string, len(sel)), restore: make([]string, len(sel)), restoreAll: !trim}
		for i, s := range sel {
			pin.stamps[i] = stamps[s.id]
			pin.forced[i] = *force || *only != "" || *from != ""
			pin.damaged[i] = damaged[s.id]
			pin.restore[i] = restore[s.id]
		}
		return playerPlan(sel, pin)
	}
	if *dry {
		act, why := planFor(stamps, damaged, restore)
		for i, s := range sel {
			tag := fmt.Sprintf(" [%d MB]", s.mb)
			if s.dev {
				tag += " [dev]"
			}
			plan := "up to date"
			if act[i] != planSkip {
				plan = "run: " + why[i]
			} else if why[i] != "" {
				plan = why[i]
			}
			fmt.Printf("== [%d/%d] %s%s: %s\n      needs: %s\n      %s\n", i+1, len(sel), s.id, tag, strings.Join(argv[i], " "), strings.Join(s.needs, " "), plan)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// the run's inflate folder (rawpool.go): each compressed archive a step reads is inflated once, into a file there that every later
	// step reads its entries from, instead of each step holding it inflated in memory; deleted when the steps are done
	inflate := filepath.Join(absOut, "_inflate")
	if err := os.MkdirAll(inflate, 0o755); err != nil {
		return err
	}
	os.Setenv(inflateDirEnv, inflate) // the steps (children of this program) read it
	ran := map[string]bool{}
	type ranStep struct {
		id, why string
		d       time.Duration
	}
	var ranList []ranStep
	var runErr error
	// a second pass runs only when the first left a file of a skipped step gone or changed (a step that clears a folder it
	// shares with a step it does not need): the run repairs it, at most twice
	firstSkip := map[string]bool{} // up to date when the run started
	for pass := 0; pass < 3; pass++ {
		act, why := planFor(stamps, damaged, restore)
		var todo []playerStep
		var todoArgv [][]string
		var todoWhy []string
		skipped := 0 // up to date in this pass
		for i, s := range sel {
			if act[i] == planSkip {
				if why[i] != "" { // a report step left out (playerPlan): not up to date
					fmt.Printf("== %s: %s\n", s.id, why[i])
					continue
				}
				skipped++
				if pass == 0 {
					firstSkip[s.id] = true
				}
				continue
			}
			todo = append(todo, s)
			todoArgv = append(todoArgv, argv[i])
			todoWhy = append(todoWhy, why[i])
		}
		if pass > 0 {
			fmt.Printf("== repair pass %d: a step of this run left files of skipped steps gone or changed\n", pass)
		}
		fmt.Printf("== up to date: %d steps; to run: %d\n", skipped, len(todo))
		for i, s := range todo {
			fmt.Printf("   %s: %s\n", s.id, todoWhy[i])
		}
		hooks := playerHooks{
			start: func(i int) {
				os.Remove(stampPath(absOut, todo[i].id)) // no stamp while it runs: an interrupted step runs again
				delete(stamps, todo[i].id)
			},
			done: func(i int, t0, t1 time.Time) {
				st := *want[indexOf(sel, todo[i].id)]
				st.Start, st.End = t0.UnixNano(), t1.UnixNano()
				if err := writeJSONAtomic(stampPath(absOut, st.ID), &st); err != nil {
					fmt.Printf("== %s: stamp not written (%v); it runs again next time\n", st.ID, err)
					return
				}
				stamps[st.ID] = &st
				ran[st.ID] = true
				ranList = append(ranList, ranStep{st.ID, todoWhy[i], t1.Sub(t0)})
			},
		}
		if len(todo) > 0 {
			runErr = playerRun(exe, todo, todoArgv, max(1, *jobs), int(*memory*1024), *keep, hooks)
		}
		if runErr != nil {
			break
		}
		if trim {
			if err := playerTrimHelpers(absOut, absRust); err != nil {
				runErr = err
				break
			}
			if err := playerTrimAll(absOut, absRust, sel); err != nil {
				runErr = err
				break
			}
		}
		if fullEnd {
			os.RemoveAll(filepath.Join(absRust, playerWorkDir)) // set B's scratch folder (the shader dump)
		}
		// the scratch steps whose files are gone now run again only for a step that reads them
		for _, s := range sel {
			k := scratchKind(s)
			if st := stamps[s.id]; st != nil && !st.Trimmed && ((k == "fe" && trim) || (k == "work" && fullEnd)) {
				st.Trimmed = true
				if err := writeJSONAtomic(stampPath(absOut, s.id), st); err != nil {
					runErr = err
					break
				}
			}
		}
		if runErr != nil {
			break
		}
		if cur, err = roots.walk(); err != nil {
			runErr = err
			break
		}
		damaged, _ = checkOutputs(prevFiles, cur, stamps, ran, scratch, roots)
		restore = nil
		for _, s := range sel {
			if s.report {
				delete(damaged, s.id) // a report left out or failed is not worth a repair pass, nor a failed run
			}
		}
		if len(damaged) == 0 {
			break
		}
	}
	os.RemoveAll(inflate)
	// the file list: written after a failed run too, so the next run knows the files of the steps that did finish
	if files, err := roots.walk(); err == nil {
		if err := writeJSONAtomic(filesPath(absOut), attribute(prevFiles, files, stamps)); err != nil && runErr == nil {
			runErr = err
		}
	} else if runErr == nil {
		runErr = err
	}
	fmt.Println()
	for _, r := range ranList {
		fmt.Printf("== ran %s in %.1fs (%s)\n", r.id, r.d.Seconds(), r.why)
	}
	upToDate := 0
	for id := range firstSkip {
		if !ran[id] {
			upToDate++
		}
	}
	fmt.Printf("== up to date (skipped): %d steps\n", upToDate)
	if runErr != nil {
		return runErr
	}
	if len(damaged) > 0 {
		return fmt.Errorf("player: files of skipped steps still gone or changed after the repair passes: %v", damaged)
	}
	if *noRust {
		fmt.Printf("\nDone. Data folder: %s\nNow open https://bc2.dev and pick this folder when the game page asks for your data folder.\n", absOut)
	} else {
		fmt.Printf("\nDone.\nSet A (BC2_DATA, the browser game's data folder): %s\nSet B (BC2_RUST_DATA, the Rust game): %s\n", absOut, absRust)
	}
	return nil
}

// playerRun is the scheduler: a step starts when every step it needs (of this selection) is done, the first ready one in table
// order; at most `jobs` at once, and only while the planned peaks (mb) of the running steps add up to at most budget MB (a step
// planned above the budget runs alone). With jobs > 1 a step's output is held and printed whole when the step ends.
func playerRun(exe string, sel []playerStep, argv [][]string, jobs, budget int, keep bool, hooks playerHooks) error {
	const (
		waiting = iota
		running
		done
		failed
		skipped
		warned // a report step that failed
	)
	n := len(sel)
	at := map[string]int{}
	for i, s := range sel {
		at[s.id] = i
	}
	state := make([]int, n)
	dur := make([]time.Duration, n)
	type result struct {
		i   int
		out []byte
		err error
		d   time.Duration
		ts  time.Time
	}
	results := make(chan result)
	t0 := time.Now()
	nRun, nEnd, used, stop := 0, 0, 0, false // used: the MB planned for the running steps
	var runIDs = func() string {
		var r []string
		for i, s := range sel {
			if state[i] == running {
				r = append(r, s.id)
			}
		}
		return strings.Join(r, ", ")
	}
	for {
		// skip what needs a failed / skipped step, then start what is ready
		for i, s := range sel {
			if state[i] != waiting {
				continue
			}
			ready := true
			for _, need := range s.needs {
				j, ok := at[need]
				if !ok || state[j] == done {
					continue
				}
				ready = false
				if state[j] == failed || state[j] == skipped {
					state[i] = skipped
					nEnd++
					fmt.Printf("== [%d/%d] %s SKIPPED: needs %s\n", nEnd, n, s.id, need)
					break
				}
			}
			if !ready || state[i] != waiting || stop || nRun >= jobs || (nRun > 0 && used+s.mb > budget) {
				continue
			}
			state[i] = running
			nRun++
			used += s.mb
			if hooks.start != nil {
				hooks.start(i)
			}
			if jobs == 1 {
				fmt.Printf("== [%d/%d] %s: %s\n", nEnd+1, n, s.id, strings.Join(argv[i], " "))
			} else {
				fmt.Printf("== %4.0fs start %s (running: %s)\n", time.Since(t0).Seconds(), s.id, runIDs())
			}
			go func() {
				ts := time.Now()
				o, err := playerExec(exe, argv[i], s.mb, jobs == 1)
				results <- result{i, o, err, time.Since(ts), ts}
			}()
		}
		if nRun == 0 {
			break
		}
		r := <-results
		s := sel[r.i]
		nRun--
		nEnd++
		dur[r.i] = r.d
		used -= s.mb
		for _, l := range strings.Split(strings.TrimRight(string(r.out), "\r\n"), "\n") {
			if len(r.out) > 0 {
				fmt.Println("   " + strings.TrimRight(l, "\r"))
			}
		}
		if r.err != nil && s.report {
			state[r.i] = warned
			fmt.Printf("== [%d/%d] %s WARNING: failed after %.1fs: %v. The export is complete without it; only its report file was not written.\n", nEnd, n, s.id, r.d.Seconds(), r.err)
		} else if r.err != nil {
			state[r.i] = failed
			fmt.Printf("== [%d/%d] %s FAILED after %.1fs: %v\n", nEnd, n, s.id, r.d.Seconds(), r.err)
			stop = stop || !keep
		} else {
			state[r.i] = done
			fmt.Printf("== [%d/%d] %s done in %.1fs\n", nEnd, n, s.id, r.d.Seconds())
			if hooks.done != nil {
				hooks.done(r.i, r.ts, r.ts.Add(r.d))
			}
		}
	}
	var sum time.Duration
	var bad, skip, left, warn []string
	for i, s := range sel {
		sum += dur[i]
		switch state[i] {
		case failed:
			bad = append(bad, s.id)
		case skipped:
			skip = append(skip, s.id)
		case waiting:
			left = append(left, s.id)
		case warned:
			warn = append(warn, s.id)
		}
	}
	fmt.Printf("== player: %d of %d steps done in %.1fs with %d jobs (step times add up to %.1fs)\n", n-len(bad)-len(skip)-len(left)-len(warn), n, time.Since(t0).Seconds(), jobs, sum.Seconds())
	if len(warn) > 0 {
		fmt.Printf("== warning, report not written: %s\n", strings.Join(warn, ", "))
	}
	if len(skip) > 0 {
		fmt.Printf("== skipped (need a failed step): %s\n", strings.Join(skip, ", "))
	}
	if len(left) > 0 {
		fmt.Printf("== not run: %s\n", strings.Join(left, ", "))
	}
	if len(bad) > 0 {
		hint := ""
		if !keep {
			hint = " (resume with --from " + bad[0] + ", or --only <ids>)"
		}
		return fmt.Errorf("player: %d step(s) failed: %s%s", len(bad), strings.Join(bad, ", "), hint)
	}
	return nil
}

// playerExec runs this exe with one step's arguments. live: its output is printed indented as it comes; else it is returned. The
// step runs with a Go memory limit of its planned peak (mb), unless the user set GOMEMLIMIT or GOGC: near the plan the collector
// works harder instead of letting the heap grow to twice what is live.
func playerExec(exe string, args []string, mb int, live bool) ([]byte, error) {
	cmd := exec.Command(exe, args...)
	_, haveLimit := os.LookupEnv("GOMEMLIMIT")
	_, haveGC := os.LookupEnv("GOGC")
	if !haveLimit && !haveGC {
		cmd.Env = append(os.Environ(), fmt.Sprintf("GOMEMLIMIT=%dMiB", mb))
	}
	if !live {
		return cmd.CombinedOutput()
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = pw, pw
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return nil, err
	}
	pw.Close()
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			fmt.Println("   " + sc.Text())
		}
		close(done)
	}()
	err = cmd.Wait()
	<-done
	pr.Close()
	return nil, err
}

// playerHooks: start runs before a step starts, done after it succeeded with its run window (the stamps of player_stamp.go).
type playerHooks struct {
	start func(i int)
	done  func(i int, t0, t1 time.Time)
}

// indexOf is the position of step id in sel (-1: none).
func indexOf(sel []playerStep, id string) int {
	for i, s := range sel {
		if s.id == id {
			return i
		}
	}
	return -1
}

package main

// `bc2export anim-clips --match <regexp>[,..] --out <folder>`: bakes every GrannyAnimation of ANY game archive (maps, async,
// cutscenes, weapons: 600+ archives) whose game path matches one of the patterns, to the clips.json / clips.bin layout of
// anim-rust (arClipsFormat, 30 fps, stride 7, bones by ske01 index). The first archive that holds an entry wins (maps of
// the --map first, then the rest by name). Clips with no soldier body (cameras, props, vehicles, faces, 1p arms) are left out
// by their tracks and counted; a damaged clip is listed with its reason and does not stop the run.
// The default output includes report.json and clips-info.json (archive, bone count and horizontal travel in metres).
// Use --pack-name to write just a named JSON and binary pair.

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

func init() { registerPort("anim-clips", runAnimClips) }

// acSoldierCore: a clip is a full-body soldier clip when it drives every one of these ske01 bones.
// Cameras, props and vehicles have none of them, faces and 1p arms lack the hips and the legs.
var acSoldierCore = []string{"Hips", "Spine", "LeftUpLeg", "RightUpLeg", "LeftLeg", "RightLeg", "LeftArm", "RightArm"}

// acParsePatterns splits a --match value on commas into case-insensitive regexps.
func acParsePatterns(spec string) ([]*regexp.Regexp, error) {
	var out []*regexp.Regexp
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		re, err := regexp.Compile("(?i)" + part)
		if err != nil {
			return nil, fmt.Errorf("--match %q: %w", part, err)
		}
		out = append(out, re)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("--match needs at least one pattern")
	}
	return out, nil
}

// acMatches: the game path (with or without ".res") matches any pattern.
func acMatches(pats []*regexp.Regexp, path string) bool {
	path = strings.TrimSuffix(path, ".res")
	for _, re := range pats {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// acIsSoldier: every core bone has a track. have(i) says whether ske01 bone i has one.
func acIsSoldier(core []int, have func(int) bool) bool {
	for _, b := range core {
		if b < 0 || !have(b) {
			return false
		}
	}
	return true
}

// acHipsScale is 0.01 for a clip whose hips track is in centimetres and 1 for metres, judged by the hips height of the first
// frame: a soldier's hips are about 1 m above the floor, so a first-frame height above 10 can only be centimetres. In those
// clips (eight NAM victory clips) only the hips carry an animated position; the other bones keep the bind offsets in metres,
// so the scale must touch the hips track alone. The file's ArtToolInfo says 1 unit per metre in both cases.
func acHipsScale(hipsY float64) float64 {
	if hipsY > 10 {
		return 0.01
	}
	return 1
}

// acScaleTrack multiplies the positions (px py pz of each frame) of one track by k.
func acScaleTrack(v []float64, k float64) {
	for i := 0; i+2 < len(v); i += a3Stride {
		v[i], v[i+1], v[i+2] = v[i]*k, v[i+1]*k, v[i+2]*k
	}
}

// acTravel is the largest horizontal (x, z) distance, in metres, the hips reach from their first-frame place, through the
// bone chain grannyRootBone -> Hips. A bone without a track holds its bind pose.
func acTravel(bones []a3Bone, tracks map[int][]float64, frames, root, hips int) float64 {
	pose := func(b, f int) ([3]float64, [4]float64) {
		if v, ok := tracks[b]; ok {
			o := f * a3Stride
			if len(v) < a3Stride*(f+1) {
				o = 0 // static track: one frame
			}
			return [3]float64{v[o], v[o+1], v[o+2]}, [4]float64{v[o+3], v[o+4], v[o+5], v[o+6]}
		}
		p, q := bones[b].Position, bones[b].Orientation
		return [3]float64{p[0], p[1], p[2]}, [4]float64{q[0], q[1], q[2], q[3]}
	}
	at := func(f int) [3]float64 {
		rp, rq := pose(root, f)
		hp, _ := pose(hips, f)
		h := acRotate(rq, hp)
		return [3]float64{rp[0] + h[0], rp[1] + h[1], rp[2] + h[2]}
	}
	start := at(0)
	var far float64
	for f := 1; f < frames; f++ {
		p := at(f)
		d := math.Hypot(p[0]-start[0], p[2]-start[2])
		if d > far {
			far = d
		}
	}
	return far
}

// acRotate rotates v by the unit quaternion q (x, y, z, w).
func acRotate(q [4]float64, v [3]float64) [3]float64 {
	x, y, z, w := q[0], q[1], q[2], q[3]
	tx, ty, tz := 2*(y*v[2]-z*v[1]), 2*(z*v[0]-x*v[2]), 2*(x*v[1]-y*v[0])
	return [3]float64{
		v[0] + w*tx + (y*tz - z*ty),
		v[1] + w*ty + (z*tx - x*tz),
		v[2] + w*tz + (x*ty - y*tx),
	}
}

// acAllArchives: every .fbrb under Dist and Package, the map's own archives first.
func acAllArchives(game string, m *mapDef) ([]string, error) {
	seen := map[string]bool{}
	var order []string
	for _, rel := range m.Order {
		if !seen[rel] {
			seen[rel] = true
			order = append(order, rel)
		}
	}
	var rest []string
	for _, top := range []string{"Dist", "Package"} {
		root := gamePath(game, top)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(strings.ToLower(p), ".fbrb") {
				return nil
			}
			below, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			// the archive paths are spelled as the other steps and layerRe write them, whatever the case on disk
			rel := top + "/" + filepath.ToSlash(below)
			if first, rest, ok := strings.Cut(filepath.ToSlash(below), "/"); ok && strings.EqualFold(first, "win32") {
				rel = top + "/win32/" + rest
			}
			if !seen[rel] {
				seen[rel] = true
				rest = append(rest, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(rest)
	return append(order, rest...), nil
}

type acInfo struct {
	Archive string  `json:"archive"`
	Bones   int     `json:"bones"`
	Travel  float64 `json:"travel"`
	HipsCm  bool    `json:"hips_cm"` // the hips track was in centimetres and is stored in metres
}

func runAnimClips(args []string) error {
	fs := flag.NewFlagSet("anim-clips", flag.ExitOnError)
	game := fs.String("game", "", "game folder (default: found automatically)")
	mapName := fs.String("map", "arica", "map whose archives are read first (also gives the skeleton)")
	match := fs.String("match", "", "comma-separated regexps (case-insensitive) on the clip game path, e.g. 'Ru_SmokeIdle,AI_RelaxedSalute'; '.' = all")
	out := fs.String("out", "", "folder that receives clips.json, clips.bin, clips-info.json, report.json")
	packName := fs.String("pack-name", "", "base name for the JSON and BIN pair, without diagnostic files")
	workers := fs.Int("workers", 4, "clip bake goroutines")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("anim-clips: --out is required")
	}
	name := "clips"
	if *packName != "" {
		if !filepath.IsLocal(*packName) || filepath.Base(*packName) != *packName || *packName == "." {
			return fmt.Errorf("anim-clips: --pack-name must be a file base name")
		}
		name = *packName
	}
	pats, err := acParsePatterns(*match)
	if err != nil {
		return err
	}
	if *workers < 1 {
		*workers = 1
	}
	if *workers > runtime.NumCPU() {
		*workers = runtime.NumCPU()
	}
	gameDir, _, err := findGame(*game)
	if err != nil {
		return err
	}
	t0 := time.Now()
	m, err := loadMap(gameDir, *mapName)
	if err != nil {
		return err
	}
	a, err := newArCtx(gameDir, m)
	if err != nil {
		return err
	}
	defer os.RemoveAll(a.scratch)
	order, err := acAllArchives(gameDir, m)
	if err != nil {
		return err
	}
	all, err := openStore(gameDir, a.scratch, &mapDef{Order: order})
	if err != nil {
		return err
	}
	a.ms = all // the weapon store (a.ws) stays the fallback of info / read

	var wanted []*entryInfo
	for _, e := range all.all {
		if e.Type == "GrannyAnimation" && acMatches(pats, e.Name) {
			wanted = append(wanted, e)
		}
	}
	sort.Slice(wanted, func(i, j int) bool { return wanted[i].Name < wanted[j].Name })

	core := make([]int, len(acSoldierCore))
	byName := map[string]int{}
	for i, b := range a.bones {
		if _, ok := byName[b.Name]; !ok {
			byName[b.Name] = i
		}
	}
	for i, n := range acSoldierCore {
		b, ok := byName[n]
		if !ok {
			return fmt.Errorf("anim-clips: bone %s not in ske01", n)
		}
		core[i] = b
	}
	root, hips := byName["grannyRootBone"], byName["Hips"]

	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	binFile, err := os.Create(filepath.Join(*out, name+".bin"))
	if err != nil {
		return err
	}
	defer binFile.Close()
	sink := newArClipSink(binFile)
	info := map[string]acInfo{}
	var failed, skipped []string
	rescaled := 0
	var mu sync.Mutex

	// batches keep the memory flat: bake a batch in parallel, write it in name order, drop it
	const batch = 64
	for from := 0; from < len(wanted); from += batch {
		to := min(from+batch, len(wanted))
		clips := make([]*arClip, to-from)
		travels := make([]float64, to-from)
		hipsCm := make([]bool, to-from)
		var wg sync.WaitGroup
		jobs := make(chan int)
		for w := 0; w < *workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					c := acBake(a, strings.TrimSuffix(wanted[from+i].Name, ".res"))
					if c.err == "" && c.baked != nil {
						if acIsSoldier(core, func(b int) bool { _, ok := c.baked.tracks.m[b]; return ok }) {
							if v := c.baked.tracks.m[hips]; len(v) >= 2 {
								if k := acHipsScale(v[1]); k != 1 {
									acScaleTrack(v, k)
									hipsCm[i] = true
								}
							}
							travels[i] = acTravel(a.bones, c.baked.tracks.m, c.baked.frames, root, hips)
							if lt := c.baked.loopT; len(lt) == 3 { // a walk cycle that travels in its LoopTranslation
								travels[i] = math.Max(travels[i], math.Hypot(lt[0], lt[2]))
							}
						} else {
							c.err = "skip: no soldier body"
						}
					}
					clips[i] = c
				}
			}()
		}
		for i := range clips {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
		for i, c := range clips {
			e := wanted[from+i]
			mu.Lock()
			switch {
			case c.err == "skip: no soldier body":
				skipped = append(skipped, c.path)
			case c.err != "":
				failed = append(failed, c.path+": "+c.err)
			default:
				sink.add(c)
				info[c.path] = acInfo{Archive: e.Archive, Bones: len(c.baked.tracks.m), Travel: math.Round(travels[i]*100) / 100, HipsCm: hipsCm[i]}
				if hipsCm[i] {
					rescaled++
				}
			}
			mu.Unlock()
		}
	}
	if err := os.WriteFile(filepath.Join(*out, name+".json"), sink.finish(), 0o644); err != nil {
		return err
	}
	sort.Strings(failed)
	if *packName == "" {
		if err := acWriteJSON(filepath.Join(*out, "clips-info.json"), info); err != nil {
			return err
		}
		sort.Strings(skipped)
		report := map[string]any{"match": *match, "candidates": len(wanted), "baked": sink.n, "left_out": len(skipped), "hips_cm_rescaled": rescaled, "failed": failed, "left_out_names": skipped}
		if err := acWriteJSON(filepath.Join(*out, "report.json"), report); err != nil {
			return err
		}
	}
	fmt.Printf("[anim-clips] candidates %d | baked %d | left out (no soldier body) %d | failed %d | hips-in-cm clips rescaled %d | frames %d | floats %d | ms %d\n",
		len(wanted), sink.n, len(skipped), len(failed), rescaled, sink.frames, sink.floats, time.Since(t0).Milliseconds())
	for _, f := range failed {
		fmt.Printf("[anim-clips] failed: %s\n", f)
	}
	return nil
}

// acBake: bakeClip that turns a panic of a damaged clip into its error.
func acBake(a *arCtx, path string) (c *arClip) {
	defer func() {
		if r := recover(); r != nil {
			c = &arClip{path: path, typ: "GrannyAnimation", err: fmt.Sprint("panic: ", r)}
		}
	}()
	return a.bakeClip(path)
}

func acWriteJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

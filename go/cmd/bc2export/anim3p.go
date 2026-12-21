package main

// `bc2export anim3p --game <dir> --map arica --out <data root> [--only locomotion,death-3p,ladder-3p,melee-3p,parachute-3p,weapon-3p,handitems-3p]
//  [--world <dir with soldiers.json>] [--repo <older checkout, maintainers only>]`: the third-person animation packs, straight from the game archives
// (ports of scripts/build-locomotion-pack.js, build-death-3p-pack.js, build-ladder-3p-pack.js, build-melee-3p-pack.js,
// build-parachute-3p-pack.js, build-weapon-3p-pack.js, build-handitems-3p-pack.js and decode-aim-animation.js of the earlier browser prototype).
// Output below <out>/common/. The clip JSONs the JS read from the Arica export are produced in process (animProcessGr2 into a scratch folder),
// their bytes are hashed like the export files (locomotion packs carry those hashes in `inputs`). The skeleton comes from <world>/soldiers.json.

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bc2export/internal/dbx"
)

const (
	a3BakeFPS  = 30
	a3Stride   = 7
	a3MaxBytes = 1024 * 1024
)

// ---- JSON number / string forms of JS (JSON.stringify)

func a3Num(f float64) string {
	if f == 0 {
		return "0" // also -0
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "null"
	}
	abs := math.Abs(f)
	if abs >= 1e21 || abs < 1e-6 {
		s := strconv.FormatFloat(f, 'e', -1, 64) // d.ddde-07
		i := strings.IndexByte(s, 'e')
		mant, exp := s[:i], s[i+1:]
		sign := exp[0]
		exp = strings.TrimLeft(exp[1:], "0")
		return mant + "e" + string(sign) + exp
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func a3Str(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

func a3Sha(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// ---- skeleton

type a3Bone struct {
	Name        string    `json:"name"`
	Position    []float64 `json:"position"`
	Orientation []float64 `json:"orientation"`
}

type a3World struct {
	bones    []a3Bone
	runBones []int // sorted bone indices of the `run` clip
	runSet   map[int]bool
	bytes    int
	sha      string
}

func a3LoadWorld(dir string) (*a3World, error) {
	b, err := os.ReadFile(filepath.Join(dir, "soldiers.json"))
	if err != nil {
		return nil, fmt.Errorf("soldiers.json: %w (--world names the folder with soldiers.json)", err)
	}
	var meta struct {
		Skeleton   []a3Bone `json:"skeleton"`
		Animations map[string]struct {
			Tracks map[string]json.RawMessage `json:"tracks"`
		} `json:"animations"`
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		return nil, err
	}
	w := &a3World{bones: meta.Skeleton, runSet: map[int]bool{}, bytes: len(b), sha: a3Sha(b)}
	run, ok := meta.Animations["run"]
	if !ok {
		return nil, fmt.Errorf("soldiers.json: no run clip")
	}
	for k := range run.Tracks {
		n, err := strconv.Atoi(k)
		if err != nil {
			return nil, err
		}
		w.runSet[n] = true
		w.runBones = append(w.runBones, n)
	}
	sort.Ints(w.runBones)
	return w, nil
}

func (w *a3World) boneIndex(name string) int {
	for i, b := range w.bones {
		if b.Name == name {
			return i
		}
	}
	return -1
}

// ---- clip JSON (the parts the bake reads)

type a3CurveData struct {
	Format    string    `json:"format"`
	Dimension int       `json:"dimension"`
	Degree    int       `json:"degree"`
	Knots     []float64 `json:"knots"`
	Controls  []float64 `json:"controls"`
}

type a3Curve struct {
	CurveData a3CurveData `json:"CurveData"`
}

type a3Track struct {
	Name             string  `json:"Name"`
	PositionCurve    a3Curve `json:"PositionCurve"`
	OrientationCurve a3Curve `json:"OrientationCurve"`
}

type a3TrackGroup struct {
	TransformTracks []a3Track  `json:"TransformTracks"`
	LoopTranslation *[]float64 `json:"LoopTranslation"`
}

type a3Clip struct {
	Type string `json:"type"`
	Tree struct {
		Animations []struct {
			Duration    float64         `json:"Duration"`
			TrackGroups json.RawMessage `json:"TrackGroups"`
		} `json:"Animations"`
		TrackGroups []a3TrackGroup `json:"TrackGroups"`
	} `json:"tree"`
	bytes int
	sha   string
}

// groups is the tree's TrackGroups, or for a DeltaAnimation the ones under Animations[0] (bakeHitDelta / bakeDeltaClip).
func (c *a3Clip) groups(delta bool) []a3TrackGroup {
	if delta && len(c.Tree.TrackGroups) == 0 {
		var g []a3TrackGroup
		json.Unmarshal(c.Tree.Animations[0].TrackGroups, &g)
		return g
	}
	return c.Tree.TrackGroups
}

// ---- context

type a3Ctx struct {
	game, repo, scratch string
	st                  *store
	world               *a3World
	mu                  sync.Mutex
	clips               map[string]*a3Clip
	dbxText             map[string]string
	idx                 *a3Index
}

// clip loads (and caches) the exported JSON of the animation with this game path (no extension), e.g. Characters/Animations/BSet_Rif/3P/SprintForward.
func (c *a3Ctx) clip(path string) (*a3Clip, error) {
	key := strings.ToLower(path)
	c.mu.Lock()
	if cl, ok := c.clips[key]; ok {
		c.mu.Unlock()
		return cl, nil
	}
	c.mu.Unlock()
	e := c.st.info(path + ".res")
	if e == nil || !animContains(animGr2Types, e.Type) {
		return nil, fmt.Errorf("animation %s not in the archives", path)
	}
	data, err := c.st.read(e.Name)
	if err != nil {
		return nil, err
	}
	res := animProcessGr2(c.scratch, e.Name, e.Type, data)
	if res.err != "" {
		return nil, fmt.Errorf("%s: %s", path, res.err)
	}
	file := filepath.Join(c.scratch, filepath.FromSlash(res.output))
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	os.Remove(file)
	cl := &a3Clip{bytes: len(b), sha: a3Sha(b)}
	if err := json.Unmarshal(b, cl); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.mu.Lock()
	c.clips[key] = cl
	c.mu.Unlock()
	return cl, nil
}

// hasClip is fs.existsSync of the exported clip file.
func (c *a3Ctx) hasClip(path string) bool {
	e := c.st.info(path + ".res")
	return e != nil && animContains(animGr2Types, e.Type)
}

// raw reads a game file (aim animations: the export's raw/ file).
func (c *a3Ctx) raw(path string) ([]byte, bool) {
	e := c.st.info(path)
	if e == nil {
		return nil, false
	}
	b, err := c.st.read(e.Name)
	if err != nil {
		return nil, false
	}
	return b, true
}

// dbxJSON is the text of dbx/<name>.dbx.json of the step-1 export (name = game path of the dbx without extension), "" when absent.
func (c *a3Ctx) dbxJSON(name string) string {
	key := strings.ToLower(name)
	c.mu.Lock()
	if s, ok := c.dbxText[key]; ok {
		c.mu.Unlock()
		return s
	}
	c.mu.Unlock()
	text := ""
	if e := c.st.info(name + ".dbx"); e != nil {
		if data, err := c.st.read(e.Name); err == nil {
			if root, err := dbx.Parse(data); err == nil {
				text = string(dbx.AppendJSON(nil, root, e.Name, e.Archive))
			}
		}
	}
	c.mu.Lock()
	c.dbxText[key] = text
	c.mu.Unlock()
	return text
}

// ---- the bake (bakeClip, sampleCurve of build-locomotion-pack.js)

func a3SliceClamp(a []float64, from, to int) []float64 {
	if from < 0 {
		from = 0
	}
	if to > len(a) {
		to = len(a)
	}
	if from >= to {
		return nil
	}
	return append([]float64(nil), a[from:to]...)
}

func a3Sample(cv *a3Curve, t float64, fallback []float64) []float64 {
	d := &cv.CurveData
	size, knots, controls := d.Dimension, d.Knots, d.Controls
	if d.Format == "DaIdentity" || len(controls) == 0 {
		return fallback
	}
	if len(knots) == 0 {
		return a3SliceClamp(controls, 0, size)
	}
	count, degree := len(knots), d.Degree
	span := count - 1
	for k := 0; k < count; k++ {
		if t <= knots[k] {
			span = k
			break
		}
	}
	if count == 1 || degree == 0 {
		return a3SliceClamp(controls, span*size, (span+1)*size)
	}
	knot := func(i int) float64 {
		i--
		if i > count-1 {
			i = count - 1
		}
		if i < 0 {
			i = 0
		}
		return knots[i]
	}
	control := func(i int) []float64 {
		if i > count-1 {
			i = count - 1
		}
		if i < 0 {
			i = 0
		}
		return a3SliceClamp(controls, i*size, (i+1)*size)
	}
	points := make([][]float64, degree+1)
	for j := 0; j <= degree; j++ {
		points[j] = control(span - degree + j)
	}
	for r := 1; r <= degree; r++ {
		for j := degree; j >= r; j-- {
			index := span - degree + j
			low, high := knot(index), knot(index+degree-r+1)
			alpha := 1.0
			if high > low {
				alpha = (t - low) / (high - low)
			}
			prev, cur := points[j-1], points[j]
			out := make([]float64, len(prev))
			for i, a := range prev {
				out[i] = a + float64((cur[i]-a)*alpha)
			}
			points[j] = out
		}
	}
	return points[degree]
}

func a3Normalised(v []float64) []float64 {
	s := 0.0
	for _, x := range v {
		s += float64(x * x)
	}
	l := math.Sqrt(s)
	if l == 0 {
		l = 1.0
	}
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = x / l
	}
	return out
}

// a3Tracks keeps the insertion order of the bone tracks (the bin offsets follow it).
type a3Tracks struct {
	order []int
	m     map[int][]float64
}

func newA3Tracks() *a3Tracks { return &a3Tracks{m: map[int][]float64{}} }
func (t *a3Tracks) has(b int) bool {
	_, ok := t.m[b]
	return ok
}
func (t *a3Tracks) set(b int, v []float64) {
	if _, ok := t.m[b]; !ok {
		t.order = append(t.order, b)
	}
	t.m[b] = v
}
func (t *a3Tracks) sortedKeys() []int {
	k := append([]int(nil), t.order...)
	sort.Ints(k)
	return k
}

type a3Baked struct {
	duration float64
	frames   int
	tracks   *a3Tracks
	loopT    []float64
}

func a3Round(x float64) float64 { // Math.round
	f := math.Floor(x)
	if x-f >= 0.5 {
		return f + 1
	}
	return f
}

type a3BakeOpts struct {
	stripRoot bool
	only      map[int]bool
	delta     bool // tracks under Animations[0] (DeltaAnimation)
}

// a3Bake is bakeClip(json, bones, { stripRoot, only }); rest poses come from `bones`.
func a3Bake(cl *a3Clip, bones []a3Bone, o a3BakeOpts) (*a3Baked, error) {
	if len(cl.Tree.Animations) == 0 {
		return nil, fmt.Errorf("clip without Animations")
	}
	duration := cl.Tree.Animations[0].Duration
	frames := int(math.Max(2, a3Round(duration*a3BakeFPS)+1))
	byName := map[string]int{}
	for i := len(bones) - 1; i >= 0; i-- {
		byName[bones[i].Name] = i // the first one wins (new Map(...) keeps the last: names are unique)
	}
	groups := cl.groups(o.delta)
	if len(groups) == 0 {
		return nil, fmt.Errorf("clip without TrackGroups")
	}
	tracks := newA3Tracks()
	for _, track := range groups[0].TransformTracks {
		number, ok := byName[track.Name]
		if !ok || tracks.has(number) || (o.only != nil && !o.only[number]) {
			continue
		}
		rest := bones[number]
		values := make([]float64, 0, frames*a3Stride)
		var previous []float64
		for frame := 0; frame < frames; frame++ {
			t := float64(duration*float64(frame)) / float64(frames-1)
			var position []float64
			if o.stripRoot && track.Name == "grannyRootBone" {
				position = append([]float64(nil), rest.Position...)
			} else {
				position = a3Sample(&track.PositionCurve, t, rest.Position)
			}
			orientation := a3Normalised(a3Sample(&track.OrientationCurve, t, rest.Orientation))
			if previous != nil {
				dot := 0.0
				for i, a := range previous {
					dot += float64(a * orientation[i])
				}
				if dot < 0 {
					for i := range orientation {
						orientation[i] = -orientation[i]
					}
				}
			}
			previous = orientation
			values = append(values, position...)
			values = append(values, orientation...)
		}
		tracks.set(number, values)
	}
	loop := []float64{0, 0, 0}
	if lt := groups[0].LoopTranslation; lt != nil {
		loop = *lt
	}
	return &a3Baked{duration: duration, frames: frames, tracks: tracks, loopT: loop}, nil
}

// a3BakeDelta is bakeHitDelta / bakeDeltaClip (identical bodies): additive deltas against zero, hemisphere w >= 0, tracks that never move dropped.
func a3BakeDelta(cl *a3Clip, bones []a3Bone) (*a3Baked, error) {
	zero := make([]a3Bone, len(bones))
	for i, b := range bones {
		zero[i] = a3Bone{Name: b.Name, Position: []float64{0, 0, 0}, Orientation: []float64{0, 0, 0, 1}}
	}
	baked, err := a3Bake(cl, zero, a3BakeOpts{delta: true})
	if err != nil {
		return nil, err
	}
	tracks := newA3Tracks()
	for _, bone := range baked.tracks.order {
		v := baked.tracks.m[bone]
		out := make([]float64, 0, len(v))
		moves := 0.0
		for f := 0; f < baked.frames; f++ {
			o := f * a3Stride
			d := []float64{v[o+3], v[o+4], v[o+5], v[o+6]}
			if d[3] < 0 {
				for i := range d {
					d[i] = -d[i]
				}
			}
			moves = math.Max(moves, math.Max(math.Abs(d[0]), math.Max(math.Abs(d[1]), math.Abs(d[2]))))
			for _, x := range v[o : o+3] {
				moves = math.Max(moves, math.Abs(x)*10)
			}
			out = append(out, v[o], v[o+1], v[o+2])
			out = append(out, d...)
		}
		if moves > 1e-4 {
			tracks.set(bone, out)
		}
	}
	return &a3Baked{duration: baked.duration, frames: baked.frames, tracks: tracks, loopT: []float64{0, 0, 0}}, nil
}

// ---- pack writer

type a3Input struct {
	key, path string
	bytes     int
	sha       string
}

type a3Anim struct {
	name       string
	duration   float64
	frames     int
	tracks     map[int]int // bone -> float offset
	loopT      []float64
	rootTravel []float64 // optional
}

type a3PackBuilder struct {
	floats []float64
	anims  []*a3Anim
	idx    map[string]int
	inputs []a3Input
	iidx   map[string]int
}

func newA3Pack() *a3PackBuilder {
	return &a3PackBuilder{idx: map[string]int{}, iidx: map[string]int{}}
}

func (p *a3PackBuilder) input(in a3Input) {
	if i, ok := p.iidx[in.key]; ok {
		p.inputs[i] = in
		return
	}
	p.iidx[in.key] = len(p.inputs)
	p.inputs = append(p.inputs, in)
}

// put appends the bone tracks to the float store in the order `bones` gives and registers the animation.
func (p *a3PackBuilder) put(name string, b *a3Baked, bones []int, loopT []float64, rootTravel []float64) {
	a := &a3Anim{name: name, duration: b.duration, frames: b.frames, tracks: map[int]int{}, loopT: loopT, rootTravel: rootTravel}
	for _, bone := range bones {
		a.tracks[bone] = len(p.floats)
		p.floats = append(p.floats, b.tracks.m[bone]...)
	}
	p.add(a)
}

func (p *a3PackBuilder) add(a *a3Anim) {
	if i, ok := p.idx[a.name]; ok {
		p.anims[i] = a
		return
	}
	p.idx[a.name] = len(p.anims)
	p.anims = append(p.anims, a)
}

// putRaw registers an animation whose float rows are given per bone (aim grids), in the given bone order.
func (p *a3PackBuilder) putGrid(name string, frames int, bones []int, rows map[int][]float64) {
	a := &a3Anim{name: name, duration: float64(frames-1) / a3BakeFPS, frames: frames, tracks: map[int]int{}, loopT: []float64{0, 0, 0}}
	for _, bone := range bones {
		a.tracks[bone] = len(p.floats)
		p.floats = append(p.floats, rows[bone]...)
	}
	p.add(a)
}

func a3Floats(v []float64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = a3Num(x)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func (p *a3PackBuilder) bin() []byte {
	b := make([]byte, len(p.floats)*4)
	for i, v := range p.floats {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(float32(v)))
	}
	return b
}

// jsonText is JSON.stringify({ version, [weapon], bake_fps, stride, [inputs], animations }) + "\n".
func (p *a3PackBuilder) jsonText(weapon string, withInputs bool) []byte {
	var b strings.Builder
	b.WriteString(`{"version":1,`)
	if weapon != "" {
		b.WriteString(`"weapon":` + a3Str(weapon) + ",")
	}
	b.WriteString(`"bake_fps":30,"stride":7,`)
	if withInputs {
		b.WriteString(`"inputs":{`)
		for i, in := range p.inputs {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(a3Str(in.key) + `:{"path":` + a3Str(in.path) + `,"bytes":` + strconv.Itoa(in.bytes) + `,"sha256":"` + in.sha + `"}`)
		}
		b.WriteString("},")
	}
	b.WriteString(`"animations":{`)
	for i, a := range p.anims {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(a3Str(a.name) + `:{"duration":` + a3Num(a.duration) + `,"frames":` + strconv.Itoa(a.frames) + `,"tracks":{`)
		keys := make([]int, 0, len(a.tracks))
		for k := range a.tracks {
			keys = append(keys, k)
		}
		sort.Ints(keys) // JS: integer-like keys come out ascending
		for j, k := range keys {
			if j > 0 {
				b.WriteByte(',')
			}
			b.WriteString(`"` + strconv.Itoa(k) + `":` + strconv.Itoa(a.tracks[k]))
		}
		b.WriteString(`},"loop_translation":` + a3Floats(a.loopT))
		if a.rootTravel != nil {
			b.WriteString(`,"root_travel":` + a3Floats(a.rootTravel))
		}
		b.WriteByte('}')
	}
	b.WriteString("}}\n")
	return []byte(b.String())
}

// ---- outputs

type a3File struct {
	rel  string // below common/
	data []byte
}

func a3FilesTable(files []a3File) string {
	var rows []string
	for _, f := range files {
		rows = append(rows, fmt.Sprintf("| `%s` | %d | `%s` |", f.rel, len(f.data), a3Sha(f.data)))
	}
	return strings.Join(rows, "\n")
}

func a3InputRows(ins ...[]a3Input) string {
	var rows []string
	for _, list := range ins {
		for _, in := range list {
			rows = append(rows, fmt.Sprintf("| %s | `%s` | %d | `%s` |", in.key, in.path, in.bytes, in.sha))
		}
	}
	return strings.Join(rows, "\n")
}

func (c *a3Ctx) exportInput(key, rel string, cl *a3Clip) a3Input {
	return a3Input{key: key, path: "arica/full_export/" + rel + ".json", bytes: cl.bytes, sha: cl.sha}
}

var a3SoldiersPath = "data/arica/world/soldiers.json"

func (c *a3Ctx) soldiersInput() a3Input {
	return a3Input{key: "soldiers.json (skeleton)", path: a3SoldiersPath, bytes: c.world.bytes, sha: c.world.sha}
}

// ---- command

type a3Part struct {
	name  string
	build func(c *a3Ctx) ([]a3File, error)
}

var a3Parts = []a3Part{
	{"locomotion", a3Locomotion},
	{"death-3p", a3Death},
	{"ladder-3p", a3Ladder},
	{"melee-3p", a3Melee},
	{"parachute-3p", a3Parachute},
	{"weapon-3p", a3WeaponPart},
	{"handitems-3p", a3HandItemsPart},
}

func a3NewCtx(game, mapName, world, repo string) (*a3Ctx, error) {
	m, err := loadMap(game, mapName)
	if err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp("", "bc2-anim3p-*")
	if err != nil {
		return nil, err
	}
	st, err := openStore(game, scratch, m)
	if err != nil {
		return nil, err
	}
	w, err := a3LoadWorld(world)
	if err != nil {
		return nil, err
	}
	return &a3Ctx{game: game, repo: repo, scratch: scratch, st: st, world: w, clips: map[string]*a3Clip{}, dbxText: map[string]string{}}, nil
}

func a3Select(only string) ([]a3Part, error) {
	if only == "" {
		return a3Parts, nil
	}
	var sel []a3Part
	for _, n := range strings.Split(only, ",") {
		n = strings.TrimSpace(n)
		found := false
		for _, p := range a3Parts {
			if p.name == n {
				sel = append(sel, p)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown anim3p part %q", n)
		}
	}
	return sel, nil
}

// runAnim3p writes the packs below <out>/common.
func runAnim3p(game, mapName, out, world, repo, only string) error {
	sel, err := a3Select(only)
	if err != nil {
		return err
	}
	c, err := a3NewCtx(game, mapName, world, repo)
	if err != nil {
		return err
	}
	defer os.RemoveAll(c.scratch)
	failed := 0
	for _, p := range sel {
		t0 := time.Now()
		files, err := p.build(c)
		if err != nil {
			fmt.Printf("anim3p %-13s FAILED %v\n", p.name, err)
			failed++
			continue
		}
		total := 0
		for _, f := range files {
			path := filepath.Join(out, "common", filepath.FromSlash(f.rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, f.data, 0o644); err != nil {
				return err
			}
			total += len(f.data)
		}
		fmt.Printf("anim3p %-13s %d files, %d bytes, %.1fs\n", p.name, len(files), total, time.Since(t0).Seconds())
	}
	if failed > 0 {
		return fmt.Errorf("%d part(s) failed", failed)
	}
	return nil
}

// ---- locomotion (build-locomotion-pack.js)

type a3NamedClip struct {
	name, stem string
	set        string
	delta      bool
}

var a3LocoClips = [][2]string{
	{"Rif/sprint", "SprintForward"},
	{"Rif/jump_start", "StandJump"}, {"Rif/jump_loop", "StandJumpLoop"}, {"Rif/jump_land", "StandJumpLand"},
	{"Rif/runjump_start", "RunJumpForward"}, {"Rif/runjump_loop", "RunJumpForwardLoop"}, {"Rif/runjump_land", "RunJumpForwardLand"},
	{"Rif/runjump_back_start", "RunJumpBackward"}, {"Rif/runjump_back_loop", "RunJumpBackwardLoop"}, {"Rif/runjump_back_land", "RunJumpBackwardLand"},
	{"Rif/runjump_left_start", "RunJumpLeft"}, {"Rif/runjump_left_loop", "RunJumpLeftLoop"}, {"Rif/runjump_left_land", "RunJumpLeftLand"},
	{"Rif/runjump_right_start", "RunJumpRight"}, {"Rif/runjump_right_loop", "RunJumpRightLoop"}, {"Rif/runjump_right_land", "RunJumpRightLand"},
	{"Rif/skydive", "Skydive"}, {"Rif/skydive_fwd", "SkydiveForward"}, {"Rif/skydive_back", "SkydiveBackward"}, {"Rif/skydive_left", "SkydiveLeft"}, {"Rif/skydive_right", "SkydiveRight"},
	{"Rif/revive_getup", "ReviveGetUp01"},
}

var a3HitClips = [][2]string{
	{"Rif/hit_fl", "HitReactionFrontLeft"}, {"Rif/hit_fr", "HitReactionFrontRight"}, {"Rif/hit_l", "HitReactionLeft"}, {"Rif/hit_r", "HitReactionRight"}, {"Rif/hit_b", "HitReactionBack"},
}

var a3AirRe = regexp.MustCompile(`^[A-Za-z]+/(jump_|runjump_|skydive)`)
var a3AirSrcRe = regexp.MustCompile(`^Rif/(sprint|jump_|runjump_|skydive)`)

func a3IsAir(name string) bool { return a3AirRe.MatchString(name) }

func a3SetDir(set string) string { return "Characters/Animations/BSet_" + set + "/3P" }

var a3Sets = []string{"Rif", "Hg", "AT", "Hgr"}

type a3SetPack struct {
	pack  string
	clips []a3NamedClip
}

var a3StopStates = [][2]string{
	{"stop_walk", "WalkToStand"}, {"stop_walk_switch", "WalkToStand_switch"}, {"stop_run", "RunToStand"}, {"stop_run_switch", "RunToStand_switch"}, {"stop_sprint", "SprintToStand"}, {"stop_sprint_switch", "SprintToStand_switch"},
	{"stop_walk_back", "WalkToStandBackward"}, {"stop_walk_back_switch", "WalkToStandBackward_switch"},
	{"stop_shuffle", "ShuffleToCrouch"}, {"stop_shuffle_switch", "ShuffleToCrouch_switch"}, {"stop_sneak", "SneakToCrouch"}, {"stop_sneak_switch", "SneakToCrouch_switch"},
	{"trans_stand_crouch", "T_StandToCrouch"}, {"trans_crouch_stand", "T_CrouchToStand"},
}
var a3SneakStates = [][2]string{{"sneak", "SneakForward"}, {"sneak_back", "SneakBackward"}, {"sneak_left", "SneakLeft1"}, {"sneak_right", "SneakRight1"}, {"sneak_left2", "SneakLeft2"}, {"sneak_right2", "SneakRight2"}}
var a3SlopeStates = [][2]string{
	{"run_slope_up", "RunForwardSlopeUp"}, {"run_slope_down", "RunForwardSlopeDown"}, {"sprint_slope_up", "SprintForwardSlopeUp"}, {"sprint_slope_down", "SprintForwardSlopeDown"},
	{"sneak_slope_up", "SneakForwardSlopeUp"}, {"sneak_slope_down", "SneakForwardSlopeDown"},
}
var a3LayerStates = [][2]string{{"run_bob", "DeltaRunForward"}, {"fidget_1", "StandIdle1"}, {"fidget_2", "StandIdle2"}, {"fidget_3", "StandIdle3"}}

var a3OwnedRe = regexp.MustCompile(`"ref":"characters/animations/bset_([a-z]+)/3p/([^/"]+)/`)

// owns is ownedStems(set) / owns(): the stems the set's own tree lists under its own bset_<set> (Rif owns everything).
func (c *a3Ctx) owns(set, stem string) bool {
	if set == "Rif" {
		return true
	}
	text := c.dbxJSON("Characters/AnimTree/SoldierAnimTree3p" + set)
	for _, m := range a3OwnedRe.FindAllStringSubmatch(text, -1) {
		if m[1] == strings.ToLower(set) && m[2] == strings.ToLower(stem) {
			return true
		}
	}
	return false
}

func a3Join(v []int) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ",")
}

func a3Locomotion(c *a3Ctx) ([]a3File, error) {
	w := c.world
	runBones := a3Join(w.runBones)
	checkBones := func(tag string, b *a3Baked) error {
		k := b.tracks.sortedKeys()
		if a3Join(k) != runBones {
			return fmt.Errorf("%s animates other bones than the run clip", tag)
		}
		return nil
	}
	main := newA3Pack()
	main.input(c.soldiersInput())
	var mainRows []a3Input
	mainRows = append(mainRows, main.inputs[0])
	// main pack: CLIPS
	for _, nc := range a3LocoClips {
		rel := a3SetDir("Rif") + "/" + nc[1]
		cl, err := c.clip(rel)
		if err != nil {
			return nil, err
		}
		in := c.exportInput(nc[1], "anim/"+rel, cl)
		main.input(in)
		filtered := nc[0] == "Rif/revive_getup"
		var only map[int]bool
		if filtered {
			only = w.runSet
		}
		baked, err := a3Bake(cl, w.bones, a3BakeOpts{stripRoot: a3IsAir(nc[0]), only: only})
		if err != nil {
			return nil, err
		}
		if err := checkBones(nc[1], baked); err != nil {
			return nil, err
		}
		if filtered {
			main.put(nc[0], baked, baked.tracks.order, []float64{0, 0, 0}, baked.loopT)
		} else {
			main.put(nc[0], baked, baked.tracks.order, baked.loopT, nil)
		}
	}
	for _, nc := range a3HitClips {
		rel := a3SetDir("Rif") + "/" + nc[1]
		cl, err := c.clip(rel)
		if err != nil {
			return nil, err
		}
		main.input(c.exportInput(nc[1], "anim/"+rel, cl))
		baked, err := a3BakeDelta(cl, w.bones)
		if err != nil {
			return nil, err
		}
		for _, b := range baked.tracks.order {
			if !w.runSet[b] {
				return nil, fmt.Errorf("%s animates a bone the run clip does not", nc[1])
			}
		}
		main.put(nc[0], baked, baked.tracks.order, []float64{0, 0, 0}, nil)
	}
	type group struct {
		prefix string
		packs  []string
		list   []a3NamedClip
		pack   func(nc a3NamedClip) string
		bake   func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error)
	}
	var groups []group
	// turn
	{
		var list []a3NamedClip
		var packs []string
		for _, set := range a3Sets {
			for _, pose := range []string{"Stand", "Crouch"} {
				packs = append(packs, "loco-turn-"+strings.ToLower(set)+"-"+strings.ToLower(pose))
				for _, side := range []string{"Left", "Right"} {
					for _, sx := range [][2]string{{"", "90"}, {"45", "45"}} {
						list = append(list, a3NamedClip{name: set + "/turn_" + strings.ToLower(pose) + "_" + strings.ToLower(side) + sx[1], stem: pose + "Turn" + side + sx[0], set: set})
					}
				}
			}
		}
		groups = append(groups, group{"turn", packs, list,
			func(nc a3NamedClip) string { // turnPackOf
				st := strings.Split(nc.name, "/")
				return "loco-turn-" + strings.ToLower(nc.set) + "-" + strings.Split(st[1], "_")[1]
			},
			func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error) {
				b, err := a3Bake(cl, w.bones, a3BakeOpts{})
				return b, []float64{0, 0, 0}, err
			}})
	}
	mk := func(prefix string, states [][2]string, bake func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error)) group {
		var list []a3NamedClip
		var packs []string
		for _, set := range a3Sets {
			packs = append(packs, "loco-"+prefix+"-"+strings.ToLower(set))
			for _, st := range states {
				list = append(list, a3NamedClip{name: set + "/" + st[0], stem: st[1], set: set, delta: st[0] == "run_bob"})
			}
		}
		return group{prefix, packs, list, func(nc a3NamedClip) string { return "loco-" + prefix + "-" + strings.ToLower(nc.set) }, bake}
	}
	groups = append(groups, mk("stop", a3StopStates, func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error) {
		b, err := a3Bake(cl, w.bones, a3BakeOpts{stripRoot: strings.Contains(nc.name, "/trans_")})
		return b, []float64{0, 0, 0}, err
	}))
	groups = append(groups, mk("sneak", a3SneakStates, func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error) {
		b, err := a3Bake(cl, w.bones, a3BakeOpts{})
		if err != nil {
			return nil, nil, err
		}
		return b, b.loopT, nil
	}))
	{ // air packs: the Rif CLIPS of sprint / jumps / free fall for Hg, AT, Hgr
		var list []a3NamedClip
		var packs []string
		for _, set := range []string{"Hg", "AT", "Hgr"} {
			packs = append(packs, "loco-air-"+strings.ToLower(set))
			for _, nc := range a3LocoClips {
				if a3AirSrcRe.MatchString(nc[0]) {
					list = append(list, a3NamedClip{name: set + "/" + nc[0][4:], stem: nc[1], set: set})
				}
			}
		}
		groups = append(groups, group{"air", packs, list, func(nc a3NamedClip) string { return "loco-air-" + strings.ToLower(nc.set) },
			func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error) {
				b, err := a3Bake(cl, w.bones, a3BakeOpts{stripRoot: a3IsAir(nc.name)})
				if err != nil {
					return nil, nil, err
				}
				return b, b.loopT, nil
			}})
	}
	groups = append(groups, mk("slope", a3SlopeStates, func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error) {
		b, err := a3Bake(cl, w.bones, a3BakeOpts{})
		if err != nil {
			return nil, nil, err
		}
		return b, b.loopT, nil
	}))
	groups = append(groups, mk("layer", a3LayerStates, func(nc a3NamedClip, cl *a3Clip) (*a3Baked, []float64, error) {
		var b *a3Baked
		var err error
		if nc.delta {
			b, err = a3BakeDelta(cl, w.bones)
			if err == nil {
				for _, bone := range b.tracks.order {
					if !w.runSet[bone] {
						return nil, nil, fmt.Errorf("%s/%s: unexpected bone set", nc.set, nc.stem)
					}
				}
			}
		} else {
			b, err = a3Bake(cl, w.bones, a3BakeOpts{only: w.runSet})
			if err == nil {
				err = checkBones(nc.set+"/"+nc.stem, b)
			}
		}
		return b, []float64{0, 0, 0}, err
	}))
	// the order the JS provenance lists the packs: turn, stop, sneak, air, slope, layer (same as groups)
	type outPack struct {
		name string
		p    *a3PackBuilder
	}
	var packsOut []outPack
	var otherRows []a3Input
	for _, g := range groups {
		byPack := map[string]*a3PackBuilder{}
		for _, name := range g.packs {
			byPack[name] = newA3Pack()
		}
		for _, nc := range g.list {
			if !c.owns(nc.set, nc.stem) {
				continue
			}
			rel := a3SetDir(nc.set) + "/" + nc.stem
			cl, err := c.clip(rel)
			if err != nil {
				return nil, err
			}
			pack := byPack[g.pack(nc)]
			in := c.exportInput(nc.set+"/"+nc.stem, "anim/"+rel, cl)
			pack.input(in)
			otherRows = append(otherRows, in)
			baked, loop, err := g.bake(nc, cl)
			if err != nil {
				return nil, err
			}
			if g.prefix == "turn" || g.prefix == "stop" || g.prefix == "sneak" || g.prefix == "air" || g.prefix == "slope" {
				if err := checkBones(nc.set+"/"+nc.stem, baked); err != nil {
					return nil, err
				}
			}
			pack.put(nc.name, baked, baked.tracks.order, loop, nil)
		}
		for _, name := range g.packs {
			packsOut = append(packsOut, outPack{name, byPack[name]})
		}
	}
	var files []a3File
	mainJSON, mainBin := main.jsonText("", true), main.bin()
	if len(mainBin) > a3MaxBytes || len(mainJSON) > a3MaxBytes {
		return nil, fmt.Errorf("output over 1 MiB")
	}
	files = append(files, a3File{"locomotion.json", mainJSON}, a3File{"locomotion.bin", mainBin})
	for _, op := range packsOut {
		j, b := op.p.jsonText("", true), op.p.bin()
		if len(b) > a3MaxBytes || len(j) > a3MaxBytes {
			return nil, fmt.Errorf("%s: output over 1 MiB", op.name)
		}
		files = append(files, a3File{op.name + ".json", j}, a3File{op.name + ".bin", b})
	}
	prov := "# Provenance: locomotion pack (A2)\n\nDerived. Built by `bc2export anim3p --only locomotion` (deterministic, no timestamps): the original 3P clips of the Rif, Hg, AT and Hgr sets baked at 30 fps\n" +
		". Bone order and rest pose from soldiers.json.\n\n" +
		"| Input | Path | Bytes | sha256 |\n|---|---|---|---|\n" + a3InputRows(main.inputs, otherRows) + "\n\n| Output | Bytes | sha256 |\n|---|---|---|\n" + a3FilesTable(files) + "\n"
	files = append(files, a3File{"PROVENANCE-locomotion.md", []byte(prov)})
	_ = mainRows
	return files, nil
}

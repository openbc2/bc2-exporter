package main

// `bc2export audio`: the audio packs (the former Node builders build-*-audio.js) straight from the game archives.
//
// Adding a pack: a new file audio<name>.go with `func init() { registerAudioPack(audioPack{name: "<name>", build: ...}) }`;
// audio.go is not edited. The pieces a pack uses:
//   a.prepare(pins)         decode + Opus-encode source WAVs (apin = path below sound/wav/), parallel
//   a.dbxFile(name)         the dbx/<name>.json bytes of the export + parsed tree; newDbxView / sdFields / sdNum / sdRefOf / sdRefList / sdText read it
//   om(...) / jsStringify   JSON.stringify(v, null, indent) of ordered maps, for manifest.json
//   audioDir(pack)          the pack folder (audioPack.dir, default common/<pack>-audio; "<map>" = map id); a.out / a.mapID: data root, map; sha256Hex, opusOf, round4, wavSeconds, bt, audioEnc, audioProvRegen
// The source WAVs are decoded in memory with the sound step's code (bytes as writeWav writes them). EA-XAS decodes with
// integer math, so those sources are pinned by bytes + sha256; EALayer3 decodes with float math (go-mp3) and may differ by one
// LSB between machines, so those are pinned by channels + rate + sample frames and their sha256 is printed in PROVENANCE as
// "measured on this machine". The dbx values come from dbx.AppendJSON of the archive entry (the bytes of the export's
// dbx/*.dbx.json). The Opus encoding is internal/opusenc. Writes <out>/common/<pack>/... and each pack's PROVENANCE file.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"bc2export/internal/dbx"
	"bc2export/internal/glb"
	"bc2export/internal/opusenc"
)

// audioEnc is the encoder phrase of every PROVENANCE text.
const audioEnc = "libopus 1.6.1 (bc2export, opus-go) 96k"

// audioProvRegen is the "Regenerate" sentence of a pack's PROVENANCE text (§ is a backtick, see bt).
func audioProvRegen(pack string) string {
	return "Regenerate: §bc2export audio --only " + pack + "§ (bc2-exporter)."
}

type audioFile struct {
	rel  string // below the data root, slash form: common/<pack>/<name>
	data []byte
}

type audioPack struct {
	name  string
	build func(a *audioCtx) ([]audioFile, error)
	// dir is the pack folder below the data root; "<map>" stands for the map id (arica, oasis) of the run. Default common/<name>-audio.
	dir string
	// srcOf names the source WAV (rel below sound/wav/) of an output file when the pack's manifest.json does not list "source"
	// fields (check-audio's source-dependent criteria); optional.
	srcOf func(file string) string
	// extra lists the files of the pack that live outside common/<pack>-audio/ (relative to the data root)
	extra []string
}

var audioPacks []audioPack

// registerAudioPack is called from the init of the pack's own file.
func registerAudioPack(p audioPack) {
	if p.name == "" || p.build == nil {
		panic("registerAudioPack: name and build are required")
	}
	for _, q := range audioPacks {
		if q.name == p.name {
			panic("registerAudioPack: duplicate pack " + p.name)
		}
	}
	audioPacks = append(audioPacks, p)
}

// audioDir is the folder of a pack below the data root ("<map>" in a map pack's dir is not resolved here; see packDir).
func audioDir(pack string) string {
	for _, p := range audioPacks {
		if p.name == pack && p.dir != "" {
			return p.dir
		}
	}
	return "common/" + pack + "-audio"
}

// packDir is the folder of a pack for a run of the given map id.
func packDir(p audioPack, mapID string) string {
	return strings.ReplaceAll(audioDir(p.name), "<map>", mapID)
}

// mapIDOf is the data folder id (arica, oasis) of a level folder name.
func mapIDOf(folder string) string {
	for id, f := range mapAliases {
		if f == folder {
			return id
		}
	}
	return folder
}

// selectAudioPacks returns the packs of --only (all when empty), sorted by name.
func selectAudioPacks(only string) ([]audioPack, error) {
	all := append([]audioPack(nil), audioPacks...)
	sort.Slice(all, func(i, j int) bool { return all[i].name < all[j].name })
	if strings.TrimSpace(only) == "" {
		return all, nil
	}
	want := map[string]bool{}
	for _, n := range strings.Split(only, ",") {
		n = strings.TrimSpace(n)
		found := false
		for _, p := range all {
			found = found || p.name == n
		}
		if !found {
			return nil, fmt.Errorf("unknown audio pack %q", n)
		}
		want[n] = true
	}
	var out []audioPack
	for _, p := range all {
		if want[p.name] {
			out = append(out, p)
		}
	}
	return out, nil
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

var audioWavExt = regexp.MustCompile(`(?i)\.wav$`)

func opusOf(name string) string { return audioWavExt.ReplaceAllString(name, ".opus") }

// ---- context: the sound store, the WAV decoder and the dbx reader

type audioCtx struct {
	out   string // the --out data root
	mapID string // the map id of the data folders (arica, oasis)
	world string // the folder with sounds.json + sounds/ of the world-sounds pack (--world), read by the grenade pack only
	sc    *soundCtx
	mu    sync.Mutex
	tasks map[string]*sTask // lower-case wav path (sound/wav/...) -> task, planned on demand
}

func newAudioCtx(game, mapName, out string) (*audioCtx, error) {
	m, err := loadMap(game, mapName)
	if err != nil {
		return nil, err
	}
	store, err := openSoundStore(game, m.Order)
	if err != nil {
		return nil, err
	}
	extra, err := openSoundStore(game, m.SoundExtra)
	if err != nil {
		return nil, err
	}
	sc := &soundCtx{game: game, out: filepath.Join(os.TempDir(), "bc2export-audio-no-out"), m: m, store: store, extra: extra,
		fetcher: newSoundFetcher(store, extra), reached: map[string]bool{}, own: map[string]bool{}}
	return &audioCtx{out: out, mapID: mapIDOf(m.Name), sc: sc, tasks: map[string]*sTask{}}, nil
}

// ensure plans the sound tasks of the given sources (rel below sound/wav/) that are not planned yet. The plan reads only
// the matching Wave records, so it costs a fraction of the plan of the whole sound step.
func (a *audioCtx) ensure(rels []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	want := map[string]bool{}
	for _, r := range rels {
		k := strings.ToLower("sound/wav/" + r)
		if a.tasks[k] == nil {
			want[k] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	pre := map[*sArc]bool{} // the archives of the Wave records are inflated in parallel before the plan reads them
	for k := range want {
		for _, st := range []*sStore{a.sc.store, a.sc.extra} {
			if r := st.index[strings.TrimSuffix(k, ".wav")[len("sound/wav/"):]+".res"]; r != nil {
				pre[r.arc] = true
			}
		}
	}
	prefetchArcs(pre)
	a.sc.wantWav = want
	pl, err := a.sc.plan()
	a.sc.wantWav = nil
	if err != nil {
		return err
	}
	arcs := map[*sArc]bool{}
	for _, t := range pl.tasks {
		if t.wav != "" {
			a.tasks[strings.ToLower(t.wav)] = t
			for _, s := range t.segs {
				if sa := a.sc.store.arcs[s.where]; sa != nil {
					arcs[sa] = true
				} else if sa := a.sc.extra.arcs[s.where]; sa != nil {
					arcs[sa] = true
				}
			}
		}
	}
	prefetchArcs(arcs)
	return nil
}

// decodeWaveToWav is the WAV file of sound/wav/<rel> exactly as the sound step writes it, with its format.
func (a *audioCtx) decodeWaveToWav(rel string) ([]byte, waveInfo, error) {
	if err := a.ensure([]string{rel}); err != nil {
		return nil, waveInfo{}, err
	}
	a.mu.Lock()
	t := a.tasks[strings.ToLower("sound/wav/"+rel)]
	a.mu.Unlock()
	if t == nil {
		return nil, waveInfo{}, fmt.Errorf("source sound/wav/%s: no such sound in the archives", rel)
	}
	w, info, err := a.sc.decodeWaveToWav(t)
	if err != nil {
		return nil, waveInfo{}, fmt.Errorf("source %s: %v", rel, err)
	}
	return w, info, nil
}

// dbxFile is the dbx/<name>.json of the export for a partition ("Sound/.../X.dbx"): its bytes and the parsed tree.
func (a *audioCtx) dbxFile(name string) ([]byte, *sdDoc, error) {
	rec := a.sc.store.index[strings.ToLower(name)]
	if rec == nil {
		return nil, nil, fmt.Errorf("source dbx/%s.json: missing", name)
	}
	data, err := rec.read()
	if err != nil {
		return nil, nil, fmt.Errorf("source dbx/%s.json: %v", name, err)
	}
	root, err := dbx.Parse(data)
	if err != nil {
		return nil, nil, fmt.Errorf("source dbx/%s.json: %v", name, err)
	}
	js := pyFloat32Lists(dbx.AppendJSON(nil, root, rec.e.Name, rec.arc.rel))
	var doc sdDoc
	if err := json.Unmarshal(js, &doc); err != nil {
		return nil, nil, fmt.Errorf("source dbx/%s.json: %v", name, err)
	}
	return js, &doc, nil
}

// ---- WAV -> Opus with the pins

// apin names a source WAV: rel is below sound/wav/ (e.g. Sound/UI/x.wav). Nothing about its content is pinned: a source
// that is missing is an error, a source that differs from the owner's game (another build or language) is exported as it is.
type apin struct {
	rel string
}

type srcWav struct {
	pin  apin
	wav  []byte // the decoded WAV; nil from prepareOpus (its size and sha256 stay)
	info waveInfo
	opus []byte
	size int    // bytes of the decoded WAV
	sum  string // sha256 of the decoded WAV
}

func newSrcWav(p apin, w []byte, info waveInfo, op []byte) *srcWav {
	return &srcWav{pin: p, wav: w, info: info, opus: op, size: len(w), sum: sha256Hex(w)}
}

// measured is true for an EALayer3 source: its decode is float math (go-mp3) that may differ by an LSB between machines,
// so the PROVENANCE rows mark its sha256 as measured here; an EA-XAS decode is integer math, the same everywhere.
func (s *srcWav) measured() bool { return s.info.Codec != "EA-XAS" }

// srcBytes / srcSha are the sourceBytes / sourceSha256 of a manifest row: the size and sha256 of the decoded WAV of an
// EA-XAS source, 0 / "" for an EALayer3 one (not reproducible between machines, never listed).
func (s *srcWav) srcBytes() int {
	if s.measured() {
		return 0
	}
	return s.size
}

func (s *srcWav) srcSha() string {
	if s.measured() {
		return ""
	}
	return s.sha()
}

// sha is the sha256 of the decoded source WAV.
func (s *srcWav) sha() string { return s.sum }

// shaCell is the sha256 cell of a PROVENANCE row: the hash in backticks, marked when it was measured on this machine.
func (s *srcWav) shaCell() string {
	if s.measured() {
		return "`" + s.sha() + "` (measured on this machine)"
	}
	return "`" + s.sha() + "`"
}

// encodeWavDownmixed encodes a 16-bit PCM WAV of more than two channels (a 5.1 ambience bed, w102) as stereo with the matrix the world
// pack's stage 2 uses for the same beds (wsRematrix: swresample's default, centre and surround at -3 dB, LFE dropped, not normalised),
// so a bed keeps the level it had on the world pack's rows.
func encodeWavDownmixed(w []byte) ([]byte, error) {
	if len(w) < 12 || string(w[0:4]) != "RIFF" || string(w[8:12]) != "WAVE" {
		return nil, fmt.Errorf("downmix: not a RIFF WAVE")
	}
	rate, ch, bits := 0, 0, 0
	pos := 12
	for pos+8 <= len(w) {
		id := string(w[pos : pos+4])
		size := int(uint32(w[pos+4]) | uint32(w[pos+5])<<8 | uint32(w[pos+6])<<16 | uint32(w[pos+7])<<24)
		body := w[pos+8:]
		if size < len(body) {
			body = body[:size]
		}
		switch id {
		case "fmt ":
			if len(body) < 16 {
				return nil, fmt.Errorf("downmix: short fmt chunk")
			}
			ch = int(uint16(body[2]) | uint16(body[3])<<8)
			rate = int(uint32(body[4]) | uint32(body[5])<<8 | uint32(body[6])<<16 | uint32(body[7])<<24)
			bits = int(uint16(body[14]) | uint16(body[15])<<8)
		case "data":
			if bits != 16 || ch < 1 {
				return nil, fmt.Errorf("downmix: %d channels / %d bits (want PCM 16)", ch, bits)
			}
			n := len(body) / 2
			n -= n % ch
			pcm := make([]int16, n)
			for i := range pcm {
				pcm[i] = int16(uint16(body[2*i]) | uint16(body[2*i+1])<<8)
			}
			x, err := wsRematrix(pcm, ch, 2)
			if err != nil {
				return nil, err
			}
			q := make([]int16, len(x))
			for i, v := range x {
				t := math.Round(float64(v) * 32768)
				if t > 32767 {
					t = 32767
				} else if t < -32768 {
					t = -32768
				}
				q[i] = int16(t)
			}
			return opusenc.Encode(&opusenc.PCM{Rate: rate, Channels: 2, Samples: q}, opusenc.Options{})
		}
		pos += 8 + size + size&1
	}
	return nil, fmt.Errorf("downmix: no data chunk")
}

// prepare decodes and encodes every source, in parallel; the result keeps the order of pins.
func (a *audioCtx) prepare(pins []apin) ([]*srcWav, error) { return a.prepareSrc(pins, true) }

// prepareOpus is prepare for a pack that writes the Opus files only: the decoded WAVs are dropped as soon as each is encoded (their
// size and sha256 stay), so a pack of thousands of sources does not hold them all at once.
func (a *audioCtx) prepareOpus(pins []apin) ([]*srcWav, error) { return a.prepareSrc(pins, false) }

func (a *audioCtx) prepareSrc(pins []apin, keepWav bool) ([]*srcWav, error) {
	rels := make([]string, len(pins))
	for i, p := range pins {
		rels[i] = p.rel
	}
	if err := a.ensure(rels); err != nil {
		return nil, err
	}
	out := make([]*srcWav, len(pins))
	errs := make([]error, len(pins))
	var wg sync.WaitGroup
	var mu sync.Mutex
	next := 0
	for k := 0; k < runtime.NumCPU(); k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				mu.Lock()
				i := next
				next++
				mu.Unlock()
				if i >= len(pins) {
					return
				}
				p := pins[i]
				w, info, err := a.decodeWaveToWav(p.rel)
				var op []byte
				if err == nil {
					if info.Channels > 2 {
						op, err = encodeWavDownmixed(w)
					} else {
						op, err = opusenc.EncodeWAV(w, opusenc.Options{})
					}
				}
				out[i], errs[i] = newSrcWav(p, w, info, op), err
				if !keepWav {
					out[i].wav = nil
				}
			}
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}

// ---- run

func runAudio(game, mapName, out, only, world string) error {
	start := time.Now()
	packs, err := selectAudioPacks(only)
	if err != nil {
		return err
	}
	a, err := newAudioCtx(game, mapName, out)
	if err != nil {
		return err
	}
	a.world = world
	fmt.Printf("audio: archives open in %.1fs\n", time.Since(start).Seconds())
	for _, p := range packs {
		t0 := time.Now()
		files, err := p.build(a)
		if err != nil {
			return fmt.Errorf("%s: %w", p.name, err)
		}
		total := 0
		for _, f := range files {
			path := filepath.Join(out, filepath.FromSlash(f.rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, f.data, 0o644); err != nil {
				return err
			}
			total += len(f.data)
		}
		fmt.Printf("audio %-13s %3d files %9d bytes  %.1fs\n", p.name, len(files), total, time.Since(t0).Seconds())
	}
	fmt.Printf("audio: done in %.1fs\n", time.Since(start).Seconds())
	return nil
}

// ---- JS JSON.stringify(v, null, indent) for omap / []any / scalars

func jsStringify(v any, indent int) string {
	var b strings.Builder
	jsWrite(&b, v, strings.Repeat(" ", indent), "")
	return b.String()
}

func jsStr(s string) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(buf.String(), "\n")
}

func jsNum(f float64) string {
	if f == 0 {
		return "0"
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func jsWrite(b *strings.Builder, v any, unit, cur string) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case []string:
		jsWrite(b, anyStrings(x), unit, cur)
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case string:
		b.WriteString(jsStr(x))
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		b.WriteString(jsNum(x))
	case []any:
		if len(x) == 0 {
			b.WriteString("[]")
			return
		}
		in := cur + unit
		b.WriteString("[\n")
		for i, e := range x {
			b.WriteString(in)
			jsWrite(b, e, unit, in)
			if i < len(x)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(cur + "]")
	case *omap:
		if len(x.keys) == 0 {
			b.WriteString("{}")
			return
		}
		in := cur + unit
		b.WriteString("{\n")
		for i, k := range x.keys {
			b.WriteString(in + jsStr(k) + ": ")
			jsWrite(b, x.vals[i], unit, in)
			if i < len(x.keys)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(cur + "}")
	default:
		panic(fmt.Sprintf("jsWrite: %T", v))
	}
}

// bt turns the § placeholder of the Go raw strings into a backtick.
func bt(s string) string { return strings.ReplaceAll(s, "§", "`") }

// ---- dbx helpers (the instancesOf / fieldsOf / num of build-fx-data.js)

type dbxView struct {
	all []*sdNode
	by  map[string]*sdNode
}

func newDbxView(doc *sdDoc) *dbxView {
	v := &dbxView{by: map[string]*sdNode{}}
	seen := map[string]int{}
	for _, part := range doc.Tree {
		for _, n := range part.Children {
			if n.Tag != "instance" {
				continue
			}
			g := strings.ToLower(n.Attrs["guid"])
			if i, ok := seen[g]; ok { // a Map keeps the first position, the last value
				v.all[i] = n
			} else {
				seen[g] = len(v.all)
				v.all = append(v.all, n)
			}
			v.by[g] = n
		}
	}
	return v
}

func (v *dbxView) ofType(t string) []*sdNode {
	var out []*sdNode
	for _, n := range v.all {
		if n.Attrs["type"] == t {
			out = append(out, n)
		}
	}
	return out
}

func sdFields(n *sdNode) map[string]*sdNode {
	out := map[string]*sdNode{}
	if n == nil {
		return out
	}
	for _, c := range n.Children {
		if name, ok := c.Attrs["name"]; ok {
			out[name] = c
		}
	}
	return out
}

// sdNum is num(c): float32[0] if there is a float32 list, else int32[0]; ok is false for undefined.
func sdNum(c *sdNode) (float64, bool) {
	if c == nil {
		return 0, false
	}
	if c.Float32 != nil {
		if len(c.Float32) > 0 {
			if f, ok := c.Float32[0].(float64); ok {
				return f, true
			}
		}
		return 0, false
	}
	if len(c.Int32) > 0 {
		return float64(c.Int32[0]), true
	}
	return 0, false
}

// pyFloat32Lists rewrites the numbers of every "float32":[...] list of dbx.AppendJSON output the way the Python exporter's
// json.dumps wrote them (0 -> 0.0, 1e-05, ...): the dbx/*.dbx.json files of the export carry that spelling, AppendJSON's
// compact numbers are only numerically equal.
func pyFloat32Lists(js []byte) []byte {
	const key = `"float32":[`
	var out []byte
	for {
		i := bytes.Index(js, []byte(key))
		if i < 0 {
			return append(out, js...)
		}
		out = append(out, js[:i+len(key)]...)
		js = js[i+len(key):]
		end := bytes.IndexByte(js, ']')
		for k, tok := range bytes.Split(js[:end], []byte{','}) {
			if k > 0 {
				out = append(out, ',')
			}
			if len(tok) > 0 && tok[0] != '"' {
				if f, err := strconv.ParseFloat(string(tok), 64); err == nil {
					out = append(out, glb.PyFloat(f)...)
					continue
				}
			}
			out = append(out, tok...)
		}
		js = js[end:]
	}
}

// ---- more dbx helpers (refs between instances)

// sdRefOf is the ref attribute of a field node ("" when the field is missing or has none).
func sdRefOf(c *sdNode) string {
	if c == nil {
		return ""
	}
	return c.Attrs["ref"]
}

// sdRefList lists the refs of the children of a list field.
func sdRefList(c *sdNode) []string {
	var out []string
	if c == nil {
		return out
	}
	for _, x := range c.Children {
		if r := x.Attrs["ref"]; r != "" {
			out = append(out, r)
		}
	}
	return out
}

// sdText is the text of a field ("" when missing).
func sdText(c *sdNode) string {
	if c == nil || c.Text == nil {
		return ""
	}
	return *c.Text
}

// get is the instance of a guid ref (an error when it is not in the partition).
func (v *dbxView) get(ref string) (*sdNode, error) {
	n := v.by[strings.ToLower(ref)]
	if n == nil {
		return nil, fmt.Errorf("dbx ref %s not found", ref)
	}
	return n, nil
}

// anyStrings turns []string into the []any jsStringify takes.
func anyStrings(s []string) []any {
	out := make([]any, len(s))
	for i, x := range s {
		out[i] = x
	}
	return out
}

// prefetch inflates the given archives in parallel (a compressed archive is inflated on its first read, which is the
// bulk of the time of a pack; the sound plan and the segment fetches then find them ready).
func prefetchArcs(arcs map[*sArc]bool) {
	var wg sync.WaitGroup
	for sa := range arcs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sa.payload()
		}()
	}
	wg.Wait()
}


package main

// Step 8: Wave, ImpulseResponse and *_waveDataSns_N.res -> sound/wav/*.wav, sound/index.json, sound/links.json. A port of
// export_tools/export_sound.py (without the decode cache, the ffmpeg EA-XAS cross-check and verification.json). EA-XAS,
// stored PCM and impulse responses are reproduced exactly; the MPEG part of EALayer3 goes through go-mp3 (see sounddec.go).
// _status/sound.json is not written.

import (
	"embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed maps/*.txt
var soundListFiles embed.FS

// loadSoundUsed reads maps/<map>-sound-used.txt: the WAV paths the game really uses (lower-cased); nil when the map has no list.
func loadSoundUsed(mapName string) map[string]bool {
	return loadSoundList("maps/" + mapFolder(mapName) + "-sound-used.txt")
}

// sharedSoundList is the fallback for a map without a used list: the WAVs the game itself uses on Arica (weapons, gadgets,
// characters, VO; mostly shared between maps), joined in runSound with every WAV the level's DBX closure reaches.
const sharedSoundList = "maps/mp_006cq-sound-game.txt"

func loadSoundList(file string) map[string]bool {
	b, err := soundListFiles.ReadFile(file)
	if err != nil {
		return nil
	}
	used := map[string]bool{}
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			used[strings.ToLower(l)] = true
		}
	}
	return used
}

type sSeg struct {
	role, where, name string
	off, size         int // size < 0: the whole record
}

type sTask struct {
	gamePath, kind, archive string
	reachable               bool
	wav                     string
	segs                    []sSeg
	wave                    *sWaveHdr // nil for waveData streams without an owner
	meta                    *omap
	prio                    int
}

type sCopy struct {
	st  *sStore
	rec *sRec
}

type soundPlan struct {
	tasks    []*sTask
	sideRows []*omap
	parts    map[string]map[int]*sRec
	consumed map[string]string
}

type soundCtx struct {
	game, out string
	m         *mapDef
	store     *sStore
	extra     *sStore
	fetcher   *soundFetcher
	reached   map[string]bool
	own       map[string]bool
	wantWav   map[string]bool // plan only these task WAVs (lower case, sound/wav/...); nil: all
}

// soundDbx is wave_dbx: the Audio.WaveAsset / Audio.IrAsset fields of the matching partition, or nil.
type sdNode struct {
	Tag      string            `json:"tag"`
	Attrs    map[string]string `json:"attrs"`
	Children []*sdNode         `json:"children"`
	Text     *string           `json:"text"`
	Float32  []any             `json:"float32"`
	Count    *int              `json:"count"`
	BytesHex *string           `json:"bytes_hex"`
	Int32    []int64           `json:"int32"`
}

type sdDoc struct {
	Tree []*sdNode `json:"tree"`
}

func (c *soundCtx) dbxFile(partition string) string {
	return filepath.Join(c.out, "dbx", filepath.FromSlash(treeRel(partition)+".dbx.json"))
}

func (c *soundCtx) loadDbx(partition string) (*sdDoc, error) {
	b, err := os.ReadFile(c.dbxFile(partition))
	if err != nil {
		return nil, err
	}
	var d sdDoc
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("%s: %v", partition, err)
	}
	return &d, nil
}

func (c *soundCtx) waveDbx(gamePath string) any {
	base := gamePath
	if strings.HasSuffix(strings.ToLower(gamePath), ".res") {
		base = gamePath[:len(gamePath)-4]
	}
	doc, err := c.loadDbx(base)
	if err != nil || len(doc.Tree) == 0 {
		return nil
	}
	for _, inst := range doc.Tree[0].Children {
		typ := inst.Attrs["type"]
		if typ != "Audio.WaveAsset" && typ != "Audio.IrAsset" {
			continue
		}
		out := om("type", typ)
		for _, ch := range inst.Children {
			name, has := ch.Attrs["name"]
			if !has {
				continue
			}
			switch name {
			case "LengthInSeconds":
				if len(ch.Float32) > 0 {
					out.set("length_seconds", sdFloat(ch.Float32[0]))
				}
			case "IsStreaming", "Seekable", "IsOnDemand", "Normalize", "RemixToQuad":
				out.set(name, ch.BytesHex != nil && *ch.BytesHex == "01")
			case "Classification":
				if r, ok := ch.Attrs["ref"]; ok {
					out.set("classification", r)
				} else {
					out.set("classification", nil)
				}
			case "SourceFile":
				if ch.Text != nil {
					out.set("source_file", *ch.Text)
				} else {
					out.set("source_file", nil)
				}
			}
		}
		return out
	}
	return nil
}

// sdFloat is a float32 list value: a number (always a float) or the strings NaN / Inf.
func sdFloat(v any) any {
	if f, ok := v.(float64); ok {
		return f
	}
	return v
}

func lowerCaseFold(s string) string { return strings.ToLower(s) }

func (c *soundCtx) plan() (*soundPlan, error) {
	pl := &soundPlan{parts: map[string]map[int]*sRec{}, consumed: map[string]string{}}
	copies := map[string]map[int][]sCopy{}
	for _, r := range c.store.winners {
		if strings.Contains(r.key, "_wavedatasns_") && strings.HasSuffix(r.key, ".res") {
			base, n, err := splitSns(r.key)
			if err != nil {
				return nil, err
			}
			if pl.parts[base] == nil {
				pl.parts[base] = map[int]*sRec{}
			}
			pl.parts[base][n] = r
		}
	}
	for _, st := range []*sStore{c.store, c.extra} {
		for _, r := range st.records {
			if r.live && strings.Contains(r.key, "_wavedatasns_") && strings.HasSuffix(r.key, ".res") {
				base, n, err := splitSns(r.key)
				if err != nil {
					return nil, err
				}
				if copies[base] == nil {
					copies[base] = map[int][]sCopy{}
				}
				copies[base][n] = append(copies[base][n], sCopy{st, r})
			}
		}
	}
	type waveEnt struct {
		rec     *sRec
		source  *sStore
		outside bool
	}
	var waves []waveEnt
	for _, r := range c.store.ofType("Wave") {
		waves = append(waves, waveEnt{r, c.store, false})
	}
	for _, r := range c.extra.ofType("Wave") {
		if !c.store.has(r.e.Name) {
			waves = append(waves, waveEnt{r, c.extra, true})
		}
	}
	sort.SliceStable(waves, func(i, j int) bool { return waves[i].rec.key < waves[j].rec.key })
	for _, w := range waves {
		name, rel := w.rec.e.Name, w.rec.arc.rel
		baseName := name[:len(name)-4]
		if c.wantWav != nil && !c.wantWav[strings.ToLower("sound/wav/"+safeRel(baseName)+".wav")] {
			continue
		}
		prio := c.reached[strings.ToLower(baseName)] || c.own[rel]
		meta := om("dbx", c.waveDbx(name))
		if w.outside {
			meta.set("outside_store", true)
		}
		fail := func(reason string) {
			row := om("game_path", name, "kind", "wave", "reachable", prio, "archive", rel, "status", "failed", "decoded", false, "reason", reason)
			appendMeta(row, meta)
			pl.sideRows = append(pl.sideRows, row)
		}
		raw := func(reason string) {
			row := om("game_path", name, "kind", "wave", "reachable", prio, "archive", rel, "status", "raw", "decoded", false, "reason", reason)
			appendMeta(row, meta)
			pl.sideRows = append(pl.sideRows, row)
		}
		d, err := w.rec.read()
		if err != nil {
			fail("OSError: " + err.Error())
			continue
		}
		wv, err := parseWave(d)
		if err != nil {
			fail("ValueError: " + err.Error())
			continue
		}
		kindStr := make([]byte, len(wv.items))
		tableItems := 0
		for i, it := range wv.items {
			kindStr[i] = it.kind
			if it.kind == 'T' {
				tableItems++
			}
		}
		meta.set("wave_header", om("word0", fmt.Sprintf("0x%08x", wv.a), "total", int(wv.total), "seg0", int(wv.seg0),
			"channels", int(wv.channels), "seg2", int(wv.seg2), "word14", int(wv.f14), "items", string(kindStr)))
		meta.set("table_items", tableItems)
		var kinds []sItem
		unknown := false
		for _, it := range wv.items {
			if it.kind == 'S' || it.kind == '4' {
				kinds = append(kinds, it)
			}
			if it.kind == '?' {
				unknown = true
			}
		}
		if len(kinds) == 0 {
			raw("no stream and no stub in the Wave body")
			continue
		}
		if unknown {
			raw("unknown item in the Wave body")
			continue
		}
		var roles []string
		if wv.seg0 != 0 {
			roles = append(roles, "segment0")
		}
		roles = append(roles, "segment1")
		if wv.seg2 != 0 {
			roles = append(roles, "segment2")
		}
		if len(roles) != len(kinds) {
			fail(fmt.Sprintf("ValueError: %d streams for roles %v", len(kinds), roles))
			continue
		}
		var segs []sSeg
		var kind string
		if kinds[0].kind == 'S' {
			kind = "wave_embedded"
			for i, it := range kinds {
				segs = append(segs, sSeg{roles[i], rel, name, it.off, it.size})
			}
		} else {
			kind = "wave_stub"
			if !strings.HasSuffix(w.rec.key, "_wave.res") {
				fail("ValueError: stub whose name does not end in _Wave.res")
				continue
			}
			base := w.rec.key[:len(w.rec.key)-len("_wave.res")]
			src := copies[base]
			if src == nil {
				raw("stub: no <name>_waveDataSns_N.res found in the Store or streaming_vo_en")
				continue
			}
			bad := ""
			for i, it := range kinds {
				n := int(roles[i][len(roles[i])-1] - '0')
				cands := src[n]
				if len(cands) == 0 {
					bad = fmt.Sprintf("ValueError: missing _waveDataSns_%d", n)
					break
				}
				want := binary.LittleEndian.Uint32(d[it.off:])
				chosen := cands[0]
				if len(cands) > 1 {
					for _, cand := range cands {
						head, err := cand.rec.read()
						if err != nil {
							bad = "OSError: " + err.Error()
							break
						}
						if len(head) >= 12 && binary.BigEndian.Uint32(head[8:])&0x1fffffff == want {
							chosen = cand
							break
						}
					}
					if bad != "" {
						break
					}
					if chosen != cands[0] {
						var list []any
						if v, ok := meta.get("stream_copy_differs_from_winner"); ok {
							list = v.([]any)
						}
						meta.set("stream_copy_differs_from_winner", append(list, om("part", n, "used", chosen.rec.arc.rel,
							"winner", cands[0].rec.arc.rel, "samples_wanted", int(want))))
					}
				}
				segs = append(segs, sSeg{roles[i], chosen.rec.arc.rel, chosen.rec.e.Name, 0, -1})
			}
			if bad != "" {
				fail(bad)
				continue
			}
			if _, ok := pl.parts[base]; ok {
				pl.consumed[base] = name
			}
			seen := map[string]bool{}
			var from []string
			for _, s := range segs {
				if !seen[s.where] {
					seen[s.where] = true
					from = append(from, s.where)
				}
			}
			sort.Strings(from)
			meta.set("streamed_from", from)
		}
		t := &sTask{gamePath: name, kind: kind, reachable: prio, archive: rel, wav: "sound/wav/" + safeRel(baseName) + ".wav",
			segs: segs, wave: wv, meta: meta}
		if !prio {
			t.prio = 1
		}
		pl.tasks = append(pl.tasks, t)
	}
	var bases []string
	for b := range pl.parts {
		if c.wantWav != nil && !c.wantWav[strings.ToLower("sound/wav/"+safeRel(b)+"_waveData.wav")] {
			continue
		}
		bases = append(bases, b)
	}
	sort.Strings(bases)
	for _, base := range bases {
		if _, ok := pl.consumed[base]; ok {
			continue
		}
		src := pl.parts[base]
		var ns []int
		for n := range src {
			ns = append(ns, n)
		}
		sort.Ints(ns)
		roles := []string{"whole"}
		if len(ns) > 1 {
			roles = nil
			for _, n := range ns {
				roles = append(roles, fmt.Sprintf("segment%d", n))
			}
		}
		first := src[ns[0]]
		fname := first.e.Name
		cut := strings.LastIndex(first.key, "_wavedatasns_")
		wav := "sound/wav/" + safeRel(fname[:cut]) + "_waveData.wav"
		var segs []sSeg
		var names []string
		for i, n := range ns {
			segs = append(segs, sSeg{roles[i], src[n].arc.rel, src[n].e.Name, 0, -1})
			names = append(names, src[n].e.Name)
		}
		pl.tasks = append(pl.tasks, &sTask{gamePath: fname, kind: "wavedata_unowned", archive: first.arc.rel, wav: wav, segs: segs,
			meta: om("part_names", names), prio: 1})
	}
	sort.SliceStable(pl.tasks, func(i, j int) bool {
		a, b := pl.tasks[i], pl.tasks[j]
		if a.prio != b.prio {
			return a.prio < b.prio
		}
		return strings.ToLower(a.gamePath) < strings.ToLower(b.gamePath)
	})
	return pl, nil
}

func appendMeta(row, meta *omap) {
	for i, k := range meta.keys {
		row.set(k, meta.vals[i])
	}
}

// splitSns is base, n = key[:-4].rsplit("_wavedatasns_", 1), int(n).
func splitSns(key string) (string, int, error) {
	k := key[:len(key)-4]
	i := strings.LastIndex(k, "_wavedatasns_")
	n, err := strconv.Atoi(k[i+len("_wavedatasns_"):])
	if err != nil {
		return "", 0, fmt.Errorf("%s: bad stream number", key)
	}
	return k[:i], n, nil
}

// ---- numbers of a decoded stream

func soundMetrics(pcm []int16, ch int, boundaries []int) *omap {
	m := newOmap()
	peak, clipped := 0, 0
	if len(pcm) > 0 {
		mx, mn := int(pcm[0]), int(pcm[0])
		for _, v := range pcm {
			iv := int(v)
			if iv > mx {
				mx = iv
			}
			if iv < mn {
				mn = iv
			}
			if iv == 32767 || iv == -32768 {
				clipped++
			}
		}
		peak = mx
		if -mn > peak {
			peak = -mn
		}
	}
	m.set("peak", peak)
	m.set("clipped", clipped)
	x := make([]int, 0, len(pcm)/ch+1)
	for i := 0; i < len(pcm) && len(x) < soundMetricFrames; i += ch {
		x = append(x, int(pcm[i]))
	}
	n := len(x)
	if n < 2 {
		return m
	}
	var sq, st int64
	for _, v := range x {
		sq += int64(v) * int64(v)
	}
	for i := 1; i < n; i++ {
		d := x[i] - x[i-1]
		if d < 0 {
			d = -d
		}
		st += int64(d)
	}
	m.set("rms", pyRound(math.Sqrt(float64(sq)/float64(n)), 1))
	typ := float64(st) / float64(n-1)
	m.set("mean_step", pyRound(typ, 2))
	for _, period := range boundaries {
		if n > period*3 && typ >= 1 {
			var sum int64
			k := 0
			for j := 0; period+j*period < n; j++ {
				d := x[period+j*period] - x[period-1+j*period]
				if d < 0 {
					d = -d
				}
				sum += int64(d)
				k++
			}
			step := float64(sum) / float64(k)
			m.set(fmt.Sprintf("step_ratio_%d", period), pyRound(step/typ, 3))
		}
	}
	return m
}

func soundSeam(pcm []int16, ch int, s1, s2 int) *omap {
	out := newOmap()
	x := make([]int, 0, len(pcm)/ch+1)
	for i := 0; i < len(pcm); i += ch {
		x = append(x, int(pcm[i]))
	}
	n := len(x)
	if s2-s1 < 4 {
		return out
	}
	a := s1
	if a < 1 {
		a = 1
	}
	var sum int64
	for i := a + 1; i < s2; i++ {
		d := x[i] - x[i-1]
		if d < 0 {
			d = -d
		}
		sum += int64(d)
	}
	den := s2 - a - 1
	if den < 1 {
		den = 1
	}
	typ := float64(sum) / float64(den)
	if typ < 1 {
		return out
	}
	abs := func(v int) float64 {
		if v < 0 {
			v = -v
		}
		return float64(v)
	}
	out.set("loop_seam_ratio", pyRound(abs(x[s1]-x[s2-1])/typ, 3))
	if s1 > 0 {
		out.set("intro_join_ratio", pyRound(abs(x[s1]-x[s1-1])/typ, 3))
	}
	if s2 < n {
		out.set("outro_join_ratio", pyRound(abs(x[s2]-x[s2-1])/typ, 3))
	}
	return out
}

// buildWavBytes is the WAV file the sound step writes (16-bit PCM, plus a smpl chunk when loop is set), in memory.
func buildWavBytes(pcm []int16, ch, rate int, loop *[2]int) []byte {
	data := make([]byte, 2*len(pcm))
	for i, v := range pcm {
		binary.LittleEndian.PutUint16(data[2*i:], uint16(v))
	}
	var extra []byte
	le := binary.LittleEndian
	if loop != nil {
		smpl := make([]byte, 0, 60)
		for _, v := range []uint32{0, 0, uint32(math.RoundToEven(1e9 / float64(rate))), 60, 0, 0, 0, 1, 0, 0, 0, uint32(loop[0]), uint32(loop[1] - 1), 0, 0} {
			smpl = le.AppendUint32(smpl, v)
		}
		extra = append([]byte("smpl"), le.AppendUint32(nil, uint32(len(smpl)))...)
		extra = append(extra, smpl...)
	}
	head := []byte("fmt ")
	head = le.AppendUint32(head, 16)
	head = le.AppendUint16(head, 1)
	head = le.AppendUint16(head, uint16(ch))
	head = le.AppendUint32(head, uint32(rate))
	head = le.AppendUint32(head, uint32(rate*ch*2))
	head = le.AppendUint16(head, uint16(ch*2))
	head = le.AppendUint16(head, 16)
	head = append(head, "data"...)
	head = le.AppendUint32(head, uint32(len(data)))
	var pad []byte
	if len(data)&1 != 0 {
		pad = []byte{0}
	}
	buf := make([]byte, 0, 12+len(head)+len(data)+len(pad)+len(extra))
	buf = append(buf, "RIFF"...)
	buf = le.AppendUint32(buf, uint32(4+len(head)+len(data)+len(pad)+len(extra)))
	buf = append(buf, "WAVE"...)
	buf = append(buf, head...)
	buf = append(buf, data...)
	buf = append(buf, pad...)
	buf = append(buf, extra...)
	return buf
}

func writeWav(path string, pcm []int16, ch, rate int, loop *[2]int) error {
	return os.WriteFile(path, buildWavBytes(pcm, ch, rate, loop), 0o644)
}

// ---- one task

// catalogTask lists a task that is not decoded: the format, channels, rate and length come from the SNS headers.
func (c *soundCtx) catalogTask(t *sTask) *omap {
	row := om("game_path", t.gamePath, "kind", t.kind, "reachable", t.reachable, "archive", t.archive)
	appendMeta(row, t.meta)
	row.set("decoded", false)
	row.set("wav", t.wav)
	total := 0
	var first *snsInfo
	for _, s := range t.segs {
		rawb, err := c.fetcher.fetch(s.where, s.name)
		if err == nil {
			h := rawb
			if s.size >= 0 {
				if s.off+s.size > len(rawb) {
					err = fmt.Errorf("segment out of range")
				} else {
					h = rawb[s.off : s.off+s.size]
				}
			}
			var info *snsInfo
			if err == nil {
				info, err = parseSns(h)
			}
			if err == nil {
				if first == nil {
					first = info
				}
				total += info.samples
			}
		}
		if err != nil {
			row.set("status", "failed")
			row.set("reason", "Error: "+err.Error())
			return row
		}
	}
	row.set("status", "skipped")
	row.set("reason", "not in the used list (--all-sound decodes it)")
	codec := fmt.Sprintf("codec nibble %d", first.codec)
	switch first.codec {
	case 4:
		codec = "EA-XAS"
	case 6:
		codec = "EALayer3v2-PCM"
	}
	row.set("codec", codec)
	row.set("channels", first.channels)
	row.set("rate", first.rate)
	row.set("samples", total)
	row.set("seconds", pyRound(float64(total)/float64(first.rate), 3))
	row.set("segment_count", len(t.segs))
	return row
}

// sSegInfo is the header data of one decoded segment of a task.
type sSegInfo struct {
	role, source, archive, codec            string
	samples, channels, rate, ver, typ, loop int
}

// segDecode is a task's segments decoded and joined: the PCM, the per-segment infos, the common format and the loop span
// (sample frames of segment1 within the joined PCM; nil when the task has no segment1 or a single segment).
type segDecode struct {
	pcm      []int16
	infos    []sSegInfo
	eal      *eal3Stats
	ch, rate int
	loop     *[2]int
}

// decodeSegs fetches and decodes every segment of t (the one decode loop of the sound step and of the audio packs).
func (c *soundCtx) decodeSegs(t *sTask) (*segDecode, error) {
	d := &segDecode{}
	for _, s := range t.segs {
		rawb, err := c.fetcher.fetch(s.where, s.name)
		if err != nil {
			return nil, err
		}
		h := rawb
		if s.size >= 0 {
			if s.off+s.size > len(rawb) {
				return nil, fmt.Errorf("segment out of range")
			}
			h = rawb[s.off : s.off+s.size]
		}
		pcm, info, st, err := decodeSns(h)
		if err != nil {
			return nil, err
		}
		if st != nil {
			if d.eal == nil {
				d.eal = &eal3Stats{}
			}
			d.eal.streams += st.streams
			d.eal.pcmSamples += st.pcmSamples
			d.eal.tailTrim += st.tailTrim
		}
		d.pcm = append(d.pcm, pcm...)
		d.infos = append(d.infos, sSegInfo{s.role, s.name, s.where, info.codecName, info.samples, info.channels, info.rate, info.version, info.typ, info.loopFlag})
	}
	if len(d.infos) == 0 {
		return nil, fmt.Errorf("no segments")
	}
	d.ch, d.rate = d.infos[0].channels, d.infos[0].rate
	for _, i := range d.infos {
		if i.channels != d.ch || i.rate != d.rate || i.codec != d.infos[0].codec {
			return nil, fmt.Errorf("segments differ in format")
		}
	}
	start := 0
	for _, i := range d.infos {
		if i.role == "segment1" {
			d.loop = &[2]int{start, start + i.samples}
		}
		start += i.samples
	}
	if len(d.infos) == 1 {
		d.loop = nil
	}
	return d, nil
}

// waveInfo describes a decoded WAV: codec of the source (EA-XAS / EALayer3v2-PCM), channels, rate, sample frames.
type waveInfo struct {
	Codec                  string
	Channels, Rate, Frames int
	Loop                   *[2]int // loop region in source frames (segment1 of a 3-segment wave), nil = none
}

// decodeWaveToWav is the WAV file of a task exactly as the sound step writes it, in memory.
func (c *soundCtx) decodeWaveToWav(t *sTask) ([]byte, waveInfo, error) {
	d, err := c.decodeSegs(t)
	if err != nil {
		return nil, waveInfo{}, err
	}
	return buildWavBytes(d.pcm, d.ch, d.rate, d.loop), waveInfo{d.infos[0].codec, d.ch, d.rate, len(d.pcm) / d.ch, d.loop}, nil
}

func (c *soundCtx) decodeTask(t *sTask, w *soundWriter) *omap {
	row := om("game_path", t.gamePath, "kind", t.kind, "reachable", t.reachable, "archive", t.archive)
	appendMeta(row, t.meta)
	fail := func(err error) *omap {
		if raw, ok := err.(errSoundRaw); ok {
			row.set("status", "raw")
			row.set("decoded", false)
			row.set("reason", raw.msg)
			return row
		}
		row.set("status", "failed")
		row.set("reason", "Error: "+err.Error())
		return row
	}
	dec, err := c.decodeSegs(t)
	if err != nil {
		return fail(err)
	}
	pcm, infos, eal, ch, rate, loop := dec.pcm, dec.infos, dec.eal, dec.ch, dec.rate, dec.loop
	total := len(pcm) / ch
	checks := newOmap()
	if t.wave != nil {
		checks.set("wave_channels_match", int(t.wave.channels) == ch)
		declared := 0
		if int(t.wave.f14) < len(soundRateByWord14) {
			declared = soundRateByWord14[t.wave.f14]
			row.set("declared_rate", declared)
		} else {
			row.set("declared_rate", nil)
		}
		checks.set("word14_rate_known", declared != 0)
		if declared == rate {
			checks.set("wave_total_matches", int(t.wave.total) == total)
		} else if declared != 0 {
			checks.set("wave_duration_matches", math.Abs(float64(t.wave.total)/float64(declared)-float64(total)/float64(rate)) < 0.002)
		}
	}
	codec := infos[0].codec
	boundaries := []int{576, 1152}
	if codec == "EA-XAS" {
		boundaries = []int{32, 128}
	}
	m := soundMetrics(pcm, ch, boundaries)
	if loop != nil {
		seam := soundSeam(pcm, ch, loop[0], loop[1])
		for i, k := range seam.keys {
			m.set(k, seam.vals[i])
		}
	}
	if codec != "EA-XAS" && total > 2304 {
		x := make([]int, 2304)
		for i := range x {
			x[i] = int(pcm[i*ch])
		}
		var sum int64
		for i := 1153; i < 2304; i++ {
			d := x[i] - x[i-1]
			if d < 0 {
				d = -d
			}
			sum += int64(d)
		}
		typ := float64(sum) / float64(2304-1153)
		if typ >= 1 {
			d := x[1152] - x[1151]
			if d < 0 {
				d = -d
			}
			m.set("pcm_splice_ratio", pyRound(float64(d)/typ, 3))
		}
	}
	if err := w.write(t.wav, pcm, ch, rate, loop); err != nil {
		return fail(err)
	}
	segs := make([]any, len(infos))
	for i, s := range infos {
		segs[i] = om("role", s.role, "source", s.source, "data_archive", s.archive, "codec", s.codec, "samples", s.samples,
			"channels", s.channels, "rate", s.rate, "sns_version", s.ver, "sns_type", s.typ, "sns_loop_flag", s.loop)
	}
	var loopV any
	if loop != nil {
		loopV = []int{loop[0], loop[1]}
	}
	row.set("status", "decoded")
	row.set("decoded", true)
	row.set("wav", t.wav)
	row.set("codec", codec)
	row.set("channels", ch)
	row.set("rate", rate)
	row.set("samples", total)
	row.set("seconds", pyRound(float64(total)/float64(rate), 3))
	row.set("segments", segs)
	row.set("segment_loop", loopV)
	row.set("checks", checks)
	row.set("metrics", m)
	if eal != nil {
		row.set("eal3", om("streams", eal.streams, "pcm_samples", eal.pcmSamples, "ffmpeg_errors", []any{}, "tail_trim", eal.tailTrim))
	}
	return row
}

// soundWriter writes the WAV files (directories made once).
type soundWriter struct {
	root string
	mu   sync.Mutex
	dirs map[string]bool
}

func (w *soundWriter) write(rel string, pcm []int16, ch, rate int, loop *[2]int) error {
	path := filepath.Join(w.root, filepath.FromSlash(rel))
	dir := filepath.Dir(path)
	w.mu.Lock()
	if !w.dirs[dir] {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			w.mu.Unlock()
			return err
		}
		w.dirs[dir] = true
	}
	w.mu.Unlock()
	return writeWav(path, pcm, ch, rate, loop)
}

func (c *soundCtx) exportIRs(w *soundWriter, keep func(wav string) bool) []*omap {
	var rows []*omap
	for _, r := range c.store.ofType("ImpulseResponse") {
		name := r.e.Name
		row := om("game_path", name, "kind", "impulse_response", "reachable", c.reached[strings.ToLower(name[:len(name)-4])],
			"archive", r.arc.rel, "dbx", c.waveDbx(name))
		d, err := r.read()
		var pcm []int16
		var ir *irResult
		if err == nil {
			pcm, ir, err = decodeIR(d)
		}
		if err != nil {
			row.set("status", "failed")
			row.set("decoded", false)
			row.set("reason", "Error: "+err.Error())
			rows = append(rows, row)
			continue
		}
		wav := "sound/wav/" + safeRel(name[:len(name)-4]) + ".wav"
		if !keep(wav) {
			row.set("status", "skipped")
			row.set("decoded", false)
			row.set("wav", wav)
			row.set("reason", "not in the used list (--all-sound decodes it)")
			row.set("codec", "irf1 frequency-domain blocks")
			row.set("channels", ir.channels)
			row.set("rate", ir.rate)
			row.set("samples", ir.frames)
			row.set("seconds", pyRound(float64(ir.frames)/float64(ir.rate), 3))
			rows = append(rows, row)
			continue
		}
		if err := w.write(wav, pcm, ir.channels, ir.rate, nil); err != nil {
			row.set("status", "failed")
			row.set("decoded", false)
			row.set("reason", "Error: "+err.Error())
			rows = append(rows, row)
			continue
		}
		row.set("status", "decoded")
		row.set("decoded", true)
		row.set("wav", wav)
		row.set("codec", "irf1 frequency-domain blocks")
		row.set("channels", ir.channels)
		row.set("rate", ir.rate)
		row.set("samples", ir.frames)
		row.set("seconds", pyRound(float64(ir.frames)/float64(ir.rate), 3))
		row.set("metrics", soundMetrics(pcm, ir.channels, nil))
		row.set("ir", ir.omap())
		rows = append(rows, row)
	}
	return rows
}

type soundOpts struct {
	limit    int    // 0: all tasks
	only     string // substring of the game path
	allSound bool   // decode every WAV, not only the used list
}

func runSound(game, mapName, out string, opts soundOpts) error {
	start := time.Now()
	m, err := loadMap(game, mapName)
	if err != nil {
		return err
	}
	outAbs, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	store, err := openSoundStore(game, m.Order)
	if err != nil {
		return err
	}
	extra, err := openSoundStore(game, m.SoundExtra)
	if err != nil {
		return err
	}
	c := &soundCtx{game: game, out: outAbs, m: m, store: store, extra: extra, fetcher: newSoundFetcher(store, extra),
		reached: map[string]bool{}, own: map[string]bool{}}
	for _, rel := range m.Order {
		if strings.Contains(strings.ToLower(rel), "levels/"+strings.ToLower(m.Level)+"/") {
			c.own[rel] = true
		}
	}
	cb, err := os.ReadFile(filepath.Join(outAbs, "_status", "closure.json"))
	if err != nil {
		return fmt.Errorf("_status/closure.json (run the dbx step first): %w", err)
	}
	var closure struct {
		Reached []string `json:"reached"`
	}
	if err := json.Unmarshal(cb, &closure); err != nil {
		return err
	}
	for _, p := range closure.Reached {
		c.reached[strings.ToLower(p)] = true
	}
	if err := os.RemoveAll(filepath.Join(outAbs, "sound")); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(outAbs, "sound"), 0o755); err != nil {
		return err
	}
	pl, err := c.plan()
	if err != nil {
		return err
	}
	tasks := pl.tasks
	if opts.only != "" {
		var keep []*sTask
		for _, t := range tasks {
			if strings.Contains(strings.ToLower(t.gamePath), strings.ToLower(opts.only)) {
				keep = append(keep, t)
			}
		}
		tasks = keep
	}
	if opts.limit > 0 && len(tasks) > opts.limit {
		tasks = tasks[:opts.limit]
	}
	// By default only the WAVs of the used list are decoded; the rest is catalogued from the headers. Test runs and
	// --all-sound decode everything selected.
	var used map[string]bool
	if !opts.allSound && opts.only == "" && opts.limit == 0 {
		if used = loadSoundUsed(mapName); used == nil {
			used = loadSoundList(sharedSoundList)
			shared := len(used)
			for _, t := range tasks {
				if t.reachable {
					used[strings.ToLower(t.wav)] = true
				}
			}
			fmt.Printf("no used list for map %s: decoding the shared game list (%d) + the WAVs the level reaches (%d in all; --all-sound decodes everything)\n",
				mapName, shared, len(used))
		}
	}
	keep := func(wav string) bool { return used == nil || used[strings.ToLower(wav)] }
	fmt.Printf("planned %d tasks, %d side rows in %.0fs\n", len(tasks), len(pl.sideRows), time.Since(start).Seconds())
	w := &soundWriter{root: outAbs, dirs: map[string]bool{}}
	rows := append([]*omap{}, pl.sideRows...)
	results := make([]*omap, len(tasks))
	var next, done atomic.Int64
	var wg sync.WaitGroup
	for k := 0; k < runtime.NumCPU(); k++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(tasks) {
					return
				}
				if keep(tasks[i].wav) {
					results[i] = c.decodeTask(tasks[i], w)
				} else {
					results[i] = c.catalogTask(tasks[i])
				}
				if n := done.Add(1); n%1000 == 0 {
					fmt.Printf("%d/%d %.0fs\n", n, len(tasks), time.Since(start).Seconds())
				}
			}
		}()
	}
	wg.Wait()
	rows = append(rows, results...)
	fmt.Printf("decoded stage done %.0fs\n", time.Since(start).Seconds())
	if opts.only == "" && opts.limit == 0 {
		rows = append(rows, c.exportIRs(w, keep)...)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, _ := rows[i].get("game_path")
		b, _ := rows[j].get("game_path")
		return strings.ToLower(a.(string)) < strings.ToLower(b.(string))
	})
	partial := opts.only != "" || opts.limit > 0
	var links *omap
	if partial {
		links = om() // test runs skip links.json
	} else if links, err = c.buildLinks(rows); err != nil {
		return err
	}
	// index.json
	type sk struct{ kind, status string }
	counts := map[sk]int{}
	var keys []sk
	var total int64
	for _, r := range rows {
		k, _ := r.get("kind")
		s, _ := r.get("status")
		key := sk{k.(string), s.(string)}
		if _, ok := counts[key]; !ok {
			keys = append(keys, key)
		}
		counts[key]++
		if s == "decoded" {
			sm, _ := r.get("samples")
			ch, _ := r.get("channels")
			total += int64(sm.(int)) * int64(ch.(int))
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].kind != keys[j].kind {
			return keys[i].kind < keys[j].kind
		}
		return keys[i].status < keys[j].status
	})
	summary := newOmap()
	for _, k := range keys {
		summary.set(k.kind+":"+k.status, counts[k])
	}
	anyRows := make([]any, len(rows))
	for i, r := range rows {
		anyRows[i] = r
	}
	index := om("summary", summary, "samples_total", total, "rows", anyRows)
	if err := os.WriteFile(filepath.Join(outAbs, "sound", "index.json"), pyDump(index, false), 0o644); err != nil {
		return err
	}
	if !partial {
		if err := os.WriteFile(filepath.Join(outAbs, "sound", "links.json"), pyDump(links, false), 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("summary %s\n", pyDump(summary, false))
	fmt.Printf("sound: done in %.0fs\n", time.Since(start).Seconds())
	return nil
}

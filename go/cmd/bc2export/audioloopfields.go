package main

// Sound stage S1: the loop fields of every wave entry of every audio pack, in one place.
//
//	loop_mode  "LtNone" | "LtForward" | "LtInstantRelease" | "LtRelease": the Loop enum of the SamplerWaveMapEntry of the template that plays the wave
//	           (LtNone when no template plays it with a looping entry) [C]
//	loop       [loop0_s, loop1_s] seconds (4 places) of the loop region = segment1 of the sound bank wave (segment0 onset, segment2 tail), or null
//	           when the wave has no loop segment (a single-segment LtForward wave loops as a whole: loop null, loop_mode LtForward)
//	offset     [min_s, max_s] of the random start offset (the sampler's Offset port fed by a uniform NumberGeneratorNode), absent otherwise
//
// waveLoopFields turns the decoded loop span into the two values; loopIndex answers "which mode does this wave play with" for the packs
// that do not walk a sound template themselves (a.setLoopFields). The index reads every Sound/**.dbx of the map's archives once per run.

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// waveLoopFields is the shared loop_mode / loop pair: loop is the loop span in source frames of a rate Hz wave (segDecode.loop / waveInfo.Loop,
// nil = none), mode the wave map's Loop value (nil / "" = LtNone). Rounded exactly as the weapon packs always did (4 places).
func waveLoopFields(loop *[2]int, rate int, mode any) (string, any) {
	m := "LtNone"
	if s, ok := mode.(string); ok && s != "" {
		m = s
	}
	var lp any
	if loop != nil && rate > 0 {
		lp = []any{pyRound(float64(loop[0])/float64(rate), 4), pyRound(float64(loop[1])/float64(rate), 4)}
	}
	return m, lp
}

type loopIdxEntry struct {
	mode   string
	offset any
}

var (
	loopIdxMu    sync.Mutex
	loopIdxCache = map[*audioCtx]map[string]loopIdxEntry{}
)

var loopModeRank = map[string]int{"LtNone": 0, "LtForward": 1, "LtRelease": 2, "LtInstantRelease": 3}

// loopKey is the index key of a wave: lower case, "sound/..._wave" (a wave ref without guid, or a path below sound/wav/ with or without .wav).
func loopKey(w string) string {
	k := strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(strings.ReplaceAll(w, "\\", "/"), ".wav"), ".WAV"))
	k = strings.TrimSuffix(k, ".wav")
	if !strings.HasPrefix(k, "sound/") {
		k = "sound/" + k
	}
	return k
}

// loopIndex maps every wave of the map's sound templates to the strongest Loop mode any wave map entry gives it (InstantRelease > Release >
// Forward > None; the few waves played with two modes are read per template by the weapon packs, which do not use this) and its random Offset.
func (a *audioCtx) loopIndex() map[string]loopIdxEntry {
	loopIdxMu.Lock()
	defer loopIdxMu.Unlock()
	if m, ok := loopIdxCache[a]; ok {
		return m
	}
	idx := map[string]loopIdxEntry{}
	d := newB3Dbx(a)
	// in name order: a wave two templates give the same mode takes the first one's offset (map order made it change from run to run)
	var parts []string
	for k := range a.sc.store.index {
		if strings.HasPrefix(k, "sound/") && strings.HasSuffix(k, ".dbx") {
			parts = append(parts, k)
		}
	}
	sort.Strings(parts)
	for _, k := range parts {
		p := d.load(k)
		if p == nil {
			continue
		}
		g := b3NewGraph(d, k)
		for _, gid := range g.order {
			gr := g.inst[gid]
			if gr.typ != "Audio.SamplerGroup" {
				continue
			}
			var off any
			if src, ok := g.connTo[b3RefLower(gr.f.get("Offset"))]; ok {
				if lb, ok := g.label[src]; ok && g.inst[lb[0]].typ == "Audio.NumberGeneratorNode" {
					off = []any{b3Num(g.inst[lb[0]].f.get("Min")), b3Num(g.inst[lb[0]].f.get("Max"))}
				}
			}
			wm, _ := gr.f.get("WaveMap").([]any)
			for _, m := range wm {
				mr, _ := m.(b3Ref)
				e := g.inst[string(mr)]
				if e == nil {
					continue
				}
				w, ok := e.f.get("Wave").(b3Ref)
				if !ok || string(w) == "null" {
					continue
				}
				mode := fmt.Sprint(e.f.get("Loop"))
				if _, known := loopModeRank[mode]; !known {
					mode = "LtNone"
				}
				key := loopKey(b3Dir(string(w)))
				if cur, seen := idx[key]; !seen || loopModeRank[mode] > loopModeRank[cur.mode] {
					idx[key] = loopIdxEntry{mode, off}
				}
			}
		}
	}
	loopIdxCache[a] = idx
	return idx
}

// setLoopFields sets loop_mode, loop (and offset when the wave has a random one) on a manifest wave row. wave is the game path of the wave
// (below sound/wav/, with .wav); info the decoded wave of a.prepare, nil = decode here when the wave loops (a wave no template loops gets loop null).
func (a *audioCtx) setLoopFields(o *omap, wave string, info *waveInfo) error {
	ent := a.loopIndex()[loopKey(wave)]
	var loop *[2]int
	rate := 0
	if info != nil {
		loop, rate = info.Loop, info.Rate
	} else if ent.mode != "LtNone" {
		if err := a.ensure([]string{wave}); err != nil {
			return err
		}
		a.mu.Lock()
		t := a.tasks[strings.ToLower("sound/wav/"+wave)]
		a.mu.Unlock()
		if t != nil {
			dec, err := a.sc.decodeSegs(t)
			if err != nil {
				return fmt.Errorf("%s: %v", wave, err)
			}
			loop, rate = dec.loop, dec.rate
		}
	}
	mode, lp := waveLoopFields(loop, rate, ent.mode)
	o.set("loop_mode", mode)
	o.set("loop", lp)
	if ent.offset != nil && mode != "LtNone" {
		o.set("offset", ent.offset)
	}
	return nil
}

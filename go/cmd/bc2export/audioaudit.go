package main

// Hidden research subcommand `bc2export audio-audit --game <dir> --map arica --out <file.tsv> [--all]`: a table of every sampler wave
// of every SoundTemplate (Sound/**.dbx of the map's archives) whose SamplerWaveMapEntry Loop is not LtNone (--all: every wave), with the
// loop points of the wave from the sound bank (decodeSegs: segment0 = onset, segment1 = loop region, segment2 = tail; seconds) and the
// sampler wiring that changes playback (Random, Offset / Delay / Pitch / Amplitude ports, what feeds Trigger / Release, what Finished feeds).
// Not part of any export step and writes nothing but the one table. Hooked in init() so main.go stays untouched.

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
)

func init() {
	if len(os.Args) > 1 && os.Args[1] == "audio-audit" {
		if err := runAudioAudit(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "audio-audit:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
}

type aaRow struct {
	part, tmpl, node, group, wave, loop, base string
	random, offset, delay, pitch, amp         string
	trigger, release, finished, events        string
}

func aaPortValue(g *b3Graph, v any, input bool) string {
	r := b3RefLower(v)
	if r == "" || r == "null" {
		return "none"
	}
	p := g.inst[r]
	if p == nil {
		return "?"
	}
	val := fmt.Sprint(b3Num(p.f.get("UnconnectedValue")))
	if input {
		if src, ok := g.connTo[r]; ok {
			return "wired(" + aaSource(g, src) + ")"
		}
		return "const " + val
	}
	if len(g.connFrom[r]) > 0 {
		return "wired"
	}
	return "unwired"
}

// aaSource names what feeds a port: the graph event of a ReceiveEntry, or the owner node type + field.
func aaSource(g *b3Graph, srcPort string) string {
	lb, ok := g.label[srcPort]
	if !ok {
		return "?"
	}
	o := g.inst[lb[0]]
	if o == nil {
		return "?"
	}
	if o.typ == "Audio.ReceiveEntry" {
		if ev := g.inst[b3RefLower(o.f.get("Source"))]; ev != nil {
			return "event " + fmt.Sprint(ev.f.get("Name"))
		}
		return "receive"
	}
	n := g.nodeOf(lb[0])
	t := o.typ
	if n != "" {
		t = g.inst[n].typ
		if g.inst[n].typ == "Audio.ReceiveNode" {
			return "receive"
		}
	}
	return strings.TrimPrefix(t, "Audio.") + "." + lb[1]
}

func aaTrig(g *b3Graph, v any) string {
	r := b3RefLower(v)
	if r == "" || r == "null" {
		return "none"
	}
	if src, ok := g.connTo[r]; ok {
		return aaSource(g, src)
	}
	return "unconnected"
}

func aaFinished(g *b3Graph, v any) string {
	r := b3RefLower(v)
	if r == "" || r == "null" {
		return "none"
	}
	var outs []string
	for _, t := range g.connFrom[r] {
		outs = append(outs, aaTarget(g, t))
	}
	if len(outs) == 0 {
		return "unwired"
	}
	return strings.Join(outs, "+")
}

func aaTarget(g *b3Graph, dst string) string {
	lb, ok := g.label[dst]
	if !ok {
		return "?"
	}
	o := g.inst[lb[0]]
	n := g.nodeOf(lb[0])
	t := o.typ
	if n != "" {
		t = g.inst[n].typ
	}
	return strings.TrimPrefix(t, "Audio.") + "." + lb[1]
}

func runAudioAudit(args []string) error {
	fs := flag.NewFlagSet("audio-audit", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	mapName := fs.String("map", "arica", "map definition")
	out := fs.String("out", "", "TSV file to write")
	all := fs.Bool("all", false, "every wave, not only Loop != LtNone")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("--out required")
	}
	a, err := newAudioCtx(*game, *mapName, os.TempDir())
	if err != nil {
		return err
	}
	d := newB3Dbx(a)
	var parts []string
	for k := range a.sc.store.index {
		if strings.HasPrefix(k, "sound/") && strings.HasSuffix(k, ".dbx") {
			parts = append(parts, k)
		}
	}
	sort.Strings(parts)
	var rows []aaRow
	waves := map[string]bool{}
	for _, part := range parts {
		p := d.load(part)
		if p == nil {
			continue
		}
		var tname string
		for _, gid := range p.order {
			if p.inst[gid].typ == "Audio.SoundTemplate" {
				tname = fmt.Sprint(p.inst[gid].f.get("Name"))
				break
			}
		}
		g := b3NewGraph(d, part)
		var evs []string
		for _, gid := range g.order {
			if g.inst[gid].typ == "Audio.SoundGraphEvent" {
				evs = append(evs, fmt.Sprint(g.inst[gid].f.get("Name")))
			}
		}
		for _, gid := range g.order {
			gr := g.inst[gid]
			if gr.typ != "Audio.SamplerGroup" {
				continue
			}
			node := ""
			if pn := g.parent[gid]; pn != "" {
				node = fmt.Sprint(g.inst[pn].f.get("Name"))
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
				loop := fmt.Sprint(e.f.get("Loop"))
				if !*all && loop == "LtNone" {
					continue
				}
				ref := b3Dir(string(w))
				waves[ref] = true
				rows = append(rows, aaRow{part: part, tmpl: tname, node: node, group: gid[:8], wave: ref, loop: loop, base: fmt.Sprint(b3Num(e.f.get("BasePitch"))),
					random: fmt.Sprint(gr.f.get("Random") == "x01"), offset: aaPortValue(g, gr.f.get("Offset"), true), delay: aaPortValue(g, gr.f.get("Delay"), true),
					pitch: aaPortValue(g, gr.f.get("Pitch"), true), amp: aaPortValue(g, gr.f.get("Amplitude"), true),
					trigger: aaTrig(g, gr.f.get("Trigger")), release: aaTrig(g, gr.f.get("Release")), finished: aaFinished(g, gr.f.get("Finished")),
					events: strings.Join(evs, ",")})
			}
		}
	}
	var rels []string
	for w := range waves {
		rels = append(rels, w+".wav")
	}
	sort.Strings(rels)
	fmt.Fprintf(os.Stderr, "audio-audit: %d partitions, %d rows, %d waves\n", len(parts), len(rows), len(rels))
	if err := a.ensure(rels); err != nil {
		return err
	}
	type wi struct {
		rate, ch, frames          int
		codec, segs               string
		onset, loopS, tail, total string
		loopA, loopB              string
		flags, status             string
	}
	cache := map[string]wi{}
	sec := func(n, rate int) string { return fmt.Sprintf("%.4f", float64(n)/float64(rate)) }
	info := func(ref string) wi {
		if v, ok := cache[ref]; ok {
			return v
		}
		a.mu.Lock()
		t := a.tasks[strings.ToLower("sound/wav/"+ref+".wav")]
		a.mu.Unlock()
		var r wi
		if t == nil {
			r.status = "no-task"
		} else if t.kind != "wave_stub" && t.kind != "wave_embedded" {
			r.status = "kind-" + t.kind
		} else if dec, err := a.sc.decodeSegs(t); err != nil {
			r.status = "err:" + err.Error()
		} else {
			r.status = "ok"
			r.rate, r.ch, r.codec = dec.rate, dec.ch, dec.infos[0].codec
			r.frames = len(dec.pcm) / dec.ch
			var roles, fl []string
			for _, i := range dec.infos {
				roles = append(roles, fmt.Sprintf("%s=%s", i.role, sec(i.samples, dec.rate)))
				fl = append(fl, fmt.Sprint(i.loop))
				switch i.role {
				case "segment0":
					r.onset = sec(i.samples, dec.rate)
				case "segment1":
					r.loopS = sec(i.samples, dec.rate)
				case "segment2":
					r.tail = sec(i.samples, dec.rate)
				}
			}
			r.segs = strings.Join(roles, ";")
			r.flags = strings.Join(fl, ",")
			r.total = sec(r.frames, dec.rate)
			if dec.loop != nil {
				r.loopA, r.loopB = sec(dec.loop[0], dec.rate), sec(dec.loop[1], dec.rate)
			}
		}
		cache[ref] = r
		return r
	}
	var b strings.Builder
	b.WriteString("partition\ttemplate\tsampler_node\tgroup\twave\tloop_mode\tbase_pitch\trandom\toffset\tdelay\tpitch\tamplitude\ttrigger\trelease\tfinished\tgraph_events\tstatus\tchannels\trate\tcodec\ttotal_s\tonset_s\tloop_s\ttail_s\tloop_start\tloop_end\tsegments\tseg_loopflags\n")
	for _, r := range rows {
		w := info(r.wave)
		fmt.Fprintf(&b, "%s\n", strings.Join([]string{r.part, r.tmpl, r.node, r.group, r.wave, r.loop, r.base, r.random, r.offset, r.delay, r.pitch, r.amp, r.trigger, r.release, r.finished, r.events,
			w.status, fmt.Sprint(w.ch), fmt.Sprint(w.rate), w.codec, w.total, w.onset, w.loopS, w.tail, w.loopA, w.loopB, w.segs, w.flags}, "\t"))
	}
	return os.WriteFile(*out, []byte(b.String()), 0o644)
}

package main

// fpp part "zoomfire" writes the extra clips shared by the Rust client's 1P trees.
// Keep the original aimed-fire entries and add tree clips absent from the weapon
// and sprint packs. The client looks up clips by their full game paths.

import (
	_ "embed"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

//go:embed fpp_zoomfire.json
var fppZoomFireJSON []byte

type zfRes struct {
	Name  string `json:"name"`
	Delta bool   `json:"delta"`
	Nodes []int  `json:"nodes"`
}

const fppZoomFireCap = 16 * 1024 * 1024

func fppPartZoomFire(c *fppCtx, out, repo string) (files []fppOut, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("zoomfire: %v", r)
		}
	}()
	var list []zfRes
	if err := json.Unmarshal(fppZoomFireJSON, &list); err != nil {
		return nil, err
	}
	sk := c.sk
	nb := len(sk.bones)
	ws, err := openAnimWeaponStore(c.game, c.store.root)
	if err != nil {
		return nil, err
	}
	a := &arCtx{ms: c.store, ws: ws, trees: map[string]*arTree{}}
	have, err := fppPackedClipPaths(repo)
	if err != nil {
		return nil, err
	}
	for _, r := range list {
		have[fppClipPathKey(r.Name)] = true
	}
	additional, skipped := fppAdditionalTreeClips(fppTreeClipRefs(a.fppTrees()), have, a.info)
	list = append(list, additional...)
	for _, msg := range skipped {
		fmt.Printf("  warning: fpp tree clip %s\n", msg)
	}
	type baked struct {
		res    zfRes
		from   string
		cl     *fppClip
		pack   *fppPack
		joints []int
	}
	var all []*baked
	for _, r := range list {
		e := a.info(r.Name)
		if e == nil {
			return nil, fmt.Errorf("clip %s not in the map or weapon archives", r.Name)
		}
		b, err := pool.read(e.arc, e.ent)
		if err != nil {
			return nil, fmt.Errorf("%s in %s: %w", r.Name, e.Archive, err)
		}
		cl := fppParseClipEx(r.Name, b, false, r.Delta, sk)
		key := strings.TrimSuffix(r.Name, ".res")
		pk := fppBakeEx(cl, "", fppRate(key), r.Delta, sk, 600)
		bk := &baked{res: r, from: e.Archive, cl: cl, pack: pk}
		for n := range cl.tracks {
			bk.joints = append(bk.joints, sk.byName[n])
		}
		sort.Ints(bk.joints)
		all = append(all, bk)
	}
	var bin []byte
	put := func(vals []float32) {
		for _, v := range vals {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
		}
	}
	var clipMeta []any
	var rows []string
	for _, bk := range all {
		pk := bk.pack
		times := make([]any, len(pk.times))
		for i, t := range pk.times {
			times[i] = t
		}
		vals := pk.values
		m := map[string]any{"name": bk.res.Name, "duration": pk.duration, "times": times, "frames": len(pk.times)}
		var changed float64 // largest deviation from identity (delta) / from frame 0 (absolute)
		if bk.res.Delta {
			vals = nil
			for f := range pk.times {
				for _, j := range bk.joints {
					vals = append(vals, pk.values[(f*nb+j)*7:(f*nb+j)*7+7]...)
				}
			}
			ji, jn := make([]any, len(bk.joints)), make([]any, len(bk.joints))
			for k, j := range bk.joints {
				ji[k], jn[k] = j, sk.bones[j].name
			}
			m["kind"], m["layout"], m["joints"], m["joint_names"] = "delta", "sparse", ji, jn
			m["reference"] = "the weapon 1P_Idle1 frame 0 (dbx ReferencePose); local additive, identity on every bone outside the listed joints (not stored)"
			for i := 0; i+7 <= len(vals); i += 7 {
				for k := 0; k < 3; k++ {
					changed = math.Max(changed, math.Abs(float64(vals[i+k])))
				}
				changed = math.Max(changed, 1-math.Abs(float64(vals[i+6])))
			}
		} else {
			m["kind"], m["layout"] = "absolute", "dense"
			for i := range vals {
				changed = math.Max(changed, math.Abs(float64(vals[i])-float64(vals[i%(nb*7)])))
			}
		}
		m["all_identity"] = changed < 1e-6 // the original clip itself animates nothing; kept so the tree lookup finds it
		if changed < 1e-6 {
			fmt.Printf("  note: zoomfire: %s is all identity / constant (%d tracks in the source clip)\n", bk.res.Name, len(bk.cl.tracks))
		}
		if len(pk.times) < 2 || pk.duration <= 0 {
			return nil, fmt.Errorf("zoomfire: %s has %d frames, %v s", bk.res.Name, len(pk.times), pk.duration)
		}
		off := len(bin)
		put(vals)
		m["poses"] = map[string]any{"byteOffset": off, "byteLength": len(vals) * 4, "componentType": "f", "components": 1, "count": len(vals)}
		nodes := make([]any, len(bk.res.Nodes))
		for i, n := range bk.res.Nodes {
			nodes[i] = n
		}
		m["nodes"] = nodes
		m["source"] = bk.from
		nj := len(bk.joints)
		if !bk.res.Delta {
			nj = nb
		}
		fps := float64(len(pk.times)-1) / pk.duration
		clipMeta = append(clipMeta, m)
		rows = append(rows, fmt.Sprintf("| `%s` | %v | %v | %d | %.4f | %d | %.1f | %.4g | %s |", bk.res.Name, bk.res.Nodes, bk.res.Delta, nj, pk.duration, len(pk.times), fps, changed, bk.from))
		fmt.Printf("[fpp] clip %s | nodes %v | delta %v | joints %d | dur %.3f s | frames %d | fps %.1f | max change %.4g | %s\n", strings.TrimSuffix(bk.res.Name, ".res"), bk.res.Nodes, bk.res.Delta, nj, pk.duration, len(pk.times), fps, changed, bk.from)
	}
	meta := map[string]any{"format": "a3-fpp-zoomfire-poses-1", "binary": "zoomfire.bin", "endianness": "little", "bones": nb,
		"layout":   "frame-major float32 px py pz qx qy qz qw; delta clips sparse (the listed joints, ascending, identity elsewhere), absolute clips dense (147 bones in skeleton order)",
		"sampling": "30 Hz (60 Hz for clips whose name contains Fire) plus the exact serialized endpoint; <= 600 frames", "purpose": "Shared 1P tree clips; presentation only",
		"clips": clipMeta}
	j := fppJSON(meta)
	if len(j)+len(bin) > fppZoomFireCap {
		return nil, fmt.Errorf("zoomfire pack over the cap")
	}
	md := fmt.Sprintf("# fpp-zoomfire provenance\n\nDerived. Regenerate: `bc2export fpp --only zoomfire`. Includes the legacy aimed-fire set and clips referenced by 1P animation trees that have no entry in the player weapon or sprint packs.\n\n## Outputs\n| file | bytes | sha256 |\n|---|---|---|\n| fpp-zoomfire/zoomfire.json | %d | `%s` |\n| fpp-zoomfire/zoomfire.bin | %d | `%s` |\n\n## Clips\n| clip | nodes | delta | joints | duration s | frames | fps | max change | source |\n|---|---|---|---|---|---|---|---|---|\n%s\n",
		len(j), sha256Of(j), len(bin), sha256Of(bin), strings.Join(rows, "\n"))
	if len(skipped) != 0 {
		md += "\n## Unwritten tree references\n\n- " + strings.Join(skipped, "\n- ") + "\n"
	}
	return []fppOut{{"common/fpp-zoomfire/zoomfire.json", j}, {"common/fpp-zoomfire/zoomfire.bin", bin}, {"common/PROVENANCE-fpp-zoomfire.md", []byte(md)}}, nil
}

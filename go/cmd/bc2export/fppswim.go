package main

// fpp part "swim": data/common/fpp-swim.{json,bin}: the first-person swim hands clips 1P_SwimIdle / Forward / Backward (the 1P weapon trees on bool
// Swim), absolute and sparse in the format of fpp-ladder (fppladder.go), each clip with its own joint list.

import (
	"encoding/binary"
	"fmt"
	"math"
	"sort"
)

var fppSwimClips = []string{"1P_SwimIdle", "1P_SwimForward", "1P_SwimBackward"}

func fppPartSwim(c *fppCtx, out, repo string) (files []fppOut, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("swim: %v", r)
		}
	}()
	sk := c.sk
	nb := len(sk.bones)
	var bin []byte
	var clips []any
	for _, name := range fppSwimClips {
		path := "Characters/Animations/1P/" + name + ".res"
		e := c.store.info(path)
		if e == nil {
			return nil, fmt.Errorf("clip %s not in the archives", path)
		}
		data, err := c.store.read(e.Name)
		if err != nil {
			return nil, err
		}
		clip := fppParseClip(e.Name, data, true, sk)
		var joints []int
		for n := range clip.tracks {
			joints = append(joints, sk.byName[n])
		}
		sort.Ints(joints)
		pack := fppBakeEx(clip, name, 30, false, sk, 260)
		start, count := len(bin), 0
		for f := range pack.times {
			for _, i := range joints {
				for _, v := range pack.values[(f*nb+i)*7 : (f*nb+i)*7+7] {
					bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(v))
					count++
				}
			}
		}
		ts := make([]any, len(pack.times))
		for i, t := range pack.times {
			ts[i] = t
		}
		ji, jn := make([]any, len(joints)), make([]any, len(joints))
		for k, i := range joints {
			ji[k], jn[k] = i, sk.bones[i].name
		}
		clips = append(clips, map[string]any{"name": e.Name, "duration": pack.duration, "times": ts, "frames": len(pack.times), "kind": "absolute", "layout": "sparse",
			"joints": ji, "joint_names": jn, "poses": map[string]any{"byteOffset": start, "byteLength": len(bin) - start, "componentType": "f", "components": 1, "count": count}})
	}
	j := fppJSON(map[string]any{"format": "l5-fpp-swim-poses-1", "binary": "fpp-swim.bin", "endianness": "little", "bones": 147, "clips": clips})
	md := fmt.Sprintf("# fpp-swim provenance\n\nDerived. Regenerate: `bc2export fpp --only swim`. Presentation only. The first-person swim hands clips of the game archives (%v), absolute, sparse, 30 fps.\n\n| file | bytes | sha256 |\n|---|---|---|\n| fpp-swim.json | %d | `%s` |\n| fpp-swim.bin | %d | `%s` |\n",
		fppSwimClips, len(j), sha256Of(j), len(bin), sha256Of(bin))
	return []fppOut{{"common/fpp-swim.json", j}, {"common/fpp-swim.bin", bin}, {"common/PROVENANCE-fpp-swim.md", []byte(md)}}, nil
}

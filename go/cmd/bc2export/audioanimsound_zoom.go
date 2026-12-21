package main

// The zoom event of the animsound pack: DefaultSoldierSound.WeaponZoomSound = Sound/Weapons/Deploy/Generic_Zoom_Iron_Sight [C field].
// Native trigger (re:S2603, re:S0375): the soldier update plays it on its emitter whenever
// the zoom value of the held weapon changes (in AND out: one template, no direction) [C code].
// The template is one sampler "Sampler" over 8 entries (Zoom_Iron_Sight_01..04 at BasePitch 1, Generic_Deploy_01..04 at BasePitch 1.2),
// group Random set (one entry per start), pitch port fed by the uniform NumberGeneratorNode "Random" (Min 1.24 / Max 1.15 as stored).
// Besides the layer list of every event this adds what the layer shape cannot carry: the template Loudness, the per-wave BasePitch and the
// random pitch range (both read here, nothing typed in).

import (
	"fmt"
	"strings"
)

const asZoomTemplate = "sound/weapons/deploy/generic_zoom_iron_sight"

// zoomEventExtra reads the template's Loudness, the pitch range of the Random node wired into the sampler's Pitch port and the BasePitch of
// every wave-map entry (by output file name) of the template at ref.
func (c *asCtx) zoomEventExtra(ref string) (*omap, error) {
	v := c.view(asStrip(ref) + ".dbx")
	root := v.first("Audio.SoundTemplate")
	if root == nil {
		return nil, fmt.Errorf("%s: no SoundTemplate", ref)
	}
	into := map[string]string{} // target port -> source node
	for _, i := range v.ofType("Audio.SoundNodeConnection") {
		if tp, sn := asRef(i, "TargetPort"), asRef(i, "SourceNode"); tp != "" && sn != "" {
			into[strings.ToLower(tp)] = strings.ToLower(sn)
		}
	}
	var pitch any
	wavePitch := om()
	for _, sn := range v.ofType("Audio.SamplerNode") {
		for _, gg := range asItemRefs(sn, "Groups") {
			g := v.by[strings.ToLower(gg)]
			if g == nil {
				return nil, fmt.Errorf("%s: missing group %s", ref, gg)
			}
			if p := asRef(g, "Pitch"); p != "" {
				if src, ok := into[strings.ToLower(p)]; ok {
					n := v.by[src]
					nt, _ := asText(n, "NumberType")
					if n == nil || n.Attrs["type"] != "Audio.NumberGeneratorNode" || nt != "GTRandomUniform" {
						return nil, fmt.Errorf("%s: Pitch port not fed by a uniform NumberGeneratorNode", ref)
					}
					pitch = []any{audioF32(asNum(n, "Min")), audioF32(asNum(n, "Max"))}
				}
			}
			for _, e := range asItemRefs(g, "WaveMap") {
				en := v.by[strings.ToLower(e)]
				if en == nil {
					return nil, fmt.Errorf("%s: missing wave entry %s", ref, e)
				}
				w := asRef(en, "Wave")
				if w == "" {
					continue
				}
				wavePitch.set(c.waveInfo(w).file, audioF32(asNum(en, "BasePitch")))
			}
		}
	}
	return om("loudness", audioF32(asNum(root, "Loudness")), "pitch", pitch, "wavePitch", wavePitch), nil
}

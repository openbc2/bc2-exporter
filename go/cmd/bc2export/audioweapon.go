package main

// scripts/build-weapon-audio.js of the JS pipeline, ported as tables (see audiopins_b3.go).
//
// What the JS builder really did: it is a LIBRARY for build-reload-audio.js (deriveReloads) plus read-only modes (--dry, --resolve,
// --check); run alone it spawns build-reload-audio.js. It never wrote the data/common/weapon-sounds its data-build.json entry
// declares; the only writer of that folder is build-extra-weapon-sounds.py (pack "weaponextra", audioweaponextra.go). So there is no
// "weapon-audio" pack here: its product is the row list of the reload pack.
//
// The derivation (the weapon rows of scripts/weapon-manifest.json + the foley ids of shared/weapon-manifest.js + the `*_Wave.dbx` names
// of Sound/Weapons/Handheld/<dir> + the dbx chain Firing -> FireSoundEffect -> SoundTemplate -> wave and the levels' animationsoundmap,
// with the hand overrides LEGACY_EXTRA / ROW_PATCH / ROLE_PATCH / DISTANT_LINK) is NOT repeated in Go: its result (65 rows, 79 source
// WAVs) is the table in audiopins_b3.go, so neither weapon-manifest.json nor weapon-manifest.js is read by this command. A new weapon
// is a new line of that table (derive it with the resolver of the earlier browser prototype).

import (
	"fmt"
	"strings"
)

type b3Row struct {
	id, wav1, wav3 string // wav paths below sound/wav/ ; wav3 "" = the 1p wave serves both views
	patch          [][2]string
}

func b3ParseRows(text string) ([]b3Row, error) {
	var out []b3Row
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		f := strings.Split(l, "|")
		if len(f) != 4 {
			return nil, fmt.Errorf("bad reload row %q", l)
		}
		r := b3Row{id: f[0], wav1: f[1], wav3: f[2]}
		if f[3] != "" {
			for _, kv := range strings.Split(f[3], ";") {
				p := strings.SplitN(kv, "=", 2)
				if len(p) != 2 {
					return nil, fmt.Errorf("bad patch %q", kv)
				}
				r.patch = append(r.patch, [2]string{p[0], p[1]})
			}
		}
		out = append(out, r)
	}
	return out, nil
}

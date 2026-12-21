package main

// The contact sounds of the Rust port (OpenBC2 w122-cd-logic): common/fx/contact-sounds.json, what a contact of two materials sounds
// like in Levels/MP_006CQ. Run: bc2export audio --only contact-sounds --out <data root>.

import (
	"fmt"
	"sort"
)

func init() {
	registerAudioPack(audioPack{name: "contact-sounds", dir: "common/fx", build: buildContactSounds})
}

const contactSoundsNotes = "pairs.<A>.<B> (A <= B by name, every pair once) = the MaterialRelationSoundData of that MaterialRelationData; properties.<A> = the sound row of the " +
	"material alone (no Material2), used for a pair without a sound row. impact = ImpactSound, scrape = ScrapeSound (template Name = key of sound-graphs.json templates; absent = null), " +
	"scrapeLength = ScrapeLength in s. Rows without a sound are left out."

// contactSoundRow is the sounds of one data row, nil when it names none.
func contactSoundRow(d *b3Dbx, x *b3Inst) (*omap, error) {
	row := om()
	for _, f := range [][2]string{{"impact", "ImpactSound"}, {"scrape", "ScrapeSound"}} {
		ref := fxRefOf(x.f.get(f[1]))
		if ref == "" {
			continue
		}
		in, _, _ := d.resolve(ref, "")
		if in == nil || in.typ != "Audio.SoundTemplate" {
			return nil, fmt.Errorf("contact sounds: %s %s is no SoundTemplate", f[1], ref)
		}
		name, _ := in.f.get("Name").(string)
		if name == "" {
			return nil, fmt.Errorf("contact sounds: template %s has no Name", ref)
		}
		row.set(f[0], name)
	}
	if _, ok := row.get("scrape"); ok {
		row.set("scrapeLength", fxNum(b3Num(x.f.get("ScrapeLength"))))
	}
	if len(row.keys) == 0 {
		return nil, nil
	}
	return row, nil
}

func buildContactSounds(a *audioCtx) ([]audioFile, error) {
	d := newB3Dbx(a)
	p := d.load(levelFxMaterials)
	if p == nil {
		return nil, fmt.Errorf("contact sounds: no %s", levelFxMaterials)
	}
	names := map[string]string{} // guid -> name
	for _, g := range p.order {
		if in := p.inst[g]; in.typ == "Entity.MaterialData" {
			names[g], _ = in.f.get("Name").(string)
		}
	}
	pairs := map[string]map[string]*omap{}
	properties := map[string]*omap{}
	count := 0
	for _, g := range p.order {
		in := p.inst[g]
		if in.typ != "Entity.MaterialRelationData" {
			continue
		}
		one := names[fxLower(fxRefOf(in.f.get("Material1")))]
		two := names[fxLower(fxRefOf(in.f.get("Material2")))]
		if one == "" {
			continue
		}
		for _, ref := range b3RefsOf(in.f.get("Data")) {
			x := p.inst[fxLower(ref)]
			if x == nil {
				return nil, fmt.Errorf("contact sounds: relation %s names a missing data row %s", g, ref)
			}
			if x.typ != "GameSharedResources.MaterialRelationSoundData" && x.typ != "GameSharedResources.MaterialPropertySoundData" {
				continue
			}
			row, err := contactSoundRow(d, x)
			if err != nil {
				return nil, err
			}
			if row == nil {
				continue
			}
			into := properties
			key := one
			if two != "" {
				low, high := one, two
				if high < low {
					low, high = high, low
				}
				if pairs[low] == nil {
					pairs[low] = map[string]*omap{}
				}
				into, key = pairs[low], high
			}
			if old := into[key]; old != nil {
				if string(pyDump(old, false)) != string(pyDump(row, false)) {
					return nil, fmt.Errorf("contact sounds: %s x %s has two different rows", one, two)
				}
				continue
			}
			into[key] = row
			count++
		}
	}
	lows := []string{}
	for low := range pairs {
		lows = append(lows, low)
	}
	sort.Strings(lows)
	pairDoc := om()
	for _, low := range lows {
		pairDoc.set(low, contactSoundTable(pairs[low]))
	}
	fmt.Printf("[contact-sounds] %d rows, %d of one material\n", count, len(properties))
	doc := om("version", 1, "level", "mp_006cq", "notes", contactSoundsNotes, "pairs", pairDoc, "properties", contactSoundTable(properties))
	return []audioFile{{"common/fx/contact-sounds.json", append(pyDump(doc, true), '\n')}}, nil
}

func contactSoundTable(rows map[string]*omap) *omap {
	keys := []string{}
	for k := range rows {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := om()
	for _, k := range keys {
		out.set(k, rows[k])
	}
	return out
}

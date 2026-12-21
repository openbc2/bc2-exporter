package main

import (
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"

	"bc2export/internal/opusenc"

	"github.com/kazzmir/opus-go/ogg"
	"github.com/kazzmir/opus-go/resample"
)

// Source lists (rel only; nothing is compared with a pin) of the JS builders build-incoming-vo-audio.js, build-bullet-flyby-audio.js, build-audio-data.js.

const b1IncomingPinText = `
EN/MP/Assault/VOMP_USAssault_Alert_Incoming_Grenade_S_01_wave.wav
EN/MP/Assault/VOMP_USAssault_Alert_Incoming_Grenade_S_02_wave.wav
EN/MP/Assault/VOMP_USAssault_Alert_Incoming_Grenade_S_03_wave.wav
EN/MP/Demolition/VOMP_USDemolition_Alert_Incoming_Grenade_S_01_wave.wav
EN/MP/Demolition/VOMP_USDemolition_Alert_Incoming_Grenade_S_02_wave.wav
EN/MP/Demolition/VOMP_USDemolition_Alert_Incoming_Grenade_S_03_wave.wav
EN/MP/Support/VOMP_USSupport_Alert_Incoming_Grenade_S_01_wave.wav
EN/MP/Support/VOMP_USSupport_Alert_Incoming_Grenade_S_02_wave.wav
EN/MP/Support/VOMP_USSupport_Alert_Incoming_Grenade_S_03_wave.wav
EN/MP/Recon/VOMP_USRecon_Alert_Incoming_Grenade_S_01_wave.wav
EN/MP/Recon/VOMP_USRecon_Alert_Incoming_Grenade_S_02_wave.wav
EN/MP/Recon/VOMP_USRecon_Alert_Incoming_Grenade_S_03_wave.wav
Common/MP/RU/Assault/VOMP_RUAssault_Alert_Incoming_Grenade_S_01_wave.wav
Common/MP/RU/Assault/VOMP_RUAssault_Alert_Incoming_Grenade_S_02_wave.wav
Common/MP/RU/Assault/VOMP_RUAssault_Alert_Incoming_Grenade_S_03_wave.wav
Common/MP/RU/Demolition/VOMP_RUDemolition_Alert_Incoming_Grenade_S_01_wave.wav
Common/MP/RU/Demolition/VOMP_RUDemolition_Alert_Incoming_Grenade_S_02_wave.wav
Common/MP/RU/Demolition/VOMP_RUDemolition_Alert_Incoming_Grenade_S_03_wave.wav
Common/MP/RU/Support/VOMP_RUSupport_Alert_Incoming_Grenade_S_01_wave.wav
Common/MP/RU/Support/VOMP_RUSupport_Alert_Incoming_Grenade_S_02_wave.wav
Common/MP/RU/Support/VOMP_RUSupport_Alert_Incoming_Grenade_S_03_wave.wav
Common/MP/RU/Recon/VOMP_RURecon_Alert_Incoming_Grenade_S_01_wave.wav
Common/MP/RU/Recon/VOMP_RURecon_Alert_Incoming_Grenade_S_02_wave.wav
Common/MP/RU/Recon/VOMP_RURecon_Alert_Incoming_Grenade_S_03_wave.wav
`

const b1FlybyPinText = `
Bullet_Fly_By_Crack_01_Wave.wav
Bullet_Fly_By_Crack_02_Wave.wav
Bullet_Fly_By_Crack_03_Wave.wav
Bullet_Fly_By_Crack_04_Wave.wav
Bullet_Fly_By_Crack_05_Wave.wav
Bullet_Fly_By_Crack_06_Wave.wav
Bullet_Fly_By_Crack_07_Wave.wav
Bullet_Fly_By_Crack_08_Wave.wav
Bullet_Fly_By_Crack_09_Wave.wav
Bullet_Fly_By_Crack_10_Wave.wav
Bullet_Fly_By_Crack_11_Wave.wav
Bullet_Fly_By_Crack_12_Wave.wav
Bullet_Fly_By_Crack_13_Wave.wav
Bullet_Fly_By_Crack_14_Wave.wav
Bullet_Fly_By_Crack_15_Wave.wav
Bullet_Fly_By_Crack_16_Wave.wav
Bullet_Fly_By_Crack_17_Wave.wav
Bullet_Fly_By_Crack_18_Wave.wav
Bullet_Fly_By_Crack_19_Wave.wav
Bullet_Fly_By_Crack_20_Wave.wav
Bullet_Fly_By_Crack_21_Wave.wav
Bullet_Fly_By_Crack_22_Wave.wav
Bullet_Fly_By_Crack_23_Wave.wav
Bullet_Fly_By_Crack_24_Wave.wav
Bullet_Fly_By_Crack_25_Wave.wav
Bullet_Flyby_01_Wave.wav
Bullet_Flyby_02_Wave.wav
Bullet_Flyby_03_Wave.wav
Bullet_Flyby_04_Wave.wav
Bullet_Flyby_05_Wave.wav
Bullet_Flyby_06_Wave.wav
Bullet_Flyby_07_Wave.wav
Bullet_Flyby_08_Wave.wav
Bullet_Flyby_09_Wave.wav
Bullet_Flyby_10_Wave.wav
Bullet_Flyby_11_Wave.wav
Bullet_Flyby_12_Wave.wav
Bullet_Flyby_13_Wave.wav
Bullet_Flyby_14_Wave.wav
Bullet_Flyby_15_Wave.wav
Bullet_Flyby_16_Wave.wav
Bullet_Flyby_17_Wave.wav
Bullet_Flyby_18_Wave.wav
Bullet_Flyby_19_Wave.wav
Bullet_Flyby_20_Wave.wav
Bullet_Flyby_21_Wave.wav
Bullet_Flyby_22_Wave.wav
Bullet_Flyby_23_Wave.wav
Bullet_Flyby_24_Wave.wav
Bullet_Flyby_25_Wave.wav
`

const b1AudioPinText = `
Footsteps/Sand/walk_Sand_01_Wave.wav
Footsteps/Sand/walk_Sand_02_Wave.wav
Footsteps/Sand/walk_Sand_03_Wave.wav
Footsteps/Sand/walk_Sand_04_Wave.wav
Footsteps/Sand/sprint_Sand_01_Wave.wav
Footsteps/Sand/sprint_Sand_02_Wave.wav
Footsteps/Sand/sprint_Sand_03_Wave.wav
Footsteps/Sand/sprint_Sand_04_Wave.wav
Footsteps/Tarmac/Walk_Tarmac_01_Wave.wav
Footsteps/Tarmac/Walk_Tarmac_02_Wave.wav
Footsteps/Tarmac/Walk_Tarmac_03_Wave.wav
Footsteps/Tarmac/Walk_Tarmac_04_Wave.wav
Footsteps/Tarmac/Sprint_Tarmac_01_Wave.wav
Footsteps/Tarmac/Sprint_Tarmac_02_Wave.wav
Footsteps/Tarmac/Sprint_Tarmac_03_Wave.wav
Footsteps/Tarmac/Sprint_Tarmac_04_Wave.wav
Footsteps/Dirt/Walk_Dirt_01_wave.wav
Footsteps/Dirt/Walk_Dirt_02_wave.wav
Footsteps/Dirt/Walk_Dirt_03_wave.wav
Footsteps/Dirt/Walk_Dirt_04_wave.wav
Footsteps/Dirt/Sprint_Dirt_01_Wave.wav
Footsteps/Dirt/Sprint_Dirt_02_Wave.wav
Footsteps/Dirt/Sprint_Dirt_03_Wave.wav
Footsteps/Dirt/Sprint_Dirt_04_Wave.wav
Footsteps/Ladder/Climb_Ladder_01_Wave.wav
Footsteps/Ladder/Climb_Ladder_02_Wave.wav
Footsteps/Ladder/Climb_Ladder_03_Wave.wav
Footsteps/Ladder/Climb_Ladder_04_Wave.wav
Footsteps/Ladder/Climb_Ladder_05_Wave.wav
Footsteps/Ladder/Climb_Ladder_06_Wave.wav
Footsteps/Ladder/Climb_Ladder_07_Wave.wav
Footsteps/Ladder/Climb_Ladder_08_Wave.wav
Footsteps/Ladder/Climb_Ladder_09_Wave.wav
Footsteps/Ladder/Climb_Ladder_10_Wave.wav
Footsteps/Ladder/Climb_Ladder_11_Wave.wav
Footsteps/Ladder/Climb_Ladder_12_Wave.wav
Footsteps/Ladder/Climb_Ladder_13_Wave.wav
Footsteps/Ladder/Climb_Ladder_14_Wave.wav
Clothing/Clothes_Land_01_Wave.wav
Clothing/Clothes_Land_02_Wave.wav
Clothing/Clothes_Land_03_Wave.wav
Clothing/Character_Jump_1_Wave.wav
Clothing/Character_Jump_2_Wave.wav
Clothing/Character_Jump_3_Wave.wav
`

// ---- local helpers of the b1 packs (drone-radio, announcer, incoming-vo, bullet-flyby, audio-data)
//
// The shared audio API fixes a pack's folder to common/<pack>-audio/ and prepare() encodes at the default 96k "audio"; these five
// packs live in common/<dir>/ (drone-radio, announcer, incoming-vo, bullet-flyby, audio) and two of them use other bitrates, so
// they carry their own folder name and encoder call.

// b1Pins reads a source list (one rel per line) and puts prefix before every rel (rel below sound/wav/Sound/, no "Sound/" in prefix).
func b1Pins(text, prefix string) []apin {
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		lines = append(lines, prefix+l)
	}
	return parsePinText(strings.Join(lines, "\n"))
}

// b1Seconds is wavInfo() of the JS builders: Math.round(dataBytes / (2 * channels) / rate * 1000) / 1000 of a 16-bit PCM WAV.
func b1Seconds(buf []byte) (sec float64, ch, rate int, err error) {
	if len(buf) < 12 || string(buf[0:4]) != "RIFF" || string(buf[8:12]) != "WAVE" {
		return 0, 0, 0, fmt.Errorf("not a RIFF WAVE")
	}
	u16 := func(o int) int { return int(buf[o]) | int(buf[o+1])<<8 }
	u32 := func(o int) int { return u16(o) | u16(o+2)<<16 }
	tag, bits := 0, 0
	haveFmt := false
	for o := 12; o+8 <= len(buf); {
		id, size := string(buf[o:o+4]), u32(o+4)
		if id == "fmt " {
			tag, ch, rate, bits, haveFmt = u16(o+8), u16(o+10), u32(o+12), u16(o+22), true
		}
		if id == "data" {
			if !haveFmt || tag != 1 || bits != 16 {
				return 0, 0, 0, fmt.Errorf("not 16-bit PCM")
			}
			n := size
			if len(buf)-o-8 < n {
				n = len(buf) - o - 8
			}
			return floorHalf(float64(n)/float64(2*ch)/float64(rate)*1000) / 1000, ch, rate, nil
		}
		o += 8 + size + (size & 1)
	}
	return 0, 0, 0, fmt.Errorf("no data chunk")
}

// floorHalf is Math.round.
func floorHalf(x float64) float64 { return float64(int64(x + 0.5)) }

// b1Encode encodes a WAV with the given options; mono48 first makes the WAV 48 kHz mono (ffmpeg -ac 1 -ar 48000).
func b1Encode(wav []byte, opt opusenc.Options, mono48 bool) ([]byte, error) {
	if !mono48 {
		return opusenc.EncodeWAV(wav, opt)
	}
	p, err := opusenc.ParseWAV(wav)
	if err != nil {
		return nil, err
	}
	if p.Channels != 1 {
		return nil, fmt.Errorf("mono48: %d channels", p.Channels)
	}
	if p.Rate != ogg.OpusSampleRateHz {
		p = &opusenc.PCM{Rate: ogg.OpusSampleRateHz, Channels: 1, Samples: resample.Int16(p.Samples, 1, p.Rate, ogg.OpusSampleRateHz)}
	}
	return opusenc.Encode(p, opt)
}

// b1Prepare is audioCtx.prepare with encoder options.
func b1Prepare(a *audioCtx, pins []apin, opt func(i int) opusenc.Options, mono48 bool) ([]*srcWav, error) {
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
					op, err = b1Encode(w, opt(i), mono48)
				}
				out[i], errs[i] = newSrcWav(p, w, info, op), err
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

// b1ListWaves lists the Wave sources below sound/wav/<dir>/ (direct children only), as rel below sound/wav/ in the original case,
// sorted like JS Array.sort() (UTF-16 order). Names are taken from the Wave records of the archives (the export's file names).
func b1ListWaves(a *audioCtx, dir string) []string {
	prefix := strings.ToLower(dir) + "/"
	seen := map[string]bool{}
	var out []string
	add := func(st *sStore, only func(string) bool) {
		for _, r := range st.ofType("Wave") {
			name := r.e.Name
			if only != nil && !only(name) {
				continue
			}
			rel := safeRel(name[:len(name)-4]) + ".wav"
			low := strings.ToLower(rel)
			if !strings.HasPrefix(low, prefix) || strings.Contains(low[len(prefix):], "/") || seen[low] {
				continue
			}
			seen[low] = true
			out = append(out, rel)
		}
	}
	add(a.sc.store, nil)
	add(a.sc.extra, func(n string) bool { return !a.sc.store.has(n) })
	sort.Strings(out)
	return out
}

// b1PrepareKnown encodes already decoded sources (WAVs in known, keyed by rel) in parallel with per-source options.
func b1PrepareKnown(pins []apin, opt func(i int) opusenc.Options, known map[string][]byte, mono48 bool) ([][]byte, error) {
	out := make([][]byte, len(pins))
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
				out[i], errs[i] = b1Encode(known[pins[i].rel], opt(i), mono48)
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

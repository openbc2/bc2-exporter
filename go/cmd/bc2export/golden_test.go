package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"bc2export/internal/opusenc"
)

func TestDecodeGolden(t *testing.T) {
	out := os.Getenv("BC2_GOLDEN_OUT")
	if out == "" {
		t.Skip("set BC2_GOLDEN_OUT to write reference PCM")
	}
	data := os.Getenv("BC2_DATA")
	if data == "" {
		t.Fatal("set BC2_DATA to the exported data directory")
	}

	// Fire waves come from Arica's world/sounds.json. The other waves
	// come from their corresponding common/<pack>/manifest.json.
	sources := []string{
		"arica/world/sounds/Weapons__Handheld__RU_rif_AEK971__RU_rif_AEK971_Fire_Loop_Distant_1_Wave.opus",
		"arica/world/sounds/Weapons__Handheld__US_sni_M24__US_sni_M24_fire_close_01_Wave.opus",
		"common/animsound/weapons__handheld__ru_rif_aek971__ru_rif_aek-971_reload_1p_wave.opus",
		"common/bullet-flyby/Bullet_Fly_By_Crack_01_Wave.opus",
		"common/fx/Bullet_Impact_Concrete_01_Wave.opus",
	}
	type entry struct {
		File       string `json:"file"`
		Source     string `json:"source"`
		SampleRate int    `json:"sample_rate"`
		Channels   int    `json:"channels"`
		Frames     int    `json:"frames"`
	}

	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := make([]entry, 0, len(sources))
	for _, source := range sources {
		encoded, err := os.ReadFile(filepath.Join(data, filepath.FromSlash(source)))
		if err != nil {
			t.Fatal(err)
		}
		pcm, err := opusenc.Decode(encoded)
		if err != nil {
			t.Fatalf("decode %s: %v", source, err)
		}
		if (pcm.Channels != 1 && pcm.Channels != 2) || len(pcm.Samples) == 0 || len(pcm.Samples)%pcm.Channels != 0 {
			t.Fatalf("%s: invalid PCM with %d channels and %d samples", source, pcm.Channels, len(pcm.Samples))
		}
		name := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source)) + ".wav"
		if err := writeWav(filepath.Join(out, name), pcm.Samples, pcm.Channels, pcm.Rate, nil); err != nil {
			t.Fatal(err)
		}
		frames := len(pcm.Samples) / pcm.Channels
		manifest = append(manifest, entry{
			File:       name,
			Source:     source,
			SampleRate: pcm.Rate,
			Channels:   pcm.Channels,
			Frames:     frames,
		})
		t.Logf("%s | %d Hz | %d channels | %d frames", name, pcm.Rate, pcm.Channels, frames)
	}
	metadata, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "manifest.json"), append(metadata, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

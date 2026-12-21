package main

// The English string table of the Rust port (OpenBC2, bc2_data::localization):
//   <out>/common/loc/language_english_normal.bin   Localization/bin/language_english_normal.bin of the game, byte for byte (the original binary,
//                                                  no re-encoding; layout in bc2_original_mechanics.md, read by the Rust client)
// Run: bc2export audio --only locrust --out <data root>.

import "fmt"

func init() {
	registerAudioPack(audioPack{name: "locrust", dir: "common/loc", build: buildLocRust})
}

const locEnglishGamePath = "localization/bin/language_english_normal.bin"

func buildLocRust(a *audioCtx) ([]audioFile, error) {
	rec := a.sc.store.index[locEnglishGamePath]
	if rec == nil {
		return nil, fmt.Errorf("%s: not in the game archives", locEnglishGamePath)
	}
	data, err := rec.read()
	if err != nil {
		return nil, err
	}
	fmt.Printf("[locrust] language_english_normal.bin %d bytes\n", len(data))
	return []audioFile{{"common/loc/language_english_normal.bin", data}}, nil
}

package main

// The menu-music pack: the decoded main-menu music WAV (read by the earlier browser prototype), written as the
// sound step writes it: common/menu-music/Main_Menu_Music_Drone_Wave.wav. The wave lives in the menu archive
// (Dist/win32/menu/main/mainmenu-00.fbrb), not in a level's, so the pack opens that archive as its own sound store.

func init() {
	registerAudioPack(audioPack{name: "menu-music", dir: "common/menu-music", build: buildMenuMusic})
}

const (
	menuMusicRel     = "Sound/Music/Rome/Menu_and_Loading/Main_Menu_Music_Drone_Wave.wav"
	menuMusicArchive = "Dist/win32/menu/main/mainmenu-00.fbrb"
)

func buildMenuMusic(a *audioCtx) ([]audioFile, error) {
	store, err := openSoundStore(a.sc.game, []string{menuMusicArchive})
	if err != nil {
		return nil, err
	}
	empty, err := openSoundStore(a.sc.game, nil)
	if err != nil {
		return nil, err
	}
	sc := *a.sc
	sc.store, sc.extra = store, empty
	sc.fetcher = newSoundFetcher(store, empty)
	sc.reached, sc.own = map[string]bool{}, map[string]bool{}
	b := &audioCtx{out: a.out, mapID: a.mapID, sc: &sc, tasks: map[string]*sTask{}}
	w, _, err := b.decodeWaveToWav(menuMusicRel)
	if err != nil {
		return nil, err
	}
	return []audioFile{{rel: "common/menu-music/Main_Menu_Music_Drone_Wave.wav", data: w}}, nil
}

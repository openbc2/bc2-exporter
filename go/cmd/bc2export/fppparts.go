package main

// `bc2export fpp --only <part>[,<part>]`: the parts of the fpp family besides the weapon packs. Parts:
//   textures      knife / c4 / defibrillator / motionsensor texture copies (+ their PROVENANCE)
//   fpp-textures  data/common/fpp-textures
//   optic         data/common/fpp-optics/{kobra,acog}
//   ladder        data/common/fpp-ladder.{json,bin}
//   sprint        data/common/fpp-sprint.{json,bin}
//   zoomfire      data/common/fpp-zoomfire/zoomfire.{json,bin}
// (death-3p and ladder-3p are not here: they read soldiers.json of the earlier browser prototype, not the game.)

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type fppPart struct {
	name  string
	build func(c *fppCtx, out, repo string) ([]fppOut, error)
}

var fppParts = []fppPart{
	{"textures", fppPartTextures},
	{"fpp-textures", fppPartTextures2},
	{"optic", fppPartOptic},
	{"ladder", fppPartLadder},
	{"swim", fppPartSwim},
	{"sprint", fppPartSprint},
	{"zoomfire", fppPartZoomFire},
	{"camera-deltas", fppPartCameraDeltas},
	{"arms", fppPartArms},
}

func runFppParts(game, mapName, out, repo, only string) error {
	start := time.Now()
	var sel []fppPart
	for _, n := range strings.Split(only, ",") {
		n = strings.TrimSpace(n)
		found := false
		for _, p := range fppParts {
			if p.name == n {
				sel = append(sel, p)
				found = true
			}
		}
		if !found {
			return fmt.Errorf("unknown fpp part %q", n)
		}
	}
	c, err := newFppCtx(game, mapName)
	if err == nil {
		err = c.withOrig(mapName)
	}
	if err != nil {
		return err
	}
	fmt.Printf("fpp: archives open in %.1fs\n", time.Since(start).Seconds())
	failed := 0
	for _, p := range sel {
		t0 := time.Now()
		files, err := p.build(c, out, repo)
		if err != nil {
			fmt.Printf("fpp %-13s FAILED %v\n", p.name, err)
			failed++
			continue
		}
		total := 0
		for _, f := range files {
			path := filepath.Join(out, filepath.FromSlash(f.rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, f.data, 0o644); err != nil {
				return err
			}
			total += len(f.data)
		}
		fmt.Printf("fpp %-13s %3d files %9d bytes  %.2fs\n", p.name, len(files), total, time.Since(t0).Seconds())
	}
	if s := c.orig.TexSummary(); s != "" {
		fmt.Println(s)
	}
	if failed > 0 {
		return fmt.Errorf("%d parts failed", failed)
	}
	return nil
}

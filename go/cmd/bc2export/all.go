package main

import (
	"fmt"
	"time"
)

// runAll is `bc2export all`: every export step in dependency order, one line per step with its time, stopping at the first error.
func runAll(game, mapName, out string, workers int, allSound bool) error {
	steps := []struct {
		name string
		run  func() error
	}{
		{"dbx", func() error { return runExport(game, mapName, out, workers) }},
		{"textures", func() error { return runTextures(game, mapName, out) }},
		{"materials", func() error { return runMaterials(game, mapName, out) }},
		{"meshes", func() error { return runMeshes(game, mapName, out) }},
		{"level", func() error { return runLevel(game, mapName, out) }},
		{"misc", func() error { return runMisc(game, mapName, out) }},
		{"terrain", func() error { return runTerrain(game, mapName, out) }},
		{"physics", func() error { return runPhysics(game, mapName, out) }},
		{"anim", func() error { return runAnim(game, mapName, out) }},
		{"sound", func() error { return runSound(game, mapName, out, soundOpts{allSound: allSound}) }},
	}
	total := time.Now()
	for i, s := range steps {
		t0 := time.Now()
		fmt.Printf("== [%d/%d] %s ...\n", i+1, len(steps), s.name)
		if err := s.run(); err != nil {
			fmt.Printf("== [%d/%d] %s FAILED after %.1fs\n", i+1, len(steps), s.name, time.Since(t0).Seconds())
			return fmt.Errorf("%s: %w", s.name, err)
		}
		fmt.Printf("== [%d/%d] %s done in %.1fs\n", i+1, len(steps), s.name, time.Since(t0).Seconds())
	}
	fmt.Printf("== all steps done in %.1fs\n", time.Since(total).Seconds())
	return nil
}

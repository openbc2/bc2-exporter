package main

import "testing"

// Only a cube slot with a texture of its own counts: the level probe's slot has none, a 2D slot is no cube.
func TestMaterialCubePaths(t *testing.T) {
	file := `{"programs":[{"name":"ps7","samplers":[{"slot":1,"dim":"cube"},{"slot":2,"dim":"2d"},{"slot":5,"dim":"cube"}]}],
	"states":{"3":{"textures":[{"register":2,"path":"A/Albedo"},{"register":5,"path":"A/Own"}]}},
	"materials":[{"variants":[{"ps":7,"ps_state":3},{"ps":8,"ps_state":3}]}]}`
	paths := map[string]string{}
	if err := mcPaths([]byte(file), paths); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 || paths["a/own"] != "A/Own" {
		t.Fatalf("paths %v", paths)
	}
}

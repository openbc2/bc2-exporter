package main

// The cube maps materials name themselves: every PS sampler of dim cube whose ps_state binds a texture (the eyeballs' TestEyeEnvmap, the
// weapon metals' EnvMap_Color01, ...). The level's own probe is not one of them: its sampler, `outdoorLightReflectionEnvmap`, has no texture
// in any state (worldenvcube.go writes it).
//   <out>/common/material-cubes/<Name>.dds            all six faces with their mips (itexture.ToDDS, face-major, DDSCAPS2_CUBEMAP_ALLFACES)
//   <out>/common/material-cubes/material-cubes.json   {version, cubes: {game path: {file, format, size, mips, srgb}}}
// Run: bc2export material-cubes --game <BC2 folder> --out <rust data root>   (player step `rust-material-cubes`, after rust-material-programs:
// the paths are read from <out>/<map>/world/material_programs*.json)
// Reader: OpenBC2 crates/bc2-data/src/material_cubes.rs. The other texture folders are left as they are (there L8 / BGRA8 textures are PNGs
// of the first face).

import (
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"bc2export/internal/glb"
)

func init() { registerPort("material-cubes", runMaterialCubes) }

type mcPrograms struct {
	Materials []struct {
		Variants []struct {
			PS      int `json:"ps"`
			PSState int `json:"ps_state"`
		} `json:"variants"`
	} `json:"materials"`
	States map[string]struct {
		Textures []struct {
			Register int    `json:"register"`
			Path     string `json:"path"`
		} `json:"textures"`
	} `json:"states"`
	Programs []struct {
		Name     string `json:"name"`
		Samplers []struct {
			Slot int    `json:"slot"`
			Dim  string `json:"dim"`
		} `json:"samplers"`
	} `json:"programs"`
}

// mcPaths adds the textures at the cube slots of one material_programs file: lower-case path -> path.
func mcPaths(data []byte, paths map[string]string) error {
	var file mcPrograms
	if err := json.Unmarshal(data, &file); err != nil {
		return err
	}
	cubes := map[string][]int{}
	for _, p := range file.Programs {
		for _, s := range p.Samplers {
			if s.Dim == "cube" {
				cubes[p.Name] = append(cubes[p.Name], s.Slot)
			}
		}
	}
	for _, m := range file.Materials {
		for _, v := range m.Variants {
			for _, slot := range cubes[fmt.Sprintf("ps%d", v.PS)] {
				for _, t := range file.States[fmt.Sprint(v.PSState)].Textures {
					if t.Register == slot {
						paths[strings.ToLower(t.Path)] = t.Path
					}
				}
			}
		}
	}
	return nil
}

func runMaterialCubes(args []string) error {
	fs := flag.NewFlagSet("material-cubes", flag.ExitOnError)
	game := fs.String("game", defaultGame, "game folder")
	out := fs.String("out", "", "data root of set B (receives common/material-cubes/)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("material-cubes: need --out <rust data root>")
	}
	files, err := filepath.Glob(filepath.Join(*out, "*", "world", "material_programs*.json"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("material-cubes: no <map>/world/material_programs*.json under %s", *out)
	}
	paths := map[string]string{}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if err := mcPaths(data, paths); err != nil {
			return fmt.Errorf("material-cubes: %s: %w", f, err)
		}
	}
	keys := []string{}
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	c, err := newCtx(*game, "arica", *out)
	if err != nil {
		return err
	}
	lib := &solTextures{st: c.st, rows: map[string]*solTexRow{}}
	folder := filepath.Join(*out, "common", "material-cubes")
	cubes := glb.NewObj()
	for _, k := range keys {
		path := paths[k]
		row := lib.row(path)
		if row == nil {
			fmt.Printf("[material-cubes] %s: not in the archives, left out\n", path)
			continue
		}
		if binary.LittleEndian.Uint32(row.dds[112:])&ddsCaps2Cubemap == 0 {
			fmt.Printf("[material-cubes] %s: not a cube map, left out\n", path)
			continue
		}
		name := path[strings.LastIndex(path, "/")+1:] + ".dds"
		if err := writeFileMk(filepath.Join(folder, name), row.dds); err != nil {
			return err
		}
		size, mips := int(binary.LittleEndian.Uint32(row.dds[16:])), int(binary.LittleEndian.Uint32(row.dds[28:]))
		cubes.Set(path, glb.NewObj("file", name, "format", row.kind, "size", size, "mips", mips, "srgb", row.srgb))
		fmt.Printf("[material-cubes] %s %s %d px %d mips srgb %v %d bytes\n", path, row.kind, size, mips, row.srgb, len(row.dds))
	}
	return writeFileMk(filepath.Join(folder, "material-cubes.json"), glb.Marshal(glb.NewObj("version", 1, "cubes", cubes)))
}

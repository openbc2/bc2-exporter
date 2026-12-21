package main

// Frozen inputs that used to be read from the prototype (see frozen/README.md): destruction configs and the replays' kill-weapon keys.

import (
	"embed"
	"encoding/json"
	"fmt"
	"strings"
)

//go:embed frozen/*.json
var frozenFS embed.FS

// frozenDestructionConfig returns the embedded destruction_config_<level>.json.
func frozenDestructionConfig(level string) ([]byte, string, error) {
	name := "destruction_config_" + level + ".json"
	b, err := frozenFS.ReadFile("frozen/" + name)
	return b, "frozen/" + name, err
}

// frozenReplayKeys is the union of the embedded frozen/replay_keys_*.json lists.
func frozenReplayKeys() (map[string]bool, error) {
	ents, err := frozenFS.ReadDir("frozen")
	if err != nil {
		return nil, err
	}
	set := map[string]bool{}
	for _, e := range ents {
		if !strings.HasPrefix(e.Name(), "replay_keys_") {
			continue
		}
		b, err := frozenFS.ReadFile("frozen/" + e.Name())
		if err != nil {
			return nil, err
		}
		var keys []string
		if err := json.Unmarshal(b, &keys); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		for _, k := range keys {
			set[k] = true
		}
	}
	return set, nil
}

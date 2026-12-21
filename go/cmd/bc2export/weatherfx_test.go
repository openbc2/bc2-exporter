package main

import (
	"strings"
	"testing"
)

// The store index keys are lower case: an upper-case prefix in wxSources would match nothing, and the pack would only list it as missing.
func TestWeatherFxSourcesLowerCase(t *testing.T) {
	seen := map[string]bool{}
	for _, src := range wxSources {
		if seen[src.level] {
			t.Errorf("level %s listed twice", src.level)
		}
		seen[src.level] = true
		if len(src.effects)+len(src.sounds)+len(src.waves) == 0 {
			t.Errorf("level %s asks for nothing", src.level)
		}
		for _, list := range [][]string{src.effects, src.sounds, src.waves} {
			for _, p := range list {
				if p != strings.ToLower(p) || strings.HasSuffix(p, ".dbx") {
					t.Errorf("level %s: prefix %q must be a lower-case partition path without .dbx", src.level, p)
				}
			}
		}
	}
}

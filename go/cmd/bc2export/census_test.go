package main

import (
	"maps"
	"path/filepath"
	"slices"
	"testing"
)

func TestCensusCount(t *testing.T) {
	inventory := map[string]bool{"levels/a.dbx": false, "characters/b.dbx": false}
	rows, err := censusCount(filepath.Join("testdata", "census"), inventory)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d classes, want 2", len(rows))
	}
	one, two := rows[0], rows[1]
	if one.Type != "Fixture.One" || one.Instances != 3 || one.Partitions != 2 {
		t.Fatalf("first row: %+v", one)
	}
	if two.Type != "Fixture.Two" || two.Instances != 1 || two.Partitions != 1 || len(two.Fields) != 0 {
		t.Fatalf("second row: %+v", two)
	}
	if want := (map[string]int{"First": 2, "Second": 2}); !maps.Equal(one.Fields, want) {
		t.Errorf("fields = %v, want %v", one.Fields, want)
	}
	wantDirs := map[string]censusDir{
		"levels/":     {Instances: 2, Partitions: 1},
		"Characters/": {Instances: 1, Partitions: 1},
	}
	if !maps.Equal(one.TopLevelDirs, wantDirs) {
		t.Errorf("directories = %v, want %v", one.TopLevelDirs, wantDirs)
	}
	wantPaths := []string{"Characters/b.dbx", "levels/a.dbx"}
	if !slices.Equal(one.PartitionPaths, wantPaths) || !slices.Equal(one.Examples, wantPaths) {
		t.Errorf("partitions = %v, examples = %v, want %v", one.PartitionPaths, one.Examples, wantPaths)
	}
}

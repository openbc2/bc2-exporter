package main

import (
	"encoding/json"
	"os"
	"testing"
)

func TestQuadVehicleProjection(t *testing.T) {
	fe := os.Getenv("BC2_VEHICLE_TEST_FE")
	if fe == "" {
		t.Skip("set BC2_VEHICLE_TEST_FE to a decoded Arica export tree")
	}
	v := vhSpecs[0]
	if v.id != "quadbike" {
		t.Fatalf("first vehicle is %s, want quadbike", v.id)
	}
	path := v.dir + "/" + v.blueprint
	dbx, err := vhLoadDbx(fe, path)
	if err != nil {
		t.Fatal(err)
	}
	docs, err := vpDocuments(fe, "", v.id, path, dbx)
	if err != nil {
		t.Fatal(err)
	}
	byKey := make(map[string]map[string]any)
	for _, doc := range docs {
		byKey[doc.key] = doc.doc
	}
	seats, driving := byKey["seats"], byKey["driving"]
	for _, check := range []struct {
		doc   map[string]any
		group string
		count int
	}{
		{seats, "Entries", 2},
		{seats, "ExitPoints", 4},
		{seats, "Cameras", 3},
		{driving, "Wheels", 4},
		{driving, "Engines", 1},
		{byKey["damage"], "Parts", 10},
	} {
		records, ok := check.doc[check.group].([]vpRecord)
		if !ok || len(records) != check.count {
			t.Fatalf("%s: got %d records, want %d", check.group, len(records), check.count)
		}
		for _, record := range records {
			src, ok := record["source"].(vpSource)
			if !ok || src.GUID == "" || src.DBX == "" {
				t.Errorf("%s record has no provenance: %v", check.group, record["Name"])
			}
			if check.group != "Engines" {
				transform, ok := record["Transform"].([]json.Number)
				if !ok || len(transform) != 12 {
					t.Errorf("%s %s: got %d transform words, want 12", check.group, src.GUID, len(transform))
				}
			}
		}
	}
	for _, check := range []struct {
		doc, group, link string
	}{
		{"driving", "Wheels", "Config"},
		{"seats", "Cameras", "Camera"},
		{"seats", "Entries", "AIData"},
	} {
		doc := byKey[check.doc]
		records := map[vpSource]bool{}
		for _, r := range doc["Records"].([]vpRecord) {
			records[r["source"].(vpSource)] = true
		}
		for _, r := range doc[check.group].([]vpRecord) {
			if src, ok := r[check.link].(vpSource); !ok || !records[src] {
				t.Errorf("%v: unresolved %s", r["source"], check.link)
			}
		}
	}
}

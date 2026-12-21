package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNodeportRushSmall(t *testing.T) {
	node := func(name string) *cqNode { return &cqNode{Attrs: map[string]string{"name": name}} }
	text := func(name, value string) *cqNode {
		n := node(name)
		n.Text = &value
		return n
	}
	ref := func(name, value string) *cqNode {
		n := node(name)
		n.Attrs["ref"] = value
		return n
	}
	number := func(name, hex string) *cqNode {
		n := node(name)
		n.BEHex = &hex
		return n
	}
	boolean := func(name, hex string) *cqNode {
		n := node(name)
		n.BytesHex = &hex
		return n
	}
	children := func(name string, values ...*cqNode) *cqNode {
		n := node(name)
		n.Children = values
		return n
	}
	instance := func(guid, typ string, fields ...*cqNode) *cqNode {
		return &cqNode{Attrs: map[string]string{"guid": guid, "type": typ}, Children: fields}
	}
	edge := func(src, sourceEvent, dst, targetEvent string) *cqNode {
		return children("", ref("Source", src), children("SourceEvent", text("Name", sourceEvent)),
			ref("Target", dst), children("TargetEvent", text("Name", targetEvent)))
	}
	transform := node("Transform")
	transform.Float32 = []cqNum{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, -1.2346, 2, 3, 1}
	counter := func(guid, enabled string) *cqNode {
		return instance(guid, rushMulti, text("Name", guid), boolean("Enabled", enabled),
			number("TriggerAmount", "00000001"), number("OutputEventAmount", "00000001"))
	}
	instances := []*cqNode{
		instance("level", "Test.LevelData", children("EventConnections",
			edge("station1", "onDestroyed", "first", "Trigger"),
			edge("station2", "onDestroyed", "second", "Trigger"),
			edge("first", "OnTrigger", "def", "DestructBase"),
			edge("second", "OnTrigger", "def", "DestructBase"),
			edge("first", "OnTrigger", "second", "Enable"),
			edge("first", "OnTrigger", "area-delay", "Trigger"),
			edge("area-delay", "OnTrigger", "area", "Enable"),
			edge("arm", "OnInteraction", "fuse", "Trigger"),
			edge("fuse", "OnTrigger", "station1", "Destroy"),
		)),
		instance("att", rushLife, boolean("Attacker", "01"), text("TeamId", "Team1")),
		instance("def", rushLife, boolean("Attacker", "00"), text("TeamId", "Team2"), number("BaseCount", "00000002")),
		counter("first", "01"), counter("second", "00"),
		instance("station1", rushRefObj, transform), instance("station2", rushRefObj, transform),
		instance("marker", rushMarker, ref("StaticModel", "STATION1"), text("Sid", "A")),
		instance("arm", rushInter, text("InteractionEntityType", "IEArmSDK"), text("TeamId", "Team1")),
		instance("defuse", rushInter, text("InteractionEntityType", "IEDefuseSDK"), text("TeamId", "Team2")),
		instance("area-delay", rushDelay, boolean("Enabled", "01"), number("Delay", "3fc00000")),
		instance("fuse", rushDelay, number("Delay", "41200000")),
		instance("area", rushArea, boolean("Enabled", "00"), text("Team", "Team1"), text("Name", "Next area"),
			children("Geometry", ref("", "point")), number("TimeToReturn", "0000000a"), boolean("UseTeamRestriction", "01")),
		instance("point", cqTArea, transform, ref("Next", "point"), number("Height", "00000005")),
	}
	out := t.TempDir()
	path := filepath.Join(out, "fe", "mp_006", "dbx", "levels", "MP_006.dbx.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func() {
		t.Helper()
		raw, err := json.Marshal(cqFile{Tree: []*cqNode{{Children: instances}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if err := runRush([]string{"--map", "arica", "--out", out}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(out, "arica", "rush.json"))
	if err != nil {
		t.Fatal(err)
	}
	var facts struct {
		FuseS, ReturnS float64
		Stages         []struct {
			Name               string
			AttackerAreaDelayS *float64
			Stations           []struct {
				ID *string
				X  float64
			}
			CombatAreas struct {
				Team0 []struct {
					Name   string
					Height float64
				}
			}
		}
	}
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	if len(facts.Stages) != 2 || facts.FuseS != 10 || facts.ReturnS != 10 {
		t.Fatalf("unexpected stage count, fuse or return time: %+v", facts)
	}
	first, second := facts.Stages[0], facts.Stages[1]
	if first.Name != "first" || first.AttackerAreaDelayS != nil || len(first.CombatAreas.Team0) != 0 ||
		len(first.Stations) != 1 || first.Stations[0].ID == nil || *first.Stations[0].ID != "A" || first.Stations[0].X != -1.235 {
		t.Fatalf("unexpected first stage: %+v", first)
	}
	if second.Name != "second" || second.AttackerAreaDelayS == nil || *second.AttackerAreaDelayS != 1.5 ||
		len(second.CombatAreas.Team0) != 1 || second.CombatAreas.Team0[0].Name != "Next area" || second.CombatAreas.Team0[0].Height != 5 {
		t.Fatalf("unexpected second stage: %+v", second)
	}

	transform.Float32 = []cqNum{1}
	write()
	if err := runRush([]string{"--map", "arica", "--out", out}); err == nil || !strings.Contains(err.Error(), "Transform") {
		t.Fatalf("short transform: expected an error, got %v", err)
	}
}

func TestNodeportRushReal(t *testing.T) {
	roots := []string{os.Getenv("BC2_RUSH_FE")}
	if data := os.Getenv("BC2_DATA"); data != "" {
		roots = append(roots, filepath.Join(data, "fe", "mp_006"), filepath.Join(data, "fe", "arica"))
	}
	for _, fe := range roots {
		if fe == "" {
			continue
		}
		got, err := rushDoc(fe, "MP_006")
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join("..", "..", "..", "_ref", "facts", "arica", "rush.json"))
		if err != nil {
			t.Fatal(err)
		}
		want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
		if got != string(want) {
			i := 0
			for i < len(got) && i < len(want) && got[i] == want[i] {
				i++
			}
			t.Fatalf("Arica Rush differs at byte %d (got %d bytes, want %d)", i, len(got), len(want))
		}
		t.Logf("Arica Rush equal (%d bytes)", len(want))
		return
	}
	t.Skip("MP_006.dbx.json missing; set BC2_RUSH_FE or BC2_DATA to an export containing the Arica Rush level")
}

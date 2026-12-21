package main

import (
	"reflect"
	"testing"
)

const testManifest = "Signature x\r\nAuthorative\r\n\r\n" +
	"BundleSource game:levels/mp_006cq/level-00.fbrb\r\nBundleTarget package:levels/mp_006cq/level-00.fbrb\r\nBundleTarget game:levels/mp_006cq/level-00.fbrb\r\nBundleTarget game:levels/mp_common/level-00.fbrb\r\n\r\n" +
	"BundleSource game:levels/mp_006cq/terrain-00.fbrb\r\nBundleTarget package:levels/mp_006cq/terrain-00.fbrb\r\nBundleTarget game:levels/mp_006cq/terrain-00.fbrb\r\n\r\n" +
	"BundleSource game:levels/bc1_x/level-00.fbrb\r\nBundleTarget package:levels/bc1_x/level-00.fbrb\r\nBundleTarget package:levels/mp2_common/level-00.fbrb\r\nBundleTarget game:levels/mp_common/level-00.fbrb\r\n\r\n"

func TestParseManifest(t *testing.T) {
	m := parseManifest([]byte(testManifest))
	want := []string{"Package/levels/mp_006cq/level-00.fbrb", "Dist/win32/levels/mp_006cq/level-00.fbrb", "Dist/win32/levels/mp_common/level-00.fbrb"}
	if !reflect.DeepEqual(m["levels/mp_006cq/level-00.fbrb"], want) {
		t.Fatalf("%v", m)
	}
}

func TestBuildOrder(t *testing.T) {
	mft := parseManifest([]byte(testManifest))
	all := func(string) bool { return true }
	order, extra, err := buildOrder("mp_006cq", mft, all, &mapExc{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Package/levels/mp_006cq/level-00.fbrb", "Dist/win32/levels/mp_006cq/level-00.fbrb", "Dist/win32/levels/mp_common/level-00.fbrb",
		"Package/build_overlay-00.fbrb", "Dist/win32/overlay-00.fbrb", "Dist/win32/build_overlay-00.fbrb",
		"Package/levels/mp_006cq/terrain-00.fbrb", "Dist/win32/levels/mp_006cq/terrain-00.fbrb",
		"Package/vo-00.fbrb", "Dist/win32/vo-00.fbrb",
		"Package/levels/mp_006cq/vo/en-00.fbrb", "Dist/win32/levels/mp_006cq/vo/en-00.fbrb", "Package/levels/mp_common/vo/en-00.fbrb", "Dist/win32/levels/mp_common/vo/en-00.fbrb",
		"Package/streaming_sounds-00.fbrb", "Dist/win32/streaming_sounds-00.fbrb",
	}
	if !reflect.DeepEqual(order, want) || len(extra) != 4 {
		t.Fatalf("%v\n%v", order, extra)
	}
	// exceptions go around the overlay; missing files are dropped
	exc := &mapExc{}
	exc.OrderExtra.BeforeOverlay = []string{"Package/async/startup-00.fbrb"}
	exc.OrderExtra.AfterOverlay = []string{"Dist/win32/levels/sp_common/level-00.fbrb"}
	order, _, err = buildOrder("bc1_x", mft, func(p string) bool { return p != "Dist/win32/levels/bc1_x/level-00.fbrb" }, exc)
	if err != nil {
		t.Fatal(err)
	}
	if order[0] != "Package/levels/bc1_x/level-00.fbrb" || order[1] != "Package/levels/mp2_common/level-00.fbrb" || order[3] != "Package/async/startup-00.fbrb" || order[7] != "Dist/win32/levels/sp_common/level-00.fbrb" {
		t.Fatalf("%v", order)
	}
	if _, _, err := buildOrder("nope", mft, all, &mapExc{}); err == nil {
		t.Fatal("unknown level accepted")
	}
}

// A layer's archives keep the same relative order in every map: grouping the order of two maps that share a layer gives the same list.
func TestGroupLayers(t *testing.T) {
	a := []string{"Package/levels/m1/level-00.fbrb", "Dist/win32/levels/mp_common/level-00.fbrb", "Dist/win32/overlay-00.fbrb", "Package/levels/m1/terrain-00.fbrb", "Dist/win32/levels/mp_common/ingame-00.fbrb", "Package/vo-00.fbrb"}
	b := []string{"Package/levels/m2/level-00.fbrb", "Dist/win32/levels/mp_common/level-00.fbrb", "Dist/win32/overlay-00.fbrb", "Package/levels/m2/terrain-00.fbrb", "Dist/win32/levels/mp_common/ingame-00.fbrb", "Package/vo-00.fbrb"}
	la, of := groupLayers(a)
	lb, _ := groupLayers(b)
	if of["Package/vo-00.fbrb"] != "vo" || of["Dist/win32/overlay-00.fbrb"] != "overlay" || of["Package/levels/m1/terrain-00.fbrb"] != "m1" {
		t.Fatalf("%v", of)
	}
	if !reflect.DeepEqual(la[1], lb[1]) || la[1].Name != "mp_common" || len(la[1].Archives) != 2 {
		t.Fatalf("%v %v", la, lb)
	}
}


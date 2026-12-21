package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

const vhTestDbx = `{"tree":[{"tag":"partition","attrs":{"primaryInstance":"A0"},"children":[
{"tag":"instance","attrs":{"guid":"A0","type":"GameSharedResources.VehicleEntityData"},"children":[
 {"tag":"array","attrs":{"name":"Components"},"children":[{"tag":"item","attrs":{"ref":"b0"}}]},
 {"tag":"complex","attrs":{"name":"Transform"},"float32":[1,0,0,0,0,1,0,0,0,0,1,0,9,9,9,0]}]},
{"tag":"instance","attrs":{"guid":"B0","type":"GameSharedResources.VehicleComponentData"},"children":[
 {"tag":"field","attrs":{"name":"Name"},"text":"Chassis"},
 {"tag":"array","attrs":{"name":"HealthStates"},"children":[{"tag":"item","attrs":{"ref":"h0"}}]},
 {"tag":"array","attrs":{"name":"Components"},"children":[{"tag":"item","attrs":{"ref":"c0"}},{"tag":"item","attrs":{"ref":"w0"}}]}]},
{"tag":"instance","attrs":{"guid":"C0","type":"GameSharedResources.ChildComponentData"},"children":[
 {"tag":"field","attrs":{"name":"Name"},"text":"Turret Main"},
 {"tag":"complex","attrs":{"name":"Transform"},"float32":[1,0,0,-431602080,0,1,0,-431602080,0,0,1,-431602080,0,1.5,-0.25,-431602080]},
 {"tag":"field","attrs":{"name":"MovingBody","ref":"M0"}},
 {"tag":"array","attrs":{"name":"Components"},"children":[{"tag":"item","attrs":{"ref":"p0"}}]}]},
{"tag":"instance","attrs":{"guid":"m0","type":"GameSharedResources.ChildRotationBodyData"},"children":[
 {"tag":"field","attrs":{"name":"RotationAxis"},"int32":[0],"float32":[0]},
 {"tag":"field","attrs":{"name":"AngularConstraintMin"},"int32":[-1047789568],"float32":[-17.5]}]},
{"tag":"instance","attrs":{"guid":"P0","type":"GameSharedResources.PartComponentData"},"children":[
 {"tag":"field","attrs":{"name":"Name"},"text":"Hatch"},
 {"tag":"complex","attrs":{"name":"Transform"},"float32":[1,0,0,0,0,1,0,0,0,0,1,0,0.5,1,0,0]},
 {"tag":"array","attrs":{"name":"HealthStates"},"children":[{"tag":"item","attrs":{"ref":"h1"}},{"tag":"item","attrs":{"ref":"h2"}}]}]},
{"tag":"instance","attrs":{"guid":"W0","type":"GameSharedResources.WheelComponentData"},"children":[
 {"tag":"field","attrs":{"name":"Name"},"text":"Wheel"},{"tag":"field","attrs":{"name":"PhysicsType"},"text":"wptNormal"},
 {"tag":"complex","attrs":{"name":"Transform"},"float32":[1,0,0,0,0,1,0,0,0,0,1,0,0.5,0.25,1,0]}]},
{"tag":"instance","attrs":{"guid":"H0","type":"GameSharedResources.HealthStateData"},"children":[{"tag":"field","attrs":{"name":"MeshName"},"text":"body"}]},
{"tag":"instance","attrs":{"guid":"H1","type":"GameSharedResources.HealthStateData"},"children":[{"tag":"field","attrs":{"name":"MeshName"},"text":"Hatch"}]},
{"tag":"instance","attrs":{"guid":"H2","type":"GameSharedResources.HealthStateData"},"children":[{"tag":"field","attrs":{"name":"MeshName"},"text":"HatchBroken"}]}
]}]}`

func TestVehicleComponents(t *testing.T) {
	var doc map[string]any
	dec := json.NewDecoder(strings.NewReader(vhTestDbx))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	d := vhParseDbx(doc)
	root, comps, err := d.components()
	if err != nil || root != "a0" || len(comps) != 5 {
		t.Fatalf("components: root %q, %d, %v", root, len(comps), err)
	}
	by := map[string]*vhComp{}
	for _, c := range comps {
		by[c.guid] = c
	}
	// the entity's own Transform is not applied; the hatch position is the turret's plus its own
	if w := by["p0"].world; math.Abs(w[12]-0.5) > 1e-9 || math.Abs(w[13]-2.5) > 1e-9 || math.Abs(w[14]+0.25) > 1e-9 {
		t.Errorf("hatch world position %v", w[12:15])
	}
	c, how := vhJoinPart("Hatch", []float64{0, 0, 0}, comps)
	if c == nil || c.guid != "p0" || how != "MeshName" {
		t.Fatalf("join Hatch: %v %q", c, how)
	}
	if j := vhJoint(c, by); j == nil || j.guid != "c0" || j.moving != "rotation" {
		t.Errorf("hatch joint %v", j)
	} else if j.rotationAxis != json.Number("0") || j.constraintMin != json.Number("-17.5") || j.constraintMax != nil {
		t.Errorf("hatch joint axis and limits: %v, %v, %v", j.rotationAxis, j.constraintMin, j.constraintMax)
	}
	if c, _ := vhJoinPart("HatchBroken", []float64{0, 0, 0}, comps); c == nil || c.guid != "p0" {
		t.Errorf("a later health state does not join")
	}
	if c, how := vhJoinPart("Wheel_L", []float64{0.5, 0.25, 1}, comps); c == nil || c.guid != "w0" || how != "pivot" || vhJoint(c, by).moving != "wheel" {
		t.Errorf("pivot join: %v %q", c, how)
	}
	if c, _ := vhJoinPart("body", []float64{0, 0, 0}, comps); c == nil || vhJoint(c, by) != nil {
		t.Errorf("the chassis part has a joint")
	}
	if c, _ := vhJoinPart("nothing", []float64{7, 7, 7}, comps); c != nil {
		t.Errorf("unknown part joined to %s", c.guid)
	}
}

func TestVehicleJSON(t *testing.T) {
	b, err := vhJSON(vhObj{{"b", vhF(float32(0.1))}, {"a", []vhF{vhF(math.NaN()), 2}}})
	if err != nil || string(b) != "{\"b\":0.1,\"a\":[null,2]}\n" {
		t.Errorf("got %s %v", b, err)
	}
}

func TestVehicleWrapperPivots(t *testing.T) {
	names := []string{"Part_1", "Part_1_Dest"}
	// UAV_StationMesh_Havok: part names but no pivots stored -> no pivots, no error
	p, err := vhWrapperPivots("S", names, names, nil)
	if err != nil || len(p) != 0 {
		t.Errorf("empty vec3: %v %v", p, err)
	}
	p, err = vhWrapperPivots("S", names, names, [][]float64{{0, 1, 2}, {3, 4, 5}})
	if err != nil || len(p) != 2 || p["Part_1_Dest"][2] != 5 {
		t.Errorf("one pivot per part: %v %v", p, err)
	}
	if _, err := vhWrapperPivots("S", names, names, [][]float64{{0, 1, 2}}); err == nil {
		t.Error("a non-empty pivot list of the wrong length is accepted")
	}
	if _, err := vhWrapperPivots("S", names, []string{"Part_1"}, nil); err == nil {
		t.Error("a part name count mismatch is accepted")
	}
	if _, err := vhWrapperPivots("S", names, []string{"Part_1", "Other"}, nil); err == nil {
		t.Error("a part name mismatch is accepted")
	}
}

func TestVehicleSpecsUAV(t *testing.T) {
	want := map[string]string{"uav_helicopter": "Objects/Vehicles/Air/UAV/UAV", "uav_station": "Objects/Vehicles/Air/UAV/UAV_Station"}
	seen := map[string]bool{}
	for _, v := range vhSpecs {
		if seen[v.id] {
			t.Errorf("duplicate vehicle id %s", v.id)
		}
		seen[v.id] = true
		if bp, ok := want[v.id]; ok {
			if v.dir+"/"+v.blueprint != bp || v.tracksMesh != "" || len(v.huds) != 0 {
				t.Errorf("%s row: %+v", v.id, v)
			}
			delete(want, v.id)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing rows: %v", want)
	}
}

func TestVehiclesRow(t *testing.T) {
	for _, s := range playerSteps {
		if s.id == "vehicles" {
			if s.game || s.mb != playerDefaultMB || s.sub != "vehicles" || strings.Join(s.needs, " ") != "fe-arica fe-mp006-materials" {
				t.Errorf("vehicles row: %+v", s)
			}
			return
		}
	}
	t.Error("no vehicles row")
}

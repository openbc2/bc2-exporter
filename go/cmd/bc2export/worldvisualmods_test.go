package main

import "testing"

// A cut of Objects/Street_Objects/WindGenerator_t01v01_Br/WindGenerator_t01v01_Br_Propeller.dbx.json: two modifiers in list order, plus a
// plain object on another mesh.
const vmTestDbx = `{"tree":[{"tag":"partition","attrs":{"guid":"P","primaryInstance":"A"},"children":[
{"tag":"instance","attrs":{"guid":"A","type":"Entity.ObjectBlueprint"},"children":[]},
{"tag":"instance","attrs":{"guid":"B","type":"GameSharedResources.StaticModelEntityData"},"children":[
 {"tag":"field","attrs":{"ref":"objects/x/propeller_mesh/4c83425f-b5e4-11db-8240-d9d0c581a846","name":"Mesh"}},
 {"tag":"array","attrs":{"name":"VisualTransformModifiers"},"children":[{"tag":"item","attrs":{"ref":"c"}},{"tag":"item","attrs":{"ref":"d"}},{"tag":"item","attrs":{"ref":"e"}}]}]},
{"tag":"instance","attrs":{"guid":"C","type":"Entity.RotationVisualTransformModifierData"},"children":[
 {"tag":"field","attrs":{"name":"UseRandomTiming"},"bytes_hex":"01"},{"tag":"field","attrs":{"name":"RotationAxis"},"text":"raY"},
 {"tag":"field","attrs":{"name":"DegreesPerSecond"},"float32":[-14]},{"tag":"field","attrs":{"name":"IsStaticRotation"},"bytes_hex":"00"}]},
{"tag":"instance","attrs":{"guid":"D","type":"Entity.PingPongRotationVisualTransformModifierData"},"children":[
 {"tag":"field","attrs":{"name":"UseRandomTiming"},"bytes_hex":"01"},{"tag":"field","attrs":{"name":"RotationAxis"},"text":"raX"},
 {"tag":"field","attrs":{"name":"MinAngleInDegrees"},"float32":[-10]},{"tag":"field","attrs":{"name":"MaxAngleInDegrees"},"float32":[20]},
 {"tag":"field","attrs":{"name":"Frequency"},"float32":[0.0199999996]}]},
{"tag":"instance","attrs":{"guid":"E","type":"Entity.LinearMovementVisualTransformModifierData"},"children":[
 {"tag":"field","attrs":{"name":"UseRandomTiming"},"bytes_hex":"00"},
 {"tag":"complex","attrs":{"name":"MinOffset"},"float32":[0,-0.5,0,-431602080]},{"tag":"complex","attrs":{"name":"MaxOffset"},"float32":[0,0.5,0,-431602080]},
 {"tag":"field","attrs":{"name":"Frequency"},"float32":[0.2]}]},
{"tag":"instance","attrs":{"guid":"F","type":"GameSharedResources.StaticModelEntityData"},"children":[
 {"tag":"field","attrs":{"ref":"objects/x/base_mesh/4c83425f-b5e4-11db-8240-d9d0c581a846","name":"Mesh"}},
 {"tag":"array","attrs":{"name":"VisualTransformModifiers"},"text":""}]}
]}]}`

func TestVisualModsScan(t *testing.T) {
	objects, plain, err := vmScan([]byte(vmTestDbx), "Objects/X/Propeller.dbx.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 1 || objects[0].Mesh != "objects/x/propeller_mesh" || objects[0].Blueprint != "Objects/X/Propeller" {
		t.Fatalf("objects %+v", objects)
	}
	m := objects[0].Modifiers
	if len(m) != 3 || m[0].Type != "rotation" || m[1].Type != "ping_pong_rotation" || m[2].Type != "linear_movement" {
		t.Fatalf("modifiers %+v", m)
	}
	if m[0].Axis != "y" || *m[0].DegreesPerSec != -14 || *m[0].IsStatic || !m[0].UseRandomTiming {
		t.Fatalf("rotation %+v", m[0])
	}
	if m[1].Axis != "x" || *m[1].MinDeg != -10 || *m[1].MaxDeg != 20 || *m[1].Frequency != float64(float32(0.02)) {
		t.Fatalf("ping pong %+v", m[1])
	}
	if m[2].UseRandomTiming || m[2].MaxOffset[1] != 0.5 || m[2].MinOffset[1] != -0.5 || *m[2].Frequency != float64(float32(0.2)) {
		t.Fatalf("linear %+v", m[2])
	}
	if len(plain) != 1 || plain[0] != "objects/x/base_mesh" {
		t.Fatalf("plain %v", plain)
	}
}

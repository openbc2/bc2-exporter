package main

// The seats part of build_soldiers.py: a soldier in every seat of the replay vehicles, with a still seat clip per entry.

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

type solSeatTree struct {
	clip, mix, frame string
	upper, turret    bool
}

var solSeatVehicles = []struct{ model, blueprint string }{
	{"quadbike", "Objects/Vehicles/Land/QuadBike/QuadBike"},
	{"pwc", "Objects/Vehicles/Sea/PWC/PWC_test"},
	{"cobra", "Objects/Vehicles/Land/Cobra/Cobra"},
	{"humvee", "Objects/Vehicles/Land/Humvee/Humvee"},
	{"pbl", "Objects/Vehicles/Sea/Pbl/Pbl"},
	{"ah60", "Objects/Vehicles/Air/AH60/AH60"},
	{"mi24", "Objects/Vehicles/Air/Mi24/Mi24"},
}

var solSeatTrees = map[string]solSeatTree{
	"quadbike_driveranimtree":    {clip: "Animations/Vehicles/Land/Quadbike/DriverLeaning", frame: "middle"},
	"quadbike_passengeranimtree": {clip: "Animations/Vehicles/Land/Quadbike/Passenger1Idle", frame: "first", upper: true},
	"pwc_driveranimtree":         {clip: "Animations/Vehicles/Sea/PWC/3P/DriverLeaning", frame: "middle"},
	"pwc_passenger1animtree":     {clip: "Animations/Vehicles/Sea/PWC/3P/Passenger1Idle", frame: "first", upper: true},
	"vehicledriveranimtree":      {clip: "Animations/Vehicles/Land/Humvee/3P/DrivingPose", frame: "first"},
	"humvee_driveranimtree":      {clip: "Animations/Vehicles/Land/Humvee/3P/DrivingPose", frame: "first"},
	"vehiclegunneranimtree":      {clip: "Animations/Vehicles/Land/Humvee/3P/GunnerAim", frame: "middle", turret: true},
	"humvee_gunneranimtree":      {clip: "Animations/Vehicles/Land/Humvee/3P/GunnerAim", frame: "middle", turret: true},
	"humvee_passenger1animtree":  {clip: "Animations/Vehicles/Land/Humvee/3P/Passenger1Idle", frame: "all"},
	"humvee_passenger2animtree":  {clip: "Animations/Vehicles/Land/Humvee/3P/Passenger2Idle", frame: "all"},
	"vodnik_passenger2animtree":  {clip: "Animations/Vehicles/Land/Vodnik/3P/Passenger2Idle", frame: "all"},
	"pbl_driveranimtree":         {clip: "Animations/Vehicles/Sea/Pbl/3P/DrivingPose", frame: "first"},
	"pbl_gunner2animtree": {clip: "Animations/Vehicles/Sea/Pbl/3P/Gunner2Aim_low", mix: "Animations/Vehicles/Sea/Pbl/3P/Gunner2Aim_high",
		frame: "middle"},
	"ru_gmg_qlz87": {clip: "Animations/Weapons/Stationary/Ru_hmg_KORD/3P/Rotate360_low", mix: "Animations/Weapons/Stationary/Ru_hmg_KORD/3P/Rotate360_high",
		frame: "first", turret: true},
	"ah60_driveranimtree":     {clip: "Animations/Vehicles/Air/AH60/3P/FBX/DrivingPose", frame: "first"},
	"ah60_gunner1animtree":    {clip: "Animations/Vehicles/Air/AH60/3P/Gunner1/GunnerAim", frame: "middle"},
	"ah60_gunner2animtree":    {clip: "Animations/Vehicles/Air/AH60/3P/Gunner2/GunnerAim", frame: "middle"},
	"mi24_driveranimtree":     {clip: "Animations/Vehicles/Air/Mi24/DrivingPose", frame: "first"},
	"mi24_passenger1animtree": {clip: "Animations/Vehicles/Air/Mi24/Passenger1Idle", frame: "first"},
}

const solSeatUpperFrom = "Spine"

type solInstIndex struct {
	order  []string
	byGUID map[string]map[string]any
}

func solInstances(doc any) *solInstIndex {
	ix := &solInstIndex{byGUID: map[string]map[string]any{}}
	var walk func(n any)
	walk = func(n any) {
		m := asMap(n)
		if m == nil {
			return
		}
		if m["tag"] == "instance" {
			guid := strings.ToLower(asStr(asMap(m["attrs"])["guid"]))
			if _, ok := ix.byGUID[guid]; !ok {
				ix.order = append(ix.order, guid)
			}
			ix.byGUID[guid] = m
		}
		for _, ch := range wlList(m["children"]) {
			walk(ch)
		}
	}
	for _, root := range dbxTree(doc) {
		walk(root)
	}
	return ix
}

func solField(node map[string]any, name string) map[string]any {
	for _, ch := range wlList(node["children"]) {
		c := asMap(ch)
		if asStr(asMap(c["attrs"])["name"]) == name {
			return c
		}
	}
	return nil
}

func solMultiply(a, b []float64) []float64 {
	out := make([]float64, 0, 16)
	for c := 0; c < 4; c++ {
		for r := 0; r < 4; r++ {
			var s animSum
			for k := 0; k < 4; k++ {
				s.add(a[r+4*k] * b[k+4*c])
			}
			out = append(out, s.result())
		}
	}
	return out
}

func solSeatPoint(m, o []float64) []float64 {
	out := make([]float64, 3)
	for r := 0; r < 3; r++ {
		t := float64(m[r] * o[0])
		t = t + float64(m[4+r]*o[1])
		t = t + float64(m[8+r]*o[2])
		t = t + m[12+r]
		out[r] = pyRound(t, 5)
	}
	return out
}

type solSeatEntry struct {
	kind, name string
	matrix     []float64
	node       map[string]any
}

// seatEntries is seat_entries(): the entries of a vehicle blueprint in walk order, from the first export that has it.
func (b *solBuild) seatEntries(blueprint string) ([]solSeatEntry, error) {
	var src *solExport
	for _, e := range b.exports {
		if e.hasDbx(blueprint) {
			src = e
			break
		}
	}
	if src == nil {
		return nil, fmt.Errorf("no export has %s", blueprint)
	}
	doc, err := src.dbxDoc(blueprint)
	if err != nil {
		return nil, err
	}
	ix := solInstances(doc)
	rootGUID := ""
	for _, g := range ix.order {
		if asStr(asMap(ix.byGUID[g]["attrs"])["type"]) == "GameSharedResources.VehicleEntityData" {
			rootGUID = g
			break
		}
	}
	if rootGUID == "" {
		return nil, fmt.Errorf("%s: no VehicleEntityData", blueprint)
	}
	var found []solSeatEntry
	var walk func(guid string, parent []float64)
	walk = func(guid string, parent []float64) {
		node := ix.byGUID[guid]
		typ := asStr(asMap(node["attrs"])["type"])
		kind := typ[strings.LastIndex(typ, ".")+1:]
		matrix := parent
		if tr := solField(node, "Transform"); guid != rootGUID && tr != nil && tr["float32"] != nil {
			v := solFloats(tr["float32"])
			matrix = solMultiply(parent, []float64{v[0], v[1], v[2], 0, v[4], v[5], v[6], 0, v[8], v[9], v[10], 0, v[12], v[13], v[14], 1})
		}
		if kind == "PlayerEntryComponentData" || kind == "SoldierEntryComponentData" {
			name := ""
			if f := solField(node, "Name"); f != nil {
				name, _ = f["text"].(string)
			}
			found = append(found, solSeatEntry{kind, name, matrix, node})
		}
		if field := solField(node, "Components"); field != nil {
			for _, item := range wlList(field["children"]) {
				ref := strings.ToLower(asStr(asMap(asMap(item)["attrs"])["ref"]))
				if _, ok := ix.byGUID[ref]; ok {
					walk(ref, matrix)
				}
			}
		}
	}
	walk(rootGUID, []float64{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1})
	return found, nil
}

type solFrame = map[int][]float64

func solSeatFrame(b *solBaked, frame int) solFrame {
	out := solFrame{}
	for bone, v := range b.tracks {
		out[bone] = v[frame*7 : frame*7+7]
	}
	return out
}

func solMixFrames(a, b solFrame, weight float64) solFrame {
	out := solFrame{}
	for bone, x := range a {
		y := b[bone]
		prods := make([]float64, 4)
		for i := 0; i < 4; i++ {
			prods[i] = x[3+i] * y[3+i]
		}
		yq := append([]float64(nil), y[3:]...)
		if solSum(prods...) < 0 {
			for i := range yq {
				yq[i] = -yq[i]
			}
		}
		raw := make([]float64, 4)
		for i := range raw {
			raw[i] = x[3+i] + float64((yq[i]-x[3+i])*weight)
		}
		q := solNormalised(raw)
		row := make([]float64, 0, 7)
		for i := 0; i < 3; i++ {
			row = append(row, x[i]+float64((y[i]-x[i])*weight))
		}
		out[bone] = append(row, q...)
	}
	return out
}

func (b *solBuild) buildSeats() (*omap, error) {
	bones := b.skeleton
	upperRoot := -1
	for n, bo := range bones {
		if bo.name == solSeatUpperFrom {
			upperRoot = n
			break
		}
	}
	upper := map[int]bool{upperRoot: true}
	for n, bo := range bones {
		if upper[bo.parent] {
			upper[n] = true
		}
	}
	for k := range upper {
		if !b.animated[k] {
			delete(upper, k)
		}
	}
	var animatedSorted []int
	for k := range b.animated {
		animatedSorted = append(animatedSorted, k)
	}
	sort.Ints(animatedSorted)
	main := b.exports[0]
	crouch := map[string]*solBaked{}
	for _, set := range solClipSets {
		doc, err := main.animDoc(fmt.Sprintf("Characters/Animations/BSet_%s/3P/CrouchIdle", set))
		if err != nil {
			return nil, err
		}
		if crouch[set], err = solBake(doc, bones, false); err != nil {
			return nil, err
		}
	}
	bakeSeat := func(relative string) (*solBaked, error) {
		for _, e := range b.exports {
			if e.hasAnim(relative) {
				doc, err := e.animDoc(relative)
				if err != nil {
					return nil, err
				}
				return solBake(doc, bones, true)
			}
		}
		return nil, fmt.Errorf("no export has %s", relative)
	}
	store := func(name string, frames []solFrame, duration float64) (string, error) {
		have := map[int]bool{}
		for k := range frames[0] {
			have[k] = true
		}
		if !solSameSet(have, b.animated) {
			return "", fmt.Errorf("%s: tracks are not the living ones", name)
		}
		tracks := newOmap()
		for _, bone := range animatedSorted {
			tracks.set(strconv.Itoa(bone), len(b.out))
			for _, f := range frames {
				for _, v := range f[bone] {
					b.out = append(b.out, float32(v))
				}
			}
		}
		b.animations.set(name, om("duration", duration, "frames", len(frames), "tracks", tracks, "loop_translation", []float64{0.0, 0.0, 0.0}, "seat", true))
		return name, nil
	}
	done := map[string]any{}
	seatClip := func(tree string) (any, error) {
		spec := solSeatTrees[tree]
		key := fmt.Sprintf("%s|%s|%s|%v", spec.clip, spec.mix, spec.frame, spec.upper)
		if v, ok := done[key]; ok {
			return v, nil
		}
		baked, err := bakeSeat(spec.clip)
		if err != nil {
			return nil, err
		}
		for k := range b.animated {
			if _, ok := baked.tracks[k]; !ok {
				return nil, fmt.Errorf("%s lacks living tracks", spec.clip)
			}
		}
		for k := range baked.tracks {
			if !b.animated[k] {
				delete(baked.tracks, k)
			}
		}
		var frames []solFrame
		var duration float64
		pick := func(x *solBaked) int {
			if spec.frame == "middle" {
				return x.frames / 2
			}
			return 0
		}
		if spec.frame == "all" {
			for k := 0; k < baked.frames; k++ {
				frames = append(frames, solSeatFrame(baked, k))
			}
			duration = pyF(baked.duration)
		} else {
			one := solSeatFrame(baked, pick(baked))
			if spec.mix != "" {
				other, err := bakeSeat(spec.mix)
				if err != nil {
					return nil, err
				}
				one = solMixFrames(one, solSeatFrame(other, pick(other)), 0.5)
			}
			frames = []solFrame{one, one}
			duration = 1.0 / solBakeFPS
		}
		base := "seat/" + tree
		var result any
		if spec.upper {
			sets := newOmap()
			for _, set := range solClipSets {
				top := solSeatFrame(crouch[set], 0)
				var nf []solFrame
				for _, f := range frames {
					m := solFrame{}
					for bone := range f {
						if upper[bone] {
							m[bone] = top[bone]
						} else {
							m[bone] = f[bone]
						}
					}
					nf = append(nf, m)
				}
				n, err := store(base+"/"+set, nf, duration)
				if err != nil {
					return nil, err
				}
				sets.set(set, n)
			}
			result = sets
		} else {
			n, err := store(base, frames, duration)
			if err != nil {
				return nil, err
			}
			result = n
		}
		done[key] = result
		return result, nil
	}

	seats := newOmap()
	for _, veh := range solSeatVehicles {
		entries, err := b.seatEntries(veh.blueprint)
		if err != nil {
			return nil, err
		}
		var rows []any
		for _, en := range entries {
			if veh.model == "cobra" && en.name == "Cobra Rear AI " {
				continue
			}
			offset := solFloats(solField(en.node, "SoldierOffset")["float32"])[:3]
			animOffset := solFloats(solField(en.node, "AnimationOffset")["float32"])[:3]
			hexOf := func(name string) bool {
				h := "00"
				if s, ok := solField(en.node, name)["bytes_hex"].(string); ok {
					h = s
				}
				n, _ := strconv.ParseInt(h, 16, 64)
				return n == 1
			}
			weapon := hexOf("ShowSoldierWeaponInEntry")
			shown := hexOf("ShowSoldierInEntry")
			tree := ""
			if f := solField(en.node, "AnimTree"); f != nil {
				v, _ := f["text"].(string)
				if v == "" {
					v = asStr(asMap(f["attrs"])["ref"])
				}
				v = strings.ToLower(v)
				if v != "" && v != "null" {
					if i := strings.LastIndex(v, "/"); i > 0 {
						path := v[:i]
						tree = path[strings.LastIndex(path, "/")+1:]
					}
				}
			}
			if !shown {
				continue
			}
			spec, hasSpec := solSeatTrees[tree]
			if tree != "" && !hasSpec {
				return nil, fmt.Errorf("%s %q: AnimTree %s has no entry in SEAT_TREES", veh.model, en.name, tree)
			}
			yaw := math.Atan2(en.matrix[8], en.matrix[10])
			name := en.name
			if name == "" {
				name = fmt.Sprintf("%s %d", en.kind, len(rows))
			}
			rootAt := solSeatPoint(en.matrix, offset)
			var clip, treeV any
			if hasSpec {
				rootAt = solSeatPoint(en.matrix, animOffset)
				if clip, err = seatClip(tree); err != nil {
					return nil, err
				}
			}
			if tree != "" {
				treeV = tree
			}
			rows = append(rows, om("name", name, "entry", en.kind, "anchor", solSeatPoint(en.matrix, offset), "root", rootAt, "yaw", pyRound(yaw, 6),
				"weapon", weapon, "look", (hasSpec && spec.turret) || !hasSpec, "clip", clip, "tree", treeV))
		}
		if rows == nil {
			rows = []any{}
		}
		seats.set(veh.model, rows)
	}
	return seats, nil
}

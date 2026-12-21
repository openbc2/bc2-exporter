package main

// bc2export collapse-areas: <out>/<map>/destruction/collapse-areas.json, the level event wiring of the collapsible buildings
// (OpenBC2 docs/destruction-design.md section 4 E2; schema: docs/formats-collapse-areas.md in this repo).
//   bc2export collapse-areas --map arica --out <data root> [--in <data root of the inputs, default --out>] [--fe <export tree>]
// Inputs: <fe>/dbx/levels/<LEVEL>.dbx.json (the LevelData EventConnections, the ReferenceObjectData placements, the DamageAreaTriggerEntityData /
// ClearAreaTriggerEntityData / AreaGeometryEntityData / AabbGeometryEntityData instances), <fe>/level.json (placement label / index),
// <in>/<map>/collision-pack.bin (pack instance of a placement: the instance record carries the placement guid, words 16-19, flag 8 + word 15 = suffix),
// <out>/<map>/destruction/collapse.json (the collapsible assets) and parts-index.json (world placement numbers of the big buildings).
// Reads: re:S0724: onDestroyed -> DamageAreaTriggerEntity.DamageArea (kill volume), -> ClearAreaTriggerEntity.ClearArea (removal, no credit).

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

func init() { registerPort("collapse-areas", runCollapseAreas) }

// car* = collapse areas. The JSON field order is the struct order.

type carPlacement struct {
	Guid        string     `json:"guid"`
	Label       string     `json:"label"`
	LevelIndex  int        `json:"levelPlacement"`
	Asset       string     `json:"asset"`
	Blueprint   string     `json:"blueprint"`
	PackInst    int        `json:"packInstance"`
	WorldPlace  *int       `json:"worldPlacement"`
	Position    [3]float64 `json:"position"`
	Matrix      []float64  `json:"matrix"`
	Connections []carConn  `json:"connections"`
}

type carConn struct {
	SourceEvent string     `json:"sourceEvent"`
	TargetEvent string     `json:"targetEvent"`
	Target      carTarget  `json:"target"`
	DamageArea  *carDamage `json:"damageArea,omitempty"`
	ClearArea   *carClear  `json:"clearArea,omitempty"`
}

type carTarget struct {
	Guid     string      `json:"guid"`
	Type     string      `json:"type"`
	External bool        `json:"external,omitempty"`
	Ref      string      `json:"ref,omitempty"`
	Name     string      `json:"name,omitempty"`
	Position *[3]float64 `json:"position,omitempty"`
}

type carDamage struct {
	Area            *carShape `json:"area"`
	DamagePerSecond float64   `json:"damagePerSecond"`
	DamageTime      float64   `json:"damageTime"`
	Delay           float64   `json:"delay"`
	RunOnce         bool      `json:"runOnce"`
	Enabled         bool      `json:"enabled"`
	DamageSoldiers  bool      `json:"damageSoldiers"`
	DamageVehicles  bool      `json:"damageVehicles"`
	DamageBangers   bool      `json:"damageBangers"`
}

type carClear struct {
	Area                 *carShape  `json:"area"`
	Areas                []carShape `json:"areas"`
	Action               string     `json:"action"`
	Delay                float64    `json:"delay"`
	RunOnce              bool       `json:"runOnce"`
	Enabled              bool       `json:"enabled"`
	RemoveSoldiers       bool       `json:"removeSoldiers"`
	RemoveVehicles       bool       `json:"removeVehicles"`
	RemoveBangers        bool       `json:"removeBangers"`
	RemoveEffects        bool       `json:"removeEffects"`
	RemoveStaticModels   bool       `json:"removeStaticModels"`
	ExcludeImmortalTeam  bool       `json:"excludeImmortalSoldiersInTeam"`
	TeamOfImmortal       string     `json:"teamOfImmortalSoldiers"`
	SoldiersToExcludeLen int        `json:"soldiersToExclude"`
}

// carShape: kind "polygon" (nodes in chain order from the referenced node, world x y z; height of the first node) or "aabb" (matrix = the
// 16 floats of Transform, column-major rows as the dbx stores them, translation at 12-14; extents = the raw Extents x y z, full or half [U]).
type carShape struct {
	Kind    string       `json:"kind"`
	Guid    string       `json:"guid"`
	Name    string       `json:"name"`
	Height  float64      `json:"height,omitempty"`
	Nodes   [][3]float64 `json:"nodes,omitempty"`
	Closed  bool         `json:"closed,omitempty"`
	Matrix  []float64    `json:"matrix,omitempty"`
	Extents []float64    `json:"extents,omitempty"`
}

// carDestroyEdge: a level EventConnection ReferenceObjectData.onDestroyed -> ReferenceObjectData.Destroy (a broken pole takes its cable, S0591 / S0696).
// Source and Target are pack instance indices (collision-pack.bin inst.records), joined here by placement guid.
type carDestroyEdge struct {
	Source      int    `json:"source"`
	Target      int    `json:"target"`
	SourceLabel string `json:"sourceLabel"`
	TargetLabel string `json:"targetLabel"`
}

// carPartDestroyEdge: a StaticModelTriggerEntityData (its StaticModel loses the part PartName) whose OnTrigger goes to ReferenceObjectData.Destroy
// (a shop sign falls with its wall; re:S2118, re:S2607: PartCountInPerCent 0 and PartCount 0 = compare the part's name).
// Source and Target are pack instance indices, Part is the part's index in the source's pack asset.
type carPartDestroyEdge struct {
	Source      int    `json:"source"`
	Part        int    `json:"part"`
	Target      int    `json:"target"`
	SourceLabel string `json:"sourceLabel"`
	PartName    string `json:"partName"`
	TargetLabel string `json:"targetLabel"`
}

type carDoc struct {
	Schema           int                  `json:"schema"`
	Map              string               `json:"map"`
	Level            string               `json:"level"`
	Notes            string               `json:"notes"`
	Totals           map[string]int       `json:"totals"`
	Buildings        []carPlacement       `json:"placements"`
	DestroyEdges     []carDestroyEdge     `json:"destroyEdges"`
	PartDestroyEdges []carPartDestroyEdge `json:"partDestroyEdges"`
}

// car32 turns a float32 read as float64 into the float64 of its shortest float32 spelling (7.5 stays 7.5, not 7.500000xxx).
func car32(x float64) float64 {
	v, err := strconv.ParseFloat(strconv.FormatFloat(x, 'g', -1, 32), 64)
	if err != nil {
		return x
	}
	return v
}

func carFloats(n *lnode, name string) []float64 {
	v := lFloats(lField(n, name))
	for i := range v {
		v[i] = car32(v[i])
	}
	return v
}

func carFloat(n *lnode, name string) float64 {
	v := carFloats(n, name)
	if len(v) == 0 {
		return 0
	}
	return v[0]
}

// carBool: a bytes_hex field "01".
func carBool(n *lnode, name string) bool {
	f := lField(n, name)
	return f != nil && f.BytesHex != nil && *f.BytesHex != "00"
}

func carGuidKey(s string) string {
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	return strings.ToLower(s)
}

type carDoc2 struct {
	d *ldoc
}

func (c carDoc2) position(n *lnode) *[3]float64 {
	m := carFloats(n, "Transform")
	if len(m) != 16 {
		return nil
	}
	return &[3]float64{m[12], m[13], m[14]}
}

// shape resolves an Area ref (AreaGeometryEntityData chain or AabbGeometryEntityData).
func (c carDoc2) shape(ref string) (*carShape, error) {
	n := c.d.instance(carGuidKey(ref))
	if n == nil {
		return nil, fmt.Errorf("area %s is not an instance of the level", ref)
	}
	name, _ := lText(n, "Name")
	switch n.Attrs["type"] {
	case "Entity.AabbGeometryEntityData":
		return &carShape{Kind: "aabb", Guid: n.Attrs["guid"], Name: name, Matrix: carFloats(n, "Transform"), Extents: carFloats(n, "Extents")[:3]}, nil
	case "Entity.AreaGeometryEntityData":
		s := &carShape{Kind: "polygon", Guid: n.Attrs["guid"], Name: name, Height: carFloat(n, "Height")}
		seen := map[*lnode]bool{}
		cur := n
		for cur != nil && !seen[cur] {
			seen[cur] = true
			p := c.position(cur)
			if p == nil {
				return nil, fmt.Errorf("area node %s has no Transform", cur.Attrs["guid"])
			}
			s.Nodes = append(s.Nodes, *p)
			next, ok := lRef(cur, "Next")
			if !ok {
				break
			}
			cur = c.d.instance(carGuidKey(next))
			if cur == n {
				s.Closed = true
			}
		}
		return s, nil
	}
	return nil, fmt.Errorf("area %s: unexpected type %s", ref, n.Attrs["type"])
}

func (c carDoc2) damage(n *lnode) (*carDamage, error) {
	sh, err := c.optShape(n)
	if err != nil {
		return nil, err
	}
	return &carDamage{Area: sh, DamagePerSecond: carFloat(n, "DamagePerSecond"), DamageTime: carFloat(n, "DamageTime"), Delay: carFloat(n, "Delay"),
		RunOnce: carBool(n, "RunOnce"), Enabled: carBool(n, "Enabled"), DamageSoldiers: carBool(n, "DamageSoldiers"),
		DamageVehicles: carBool(n, "DamageVehicles"), DamageBangers: carBool(n, "DamageBangers")}, nil
}

func (c carDoc2) clear(n *lnode) (*carClear, error) {
	sh, err := c.optShape(n)
	if err != nil {
		return nil, err
	}
	out := &carClear{Area: sh, Areas: []carShape{}, Delay: carFloat(n, "Delay"), RunOnce: carBool(n, "RunOnce"), Enabled: carBool(n, "Enabled"),
		RemoveSoldiers: carBool(n, "RemoveSoldiers"), RemoveVehicles: carBool(n, "RemoveVehicles"), RemoveBangers: carBool(n, "RemoveBangers"),
		RemoveEffects: carBool(n, "RemoveEffects"), RemoveStaticModels: carBool(n, "RemoveStaticModels"),
		ExcludeImmortalTeam: carBool(n, "ExcludeImmortalSoldiersInTeam")}
	out.Action, _ = lText(n, "Action")
	out.TeamOfImmortal, _ = lText(n, "TeamOfImmortalSoldiers")
	for _, r := range lItems(n, "Areas") {
		s, err := c.shape(r)
		if err != nil {
			return nil, err
		}
		out.Areas = append(out.Areas, *s)
	}
	out.SoldiersToExcludeLen = len(lItems(n, "SoldiersToExclude"))
	return out, nil
}

// packGuidIndex: placement guid key ("<hex32>" or "<hex32>-<suffix>") -> pack instance index.
func carPackGuids(p *dpPack) map[string]int {
	inst := p.u32("inst.records")
	n := len(inst) / dpInstWords
	out := make(map[string]int, n)
	for i := 0; i < n; i++ {
		o := i * dpInstWords
		var gb [16]byte
		for k := 0; k < 4; k++ {
			binary.LittleEndian.PutUint32(gb[k*4:], inst[o+16+k])
		}
		key := hex.EncodeToString(gb[:])
		if inst[o+14]&8 != 0 {
			key += "-" + strconv.Itoa(int(inst[o+15]))
		}
		out[key] = i
	}
	return out
}

func runCollapseAreas(args []string) (err error) {
	fs := flag.NewFlagSet("collapse-areas", flag.ExitOnError)
	mapName := fs.String("map", "arica", "map id (arica)")
	out := fs.String("out", "", "data root; writes <out>/<map>/destruction/collapse-areas.json")
	in := fs.String("in", "", "data root of the inputs (collision-pack.bin; default --out)")
	fe := fs.String("fe", "", "export tree root (default <in>/fe/<map>)")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("collapse-areas: --out <data root> is required")
	}
	inRoot := *in
	if inRoot == "" {
		inRoot = *out
	}
	feRoot := *fe
	if feRoot == "" {
		feRoot = filepath.Join(inRoot, "fe", *mapName)
	}
	defer func() {
		if r := recover(); r != nil {
			if ce, ok := r.(cpErr); ok {
				err = ce
				return
			}
			panic(r)
		}
	}()
	src, ok := cpMapSources[*mapName]
	if !ok {
		return fmt.Errorf("collapse-areas: unknown map %s", *mapName)
	}
	doc, err := carBuild(*mapName, src.level, inRoot, *out, feRoot)
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(doc, "", " ")
	if err != nil {
		return err
	}
	dir := filepath.Join(*out, *mapName, "destruction")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(dir, "collapse-areas.json")
	if err := os.WriteFile(p, append(b, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s: %d placements %v\n", p, len(doc.Buildings), doc.Totals)
	return nil
}

func carBuild(mapID, level, inRoot, outRoot, feRoot string) (*carDoc, error) {
	// the level document
	dbxPath := filepath.Join(feRoot, "dbx", "levels", level+".dbx.json")
	raw, err := readFoldFile(feRoot, "dbx/levels/"+level+".dbx.json")
	if err != nil {
		return nil, err
	}
	d := &ldoc{}
	if err := json.Unmarshal(raw, d); err != nil {
		return nil, fmt.Errorf("%s: %v", dbxPath, err)
	}
	d.byGUID = map[string]*lnode{}
	for _, part := range d.Tree {
		for _, ch := range part.Children {
			if ch.Tag == "instance" {
				d.insts = append(d.insts, ch)
				d.byGUID[strings.ToLower(ch.Attrs["guid"])] = ch
			}
		}
	}
	var levelData *lnode
	for _, n := range d.insts {
		if n.Attrs["type"] == "GameSharedResources.LevelData" {
			levelData = n
		}
	}
	if levelData == nil {
		return nil, fmt.Errorf("%s: no LevelData instance", dbxPath)
	}
	ec := lField(levelData, "EventConnections")
	if ec == nil {
		return nil, fmt.Errorf("%s: no EventConnections", dbxPath)
	}
	c := carDoc2{d}

	// level.json: label and index of a placement by guid
	var lvl struct {
		Placements []cpPlacement `json:"placements"`
	}
	if err := json.Unmarshal(dpReadFile(filepath.Join(feRoot, "level.json")), &lvl); err != nil {
		return nil, err
	}
	levelIdx := map[string]int{}
	for i, p := range lvl.Placements {
		levelIdx[strings.ToLower(p.Guid)] = i
	}

	// the pack: instances by guid, the collapsible assets
	pack := dpOpenPack(dpReadFile(filepath.Join(inRoot, mapID, "collision-pack.bin")))
	instByGuid := carPackGuids(pack)
	instRec := pack.u32("inst.records")
	instF := pack.f32("inst.records")
	var colDoc struct {
		Assets map[string]json.RawMessage `json:"assets"`
	}
	if err := json.Unmarshal(dpReadFile(filepath.Join(outRoot, mapID, "destruction", "collapse.json")), &colDoc); err != nil {
		return nil, err
	}
	// parts-index.json: pack instance -> world placement number (big buildings only)
	var pi struct {
		Assets map[string]struct {
			Instances map[string]struct {
				Placement int `json:"placement"`
			} `json:"instances"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(dpReadFile(filepath.Join(outRoot, mapID, "destruction", "parts-index.json")), &pi); err != nil {
		return nil, err
	}

	byInst := map[int]*carPlacement{}
	var order []int
	for _, item := range ec.Children {
		sRef, _ := lRef(item, "Source")
		tRef, _ := lRef(item, "Target")
		skey := carGuidKey(sRef)
		src := d.instance(skey)
		if src == nil || src.Attrs["type"] != "Entity.ReferenceObjectData" {
			continue
		}
		gk := strings.ReplaceAll(skey, "-", "")
		pi2, ok := instByGuid[gk]
		if !ok {
			continue
		}
		asset := pack.h.Assets[instRec[pi2*dpInstWords+12]].Path
		if _, coll := colDoc.Assets[asset]; !coll {
			continue
		}
		pl := byInst[pi2]
		if pl == nil {
			bp, _ := lRef(src, "ReferencedObject")
			label := ""
			li, has := levelIdx[skey]
			if has {
				label = lvl.Placements[li].Label
			} else {
				li = -1
			}
			pl = &carPlacement{Guid: strings.ToUpper(skey), Label: label, LevelIndex: li, Asset: asset, Blueprint: cpAssetGuidRe.ReplaceAllString(bp, ""),
				PackInst: pi2, Matrix: carFloats(src, "Transform"), Connections: []carConn{}}
			o := pi2 * dpInstWords
			pl.Position = [3]float64{car32(float64(instF[o+9])), car32(float64(instF[o+10])), car32(float64(instF[o+11]))}
			if a, ok := pi.Assets[asset]; ok {
				if w, ok := a.Instances[strconv.Itoa(pi2)]; ok {
					wp := w.Placement
					pl.WorldPlace = &wp
				}
			}
			byInst[pi2] = pl
			order = append(order, pi2)
		}
		cn := carConn{}
		cn.SourceEvent, _ = lText(lField(item, "SourceEvent"), "Name")
		cn.TargetEvent, _ = lText(lField(item, "TargetEvent"), "Name")
		tkey := carGuidKey(tRef)
		tn := d.instance(tkey)
		if tn == nil {
			cn.Target = carTarget{Guid: strings.ToUpper(tkey), Type: "external", External: true, Ref: tRef}
		} else {
			cn.Target = carTarget{Guid: tn.Attrs["guid"], Type: tn.Attrs["type"]}
			cn.Target.Name, _ = lText(tn, "Name")
			cn.Target.Position = c.position(tn)
			if r, ok := lRef(tn, "ReferencedObject"); ok {
				cn.Target.Ref = cpAssetGuidRe.ReplaceAllString(r, "")
			}
			switch tn.Attrs["type"] {
			case "GameSharedResources.DamageAreaTriggerEntityData":
				cn.DamageArea, err = c.damage(tn)
			case "GameSharedResources.ClearAreaTriggerEntityData":
				cn.ClearArea, err = c.clear(tn)
			}
			if err != nil {
				return nil, fmt.Errorf("placement %s -> %s: %v", pl.Guid, tn.Attrs["guid"], err)
			}
		}
		pl.Connections = append(pl.Connections, cn)
	}
	// placements of the collapsible assets that have no connection at all are listed too (empty connections): a gap shows
	for i := 0; i < len(instRec)/dpInstWords; i++ {
		if _, have := byInst[i]; have {
			continue
		}
		asset := pack.h.Assets[instRec[i*dpInstWords+12]].Path
		if _, coll := colDoc.Assets[asset]; !coll {
			continue
		}
		o := i * dpInstWords
		pl := &carPlacement{Asset: asset, LevelIndex: -1, PackInst: i, Connections: []carConn{}, Position: [3]float64{car32(float64(instF[o+9])), car32(float64(instF[o+10])), car32(float64(instF[o+11]))}}
		var gb [16]byte
		for k := 0; k < 4; k++ {
			binary.LittleEndian.PutUint32(gb[k*4:], instRec[o+16+k])
		}
		pl.Guid = strings.ToUpper(hex.EncodeToString(gb[:]))
		byInst[i] = pl
		order = append(order, i)
	}
	sort.Slice(order, func(a, b int) bool {
		pa, pb := byInst[order[a]], byInst[order[b]]
		if pa.Asset != pb.Asset {
			return pa.Asset < pb.Asset
		}
		return pa.PackInst < pb.PackInst
	})
	// Destroy edges: every ReferenceObjectData.onDestroyed -> ReferenceObjectData.Destroy of the level, both ends joined to pack instances here.
	// An edge with an end that has no pack instance (target in a sublevel partition, placement without collision) is not exported, only counted.
	edges := []carDestroyEdge{}
	droppedEdges := 0
	for _, item := range ec.Children {
		srcEvent, _ := lText(lField(item, "SourceEvent"), "Name")
		dstEvent, _ := lText(lField(item, "TargetEvent"), "Name")
		if srcEvent != "onDestroyed" || dstEvent != "Destroy" {
			continue
		}
		sRef, _ := lRef(item, "Source")
		tRef, _ := lRef(item, "Target")
		skey := carGuidKey(sRef)
		tkey := carGuidKey(tRef)
		sn := d.instance(skey)
		tn := d.instance(tkey)
		if sn == nil || tn == nil || sn.Attrs["type"] != "Entity.ReferenceObjectData" || tn.Attrs["type"] != "Entity.ReferenceObjectData" {
			droppedEdges++
			continue
		}
		si, sok := instByGuid[strings.ReplaceAll(skey, "-", "")]
		ti, tok := instByGuid[strings.ReplaceAll(tkey, "-", "")]
		if !sok || !tok {
			droppedEdges++
			continue
		}
		e := carDestroyEdge{Source: si, Target: ti}
		if li, has := levelIdx[skey]; has {
			e.SourceLabel = lvl.Placements[li].Label
		}
		if li, has := levelIdx[tkey]; has {
			e.TargetLabel = lvl.Placements[li].Label
		}
		edges = append(edges, e)
	}
	sort.SliceStable(edges, func(a, b int) bool {
		if edges[a].Source != edges[b].Source {
			return edges[a].Source < edges[b].Source
		}
		return edges[a].Target < edges[b].Target
	})

	// Part Destroy edges: StaticModelTriggerEntityData.OnTrigger -> ReferenceObjectData.Destroy. Only an enabled, immediate trigger on a part name is
	// exported (all of Arica's); another kind, or an end without a pack instance / part, is counted as dropped.
	partEdges := []carPartDestroyEdge{}
	droppedPartEdges := 0
	for _, item := range ec.Children {
		sRef, _ := lRef(item, "Source")
		tn := d.instance(carGuidKey(sRef))
		if tn == nil || tn.Attrs["type"] != "GameSharedResources.StaticModelTriggerEntityData" {
			continue
		}
		srcEvent, _ := lText(lField(item, "SourceEvent"), "Name")
		dstEvent, _ := lText(lField(item, "TargetEvent"), "Name")
		mRef, _ := lRef(tn, "StaticModel")
		tRef, _ := lRef(item, "Target")
		skey := carGuidKey(mRef)
		tkey := carGuidKey(tRef)
		partName, _ := lText(tn, "PartName")
		si, sok := instByGuid[strings.ReplaceAll(skey, "-", "")]
		ti, tok := instByGuid[strings.ReplaceAll(tkey, "-", "")]
		byName := carBool(tn, "Enabled") && carFloat(tn, "Delay") == 0 && carFloat(tn, "PartCountInPerCent") == 0 && carFloat(tn, "PartCount") == 0
		part := -1
		if sok {
			for i, p := range pack.h.Assets[instRec[si*dpInstWords+12]].Parts {
				if p.Name != nil && *p.Name == partName {
					part = i
				}
			}
		}
		if srcEvent != "OnTrigger" || dstEvent != "Destroy" || !byName || !sok || !tok || part < 0 {
			droppedPartEdges++
			continue
		}
		e := carPartDestroyEdge{Source: si, Part: part, Target: ti, PartName: partName}
		if li, has := levelIdx[skey]; has {
			e.SourceLabel = lvl.Placements[li].Label
		}
		if li, has := levelIdx[tkey]; has {
			e.TargetLabel = lvl.Placements[li].Label
		}
		partEdges = append(partEdges, e)
	}
	sort.SliceStable(partEdges, func(a, b int) bool {
		if partEdges[a].Source != partEdges[b].Source {
			return partEdges[a].Source < partEdges[b].Source
		}
		if partEdges[a].Part != partEdges[b].Part {
			return partEdges[a].Part < partEdges[b].Part
		}
		return partEdges[a].Target < partEdges[b].Target
	})

	doc := &carDoc{Schema: 1, Map: mapID, Level: level, Totals: map[string]int{}, DestroyEdges: edges, PartDestroyEdges: partEdges,
		Notes: "Level event wiring of the collapsible placements (assets of collapse.json). Shapes are world space. aabb extents: full or half length is [U] (S0725). " +
			"DamageArea (S0724, S0726): apply every 1/3 s for DamageTime (10 updates, first within the first 1/3 s) of DamagePerSecond / 3, soldiers / vehicles / bangers inside the shape; " +
			"giver = the player of the onDestroyed event. ClearArea (S0724 sibling): instant removal, no credit. " +
			"destroyEdges: ReferenceObjectData onDestroyed -> ReferenceObjectData Destroy (S0591 trigger: no part of the source has health > 0; S0696: every remaining part of the target takes damage = its health, flags 0x82); source / target = pack instance."}
	doc.Totals["destroyEdges"] = len(edges)
	doc.Totals["destroyEdgesDropped"] = droppedEdges
	doc.Totals["partDestroyEdges"] = len(partEdges)
	doc.Totals["partDestroyEdgesDropped"] = droppedPartEdges
	for _, k := range order {
		pl := byInst[k]
		doc.Buildings = append(doc.Buildings, *pl)
		short := pl.Asset[strings.LastIndex(strings.TrimSuffix(pl.Asset, "_havok"), "/")+1:]
		short = strings.TrimSuffix(short, "_havok")
		doc.Totals["placements."+short]++
		for _, cn := range pl.Connections {
			if cn.DamageArea != nil {
				doc.Totals["damageArea."+short]++
			}
			if cn.ClearArea != nil {
				doc.Totals["clearArea."+short]++
			}
			if cn.Target.External {
				doc.Totals["external."+short]++
			}
		}
	}
	return doc, nil
}

// optShape: the Area field of a trigger; a null ref gives nil (the ClearArea of the factory uses Areas only).
func (c carDoc2) optShape(n *lnode) (*carShape, error) {
	ref, ok := lRef(n, "Area")
	if !ok {
		return nil, nil
	}
	return c.shape(ref)
}

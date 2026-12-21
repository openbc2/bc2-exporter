package main

// The GLB writer of export_tools/glb.py as the physics step uses it: mesh extras, nodes with integer or float matrices.
// (internal/glb has no mesh extras and floats-only matrices, and is not changed.)

import (
	"encoding/binary"
	"math"

	"bc2export/internal/glb"
)

type pxGlb struct {
	bin                                   []byte
	asset                                 *glb.Obj
	bufferViews, accessors, meshes, nodes []any
	scenes                                []any
}

func newPxGlb(assetExtras *glb.Obj) *pxGlb {
	g := &pxGlb{asset: glb.NewObj("version", "2.0", "generator", glb.Generator)}
	if assetExtras != nil && assetExtras.Len() > 0 {
		g.asset.Set("extras", assetExtras)
	}
	return g
}

func (g *pxGlb) align() {
	for len(g.bin)%4 != 0 {
		g.bin = append(g.bin, 0)
	}
}

// accessor packs float32 (component FLOAT) or uint32 data.
func (g *pxGlb) accessor(data []byte, component int, kind string, count int, min, max []float64, target int) int {
	g.align()
	view := glb.NewObj("buffer", 0, "byteOffset", len(g.bin), "byteLength", len(data))
	if target != 0 {
		view.Set("target", target)
	}
	g.bin = append(g.bin, data...)
	g.bufferViews = append(g.bufferViews, view)
	acc := glb.NewObj("bufferView", len(g.bufferViews)-1, "componentType", component, "count", count, "type", kind)
	if min != nil {
		acc.Set("min", min)
	}
	if max != nil {
		acc.Set("max", max)
	}
	g.accessors = append(g.accessors, acc)
	return len(g.accessors) - 1
}

func (g *pxGlb) mesh(name string, prims []any, extras *glb.Obj) int {
	item := glb.NewObj("name", name, "primitives", prims)
	if extras != nil && extras.Len() > 0 {
		item.Set("extras", extras)
	}
	g.meshes = append(g.meshes, item)
	return len(g.meshes) - 1
}

// node: mesh < 0 none; matrix is nil or a list of ints/floats; children and extras skipped when empty.
func (g *pxGlb) node(name string, mesh int, matrix any, children []int, extras *glb.Obj) int {
	item := glb.NewObj("name", name)
	if mesh >= 0 {
		item.Set("mesh", mesh)
	}
	if matrix != nil {
		item.Set("matrix", matrix)
	}
	if len(children) > 0 {
		item.Set("children", children)
	}
	if extras != nil && extras.Len() > 0 {
		item.Set("extras", extras)
	}
	g.nodes = append(g.nodes, item)
	return len(g.nodes) - 1
}

func (g *pxGlb) scene(nodes []int) {
	if nodes == nil {
		nodes = []int{}
	}
	g.scenes = append(g.scenes, glb.NewObj("name", "scene", "nodes", nodes))
}

func (g *pxGlb) bytes() []byte {
	g.align()
	doc := glb.NewObj("asset", g.asset, "buffers", []any{glb.NewObj("byteLength", len(g.bin))})
	add := func(k string, v []any) {
		if len(g.meshes) == 0 && len(v) == 0 {
			return
		}
		if v == nil {
			v = []any{}
		}
		doc.Set(k, v)
	}
	add("bufferViews", g.bufferViews)
	add("accessors", g.accessors)
	add("meshes", g.meshes)
	add("nodes", g.nodes)
	add("scenes", g.scenes)
	doc.Set("scene", 0)
	blob := glb.Marshal(doc)
	for len(blob)%4 != 0 {
		blob = append(blob, ' ')
	}
	total := 12 + 8 + len(blob) + 8 + len(g.bin)
	out := make([]byte, 0, total)
	out = append(out, "glTF"...)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, uint32(total))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(blob)))
	out = append(out, "JSON"...)
	out = append(out, blob...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(g.bin)))
	out = append(out, "BIN\x00"...)
	return append(out, g.bin...)
}

func pxF32s(vals []float64) []byte {
	b := make([]byte, 4*len(vals))
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(float32(v)))
	}
	return b
}

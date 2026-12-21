package main

// dbx JSON helpers of the collision pack builder (port of scripts/lib/dbx.js) and the read-only export tree.

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// cpNum is a JSON number, or the strings "NaN" / "Infinity" / "-Infinity" the export writes for special floats.
type cpNum float64

func (n *cpNum) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		switch string(b) {
		case `"NaN"`:
			*n = cpNum(math.NaN())
		case `"Infinity"`:
			*n = cpNum(math.Inf(1))
		case `"-Infinity"`:
			*n = cpNum(math.Inf(-1))
		default:
			return fmt.Errorf("bad number %s", b)
		}
		return nil
	}
	v, err := strconv.ParseFloat(string(b), 64)
	*n = cpNum(v)
	return err
}

type cpNode struct {
	Tag      string            `json:"tag"`
	Attrs    map[string]string `json:"attrs"`
	Children []*cpNode         `json:"children"`
	Text     *string           `json:"text"`
	BytesHex *string           `json:"bytes_hex"`
	Float32  []cpNum           `json:"float32"`
	Int32    []cpNum           `json:"int32"`
}

func (n *cpNode) attr(k string) string { return n.Attrs[k] }

func (n *cpNode) field(name string) *cpNode {
	for _, c := range n.Children {
		if c.Attrs != nil && c.Attrs["name"] == name {
			return c
		}
	}
	return nil
}

// cpRef: state 0 field missing, 1 null, 2 value.
func (n *cpNode) ref(name string) (string, int) {
	f := n.field(name)
	if f == nil {
		return "", 0
	}
	if f.Attrs["ref"] == "null" {
		return "", 1
	}
	return f.Attrs["ref"], 2
}

func (n *cpNode) text(name string) (string, bool) {
	f := n.field(name)
	if f == nil {
		return "", false
	}
	if f.Text == nil {
		return "", true
	}
	return *f.Text, true
}

func (n *cpNode) mustText(name string) string {
	s, ok := n.text(name)
	if !ok {
		cpFail("field %s is missing", name)
	}
	return s
}

func (n *cpNode) boolOf(name string) bool {
	f := n.field(name)
	if f == nil || f.BytesHex == nil {
		cpFail("field %s is not a bool", name)
	}
	switch *f.BytesHex {
	case "01":
		return true
	case "00":
		return false
	}
	cpFail("field %s: bytes_hex %s", name, *f.BytesHex)
	return false
}

func (n *cpNode) f32Of(name string) float64 {
	f := n.field(name)
	if f == nil || len(f.Float32) != 1 {
		cpFail("field %s is not a single float32", name)
	}
	return float64(float32(float64(f.Float32[0])))
}

func (n *cpNode) i32Of(name string) int32 {
	f := n.field(name)
	if f == nil || len(f.Int32) != 1 {
		cpFail("field %s is not a single int32", name)
	}
	return int32(int64(float64(f.Int32[0])))
}

// items: children of an array field; ok false when the field is missing.
func (n *cpNode) items(name string) ([]*cpNode, bool) {
	f := n.field(name)
	if f == nil {
		return nil, false
	}
	return f.Children, true
}

type cpPartition struct {
	byGuid  map[string]*cpNode
	ordered []*cpNode // instances in document order
	primary *cpNode
}

func cpIndexPartition(data []byte) *cpPartition {
	var doc struct {
		Tree []*cpNode `json:"tree"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		cpFail("dbx json: %v", err)
	}
	part := doc.Tree[0]
	p := &cpPartition{byGuid: map[string]*cpNode{}}
	for _, c := range part.Children {
		if c.Tag != "instance" {
			continue
		}
		g := strings.ToLower(c.Attrs["guid"])
		if _, dup := p.byGuid[g]; dup {
			cpFail("duplicate instance guid %s", g)
		}
		p.byGuid[g] = c
		p.ordered = append(p.ordered, c)
	}
	p.primary = p.byGuid[strings.ToLower(part.Attrs["primaryInstance"])]
	if p.primary == nil {
		cpFail("primary instance missing")
	}
	return p
}

// cpSources is the export tree (foldtree.go: any case of a reference finds its file).
type cpSources struct{ tree *foldTree }

func newCpSources(root string) *cpSources { return &cpSources{tree: foldTreeOf(root)} }

func (s *cpSources) find(rel string) ([]byte, bool) {
	b, err := s.tree.readFile(rel)
	if foldMissing(err) {
		return nil, false
	}
	if err != nil {
		cpFail("%v", err)
	}
	return b, true
}

func (s *cpSources) need(rel string) []byte {
	b, ok := s.find(rel)
	if !ok {
		cpFail("input missing: %s", rel)
	}
	return b
}

// resolve returns the real path or "" when missing.
func (s *cpSources) resolve(rel string) string {
	p, err := s.tree.resolve(rel)
	if foldMissing(err) {
		return ""
	}
	if err != nil {
		cpFail("%v", err)
	}
	return p
}

func (s *cpSources) root() string { return s.tree.root }

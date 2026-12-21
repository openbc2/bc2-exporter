package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"bc2export/internal/fbrb"
)

// entryInfo is the winning live entry of one game path (first in archive order).
type entryInfo struct {
	Name, Type, Archive string
	Size                uint32
	arc                 *fbrb.Archive
	ent                 *fbrb.Entry
}

// store is the lookup surface the Python steps use (common.Store): the archive indexes of the map's archives for names and
// types, the step-1 export folder (raw/ and dbx/) for contents.
type store struct {
	root  string
	index map[string]*entryInfo // lower-case name -> winner
	all   []*entryInfo          // winners, first-seen order
	trees map[string]*jdoc
}

func openStore(game, root string, m *mapDef) (*store, error) {
	archives := make([]*fbrb.Archive, len(m.Order))
	errs := make([]error, len(m.Order))
	var wg sync.WaitGroup
	for i, rel := range m.Order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			archives[i], errs[i] = fbrb.Open(filepath.Join(game, filepath.FromSlash(rel)))
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}
	s := &store{root: root, index: map[string]*entryInfo{}, trees: map[string]*jdoc{}}
	for ai, a := range archives {
		for ei := range a.Entries {
			e := &a.Entries[ei]
			if !e.Live() {
				continue
			}
			k := strings.ToLower(e.Name)
			if _, ok := s.index[k]; ok {
				continue
			}
			info := &entryInfo{Name: e.Name, Type: e.Type, Archive: m.Order[ai], Size: e.Size, arc: a, ent: e}
			s.index[k] = info
			s.all = append(s.all, info)
		}
	}
	return s, nil
}

func (s *store) has(name string) bool {
	_, ok := s.index[strings.ToLower(name)]
	return ok
}

func (s *store) info(name string) *entryInfo { return s.index[strings.ToLower(name)] }

// read returns the payload of a winner: from the archives (partial mode) or from the step-1 raw/ folder (--full).
func (s *store) read(name string) ([]byte, error) {
	e := s.info(name)
	if e == nil {
		return nil, fmt.Errorf("no such entry: %s", name)
	}
	if !fullMode {
		return pool.read(e.arc, e.ent)
	}
	return os.ReadFile(filepath.Join(s.root, "raw", filepath.FromSlash(treeRel(e.Name))))
}

func (s *store) ofType(types ...string) []*entryInfo {
	var out []*entryInfo
	for _, e := range s.all {
		for _, t := range types {
			if e.Type == t {
				out = append(out, e)
				break
			}
		}
	}
	return out
}

// textureName is the canonical game path (no .res) of the ITexture of a partition path, or "".
func (s *store) textureName(partition string) (string, bool) {
	e := s.info(partition + ".res")
	if e != nil && e.Type == "ITexture" {
		return e.Name[:len(e.Name)-4], true
	}
	return "", false
}

// ---- JSON DBX trees (dbx/<name>.json written by step 1)

type jnode struct {
	Tag      string            `json:"tag"`
	Attrs    map[string]string `json:"attrs"`
	Children []*jnode          `json:"children"`
	Text     *string           `json:"text"`
	Int32    []int32           `json:"int32"`
	Count    int               `json:"count"`
	Width    int               `json:"width"`
	BeHex    string            `json:"be_hex"`
	BytesHex string            `json:"bytes_hex"`
}

type jdoc struct {
	Tree   []*jnode `json:"tree"`
	byGUID map[string]*jnode
}

func (d *jdoc) instances() []*jnode {
	var out []*jnode
	for _, part := range d.Tree {
		for _, c := range part.Children {
			if c.Tag == "instance" {
				out = append(out, c)
			}
		}
	}
	return out
}

func (d *jdoc) instance(guid string) *jnode {
	if guid == "" {
		return nil
	}
	if d.byGUID == nil {
		d.byGUID = map[string]*jnode{}
		for _, i := range d.instances() {
			d.byGUID[strings.ToLower(i.Attrs["guid"])] = i
		}
	}
	return d.byGUID[strings.ToLower(guid)]
}

// loadTree returns the JSON tree of a binary DBX of the archives, or nil.
func (s *store) loadTree(gamePath string) *jdoc {
	key := strings.ToLower(gamePath)
	if d, ok := s.trees[key]; ok {
		return d
	}
	var d *jdoc
	if e := s.index[key]; e != nil {
		b, err := os.ReadFile(filepath.Join(s.root, "dbx", filepath.FromSlash(treeRel(e.Name)+".json")))
		if err == nil {
			d = &jdoc{}
			if json.Unmarshal(b, d) != nil {
				d = nil
			}
		}
	}
	s.trees[key] = d
	return d
}

// fields maps field name -> node for the children that carry a name (the last one wins).
func fields(n *jnode) map[string]*jnode {
	out := map[string]*jnode{}
	if n == nil {
		return out
	}
	for _, c := range n.Children {
		if name, ok := c.Attrs["name"]; ok {
			out[name] = c
		}
	}
	return out
}

func textOf(n *jnode) (string, bool) {
	if n == nil || n.Text == nil {
		return "", false
	}
	return *n.Text, true
}

// refOf is the ref attribute, "" when absent or "null".
func refOf(n *jnode) string {
	if n == nil {
		return ""
	}
	v := n.Attrs["ref"]
	if v == "null" {
		return ""
	}
	return v
}

func refPartition(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[:i]
	}
	return ""
}

func refGUID(ref string) string {
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		return ref[i+1:]
	}
	return ref
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(v); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

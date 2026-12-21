package main

// The archive view of the sound step (common.Store of export_sound.py): every record of the archives of a list, kept with its
// archive, so that shadowed copies of a stream can be read too. Contents come straight from the game folder (the stored
// streaming archives are read per record, compressed ones are inflated once, on the first read).

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"bc2export/internal/fbrb"
)

type sArc struct {
	rel string
	arc *fbrb.Archive
}

// payload asks the shared pool each time (it may have dropped the inflated payload to stay within its budget).
func (a *sArc) payload() (*fbrb.Payload, error) {
	return pool.get(a.arc)
}

// sRec is one index record (live or tombstone).
type sRec struct {
	arc  *sArc
	e    *fbrb.Entry
	key  string // lower-case name
	live bool
}

// read returns the bytes of the record (they alias the pool: do not modify them).
func (r *sRec) read() ([]byte, error) {
	return pool.entry(r.arc.arc, r.e)
}

type sStore struct {
	arcs    map[string]*sArc
	records []*sRec
	index   map[string]*sRec // lower-case name -> winner (first live record)
	winners []*sRec          // winners in first-seen order (Store.index.values())
}

func openSoundStore(game string, order []string) (*sStore, error) {
	arcs := make([]*fbrb.Archive, len(order))
	errs := make([]error, len(order))
	var wg sync.WaitGroup
	for i, rel := range order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			arcs[i], errs[i] = fbrb.Open(filepath.Join(game, filepath.FromSlash(rel)))
		}()
	}
	wg.Wait()
	s := &sStore{arcs: map[string]*sArc{}, index: map[string]*sRec{}}
	for i, a := range arcs {
		if errs[i] != nil {
			return nil, errs[i]
		}
		sa := &sArc{rel: order[i], arc: a}
		s.arcs[order[i]] = sa
		for k := range a.Entries {
			e := &a.Entries[k]
			r := &sRec{arc: sa, e: e, key: strings.ToLower(e.Name), live: e.Live()}
			s.records = append(s.records, r)
			if r.live {
				if _, ok := s.index[r.key]; !ok {
					s.index[r.key] = r
					s.winners = append(s.winners, r)
				}
			}
		}
	}
	return s, nil
}

func (s *sStore) has(name string) bool {
	_, ok := s.index[strings.ToLower(name)]
	return ok
}

func (s *sStore) ofType(typ string) []*sRec {
	var out []*sRec
	for _, r := range s.winners {
		if r.e.Type == typ {
			out = append(out, r)
		}
	}
	return out
}

// soundFetcher is fetch(rel, name): the last live record named so in that archive.
type soundFetcher struct {
	recs map[[2]string]*sRec
}

func newSoundFetcher(stores ...*sStore) *soundFetcher {
	f := &soundFetcher{recs: map[[2]string]*sRec{}}
	for _, st := range stores {
		for _, r := range st.records {
			if r.live {
				f.recs[[2]string{r.arc.rel, r.key}] = r
			}
		}
	}
	return f
}

func (f *soundFetcher) fetch(rel, name string) ([]byte, error) {
	r := f.recs[[2]string{rel, strings.ToLower(name)}]
	if r == nil {
		return nil, fmt.Errorf("no record %s in %s", name, rel)
	}
	return r.read()
}

package fbrb

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// makeArchive builds a tiny archive with two live entries and one tombstone.
func makeArchive(compressed bool) ([]byte, []byte, []byte) {
	a, b := []byte("hello"), []byte("world!!")
	payload := append(append([]byte{}, a...), b...)
	strs := []byte("\x00one.dbx\x00<non-resource>\x00two.res\x00Cls\x00gone\x00*deleted*\x00")
	// offsets: "" 0, one.dbx 1, <non-resource> 9, two.res 24, Cls 32, gone 36, *deleted* 41
	var idx []byte
	idx = binary.BigEndian.AppendUint32(idx, 2)
	idx = binary.BigEndian.AppendUint32(idx, uint32(len(strs)))
	idx = append(idx, strs...)
	idx = binary.BigEndian.AppendUint32(idx, 3)
	rec := func(no, fl, off, sz, to uint32) {
		for _, v := range []uint32{no, fl, off, sz, sz, to} {
			idx = binary.BigEndian.AppendUint32(idx, v)
		}
	}
	rec(1, 0x10000, 0, 5, 9)
	rec(24, 0x10000, 5, 7, 32)
	rec(36, 0, 0, 0, 41)
	if compressed {
		idx = append(idx, 1)
	} else {
		idx = append(idx, 0)
	}
	idx = binary.BigEndian.AppendUint32(idx, uint32(len(payload)))
	blob := append(gz(idx), 0, 0, 0, 0, 0, 0) // padding after the gzip stream
	head := append([]byte("FbRB"), binary.BigEndian.AppendUint32(nil, uint32(len(blob)))...)
	file := append(append(head, blob...), func() []byte {
		if compressed {
			return gz(payload)
		}
		return payload
	}()...)
	return file, a, b
}

func TestArchive(t *testing.T) {
	for _, compressed := range []bool{false, true} {
		file, a, b := makeArchive(compressed)
		path := filepath.Join(t.TempDir(), "t.fbrb")
		if err := os.WriteFile(path, file, 0o644); err != nil {
			t.Fatal(err)
		}
		ar, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if ar.Compressed != compressed || len(ar.Entries) != 3 || ar.Version != 2 {
			t.Fatalf("index %+v", ar)
		}
		if e := ar.Entries; e[0].Name != "one.dbx" || e[0].Type != "<non-resource>" || !e[0].Live() ||
			e[1].Name != "two.res" || e[1].Type != "Cls" || e[2].Live() || e[2].Type != "*deleted*" {
			t.Fatalf("entries %+v", ar.Entries)
		}
		pl, err := ar.OpenPayload()
		if err != nil {
			t.Fatal(err)
		}
		defer pl.Close()
		for i, want := range [][]byte{a, b} {
			got, err := pl.Read(&ar.Entries[i])
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("compressed=%v entry %d: %q %v", compressed, i, got, err)
			}
		}
		over := Entry{Offset: 10, Size: 50}
		if _, err := pl.Read(&over); err == nil {
			t.Fatal("expected short read error")
		}
	}
}

// A payload read from the file InflateTo writes gives the bytes of the payload inflated into memory.
func TestInflated(t *testing.T) {
	file, a, b := makeArchive(true)
	dir := t.TempDir()
	path := filepath.Join(dir, "t.fbrb")
	if err := os.WriteFile(path, file, 0o644); err != nil {
		t.Fatal(err)
	}
	ar, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	inf, err := os.Create(filepath.Join(dir, "t.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := ar.InflateTo(inf); err != nil {
		t.Fatal(err)
	}
	inf.Close()
	pl, err := ar.OpenInflated(inf.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer pl.Close()
	for i, want := range [][]byte{a, b} {
		got, err := pl.Read(&ar.Entries[i])
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("entry %d: %q %v", i, got, err)
		}
	}
	over := Entry{Offset: 10, Size: 50}
	if _, err := pl.Read(&over); err == nil {
		t.Fatal("expected short read error")
	}
}

func TestNotArchive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x")
	os.WriteFile(path, []byte("nope nope nope"), 0o644)
	if _, err := Open(path); err == nil {
		t.Fatal("expected error")
	}
}

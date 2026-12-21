// Package fbrb reads Battlefield Bad Company 2 FBRB archives (read-only).
//
// Layout (see bc2-client-recorder/work/tools/fbrb.py):
//
//	'FbRB', u32 BE N, N bytes index blob (a gzip stream, possibly followed by padding),
//	payload at file offset 8+N.
//	Index (after gunzip): u32 version, u32 S, S bytes of NUL-terminated strings, u32 count,
//	count x 6 u32 BE (name_off, flags, offset, size, size2, type_off), 5-byte trailer
//	(u8 payload_compressed, u32 BE total payload size).
//	payload_compressed=1: the whole payload is ONE gzip stream; entry offsets address the
//	decompressed stream. Otherwise entries are stored at payload base + offset.
package fbrb

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
)

// Entry is one index record.
type Entry struct {
	Name, Type string
	Flags      uint32
	Offset     uint32
	Size       uint32
	Size2      uint32
}

// Live reports whether the record is a live entry (not a tombstone).
func (e *Entry) Live() bool { return e.Flags&0x10000 != 0 }

// Archive is the parsed index of one archive file.
type Archive struct {
	Path         string
	Version      uint32
	Entries      []Entry
	Compressed   bool
	PayloadTotal uint32
	PayloadBase  int64
}

func latin1(b []byte) string {
	ascii := true
	for _, c := range b {
		if c >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return string(b)
	}
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// Latin1 converts bytes to a string, one rune per byte (as Python's latin-1 decode).
func Latin1(b []byte) string { return latin1(b) }

// Open reads and parses the index of an archive.
func Open(path string) (*Archive, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var head [8]byte
	if _, err := io.ReadFull(f, head[:]); err != nil || string(head[:4]) != "FbRB" {
		return nil, fmt.Errorf("not an FbRB archive: %s", path)
	}
	n := binary.BigEndian.Uint32(head[4:])
	blob := make([]byte, n)
	if _, err := io.ReadFull(f, blob); err != nil {
		return nil, fmt.Errorf("%s: index blob: %w", path, err)
	}
	a, err := ParseIndex(blob)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	a.Path = path
	a.PayloadBase = 8 + int64(n)
	return a, nil
}

// ParseIndex parses the (gzip) index blob.
func ParseIndex(blob []byte) (*Archive, error) {
	zr, err := gzip.NewReader(bytes.NewReader(blob))
	if err != nil {
		return nil, fmt.Errorf("index gzip: %w", err)
	}
	zr.Multistream(false) // padding may follow the stream
	idx, err := io.ReadAll(zr)
	if err != nil {
		return nil, fmt.Errorf("index gzip: %w", err)
	}
	if len(idx) < 8 {
		return nil, errors.New("index too short")
	}
	a := &Archive{Version: binary.BigEndian.Uint32(idx)}
	ssz := int(binary.BigEndian.Uint32(idx[4:]))
	if 8+ssz+4 > len(idx) {
		return nil, errors.New("index string table out of range")
	}
	strs := idx[8 : 8+ssz]
	pos := 8 + ssz
	count := int(binary.BigEndian.Uint32(idx[pos:]))
	pos += 4
	if pos+24*count+5 != len(idx) {
		return nil, fmt.Errorf("unexpected index size: %d records, %d bytes left after strings", count, len(idx)-pos)
	}
	cache := map[uint32]string{}
	str := func(o uint32) (string, error) {
		if s, ok := cache[o]; ok {
			return s, nil
		}
		if int(o) >= len(strs) {
			return "", errors.New("string offset out of range")
		}
		end := bytes.IndexByte(strs[o:], 0)
		if end < 0 {
			return "", errors.New("unterminated string")
		}
		s := latin1(strs[o : int(o)+end])
		cache[o] = s
		return s, nil
	}
	a.Entries = make([]Entry, count)
	for i := range a.Entries {
		r := idx[pos+24*i:]
		no, to := binary.BigEndian.Uint32(r), binary.BigEndian.Uint32(r[20:])
		name, err := str(no)
		if err != nil {
			return nil, err
		}
		typ, err := str(to)
		if err != nil {
			return nil, err
		}
		a.Entries[i] = Entry{Name: name, Type: typ, Flags: binary.BigEndian.Uint32(r[4:]),
			Offset: binary.BigEndian.Uint32(r[8:]), Size: binary.BigEndian.Uint32(r[12:]),
			Size2: binary.BigEndian.Uint32(r[16:])}
	}
	tr := idx[pos+24*count:]
	a.Compressed = tr[0] == 1
	a.PayloadTotal = binary.BigEndian.Uint32(tr[1:])
	return a, nil
}

// Payload gives access to entry bytes. Compressed archives are inflated into memory once (OpenPayload) or read from a file that
// holds the inflated payload (OpenInflated); stored archives are read with ReadAt per entry. Safe for concurrent Read calls.
type Payload struct {
	a    *Archive
	blob []byte   // the inflated payload in memory (nil when read from f)
	f    *os.File // the archive (stored) or the inflated payload file
	base int64    // file offset of entry offset 0 in f
}

// OpenPayload prepares reading of entry data. Close it when done.
func (a *Archive) OpenPayload() (*Payload, error) {
	f, err := os.Open(a.Path)
	if err != nil {
		return nil, err
	}
	p := &Payload{a: a, f: f, base: a.PayloadBase}
	if !a.Compressed {
		return p, nil
	}
	defer func() { f.Close(); p.f = nil }()
	zr, err := a.inflater(f)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.Grow(int(a.PayloadTotal))
	if _, err := io.Copy(&buf, zr); err != nil {
		return nil, fmt.Errorf("%s: payload gzip: %w", a.Path, err)
	}
	p.blob = buf.Bytes()
	return p, nil
}

// inflater is the gzip reader of the payload of a compressed archive open as f.
func (a *Archive) inflater(f *os.File) (*gzip.Reader, error) {
	if _, err := f.Seek(a.PayloadBase, io.SeekStart); err != nil {
		return nil, err
	}
	zr, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: payload gzip: %w", a.Path, err)
	}
	zr.Multistream(false)
	return zr, nil
}

// InflateTo writes the inflated payload of a compressed archive to w (the file OpenInflated reads).
func (a *Archive) InflateTo(w io.Writer) error {
	if !a.Compressed {
		return fmt.Errorf("%s: not a compressed archive", a.Path)
	}
	f, err := os.Open(a.Path)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := a.inflater(f)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, zr); err != nil {
		return fmt.Errorf("%s: payload gzip: %w", a.Path, err)
	}
	return nil
}

// OpenInflated reads the entries of a compressed archive from path, a file InflateTo wrote, with ReadAt per entry. Close it when done.
func (a *Archive) OpenInflated(path string) (*Payload, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return &Payload{a: a, f: f}, nil
}

// Close releases the file.
func (p *Payload) Close() {
	if p.f != nil {
		p.f.Close()
		p.f = nil
	}
}

// Read returns the bytes of an entry. For a payload inflated into memory the slice aliases the
// shared buffer: do not modify it.
func (p *Payload) Read(e *Entry) ([]byte, error) {
	if p.f == nil {
		end := uint64(e.Offset) + uint64(e.Size)
		if end > uint64(len(p.blob)) {
			return nil, fmt.Errorf("read %d of %d bytes", max(0, len(p.blob)-int(e.Offset)), e.Size)
		}
		return p.blob[e.Offset:end], nil
	}
	buf := make([]byte, e.Size)
	n, err := p.f.ReadAt(buf, p.base+int64(e.Offset))
	if n != len(buf) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return nil, fmt.Errorf("read %d of %d bytes: %w", n, e.Size, err)
	}
	return buf, nil
}

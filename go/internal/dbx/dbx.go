// Package dbx parses the binary DBX format of Bad Company 2 and writes it as JSON.
//
// Layout (see bc2-client-recorder/work/tools/fbrb.py):
//
//	'{binary}', u32 BE tree_off at +8, u32 0, u32 tree_off-24, u32 K at +20,
//	K x u32 BE string offsets (relative to 24+4K), NUL-terminated strings.
//	Tree at tree_off, nodes: varint tag (string index, 0 closes the open element),
//	u8 flags (high nibble kind, low nibble attribute count), attr pairs of varint string
//	indices, then by kind: 10 element (+1 pad byte, push), 2 string index, 7 count/width/
//	raw bytes, 6 count/raw bytes.
package dbx

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"bc2export/internal/fbrb"
)

// Value kinds.
const (
	KindElem  = 10
	KindStr   = 2
	KindRaw   = 7
	KindBytes = 6
)

// Attr is one attribute; a repeated key keeps its first position and takes the last value
// (as a Python dict).
type Attr struct{ Key, Val string }

// Node is one tree node.
type Node struct {
	Tag      string
	Attrs    []Attr
	Kind     int
	Text     string
	Count    int
	Width    int
	Raw      []byte // aliases the input buffer
	Children []*Node
}

// Attr returns an attribute value.
func (n *Node) Attr(key string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

type parseError string

func (e parseError) Error() string { return string(e) }

// Parse parses a binary DBX. The returned root is synthetic; its children are the top-level
// elements (parsing stops when the first top-level element closes, as fbrb.py does).
func Parse(data []byte) (root *Node, err error) {
	defer func() {
		if r := recover(); r != nil {
			if pe, ok := r.(parseError); ok {
				root, err = nil, pe
				return
			}
			panic(r)
		}
	}()
	if len(data) < 24 || string(data[:8]) != "{binary}" {
		return nil, parseError("not a binary DBX")
	}
	treeOff := int(binary.BigEndian.Uint32(data[8:]))
	k := int(binary.BigEndian.Uint32(data[20:]))
	sb := 24 + 4*k
	if k < 0 || sb > len(data) || treeOff > len(data) {
		return nil, parseError("header out of range")
	}
	strs := make([]string, k)
	for i := range strs {
		o := sb + int(binary.BigEndian.Uint32(data[24+4*i:]))
		if o >= len(data) {
			return nil, parseError("string offset out of range")
		}
		end := bytes.IndexByte(data[o:], 0)
		if end < 0 {
			return nil, parseError("unterminated string")
		}
		strs[i] = fbrb.Latin1(data[o : o+end])
	}
	pos := treeOff
	vi := func() int {
		v, sh := 0, uint(0)
		for {
			if pos >= len(data) {
				panic(parseError("varint past end"))
			}
			b := data[pos]
			pos++
			v |= int(b&127) << sh
			if b < 128 {
				return v
			}
			sh += 7
			if sh > 56 {
				panic(parseError("varint too long"))
			}
		}
	}
	str := func(i int) string {
		if i < 0 || i >= len(strs) {
			panic(parseError("string index out of range"))
		}
		return strs[i]
	}
	take := func(n int) []byte {
		if n < 0 || pos+n > len(data) {
			panic(parseError("value past end"))
		}
		b := data[pos : pos+n]
		pos += n
		return b
	}
	root = &Node{Tag: "#root", Kind: KindElem}
	stack := []*Node{root}
	for pos < len(data) && len(stack) > 0 {
		start := pos
		t := vi()
		if t == 0 {
			stack = stack[:len(stack)-1]
			if len(stack) == 1 {
				break
			}
			continue
		}
		if pos >= len(data) {
			panic(parseError("flags past end"))
		}
		fl := data[pos]
		pos++
		n := &Node{Tag: str(t), Kind: int(fl >> 4)}
		for i := 0; i < int(fl&15); i++ {
			a := str(vi())
			v := str(vi())
			set := false
			for j := range n.Attrs {
				if n.Attrs[j].Key == a {
					n.Attrs[j].Val, set = v, true
					break
				}
			}
			if !set {
				n.Attrs = append(n.Attrs, Attr{a, v})
			}
		}
		top := stack[len(stack)-1]
		top.Children = append(top.Children, n)
		switch n.Kind {
		case KindElem:
			take(1)
			stack = append(stack, n)
		case KindStr:
			n.Text = str(vi())
		case KindRaw:
			n.Count = vi()
			n.Width = vi()
			n.Raw = take(n.Count * n.Width)
		case KindBytes:
			n.Count = vi()
			n.Width = 1
			n.Raw = take(n.Count)
		default:
			return nil, parseError(fmt.Sprintf("unknown DBX value kind %d at %d", n.Kind, start))
		}
	}
	return root, nil
}

// References collects the partition names referenced by "ref" attributes, sorted, case-folded
// (the part of the value before the last '/'; "null" and values without '/' are ignored).
func References(root *Node) []string {
	found := map[string]struct{}{}
	var walk func(n *Node)
	walk = func(n *Node) {
		if v, ok := n.Attr("ref"); ok && v != "" && v != "null" {
			if i := strings.LastIndexByte(v, '/'); i >= 0 {
				found[strings.ToLower(v[:i])] = struct{}{}
			}
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(root)
	out := make([]string, 0, len(found))
	for k := range found {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// AppendJSON appends {"game_path":...,"archive":...,"tree":[...]} for a parsed DBX.
func AppendJSON(b []byte, root *Node, gamePath, archive string) []byte {
	b = append(b, `{"game_path":`...)
	b = appendString(b, gamePath)
	b = append(b, `,"archive":`...)
	b = appendString(b, archive)
	b = append(b, `,"tree":[`...)
	for i, c := range root.Children {
		if i > 0 {
			b = append(b, ',')
		}
		b = appendNode(b, c)
	}
	return append(b, "]}"...)
}

const hexdigits = "0123456789abcdef"

func appendHex(b []byte, raw []byte) []byte {
	for _, c := range raw {
		b = append(b, hexdigits[c>>4], hexdigits[c&15])
	}
	return b
}

func appendNode(b []byte, n *Node) []byte {
	b = append(b, `{"tag":`...)
	b = appendString(b, n.Tag)
	if len(n.Attrs) > 0 {
		b = append(b, `,"attrs":{`...)
		for i, a := range n.Attrs {
			if i > 0 {
				b = append(b, ',')
			}
			b = appendString(b, a.Key)
			b = append(b, ':')
			b = appendString(b, a.Val)
		}
		b = append(b, '}')
	}
	switch n.Kind {
	case KindElem:
		if len(n.Children) > 0 {
			b = append(b, `,"children":[`...)
			for i, c := range n.Children {
				if i > 0 {
					b = append(b, ',')
				}
				b = appendNode(b, c)
			}
			b = append(b, ']')
		}
	case KindStr:
		b = append(b, `,"text":`...)
		b = appendString(b, n.Text)
	case KindBytes:
		b = append(b, `,"bytes_hex":"`...)
		b = appendHex(b, n.Raw)
		b = append(b, '"')
	case KindRaw:
		b = append(b, `,"count":`...)
		b = strconv.AppendInt(b, int64(n.Count), 10)
		b = append(b, `,"width":`...)
		b = strconv.AppendInt(b, int64(n.Width), 10)
		b = append(b, `,"be_hex":"`...)
		b = appendHex(b, n.Raw)
		b = append(b, '"')
		switch n.Width {
		case 4:
			b = append(b, `,"float32":[`...)
			for i := 0; i < n.Count; i++ {
				if i > 0 {
					b = append(b, ',')
				}
				f := float64(math.Float32frombits(binary.BigEndian.Uint32(n.Raw[4*i:])))
				switch {
				case math.IsNaN(f):
					b = append(b, `"NaN"`...)
				case math.IsInf(f, 1):
					b = append(b, `"Inf"`...)
				case math.IsInf(f, -1):
					b = append(b, `"-Inf"`...)
				default:
					b = strconv.AppendFloat(b, f, 'g', 9, 64) // clean_float: 9 significant digits
				}
			}
			b = append(b, `],"int32":[`...)
			for i := 0; i < n.Count; i++ {
				if i > 0 {
					b = append(b, ',')
				}
				b = strconv.AppendInt(b, int64(int32(binary.BigEndian.Uint32(n.Raw[4*i:]))), 10)
			}
			b = append(b, ']')
		case 2:
			b = append(b, `,"int16":[`...)
			for i := 0; i < n.Count; i++ {
				if i > 0 {
					b = append(b, ',')
				}
				b = strconv.AppendInt(b, int64(int16(binary.BigEndian.Uint16(n.Raw[2*i:]))), 10)
			}
			b = append(b, ']')
		}
	}
	return append(b, '}')
}

// appendString writes a JSON string the way Python's json.dumps(ensure_ascii=False) does.
func appendString(b []byte, s string) []byte {
	b = append(b, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c >= utf8.RuneSelf {
			_, w := utf8.DecodeRuneInString(s[i:])
			b = append(b, s[i:i+w]...)
			i += w
			continue
		}
		switch c {
		case '"':
			b = append(b, `\"`...)
		case '\\':
			b = append(b, `\\`...)
		case '\n':
			b = append(b, `\n`...)
		case '\r':
			b = append(b, `\r`...)
		case '\t':
			b = append(b, `\t`...)
		case '\b':
			b = append(b, `\b`...)
		case '\f':
			b = append(b, `\f`...)
		default:
			if c < 0x20 {
				b = append(b, `\u00`...)
				b = append(b, hexdigits[c>>4], hexdigits[c&15])
			} else {
				b = append(b, c)
			}
		}
		i++
	}
	return append(b, '"')
}

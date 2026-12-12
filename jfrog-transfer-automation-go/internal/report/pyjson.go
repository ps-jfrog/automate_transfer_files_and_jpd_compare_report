package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf16"
)

// jnode is an order-preserving JSON tree so the files we write match Python's
// json.dumps(..., indent=2) (which keeps dict insertion order, escapes
// non-ASCII as \uXXXX and does not HTML-escape).
type jnode struct {
	kind  byte // 'o' object, 'a' array, 's' string, 'n' number/literal text
	text  string
	keys  []string
	vals  []*jnode
	items []*jnode
}

func jstr(s string) *jnode { return &jnode{kind: 's', text: s} }
func jint(n int) *jnode    { return &jnode{kind: 'n', text: fmt.Sprint(n)} }
func jarr(ss []string) *jnode {
	n := &jnode{kind: 'a'}
	for _, s := range ss {
		n.items = append(n.items, jstr(s))
	}
	return n
}
func jobj() *jnode { return &jnode{kind: 'o'} }

func (n *jnode) set(k string, v *jnode) {
	for i, e := range n.keys {
		if e == k {
			n.vals[i] = v
			return
		}
	}
	n.keys = append(n.keys, k)
	n.vals = append(n.vals, v)
}

func (n *jnode) get(k string) (*jnode, bool) {
	for i, e := range n.keys {
		if e == k {
			return n.vals[i], true
		}
	}
	return nil, false
}

func parseJNode(raw []byte) (*jnode, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	n, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after JSON value")
	}
	return n, nil
}

func parseValue(dec *json.Decoder) (*jnode, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			o := jobj()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				o.set(kt.(string), v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return o, nil
		}
		a := &jnode{kind: 'a'}
		for dec.More() {
			v, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			a.items = append(a.items, v)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return a, nil
	case string:
		return jstr(t), nil
	case json.Number:
		return &jnode{kind: 'n', text: t.String()}, nil
	case bool:
		if t {
			return &jnode{kind: 'n', text: "true"}, nil
		}
		return &jnode{kind: 'n', text: "false"}, nil
	case nil:
		return &jnode{kind: 'n', text: "null"}, nil
	}
	return nil, fmt.Errorf("unexpected token %v", tok)
}

// pyQuote mirrors json.dumps string encoding with ensure_ascii=True.
func pyQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		case r < 0x7f+1:
			b.WriteRune(r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// pyDumps renders the tree like json.dumps(obj, indent=2).
func pyDumps(n *jnode) string {
	var b strings.Builder
	writeNode(&b, n, 0)
	return b.String()
}

func writeNode(b *strings.Builder, n *jnode, level int) {
	pad := strings.Repeat("  ", level+1)
	end := strings.Repeat("  ", level)
	switch n.kind {
	case 's':
		b.WriteString(pyQuote(n.text))
	case 'n':
		b.WriteString(n.text)
	case 'a':
		if len(n.items) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, it := range n.items {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(pad)
			writeNode(b, it, level+1)
		}
		b.WriteString("\n" + end + "]")
	case 'o':
		if len(n.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range n.keys {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(pad + pyQuote(k) + ": ")
			writeNode(b, n.vals[i], level+1)
		}
		b.WriteString("\n" + end + "}")
	}
}

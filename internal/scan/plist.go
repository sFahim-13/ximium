package scan

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"io"
	"strings"
	"unicode/utf16"
)

// plist reads the texts at the top of a property list, in either of its forms.
// Everything else in it is left out.
func plist(b []byte) map[string]string {
	if bytes.HasPrefix(b, []byte("bplist00")) {
		return binaryPlist(b)
	}
	m := map[string]string{}
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	depth, key := 0, ""
	for {
		t, err := d.Token()
		if err != nil {
			return m
		}
		switch e := t.(type) {
		case xml.StartElement:
			switch e.Name.Local {
			case "plist":
			case "dict", "array":
				depth++
			case "key", "string":
				var s string
				if d.DecodeElement(&s, &e) == io.EOF || depth != 1 {
					continue
				}
				if e.Name.Local == "key" {
					key = s
				} else if key != "" {
					m[key], key = strings.TrimSpace(s), ""
				}
			default: // numbers, dates and the like
				if depth == 1 {
					if e.Name.Local == "true" {
						m[key] = "true"
					}
					key = ""
				}
			}
		case xml.EndElement:
			if e.Name.Local == "dict" || e.Name.Local == "array" {
				depth--
				if depth == 1 {
					key = ""
				}
			}
		}
	}
}

func binaryPlist(b []byte) map[string]string {
	if len(b) < 40 {
		return nil
	}
	end := b[len(b)-32:]
	offSize, refSize := int(end[6]), int(end[7])
	count, top, table := binary.BigEndian.Uint64(end[8:]), binary.BigEndian.Uint64(end[16:]), binary.BigEndian.Uint64(end[24:])
	if offSize < 1 || offSize > 8 || refSize < 1 || refSize > 8 || count > 1<<20 || table > uint64(len(b)) || table+count*uint64(offSize) > uint64(len(b)) {
		return nil
	}
	num := func(at, n int) (v uint64) {
		if at < 0 || at+n > len(b) {
			return 0
		}
		for _, c := range b[at : at+n] {
			v = v<<8 | uint64(c)
		}
		return v
	}
	where := func(i uint64) int {
		if i >= count {
			return len(b)
		}
		return int(num(int(table)+int(i)*offSize, offSize))
	}
	// head reads the first byte of an object: what it is and how long.
	head := func(at int) (kind byte, n, body int) {
		if at < 0 || at >= len(b) {
			return 0, 0, len(b)
		}
		kind, n, body = b[at]>>4, int(b[at]&15), at+1
		if n == 15 && kind >= 4 && body < len(b) {
			size := 1 << (b[body] & 15)
			n = int(num(body+1, size) & 0x7fffffff)
			body += 1 + size
		}
		return kind, n, body
	}
	text := func(i uint64) string {
		at := where(i)
		kind, n, body := head(at)
		switch {
		case at < len(b) && b[at] == 9:
			return "true"
		case kind == 5 && body+n <= len(b):
			return string(b[body : body+n])
		case kind == 6 && body+2*n <= len(b):
			u := make([]uint16, n)
			for i := range u {
				u[i] = binary.BigEndian.Uint16(b[body+2*i:])
			}
			return string(utf16.Decode(u))
		}
		return ""
	}
	kind, n, body := head(where(top))
	if kind != 13 || body+2*n*refSize > len(b) {
		return nil
	}
	m := make(map[string]string, n)
	for i := range n {
		if v := text(num(body+(n+i)*refSize, refSize)); v != "" {
			m[text(num(body+i*refSize, refSize))] = strings.TrimSpace(v)
		}
	}
	return m
}

// Package sqlite reads rows out of a SQLite database file without writing to
// it, locking it or needing the SQLite library. It understands ordinary rowid
// tables, overflow pages and a write-ahead log left by a running program,
// which is all Ximium needs to list n8n workflows while n8n is open.
package sqlite

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
)

// ErrNoTable is returned when the table does not exist.
var ErrNoTable = errors.New("sqlite: no such table")

const maxDepth = 40

// DB is an open database file.
type DB struct {
	f        *os.File
	wal      *os.File
	pageSize int
	usable   int
	walPage  map[uint32]int64 // page number -> offset of its newest committed copy
}

// Open reads the header and indexes the write-ahead log, if there is one.
func Open(path string) (*DB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	db := &DB{f: f, walPage: map[uint32]int64{}}
	h := make([]byte, 100)
	if _, err := io.ReadFull(io.NewSectionReader(f, 0, 100), h); err != nil {
		f.Close()
		return nil, fmt.Errorf("sqlite: short header: %w", err)
	}
	if string(h[:16]) != "SQLite format 3\x00" {
		f.Close()
		return nil, errors.New("sqlite: not a database")
	}
	db.pageSize = int(binary.BigEndian.Uint16(h[16:]))
	if db.pageSize == 1 {
		db.pageSize = 65536
	}
	if db.pageSize < 512 || db.pageSize&(db.pageSize-1) != 0 {
		f.Close()
		return nil, errors.New("sqlite: bad page size")
	}
	db.usable = db.pageSize - int(h[20])
	if w, err := os.Open(path + "-wal"); err == nil {
		db.wal = w
		db.indexWAL()
	}
	return db, nil
}

// Close releases the files.
func (db *DB) Close() {
	db.f.Close()
	if db.wal != nil {
		db.wal.Close()
	}
}

func (db *DB) indexWAL() {
	h := make([]byte, 32)
	if _, err := io.ReadFull(io.NewSectionReader(db.wal, 0, 32), h); err != nil {
		return
	}
	magic := binary.BigEndian.Uint32(h)
	if magic&^1 != 0x377f0682 || int(binary.BigEndian.Uint32(h[8:])) != db.pageSize {
		return
	}
	var order binary.ByteOrder = binary.LittleEndian
	if magic&1 == 1 {
		order = binary.BigEndian
	}
	s0, s1 := checksum(order, 0, 0, h[:24])
	if s0 != binary.BigEndian.Uint32(h[24:]) || s1 != binary.BigEndian.Uint32(h[28:]) {
		return
	}
	pending := map[uint32]int64{}
	frame := make([]byte, 24+db.pageSize)
	for off := int64(32); ; off += int64(len(frame)) {
		if _, err := io.ReadFull(io.NewSectionReader(db.wal, off, int64(len(frame))), frame); err != nil {
			return
		}
		if string(frame[8:16]) != string(h[16:24]) {
			return // left over from before the log was restarted
		}
		s0, s1 = checksum(order, s0, s1, frame[:8])
		s0, s1 = checksum(order, s0, s1, frame[24:])
		if s0 != binary.BigEndian.Uint32(frame[16:]) || s1 != binary.BigEndian.Uint32(frame[20:]) {
			return
		}
		pending[binary.BigEndian.Uint32(frame)] = off + 24
		if binary.BigEndian.Uint32(frame[4:]) != 0 { // commit
			for p, o := range pending {
				db.walPage[p] = o
			}
			clear(pending)
		}
	}
}

func checksum(order binary.ByteOrder, s0, s1 uint32, b []byte) (uint32, uint32) {
	for i := 0; i+8 <= len(b); i += 8 {
		s0 += order.Uint32(b[i:]) + s1
		s1 += order.Uint32(b[i+4:]) + s0
	}
	return s0, s1
}

func (db *DB) page(n uint32) ([]byte, error) {
	if n == 0 {
		return nil, errors.New("sqlite: page zero")
	}
	b := make([]byte, db.pageSize)
	var err error
	if off, ok := db.walPage[n]; ok {
		_, err = io.ReadFull(io.NewSectionReader(db.wal, off, int64(db.pageSize)), b)
	} else {
		_, err = io.ReadFull(io.NewSectionReader(db.f, int64(n-1)*int64(db.pageSize), int64(db.pageSize)), b)
	}
	return b, err
}

// varint decodes SQLite's 1-9 byte big-endian integer.
func varint(b []byte) (int64, int) {
	var v uint64
	for i := 0; i < 9; i++ {
		if i >= len(b) {
			return 0, 0
		}
		if i == 8 {
			return int64(v<<8 | uint64(b[i])), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i] < 0x80 {
			return int64(v), i + 1
		}
	}
	return 0, 0
}

// payload gives access to one record, following overflow pages on demand.
type payload struct {
	db    *DB
	size  int64
	have  []byte
	next  uint32
	steps int
}

func (p *payload) bytes(from, to int64) ([]byte, error) {
	if from < 0 || to < from || to > p.size {
		return nil, errors.New("sqlite: record out of range")
	}
	for int64(len(p.have)) < to {
		if p.next == 0 || p.steps > 1<<20 {
			return nil, errors.New("sqlite: broken overflow chain")
		}
		pg, err := p.db.page(p.next)
		if err != nil {
			return nil, err
		}
		p.steps++
		p.next = binary.BigEndian.Uint32(pg)
		take := int64(p.db.usable - 4)
		if left := p.size - int64(len(p.have)); take > left {
			take = left
		}
		p.have = append(p.have, pg[4:4+take]...)
	}
	return p.have[from:to], nil
}

func (db *DB) walk(root uint32, depth int, fn func(rowid int64, p *payload) (bool, error)) (bool, error) {
	if depth > maxDepth {
		return false, errors.New("sqlite: tree too deep")
	}
	pg, err := db.page(root)
	if err != nil {
		return false, err
	}
	h := 0
	if root == 1 {
		h = 100
	}
	kind := pg[h]
	cells := int(binary.BigEndian.Uint16(pg[h+3:]))
	ptr := h + 8
	if kind == 0x05 {
		ptr = h + 12
	}
	for i := 0; i < cells; i++ {
		c := int(binary.BigEndian.Uint16(pg[ptr+2*i:]))
		if c >= db.usable {
			return false, errors.New("sqlite: bad cell pointer")
		}
		switch kind {
		case 0x05:
			more, err := db.walk(binary.BigEndian.Uint32(pg[c:]), depth+1, fn)
			if err != nil || !more {
				return more, err
			}
		case 0x0d:
			size, n := varint(pg[c:])
			rowid, m := varint(pg[c+n:])
			if n == 0 || m == 0 || size < 0 {
				return false, errors.New("sqlite: bad cell")
			}
			c += n + m
			local := size
			var next uint32
			if u := int64(db.usable); size > u-35 {
				min := (u-12)*32/255 - 23
				local = min + (size-min)%(u-4)
				if local > u-35 {
					local = min
				}
				next = binary.BigEndian.Uint32(pg[c+int(local):])
			}
			p := &payload{db: db, size: size, have: append([]byte(nil), pg[c:c+int(local)]...), next: next}
			more, err := fn(rowid, p)
			if err != nil || !more {
				return more, err
			}
		default:
			return false, fmt.Errorf("sqlite: unexpected page type %#x", kind)
		}
	}
	if kind == 0x05 {
		return db.walk(binary.BigEndian.Uint32(pg[h+8:]), depth+1, fn)
	}
	return true, nil
}

// record decodes the wanted columns (by position) of one row.
func record(p *payload, want []int) ([]any, error) {
	head, err := p.bytes(0, min(9, p.size))
	if err != nil {
		return nil, err
	}
	hsize, n := varint(head)
	if n == 0 || hsize < int64(n) {
		return nil, errors.New("sqlite: bad record")
	}
	hb, err := p.bytes(0, hsize)
	if err != nil {
		return nil, err
	}
	last := -1
	for _, w := range want {
		last = max(last, w)
	}
	type span struct{ typ, off int64 }
	var spans []span
	off := hsize
	for i := int64(n); i < hsize && len(spans) <= last; {
		t, k := varint(hb[i:])
		if k == 0 || t < 0 {
			return nil, errors.New("sqlite: bad column type")
		}
		i += int64(k)
		spans = append(spans, span{t, off})
		off += width(t)
	}
	out := make([]any, len(want))
	for i, w := range want {
		if w < 0 || w >= len(spans) {
			continue // column added after this row was written
		}
		s := spans[w]
		b, err := p.bytes(s.off, s.off+width(s.typ))
		if err != nil {
			return nil, err
		}
		switch {
		case s.typ == 0:
		case s.typ <= 6:
			v := int64(int8(b[0]))
			for _, x := range b[1:] {
				v = v<<8 | int64(x)
			}
			out[i] = v
		case s.typ == 7:
			out[i] = math.Float64frombits(binary.BigEndian.Uint64(b))
		case s.typ == 8:
			out[i] = int64(0)
		case s.typ == 9:
			out[i] = int64(1)
		case s.typ >= 13 && s.typ%2 == 1:
			out[i] = string(b)
		default:
			out[i] = append([]byte(nil), b...)
		}
	}
	return out, nil
}

func width(t int64) int64 {
	switch {
	case t >= 12:
		return (t - 12) / 2
	case t == 7 || t == 6:
		return 8
	case t == 5:
		return 6
	case t <= 4:
		return t
	}
	return 0
}

// Rows calls fn with the named columns of every row until fn returns false.
// Columns the table does not have come back as nil.
func (db *DB) Rows(table string, cols []string, fn func(rowid int64, row []any) bool) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("sqlite: damaged page: %v", r)
		}
	}()
	var root uint32
	var ddl string
	_, err = db.walk(1, 0, func(_ int64, p *payload) (bool, error) {
		row, err := record(p, []int{0, 2, 3, 4})
		if err != nil {
			return false, err
		}
		if row[0] == "table" && row[1] == table {
			n, _ := row[2].(int64)
			root = uint32(n)
			ddl, _ = row[3].(string)
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	if root == 0 {
		return ErrNoTable
	}
	names, alias := columns(ddl)
	want := make([]int, len(cols))
	for i, c := range cols {
		want[i] = -1
		for j, n := range names {
			if strings.EqualFold(n, c) {
				want[i] = j
			}
		}
	}
	_, err = db.walk(root, 0, func(rowid int64, p *payload) (bool, error) {
		row, err := record(p, want)
		if err != nil {
			return false, err
		}
		for i, w := range want {
			if w >= 0 && w == alias {
				row[i] = rowid
			}
		}
		return fn(rowid, row), nil
	})
	return err
}

// columns pulls the column names out of a CREATE TABLE statement. alias is
// the position of an INTEGER PRIMARY KEY column, or -1.
func columns(ddl string) (names []string, alias int) {
	alias = -1
	i := strings.IndexByte(ddl, '(')
	if i < 0 {
		return nil, alias
	}
	depth, start := 0, i+1
	var quote byte
	add := func(def string) {
		def = strings.TrimSpace(def)
		if def == "" {
			return
		}
		name, rest := def, ""
		if c := def[0]; c == '"' || c == '`' || c == '[' || c == '\'' {
			end := c
			if c == '[' {
				end = ']'
			}
			if j := strings.IndexByte(def[1:], end); j >= 0 {
				name, rest = def[1:1+j], def[j+2:]
			}
		} else {
			if j := strings.IndexAny(def, " \t\r\n("); j >= 0 {
				name, rest = def[:j], def[j:]
			}
			switch strings.ToUpper(name) {
			case "CONSTRAINT", "PRIMARY", "UNIQUE", "CHECK", "FOREIGN":
				return
			}
		}
		f := strings.Fields(strings.ToUpper(rest))
		if len(f) >= 3 && f[0] == "INTEGER" && f[1] == "PRIMARY" && strings.HasPrefix(f[2], "KEY") {
			alias = len(names)
		}
		names = append(names, name)
	}
	for j := i; j < len(ddl); j++ {
		c := ddl[j]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '[':
			quote = ']'
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				add(ddl[start:j])
				return names, alias
			}
		case ',':
			if depth == 1 {
				add(ddl[start:j])
				start = j + 1
			}
		}
	}
	return names, alias
}

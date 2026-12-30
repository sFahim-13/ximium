// Package ntfs lists every file on an NTFS volume by reading its master file
// table straight from the disk, the way Everything does, instead of opening
// folders one by one. It only ever reads.
package ntfs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
)

const (
	rootRecord = 5
	noParent   = ^uint32(0)
)

type entry struct {
	parent    uint32
	seq       uint16
	parentSeq uint16
	nameOff   uint32
	nameLen   uint16
	flags     uint8
	size      int64
	mtime     int64 // unix seconds
}

const (
	fUsed = 1 << iota
	fDir
)

// Volume is an index of one drive.
type Volume struct {
	e     []entry
	names []byte // UTF-8, addressed by entry
	links []link // further names of files with several
	Files int
	Dirs  int
}

type link struct {
	rec     uint32
	parent  uint32
	nameOff uint32
	nameLen uint16
}

type run struct{ off, length int64 } // bytes on disk; off < 0 for a hole

type geometry struct {
	cluster int64
	record  int64
	mft     int64
}

func readBoot(r io.ReaderAt) (g geometry, err error) {
	b := make([]byte, 4096)
	if _, err = r.ReadAt(b, 0); err != nil && err != io.EOF {
		return g, err
	}
	if string(b[3:11]) != "NTFS    " {
		return g, errors.New("ntfs: not an NTFS volume")
	}
	sector := int64(binary.LittleEndian.Uint16(b[0x0b:]))
	spc := int64(b[0x0d])
	if spc > 128 {
		spc = 1 << (256 - spc)
	}
	g.cluster = sector * spc
	if c := int8(b[0x40]); c < 0 {
		g.record = 1 << uint(-c)
	} else {
		g.record = int64(c) * g.cluster
	}
	g.mft = int64(binary.LittleEndian.Uint64(b[0x30:])) * g.cluster
	if sector < 256 || sector > 4096 || g.cluster < 512 || g.cluster > 2<<20 || g.record < 512 || g.record > 64<<10 || g.mft <= 0 {
		return g, errors.New("ntfs: strange volume geometry")
	}
	return g, nil
}

// fixup undoes the sector protection NTFS writes into every record.
func fixup(b []byte) bool {
	if len(b) < 48 || string(b[:4]) != "FILE" {
		return false
	}
	off, n := int(binary.LittleEndian.Uint16(b[4:])), int(binary.LittleEndian.Uint16(b[6:]))
	if n < 2 || off+2*n > len(b) {
		return false
	}
	step := len(b) / (n - 1)
	if step < 256 {
		return false
	}
	usn := b[off : off+2]
	for i := 1; i < n; i++ {
		p := i*step - 2
		if b[p] != usn[0] || b[p+1] != usn[1] {
			return false // half-written; skip it
		}
		b[p], b[p+1] = b[off+2*i], b[off+2*i+1]
	}
	return true
}

type attr struct {
	typ      uint32
	name     bool // has a name, i.e. is an alternate stream
	resident bool
	body     []byte // resident value
	raw      []byte
	vcn      int64
	size     int64
}

// attrs calls fn for each attribute of a fixed-up record.
func attrs(rec []byte, fn func(a attr) bool) {
	p := int(binary.LittleEndian.Uint16(rec[0x14:]))
	used := min(int(binary.LittleEndian.Uint32(rec[0x18:])), len(rec))
	for p+16 <= used {
		typ := binary.LittleEndian.Uint32(rec[p:])
		if typ == 0xffffffff {
			return
		}
		n := int(binary.LittleEndian.Uint32(rec[p+4:]))
		if n < 24 || p+n > used {
			return
		}
		raw := rec[p : p+n]
		a := attr{typ: typ, name: raw[9] != 0, resident: raw[8] == 0, raw: raw}
		if a.resident {
			l, o := int(binary.LittleEndian.Uint32(raw[0x10:])), int(binary.LittleEndian.Uint16(raw[0x14:]))
			if l < 0 || o+l > n {
				return
			}
			a.body, a.size = raw[o:o+l], int64(l)
		} else {
			if n < 0x40 {
				return
			}
			a.vcn = int64(binary.LittleEndian.Uint64(raw[0x10:]))
			a.size = int64(binary.LittleEndian.Uint64(raw[0x30:]))
		}
		if !fn(a) {
			return
		}
		p += n
	}
}

func (g geometry) runs(a attr) ([]run, error) {
	p := int(binary.LittleEndian.Uint16(a.raw[0x20:]))
	var out []run
	lcn := int64(0)
	for p < len(a.raw) && a.raw[p] != 0 {
		ln, on := int(a.raw[p]&15), int(a.raw[p]>>4)
		p++
		if ln == 0 || ln > 8 || on > 8 || p+ln+on > len(a.raw) {
			return nil, errors.New("ntfs: bad run list")
		}
		length := int64(0)
		for i := ln - 1; i >= 0; i-- {
			length = length<<8 | int64(a.raw[p+i])
		}
		p += ln
		if on == 0 {
			out = append(out, run{-1, length * g.cluster})
			continue
		}
		d := int64(int8(a.raw[p+on-1]))
		for i := on - 2; i >= 0; i-- {
			d = d<<8 | int64(a.raw[p+i])
		}
		p += on
		lcn += d
		if length <= 0 || lcn < 0 {
			return nil, errors.New("ntfs: bad run list")
		}
		out = append(out, run{lcn * g.cluster, length * g.cluster})
	}
	return out, nil
}

func readRuns(r io.ReaderAt, rs []run, size int64) ([]byte, error) {
	if size < 0 || size > 64<<20 {
		return nil, errors.New("ntfs: attribute too large")
	}
	var out []byte
	for _, x := range rs {
		b := make([]byte, x.length)
		if x.off >= 0 {
			if _, err := r.ReadAt(b, x.off); err != nil && err != io.EOF {
				return nil, err
			}
		}
		out = append(out, b...)
		if int64(len(out)) >= size {
			break
		}
	}
	if int64(len(out)) < size {
		return nil, errors.New("ntfs: short attribute")
	}
	return out[:size], nil
}

// mftRuns finds every piece of the master file table. On a busy disk it is in
// many pieces and the list itself spills into further records.
func mftRuns(r io.ReaderAt, g geometry) ([]run, int64, error) {
	rec := make([]byte, g.record)
	if _, err := r.ReadAt(rec, g.mft); err != nil {
		return nil, 0, err
	}
	if !fixup(rec) {
		return nil, 0, errors.New("ntfs: the file table is damaged")
	}
	var rs []run
	var size int64
	var list []byte
	var err error
	attrs(rec, func(a attr) bool {
		switch {
		case a.typ == 0x20 && a.resident:
			list = append([]byte(nil), a.body...)
		case a.typ == 0x20:
			var lr []run
			if lr, err = g.runs(a); err == nil {
				list, err = readRuns(r, lr, a.size)
			}
		case a.typ == 0x80 && !a.name && !a.resident && a.vcn == 0:
			size = a.size
			rs, err = g.runs(a)
		}
		return err == nil
	})
	if err != nil {
		return nil, 0, err
	}
	if len(rs) == 0 || size <= 0 {
		return nil, 0, errors.New("ntfs: no file table")
	}
	type ext struct {
		vcn int64
		rec int64
	}
	var exts []ext
	for p := 0; p+26 <= len(list); {
		n := int(binary.LittleEndian.Uint16(list[p+4:]))
		if n < 26 || p+n > len(list) {
			break
		}
		if binary.LittleEndian.Uint32(list[p:]) == 0x80 && list[p+6] == 0 {
			num := int64(binary.LittleEndian.Uint64(list[p+16:]) & 0xffffffffffff)
			if num != 0 {
				exts = append(exts, ext{int64(binary.LittleEndian.Uint64(list[p+8:])), num})
			}
		}
		p += n
	}
	sort.Slice(exts, func(i, j int) bool { return exts[i].vcn < exts[j].vcn })
	for _, x := range exts {
		if err := readRecord(r, rs, x.rec*g.record, rec); err != nil {
			return nil, 0, err
		}
		if !fixup(rec) {
			return nil, 0, errors.New("ntfs: the file table is damaged")
		}
		found := false
		attrs(rec, func(a attr) bool {
			if a.typ == 0x80 && !a.name && !a.resident && a.vcn == x.vcn {
				var more []run
				if more, err = g.runs(a); err == nil {
					rs = append(rs, more...)
					found = true
				}
				return false
			}
			return true
		})
		if err != nil {
			return nil, 0, err
		}
		if !found {
			return nil, 0, errors.New("ntfs: part of the file table is missing")
		}
	}
	var have int64
	for _, x := range rs {
		have += x.length
	}
	if have < size {
		return nil, 0, fmt.Errorf("ntfs: file table is %d bytes, found %d", size, have)
	}
	return rs, size, nil
}

func readRecord(r io.ReaderAt, rs []run, off int64, rec []byte) error {
	for _, x := range rs {
		if off < x.length {
			if x.off < 0 || off+int64(len(rec)) > x.length {
				break
			}
			_, err := r.ReadAt(rec, x.off+off)
			return err
		}
		off -= x.length
	}
	return errors.New("ntfs: record outside the file table")
}

type found struct {
	rec    uint32
	e      entry
	name   []byte
	more   []moreName
	isBase bool
	size   int64 // from an extension record, for its base
	base   uint32
}

type moreName struct {
	parent uint32
	name   []byte
}

// Read indexes a volume. r must allow reads at any sector.
func Read(r io.ReaderAt, progress func(done, total int64)) (*Volume, error) {
	g, err := readBoot(r)
	if err != nil {
		return nil, err
	}
	rs, size, err := mftRuns(r, g)
	if err != nil {
		return nil, err
	}
	total := size / g.record
	if total > 1<<31 {
		return nil, errors.New("ntfs: file table too large")
	}
	v := &Volume{e: make([]entry, total)}
	for i := range v.e {
		v.e[i].parent = noParent
	}

	type chunk struct {
		rec  int64
		off  int64
		size int64
	}
	// Pieces are whole clusters, which hold whole records except when a
	// cluster is smaller than a record; then records can straddle pieces.
	var chunks []chunk
	const step = 4 << 20
	var pos int64
	straddle := false
	for _, x := range rs {
		if pos >= size {
			break
		}
		if pos%g.record != 0 || x.length%g.record != 0 {
			straddle = true
			break
		}
		for o := int64(0); o < x.length && pos+o < size; o += step {
			n := min(step, x.length-o, size-pos-o)
			if x.off >= 0 {
				chunks = append(chunks, chunk{(pos + o) / g.record, x.off + o, n})
			}
		}
		pos += x.length
	}

	var mu sync.Mutex
	var firstErr error
	var done int64
	sizes := map[uint32]int64{}
	merge := func(fs []found, n int64) {
		mu.Lock()
		defer mu.Unlock()
		for i := range fs {
			f := &fs[i]
			if !f.isBase {
				if f.size >= 0 {
					sizes[f.base] = f.size
				}
				// A name can live in an extension record too.
				if f.name != nil && int64(f.base) < total {
					v.addName(f.base, f.e.parent, f.name)
				}
				for _, m := range f.more {
					v.addName(f.base, m.parent, m.name)
				}
				continue
			}
			old := v.e[f.rec] // may hold a name merged from an extension record
			e := f.e
			if f.name != nil {
				e.nameOff, e.nameLen = v.put(f.name)
				if old.nameLen > 0 {
					v.links = append(v.links, link{f.rec, old.parent, old.nameOff, old.nameLen})
				}
			} else if old.nameLen > 0 {
				e.nameOff, e.nameLen, e.parent = old.nameOff, old.nameLen, old.parent
			}
			v.e[f.rec] = e
			for _, m := range f.more {
				v.addName(f.rec, m.parent, m.name)
			}
		}
		done += n
		if progress != nil {
			progress(done, size)
		}
	}

	if straddle {
		// Rare: read the whole table through one stitched-together view.
		sr := &stitched{r: r, rs: rs}
		buf := make([]byte, step)
		for off := int64(0); off < size; off += step {
			n := min(step, size-off)
			if err := sr.read(buf[:n], off); err != nil {
				return nil, err
			}
			merge(parse(buf[:n], uint32(off/g.record), int(g.record)), n)
		}
	} else {
		jobs := make(chan chunk)
		var wg sync.WaitGroup
		for range min(max(2, runtime.NumCPU()), 8) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				buf := make([]byte, step)
				for c := range jobs {
					b := buf[:c.size]
					if n, err := r.ReadAt(b, c.off); err != nil && !(err == io.EOF && n == len(b)) {
						mu.Lock()
						if firstErr == nil {
							firstErr = err
						}
						mu.Unlock()
						continue
					}
					merge(parse(b, uint32(c.rec), int(g.record)), c.size)
				}
			}()
		}
		for _, c := range chunks {
			jobs <- c
		}
		close(jobs)
		wg.Wait()
		if firstErr != nil {
			return nil, firstErr
		}
	}
	for rec, n := range sizes {
		if int64(rec) < total && v.e[rec].flags&fUsed != 0 {
			v.e[rec].size = n
		}
	}
	for i := range v.e {
		if v.e[i].flags&fUsed == 0 {
			continue
		}
		if v.e[i].flags&fDir != 0 {
			v.Dirs++
		} else {
			v.Files++
		}
	}
	return v, nil
}

type stitched struct {
	r  io.ReaderAt
	rs []run
}

func (s *stitched) read(b []byte, off int64) error {
	for _, x := range s.rs {
		if off >= x.length {
			off -= x.length
			continue
		}
		n := min(int64(len(b)), x.length-off)
		if x.off < 0 {
			clear(b[:n])
		} else if k, err := s.r.ReadAt(b[:n], x.off+off); err != nil && !(err == io.EOF && int64(k) == n) {
			return err
		}
		b = b[n:]
		if len(b) == 0 {
			return nil
		}
		off = 0
	}
	return errors.New("ntfs: file table ends early")
}

func (v *Volume) put(name []byte) (uint32, uint16) {
	off := len(v.names)
	v.names = append(v.names, name...)
	return uint32(off), uint16(len(name))
}

func (v *Volume) addName(rec, parent uint32, name []byte) {
	if int(rec) >= len(v.e) {
		return
	}
	off, n := v.put(name)
	if e := &v.e[rec]; e.nameLen == 0 {
		e.nameOff, e.nameLen, e.parent = off, n, parent
		return
	}
	v.links = append(v.links, link{rec, parent, off, n})
}

const epoch = 116444736000000000 // 1601 to 1970 in 100 ns steps

func parse(b []byte, first uint32, size int) []found {
	out := make([]found, 0, len(b)/size)
	for i := 0; i+size <= len(b); i += size {
		rec := b[i : i+size]
		if string(rec[:4]) != "FILE" || rec[0x16]&1 == 0 || !fixup(rec) {
			continue
		}
		base := binary.LittleEndian.Uint64(rec[0x20:])
		f := found{rec: first + uint32(i/size), isBase: base&0xffffffffffff == 0, base: uint32(base), size: -1}
		f.e = entry{parent: noParent, flags: fUsed, seq: binary.LittleEndian.Uint16(rec[0x10:])}
		if rec[0x16]&2 != 0 {
			f.e.flags |= fDir
		}
		attrs(rec, func(a attr) bool {
			switch a.typ {
			case 0x10:
				if len(a.body) >= 16 {
					if t := int64(binary.LittleEndian.Uint64(a.body[8:])); t > epoch {
						f.e.mtime = (t - epoch) / 1e7
					}
				}
			case 0x30:
				if len(a.body) < 0x42 || a.body[0x41] == 2 { // 8.3 alias
					return true
				}
				n := int(a.body[0x40]) * 2
				if 0x42+n > len(a.body) {
					return true
				}
				ref := binary.LittleEndian.Uint64(a.body)
				name := utf8Name(a.body[0x42 : 0x42+n])
				if f.name == nil {
					f.name, f.e.parent, f.e.parentSeq = name, uint32(ref), uint16(ref>>48)
				} else {
					f.more = append(f.more, moreName{uint32(ref), name})
				}
			case 0x80:
				if !a.name && (a.resident || a.vcn == 0) {
					f.e.size, f.size = a.size, a.size
				}
			}
			return true
		})
		if !f.isBase && f.name == nil && f.size < 0 {
			continue
		}
		out = append(out, f)
	}
	return out
}

func utf8Name(b []byte) []byte {
	ascii := true
	for i := 0; i < len(b); i += 2 {
		if b[i+1] != 0 || b[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		out := make([]byte, len(b)/2)
		for i := range out {
			out[i] = b[2*i]
		}
		return out
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return []byte(string(utf16.Decode(u)))
}

func (v *Volume) name(off uint32, n uint16) string { return string(v.names[off : off+uint32(n)]) }

// path builds the path of a folder record relative to the drive. ok is false
// for files whose folder no longer exists.
func (v *Volume) path(rec uint32, sep string) (string, bool) {
	var parts []string
	for depth := 0; rec != rootRecord; depth++ {
		if int(rec) >= len(v.e) || depth > 512 {
			return "", false
		}
		e := &v.e[rec]
		if e.flags&fUsed == 0 || e.nameLen == 0 {
			return "", false
		}
		parts = append(parts, v.name(e.nameOff, e.nameLen))
		rec = e.parent
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, sep), true
}

// File is one match.
type File struct {
	Path string
	Size int64
	When int64
}

// Find returns the files whose name satisfies want, with paths under root.
func (v *Volume) Find(root string, want func(name []byte, size int64) bool) []File {
	sep := `\`
	if !strings.Contains(root, `\`) {
		sep = "/"
	}
	root = strings.TrimRight(root, `\/`)
	var out []File
	add := func(rec, parent, off uint32, n uint16) {
		e := &v.e[rec]
		dir, ok := v.path(parent, sep)
		if !ok {
			return
		}
		p := root + sep
		if dir != "" {
			p += dir + sep
		}
		out = append(out, File{p + v.name(off, n), e.size, e.mtime})
	}
	for i := range v.e {
		e := &v.e[i]
		if e.flags&(fUsed|fDir) != fUsed || e.nameLen == 0 || i < 24 {
			continue
		}
		if want(v.names[e.nameOff:e.nameOff+uint32(e.nameLen)], e.size) {
			add(uint32(i), e.parent, e.nameOff, e.nameLen)
		}
	}
	for _, l := range v.links {
		e := &v.e[l.rec]
		if e.flags&(fUsed|fDir) == fUsed && want(v.names[l.nameOff:l.nameOff+uint32(l.nameLen)], e.size) {
			add(l.rec, l.parent, l.nameOff, l.nameLen)
		}
	}
	return out
}

// Sizes returns the total size of the files under each folder. Paths are
// relative to the drive, e.g. `Users\me\AppData`.
func (v *Volume) Sizes(dirs []string) map[string]int64 {
	type key struct {
		parent uint32
		name   string
	}
	children := map[key]uint32{}
	for i := range v.e {
		e := &v.e[i]
		if e.flags&(fUsed|fDir) == fUsed|fDir && e.nameLen > 0 {
			children[key{e.parent, strings.ToLower(v.name(e.nameOff, e.nameLen))}] = uint32(i)
		}
	}
	sums := map[uint32]int64{}
	where := map[string]uint32{}
	for _, d := range dirs {
		rec, ok := uint32(rootRecord), true
		for _, p := range strings.FieldsFunc(d, func(r rune) bool { return r == '\\' || r == '/' }) {
			if rec, ok = children[key{rec, strings.ToLower(p)}]; !ok {
				break
			}
		}
		if ok {
			where[d] = rec
			sums[rec] = 0
		}
	}
	for i := range v.e {
		e := &v.e[i]
		if e.flags&(fUsed|fDir) != fUsed || e.size == 0 || e.nameLen == 0 {
			continue
		}
		p := e.parent
		for depth := 0; depth < 512; depth++ {
			if _, ok := sums[p]; ok {
				sums[p] += e.size
			}
			if p == rootRecord || int(p) >= len(v.e) {
				break
			}
			p = v.e[p].parent
		}
	}
	out := make(map[string]int64, len(where))
	for d, rec := range where {
		out[d] = sums[rec]
	}
	return out
}

package pst

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
	"unicode/utf16"
)

var errHeap = errors.New("pst: damaged property heap")

// heap is the heap-on-node structure every property store sits on.
type heap struct {
	p      *File
	blocks [][]byte
	subs   map[uint32]node
}

func (p *File) openHeap(n node) (*heap, error) {
	bl, err := p.readTree(n.data)
	if err != nil {
		return nil, err
	}
	if len(bl) == 0 || len(bl[0]) < 12 || bl[0][2] != 0xEC {
		return nil, errHeap
	}
	subs, err := p.subnodes(n.sub)
	if err != nil && len(subs) == 0 {
		subs = map[uint32]node{}
	}
	return &heap{p, bl, subs}, nil
}

func (h *heap) root() uint32 { return le.Uint32(h.blocks[0][4:]) }

func (h *heap) alloc(hid uint32) []byte {
	idx, blk := int(hid>>5&0x7ff), int(hid>>16)
	if h.p.kind == kind4K {
		idx, blk = int(hid>>5&0x3fff), int(hid>>19)
	}
	if idx == 0 || blk >= len(h.blocks) {
		return nil
	}
	b := h.blocks[blk]
	if len(b) < 2 {
		return nil
	}
	m := int(le.Uint16(b))
	if m+4+2*(idx+1) > len(b) || idx > int(le.Uint16(b[m:])) {
		return nil
	}
	s, e := int(le.Uint16(b[m+4+2*(idx-1):])), int(le.Uint16(b[m+4+2*idx:]))
	if s > e || e > len(b) {
		return nil
	}
	return b[s:e]
}

// value resolves an HNID: a heap allocation, or a whole subnode.
func (h *heap) value(hnid uint32) []byte {
	if hnid == 0 {
		return nil
	}
	if hnid&0x1f == 0 {
		return h.alloc(hnid)
	}
	n, ok := h.subs[hnid]
	if !ok {
		return nil
	}
	bl, _ := h.p.readTree(n.data)
	if len(bl) == 1 {
		return bl[0]
	}
	var out []byte
	for _, b := range bl {
		out = append(out, b...)
	}
	return out
}

// btree calls fn for each leaf record of a B-tree-on-heap.
func (h *heap) btree(hid uint32, fn func(key, data []byte)) error {
	hdr := h.alloc(hid)
	if len(hdr) < 8 || hdr[0] != 0xB5 {
		return errHeap
	}
	k, e := int(hdr[1]), int(hdr[2])
	var walk func(hid uint32, level int)
	walk = func(hid uint32, level int) {
		b := h.alloc(hid)
		size := k + e
		if level > 0 {
			size = k + 4
		}
		if size == 0 {
			return
		}
		for ; len(b) >= size; b = b[size:] {
			if level > 0 {
				walk(le.Uint32(b[k:]), level-1)
			} else {
				fn(b[:k], b[k:size])
			}
		}
	}
	if root := le.Uint32(hdr[4:]); root != 0 && hdr[3] < 8 {
		walk(root, int(hdr[3]))
	}
	return nil
}

type prop struct {
	typ uint16
	raw uint32 // inline value or HNID
}

// Props is a property bag: a message, folder, attachment or table row.
type props struct {
	h    *heap
	m    map[uint16]prop
	row  map[uint16][]byte // decoded cells, when this is a table row
	cp   int               // code page for 8-bit strings
	html int               // code page for the HTML body
}

func (p *File) openProps(n node) (*props, error) {
	h, err := p.openHeap(n)
	if err != nil {
		return nil, err
	}
	ps := &props{h: h, m: map[uint16]prop{}}
	err = h.btree(h.root(), func(k, d []byte) {
		if len(k) == 2 && len(d) == 6 {
			ps.m[le.Uint16(k)] = prop{le.Uint16(d), le.Uint32(d[2:])}
		}
	})
	if err != nil {
		return nil, err
	}
	ps.cp = int(ps.num(0x3FFD))
	ps.html = int(ps.num(0x3FDE))
	return ps, nil
}

func (ps *props) has(id uint16) bool { _, ok := ps.m[id]; return ok }

func (ps *props) bytes(id uint16) []byte {
	if ps.row != nil {
		return ps.row[id]
	}
	v, ok := ps.m[id]
	if !ok {
		return nil
	}
	switch v.typ {
	case 0x02, 0x03, 0x04, 0x0A, 0x0B:
		return []byte{byte(v.raw), byte(v.raw >> 8), byte(v.raw >> 16), byte(v.raw >> 24)}
	}
	return ps.h.value(v.raw)
}

func (ps *props) num(id uint16) int64 {
	b := ps.bytes(id)
	switch ps.m[id].typ {
	case 0x02:
		if len(b) >= 2 {
			return int64(int16(le.Uint16(b)))
		}
	case 0x0B:
		if len(b) >= 1 {
			return int64(b[0])
		}
	case 0x03:
		if len(b) >= 4 {
			return int64(int32(le.Uint32(b)))
		}
	case 0x14:
		if len(b) >= 8 {
			return int64(le.Uint64(b))
		}
	}
	return 0
}

func (ps *props) time(id uint16) time.Time {
	b := ps.bytes(id)
	if ps.m[id].typ != 0x40 || len(b) < 8 {
		return time.Time{}
	}
	v := le.Uint64(b)
	if v == 0 || v > math.MaxInt64 {
		return time.Time{}
	}
	const epoch = 116444736000000000
	d := int64(v) - epoch
	return time.Unix(d/1e7, d%1e7*100).UTC()
}

func (ps *props) str(id uint16) string {
	b := ps.bytes(id)
	switch ps.m[id].typ {
	case 0x1F:
		return utf16le(b)
	case 0x1E:
		return strings.TrimRight(decodeCP(b, ps.cp), "\x00")
	}
	return ""
}

func (ps *props) strs(id uint16) []string {
	t, b := ps.m[id].typ, ps.bytes(id)
	if t == 0x1F || t == 0x1E {
		if s := ps.str(id); s != "" {
			return []string{s}
		}
	}
	if (t != 0x101F && t != 0x101E) || len(b) < 4 {
		return nil
	}
	n := int(le.Uint32(b))
	if n > (len(b)-4)/4 {
		return nil
	}
	var out []string
	for i := 0; i < n; i++ {
		s, e := int(le.Uint32(b[4+4*i:])), len(b)
		if i+1 < n {
			e = int(le.Uint32(b[8+4*i:]))
		}
		if s > e || e > len(b) {
			break
		}
		if t == 0x101F {
			out = append(out, utf16le(b[s:e]))
		} else {
			out = append(out, strings.TrimRight(decodeCP(b[s:e], ps.cp), "\x00"))
		}
	}
	return out
}

func (ps *props) reader(id uint16) (io.Reader, int64) {
	v, ok := ps.m[id]
	if ok && v.raw&0x1f != 0 {
		if n, ok := ps.h.subs[v.raw]; ok {
			ids, err := ps.h.p.blocks(n.data, 0)
			if err == nil {
				return &treeReader{p: ps.h.p, ids: ids}, -1
			}
		}
		return nil, 0
	}
	b := ps.bytes(id)
	return strings.NewReader(string(b)), int64(len(b))
}

func utf16le(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = le.Uint16(b[2*i:])
	}
	for len(u) > 0 && u[len(u)-1] == 0 {
		u = u[:len(u)-1]
	}
	return string(utf16.Decode(u))
}

// table reads all rows of a table context.
func (p *File) table(n node, cp int) ([]*props, error) {
	h, err := p.openHeap(n)
	if err != nil {
		return nil, err
	}
	ti := h.alloc(h.root())
	if len(ti) < 22 || ti[0] != 0x7C {
		return nil, errHeap
	}
	nc := int(ti[1])
	width := int(le.Uint16(ti[8:]))
	ceb := int(le.Uint16(ti[6:]))
	if len(ti) < 22+8*nc || width < 4 {
		return nil, errHeap
	}
	rows := le.Uint32(ti[14:])
	if rows == 0 {
		return nil, nil
	}
	var parts [][]byte
	if rows&0x1f == 0 {
		parts = [][]byte{h.alloc(rows)}
	} else if sn, ok := h.subs[rows]; ok {
		if parts, err = p.readTree(sn.data); err != nil && len(parts) == 0 {
			return nil, err
		}
	}
	valid := map[int]bool{}
	h.btree(le.Uint32(ti[10:]), func(k, d []byte) {
		switch len(d) {
		case 2:
			valid[int(le.Uint16(d))] = true
		case 4:
			valid[int(le.Uint32(d))] = true
		}
	})
	var out []*props
	idx := 0
	for _, part := range parts {
		for ; len(part) >= width; part = part[width:] {
			r := part[:width]
			idx++
			if !valid[idx-1] {
				continue
			}
			ps := &props{h: h, m: map[uint16]prop{}, row: map[uint16][]byte{}, cp: cp}
			for c := 0; c < nc; c++ {
				d := ti[22+8*c:]
				typ, id := le.Uint16(d), le.Uint16(d[2:])
				off, sz, bit := int(le.Uint16(d[4:])), int(d[6]), int(d[7])
				if ceb+bit/8 >= len(r) || r[ceb+bit/8]&(0x80>>(bit%8)) == 0 || off+sz > len(r) {
					continue
				}
				cell := r[off : off+sz]
				ps.m[id] = prop{typ: typ}
				switch typ {
				case 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x0A, 0x0B, 0x14, 0x40:
					ps.row[id] = cell
				default:
					if sz == 4 {
						ps.row[id] = h.value(le.Uint32(cell))
					}
				}
			}
			out = append(out, ps)
		}
	}
	return out, nil
}

// loadNamed reads the named-property map; only names we use are kept.
func (p *File) loadNamed() {
	p.named = map[string]uint16{}
	n, err := p.findNode(0x61)
	if err != nil {
		return
	}
	ps, err := p.openProps(n)
	if err != nil {
		return
	}
	entries, strs, guids := ps.bytes(3), ps.bytes(4), ps.bytes(2)
	meeting := "\x90\xda\xd8\x6e\x0b\x45\x1b\x10\x98\xda\x00\xaa\x00\x3f\x13\x05"
	for ; len(entries) >= 8; entries = entries[8:] {
		id, g, idx := le.Uint32(entries), le.Uint16(entries[4:]), le.Uint16(entries[6:])
		npid := 0x8000 + idx
		if g&1 == 1 {
			if int(id)+4 <= len(strs) {
				l := int(le.Uint32(strs[id:]))
				if l >= 0 && int(id)+4+l <= len(strs) {
					p.named[strings.ToLower(utf16le(strs[int(id)+4:int(id)+4+l]))] = npid
				}
			}
			continue
		}
		if k := 16 * (int(g>>1) - 3); k >= 0 && k+16 <= len(guids) && string(guids[k:k+16]) == meeting {
			p.named[fmt.Sprintf("meeting:%x", id)] = npid
			continue
		}
		if id >= 0x8100 && id < 0x8600 { // appointments, tasks and reminders
			p.named[fmt.Sprintf("%x", id)] = npid
		}
		switch id {
		case 0x8083:
			p.named["email1"] = npid
		case 0x8093:
			p.named["email2"] = npid
		case 0x80A3:
			p.named["email3"] = npid
		}
	}
}

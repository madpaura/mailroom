package pst

// The writer's lists and tables ([MS-PST] 2.3). See write_ndb.go for credits.

import (
	"sort"
	"time"
	"unicode/utf16"
)

const (
	tInt32   = 0x0003
	tBool    = 0x000B
	tInt64   = 0x0014
	tString  = 0x001F
	tTime    = 0x0040
	tBinary  = 0x0102
	tStrings = 0x101F
	tInts    = 0x1003

	maxItem = 3580 // the largest value kept inside a heap; larger ones get a node of their own
)

func fixed(typ uint16) int {
	switch typ {
	case tInt32:
		return 4
	case tBool:
		return 1
	case tInt64, tTime:
		return 8
	}
	return 0
}

type property struct {
	id, typ uint16
	data    []byte
	block   uint64 // set when the value has been written already
	size    int64
}

func wide(s string) []byte {
	u := utf16.Encode([]rune(s))
	b := make([]byte, 0, len(u)*2)
	for _, c := range u {
		b = le.AppendUint16(b, c)
	}
	return b
}

func fileTime(t time.Time) uint64 {
	if t.IsZero() || t.Year() < 1602 || t.Year() > 9999 {
		t = time.Unix(0, 0)
	}
	return uint64(t.Unix()+11644473600)*1e7 + uint64(t.Nanosecond()/100)
}

func pBytes(id, typ uint16, b []byte) property {
	return property{id: id, typ: typ, data: b, size: int64(len(b))}
}
func pInt(id uint16, v uint32) property { return pBytes(id, tInt32, le.AppendUint32(nil, v)) }
func pStr(id uint16, s string) property { return pBytes(id, tString, wide(s)) }
func pBin(id uint16, b []byte) property { return pBytes(id, tBinary, b) }
func pTime(id uint16, t time.Time) property {
	return pBytes(id, tTime, le.AppendUint64(nil, fileTime(t)))
}
func pBool(id uint16, v bool) property {
	if v {
		return pBytes(id, tBool, []byte{1})
	}
	return pBytes(id, tBool, []byte{0})
}

func pStrs(id uint16, vs []string) property {
	b := le.AppendUint32(nil, uint32(len(vs)))
	at := 4 + 4*len(vs)
	var text []byte
	for _, v := range vs {
		b = le.AppendUint32(b, uint32(at+len(text)))
		text = append(text, wide(v)...)
	}
	return pBytes(id, tStrings, append(b, text...))
}

// outHeap is a heap-on-node being filled ([MS-PST] 2.3.1).
type outHeap struct {
	sig    byte
	root   uint32
	blocks [][][]byte
	bytes  int // in the last block
}

func newHeap(sig byte) *outHeap { return &outHeap{sig: sig, blocks: make([][][]byte, 1)} }

func heapHead(block int) int {
	switch {
	case block == 0:
		return 12
	case block >= 8 && (block-8)%128 == 0:
		return 66
	}
	return 2
}

func (h *outHeap) add(item []byte) uint32 {
	bi := len(h.blocks) - 1
	if heapHead(bi)+h.bytes+len(item)+1+4+2*(len(h.blocks[bi])+2)+6 > maxData {
		h.blocks, h.bytes = append(h.blocks, nil), 0
		bi++
	}
	h.blocks[bi] = append(h.blocks[bi], item)
	h.bytes += len(item)
	return uint32(bi)<<16 | uint32(len(h.blocks[bi]))<<5
}

func (h *outHeap) write(w *ndbWriter) (uint64, error) {
	var ids []uint64
	var lens []int
	for bi, items := range h.blocks {
		b := make([]byte, heapHead(bi), maxData)
		var at []uint16
		for _, it := range items {
			at = append(at, uint16(len(b)))
			b = append(b, it...)
		}
		if bi < len(h.blocks)-1 { // every block but the last must be exactly full
			if room := maxData - (4 + 2*(len(items)+2)) - len(b); room > 0 {
				at = append(at, uint16(len(b)))
				b = append(b, make([]byte, room)...)
			}
		}
		n := len(at)
		at = append(at, uint16(len(b)))
		if len(b)%2 == 1 {
			b = append(b, 0)
		}
		le.PutUint16(b, uint16(len(b)))
		if bi == 0 {
			b[2], b[3] = 0xEC, h.sig
			le.PutUint32(b[4:], h.root)
		}
		b = le.AppendUint32(b, uint32(n))
		for _, x := range at {
			b = le.AppendUint16(b, x)
		}
		ids, lens = append(ids, w.block(b, false)), append(lens, len(b))
	}
	return w.tree(ids, lens)
}

// index packs sorted records into the heap's small B-tree and fills in its header.
func (h *outHeap) index(head []byte, recs []byte, key, val int) {
	levels := byte(0)
	root := uint32(0)
	for size := key + val; len(recs) > 0; size = key + 4 {
		var up []byte
		step := maxItem / size * size
		for i := 0; i < len(recs); i += step {
			part := recs[i:min(i+step, len(recs))]
			root = h.add(part)
			up = le.AppendUint32(append(up, part[:key]...), root)
		}
		if len(up) == key+4 {
			break
		}
		recs = up
		levels++
	}
	head[0], head[1], head[2], head[3] = 0xB5, byte(key), byte(val), levels
	le.PutUint32(head[4:], root)
}

type written struct{ data, sub uint64 }

// writeProps stores one object's properties; extra are nodes that belong to it.
func (w *ndbWriter) writeProps(ps []property, extra []subEntry) (out written, err error) {
	sort.SliceStable(ps, func(i, j int) bool { return ps[i].id < ps[j].id })
	h := newHeap(0xBC)
	head := make([]byte, 8)
	h.root = h.add(head)
	next := uint32(1)
	var recs []byte
	for _, p := range ps {
		recs = le.AppendUint16(le.AppendUint16(recs, p.id), p.typ)
		if n := fixed(p.typ); n > 0 && n <= 4 {
			recs = append(append(recs, p.data...), make([]byte, 4-len(p.data))...)
			continue
		}
		ref := uint32(0)
		switch {
		case p.block != 0 || len(p.data) > maxItem:
			ref = next<<5 | 0x1f
			next++
			if p.block == 0 {
				if p.block, _, err = w.stream(newReader(p.data)); err != nil {
					return
				}
			}
			extra = append(extra, subEntry{nid: ref, data: p.block})
		case len(p.data) > 0:
			ref = h.add(p.data)
		}
		recs = le.AppendUint32(recs, ref)
	}
	h.index(head, recs, 2, 6)
	if out.data, err = h.write(w); err != nil {
		return
	}
	out.sub, err = w.subnodes(extra)
	return
}

type column struct{ id, typ uint16 }

type cell struct {
	id   uint16
	data []byte
}

type tableRow struct {
	id    uint32
	cells []cell
}

// writeTable stores a table; next is called for each of its n rows.
func (w *ndbWriter) writeTable(cols []column, n int, next func(i int) tableRow) (out written, err error) {
	type col struct {
		column
		at, size, bit int
	}
	cs := []*col{{column{0x67F2, tInt32}, 0, 4, 0}, {column{0x67F3, tInt32}, 4, 4, 1}}
	for i, c := range cols {
		size := fixed(c.typ)
		if size == 0 {
			size = 4
		}
		cs = append(cs, &col{c, 0, size, i + 2})
	}
	at := 8
	var ends []int
	for _, size := range []int{8, 4, 2, 1} {
		for _, c := range cs[2:] {
			if c.size == size {
				c.at = at
				at += size
			}
		}
		ends = append(ends, at)
	}
	bits := at
	at += (len(cs) + 7) / 8
	rowSize := at
	byID := map[uint16]*col{}
	for _, c := range cs {
		byID[c.id] = c
	}

	h := newHeap(0x7C)
	head := make([]byte, 8)
	headID := h.add(head)
	node := uint32(1)
	var subs []subEntry
	var ids []uint64
	var lens []int
	rows := make([]byte, 0, min(n*rowSize, maxData))
	perBlock := maxData / rowSize
	type pos struct{ id, at uint32 }
	order := make([]pos, 0, n)
	for i := range n {
		r := next(i)
		order = append(order, pos{r.id, uint32(i)})
		if i > 0 && i%perBlock == 0 { // rows never cross blocks, and all blocks but the last are full
			rows = append(rows, make([]byte, maxData-len(rows))...)
			ids, lens = append(ids, w.block(rows, false)), append(lens, maxData)
			rows = rows[:0]
		}
		start := len(rows)
		rows = append(rows, make([]byte, rowSize)...)
		row := rows[start:]
		le.PutUint32(row, r.id)
		le.PutUint32(row[4:], uint32(i))
		row[bits] |= 0xC0
		for _, x := range r.cells {
			c := byID[x.id]
			row[bits+c.bit/8] |= 0x80 >> (c.bit % 8)
			switch {
			case fixed(c.typ) > 0:
				copy(row[c.at:c.at+c.size], x.data)
			case len(x.data) > maxItem:
				b, _, err := w.stream(newReader(x.data))
				if err != nil {
					return out, err
				}
				le.PutUint32(row[c.at:], node<<5|0x1f)
				subs = append(subs, subEntry{nid: node<<5 | 0x1f, data: b})
				node++
			case len(x.data) > 0:
				le.PutUint32(row[c.at:], h.add(x.data))
			}
		}
	}
	rowsID := uint32(0)
	if len(ids) == 0 && len(rows) > 0 && len(rows) <= maxItem {
		rowsID = h.add(rows)
	} else if len(rows) > 0 {
		ids, lens = append(ids, w.block(rows, false)), append(lens, len(rows))
		b, err := w.tree(ids, lens)
		if err != nil {
			return out, err
		}
		rowsID = node<<5 | 0x1f
		subs = append(subs, subEntry{nid: rowsID, data: b})
	}
	sort.Slice(order, func(i, j int) bool { return order[i].id < order[j].id })
	recs := make([]byte, 0, n*8)
	for _, p := range order {
		recs = le.AppendUint32(le.AppendUint32(recs, p.id), p.at)
	}
	h.index(head, recs, 4, 4)

	sort.Slice(cs, func(i, j int) bool { return cs[i].id < cs[j].id })
	info := []byte{0x7C, byte(len(cs))}
	for _, e := range []int{ends[1], ends[2], ends[3], rowSize} {
		info = le.AppendUint16(info, uint16(e))
	}
	info = le.AppendUint32(le.AppendUint32(le.AppendUint32(info, headID), rowsID), 0)
	for _, c := range cs {
		info = le.AppendUint16(le.AppendUint16(info, c.typ), c.id)
		info = append(le.AppendUint16(info, uint16(c.at)), byte(c.size), byte(c.bit))
	}
	h.root = h.add(info)
	if out.data, err = h.write(w); err != nil {
		return
	}
	out.sub, err = w.subnodes(subs)
	return
}

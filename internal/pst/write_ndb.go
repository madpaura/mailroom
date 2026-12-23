package pst

// The bottom layer of the PST writer: blocks, the two B-trees that find them,
// the allocation maps at their fixed places and the header ([MS-PST] 2.2).
//
// The writer's file layout follows PST Builder (github.com/ml-ls/PST-Builder,
// MIT, (c) 2026 PstBuilder contributors) and its TypeScript port pst-writer
// (MIT, (c) 2026 John McMillan Consulting LLC). See THIRD-PARTY.md.

import (
	"errors"
	"hash/crc32"
	"io"
	"os"
	"sort"
)

const (
	pageSize     = 512
	mapData      = pageSize - 16
	maxData      = 8192 - 16
	regionSize   = mapData * 8 * 64 // what one allocation map covers
	firstRegion  = 0x4400
	maxRegions   = 14000
	fmapFirst    = 128
	fmapCover    = 496
	fpmapFirst   = 8192
	fpmapCover   = 31744
	pageBBT      = 0x80
	pageNBT      = 0x81
	pageFMap     = 0x82
	pagePMap     = 0x83
	pageAMap     = 0x84
	pageFPMap    = 0x85
	perXBlock    = (maxData - 8) / 8
	perSubLeaf   = (maxData - 8) / 24
	perSubBranch = (maxData - 8) / 16
)

var errTooBig = errors.New("the Outlook file is full")

type wBlock struct {
	bid, ib uint64
	cb      uint16
}

type wNode struct {
	nid, parent uint32
	data, sub   uint64
}

type subEntry struct {
	nid       uint32
	data, sub uint64
}

// ndbWriter appends blocks to a file, one region of about 248 KB at a time.
type ndbWriter struct {
	f         *os.File
	err       error
	base      int64  // file offset of the open region
	region    int    // its number
	buf       []byte // its content so far
	blocks    []wBlock
	nodes     []wNode
	maxIndex  [32]uint32
	nextBlock uint64
	nextPage  uint64
	free      uint64 // bytes left unused in all regions
	fmaps     []fmapAt
	roomy     []byte // free space at the end of each region, for the FMaps
}

type fmapAt struct {
	off   int64
	cover int
}

func newNDB(f *os.File) *ndbWriter {
	w := &ndbWriter{f: f, base: firstRegion, nextBlock: 4, nextPage: 4, buf: make([]byte, 0, regionSize)}
	w.openRegion()
	return w
}

func (w *ndbWriter) size() int64 { return w.base + int64(len(w.buf)) }

// pstCRC is CRC-32 without the usual inversions ([MS-PST] 5.3).
func pstCRC(b []byte) uint32 { return ^crc32.Update(0xffffffff, crc32.IEEETable, b) }

func sign(ib int64, bid uint64) uint16 {
	x := uint64(ib) ^ bid
	return uint16(x>>16) ^ uint16(x)
}

func trailer(b []byte, typ byte, sig uint16, bid uint64) {
	b[mapData], b[mapData+1] = typ, typ
	le.PutUint16(b[mapData+2:], sig)
	le.PutUint32(b[mapData+4:], pstCRC(b[:mapData]))
	le.PutUint64(b[mapData+8:], bid)
}

func mapPage(typ byte, off int64, fill []byte) []byte {
	b := make([]byte, pageSize)
	copy(b[:mapData], fill)
	trailer(b, typ, 0, uint64(off))
	return b
}

func (w *ndbWriter) openRegion() {
	full := make([]byte, mapData)
	for i := range full {
		full[i] = 0xff
	}
	w.buf = append(w.buf[:0], make([]byte, pageSize)...) // the AMap, filled in when the region closes
	if w.region%8 == 0 {
		w.buf = append(w.buf, mapPage(pagePMap, w.size(), full)...)
	}
	if n := w.region - fmapFirst; n >= 0 && n%fmapCover == 0 {
		w.fmaps = append(w.fmaps, fmapAt{w.size(), w.region})
		w.buf = append(w.buf, make([]byte, pageSize)...)
	}
	if n := w.region - fpmapFirst; n >= 0 && n%fpmapCover == 0 {
		w.buf = append(w.buf, mapPage(pageFPMap, w.size(), full)...)
	}
}

func (w *ndbWriter) closeRegion() {
	w.align(64)
	used := make([]byte, mapData)
	units := len(w.buf) / 64
	for i := range units / 8 {
		used[i] = 0xff
	}
	if r := units % 8; r > 0 {
		used[units/8] = ^byte(0xff >> r)
	}
	copy(w.buf, mapPage(pageAMap, w.base, used))
	left := regionSize - len(w.buf)
	w.free += uint64(left)
	w.roomy = append(w.roomy, byte(min(left/64, 255)))
	w.buf = append(w.buf, make([]byte, left)...)
	if w.err == nil {
		_, w.err = w.f.WriteAt(w.buf, w.base)
	}
}

func (w *ndbWriter) align(n int) {
	if r := int(w.size() % int64(n)); r > 0 {
		w.buf = append(w.buf, make([]byte, n-r)...)
	}
}

// reserve moves to a place where n bytes fit and returns its file offset.
func (w *ndbWriter) reserve(n, align int) int64 {
	pad := int(-w.size() & int64(align-1))
	if len(w.buf)+pad+n > regionSize {
		w.closeRegion()
		w.base += regionSize
		if w.region++; w.region >= maxRegions && w.err == nil {
			w.err = errTooBig
		}
		w.openRegion()
	}
	w.align(align)
	return w.size()
}

func (w *ndbWriter) block(data []byte, internal bool) uint64 {
	bid := w.nextBlock
	if internal {
		bid += 2
	}
	w.nextBlock += 4
	total := (len(data) + 16 + 63) / 64 * 64
	ib := w.reserve(total, 64)
	at := len(w.buf)
	w.buf = append(append(w.buf, data...), make([]byte, total-len(data))...)
	t := w.buf[at+total-16:]
	le.PutUint16(t, uint16(len(data)))
	le.PutUint16(t[2:], sign(ib, bid))
	le.PutUint32(t[4:], pstCRC(data))
	le.PutUint64(t[8:], bid)
	w.blocks = append(w.blocks, wBlock{bid, uint64(ib), uint16(len(data))})
	return bid
}

func (w *ndbWriter) node(nid uint32, data, sub uint64, parent uint32) {
	w.nodes = append(w.nodes, wNode{nid, parent, data, sub})
	t := nid & 0x1f
	w.maxIndex[t] = max(w.maxIndex[t], nid>>5)
}

// xblock lists data blocks; one level up, it lists such lists.
func (w *ndbWriter) xblock(ids []uint64, total uint32, level byte) uint64 {
	b := []byte{1, level}
	b = le.AppendUint16(b, uint16(len(ids)))
	b = le.AppendUint32(b, total)
	for _, id := range ids {
		b = le.AppendUint64(b, id)
	}
	return w.block(b, true)
}

func (w *ndbWriter) tree(ids []uint64, lens []int) (uint64, error) {
	if len(ids) == 1 {
		return ids[0], nil
	}
	var xs []uint64
	total := 0
	for i := 0; i < len(ids); i += perXBlock {
		end, n := min(i+perXBlock, len(ids)), 0
		for _, l := range lens[i:end] {
			n += l
		}
		total += n
		xs = append(xs, w.xblock(ids[i:end], uint32(n), 1))
	}
	if len(xs) == 1 {
		return xs[0], nil
	}
	if len(xs) > perXBlock || total > 1<<32-1 {
		return 0, errTooBig
	}
	return w.xblock(xs, uint32(total), 2), nil
}

// stream stores everything r has and returns its block and length.
func (w *ndbWriter) stream(r io.Reader) (uint64, int64, error) {
	var ids []uint64
	var lens []int
	var total int64
	buf := make([]byte, maxData)
	for {
		n, err := io.ReadFull(r, buf)
		if n > 0 {
			ids, lens, total = append(ids, w.block(buf[:n], false)), append(lens, n), total+int64(n)
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return 0, 0, err
		}
		if w.err != nil {
			return 0, 0, w.err
		}
	}
	if len(ids) == 0 {
		return w.block(nil, false), 0, nil
	}
	id, err := w.tree(ids, lens)
	return id, total, err
}

func (w *ndbWriter) subnodes(es []subEntry) (uint64, error) {
	if len(es) == 0 {
		return 0, nil
	}
	sort.Slice(es, func(i, j int) bool { return es[i].nid < es[j].nid })
	leaf := func(es []subEntry) uint64 {
		b := le.AppendUint32(le.AppendUint16([]byte{2, 0}, uint16(len(es))), 0)
		for _, e := range es {
			b = le.AppendUint64(le.AppendUint64(le.AppendUint64(b, uint64(e.nid)), e.data), e.sub)
		}
		return w.block(b, true)
	}
	if len(es) <= perSubLeaf {
		return leaf(es), nil
	}
	n := (len(es) + perSubLeaf - 1) / perSubLeaf
	if n > perSubBranch {
		return 0, errTooBig
	}
	b := le.AppendUint32(le.AppendUint16([]byte{2, 1}, uint16(n)), 0)
	for i := 0; i < len(es); i += perSubLeaf {
		part := es[i:min(i+perSubLeaf, len(es))]
		b = le.AppendUint64(le.AppendUint64(b, uint64(part[0].nid)), leaf(part))
	}
	return w.block(b, true), nil
}

type pageRef struct{ key, bid, ib uint64 }

func (w *ndbWriter) page(typ, level byte, max, entry, count int, body []byte) (bid, ib uint64) {
	bid = w.nextPage
	w.nextPage++
	off := w.reserve(pageSize, pageSize)
	b := make([]byte, pageSize)
	copy(b, body)
	b[488], b[489], b[490], b[491] = byte(count), byte(max), byte(entry), level
	trailer(b, typ, sign(off, bid), bid)
	w.buf = append(w.buf, b...)
	return bid, uint64(off)
}

// btree writes n sorted entries as a B-tree and returns its root page.
func (w *ndbWriter) btree(typ byte, n, per, size int, put func(b []byte, i int) ([]byte, uint64)) pageRef {
	var level []pageRef
	for i := 0; i < n; i += per {
		var body []byte
		var first uint64
		end := min(i+per, n)
		for k := i; k < end; k++ {
			var key uint64
			if body, key = put(body, k); k == i {
				first = key
			}
		}
		bid, ib := w.page(typ, 0, per, size, end-i, body)
		level = append(level, pageRef{first, bid, ib})
	}
	for depth := byte(1); len(level) > 1; depth++ {
		var up []pageRef
		for i := 0; i < len(level); i += 20 {
			part := level[i:min(i+20, len(level))]
			var body []byte
			for _, p := range part {
				body = le.AppendUint64(le.AppendUint64(le.AppendUint64(body, p.key), p.bid), p.ib)
			}
			bid, ib := w.page(typ, depth, 20, 24, len(part), body)
			up = append(up, pageRef{part[0].key, bid, ib})
		}
		level = up
	}
	return level[0]
}

// finish writes the B-trees, the remaining maps and the header.
func (w *ndbWriter) finish() error {
	sort.Slice(w.blocks, func(i, j int) bool { return w.blocks[i].bid < w.blocks[j].bid })
	sort.Slice(w.nodes, func(i, j int) bool { return w.nodes[i].nid < w.nodes[j].nid })
	bbt := w.btree(pageBBT, len(w.blocks), 20, 24, func(b []byte, i int) ([]byte, uint64) {
		e := w.blocks[i]
		b = le.AppendUint64(le.AppendUint64(b, e.bid), e.ib)
		return le.AppendUint32(le.AppendUint16(le.AppendUint16(b, e.cb), 2), 0), e.bid
	})
	nbt := w.btree(pageNBT, len(w.nodes), 15, 32, func(b []byte, i int) ([]byte, uint64) {
		e := w.nodes[i]
		b = le.AppendUint64(le.AppendUint64(le.AppendUint64(b, uint64(e.nid)), e.data), e.sub)
		return le.AppendUint32(le.AppendUint32(b, e.parent), 0), uint64(e.nid)
	})
	w.closeRegion()
	for _, m := range w.fmaps {
		fill := make([]byte, mapData)
		if m.cover < len(w.roomy) {
			copy(fill, w.roomy[m.cover:])
		}
		if w.err == nil {
			_, w.err = w.f.WriteAt(mapPage(pageFMap, m.off, fill), m.off)
		}
	}
	if w.err == nil {
		_, w.err = w.f.WriteAt(w.header(nbt, bbt), 0)
	}
	return w.err
}

func (w *ndbWriter) header(nbt, bbt pageRef) []byte {
	b := make([]byte, 0, firstRegion)
	u32 := func(v uint32) { b = le.AppendUint32(b, v) }
	u64 := func(v uint64) { b = le.AppendUint64(b, v) }
	u32(0x4e444221) // !BDN
	u32(0)
	b = append(b, 'S', 'M', 23, 0, 19, 0, 1, 1)
	u32(0)
	u32(0)
	u64(0)
	u64(w.nextPage)
	u32(1)
	for t := range w.maxIndex {
		least := map[int]uint32{0x03: 0x4000, 0x04: 0x10000, 0x08: 0x8000}[t]
		if least == 0 {
			least = 0x400
		}
		u32(max(least, w.maxIndex[t]+1))
	}
	u64(0)
	u32(0)
	u64(uint64(w.base + regionSize)) // end of file
	u64(uint64(w.base))              // the last allocation map
	u64(w.free)
	u64(0)
	u64(nbt.bid)
	u64(nbt.ib)
	u64(bbt.bid)
	u64(bbt.ib)
	u32(2) // the maps are valid
	u32(0)
	for range 256 {
		b = append(b, 0xff)
	}
	b = append(b, 0x80, 0, 0, 0) // blocks are not scrambled
	u64(w.nextBlock)
	b = b[:firstRegion]
	le.PutUint32(b[4:], pstCRC(b[8:8+471]))
	le.PutUint32(b[524:], pstCRC(b[8:8+516]))
	return b
}

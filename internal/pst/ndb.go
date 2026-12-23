// Package pst is a read-only reader for Outlook PST and OST files
// (ANSI, Unicode and the 4K-page Outlook 2013+ variants), written from the
// published [MS-PST] specification. It never writes to the file, and all
// reads go through ReadAt, so one File may be used from many goroutines.
package pst

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

var le = binary.LittleEndian

// ErrNotFound reports a node or block that the file's indexes do not contain.
var ErrNotFound = errors.New("pst: not found")

const (
	kindANSI = iota
	kindUnicode
	kind4K
)

// node is an entry of the node B-tree, or of a node's private subnode tree.
type node struct {
	nid, parent uint32
	data, sub   uint64
}

type page struct {
	b     []byte
	n     int
	size  int
	level int
}

type File struct {
	f       *os.File
	size    int64
	kind    int
	crypt   byte
	nbtRoot int64
	bbtRoot int64

	mu    sync.RWMutex
	pages map[int64]*page

	named map[string]uint16
	Top   bool // Folders found where the mailbox starts, so paths have no wrapper folder
}

func Open(path string) (*File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	p := &File{f: f, pages: map[int64]*page{}}
	if err := p.readHeader(); err != nil {
		f.Close()
		return nil, err
	}
	p.loadNamed()
	return p, nil
}

func (p *File) Close() error { return p.f.Close() }
func (p *File) Size() int64  { return p.size }

func (p *File) readHeader() error {
	st, err := p.f.Stat()
	if err != nil {
		return err
	}
	p.size = st.Size()
	h := make([]byte, 564)
	if _, err := io.ReadFull(io.NewSectionReader(p.f, 0, 564), h); err != nil {
		return errors.New("not an Outlook data file (too short)")
	}
	if string(h[:4]) != "!BDN" {
		return errors.New("not an Outlook data file (bad signature)")
	}
	switch v := le.Uint16(h[10:]); {
	case v == 14 || v == 15:
		p.kind = kindANSI
		p.nbtRoot = int64(le.Uint32(h[188:]))
		p.bbtRoot = int64(le.Uint32(h[196:]))
		p.crypt = h[461]
	case v >= 36:
		p.kind = kind4K
	case v >= 20:
		p.kind = kindUnicode
	default:
		return fmt.Errorf("unsupported Outlook data file version %d", v)
	}
	if p.kind != kindANSI {
		p.nbtRoot = int64(le.Uint64(h[224:]))
		p.bbtRoot = int64(le.Uint64(h[240:]))
		p.crypt = h[513]
	}
	if p.crypt > 2 {
		return errors.New("this file is encrypted with Windows Information Protection and cannot be read outside Outlook")
	}
	return nil
}

func (p *File) readAt(off int64, n int) ([]byte, error) {
	if off <= 0 || n < 0 || off+int64(n) > p.size {
		return nil, fmt.Errorf("pst: offset %d+%d is outside the file", off, n)
	}
	b := make([]byte, n)
	_, err := p.f.ReadAt(b, off)
	return b, err
}

const maxCachedPages = 24000

func (p *File) page(off int64) (*page, error) {
	p.mu.RLock()
	pg := p.pages[off]
	p.mu.RUnlock()
	if pg != nil {
		return pg, nil
	}
	size := 512
	if p.kind == kind4K {
		size = 4096
	}
	b, err := p.readAt(off, size)
	if err != nil {
		return nil, err
	}
	pg = &page{b: b}
	switch p.kind {
	case kindANSI:
		pg.n, pg.size, pg.level = int(b[496]), int(b[498]), int(b[499])
	case kindUnicode:
		pg.n, pg.size, pg.level = int(b[488]), int(b[490]), int(b[491])
	case kind4K:
		pg.n, pg.size, pg.level = int(le.Uint16(b[4056:])), int(b[4060]), int(b[4061])
	}
	if pg.size < 12 || pg.n*pg.size > size-12 || pg.level > 12 {
		return nil, fmt.Errorf("pst: damaged index page at %d", off)
	}
	p.mu.Lock()
	if len(p.pages) > maxCachedPages {
		clear(p.pages)
	}
	p.pages[off] = pg
	p.mu.Unlock()
	return pg, nil
}

func (p *File) wide() bool { return p.kind != kindANSI }

func (p *File) key(e []byte) uint64 {
	if p.wide() {
		return le.Uint64(e)
	}
	return uint64(le.Uint32(e))
}

func (p *File) child(e []byte) int64 {
	if p.wide() {
		return int64(le.Uint64(e[16:]))
	}
	return int64(le.Uint32(e[8:]))
}

// search finds the leaf entry with the given key.
func (p *File) search(off int64, key uint64) ([]byte, error) {
	last := 99
	for {
		pg, err := p.page(off)
		if err != nil {
			return nil, err
		}
		if pg.level >= last {
			return nil, errors.New("pst: index loop")
		}
		last = pg.level
		lo, hi := 0, pg.n // last entry with entry.key <= key
		for lo < hi {
			m := (lo + hi) / 2
			if p.key(pg.b[m*pg.size:]) <= key {
				lo = m + 1
			} else {
				hi = m
			}
		}
		if lo == 0 {
			return nil, ErrNotFound
		}
		e := pg.b[(lo-1)*pg.size:][:pg.size]
		if pg.level == 0 {
			if p.key(e) != key {
				return nil, ErrNotFound
			}
			return e, nil
		}
		off = p.child(e)
	}
}

func (p *File) parseNode(e []byte) node {
	if p.wide() {
		return node{nid: uint32(le.Uint64(e)), data: le.Uint64(e[8:]), sub: le.Uint64(e[16:]), parent: le.Uint32(e[24:])}
	}
	return node{nid: le.Uint32(e), data: uint64(le.Uint32(e[4:])), sub: uint64(le.Uint32(e[8:])), parent: le.Uint32(e[12:])}
}

func (p *File) findNode(nid uint32) (node, error) {
	e, err := p.search(p.nbtRoot, uint64(nid))
	if err != nil {
		return node{}, err
	}
	return p.parseNode(e), nil
}

// walkNodes visits every node in the file. Damaged pages are skipped and counted.
func (p *File) walkNodes(fn func(node)) (damaged int) {
	var walk func(off int64, depth int)
	walk = func(off int64, depth int) {
		pg, err := p.page(off)
		if err != nil || depth > 12 {
			damaged++
			return
		}
		for i := 0; i < pg.n; i++ {
			e := pg.b[i*pg.size:][:pg.size]
			if pg.level > 0 {
				walk(p.child(e), depth+1)
			} else {
				fn(p.parseNode(e))
			}
		}
	}
	walk(p.nbtRoot, 0)
	return
}

// block returns the raw payload of one block, decoded.
func (p *File) block(bid uint64) ([]byte, error) {
	bid &^= 1
	e, err := p.search(p.bbtRoot, bid)
	if err != nil {
		return nil, fmt.Errorf("pst: block %#x: %w", bid, err)
	}
	var off int64
	var n, full int
	if p.wide() {
		off, n = int64(le.Uint64(e[8:])), int(le.Uint16(e[16:]))
		full = n
		if p.kind == kind4K {
			full = int(le.Uint16(e[18:]))
		}
	} else {
		off, n = int64(le.Uint32(e[4:])), int(le.Uint16(e[8:]))
		full = n
	}
	b, err := p.readAt(off, n)
	if err != nil {
		return nil, err
	}
	if bid&2 == 0 {
		switch p.crypt {
		case 1:
			for i, c := range b {
				b[i] = permI[c]
			}
		case 2:
			w := uint16(bid) ^ uint16(bid>>16)
			for i, c := range b {
				lo, hi := byte(w), byte(w>>8)
				b[i] = permI[permS[permR[c+lo]+hi]-hi] - lo
				w++
			}
		}
	}
	if full != n && full > 0 {
		zr, err := zlib.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		out := make([]byte, full)
		k, err := io.ReadFull(zr, out)
		if err != nil && err != io.ErrUnexpectedEOF {
			return nil, err
		}
		b = out[:k]
	}
	return b, nil
}

// blocks resolves a data tree to the ids of its data blocks, in order.
func (p *File) blocks(bid uint64, depth int) ([]uint64, error) {
	if bid&^1 == 0 {
		return nil, nil
	}
	if bid&2 == 0 {
		return []uint64{bid}, nil
	}
	b, err := p.block(bid)
	if err != nil {
		return nil, err
	}
	if len(b) < 8 || b[0] != 1 || depth > 3 {
		return nil, errors.New("pst: damaged data tree")
	}
	w := 8
	if !p.wide() {
		w = 4
	}
	n := min(int(le.Uint16(b[2:])), (len(b)-8)/w)
	var out []uint64
	for i := 0; i < n; i++ {
		var c uint64
		if w == 8 {
			c = le.Uint64(b[8+i*8:])
		} else {
			c = uint64(le.Uint32(b[8+i*4:]))
		}
		if b[1] <= 1 {
			out = append(out, c)
			continue
		}
		sub, err := p.blocks(c, depth+1)
		if err != nil {
			return out, err
		}
		out = append(out, sub...)
	}
	return out, nil
}

// readTree returns every data block of a node, one slice per block.
func (p *File) readTree(bid uint64) ([][]byte, error) {
	ids, err := p.blocks(bid, 0)
	if err != nil {
		return nil, err
	}
	out := make([][]byte, 0, len(ids))
	for _, id := range ids {
		b, err := p.block(id)
		if err != nil {
			return out, err
		}
		out = append(out, b)
	}
	return out, nil
}

// treeReader streams a data tree without holding it all in memory.
type treeReader struct {
	p   *File
	ids []uint64
	cur []byte
}

func (r *treeReader) Read(b []byte) (int, error) {
	for len(r.cur) == 0 {
		if len(r.ids) == 0 {
			return 0, io.EOF
		}
		var err error
		if r.cur, err = r.p.block(r.ids[0]); err != nil {
			return 0, err
		}
		r.ids = r.ids[1:]
	}
	n := copy(b, r.cur)
	r.cur = r.cur[n:]
	return n, nil
}

// subnodes loads a node's private subnode tree.
func (p *File) subnodes(bid uint64) (map[uint32]node, error) {
	out := map[uint32]node{}
	var walk func(bid uint64, depth int) error
	walk = func(bid uint64, depth int) error {
		b, err := p.block(bid)
		if err != nil {
			return err
		}
		if len(b) < 4 || b[0] != 2 || depth > 4 {
			return errors.New("pst: damaged subnode tree")
		}
		n, hdr, w := int(le.Uint16(b[2:])), 8, 8
		if !p.wide() {
			hdr, w = 4, 4
		}
		size := 3 * w
		if b[1] > 0 {
			size = 2 * w
		}
		n = min(n, (len(b)-hdr)/size)
		num := func(b []byte) uint64 {
			if w == 8 {
				return le.Uint64(b)
			}
			return uint64(le.Uint32(b))
		}
		for i := 0; i < n; i++ {
			e := b[hdr+i*size:]
			if b[1] > 0 {
				if err := walk(num(e[w:]), depth+1); err != nil {
					return err
				}
				continue
			}
			nd := node{nid: uint32(num(e)), data: num(e[w:]), sub: num(e[2*w:])}
			out[nd.nid] = nd
		}
		return nil
	}
	if bid&^1 == 0 {
		return out, nil
	}
	return out, walk(bid, 0)
}

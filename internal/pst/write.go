package pst

// The writer's folders, messages and fixed objects ([MS-PST] 2.4).
// See write_ndb.go for credits.

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

func newReader(b []byte) io.Reader { return bytes.NewReader(b) }

// OutFile is an attachment to write. Open is called once.
type OutFile struct {
	Name, MIME, ContentID string
	Inline                bool
	Size                  int64
	Open                  func() (io.ReadCloser, error)
}

// OutFolder is a folder of a file being written.
type OutFolder struct {
	nid, parent uint32
	name, class string
	kids        []*OutFolder
	unread      int
	rows        []outRow
}

type outRow struct {
	id, flags, importance, size uint32
	date                        time.Time
	class                       string
	subject, topic, from, to    string
	cc                          string
}

// Writer makes a new Outlook data file.
type Writer struct {
	f        *os.File
	w        *ndbWriter
	uid      [16]byte
	name     string
	folders  []*OutFolder
	root     *OutFolder
	top      *OutFolder
	deleted  *OutFolder
	finder   *OutFolder
	nextFold uint32
	nextMsg  uint32
	nextRcpt uint32
	rowBytes int64
	Messages int
}

// MaxFile is the size at which to go on in another file.
var MaxFile = int64(3) << 30

const maxMessages = 250000 // per file, so the folder tables stay small enough to build in memory

func Create(path, name string) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	w := &Writer{f: f, w: newNDB(f), name: name, nextFold: 0x401, nextMsg: 0x10000, nextRcpt: 1}
	rand.Read(w.uid[:])
	w.root = &OutFolder{nid: 0x122, parent: 0x122, name: "Root"}
	w.folders = append(w.folders, w.root)
	w.top = w.child(w.root, "Top of Personal Folders")
	w.deleted = w.child(w.top, "Deleted Items")
	w.finder = w.child(w.root, "Finder")
	w.root.kids = append(w.root.kids, &OutFolder{nid: 0x2223, parent: 0x122, name: "Search Root"})
	return w, nil
}

func (w *Writer) child(p *OutFolder, name string) *OutFolder {
	f := &OutFolder{nid: w.nextFold<<5 | 0x02, parent: p.nid, name: name}
	w.nextFold++
	p.kids = append(p.kids, f)
	w.folders = append(w.folders, f)
	return f
}

// Folder finds or makes a mail folder by its path under the top of the file.
func (w *Writer) Folder(path []string) *OutFolder {
	at := w.top
next:
	for _, n := range path {
		for _, k := range at.kids {
			if strings.EqualFold(k.name, n) {
				at = k
				continue next
			}
		}
		at = w.child(at, n)
		at.class = "IPF.Note"
	}
	return at
}

// Fits says whether a message with this much content still fits this file.
func (w *Writer) Fits(size int64) bool {
	if w.Messages == 0 {
		return true
	}
	// Folder tables and indexes are written at the end; this is more than they take.
	tail := w.rowBytes*5/4 + int64(len(w.w.blocks)+len(w.w.nodes))*48 + int64(len(w.folders))*8192 + 1<<20
	return w.Messages < maxMessages && w.w.size()+tail+size*21/20+1<<20 < MaxFile
}

func (w *Writer) Close() { w.f.Close() }

func short(s string) string {
	r := []rune(s)
	if len(r) > 127 {
		return string(r[:127])
	}
	return s
}

// topic is a subject without its RE: and FW: marks.
func topic(s string) string {
	for {
		s = strings.TrimSpace(s)
		i := strings.IndexByte(s, ':')
		if i < 1 || i > 3 {
			return s
		}
		switch strings.ToUpper(s[:i]) {
		case "RE", "FW", "FWD", "AW", "WG", "SV":
			s = s[i+1:]
		default:
			return s
		}
	}
}

func crlf(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
}

func angle(id string) string {
	if id = strings.TrimSpace(id); id == "" || strings.HasPrefix(id, "<") {
		return id
	}
	return "<" + id + ">"
}

// Add writes a message into a folder. The message's own Attach list is ignored
// in favour of files.
func (w *Writer) Add(fo *OutFolder, m *Message, files []OutFile) error {
	flags, status, icon, verb := uint32(0), uint32(0), int32(-1), uint32(0)
	if m.Read {
		flags |= 1
	}
	if m.Draft {
		flags |= 8
	}
	if m.Flagged {
		status = 2
	}
	if m.Replied {
		icon, verb = 261, 102
	} else if m.Forwarded {
		icon, verb = 262, 104
	}
	class := m.Class
	if class == "" {
		class = "IPM.Note"
	}
	var lines [4][]string
	for _, a := range m.To {
		n := a.Name
		if n == "" {
			n = a.Email
		}
		lines[a.Type&3] = append(lines[a.Type&3], n)
	}
	to, cc, bcc := strings.Join(lines[1], "; "), strings.Join(lines[2], "; "), strings.Join(lines[3], "; ")
	from := m.From.Name
	if from == "" {
		from = m.From.Email
	}
	key := make([]byte, 16)
	rand.Read(key)
	ps := []property{
		pStr(0x001A, class), pInt(0x0017, uint32(m.Importance)), pInt(0x0036, 0), pInt(0x0E17, 0),
		pStr(0x0037, m.Subject), pStr(0x0070, topic(m.Subject)), pStr(0x0E04, to),
		pStr(0x0C1A, from), pStr(0x0042, from), pStr(0x0C1F, m.From.Email), pStr(0x0065, m.From.Email),
		pStr(0x0C1E, "SMTP"), pStr(0x0064, "SMTP"),
		pTime(0x0E06, m.Date), pTime(0x0039, m.Date), pTime(0x3007, m.Date), pTime(0x3008, m.Date), pBin(0x300B, key),
	}
	opt := func(id uint16, s string) {
		if s != "" {
			ps = append(ps, pStr(id, s))
		}
	}
	opt(0x0E03, cc)
	opt(0x0E02, bcc)
	opt(0x5D01, m.From.Email)
	opt(0x5D02, m.From.Email)
	opt(0x007D, m.Headers)
	opt(0x1035, angle(m.MessageID))
	opt(0x1042, angle(m.InReplyTo))
	opt(0x1039, strings.TrimSpace(m.References))
	opt(0x1000, crlf(m.Text))
	if m.HTML != "" {
		ps = append(ps, pBin(0x1013, []byte(m.HTML)), pInt(0x3FDE, 65001), pInt(0x1016, 3))
	} else {
		ps = append(ps, pInt(0x1016, 1))
	}
	if status != 0 {
		ps = append(ps, pInt(0x1090, status), pInt(0x1095, 6))
	}
	if verb != 0 {
		ps = append(ps, pInt(0x1080, uint32(icon)), pInt(0x1081, verb), pTime(0x1082, m.Date))
	}
	if len(m.Categories) > 0 {
		ps = append(ps, pStrs(0x8000, m.Categories)) // Keywords; see nameMap
	}

	var subs []subEntry
	var total int64
	type done struct {
		name string
		size uint32
	}
	var atts []done
	for _, f := range files {
		r, err := f.Open()
		if err != nil {
			return err
		}
		data := property{id: 0x3701, typ: tBinary}
		if f.Size <= maxItem {
			data.data, err = io.ReadAll(r)
			data.size = int64(len(data.data))
		} else {
			data.block, data.size, err = w.w.stream(r)
		}
		r.Close()
		if err != nil {
			return err
		}
		i := uint32(len(atts))
		as := []property{
			pInt(0x3705, 1), pInt(0x0E21, i), pInt(0x370B, 0xffffffff), pInt(0x0FFE, 7),
			pStr(0x3001, f.Name), pStr(0x3704, f.Name), pStr(0x3707, f.Name), data,
		}
		if f.MIME != "" {
			as = append(as, pStr(0x370E, f.MIME))
		}
		if f.ContentID != "" {
			as = append(as, pStr(0x3712, f.ContentID))
		}
		if f.Inline {
			as = append(as, pInt(0x3714, 4), pBool(0x7FFE, true))
		} else {
			flags |= 0x10
		}
		size := int64(4)
		for _, p := range as {
			size += p.size
		}
		as = append(as, pInt(0x0E20, uint32(size)))
		o, err := w.w.writeProps(as, nil)
		if err != nil {
			return err
		}
		subs = append(subs, subEntry{i<<5 | 0x05, o.data, o.sub})
		atts = append(atts, done{f.Name, uint32(size)})
		total += size
	}
	if len(atts) > 0 {
		o, err := w.w.writeTable([]column{{0x0E20, tInt32}, {0x3705, tInt32}, {0x370B, tInt32}, {0x3704, tString}, {0x3707, tString}, {0x3001, tString}},
			len(atts), func(i int) tableRow {
				n := wide(atts[i].name)
				return tableRow{uint32(i)<<5 | 0x05, []cell{{0x0E20, u32(atts[i].size)}, {0x3705, u32(1)}, {0x370B, u32(0xffffffff)}, {0x3704, n}, {0x3707, n}, {0x3001, n}}}
			})
		if err != nil {
			return err
		}
		subs = append(subs, subEntry{0x671, o.data, o.sub})
	}
	o, err := w.w.writeTable(rcptCols, len(m.To), func(i int) tableRow {
		a := m.To[i]
		name := a.Name
		if name == "" {
			name = a.Email
		}
		typ := a.Type
		if typ < 1 || typ > 3 {
			typ = 1
		}
		n, e := wide(name), wide(a.Email)
		total += int64(34 + 2*len(n) + len(e))
		w.nextRcpt++
		return tableRow{w.nextRcpt - 1, []cell{{0x0C15, u32(uint32(typ))}, {0x0FFE, u32(6)}, {0x5FFD, u32(1)}, {0x3001, n}, {0x3003, e}, {0x39FE, e},
			{0x3002, wide("SMTP")}, {0x0E0F, []byte{0}}, {0x3900, u32(0)}, {0x39FF, n}, {0x3A40, []byte{0}}}}
	})
	if err != nil {
		return err
	}
	subs = append(subs, subEntry{0x692, o.data, o.sub})

	ps = append(ps, pInt(0x0E07, flags))
	for _, p := range ps {
		total += p.size
	}
	size := uint32(min(total+4+2234, 1<<31-1))
	ps = append(ps, pInt(0x0E08, size))
	if o, err = w.w.writeProps(ps, subs); err != nil {
		return err
	}
	if w.w.err != nil {
		return w.w.err
	}
	r := outRow{id: w.nextMsg<<5 | 0x04, flags: flags, importance: uint32(m.Importance), size: size, date: m.Date, class: class,
		subject: short(m.Subject), topic: short(topic(m.Subject)), from: short(from), to: short(to), cc: short(cc)}
	w.nextMsg++
	w.w.node(r.id, o.data, o.sub, fo.nid)
	fo.rows = append(fo.rows, r)
	if !m.Read {
		fo.unread++
	}
	w.rowBytes += int64(200 + 2*(len(class)+len(r.subject)+len(r.topic)+len(r.from)+len(r.to)+len(r.cc)))
	w.Messages++
	return nil
}

func u32(v uint32) []byte     { return le.AppendUint32(nil, v) }
func u64t(t time.Time) []byte { return le.AppendUint64(nil, fileTime(t)) }

var (
	rcptCols = []column{{0x0C15, tInt32}, {0x0FFE, tInt32}, {0x5FFD, tInt32}, {0x3001, tString}, {0x3003, tString}, {0x39FE, tString}, {0x3002, tString},
		{0x0E0F, tBool}, {0x0FF9, tBinary}, {0x0FFF, tBinary}, {0x300B, tBinary}, {0x3900, tInt32}, {0x39FF, tString}, {0x3A40, tBool}}
	hierCols = []column{{0x3001, tString}, {0x3602, tInt32}, {0x3603, tInt32}, {0x360A, tBool}, {0x3613, tString}, {0x0E30, tBinary}, {0x0E33, tInt64},
		{0x0E34, tBinary}, {0x0E38, tInt32}, {0x6635, tInt32}, {0x6636, tInt32}}
	listCols = []column{{0x001A, tString}, {0x0037, tString}, {0x0042, tString}, {0x0E07, tInt32}, {0x0E06, tTime}, {0x0E08, tInt32}, {0x0E04, tString},
		{0x0017, tInt32}, {0x0036, tInt32}, {0x0039, tTime}, {0x0057, tBool}, {0x0058, tBool}, {0x0070, tString}, {0x0071, tBinary}, {0x0E03, tString},
		{0x0E17, tInt32}, {0x1097, tInt32}, {0x3008, tTime}, {0x3013, tBinary}, {0x65C6, tInt32}, {0x0E30, tBinary}, {0x0E33, tInt64}, {0x0E34, tBinary},
		{0x0E38, tInt32}, {0x0E3C, tBinary}, {0x0E3D, tBinary}}
	hiddenCols = []column{{0x001A, tString}, {0x0E07, tInt32}, {0x0E17, tInt32}, {0x3001, tString}, {0x7003, tInt32}, {0x7004, tBinary}, {0x7005, tBinary},
		{0x7006, tString}, {0x7007, tInt32}, {0x6800, tString}, {0x6803, tBool}, {0x6805, tInts}, {0x682F, tString}}
	searchCols = []column{{0x0017, tInt32}, {0x001A, tString}, {0x0036, tInt32}, {0x0037, tString}, {0x0042, tString}, {0x0057, tBool}, {0x0058, tBool},
		{0x0E03, tString}, {0x0E04, tString}, {0x0E05, tString}, {0x0E06, tTime}, {0x0E07, tInt32}, {0x0E08, tInt32}, {0x0E17, tInt32}, {0x0E2A, tBool},
		{0x3008, tTime}, {0x67F1, tInt32}}
)

// Finish writes the folders and indexes and closes the file.
func (w *Writer) Finish() (err error) {
	defer func() { err = errors.Join(err, w.f.Close()) }()
	table := func(nid uint32, cols []column, n int, row func(int) tableRow) error {
		o, err := w.w.writeTable(cols, n, row)
		if err == nil {
			w.w.node(nid, o.data, o.sub, 0)
		}
		return err
	}
	props := func(nid, parent uint32, ps ...property) error {
		o, err := w.w.writeProps(ps, nil)
		if err == nil {
			w.w.node(nid, o.data, o.sub, parent)
		}
		return err
	}
	folder := func(f *OutFolder) error {
		ps := []property{pStr(0x3001, f.name), pInt(0x3602, uint32(len(f.rows))), pInt(0x3603, uint32(f.unread)), pBool(0x360A, len(f.kids) > 0), pInt(0x6635, 0), pInt(0x6636, 0)}
		if f.class != "" {
			ps = append(ps, pStr(0x3613, f.class))
		}
		return props(f.nid, f.parent, ps...)
	}
	errs := func(es ...error) error { return errors.Join(es...) }
	for _, f := range w.folders {
		at := f.nid &^ 0x1f
		err := errs(folder(f), table(at|0x0D, hierCols, len(f.kids), func(i int) tableRow {
			k := f.kids[i]
			c := []cell{{0x3001, wide(short(k.name))}, {0x3602, u32(uint32(len(k.rows)))}, {0x3603, u32(uint32(k.unread))}, {0x360A, []byte{0}}, {0x6635, u32(0)}, {0x6636, u32(0)}}
			if len(k.kids) > 0 {
				c[3].data = []byte{1}
			}
			if k.class != "" {
				c = append(c, cell{0x3613, wide(k.class)})
			}
			return tableRow{k.nid, c}
		}), table(at|0x0E, listCols, len(f.rows), func(i int) tableRow {
			r := &f.rows[i]
			t := u64t(r.date)
			c := []cell{{0x001A, wide(r.class)}, {0x0037, wide(r.subject)}, {0x0042, wide(r.from)}, {0x0E07, u32(r.flags)}, {0x0E06, t}, {0x0E08, u32(r.size)},
				{0x0E04, wide(r.to)}, {0x0017, u32(r.importance)}, {0x0036, u32(0)}, {0x0E17, u32(0)}, {0x0039, t}, {0x3008, t}, {0x0070, wide(r.topic)}}
			if r.cc != "" {
				c = append(c, cell{0x0E03, wide(r.cc)})
			}
			return tableRow{r.id, c}
		}), table(at|0x0F, hiddenCols, 0, nil))
		if err != nil {
			return err
		}
	}
	entry := func(nid uint32) []byte {
		return le.AppendUint32(append(make([]byte, 4, 24), w.uid[:]...), nid)
	}
	err = errs(
		props(0x21, 0, pBin(0x0FF9, w.uid[:]), pStr(0x3001, w.name), pInt(0x67FF, 0), pInt(0x35DF, 0x89), pInt(0x0E38, 0), pBin(0x0E34, nil),
			pBool(0x6633, true), pInt(0x66FA, 0), pInt(0x66FC, 0), pBin(0x35E0, entry(w.top.nid)), pBin(0x35E3, entry(w.deleted.nid)), pBin(0x35E7, entry(w.finder.nid))),
		// Objects every Outlook file has, empty here.
		table(0x60D, hierCols, 0, nil), table(0x60E, listCols, 0, nil), table(0x60F, hiddenCols, 0, nil), table(0x610, searchCols, 0, nil),
		table(0x62B, []column{{0x001A, tString}, {0x6605, tInt32}}, 1, func(int) tableRow {
			return tableRow{w.top.nid, []cell{{0x001A, nil}, {0x6605, u32(w.top.nid)}}}
		}),
		table(0x64C, []column{{0x0039, tTime}, {0x0E10, tInt32}, {0x0E14, tInt32}}, 0, nil),
		table(0x671, []column{{0x0E20, tInt32}, {0x3704, tString}, {0x3705, tInt32}, {0x370B, tInt32}}, 0, nil),
		table(0x692, rcptCols, 0, nil),
		table(0x6B6, []column{{0x0E33, tInt64}, {0x0E37, tBinary}, {0x0E38, tInt32}}, 0, nil),
		table(0x6D7, []column{{0x001A, tString}, {0x0E30, tBinary}, {0x0E31, tBinary}, {0x0E33, tInt64}, {0x0E34, tBinary}, {0x0E38, tInt32}, {0x0E3E, tBinary}}, 0, nil),
		table(0x6F8, []column{{0x0E33, tInt64}, {0x3007, tTime}}, 0, nil),
		folder(w.root.kids[len(w.root.kids)-1]),
		table(0x2230, searchCols, 0, nil),
		props(0x2227, 0, pInt(0x660B, 0)),
		props(0x61, 0, nameMap()...),
	)
	if err != nil {
		return err
	}
	for _, n := range []uint32{0x1E1, 0x201, 0x261, 0xE41, 0xEC1, 0xF21, 0x2226} {
		w.w.node(n, 0, 0, 0)
	}
	return w.w.finish()
}

// nameMap gives property 0x8000 its name, "Keywords": Outlook's categories.
// The second name is there because some readers refuse a map without GUIDs.
func nameMap() []property {
	guid := []byte{0x08, 0x20, 0x06, 0, 0, 0, 0, 0, 0xC0, 0, 0, 0, 0, 0, 0, 0x46} // PSETID_Common
	word := wide("Keywords")
	text := append(u32(uint32(len(word))), word...)
	type name struct {
		id, hash uint32
		kind     uint16
	}
	names := []name{{0, pstCRC(word), 2<<1 | 1}, {0x8552, 0x8552, 3 << 1}}
	var list []byte
	buckets := map[uint16][]byte{}
	for i, n := range names {
		list = le.AppendUint16(le.AppendUint16(le.AppendUint32(list, n.id), n.kind), uint16(i))
		b := uint16((n.hash ^ uint32(n.kind)) % 251)
		buckets[b] = le.AppendUint16(le.AppendUint16(le.AppendUint32(buckets[b], n.hash), n.kind), uint16(i))
	}
	ps := []property{pInt(1, 251), pBin(2, guid), pBin(3, list), pBin(4, text)}
	for b, v := range buckets {
		ps = append(ps, pBin(0x1000+b, v))
	}
	return ps
}

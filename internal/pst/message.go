package pst

import (
	"bytes"
	"io"
	"net/mail"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"

	"mailroom/internal/rtf"
)

type Folder struct {
	Path     []string // display names from the top of the mailbox
	Class    string   // e.g. IPF.Note, IPF.Appointment
	Messages []uint32
}

type Address struct {
	Name, Email string
	Type        int // 1 To, 2 Cc, 3 Bcc
}

type Message struct {
	Class      string
	Subject    string
	From       Address
	To         []Address
	Date       time.Time
	Read       bool
	Draft      bool
	Flagged    bool
	Replied    bool
	Forwarded  bool
	Importance int // 0 low, 1 normal, 2 high
	MessageID  string
	InReplyTo  string
	References string
	Headers    string
	ConvKey    string // identifies the Outlook conversation, when known
	Text, HTML string
	Categories []string
	Contact    []Address // e-mail addresses, for contact items
	Attach     []*Attachment
	Event      *Event // set for appointments
	Task       *Task  // set for tasks
}

type Attachment struct {
	Name, MIME, ContentID string
	Hidden                bool
	Embedded              *Message // an attached e-mail, when set
	open                  func() (io.Reader, int64)
}

// Open streams the attachment's content.
func (a *Attachment) Open() io.Reader {
	if a.open == nil {
		return nil
	}
	r, _ := a.open()
	return r
}

// Folders lists the mailbox. It is built from the node index rather than the
// folder tables, so it also survives files whose tables are damaged.
func (p *File) Folders() ([]Folder, int) {
	type rec struct {
		n    node
		msgs []uint32
	}
	fs := map[uint32]*rec{}
	loose := map[uint32][]uint32{}
	damaged := p.walkNodes(func(n node) {
		switch n.nid & 0x1f {
		case 0x02:
			fs[n.nid] = &rec{n: n}
		case 0x04:
			loose[n.parent] = append(loose[n.parent], n.nid)
		}
	})
	top := uint32(0)
	if sn, err := p.findNode(0x21); err == nil {
		if ps, err := p.openProps(sn); err == nil {
			if e := ps.bytes(0x35E0); len(e) >= 24 {
				top = le.Uint32(e[20:])
			}
		}
	}
	p.Top = top != 0 && fs[top] != nil
	name := map[uint32]string{}
	class := map[uint32]string{}
	for id, r := range fs {
		if ps, err := p.openProps(r.n); err == nil {
			name[id], class[id] = ps.str(0x3001), ps.str(0x3613)
		}
		if name[id] == "" {
			name[id] = "Folder " + strconv.FormatUint(uint64(id>>5), 10)
		}
	}
	path := func(id uint32) []string {
		var out []string
		for i := 0; i < 64 && id != 0x122 && id != top && id != 0; i++ {
			r := fs[id]
			if r == nil {
				break
			}
			out = append([]string{name[id]}, out...)
			if r.n.parent == id {
				break
			}
			id = r.n.parent
		}
		return out
	}
	var out []Folder
	for id := range fs {
		if len(loose[id]) > 0 {
			pt := path(id)
			if len(pt) == 0 {
				pt = []string{"Top of mailbox"}
			}
			out = append(out, Folder{Path: pt, Class: class[id], Messages: loose[id]})
		}
		delete(loose, id)
	}
	var lost []uint32
	for _, m := range loose {
		lost = append(lost, m...)
	}
	if len(lost) > 0 {
		out = append(out, Folder{Path: []string{"Recovered"}, Messages: lost})
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.Join(out[i].Path, "\x00") < strings.Join(out[j].Path, "\x00")
	})
	return out, damaged
}

// Message reads one message by the id found in Folder.Messages.
func (p *File) Message(id uint32) (*Message, error) {
	n, err := p.findNode(id)
	if err != nil {
		return nil, err
	}
	return p.message(n, 0)
}

func (p *File) message(n node, depth int) (*Message, error) {
	ps, err := p.openProps(n)
	if err != nil {
		return nil, err
	}
	m := &Message{
		Class: ps.str(0x001A), Subject: subject(ps.str(0x0037)),
		MessageID: ps.str(0x1035), InReplyTo: ps.str(0x1042), References: ps.str(0x1039),
		Headers: ps.str(0x007D), Importance: 1,
	}
	if ps.has(0x0017) {
		m.Importance = int(ps.num(0x0017))
	}
	fl := ps.num(0x0E07)
	m.Read, m.Draft = fl&1 != 0, fl&8 != 0
	m.Flagged = ps.num(0x1090) == 2
	switch ps.num(0x1081) {
	case 102, 103:
		m.Replied = true
	case 104:
		m.Forwarded = true
	}
	for _, id := range []uint16{0x0E06, 0x0039, 0x3007, 0x3008} {
		if m.Date = ps.time(id); !m.Date.IsZero() {
			break
		}
	}
	hdr := mail.Header{}
	if m.Headers != "" {
		if hm, err := mail.ReadMessage(strings.NewReader(strings.TrimLeft(m.Headers, "\r\n") + "\r\n\r\n")); err == nil {
			hdr = hm.Header
		}
	}
	if m.MessageID == "" {
		m.MessageID = hdr.Get("Message-Id")
	}
	if m.InReplyTo == "" {
		m.InReplyTo = hdr.Get("In-Reply-To")
	}
	if m.References == "" {
		m.References = hdr.Get("References")
	}

	if ci := ps.bytes(0x0071); len(ci) >= 22 && ci[0] == 1 {
		m.ConvKey = string(ci[6:22])
	}
	m.From = sender(ps, hdr)
	if cats, ok := p.named["keywords"]; ok {
		m.Categories = ps.strs(cats)
	}
	if strings.HasPrefix(strings.ToUpper(m.Class), "IPM.CONTACT") {
		for _, k := range []string{"email1", "email2", "email3"} {
			if id, ok := p.named[k]; ok {
				if e := ps.str(id); strings.Contains(e, "@") {
					m.Contact = append(m.Contact, Address{Name: ps.str(0x3001), Email: e})
				}
			}
		}
	}
	for nid, sn := range ps.h.subs {
		if nid&0x1f == 0x12 { // recipient table
			rows, _ := p.table(sn, ps.cp)
			for _, r := range rows {
				a := Address{Name: clean(r.str(0x3001)), Type: int(r.num(0x0C15)) & 0xf}
				a.Email = pick(r.str(0x39FE), r.str(0x3003))
				if a = a.tidy(); a.Name != "" || a.Email != "" {
					m.To = append(m.To, a)
				}
			}
		}
	}
	if len(m.To) == 0 {
		for i, id := range []uint16{0x0E04, 0x0E03} {
			for _, s := range strings.Split(ps.str(id), ";") {
				if s = clean(strings.TrimSpace(s)); s != "" {
					m.To = append(m.To, Address{Name: s, Type: i + 1})
				}
			}
		}
	}
	m.body(ps)
	switch c := strings.ToUpper(m.Class); {
	case strings.HasPrefix(c, "IPM.APPOINTMENT"):
		m.Event = p.event(ps)
	case strings.HasPrefix(c, "IPM.TASK") && !strings.HasPrefix(c, "IPM.TASKREQUEST"):
		m.Task = p.task(ps)
	}

	var atts []node
	for nid, sn := range ps.h.subs {
		if nid&0x1f == 0x05 {
			atts = append(atts, sn)
		}
	}
	sort.Slice(atts, func(i, j int) bool { return atts[i].nid < atts[j].nid })
	for _, an := range atts {
		if a := p.attachment(an, ps.cp, depth); a != nil {
			m.Attach = append(m.Attach, a)
		}
	}
	return m, nil
}

func (m *Message) body(ps *props) {
	m.Text = ps.str(0x1000)
	if ps.m[0x1013].typ == 0x1F || ps.m[0x1013].typ == 0x1E {
		m.HTML = ps.str(0x1013)
	} else if b := ps.bytes(0x1013); len(b) > 0 {
		m.HTML = decodeHTML(b, ps.html)
	}
	if m.HTML != "" {
		return
	}
	if raw := ps.bytes(0x1009); len(raw) > 0 {
		doc, err := rtf.Decompress(raw)
		if err != nil {
			return
		}
		h, plain := rtf.ToHTML(doc)
		if plain != "" {
			if m.Text == "" {
				m.Text = plain
			}
			return
		}
		m.HTML = h
	}
}

func (p *File) attachment(n node, cp, depth int) *Attachment {
	ps, err := p.openProps(n)
	if err != nil {
		return nil
	}
	if ps.cp == 0 {
		ps.cp = cp
	}
	a := &Attachment{
		Name: pick(ps.str(0x3707), ps.str(0x3704), ps.str(0x3001)),
		MIME: strings.ToLower(ps.str(0x370E)), ContentID: strings.Trim(ps.str(0x3712), "<>"),
		Hidden: ps.num(0x7FFE) != 0 || ps.num(0x3714)&4 != 0,
	}
	v, ok := ps.m[0x3701]
	if !ok {
		return nil // a link to a file, with no content stored here
	}
	if v.typ != 0x0D {
		a.open = func() (io.Reader, int64) { return ps.reader(0x3701) }
		return a
	}
	b := ps.h.alloc(v.raw)
	if v.raw&0x1f != 0 || len(b) < 4 {
		return nil
	}
	sn, ok := ps.h.subs[le.Uint32(b)]
	if !ok {
		return nil
	}
	if ps.num(0x3705) == 5 {
		if depth > 5 {
			return nil
		}
		em, err := p.message(sn, depth+1)
		if err != nil {
			return nil
		}
		a.Embedded, a.MIME = em, "message/rfc822"
		if a.Name == "" {
			a.Name = em.Subject
		}
		return a
	}
	a.open = func() (io.Reader, int64) {
		ids, err := p.blocks(sn.data, 0)
		if err != nil {
			return bytes.NewReader(nil), 0
		}
		return &treeReader{p: p, ids: ids}, -1
	}
	return a
}

func sender(ps *props, hdr mail.Header) Address {
	a := Address{
		Name:  clean(pick(ps.str(0x0042), ps.str(0x0C1A))),
		Email: pick(ps.str(0x5D02), ps.str(0x5D01), ps.str(0x0065), ps.str(0x0C1F)),
	}
	if !strings.Contains(a.Email, "@") {
		if f, err := (&mail.AddressParser{}).Parse(hdr.Get("From")); err == nil {
			a.Email = f.Address
			if a.Name == "" {
				a.Name = f.Name
			}
		}
	}
	return a.tidy()
}

// tidy drops internal Exchange directory names that are not e-mail addresses.
func (a Address) tidy() Address {
	if !strings.Contains(a.Email, "@") {
		if a.Name == "" && !strings.HasPrefix(a.Email, "/") {
			a.Name = a.Email
		}
		a.Email = ""
	}
	if a.Email == "" && strings.Contains(a.Name, "@") && !strings.Contains(a.Name, " ") {
		a.Email = a.Name
	}
	return a
}

// pick prefers the first value that looks like an address, else the first value.
func pick(v ...string) string {
	first := ""
	for _, s := range v {
		if strings.Contains(s, "@") && !strings.HasPrefix(s, "/") {
			return s
		}
		if first == "" {
			first = s
		}
	}
	return first
}

func clean(s string) string { return strings.Trim(s, "'\" ") }

// subject drops the two-character prefix marker Outlook stores.
func subject(s string) string {
	if len(s) > 1 && s[0] == 1 {
		r := []rune(s)
		return string(r[2:])
	}
	return s
}

func codepage(cp int) encoding.Encoding {
	name := ""
	switch {
	case cp >= 1250 && cp <= 1258:
		name = "windows-" + strconv.Itoa(cp)
	case cp >= 28591 && cp <= 28606:
		name = "iso-8859-" + strconv.Itoa(cp-28590)
	default:
		name = map[int]string{65001: "utf-8", 932: "shift_jis", 936: "gbk", 949: "euc-kr", 950: "big5",
			874: "windows-874", 1200: "utf-16le", 20127: "windows-1252", 20866: "koi8-r", 21866: "koi8-u",
			50220: "iso-2022-jp", 50221: "iso-2022-jp", 50222: "iso-2022-jp", 51932: "euc-jp",
			51949: "euc-kr", 51936: "gbk", 52936: "gbk", 54936: "gb18030"}[cp]
	}
	e, _ := htmlindex.Get(name)
	return e
}

func decodeCP(b []byte, cp int) string {
	e := codepage(cp)
	if e == nil {
		e = codepage(1252)
	}
	s, err := e.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(s)
}

func decodeHTML(b []byte, cp int) string {
	b = bytes.TrimRight(b, "\x00")
	e := codepage(cp)
	if e == nil {
		e, _, _ = charset.DetermineEncoding(b[:min(len(b), 1024)], "")
	}
	s, err := e.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return strings.TrimPrefix(string(s), "\ufeff")
}

package mimex

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"net/textproto"
	"path/filepath"
	"strings"
	"time"

	"github.com/jhillyerd/enmime/v2"

	"mailroom/internal/store"
)

type Part struct {
	Name, MIME, CID string
	Data            []byte
}

type Mail struct {
	Header     textproto.MIMEHeader
	RawHeaders string
	Subject    string
	From       store.Person
	To         []store.Person
	Date       time.Time
	HTML, Text string
	MessageID  string
	InReplyTo  string
	Refs       string
	Importance int
	Parts      []Part
}

func people(e *enmime.Envelope, key, typ string) (out []store.Person) {
	l, err := e.AddressList(key)
	if err != nil {
		for _, s := range strings.Split(e.GetHeader(key), ",") {
			if s = strings.TrimSpace(s); s != "" {
				p := store.Person{Name: s, Type: typ}
				if i, j := strings.LastIndexByte(s, '<'), strings.LastIndexByte(s, '>'); i >= 0 && j > i {
					p.Name, p.Email = strings.Trim(s[:i], `" `), s[i+1:j]
				} else if strings.Contains(s, "@") {
					p.Name, p.Email = "", s
				}
				out = append(out, p)
			}
		}
		return
	}
	for _, a := range l {
		out = append(out, store.Person{Name: a.Name, Email: a.Address, Type: typ})
	}
	return
}

// Parse reads a raw message. It is forgiving: damaged mail yields what it can.
func Parse(raw []byte) (*Mail, error) {
	e, err := enmime.ReadEnvelope(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	m := &Mail{Header: textproto.MIMEHeader{}, Subject: e.GetHeader("Subject"), HTML: e.HTML, Text: e.Text,
		MessageID: e.GetHeader("Message-Id"), InReplyTo: e.GetHeader("In-Reply-To"), Refs: e.GetHeader("References"), Importance: 1}
	for _, k := range e.GetHeaderKeys() {
		m.Header[textproto.CanonicalMIMEHeaderKey(k)] = e.GetHeaderValues(k)
	}
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i > 0 {
		m.RawHeaders = string(raw[:i])
	} else if i := bytes.Index(raw, []byte("\n\n")); i > 0 {
		m.RawHeaders = string(raw[:i])
	}
	if f := people(e, "From", ""); len(f) > 0 {
		m.From = f[0]
	}
	m.To = append(append(people(e, "To", "to"), people(e, "Cc", "cc")...), people(e, "Bcc", "bcc")...)
	if t, err := e.Date(); err == nil {
		m.Date = t
	}
	// The time our own server took delivery beats the sender's clock.
	if rc := e.GetHeaderValues("Received"); len(rc) > 0 {
		if i := strings.LastIndexByte(rc[0], ';'); i >= 0 {
			if t, err := mail.ParseDate(strings.TrimSpace(rc[0][i+1:])); err == nil {
				m.Date = t
			}
		}
	}
	if m.Date.IsZero() || m.Date.After(time.Now().Add(48*time.Hour)) {
		m.Date = time.Now()
	}
	p := strings.ToLower(e.GetHeader("X-Priority") + " " + e.GetHeader("Importance"))
	if strings.HasPrefix(p, "1") || strings.HasPrefix(p, "2") || strings.Contains(p, "high") {
		m.Importance = 2
	} else if strings.HasPrefix(p, "5") || strings.Contains(p, "low") {
		m.Importance = 0
	}
	for _, l := range [][]*enmime.Part{e.Attachments, e.Inlines, e.OtherParts} {
		for _, p := range l {
			if len(p.Content) == 0 && p.FileName == "" {
				continue
			}
			name := filepath.Base(strings.ReplaceAll(p.FileName, "\\", "/"))
			if p.FileName == "" {
				name = "attachment"
				if x, _ := mime.ExtensionsByType(p.ContentType); len(x) > 0 {
					name += x[0]
				}
			}
			m.Parts = append(m.Parts, Part{Name: name, MIME: strings.ToLower(p.ContentType), CID: strings.Trim(p.ContentID, "<>"), Data: p.Content})
		}
	}
	return m, nil
}

func (m *Mail) Get(k string) string { return m.Header.Get(k) }

func oneLine(s string) string { return strings.NewReplacer("\r", " ", "\n", " ").Replace(s) }

func addrs(ps []store.Person, typ string) (out []mail.Address) {
	for _, p := range ps {
		if p.Type == typ && p.Email != "" {
			out = append(out, mail.Address{Name: oneLine(p.Name), Address: oneLine(p.Email)})
		}
	}
	return
}

func NewMessageID(from string) string {
	b := make([]byte, 16)
	rand.Read(b)
	host := "mailroom.local"
	if i := strings.LastIndexByte(from, '@'); i >= 0 && i < len(from)-1 {
		host = from[i+1:]
	}
	return "<" + hex.EncodeToString(b) + "@" + host + ">"
}

// WriteInvite renders a calendar message. Calendars want the invitation as one
// of the alternatives of the text, not as an attachment.
func (m *Mail) WriteInvite(w io.Writer, method, ics string) error {
	list := func(typ string) string {
		var out []string
		for _, a := range addrs(m.To, typ) {
			out = append(out, a.String())
		}
		return strings.Join(out, ",\r\n ")
	}
	var b bytes.Buffer
	head := func(k, v string) {
		if v != "" {
			b.WriteString(k + ": " + v + "\r\n")
		}
	}
	head("From", (&mail.Address{Name: oneLine(m.From.Name), Address: oneLine(m.From.Email)}).String())
	head("To", list("to"))
	head("Cc", list("cc"))
	head("Subject", mime.QEncoding.Encode("utf-8", oneLine(m.Subject)))
	head("Date", m.Date.Format(time.RFC1123Z))
	head("Message-Id", oneLine(m.MessageID))
	head("In-Reply-To", oneLine(m.InReplyTo))
	head("References", oneLine(m.Refs))
	head("MIME-Version", "1.0")
	p := multipart.NewWriter(&b)
	head("Content-Type", `multipart/alternative; boundary="`+p.Boundary()+`"`)
	b.WriteString("\r\n")
	text := m.Text
	if text == "" {
		text = Text(m.HTML)
	}
	for _, x := range [][2]string{{"text/plain; charset=utf-8", text}, {"text/html; charset=utf-8", m.HTML}, {"text/calendar; charset=utf-8; method=" + method, ics}} {
		pw, err := p.CreatePart(textproto.MIMEHeader{"Content-Type": {x[0]}, "Content-Transfer-Encoding": {"base64"}})
		if err != nil {
			return err
		}
		for s := base64.StdEncoding.EncodeToString([]byte(x[1])); s != ""; {
			n := min(76, len(s))
			io.WriteString(pw, s[:n]+"\r\n")
			s = s[n:]
		}
	}
	p.Close()
	_, err := w.Write(b.Bytes())
	return err
}

// Write renders a message for sending. Bcc recipients are left out on purpose.
func (m *Mail) Write(w io.Writer, extra map[string]string) error {
	b := enmime.Builder().From(oneLine(m.From.Name), oneLine(m.From.Email)).Subject(oneLine(m.Subject)).Date(m.Date).
		ToAddrs(addrs(m.To, "to")).CCAddrs(addrs(m.To, "cc"))
	if m.MessageID != "" {
		b = b.Header("Message-Id", oneLine(m.MessageID))
	}
	if m.InReplyTo != "" {
		b = b.Header("In-Reply-To", oneLine(m.InReplyTo))
	}
	if m.Refs != "" {
		b = b.Header("References", oneLine(m.Refs))
	}
	if m.Importance == 2 {
		b = b.Header("X-Priority", "1").Header("Importance", "High")
	}
	for k, v := range extra {
		b = b.Header(k, oneLine(v))
	}
	text := m.Text
	if text == "" {
		text = Text(m.HTML)
	}
	b = b.Text([]byte(text))
	if m.HTML != "" {
		b = b.HTML([]byte(m.HTML))
	}
	for _, p := range m.Parts {
		ct := p.MIME
		if ct == "" {
			ct = "application/octet-stream"
		}
		if p.CID != "" {
			b = b.AddInline(p.Data, ct, p.Name, p.CID)
		} else {
			b = b.AddAttachment(p.Data, ct, p.Name)
		}
	}
	// enmime insists on a recipient; a Bcc-only message or an exported draft has none to show.
	if len(addrs(m.To, "to"))+len(addrs(m.To, "cc")) == 0 {
		b = b.Header("To", "undisclosed-recipients:;").BCC("", "undisclosed@mailroom.local")
	}
	if m.From.Email == "" {
		b = b.From(oneLine(m.From.Name), "unknown@mailroom.local")
	}
	if m.Subject == "" {
		b = b.Subject(" ")
	}
	root, err := b.Build()
	if err != nil {
		return err
	}
	return root.Encode(w)
}

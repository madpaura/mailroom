package pst

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func file(name, mime string, b []byte) OutFile {
	return OutFile{Name: name, MIME: mime, Size: int64(len(b)), Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }}
}

// Everything written must come back the same through the reader. Set
// MAILROOM_KEEP_PST to keep the file, to look at it with another program.
func TestWriteThenRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.pst")
	if p := os.Getenv("MAILROOM_KEEP_PST"); p != "" {
		path = p
	}
	w, err := Create(path, "Test")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2019, 3, 4, 5, 6, 7, 0, time.UTC)
	pic := bytes.Repeat([]byte("picture"), 900)
	big := make([]byte, 9<<20) // needs two levels of block lists
	for i := range big {
		big[i] = byte(i * i >> 7)
	}
	var many []Address
	for i := range 700 {
		many = append(many, Address{Name: fmt.Sprintf("Person %d", i), Email: fmt.Sprintf("p%d@example.com", i), Type: i%3 + 1})
	}
	type sent struct {
		path  []string
		m     *Message
		files [][]byte
	}
	msgs := map[string]sent{}
	add := func(path []string, m *Message, files ...OutFile) {
		t.Helper()
		m.Date = day.Add(time.Duration(len(msgs)) * time.Minute)
		if err := w.Add(w.Folder(path), m, files); err != nil {
			t.Fatal(err)
		}
		s := sent{path: path, m: m}
		for _, f := range files {
			r, _ := f.Open()
			b, _ := io.ReadAll(r)
			s.files = append(s.files, b)
		}
		msgs[m.Subject] = s
	}
	inline := file("logo.png", "image/png", pic)
	inline.ContentID, inline.Inline = "logo@1", true
	me := Address{Name: "Zoë Müller", Email: "zoe@example.com"}
	add([]string{"Inbox"}, &Message{Subject: "RE: Grüße 你好 🎉", From: me, To: many[:2], HTML: `<p style="color:red">Hé <img src="cid:logo@1"></p>`, Text: "Hé",
		Read: true, Flagged: true, Replied: true, Importance: 2, MessageID: "<a@x>", InReplyTo: "<b@x>", References: "<b@x> <c@x>", Headers: "From: zoe\r\nX-Test: 1\r\n",
		Categories: []string{"Blue Category", "Kunde ß"}}, inline, file("big.bin", "application/octet-stream", big), file("empty.txt", "text/plain", nil))
	add([]string{"Inbox", "Projects", "Deep"}, &Message{Subject: "plain", From: me, Text: strings.Repeat("Line one\r\nLine two\r\n", 3000), Importance: 1, Forwarded: true}, file("mail.eml", "message/rfc822", []byte("Subject: x\r\n\r\ny")))
	add([]string{"Sent Items"}, &Message{Subject: "many people", From: me, To: many, Text: "x", Importance: 0, Read: true})
	add([]string{"Deleted Items"}, &Message{Subject: "", From: Address{Email: "only@example.com"}, Text: "no subject", Importance: 1})
	add([]string{"Drafts"}, &Message{Subject: "draft", Draft: true, Read: true, HTML: "<b>later</b>", Importance: 1})
	var lots []OutFile
	for i := range 400 { // more than one list of sub-objects
		lots = append(lots, file(fmt.Sprintf("n%03d.txt", i), "text/plain", []byte(fmt.Sprint(i))))
	}
	add([]string{"Archive"}, &Message{Subject: "400 files", From: me, Text: "x", Importance: 1}, lots...)
	bulk := w.Folder([]string{"Bulk"}) // several heap blocks, row blocks and index levels, and more than one region
	const n = 20000
	for i := range n {
		if err := w.Add(bulk, &Message{Subject: fmt.Sprint("bulk ", i), From: me, To: many[:1], Text: strings.Repeat("words ", i%90), Date: day, Importance: 1, Read: i%4 > 0}, nil); err != nil {
			t.Fatal(err)
		}
	}
	w.Folder([]string{"Empty"})
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}

	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	folders, damaged := p.Folders()
	if damaged != 0 {
		t.Error("damaged pages:", damaged)
	}
	seen := 0
	for _, fo := range folders {
		if fo.Path[0] == "Bulk" {
			if len(fo.Messages) != n {
				t.Errorf("bulk has %d messages", len(fo.Messages))
			}
			for i, id := range fo.Messages {
				if m, err := p.Message(id); err != nil || !strings.HasPrefix(m.Subject, "bulk ") || len(m.To) != 1 {
					t.Fatal(i, err, m)
				}
			}
			continue
		}
		for _, id := range fo.Messages {
			m, err := p.Message(id)
			if err != nil {
				t.Fatal(err)
			}
			s, ok := msgs[m.Subject]
			if !ok || !reflect.DeepEqual(s.path, fo.Path) {
				t.Errorf("%q is in %v", m.Subject, fo.Path)
				continue
			}
			seen++
			if len(m.Attach) != len(s.files) {
				t.Errorf("%q has %d files, not %d", m.Subject, len(m.Attach), len(s.files))
			} else {
				for i, a := range m.Attach {
					b, _ := io.ReadAll(a.Open())
					if !bytes.Equal(b, s.files[i]) {
						t.Errorf("%q: file %s differs", m.Subject, a.Name)
					}
				}
			}
			m.Attach, m.Class, m.ConvKey = nil, "", ""
			if !m.Date.Equal(s.m.Date) {
				t.Errorf("%q: date %v", m.Subject, m.Date)
			}
			m.Date = s.m.Date
			sortTo(m.To)
			sortTo(s.m.To)
			if m.From.Name == m.From.Email {
				m.From.Name = ""
			}
			if fmt.Sprintf("%+v", m) != fmt.Sprintf("%+v", s.m) {
				t.Errorf("read back:\n%.1500s\nwrote:\n%.1500s", fmt.Sprintf("%+v", m), fmt.Sprintf("%+v", s.m))
			}
		}
	}
	if seen != len(msgs) {
		t.Errorf("read %d of %d messages", seen, len(msgs))
	}
}

func sortTo(a []Address) {
	for i := range a {
		for k := i; k > 0 && a[k].Email < a[k-1].Email; k-- {
			a[k], a[k-1] = a[k-1], a[k]
		}
	}
}

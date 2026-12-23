package filetext

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFormats(t *testing.T) {
	defer Idle()
	word := "Zebrafish invoice für Müller — Привет"
	doc := []string{word, "Quarterly report", "leftcell", "rightcell", "headerword", "lastparagraph"}
	sheet := []string{word, "Budgetsheet", "1234.50", "98765", "lastrowword", "Item texte 1499 " + strings.Repeat("ü", 20), "Item texte 900 " + strings.Repeat("Привет", 20)}
	show := []string{word, "Slidetitle"}
	for name, want := range map[string][]string{"a.docx": doc, "a.doc": doc, "a.odt": {word, "Quarterly report", "leftcell", "lastparagraph"}, "a.rtf": {word, "lastparagraph"},
		"a.xlsx": sheet, "a.xls": sheet, "a.ods": {word, "Budgetsheet", "lastrowword"},
		"a.pptx": append(show, "speakernote"), "a.ppt": show, "a.odp": show,
		"a.pdf": {"Zebrafish invoice 4711", "secondpage"}} {
		start := time.Now()
		s, err := Read(context.Background(), filepath.Join("testdata", name), name, "")
		if err != nil {
			t.Error(name, err)
		}
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Errorf("%s: %q not found in %.300q", name, w, s)
			}
		}
		t.Log(name, len(s), time.Since(start))
	}
	if s, err := Read(context.Background(), "testdata/locked.pdf", "x.pdf", ""); err != errLocked {
		t.Errorf("locked: %q %v", s, err)
	}
}

func TestText(t *testing.T) {
	for in, want := range map[string]string{"plain  words\r\n\r\nhere": "plain words\nhere", "\xFF\xFEh\x00i\x00": "hi", "caf\xe9 au lait": "café au lait",
		"<html><style>x{}</style><b>bold</b>": "bold", "Subject: Hello\r\nFrom: a@b.c\r\n\r\nbody of it": "body of it", "\x00\x01\x02binary": ""} {
		p := filepath.Join(t.TempDir(), "x")
		os.WriteFile(p, []byte(in), 0o600)
		name := "x.txt"
		if strings.HasPrefix(in, "Subject") {
			name = "x.eml"
		}
		s, err := Read(context.Background(), p, name, "")
		if !strings.Contains(s, want) || (want == "") != (err != nil) {
			t.Errorf("%q: %q %v", in, s, err)
		}
	}
}

// Damaged files may give an error, but must neither hang nor crash.
func TestDamaged(t *testing.T) {
	defer Idle()
	l, _ := filepath.Glob("testdata/*")
	for _, f := range l {
		b, _ := os.ReadFile(f)
		for i := 0; i < 6; i++ {
			c := append([]byte(nil), b...)
			switch {
			case i == 0:
				c = c[:len(c)/2]
			default:
				for j := 512 * i; j < len(c); j += 700 * i {
					c[j] ^= byte(0x55 + i)
				}
			}
			p := filepath.Join(t.TempDir(), "x")
			os.WriteFile(p, c, 0o600)
			ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
			start := time.Now()
			Read(ctx, p, filepath.Base(f), "")
			stop()
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("%s took %v", f, d)
			}
		}
	}
}

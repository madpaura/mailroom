// Package filetext pulls the words out of attachments, so that search can find
// them. It reads PDF, Word, Excel, PowerPoint (old and new formats),
// OpenDocument, RTF, saved mails, web pages and plain text.
//
// Attachments come from strangers. Everything here is limited in time and
// memory, and PDFs are read inside a WebAssembly sandbox without file access.
package filetext

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"mailroom/internal/mimex"
	"mailroom/internal/rtf"
)

const (
	MaxText = 1 << 20   // of one file
	maxFile = 128 << 20 // larger files are not read
	maxTime = 40 * time.Second
)

// ErrKind means that the file is not of a kind that has text.
var ErrKind = errors.New("no text in this kind of file")

var errLocked = errors.New("protected with a password")

// Wanted says whether a file is worth opening, by its name and type.
func Wanted(name, mime string) bool {
	switch ext(name) {
	case "jpg", "jpeg", "png", "gif", "bmp", "tif", "tiff", "heic", "webp", "svg", "ico", "mp3", "mp4", "m4a", "mov", "avi", "wav", "wmv", "mkv",
		"exe", "dll", "msi", "iso", "rar", "7z", "gz", "tgz", "bz2", "xz", "dwg", "psd", "ai", "wmf", "emf", "emz", "wmz", "ttf", "otf", "bin", "p7s", "p7m", "sig", "asc":
		return false
	}
	for _, p := range []string{"image/", "audio/", "video/", "font/"} {
		if strings.HasPrefix(strings.ToLower(mime), p) {
			return false
		}
	}
	return true
}

func ext(name string) string { return strings.ToLower(strings.TrimPrefix(path.Ext(name), ".")) }

// Read returns the text of the file at p. The content decides how it is read;
// the name only helps with plain text.
func Read(ctx context.Context, p, name, mime string) (text string, err error) {
	ctx, stop := context.WithTimeout(ctx, maxTime)
	defer stop()
	defer func() {
		if r := recover(); r != nil { // a damaged file must not take the program down
			err = fmt.Errorf("damaged file: %v", r)
		}
		text = tidy(text)
	}()
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	if st.Size() > maxFile {
		return "", errors.New("too large")
	}
	head := make([]byte, 1024)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	all := func(max int64) []byte {
		b, _ := io.ReadAll(io.NewSectionReader(f, 0, max))
		return b
	}
	switch {
	case bytes.Contains(head, []byte("%PDF-")):
		return readPDF(ctx, all(maxFile))
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		z, err := zip.NewReader(f, st.Size())
		if err != nil {
			return "", err
		}
		return readZip(ctx, z)
	case bytes.HasPrefix(head, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")):
		return readOLE(f)
	case bytes.HasPrefix(head, []byte(`{\rtf`)):
		h, plain := rtf.ToHTML(all(16 << 20))
		if plain == "" {
			plain = mimex.Text(h)
		}
		return plain, nil
	}
	e := ext(name)
	if e == "eml" || mime == "message/rfc822" {
		m, err := mimex.Parse(all(32 << 20))
		if err != nil {
			return "", err
		}
		t := m.Text
		if strings.TrimSpace(t) == "" {
			t = mimex.Text(m.HTML)
		}
		out := []string{m.Subject, m.From.Name + " " + m.From.Email}
		for _, x := range m.Parts {
			out = append(out, x.Name)
		}
		return strings.Join(append(out, t), "\n"), nil
	}
	t, ok := plainText(all(8 << 20))
	if !ok {
		return "", ErrKind
	}
	low := strings.ToLower(t[:min(len(t), 1024)])
	if e == "html" || e == "htm" || strings.Contains(low, "<html") || strings.Contains(low, "<!doctype html") {
		t = mimex.Text(t)
	}
	return t, nil
}

// plainText decodes text in any of the usual encodings; ok is false for
// anything that looks like binary data.
func plainText(b []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(b, []byte("\xFF\xFE")):
		return utf16le(b[2:]), true
	case bytes.HasPrefix(b, []byte("\xFE\xFF")):
		b = append([]byte(nil), b[2:]...)
		for i := 0; i+1 < len(b); i += 2 {
			b[i], b[i+1] = b[i+1], b[i]
		}
		return utf16le(b), true
	}
	odd := 0
	probe := b[:min(len(b), 4096)]
	for _, c := range probe {
		if c == 0 {
			return "", false
		}
		if c < 32 && c != '\n' && c != '\r' && c != '\t' && c != '\f' {
			odd++
		}
	}
	if odd > len(probe)/50 {
		return "", false
	}
	if utf8.Valid(b) || !bytes.ContainsFunc(probe, func(r rune) bool { return r == utf8.RuneError }) {
		return strings.ToValidUTF8(string(b), ""), true
	}
	return ansi(b), true
}

func utf16le(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

func ansi(b []byte) string {
	s, _ := charmap.Windows1252.NewDecoder().Bytes(b)
	return string(s)
}

// tidy removes control characters and repeated blanks and limits the length.
func tidy(s string) string {
	var b strings.Builder
	last := '\n'
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\f' || r == '\v':
			r = '\n'
		case r == '\u00ad' || r == '\u200b' || r == utf8.RuneError || r == 0xFFFE || r == 2: // soft hyphens
			continue
		case unicode.IsSpace(r) || unicode.IsControl(r):
			r = ' '
		}
		if (r == ' ' || r == '\n') && (last == ' ' || last == '\n') {
			continue
		}
		last = r
		b.WriteRune(r)
		if b.Len() >= MaxText {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

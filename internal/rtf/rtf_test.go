package rtf

import (
	"strings"
	"testing"
)

func TestEncapsulatedHTML(t *testing.T) {
	src := `{\rtf1\ansi\ansicpg1252\fromhtml1 \deff0{\fonttbl{\f0\fswiss Arial;}{\f1\fnil\fcharset204 Arial;}}
{\*\htmltag19 <html>}{\*\htmltag64 <p>}\htmlrtf {\htmlrtf0 caf\'e9 \f1 \'cf\f0  a \{b\} &c{\*\htmltag84 <b>}\htmlrtf {\b\htmlrtf0 bold \u8364?\htmlrtf }\htmlrtf0{\*\htmltag92 </b>}\htmlrtf\par}\htmlrtf0{\*\htmltag72 </p>}{\*\htmltag27 </html>}}`
	h, p := ToHTML([]byte(src))
	want := `<html><p>café П a {b} &amp;c<b>bold €</b></p></html>`
	if p != "" || strings.NewReplacer("\r", "", "\n", "").Replace(h) != want {
		t.Fatalf("got %q", h)
	}
}

func TestNativeRichText(t *testing.T) {
	src := `{\rtf1\ansi\deff0{\fonttbl{\f0 Calibri;}{\f1 Courier New;}}{\colortbl;\red255\green0\blue0;}\pard\qc\b\cf1 Title\b0\cf0\par
\pard see {\field{\*\fldinst{HYPERLINK "https://example.com/a"}}{\fldrslt{\ul link}}} <x>\par\trowd\pard\intbl A\cell B\cell\row\pard end\par}`
	h, _ := ToHTML([]byte(src))
	for _, w := range []string{"text-align:center", "color:#ff0000", "<b>", `<a href="https://example.com/a">`, "</a>", "&lt;x&gt;", "<tr><td", "</table>", "end"} {
		if !strings.Contains(h, w) {
			t.Errorf("missing %q in %s", w, h)
		}
	}
	if strings.Contains(h, "HYPERLINK") {
		t.Error("field code leaked")
	}
}

func TestPlainWrapped(t *testing.T) {
	h, p := ToHTML([]byte(`{\rtf1\ansi\fromtext \deff0{\fonttbl{\f0 Arial;}}\pard hello\par world\par}`))
	if h != "" || p != "hello\r\nworld\r\n" {
		t.Fatalf("%q %q", h, p)
	}
}

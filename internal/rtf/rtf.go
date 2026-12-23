// Package rtf turns the compressed rich text Outlook stores in PST files into
// HTML. Mail that began life as HTML is recovered verbatim ([MS-OXRTFEX]);
// native rich text is converted, keeping fonts, colours, tables and pictures.
package rtf

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"unicode/utf16"

	"golang.org/x/text/encoding/htmlindex"
)

const prebuf = "{\\rtf1\\ansi\\mac\\deff0\\deftab720{\\fonttbl;}{\\f0\\fnil \\froman \\fswiss \\fmodern \\fscript \\fdecor MS Sans SerifSymbolArialTimes New RomanCourier{\\colortbl\\red0\\green0\\blue0\r\n\\par \\pard\\plain\\f0\\fs20\\b\\i\\u\\tab\\tx"

// Decompress undoes the LZFu packing of PR_RTF_COMPRESSED ([MS-OXRTFCP]).
func Decompress(b []byte) ([]byte, error) {
	if len(b) < 16 {
		return nil, errors.New("rtf: too short")
	}
	raw := int(binary.LittleEndian.Uint32(b[4:]))
	magic := binary.LittleEndian.Uint32(b[8:])
	in := b[16:]
	if magic == 0x414C454D { // "MELA": stored
		return in[:min(raw, len(in))], nil
	}
	if magic != 0x75465A4C {
		return nil, errors.New("rtf: unknown compression")
	}
	var dict [4096]byte
	w := copy(dict[:], prebuf)
	out := make([]byte, 0, min(raw, 64<<20))
	put := func(c byte) { out = append(out, c); dict[w] = c; w = (w + 1) & 4095 }
	for i := 0; i < len(in) && len(out) < raw; {
		ctl := in[i]
		i++
		for bit := 0; bit < 8 && len(out) < raw; bit++ {
			if ctl>>bit&1 == 0 {
				if i >= len(in) {
					return out, nil
				}
				put(in[i])
				i++
				continue
			}
			if i+1 >= len(in) {
				return out, nil
			}
			ref := int(in[i])<<8 | int(in[i+1])
			i += 2
			off, n := ref>>4, ref&15+2
			if off == w {
				return out, nil
			}
			for ; n > 0; n-- {
				put(dict[off])
				off = (off + 1) & 4095
			}
		}
	}
	return out, nil
}

type token struct {
	kind byte // '{' '}' 'c'ontrol 't'ext 'x' hex byte, 'b'inary
	word string
	arg  int
	has  bool
	text []byte
}

type lexer struct {
	b []byte
	i int
}

func alpha(c byte) bool { return c|32 >= 'a' && c|32 <= 'z' }

func (l *lexer) next() (t token, ok bool) {
	for l.i < len(l.b) {
		c := l.b[l.i]
		switch c {
		case '{', '}':
			l.i++
			return token{kind: c}, true
		case '\r', '\n', 0:
			l.i++
			continue
		case '\\':
			l.i++
			if l.i >= len(l.b) {
				return t, false
			}
			c = l.b[l.i]
			if !alpha(c) {
				l.i++
				switch c {
				case '\'':
					if l.i+2 <= len(l.b) {
						v, err := strconv.ParseUint(string(l.b[l.i:l.i+2]), 16, 8)
						l.i += 2
						if err == nil {
							return token{kind: 'x', arg: int(v)}, true
						}
					}
					continue
				case '\r', '\n':
					return token{kind: 'c', word: "par"}, true
				case '~':
					return token{kind: 'c', word: "~"}, true
				case '*':
					return token{kind: 'c', word: "*"}, true
				case '_':
					return token{kind: 't', text: []byte("-")}, true
				case '-':
					continue
				case '{', '}', '\\':
					return token{kind: 't', text: []byte{c}}, true
				}
				continue
			}
			s := l.i
			for l.i < len(l.b) && alpha(l.b[l.i]) {
				l.i++
			}
			t = token{kind: 'c', word: string(l.b[s:l.i])}
			s = l.i
			if l.i < len(l.b) && l.b[l.i] == '-' {
				l.i++
			}
			for l.i < len(l.b) && l.b[l.i] >= '0' && l.b[l.i] <= '9' {
				l.i++
			}
			if l.i > s {
				v, err := strconv.Atoi(string(l.b[s:l.i]))
				if err == nil {
					t.arg, t.has = v, true
				}
			}
			if l.i < len(l.b) && l.b[l.i] == ' ' {
				l.i++
			}
			if t.word == "bin" && t.arg > 0 {
				n := min(t.arg, len(l.b)-l.i)
				t = token{kind: 'b', text: l.b[l.i : l.i+n]}
				l.i += n
			}
			return t, true
		default:
			s := l.i
			for l.i < len(l.b) && strings.IndexByte("{}\\\r\n\x00", l.b[l.i]) < 0 {
				l.i++
			}
			return token{kind: 't', text: l.b[s:l.i]}, true
		}
	}
	return t, false
}

type char struct {
	b, i, u, s, sup, sub bool
	font, size           int
	fg, bg               int
}

type state struct {
	char
	uc      int
	skip    bool // ignorable destination
	htmltag bool
	htmlrtf bool
	dest    string
}

type font struct {
	name string
	cp   int
}

type para struct {
	align         string
	left, first   int
	before, after int
	table         bool
}

type conv struct {
	fonts  map[int]font
	colors []string
	defCP  int
	defF   int

	pending []byte // 8-bit text waiting for a code page
	pendCP  int
	hi      uint16 // first half of a surrogate pair

	encap bool // came from HTML
	plain bool // came from plain text
	out   strings.Builder

	run     strings.Builder // current run text
	runFmt  char
	line    strings.Builder // current paragraph
	p       para
	cell    strings.Builder
	row     []string
	inTable bool

	inst strings.Builder // field instruction
	link []string
}

func charsetCP(n int) int {
	return map[int]int{0: 1252, 77: 10000, 128: 932, 129: 949, 134: 936, 136: 950, 161: 1253, 162: 1254,
		163: 1258, 177: 1255, 178: 1256, 186: 1257, 204: 1251, 222: 874, 238: 1250}[n]
}

func decode(b []byte, cp int) string {
	name := "windows-" + strconv.Itoa(cp)
	switch cp {
	case 65001:
		name = "utf-8"
	case 932:
		name = "shift_jis"
	case 936:
		name = "gbk"
	case 949:
		name = "euc-kr"
	case 950:
		name = "big5"
	case 10000:
		name = "macintosh"
	}
	e, err := htmlindex.Get(name)
	if err != nil {
		e, _ = htmlindex.Get("windows-1252")
	}
	s, err := e.NewDecoder().Bytes(b)
	if err != nil {
		return string(b)
	}
	return string(s)
}

var words = map[string]string{"tab": "\t", "bullet": "•", "lquote": "‘", "rquote": "’", "ldblquote": "“",
	"rdblquote": "”", "endash": "–", "emdash": "—", "emspace": "\u2003", "enspace": "\u2002", "~": "\u00a0"}

// ToHTML converts a document. Exactly one of the results is set: plain when
// the RTF only wraps a plain-text message, htm otherwise.
func ToHTML(doc []byte) (htm, plain string) {
	c := &conv{fonts: map[int]font{}, defCP: 1252}
	head := string(doc[:min(len(doc), 600)])
	c.encap = strings.Contains(head, "\\fromhtml")
	c.plain = !c.encap && strings.Contains(head, "\\fromtext")
	l := &lexer{b: doc}
	st := state{uc: 1}
	st.size = 24
	var stack []state
	skipChars, star, first := 0, false, false
	fontID := 0
	var fname strings.Builder
	rgb := [3]int{}
	var pict strings.Builder
	var pictBin []byte
	pictMIME, pw, ph := "", 0, 0

	for {
		t, ok := l.next()
		if !ok {
			break
		}
		isFirst := first
		first = false
		switch t.kind {
		case '{':
			c.flushBytes(&st)
			stack = append(stack, st)
			first, skipChars, star = true, 0, false
			continue
		case '}':
			c.flushBytes(&st)
			skipChars = 0
			old := st
			if len(stack) == 0 {
				continue
			}
			st = stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if old.dest == "pict" && st.dest != "pict" && !old.skip && pictMIME != "" {
				data := pictBin
				if data == nil {
					data, _ = hex.DecodeString(pict.String())
				}
				if len(data) > 0 {
					c.endRun()
					sz := ""
					if pw > 0 && ph > 0 {
						sz = fmt.Sprintf(` width="%d" height="%d"`, pw/15, ph/15)
					}
					fmt.Fprintf(&c.line, `<img src="data:%s;base64,%s"%s>`, pictMIME, base64.StdEncoding.EncodeToString(data), sz)
				}
			}
			if old.dest == "fldinst" && st.dest != "fldinst" {
				c.openLink()
			}
			if old.dest == "field" && st.dest != "field" {
				c.closeLink()
			}
			continue
		case 'b':
			if st.dest == "pict" {
				pictBin = append([]byte(nil), t.text...)
			}
			continue
		case 'x':
			if skipChars > 0 {
				skipChars--
				continue
			}
			t.text = []byte{byte(t.arg)}
			fallthrough
		case 't':
			b := t.text
			if skipChars > 0 {
				n := min(skipChars, len(b))
				b, skipChars = b[n:], skipChars-n
			}
			if st.skip || len(b) == 0 {
				continue
			}
			switch st.dest {
			case "fonttbl":
				for _, ch := range b {
					if ch == ';' {
						f := c.fonts[fontID]
						f.name = strings.TrimSpace(decode([]byte(fname.String()), 1252))
						c.fonts[fontID] = f
						fname.Reset()
					} else {
						fname.WriteByte(ch)
					}
				}
			case "colortbl":
				if strings.IndexByte(string(b), ';') >= 0 {
					c.colors = append(c.colors, fmt.Sprintf("#%02x%02x%02x", rgb[0]&255, rgb[1]&255, rgb[2]&255))
					rgb = [3]int{}
				}
			case "pict":
				pict.WriteString(strings.ReplaceAll(string(b), " ", ""))
			case "fldinst":
				c.inst.Write(b)
			default:
				c.bytes(b, &st)
			}
			continue
		}

		// Control words.
		w, on := t.word, !t.has || t.arg != 0
		if w == "*" {
			star = true
			first = true
			continue
		}
		ignorable := star && isFirst
		star = false
		if skipChars > 0 && w != "u" {
			skipChars--
			continue
		}
		c.flushBytes(&st)
		if s, ok := words[w]; ok {
			if !st.skip && st.dest != "fldinst" {
				c.text(s, &st)
			}
			continue
		}
		if ignorable {
			switch w {
			case "htmltag":
				if c.encap {
					st.htmltag, st.dest = true, "htmltag"
				} else {
					st.skip = true
				}
				continue
			case "fldinst", "shppict":
			case "mhtmltag":
				st.skip = true
				continue
			default:
				st.skip = true
				continue
			}
		}
		switch w {
		case "ansicpg":
			if t.arg > 0 {
				c.defCP = t.arg
			}
		case "deff":
			c.defF, st.font = t.arg, t.arg
		case "fonttbl", "colortbl":
			st.dest = w
		case "stylesheet", "info", "header", "footer", "headerl", "headerr", "headerf", "footerl", "footerr",
			"footerf", "nonshppict", "objdata", "listtable", "listoverridetable", "revtbl", "xmlnstbl", "themedata", "datastore", "template":
			st.skip = true
		case "red":
			rgb[0] = t.arg
		case "green":
			rgb[1] = t.arg
		case "blue":
			rgb[2] = t.arg
		case "fcharset":
			f := c.fonts[fontID]
			f.cp = charsetCP(t.arg)
			c.fonts[fontID] = f
		case "f":
			if st.dest == "fonttbl" {
				fontID = t.arg
				fname.Reset()
			} else {
				st.font = t.arg
			}
		case "field":
			st.dest = "field"
			c.inst.Reset()
		case "fldinst":
			st.dest = w
		case "fldrslt":
			st.dest = w
		case "pict":
			st.dest = w
			pict.Reset()
			pictBin, pictMIME, pw, ph = nil, "", 0, 0
		case "pngblip":
			pictMIME = "image/png"
		case "jpegblip":
			pictMIME = "image/jpeg"
		case "picwgoal":
			pw = t.arg
		case "pichgoal":
			ph = t.arg
		case "htmlrtf":
			st.htmlrtf = on
		case "uc":
			st.uc = t.arg
		case "u":
			if !st.skip && st.dest != "fldinst" {
				c.unicode(uint16(int16(t.arg)), &st)
			}
			skipChars = st.uc
		case "par", "sect":
			if !st.skip {
				c.par(&st, true)
			}
		case "line":
			if c.encap || c.plain {
				c.text("\r\n", &st)
			} else if !st.skip {
				c.endRun()
				c.line.WriteString("<br>")
			}
		case "plain":
			st.char = char{font: c.defF, size: 24}
		case "b":
			st.b = on
		case "i":
			st.i = on
		case "ul", "uldb", "ulw", "uld", "ulth":
			st.u = on
		case "ulnone":
			st.u = false
		case "strike", "striked":
			st.s = on
		case "super":
			st.sup, st.sub = on, false
		case "sub":
			st.sub, st.sup = on, false
		case "nosupersub":
			st.sub, st.sup = false, false
		case "fs":
			st.size = t.arg
		case "cf":
			st.fg = t.arg
		case "highlight", "cb", "chcbpat":
			st.bg = t.arg
		case "pard":
			c.p = para{}
		case "intbl":
			c.p.table = true
		case "ql":
			c.p.align = ""
		case "qc":
			c.p.align = "center"
		case "qr":
			c.p.align = "right"
		case "qj":
			c.p.align = "justify"
		case "li":
			c.p.left = t.arg
		case "fi":
			c.p.first = t.arg
		case "sb":
			c.p.before = t.arg
		case "sa":
			c.p.after = t.arg
		case "cell":
			if !st.skip && !c.encap && !c.plain {
				c.p.table = true
				c.par(&st, false)
				c.row = append(c.row, c.cell.String())
				c.cell.Reset()
			}
		case "row":
			if !st.skip && !c.encap && !c.plain {
				c.endRow()
			}
		}
	}
	c.flushBytes(&st)
	if c.encap {
		return c.out.String(), ""
	}
	if c.plain {
		return "", c.out.String()
	}
	if c.line.Len() > 0 || c.run.Len() > 0 {
		c.par(&st, true)
	}
	c.closeTable()
	return `<html><body style="font-family:Calibri,Arial,sans-serif;font-size:11pt">` + c.out.String() + "</body></html>", ""
}

func (c *conv) bytes(b []byte, st *state) {
	cp := c.defCP
	if !st.htmltag {
		if f, ok := c.fonts[st.font]; ok && f.cp != 0 {
			cp = f.cp
		}
	}
	if cp != c.pendCP {
		c.flushBytes(st)
		c.pendCP = cp
	}
	c.pending = append(c.pending, b...)
}

func (c *conv) flushBytes(st *state) {
	if len(c.pending) == 0 {
		return
	}
	s := decode(c.pending, c.pendCP)
	c.pending = c.pending[:0]
	c.text(s, st)
}

func (c *conv) unicode(u uint16, st *state) {
	if utf16.IsSurrogate(rune(u)) {
		if c.hi == 0 {
			c.hi = u
			return
		}
		r := utf16.DecodeRune(rune(c.hi), rune(u))
		c.hi = 0
		c.text(string(r), st)
		return
	}
	c.hi = 0
	c.text(string(rune(u)), st)
}

func (c *conv) text(s string, st *state) {
	if st.skip {
		return
	}
	switch st.dest {
	case "fonttbl", "colortbl", "pict", "fldinst":
		return
	}
	if c.encap {
		if st.htmltag {
			c.out.WriteString(s)
		} else if !st.htmlrtf {
			c.out.WriteString(html.EscapeString(s))
		}
		return
	}
	if c.plain {
		c.out.WriteString(s)
		return
	}
	if st.char != c.runFmt {
		c.endRun()
		c.runFmt = st.char
	}
	c.run.WriteString(s)
}

func (c *conv) color(i int) string {
	if i > 0 && i < len(c.colors) {
		return c.colors[i]
	}
	return ""
}

func (c *conv) endRun() {
	if c.run.Len() == 0 {
		return
	}
	s := html.EscapeString(c.run.String())
	s = strings.ReplaceAll(s, "  ", "&nbsp; ")
	s = strings.ReplaceAll(s, "\t", "&emsp;&emsp;")
	c.run.Reset()
	f := c.runFmt
	var css []string
	if fo := c.fonts[f.font].name; fo != "" {
		css = append(css, "font-family:'"+strings.Map(func(r rune) rune {
			if strings.ContainsRune(`'"<>;{}&\`, r) {
				return -1
			}
			return r
		}, fo)+"'")
	}
	if f.size > 0 {
		css = append(css, "font-size:"+strconv.FormatFloat(float64(f.size)/2, 'f', -1, 64)+"pt")
	}
	if v := c.color(f.fg); v != "" && v != "#000000" {
		css = append(css, "color:"+v)
	}
	if v := c.color(f.bg); v != "" {
		css = append(css, "background-color:"+v)
	}
	s = `<span style="` + strings.Join(css, ";") + `">` + s + "</span>"
	for _, t := range []struct {
		on  bool
		tag string
	}{{f.b, "b"}, {f.i, "i"}, {f.u, "u"}, {f.s, "s"}, {f.sup, "sup"}, {f.sub, "sub"}} {
		if t.on {
			s = "<" + t.tag + ">" + s + "</" + t.tag + ">"
		}
	}
	c.line.WriteString(s)
}

func (c *conv) par(st *state, explicit bool) {
	if c.encap {
		if !st.htmlrtf {
			c.out.WriteString("\r\n")
		}
		return
	}
	if c.plain {
		c.out.WriteString("\r\n")
		return
	}
	c.endRun()
	s := c.line.String()
	c.line.Reset()
	if s == "" {
		if !explicit {
			return
		}
		s = "&nbsp;"
	}
	css := fmt.Sprintf("margin:%dpt 0 %dpt %dpt", c.p.before/20, c.p.after/20, max(0, c.p.left/20))
	if c.p.first != 0 {
		css += fmt.Sprintf(";text-indent:%dpt", c.p.first/20)
	}
	if c.p.align != "" {
		css += ";text-align:" + c.p.align
	}
	s = `<p style="` + css + `">` + s + "</p>\n"
	if c.p.table {
		c.cell.WriteString(s)
		return
	}
	c.closeTable()
	c.out.WriteString(s)
}

func (c *conv) endRow() {
	if !c.inTable {
		c.inTable = true
		c.out.WriteString(`<table style="border-collapse:collapse" cellpadding="4">`)
	}
	c.out.WriteString("<tr>")
	for _, d := range c.row {
		c.out.WriteString(`<td style="border:1px solid #bbb;vertical-align:top">` + d + "</td>")
	}
	c.out.WriteString("</tr>\n")
	c.row = nil
}

func (c *conv) closeTable() {
	if len(c.row) > 0 {
		c.endRow()
	}
	if c.inTable {
		c.inTable = false
		c.out.WriteString("</table>\n")
	}
}

func (c *conv) openLink() {
	f := strings.Fields(strings.TrimSpace(c.inst.String()))
	c.inst.Reset()
	c.endRun()
	if len(f) > 1 && strings.EqualFold(f[0], "HYPERLINK") {
		u := strings.Trim(f[1], `"`)
		if l := strings.ToLower(u); strings.HasPrefix(l, "http") || strings.HasPrefix(l, "mailto:") {
			c.line.WriteString(`<a href="` + html.EscapeString(u) + `">`)
			c.link = append(c.link, "</a>")
			return
		}
	}
	c.link = append(c.link, "")
}

func (c *conv) closeLink() {
	c.endRun()
	if n := len(c.link); n > 0 {
		c.line.WriteString(c.link[n-1])
		c.link = c.link[:n-1]
	}
}

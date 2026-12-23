// Package mimex converts between raw internet mail, HTML and plain text.
package mimex

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var dropWithContent = map[atom.Atom]bool{atom.Script: true, atom.Title: true, atom.Applet: true, atom.Object: true, atom.Iframe: true, atom.Noframes: true, atom.Template: true}
var dropTag = map[atom.Atom]bool{atom.Base: true, atom.Link: true, atom.Meta: true, atom.Embed: true, atom.Frame: true, atom.Frameset: true, atom.Form: true, atom.Noscript: true}

var cidRef = regexp.MustCompile(`(?i)cid:([^"'\s)>&]+)`)
var remoteCSS = regexp.MustCompile(`(?i)url\(\s*["']?\s*(https?:)?//`)

func badURL(v string) bool {
	v = strings.ToLower(strings.Map(func(r rune) rune {
		if r <= ' ' {
			return -1
		}
		return r
	}, v))
	return strings.HasPrefix(v, "javascript:") || strings.HasPrefix(v, "vbscript:") || (strings.HasPrefix(v, "data:") && !strings.HasPrefix(v, "data:image/"))
}

func isRemote(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return strings.HasPrefix(v, "http://") || strings.HasPrefix(v, "https://") || strings.HasPrefix(v, "//")
}

// Clean removes anything active from a message but leaves its markup and
// styles untouched, so it renders as its author intended. Pictures embedded in
// the message are pointed at resolve(cid). remote counts the pictures that
// would be fetched from the internet; the page's security policy, not this
// function, is what blocks them.
func Clean(src string, resolve func(cid string) string) (out string, remote int) {
	z := html.NewTokenizer(strings.NewReader(src))
	z.SetMaxBuf(0)
	var b strings.Builder
	b.Grow(len(src))
	var skip atom.Atom
	depth := 0
	inStyle := false
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if skip != 0 {
			if tt == html.StartTagToken || tt == html.EndTagToken {
				n, _ := z.TagName()
				if atom.Lookup(n) == skip {
					if tt == html.StartTagToken {
						depth++
					} else if depth--; depth == 0 {
						skip = 0
					}
				}
			}
			continue
		}
		switch tt {
		case html.CommentToken:
		case html.TextToken:
			raw := z.Raw()
			if inStyle {
				remote += len(remoteCSS.FindAllIndex(raw, -1))
			}
			b.Write(raw)
		case html.DoctypeToken:
			b.Write(z.Raw())
		case html.EndTagToken:
			raw := string(z.Raw())
			n, _ := z.TagName()
			a := atom.Lookup(n)
			if a == atom.Style {
				inStyle = false
			}
			if !dropTag[a] && !dropWithContent[a] {
				b.WriteString(raw)
			}
		default:
			t := z.Token()
			if dropWithContent[t.DataAtom] {
				if tt == html.StartTagToken {
					skip, depth = t.DataAtom, 1
				}
				continue
			}
			if dropTag[t.DataAtom] {
				continue
			}
			if t.DataAtom == atom.Style {
				inStyle = tt == html.StartTagToken
			}
			keep := t.Attr[:0]
			for _, at := range t.Attr {
				k := strings.ToLower(at.Key)
				if strings.HasPrefix(k, "on") || k == "srcdoc" || k == "autofocus" || k == "ping" || k == "target" {
					continue
				}
				switch k {
				case "href", "action", "formaction", "xlink:href":
					if badURL(at.Val) {
						continue
					}
				case "src", "background", "srcset", "poster":
					if badURL(at.Val) {
						continue
					}
					if isRemote(at.Val) {
						remote++
					}
				case "style":
					remote += len(remoteCSS.FindAllStringIndex(at.Val, -1))
				}
				keep = append(keep, at)
			}
			t.Attr = keep
			b.WriteString(t.String())
		}
	}
	out = b.String()
	if resolve != nil {
		out = cidRef.ReplaceAllStringFunc(out, func(m string) string {
			if u := resolve(m[4:]); u != "" {
				return u
			}
			return m
		})
	}
	return out, remote
}

var blocks = map[atom.Atom]bool{atom.P: true, atom.Div: true, atom.Br: true, atom.Tr: true, atom.Li: true, atom.Table: true, atom.Ul: true, atom.Ol: true,
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true, atom.Blockquote: true, atom.Pre: true, atom.Hr: true}

// Text extracts readable text from HTML, for search, previews and the plain
// part of outgoing mail.
func Text(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b bytes.Buffer
	skip := 0
	space, lines := false, 0
	nl := func() {
		if b.Len() > 0 && lines < 2 {
			b.WriteByte('\n')
			lines++
		}
		space = false
	}
	for {
		switch tt := z.Next(); tt {
		case html.ErrorToken:
			return strings.TrimSpace(b.String())
		case html.TextToken:
			if skip > 0 {
				continue
			}
			for _, r := range html.UnescapeString(string(z.Raw())) {
				if r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == '\u00a0' {
					space = true
					continue
				}
				if space && lines == 0 && b.Len() > 0 {
					b.WriteByte(' ')
				}
				space, lines = false, 0
				b.WriteRune(r)
			}
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			n, _ := z.TagName()
			a := atom.Lookup(n)
			if a == atom.Script || a == atom.Style || a == atom.Title {
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
				continue
			}
			if blocks[a] && (tt != html.EndTagToken || a != atom.Br) {
				if a == atom.Br || lines == 0 {
					nl()
				}
			} else if a == atom.Td || a == atom.Th {
				space = true
			}
		}
	}
}

var linkRe = regexp.MustCompile(`(?i)\b(https?://[^\s<>"]+|www\.[^\s<>"]+|[\w.+-]+@[\w-]+\.[\w.-]*\w)`)

// FromText renders a plain-text message as HTML, with links and shaded quotes.
func FromText(s string) string {
	var b strings.Builder
	b.WriteString(`<div style="white-space:pre-wrap;font-family:Calibri,Carlito,'Segoe UI',Arial,sans-serif;font-size:11pt">`)
	depth := 0
	for _, line := range strings.Split(strings.ReplaceAll(strings.TrimRight(s, "\r\n "), "\r\n", "\n"), "\n") {
		d := 0
		for strings.HasPrefix(line, ">") {
			d++
			line = strings.TrimPrefix(line[1:], " ")
		}
		for ; depth < d; depth++ {
			b.WriteString(`<blockquote style="margin:0 0 0 4px;padding-left:10px;border-left:2px solid #c5cad3;color:#555">`)
		}
		for ; depth > d; depth-- {
			b.WriteString(`</blockquote>`)
		}
		last := 0
		for _, m := range linkRe.FindAllStringIndex(line, -1) {
			u := strings.TrimRight(line[m[0]:m[1]], ".,;:!?)]'")
			b.WriteString(html.EscapeString(line[last:m[0]]))
			href := u
			if !strings.HasPrefix(strings.ToLower(u), "http") {
				if strings.HasPrefix(strings.ToLower(u), "www.") {
					href = "http://" + u
				} else {
					href = "mailto:" + u
				}
			}
			b.WriteString(`<a href="` + html.EscapeString(href) + `">` + html.EscapeString(u) + `</a>`)
			last = m[0] + len(u)
		}
		b.WriteString(html.EscapeString(line[last:]) + "\n")
	}
	for ; depth > 0; depth-- {
		b.WriteString("</blockquote>")
	}
	b.WriteString("</div>")
	return b.String()
}

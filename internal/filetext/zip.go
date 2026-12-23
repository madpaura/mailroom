package filetext

import (
	"archive/zip"
	"context"
	"encoding/xml"
	"io"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html/charset"
)

const maxXML = 256 << 20 // unpacked, over all parts of one file

// readZip handles the zip based office formats. For any other zip file the
// names of the files inside are what can be searched.
func readZip(ctx context.Context, z *zip.Reader) (string, error) {
	var parts []*zip.File
	var names strings.Builder
	office := false
	for _, f := range z.File {
		n := f.Name
		if len(n) > 0 && names.Len() < MaxText {
			names.WriteString(n + "\n")
		}
		if n == "[Content_Types].xml" || n == "mimetype" {
			office = true
		}
		if partOrder(n) > 0 {
			parts = append(parts, f)
		}
	}
	if !office {
		return names.String(), nil
	}
	if len(parts) == 0 {
		return "", ErrKind
	}
	sort.SliceStable(parts, func(i, j int) bool {
		a, b := parts[i].Name, parts[j].Name
		if x, y := partOrder(a), partOrder(b); x != y {
			return x < y
		}
		return len(a) < len(b) || len(a) == len(b) && a < b // slide2 before slide10
	})
	var out strings.Builder
	left := int64(maxXML)
	for _, f := range parts {
		if out.Len() >= MaxText || left <= 0 {
			break
		}
		r, err := f.Open()
		if err != nil {
			return out.String(), err
		}
		lr := &io.LimitedReader{R: r, N: left}
		err = xmlText(ctx, lr, f.Name, &out)
		r.Close()
		left = lr.N
		if ctx.Err() != nil {
			return out.String(), ctx.Err()
		}
		if err != nil && out.Len() == 0 {
			return "", err
		}
		out.WriteByte('\n')
	}
	return out.String(), nil
}

// partOrder ranks the parts that hold text; 0 means the part has none.
func partOrder(n string) int {
	in := func(p string) bool { return strings.HasPrefix(n, p) && strings.HasSuffix(n, ".xml") }
	switch {
	case n == "content.xml", in("word/document"), in("ppt/slides/slide"), n == "xl/workbook.xml":
		return 1
	case in("word/header"), in("word/footer"), in("word/footnotes"), in("word/endnotes"), in("word/comments"), in("ppt/notesSlides/"), n == "xl/sharedStrings.xml":
		return 2
	case in("xl/worksheets/"), in("xl/comments"), in("ppt/comments/"):
		return 3
	}
	return 0
}

// xmlText walks one part. Text sits in <t> elements; in OpenDocument it is
// anywhere in the body.
func xmlText(ctx context.Context, r io.Reader, name string, out *strings.Builder) error {
	d := xml.NewDecoder(r)
	d.Strict = false
	d.CharsetReader = charset.NewReaderLabel
	odf, sheet := name == "content.xml", strings.HasPrefix(name, "xl/worksheets/")
	inText, cell, skip := 0, "", 0
	for i := 0; ; i++ {
		if i&0xfff == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		t, err := d.RawToken()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if out.Len() >= MaxText {
			return nil
		}
		switch t := t.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "t", "body":
				inText++
			case "delText", "tracked-changes", "rPh": // removed text, reading aids
				skip++
			case "tab", "br", "line-break", "s", "tab-stop":
				out.WriteByte(' ')
			case "sheet": // the name of a worksheet
				for _, a := range t.Attr {
					if a.Name.Local == "name" {
						out.WriteString(a.Value + "\n")
					}
				}
			case "table":
				if odf {
					for _, a := range t.Attr {
						if a.Name.Local == "name" {
							out.WriteString(a.Value + "\n")
						}
					}
				}
			case "c":
				cell = "n"
				for _, a := range t.Attr {
					if a.Name.Local == "t" {
						cell = a.Value
					}
				}
			case "v":
				if sheet && (cell == "n" || cell == "str" || cell == "d") {
					inText++
				}
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "t", "body":
				inText--
			case "delText", "tracked-changes", "rPh":
				skip--
			case "v":
				if sheet && (cell == "n" || cell == "str" || cell == "d") {
					inText--
					out.WriteByte(' ')
				}
			case "p", "h", "si", "row", "table-row":
				out.WriteByte('\n')
			case "tc", "table-cell", "is":
				out.WriteByte(' ')
			}
		case xml.CharData:
			if inText <= 0 || skip > 0 {
				continue
			}
			s := string(t)
			if sheet && cell == "n" {
				if f, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
					s = number(f)
				}
			}
			out.WriteString(s)
		}
	}
}

// number writes a cell the way people type it: 1234 or 1234.50.
func number(f float64) string {
	if f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', 2, 64)
}

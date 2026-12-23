package filetext

import (
	"encoding/binary"
	"io"
	"math"
	"strings"

	"github.com/richardlehane/mscfb"
)

var le = binary.LittleEndian

// readOLE handles the formats of Office 97 to 2003 and saved Outlook items.
func readOLE(f io.ReaderAt) (string, error) {
	d, err := mscfb.New(f)
	if err != nil {
		return "", err
	}
	s := map[string][]byte{}
	var msg []string
	for {
		e, err := d.Next()
		if err != nil {
			break
		}
		n := strings.TrimLeft(e.Name, "\x01\x05")
		switch n {
		case "WordDocument", "0Table", "1Table", "Workbook", "Book", "PowerPoint Document":
			if len(e.Path) == 0 { // not something embedded
				s[n], _ = io.ReadAll(io.LimitReader(e, maxFile))
			}
		case "EncryptedPackage":
			return "", errLocked
		}
		// Outlook items: subject, sender, body, names of attached files
		for _, p := range []string{"0037", "0C1A", "1000", "3707"} {
			if len(n) == 20 && strings.HasPrefix(n, "__substg1.0_"+p) {
				b, _ := io.ReadAll(io.LimitReader(e, 8<<20))
				if strings.HasSuffix(n, "001F") {
					msg = append(msg, utf16le(b))
				} else if strings.HasSuffix(n, "001E") {
					msg = append(msg, ansi(b))
				}
			}
		}
	}
	switch {
	case s["WordDocument"] != nil:
		return readDoc(s["WordDocument"], s["0Table"], s["1Table"])
	case s["Workbook"] != nil:
		return readXLS(s["Workbook"], true)
	case s["Book"] != nil:
		return readXLS(s["Book"], false)
	case s["PowerPoint Document"] != nil:
		var out strings.Builder
		readPPT(s["PowerPoint Document"], &out, 0)
		return out.String(), nil
	case msg != nil:
		return strings.Join(msg, "\n"), nil
	}
	return "", ErrKind
}

// readDoc follows the piece table of a Word 97-2003 document.
func readDoc(b, t0, t1 []byte) (string, error) {
	if len(b) < 0x1AA || le.Uint16(b) != 0xA5EC {
		return "", ErrKind
	}
	flags := le.Uint16(b[0x0A:])
	if flags&0x0100 != 0 {
		return "", errLocked
	}
	table := t0
	if flags&0x0200 != 0 {
		table = t1
	}
	at, n := int(le.Uint32(b[0x01A2:])), int(le.Uint32(b[0x01A6:]))
	if n <= 0 || at < 0 || at+n > len(table) {
		return "", ErrKind
	}
	clx := table[at : at+n]
	for len(clx) > 3 && clx[0] == 1 {
		clx = clx[min(len(clx), 3+int(le.Uint16(clx[1:]))):]
	}
	if len(clx) < 9 || clx[0] != 2 {
		return "", ErrKind
	}
	plc := clx[5:min(len(clx), 5+int(le.Uint32(clx[1:])))]
	pieces := (len(plc) - 4) / 12
	var raw strings.Builder
	for i := 0; i < pieces && raw.Len() < 4*MaxText; i++ {
		chars := int(le.Uint32(plc[4*i+4:])) - int(le.Uint32(plc[4*i:]))
		fc := le.Uint32(plc[4*(pieces+1)+8*i+2:])
		if chars <= 0 {
			continue
		}
		if fc&(1<<30) != 0 {
			p := int(fc&^(1<<30)) / 2
			if p < len(b) {
				raw.WriteString(ansi(b[p:min(len(b), p+chars)]))
			}
		} else if p := int(fc); p < len(b) {
			raw.WriteString(utf16le(b[p:min(len(b), p+2*chars)]))
		}
	}
	var out strings.Builder
	var field []bool // in the instruction part of a field, whose text is not shown
	for _, r := range raw.String() {
		switch r {
		case 0x13:
			field = append(field, true)
		case 0x14:
			if len(field) > 0 {
				field[len(field)-1] = false
			}
		case 0x15:
			if len(field) > 0 {
				field = field[:len(field)-1]
			}
			out.WriteByte(' ')
		default:
			hidden := false
			for _, x := range field {
				hidden = hidden || x
			}
			if hidden || r < 32 && r != 7 && r != 9 && r < 11 {
				continue
			}
			if r == 7 {
				r = ' '
			}
			out.WriteRune(r)
		}
	}
	return out.String(), nil
}

// readXLS collects texts and numbers from the records of an Excel workbook.
func readXLS(b []byte, v8 bool) (string, error) {
	var out strings.Builder
	num := func(f float64) { out.WriteString(number(f) + " ") }
	rk := func(v uint32) {
		var f float64
		if v&2 != 0 {
			f = float64(int32(v) >> 2)
		} else {
			f = math.Float64frombits(uint64(v&^3) << 32)
		}
		if v&1 != 0 {
			f /= 100
		}
		num(f)
	}
	str := func(d []byte, n int) {
		if !v8 {
			out.WriteString(ansi(d[:min(n, len(d))]) + "\n")
		} else if len(d) > 0 && d[0]&1 != 0 {
			out.WriteString(utf16le(d[1:min(len(d), 1+2*n)]) + "\n")
		} else if len(d) > 0 {
			out.WriteString(latin(d[1:min(len(d), 1+n)]) + "\n")
		}
	}
	for len(b) >= 4 && out.Len() < MaxText {
		typ, n := le.Uint16(b), int(le.Uint16(b[2:]))
		if 4+n > len(b) {
			break
		}
		d := b[4 : 4+n]
		b = b[4+n:]
		switch {
		case typ == 0x002F:
			return "", errLocked
		case typ == 0x00FC && n >= 8: // all shared texts, continued over several records
			chunks := [][]byte{d[8:]}
			for len(b) >= 4 && le.Uint16(b) == 0x003C && 4+int(le.Uint16(b[2:])) <= len(b) {
				c := int(le.Uint16(b[2:]))
				chunks = append(chunks, b[4:4+c])
				b = b[4+c:]
			}
			sst(chunks, int(le.Uint32(d[4:])), &out)
		case typ == 0x0085 && n > 8:
			str(d[7:], int(d[6]))
		case typ == 0x0204 && n > 8:
			str(d[8:], int(le.Uint16(d[6:])))
		case typ == 0x0207 && n > 2:
			str(d[2:], int(le.Uint16(d)))
		case typ == 0x0203 && n >= 14:
			num(math.Float64frombits(le.Uint64(d[6:])))
		case typ == 0x0006 && n >= 14 && le.Uint16(d[12:]) != 0xFFFF:
			num(math.Float64frombits(le.Uint64(d[6:])))
		case typ == 0x027E && n >= 10:
			rk(le.Uint32(d[6:]))
		case typ == 0x00BD:
			for i := 4; i+8 <= n; i += 6 {
				rk(le.Uint32(d[i+2:]))
			}
		}
	}
	return out.String(), nil
}

func latin(b []byte) string {
	r := make([]rune, len(b))
	for i, c := range b {
		r[i] = rune(c)
	}
	return string(r)
}

// sst reads the shared string table. A text may continue in the next chunk,
// which then starts with a byte that says how wide its characters are.
func sst(c [][]byte, count int, out *strings.Builder) {
	at := 0
	have := func() bool { // move on to the next chunk when this one is used up
		for len(c) > 0 && at >= len(c[0]) {
			c, at = c[1:], 0
		}
		return len(c) > 0
	}
	take := func(n int) []byte {
		var r []byte
		for n > 0 && have() {
			m := min(n, len(c[0])-at)
			r = append(r, c[0][at:at+m]...)
			at += m
			n -= m
		}
		return append(r, make([]byte, n)...)
	}
	for ; count > 0 && have() && out.Len() < MaxText; count-- {
		n := int(le.Uint16(take(2)))
		flag := take(1)[0]
		skip := 0
		if flag&8 != 0 {
			skip = 4 * int(le.Uint16(take(2)))
		}
		if flag&4 != 0 {
			skip += int(le.Uint32(take(4)))
		}
		for n > 0 && len(c) > 0 {
			if at >= len(c[0]) {
				if !have() {
					return
				}
				flag = c[0][0]
				at = 1
			}
			w := 1 + int(flag&1)
			m := min(n, (len(c[0])-at)/w)
			if m <= 0 {
				at = len(c[0])
				continue
			}
			if p := c[0][at : at+m*w]; w == 2 {
				out.WriteString(utf16le(p))
			} else {
				out.WriteString(latin(p))
			}
			at += m * w
			n -= m
		}
		for skip > 0 && have() {
			m := min(skip, len(c[0])-at)
			at += m
			skip -= m
		}
		out.WriteByte('\n')
	}
}

func readPPT(b []byte, out *strings.Builder, depth int) {
	for len(b) >= 8 && out.Len() < MaxText {
		ver, typ, n := le.Uint16(b), le.Uint16(b[2:]), int(le.Uint32(b[4:]))
		b = b[8:]
		if n < 0 || n > len(b) {
			n = len(b)
		}
		d := b[:n]
		b = b[n:]
		switch {
		case typ == 0x03F8: // the slide master only has "Click to edit"
		case ver&0xF == 0xF && depth < 12:
			readPPT(d, out, depth+1)
		case typ == 0x0FA0:
			out.WriteString(utf16le(d) + "\n")
		case typ == 0x0FA8:
			out.WriteString(latin(d) + "\n")
		}
	}
}

package cal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// line is one property of an iCalendar file.
type line struct {
	name, value string
	param       map[string]string
}

// comp is a component such as VEVENT.
type comp struct {
	name  string
	lines []line
	kids  []*comp
}

func (c *comp) get(name string) (l line) {
	for _, x := range c.lines {
		if x.name == name {
			return x
		}
	}
	return
}

func (c *comp) text(name string) string { return unescape(c.get(name).value) }

func parse(b []byte) (*comp, error) {
	if !utf8.Valid(b) { // some programs still write Latin-1
		r := make([]rune, len(b))
		for i, c := range b {
			r[i] = rune(c)
		}
		b = []byte(string(r))
	}
	s := strings.NewReplacer("\r\n ", "", "\r\n\t", "", "\n ", "", "\n\t", "", "\ufeff", "").Replace(string(b))
	root := &comp{}
	stack := []*comp{root}
	n := 0
	for _, t := range strings.Split(s, "\n") {
		t = strings.TrimRight(t, "\r")
		if t == "" {
			continue
		}
		if n++; n > 500000 {
			return nil, errors.New("the calendar file is too large")
		}
		l, ok := split(t)
		if !ok {
			continue
		}
		top := stack[len(stack)-1]
		switch l.name {
		case "BEGIN":
			c := &comp{name: strings.ToUpper(l.value)}
			top.kids = append(top.kids, c)
			if len(stack) > 20 {
				return nil, errors.New("this is not a calendar file")
			}
			stack = append(stack, c)
		case "END":
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		default:
			top.lines = append(top.lines, l)
		}
	}
	for _, c := range root.kids {
		if c.name == "VCALENDAR" {
			return root, nil
		}
	}
	return nil, errors.New("this is not a calendar file")
}

// split takes NAME;PARAM="a:b";P2=c:value apart.
func split(t string) (l line, ok bool) {
	quoted := false
	from := 0
	key := ""
	l.param = map[string]string{}
	put := func(s string) {
		if l.name == "" {
			l.name = strings.ToUpper(s)
		} else if key != "" {
			l.param[key] = strings.ReplaceAll(s, `"`, "")
		}
		key = ""
	}
	for i := 0; i < len(t); i++ {
		switch c := t[i]; {
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '=' && l.name != "" && key == "":
			key = strings.ToUpper(t[from:i])
			from = i + 1
		case c == ';':
			put(t[from:i])
			from = i + 1
		case c == ':':
			put(t[from:i])
			l.value = t[i+1:]
			return l, l.name != ""
		}
	}
	return l, false
}

func unescape(s string) string {
	return strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\N`, "\n", `\,`, ",", `\;`, ";").Replace(s)
}

func escape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "\r\n", `\n`, "\n", `\n`, ",", `\,`, ";", `\;`, "\r", "").Replace(s)
}

// Todo is a task in an iCalendar file.
type Todo struct {
	UID, Title, Notes string
	Due               time.Time
	Done              bool
	High              bool
}

// File is the content of an iCalendar file.
type File struct {
	Method string // REQUEST, REPLY, CANCEL, PUBLISH
	Events []*Event
	Loose  []*Event // single occurrences of events that are not in the file; Rule is empty and Skip names the occurrence
	Todos  []Todo
}

// Read understands an iCalendar file. Dates without a time zone are taken to
// be in the given one.
func Read(b []byte, local *time.Location) (*File, error) {
	root, err := parse(b)
	if err != nil {
		return nil, err
	}
	out := &File{}
	for _, c := range root.kids {
		if c.name != "VCALENDAR" {
			continue
		}
		if m := c.get("METHOD").value; m != "" {
			out.Method = strings.ToUpper(strings.TrimSpace(m))
		}
		zones := map[string]*time.Location{}
		for _, z := range c.kids {
			if z.name == "VTIMEZONE" {
				id := z.get("TZID").value
				zones[id] = zone(id, z)
			}
		}
		when := func(l line) (t time.Time, date, ok bool) {
			v := strings.TrimSpace(l.value)
			if len(v) == 8 || strings.EqualFold(l.param["VALUE"], "DATE") {
				t, err := time.ParseInLocation("20060102", v[:min(8, len(v))], time.UTC)
				return t, true, err == nil
			}
			if strings.HasSuffix(v, "Z") {
				t, err := time.Parse("20060102T150405Z", v)
				return t, false, err == nil
			}
			loc := local
			if id := l.param["TZID"]; id != "" {
				if z, ok := zones[id]; ok {
					loc = z
				} else if Known(id) {
					loc = Load(id)
				}
			}
			t, err := time.ParseInLocation("20060102T150405", v, loc)
			return t, false, err == nil
		}
		byUID := map[string]*Event{}
		type one struct {
			e  *Event
			at int64
		}
		var single []one
		for _, v := range c.kids {
			if v.name == "VTODO" {
				t := Todo{UID: v.get("UID").value, Title: v.text("SUMMARY"), Notes: v.text("DESCRIPTION"), Done: strings.EqualFold(v.get("STATUS").value, "COMPLETED") || v.get("COMPLETED").value != ""}
				t.Due, _, _ = when(v.get("DUE"))
				p, _ := strconv.Atoi(v.get("PRIORITY").value)
				t.High = p >= 1 && p <= 4
				out.Todos = append(out.Todos, t)
			}
			if v.name != "VEVENT" {
				continue
			}
			s, date, ok := when(v.get("DTSTART"))
			if !ok {
				continue
			}
			e := &Event{UID: strings.TrimSpace(v.get("UID").value), Title: v.text("SUMMARY"), Where: v.text("LOCATION"), Notes: v.text("DESCRIPTION"), Start: s.Unix(), AllDay: date, Busy: "busy", Remind: -1}
			if !date {
				if e.Zone = s.Location().String(); e.Zone == "Local" {
					e.Zone = ""
				}
			}
			if e.UID == "" {
				e.UID = fmt.Sprintf("%x-%d", hash(e.Title+e.Where), e.Start)
			}
			if n, _, ok := when(v.get("DTEND")); ok {
				e.End = n.Unix()
			} else if d, ok := duration(v.get("DURATION").value); ok {
				e.End = s.Add(d).Unix()
			} else if date {
				e.End = e.Start + 86400
			}
			if e.End < e.Start || date && e.End == e.Start {
				if e.End = e.Start; date {
					e.End += 86400
				}
			}
			if strings.EqualFold(v.get("TRANSP").value, "TRANSPARENT") {
				e.Busy = "free"
			}
			switch strings.ToUpper(v.get("X-MICROSOFT-CDO-BUSYSTATUS").value) {
			case "FREE":
				e.Busy = "free"
			case "TENTATIVE":
				e.Busy = "tentative"
			case "OOF":
				e.Busy = "away"
			}
			e.Cancelled = strings.EqualFold(v.get("STATUS").value, "CANCELLED")
			cl := strings.ToUpper(v.get("CLASS").value)
			e.Private = cl == "PRIVATE" || cl == "CONFIDENTIAL"
			e.Seq, _ = strconv.Atoi(v.get("SEQUENCE").value)
			if t, _, ok := when(v.get("DTSTAMP")); ok {
				e.Stamp = t.Unix()
			}
			if x := v.text("CATEGORIES"); x != "" {
				for _, k := range strings.Split(x, ",") {
					if k = strings.TrimSpace(k); k != "" {
						e.Labels = append(e.Labels, k)
					}
				}
			}
			for _, a := range v.kids {
				if a.name == "VALARM" && e.Remind < 0 {
					if d, ok := duration(a.get("TRIGGER").value); ok && d <= 0 {
						e.Remind = int(-d / time.Minute)
					}
				}
			}
			for _, l := range v.lines {
				switch l.name {
				case "ORGANIZER":
					g := guest(l)
					e.Organizer = &g
				case "ATTENDEE":
					if len(e.Guests) < 1000 {
						e.Guests = append(e.Guests, guest(l))
					}
				case "RRULE":
					if e.Rule == "" && CheckRule(l.value) == nil {
						e.Rule = strings.ToUpper(strings.TrimSpace(l.value))
					}
				case "EXDATE":
					for _, x := range strings.Split(l.value, ",") {
						if t, d, ok := when(line{value: x, param: l.param}); ok {
							if d && !date { // names only the day
								t = time.Date(t.Year(), t.Month(), t.Day(), s.Hour(), s.Minute(), s.Second(), 0, s.Location())
							}
							e.Skip = append(e.Skip, t.Unix())
						}
					}
				}
			}
			if r := v.get("RECURRENCE-ID"); r.value != "" {
				if t, _, ok := when(r); ok {
					e.Rule = ""
					single = append(single, one{e, t.Unix()})
				}
				continue
			}
			if old := byUID[e.UID]; old != nil {
				if old.Seq > e.Seq {
					continue
				}
				*old = *e
				continue
			}
			byUID[e.UID] = e
			out.Events = append(out.Events, e)
		}
		for _, x := range single {
			if m := byUID[x.e.UID]; m != nil {
				m.Apply(x.e, x.at)
			} else {
				x.e.Skip = []int64{x.at}
				out.Loose = append(out.Loose, x.e)
			}
		}
	}
	return out, nil
}

// Apply replaces the occurrence at a time with what x says about it.
func (e *Event) Apply(x *Event, at int64) {
	c := Change{At: at, Start: x.Start, End: x.End, Cancelled: x.Cancelled}
	if x.Title != e.Title {
		c.Title = x.Title
	}
	if x.Where != e.Where {
		c.Where = x.Where
	}
	if x.Notes != e.Notes {
		c.Notes = x.Notes
	}
	for i := range e.Changes {
		if e.Changes[i].At == at {
			e.Changes[i] = c
			return
		}
	}
	e.Changes = append(e.Changes, c)
}

func hash(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return h
}

var answers = map[string]string{"ACCEPTED": "accepted", "DECLINED": "declined", "TENTATIVE": "tentative"}

func guest(l line) Guest {
	g := Guest{Name: l.param["CN"], Status: "needs", Optional: strings.EqualFold(l.param["ROLE"], "OPT-PARTICIPANT")}
	if a, ok := answers[strings.ToUpper(l.param["PARTSTAT"])]; ok {
		g.Status = a
	}
	v := strings.TrimSpace(l.value)
	if len(v) > 7 && strings.EqualFold(v[:7], "mailto:") {
		v = v[7:]
	}
	if !strings.Contains(v, "@") {
		v = l.param["EMAIL"]
	}
	g.Email = v
	return g
}

// zone finds the time zone a VTIMEZONE describes: by its name, or by its offsets.
func zone(id string, z *comp) *time.Location {
	for _, n := range []string{id, z.get("X-LIC-LOCATION").value, id[strings.LastIndex(id, "/")+1:]} {
		if n != "" && Known(n) {
			return Load(n)
		}
	}
	if p := strings.Split(id, "/"); len(p) > 2 && Known(strings.Join(p[len(p)-2:], "/")) { // /mozilla.org/2004/Europe/Berlin
		return Load(strings.Join(p[len(p)-2:], "/"))
	}
	std, day, has := 0, 0, 0
	for _, k := range z.kids {
		v := k.get("TZOFFSETTO").value
		if len(v) < 5 {
			continue
		}
		h, _ := strconv.Atoi(v[1:3])
		m, _ := strconv.Atoi(v[3:5])
		o := h*60 + m
		if v[0] == '-' {
			o = -o
		}
		if k.name == "STANDARD" {
			std, has = o, has|1
		} else if k.name == "DAYLIGHT" {
			day, has = o, has|2
		}
	}
	switch has {
	case 1:
		day = std
	case 2:
		std = day
	case 0:
		return time.UTC
	}
	if n := ByOffset(std, day, time.Now().Year()); n != "" {
		return Load(n)
	}
	return time.FixedZone("UTC", std*60)
}

// duration reads -PT15M, P1D or P1DT2H.
func duration(v string) (d time.Duration, ok bool) {
	v = strings.ToUpper(strings.TrimSpace(v))
	sign := time.Duration(1)
	if strings.HasPrefix(v, "-") {
		sign = -1
	}
	v = strings.TrimLeft(v, "+-")
	if !strings.HasPrefix(v, "P") {
		return 0, false
	}
	unit := map[byte]time.Duration{'W': 7 * 24 * time.Hour, 'D': 24 * time.Hour, 'H': time.Hour, 'M': time.Minute, 'S': time.Second}
	n := 0
	for i := 1; i < len(v); i++ {
		switch c := v[i]; {
		case c >= '0' && c <= '9':
			if n = n*10 + int(c-'0'); n > 1e6 {
				return 0, false
			}
		case c == 'T':
		default:
			u, has := unit[c]
			if !has {
				return 0, false
			}
			d += time.Duration(n) * u
			n, ok = 0, true
		}
	}
	return sign * d, ok
}

// writer produces lines no longer than 75 bytes.
type writer struct{ bytes.Buffer }

func (w *writer) put(name, value string) {
	s := name + ":" + value
	for len(s) > 74 {
		n := 74
		for s[n]&0xC0 == 0x80 {
			n--
		}
		w.WriteString(s[:n] + "\r\n")
		s = " " + s[n:]
	}
	w.WriteString(s + "\r\n")
}

func param(s string) string {
	return `"` + strings.Map(func(r rune) rune {
		if r == '"' || r < 32 {
			return -1
		}
		return r
	}, s) + `"`
}

func (g Guest) line() string {
	if g.Name == "" || g.Name == g.Email {
		return ""
	}
	return ";CN=" + param(g.Name)
}

var statusOf = map[string]string{"accepted": "ACCEPTED", "declined": "DECLINED", "tentative": "TENTATIVE"}

// Write renders events. With only, a reply or a cancellation can be about one
// occurrence (0 for all).
func Write(w io.Writer, method string, events []*Event, now time.Time, only int64) error {
	b := &writer{}
	b.put("BEGIN", "VCALENDAR")
	b.put("PRODID", "-//Mailroom//Mailroom//EN")
	b.put("VERSION", "2.0")
	b.put("CALSCALE", "GREGORIAN")
	if method != "" {
		b.put("METHOD", method)
	}
	done := map[string]bool{}
	for _, e := range events {
		if l := e.Location(); !e.AllDay && l != time.UTC && e.Rule != "" && !done[l.String()] {
			done[l.String()] = true
			writeZone(b, l, time.Unix(e.Start, 0).Year())
		}
	}
	for _, e := range events {
		e.write(b, method, now, only)
	}
	b.put("END", "VCALENDAR")
	_, err := w.Write(b.Bytes())
	return err
}

func (e *Event) write(b *writer, method string, now time.Time, only int64) {
	l := e.Location()
	date := func(name string, t int64) {
		switch x := time.Unix(t, 0).In(l); {
		case e.AllDay:
			b.put(name+";VALUE=DATE", x.Format("20060102"))
		case e.Rule != "" && l != time.UTC:
			b.put(name+";TZID="+l.String(), x.Format("20060102T150405"))
		default:
			b.put(name, x.UTC().Format("20060102T150405Z"))
		}
	}
	common := func(title, where, notes string, cancelled bool) {
		b.put("UID", e.UID)
		b.put("DTSTAMP", now.UTC().Format("20060102T150405Z"))
		b.put("SEQUENCE", strconv.Itoa(e.Seq))
		b.put("SUMMARY", escape(title))
		if where != "" {
			b.put("LOCATION", escape(where))
		}
		if notes != "" && method != "REPLY" {
			b.put("DESCRIPTION", escape(notes))
		}
		if e.Organizer != nil {
			b.put("ORGANIZER"+e.Organizer.line(), "mailto:"+e.Organizer.Email)
		}
		for _, g := range e.Guests {
			p := g.line()
			if g.Optional {
				p += ";ROLE=OPT-PARTICIPANT"
			} else {
				p += ";ROLE=REQ-PARTICIPANT"
			}
			if s := statusOf[g.Status]; s != "" {
				p += ";PARTSTAT=" + s
			} else {
				p += ";PARTSTAT=NEEDS-ACTION"
			}
			if method == "REQUEST" {
				p += ";RSVP=TRUE"
			}
			b.put("ATTENDEE"+p, "mailto:"+g.Email)
		}
		if e.Busy == "free" {
			b.put("TRANSP", "TRANSPARENT")
		} else {
			b.put("TRANSP", "OPAQUE")
		}
		if x := map[string]string{"free": "FREE", "tentative": "TENTATIVE", "busy": "BUSY", "away": "OOF"}[e.Busy]; x != "" && method != "REPLY" {
			b.put("X-MICROSOFT-CDO-BUSYSTATUS", x)
		}
		if e.Private {
			b.put("CLASS", "PRIVATE")
		}
		if cancelled || method == "CANCEL" {
			b.put("STATUS", "CANCELLED")
		} else if method != "REPLY" {
			b.put("STATUS", "CONFIRMED")
		}
		if len(e.Labels) > 0 && method == "" {
			var x []string
			for _, k := range e.Labels {
				x = append(x, escape(k))
			}
			b.put("CATEGORIES", strings.Join(x, ","))
		}
		if e.Remind >= 0 && method != "REPLY" && method != "CANCEL" {
			b.put("BEGIN", "VALARM")
			b.put("ACTION", "DISPLAY")
			b.put("DESCRIPTION", escape(title))
			b.put("TRIGGER", fmt.Sprintf("-PT%dM", e.Remind))
			b.put("END", "VALARM")
		}
	}
	if only == 0 {
		b.put("BEGIN", "VEVENT")
		date("DTSTART", e.Start)
		date("DTEND", e.End)
		if e.Rule != "" {
			b.put("RRULE", e.Rule)
			for _, s := range e.Skip {
				date("EXDATE", s)
			}
		}
		common(e.Title, e.Where, e.Notes, e.Cancelled)
		b.put("END", "VEVENT")
	}
	if e.Rule == "" {
		return
	}
	found := false
	for _, c := range e.Changes {
		if only != 0 && c.At != only || only == 0 && method == "CANCEL" {
			continue
		}
		found = true
		b.put("BEGIN", "VEVENT")
		date("RECURRENCE-ID", c.At)
		date("DTSTART", c.Start)
		date("DTEND", c.End)
		pick := func(a, b string) string {
			if a != "" {
				return a
			}
			return b
		}
		common(pick(c.Title, e.Title), pick(c.Where, e.Where), pick(c.Notes, e.Notes), c.Cancelled)
		b.put("END", "VEVENT")
	}
	if only != 0 && !found {
		b.put("BEGIN", "VEVENT")
		date("RECURRENCE-ID", only)
		date("DTSTART", only)
		date("DTEND", only+e.End-e.Start)
		common(e.Title, e.Where, e.Notes, false)
		b.put("END", "VEVENT")
	}
}

// writeZone describes the clock changes of a zone in the way they happen in
// the given year.
func writeZone(b *writer, l *time.Location, year int) {
	b.put("BEGIN", "VTIMEZONE")
	b.put("TZID", l.String())
	at := time.Date(year, 1, 1, 0, 0, 0, 0, l)
	sign := func(s int) string {
		c := "+"
		if s < 0 {
			c, s = "-", -s
		}
		return fmt.Sprintf("%s%02d%02d", c, s/3600, s/60%60)
	}
	type shift struct {
		t        time.Time
		from, to int
	}
	var all []shift
	for end := at.AddDate(1, 0, 0); ; {
		_, next := at.ZoneBounds()
		if next.IsZero() || !next.Before(end) {
			break
		}
		_, from := next.Add(-time.Second).Zone()
		_, to := next.Zone()
		all = append(all, shift{next, from, to})
		at = next
	}
	if len(all) != 2 {
		_, o := at.Zone()
		b.put("BEGIN", "STANDARD")
		b.put("DTSTART", "19700101T000000")
		b.put("TZOFFSETFROM", sign(o))
		b.put("TZOFFSETTO", sign(o))
		b.put("END", "STANDARD")
	} else {
		for _, s := range all {
			k := "STANDARD"
			if s.to > s.from {
				k = "DAYLIGHT"
			}
			wall := s.t.UTC().Add(time.Duration(s.from) * time.Second)
			n := (wall.Day()-1)/7 + 1
			if wall.AddDate(0, 0, 7).Month() != wall.Month() {
				n = -1
			}
			wd := strings.ToUpper(wall.Weekday().String()[:2])
			// the first such day of 1970, as the start of the rule
			d := time.Date(1970, wall.Month(), 1, wall.Hour(), wall.Minute(), 0, 0, time.UTC)
			var days []time.Time
			for ; d.Month() == wall.Month(); d = d.AddDate(0, 0, 1) {
				if d.Weekday() == wall.Weekday() {
					days = append(days, d)
				}
			}
			first := days[len(days)-1]
			if n > 0 {
				first = days[n-1]
			}
			b.put("BEGIN", k)
			b.put("DTSTART", first.Format("20060102T150405"))
			b.put("RRULE", fmt.Sprintf("FREQ=YEARLY;BYMONTH=%d;BYDAY=%d%s", int(wall.Month()), n, wd))
			b.put("TZOFFSETFROM", sign(s.from))
			b.put("TZOFFSETTO", sign(s.to))
			b.put("END", k)
		}
	}
	b.put("END", "VTIMEZONE")
}

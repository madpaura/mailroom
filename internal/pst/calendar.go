package pst

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// Event is what an appointment has beyond a message.
type Event struct {
	UID        string
	Start, End time.Time // UTC
	AllDay     bool
	Where      string
	Busy       int    // 0 free, 1 tentative, 2 busy, 3 away
	State      int    // bits: 1 a meeting, 2 received from someone else, 4 cancelled
	Response   int    // 1 organizer, 2 tentative, 3 accepted, 4 declined, 5 no answer yet
	Remind     int    // minutes before, -1 for none
	Private    bool   //
	Zone       string // Windows name of the time zone, when known
	Bias       *Bias  // the offsets of the time zone, when known
	Recur      *Recur
}

// Bias describes a time zone by its offsets, in minutes to add to reach UTC.
type Bias struct{ Standard, Daylight int }

// Task is what a task has beyond a message.
type Task struct {
	Start, Due, Finished time.Time // midnight UTC of the day
	Done                 bool
	Remind               time.Time
	Recur                *Recur
}

// Recur is a recurrence pattern. Times of day are local to the event's zone,
// and stored as if they were UTC.
type Recur struct {
	Rule      string // an iCalendar RRULE without its end
	Until     time.Time
	Count     int
	First     time.Time     // day of the first occurrence
	From, To  time.Duration // of the day
	Skipped   []time.Time   // days without an occurrence; moved ones are listed too
	Exception []Exception
}

// Exception is an occurrence that differs from the others.
type Exception struct {
	Day              time.Time // the day it should have been
	Start, End       time.Time
	Subject, Where   string
	NewSubj, NewPlac bool
	AllDay           bool
}

func (p *File) event(ps *props) *Event {
	id := func(k string) uint16 { return p.named[k] }
	has := func(k string) bool { n, ok := p.named[k]; return ok && ps.has(n) }
	e := &Event{Start: ps.time(id("820d")), End: ps.time(id("820e")), AllDay: ps.num(id("8215")) != 0, Where: ps.str(id("8208")), Busy: 2,
		State: int(ps.num(id("8217"))), Response: int(ps.num(id("8218"))), Remind: -1, Private: has("8506") && ps.num(id("8506")) != 0}
	if e.Start.IsZero() {
		e.Start = ps.time(0x0060)
	}
	if e.End.IsZero() {
		e.End = ps.time(0x0061)
	}
	if e.Start.IsZero() {
		return nil
	}
	if e.End.Before(e.Start) {
		e.End = e.Start
	}
	if has("8205") {
		e.Busy = int(ps.num(id("8205")))
	}
	if ps.num(id("8503")) != 0 {
		e.Remind = int(ps.num(id("8501")))
		if e.Remind < 0 || e.Remind > 60*24*60 { // 0x5AE980E1 stands for "the default"
			e.Remind = 15
		}
	}
	for _, k := range []string{"meeting:23", "meeting:3"} {
		if n, ok := p.named[k]; ok && e.UID == "" {
			e.UID = globalID(ps.bytes(n))
		}
	}
	for _, k := range []string{"8260", "825e"} { // zone of the recurrence, zone shown
		if n, ok := p.named[k]; ok && e.Zone == "" {
			if b := ps.bytes(n); len(b) > 8 && b[0] == 2 {
				if l := 2 * int(le.Uint16(b[6:])); 8+l <= len(b) {
					e.Zone = utf16le(b[8 : 8+l])
				}
			}
		}
	}
	if n, ok := p.named["8233"]; ok {
		if b := ps.bytes(n); len(b) >= 48 {
			num := func(i int) int { return int(int32(le.Uint32(b[i:]))) }
			e.Bias = &Bias{num(0) + num(4), num(0) + num(8)}
			if le.Uint16(b[16:]) == 0 || le.Uint16(b[34:]) == 0 { // no change of clocks
				e.Bias.Daylight = e.Bias.Standard
			}
		}
	}
	if n, ok := p.named["8216"]; ok {
		if b := ps.bytes(n); len(b) > 0 {
			e.Recur = recurrence(b, ps.cp, true)
		}
	}
	return e
}

func (p *File) task(ps *props) *Task {
	id := func(k string) uint16 { return p.named[k] }
	t := &Task{Start: ps.time(id("8104")), Due: ps.time(id("8105")), Finished: ps.time(id("810f")), Done: ps.num(id("811c")) != 0 || ps.num(id("8101")) == 2}
	if ps.num(id("8503")) != 0 {
		t.Remind = ps.time(id("8502"))
	}
	if n, ok := p.named["8116"]; ok {
		if b := ps.bytes(n); len(b) > 0 {
			t.Recur = recurrence(b, ps.cp, false)
		}
	}
	return t
}

// globalID turns Outlook's meeting id into the UID other calendars know.
func globalID(b []byte) string {
	if len(b) < 40 {
		return ""
	}
	if d := b[40:]; len(d) > 12 && string(d[:8]) == "vCal-Uid" {
		return strings.TrimRight(string(d[12:]), "\x00")
	}
	b = append([]byte(nil), b...)
	copy(b[16:20], []byte{0, 0, 0, 0}) // the day of one occurrence
	return strings.ToUpper(hex.EncodeToString(b))
}

var weekdays = [7]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

func days(mask uint32) string {
	var out []string
	for i, d := range weekdays {
		if mask&(1<<i) != 0 {
			out = append(out, d)
		}
	}
	return strings.Join(out, ",")
}

// recurrence reads the structure described in [MS-OXOCAL] 2.2.1.44.
func recurrence(b []byte, cp int, appointment bool) (r *Recur) {
	defer func() { // the file may be damaged
		if recover() != nil {
			r = nil
		}
	}()
	at := 0
	u16 := func() int { v := le.Uint16(b[at:]); at += 2; return int(v) }
	u32 := func() uint32 { v := le.Uint32(b[at:]); at += 4; return v }
	minute := func(v uint32) time.Time { return time.Unix(int64(v)*60-11644473600, 0).UTC() } // counted from 1601
	u16()
	u16()
	freq, pattern := u16(), u16()
	u16()
	u32()
	period := int(u32())
	u32()
	r = &Recur{}
	every := func(n int) string {
		if n > 1 {
			return fmt.Sprintf(";INTERVAL=%d", n)
		}
		return ""
	}
	switch pattern {
	case 0:
		r.Rule = "FREQ=DAILY" + every(period/1440)
	case 1:
		if freq == 0x200A { // every weekday
			period = 1
		}
		r.Rule = "FREQ=WEEKLY" + every(period) + ";BYDAY=" + days(u32())
	case 2, 4:
		day := int(u32())
		r.Rule = "FREQ=MONTHLY" + every(period)
		switch {
		case pattern == 4 || day >= 31:
			r.Rule += ";BYMONTHDAY=-1"
		case day > 28: // Outlook takes the last day of a shorter month
			r.Rule += ";BYMONTHDAY=28"
			for d := 29; d <= day; d++ {
				r.Rule += fmt.Sprintf(",%d", d)
			}
			r.Rule += ";BYSETPOS=-1"
		default:
			r.Rule += fmt.Sprintf(";BYMONTHDAY=%d", day)
		}
	case 3:
		mask, n := u32(), int(u32())
		if n == 5 {
			n = -1
		}
		r.Rule = fmt.Sprintf("FREQ=MONTHLY%s;BYDAY=%s;BYSETPOS=%d", every(period), days(mask), n)
	default: // Hijri calendar
		return nil
	}
	end, count := u32(), int(u32())
	first := u32()
	r.Rule += ";WKST=" + weekdays[first%7]
	gone := make([]time.Time, u32())
	for i := range gone {
		gone[i] = minute(u32())
	}
	for n := u32(); n > 0; n-- {
		u32() // the new days of moved occurrences; the details follow below
	}
	r.Skipped = gone
	r.First = minute(u32())
	last := minute(u32())
	switch end {
	case 0x2021:
		r.Until = last
	case 0x2022:
		r.Count = count
	}
	if !appointment {
		return r
	}
	u32()
	version := u32()
	r.From, r.To = time.Duration(u32())*time.Minute, time.Duration(u32())*time.Minute
	n := u16()
	if n == 0 {
		return r
	}
	good := *r // without the exceptions, in case they are damaged
	defer func() {
		if recover() != nil {
			good.Exception = nil
			r = &good
		}
	}()
	flags := make([]int, n)
	ansi := func() string {
		u16()
		l := u16()
		s := decodeCP(b[at:at+l], cp)
		at += l
		return s
	}
	for i := range flags {
		x := Exception{Start: minute(u32()), End: minute(u32()), Day: minute(u32())}
		x.Day = x.Day.Truncate(24 * time.Hour)
		f := u16()
		flags[i] = f
		if f&1 != 0 {
			x.Subject, x.NewSubj = ansi(), true
		}
		for _, bit := range []int{2, 4, 8} {
			if f&bit != 0 {
				u32()
			}
		}
		if f&0x10 != 0 {
			x.Where, x.NewPlac = ansi(), true
		}
		for _, bit := range []int{0x20, 0x40} {
			if f&bit != 0 {
				u32()
			}
		}
		if f&0x80 != 0 {
			x.AllDay = u32() != 0
		}
		if f&0x100 != 0 {
			u32()
		}
		r.Exception = append(r.Exception, x)
	}
	// The same texts once more, in Unicode. Older files end here.
	func() {
		defer func() { _ = recover() }()
		at += int(u32())
		for i, f := range flags {
			if version >= 0x3009 {
				at += int(u32())
			}
			at += int(u32())
			if f&0x11 == 0 {
				continue
			}
			at += 12
			wide := func() string {
				l := 2 * u16()
				s := utf16le(b[at : at+l])
				at += l
				return s
			}
			if f&1 != 0 {
				r.Exception[i].Subject = wide()
			}
			if f&0x10 != 0 {
				r.Exception[i].Where = wide()
			}
			at += int(u32())
		}
	}()
	return r
}

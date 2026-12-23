// Package cal knows calendar events: when they repeat, how they travel by mail
// (iCalendar), and what Outlook calls the time zones.
package cal

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // the program may run where there is no time zone database

	"github.com/teambition/rrule-go"
)

// Event is one entry of the calendar, with all its repetitions. For all-day
// events the times are midnight UTC of the first day and of the day after the
// last one, whatever the time zone of the reader.
type Event struct {
	ID        int64    `json:"id"`
	UID       string   `json:"uid"`
	Title     string   `json:"title"`
	Where     string   `json:"where"`
	Notes     string   `json:"notes"`
	Start     int64    `json:"start"`
	End       int64    `json:"end"`
	AllDay    bool     `json:"allDay"`
	Zone      string   `json:"zone,omitempty"` // IANA name; repetitions keep their local time there
	Rule      string   `json:"rule,omitempty"` // RRULE
	Skip      []int64  `json:"skip,omitempty"` // starts of removed occurrences
	Changes   []Change `json:"changes,omitempty"`
	Busy      string   `json:"busy"`   // free, tentative, busy, away
	Remind    int      `json:"remind"` // minutes before, -1 for none
	Private   bool     `json:"private,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Organizer *Guest   `json:"organizer,omitempty"`
	Guests    []Guest  `json:"guests,omitempty"`
	Mine      string   `json:"mine,omitempty"` // my answer to an invitation: needs, accepted, tentative, declined
	Account   int64    `json:"account,omitempty"`
	Seq       int      `json:"seq,omitempty"`
	Stamp     int64    `json:"stamp,omitempty"` // when the organizer wrote this version
	Cancelled bool     `json:"cancelled,omitempty"`
}

// Guest is somebody invited to an event, or its organizer.
type Guest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Status   string `json:"status,omitempty"` // needs, accepted, tentative, declined
	Optional bool   `json:"optional,omitempty"`
}

// Change replaces one occurrence.
type Change struct {
	At        int64  `json:"at"` // its regular start
	Start     int64  `json:"start"`
	End       int64  `json:"end"`
	Title     string `json:"title,omitempty"` // empty means as usual
	Where     string `json:"where,omitempty"`
	Notes     string `json:"notes,omitempty"`
	Cancelled bool   `json:"cancelled,omitempty"`
}

// Occurrence is one appearance of an event.
type Occurrence struct {
	At    int64 `json:"at"` // the regular start, which names the occurrence
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	*Change
}

// Location returns the time zone in which the event repeats.
func (e *Event) Location() *time.Location {
	if e.AllDay {
		return time.UTC
	}
	return Load(e.Zone)
}

// Load finds a time zone by any name; UTC when there is no such zone.
func Load(name string) *time.Location {
	if name == "" {
		return time.UTC
	}
	if l, err := time.LoadLocation(name); err == nil && name != "Local" {
		return l
	}
	if n, ok := windows[strings.ToLower(strings.Trim(name, `"`))]; ok {
		if l, err := time.LoadLocation(n); err == nil {
			return l
		}
	}
	return time.UTC
}

// Known says whether Load finds the zone.
func Known(name string) bool {
	l := Load(name)
	return l != time.UTC || strings.EqualFold(name, "UTC") || strings.EqualFold(name, "Etc/UTC") || strings.EqualFold(name, "GMT")
}

// The zones tried first when only offsets are known.
var common = []string{"Asia/Kolkata", "America/New_York", "America/Chicago", "America/Denver", "America/Los_Angeles", "America/Phoenix", "America/Halifax", "America/Sao_Paulo",
	"Europe/London", "Europe/Berlin", "Europe/Athens", "Europe/Moscow", "Asia/Dubai", "Asia/Karachi", "Asia/Dhaka", "Asia/Bangkok", "Asia/Singapore", "Asia/Tokyo", "Australia/Sydney", "Australia/Brisbane", "Australia/Adelaide",
	"Pacific/Auckland", "America/Anchorage", "Pacific/Honolulu", "Asia/Kathmandu", "Asia/Yangon", "Asia/Tehran", "Asia/Kabul", "America/St_Johns", "America/Argentina/Buenos_Aires", "Africa/Lagos", "Africa/Johannesburg", "Africa/Nairobi"}

// ByOffset finds a zone by its offsets from UTC in minutes, in the winter and
// in the summer of the northern half or the other way around.
func ByOffset(standard, daylight int, year int) string {
	off := func(l *time.Location, m time.Month) int {
		_, s := time.Date(year, m, 1, 12, 0, 0, 0, l).Zone()
		return s / 60
	}
	try := func(names []string) string {
		for _, n := range names {
			l := Load(n)
			a, b := off(l, 1), off(l, 7)
			if min(a, b) == min(standard, daylight) && max(a, b) == max(standard, daylight) {
				return n
			}
		}
		return ""
	}
	if n := try(common); n != "" {
		return n
	}
	var all []string
	for _, n := range windows {
		all = append(all, n)
	}
	sort.Strings(all)
	return try(all)
}

// ErrRule means that a repetition cannot be understood.
var ErrRule = errors.New("this kind of repetition is not supported")

// CheckRule refuses rules that make no sense or repeat too often.
func CheckRule(rule string) error {
	if rule == "" {
		return nil
	}
	if len(rule) > 500 {
		return ErrRule
	}
	o, err := rrule.StrToROption(rule)
	if err != nil {
		return ErrRule
	}
	if o.Freq > rrule.DAILY || len(o.Byhour)+len(o.Byminute)+len(o.Bysecond) > 3 {
		return ErrRule
	}
	return nil
}

func (e *Event) rule(until time.Time) (*rrule.RRule, error) {
	if err := CheckRule(e.Rule); err != nil {
		return nil, err
	}
	o, err := rrule.StrToROptionInLocation(e.Rule, e.Location())
	if err != nil {
		return nil, ErrRule
	}
	o.Dtstart = time.Unix(e.Start, 0).In(e.Location())
	if o.Until.IsZero() || o.Until.After(until) { // or a rule that never matches would search for ever
		o.Until = until
	}
	return rrule.NewRRule(*o)
}

// Between lists the occurrences that touch the time from..to, at most max.
func (e *Event) Between(from, to int64, max int) []Occurrence {
	var out []Occurrence
	length := e.End - e.Start
	touch := func(s, n int64) bool { return s < to && (n > from || s == n && s >= from) }
	if e.Rule == "" {
		if touch(e.Start, e.End) {
			out = append(out, Occurrence{At: e.Start, Start: e.Start, End: e.End})
		}
		return out
	}
	skip := map[int64]bool{}
	for _, s := range e.Skip {
		skip[s] = true
	}
	for i := range e.Changes {
		c := &e.Changes[i]
		skip[c.At] = true
		if !c.Cancelled && touch(c.Start, c.End) {
			out = append(out, Occurrence{At: c.At, Start: c.Start, End: c.End, Change: c})
		}
	}
	r, err := e.rule(time.Unix(to, 0))
	if err != nil {
		if touch(e.Start, e.End) {
			out = append(out, Occurrence{At: e.Start, Start: e.Start, End: e.End})
		}
		return out
	}
	next := r.Iterator()
	for i := 0; i < 100000 && len(out) < max; i++ {
		t, ok := next()
		if !ok || t.Unix() >= to {
			break
		}
		s := t.Unix()
		if touch(s, s+length) && !skip[s] {
			out = append(out, Occurrence{At: s, Start: s, End: s + length})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// Last returns the end of the last occurrence, or a time far ahead for events
// that repeat for ever. It tells whether an event has to be looked at at all.
func (e *Event) Last() int64 {
	const never = 1 << 40
	last := e.End
	for _, c := range e.Changes {
		last = max(last, c.End)
	}
	if e.Rule == "" {
		return last
	}
	o, err := rrule.StrToROptionInLocation(e.Rule, e.Location())
	if err != nil {
		return last
	}
	if !o.Until.IsZero() {
		return max(last, o.Until.Unix()+86400+e.End-e.Start)
	}
	if o.Count == 0 {
		return never
	}
	r, err := e.rule(time.Unix(e.Start, 0).AddDate(200, 0, 0))
	if err != nil {
		return last
	}
	next := r.Iterator()
	for i := 0; i < 20000; i++ {
		t, ok := next()
		if !ok {
			break
		}
		last = max(last, t.Unix()+e.End-e.Start)
	}
	return last
}

// First returns the start of the earliest occurrence.
func (e *Event) First() int64 {
	first := e.Start
	for _, c := range e.Changes {
		first = min(first, c.Start)
	}
	return first
}

// Text describes when an event is, for use in messages.
func (e *Event) Text() string {
	l := e.Location()
	s, n := time.Unix(e.Start, 0).In(l), time.Unix(e.End, 0).In(l)
	const day = "Monday, 2 January 2006"
	if e.AllDay {
		if n = n.AddDate(0, 0, -1); !n.After(s) {
			return s.Format(day)
		}
		return s.Format(day) + " to " + n.Format(day)
	}
	zone, _ := s.Zone()
	if s.Format(day) == n.Format(day) {
		return fmt.Sprintf("%s, %s to %s (%s, %s)", s.Format(day), s.Format("15:04"), n.Format("15:04"), zone, l)
	}
	return fmt.Sprintf("%s to %s (%s, %s)", s.Format(day+", 15:04"), n.Format(day+", 15:04"), zone, l)
}

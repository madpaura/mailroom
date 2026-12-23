package app

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"strings"

	"mailroom/internal/cal"
	"mailroom/internal/store"
)

// Invite is what a message says about the calendar, for the card above its text.
type Invite struct {
	Method    string     `json:"method"` // REQUEST, REPLY, CANCEL or PUBLISH
	Event     *cal.Event `json:"event"`
	One       int64      `json:"one,omitempty"` // only this occurrence is meant
	State     string     `json:"state"`         // new, known, old (a newer version is in the calendar), over, mine
	Mine      string     `json:"mine,omitempty"`
	Email     string     `json:"email,omitempty"` // which of my addresses is invited
	Conflicts []Slot     `json:"conflicts,omitempty"`
	More      int        `json:"more,omitempty"` // events in the file besides this one
	When      string     `json:"when"`
	Known     int64      `json:"known,omitempty"` // id in the calendar
	account   *Account
	all       []*cal.Event
}

func isICS(f store.File) bool {
	return strings.HasPrefix(f.MIME, "text/calendar") || f.MIME == "application/ics" || strings.HasSuffix(strings.ToLower(f.Name), ".ics")
}

// InviteIn reads the calendar part of a message; nil when there is none.
func (a *App) InviteIn(m *store.Incoming) *Invite {
	for _, f := range m.Files {
		if !isICS(f) || f.Size > 5<<20 {
			continue
		}
		b, err := os.ReadFile(a.S.FilePath(f.SHA))
		if err != nil {
			continue
		}
		c, err := cal.Read(b, a.Zone())
		if err != nil || len(c.Events)+len(c.Loose) == 0 {
			continue
		}
		v := &Invite{Method: c.Method, all: append(c.Events, c.Loose...)}
		v.Event = v.all[0]
		v.More = len(v.all) - 1
		if len(c.Events) == 0 {
			v.One, v.Event.Skip = v.Event.Skip[0], nil
		}
		if v.Method == "" {
			v.Method = "PUBLISH"
		}
		a.place(v, m)
		return v
	}
	return nil
}

// place compares an invitation with the calendar.
func (a *App) place(v *Invite, m *store.Incoming) {
	e := v.Event
	for _, ac := range a.Accounts() {
		if v.account == nil && (hasGuest(e.Guests, ac.Email) || ac.ID == m.Account && v.Email == "") {
			v.account = ac
		}
		if hasGuest(e.Guests, ac.Email) {
			v.account, v.Email = ac, ac.Email
			break
		}
	}
	v.When = e.Text()
	old := eventByUID(a.S, e.UID)
	if v.One != 0 && old == nil {
		old = eventByUID(a.S, oneUID(e.UID, v.One))
	}
	v.State = "new"
	if old != nil {
		v.Known, v.Mine, v.State = old.ID, old.Mine, "known"
		switch {
		case old.Mine == "" && old.Organizer != nil:
			v.State = "mine"
		case old.Seq > e.Seq || old.Seq == e.Seq && old.Stamp > e.Stamp && e.Stamp > 0:
			v.State = "old"
		}
	}
	now := a.Now().Unix()
	if e.Last() < now {
		v.State = "over"
	}
	if v.State == "new" || v.State == "known" {
		from, to := e.Start, e.End
		if e.Rule != "" { // the next time it happens
			if l := e.Between(now, now+90*86400, 1); len(l) > 0 {
				from, to = l[0].Start, l[0].End
			}
		}
		if !e.AllDay {
			l, _ := a.Slots(from, to)
			for _, s := range l {
				if s.ID != v.Known && s.Busy != "free" && !s.AllDay && !s.Cancelled {
					v.Conflicts = append(v.Conflicts, s)
				}
			}
		}
	}
}

func oneUID(uid string, at int64) string { return fmt.Sprintf("%s/%d", uid, at) }

// enter puts an invitation into the calendar with my answer ("" keeps the one
// there is). It returns the stored event.
func enter(tx *sql.Tx, v *Invite, mine string) (*cal.Event, error) {
	e := *v.Event
	old := eventByUID(tx, e.UID)
	if v.One != 0 {
		if old == nil {
			e.UID = oneUID(e.UID, v.One)
			old = eventByUID(tx, e.UID)
		} else {
			old.Apply(&e, v.One)
			return old, putEvent(tx, old)
		}
	}
	if v.account != nil {
		e.Account = v.account.ID
	}
	e.Mine = mine
	if old != nil {
		e.Remind, e.Labels = old.Remind, old.Labels
		if mine == "" {
			if e.Mine = old.Mine; old.Start != e.Start || old.End != e.End || old.Rule != e.Rule {
				e.Mine = "needs" // the time has changed, so ask again
			}
		}
	}
	if e.Remind < 0 && old == nil && !e.AllDay {
		e.Remind = 15
	}
	if e.Mine == "" {
		e.Mine = "needs"
	}
	return &e, putEvent(tx, &e)
}

// Answer accepts, tentatively accepts or declines the invitation in a message,
// or with no message the meeting in the calendar,
// and tells the organizer, unless quiet.
func (a *App) Answer(msg, event int64, answer, note string, quiet bool) error {
	if answer != "accepted" && answer != "tentative" && answer != "declined" && answer != "add" {
		return errors.New("unknown answer")
	}
	var v *Invite
	if msg != 0 {
		m, err := a.S.Load(msg)
		if err != nil {
			return err
		}
		if v = a.InviteIn(m); v == nil {
			return errors.New("this message has no invitation")
		}
	} else { // from the calendar
		e := a.CalEvent(event)
		if e == nil || e.Mine == "" || answer == "add" {
			return errors.New("this is not an invitation")
		}
		v = &Invite{Event: e, account: a.Account(e.Account)}
	}
	if answer == "add" { // a file with events, nobody to answer
		err := a.S.Tx(func(tx *sql.Tx) error {
			for _, e := range v.all {
				if e.Rule == "" {
					e.Skip = nil
				}
				if e.Remind < 0 && !e.AllDay {
					e.Remind = 15
				}
				if _, err := addImported(tx, e, nil); err != nil {
					return err
				}
			}
			return nil
		})
		a.calChanged()
		return err
	}
	if v.State == "old" {
		return errors.New("there is a newer version of this invitation")
	}
	if err := a.S.Tx(func(tx *sql.Tx) error { _, err := enter(tx, v, answer); return err }); err != nil {
		return err
	}
	a.calChanged()
	org := v.Event.Organizer
	if quiet || org == nil || org.Email == "" || v.account == nil {
		return nil
	}
	me := cal.Guest{Name: v.account.Name, Email: v.account.Email, Status: answer}
	r := *v.Event
	r.Guests, r.Mine, r.Changes, r.Skip = []cal.Guest{me}, "", nil, nil
	if v.One != 0 {
		r.Changes = []cal.Change{{At: v.One, Start: r.Start, End: r.End}}
		r.Rule = "FREQ=DAILY" // only so that the occurrence is named; the rule itself is not written
	}
	var ics bytes.Buffer
	if err := cal.Write(&ics, "REPLY", []*cal.Event{&r}, a.Now(), v.One); err != nil {
		return err
	}
	word := map[string]string{"accepted": "Accepted", "tentative": "Tentative", "declined": "Declined"}[answer]
	text := map[string]string{"accepted": "has accepted", "tentative": "has tentatively accepted", "declined": "has declined"}[answer]
	name := v.account.Name
	if name == "" {
		name = v.account.Email
	}
	h := "<p>" + html.EscapeString(name+" "+text+" this invitation.") + "</p>"
	if note = strings.TrimSpace(note); note != "" {
		h = "<p>" + strings.ReplaceAll(html.EscapeString(note), "\n", "<br>") + "</p>" + h
	}
	_, err := a.Send(&Compose{Account: v.account.ID, To: []store.Person{{Name: org.Name, Email: org.Email, Type: "to"}}, Subject: word + ": " + v.Event.Title,
		HTML: h + details(v.Event), ReplyTo: msg, Cal: ics.String(), Method: "REPLY"}, 0)
	if err != nil {
		return fmt.Errorf("it is in your calendar, but the answer was not sent: %w", err)
	}
	return nil
}

func details(e *cal.Event) string {
	row := func(k, v string) string {
		if v == "" {
			return ""
		}
		return `<tr><td style="color:#666;padding:2px 14px 2px 0;vertical-align:top">` + k + `</td><td style="padding:2px 0">` + strings.ReplaceAll(html.EscapeString(v), "\n", "<br>") + `</td></tr>`
	}
	when := e.Text()
	if e.Rule != "" {
		when += " (repeats)"
	}
	return `<table style="font-family:Calibri,Arial,sans-serif;font-size:11pt;border-collapse:collapse">` + row("What", e.Title) + row("When", when) + row("Where", e.Where) + row("Notes", e.Notes) + `</table>`
}

// invite sends an event of mine to its guests.
func (a *App) invite(e *cal.Event, method string, only int64, to []cal.Guest) error {
	accounts := a.Accounts()
	if len(accounts) == 0 {
		return errors.New("add an e-mail account first")
	}
	ac := accounts[0]
	for _, x := range accounts {
		if x.ID == e.Account {
			ac = x
		}
	}
	if e.Organizer == nil {
		e.Organizer, e.Account = &cal.Guest{Name: ac.Name, Email: ac.Email}, ac.ID
		if method == "REQUEST" {
			if err := a.S.Tx(func(tx *sql.Tx) error { return putEvent(tx, e) }); err != nil {
				return err
			}
		}
	}
	x := *e
	x.Remind = -1
	x.Labels = nil
	var ics bytes.Buffer
	if err := cal.Write(&ics, method, []*cal.Event{&x}, a.Now(), only); err != nil {
		return err
	}
	c := &Compose{Account: ac.ID, Subject: e.Title, Cal: ics.String(), Method: method}
	switch {
	case method == "CANCEL":
		c.Subject = "Cancelled: " + e.Title
	case e.Seq > 0:
		c.Subject = "Updated: " + e.Title
	}
	for _, g := range to {
		if !strings.EqualFold(g.Email, ac.Email) {
			typ := "to"
			if g.Optional {
				typ = "cc"
			}
			c.To = append(c.To, store.Person{Name: g.Name, Email: g.Email, Type: typ})
		}
	}
	if len(c.To) == 0 {
		return nil
	}
	show := *e
	for _, ch := range e.Changes {
		if ch.At == only && only != 0 {
			show.Start, show.End, show.Rule = ch.Start, ch.End, ""
		}
	}
	if only != 0 && show.Rule != "" {
		show.Start, show.End, show.Rule = only, only+e.End-e.Start, ""
	}
	c.HTML = "<p>" + map[string]string{"REQUEST": "You are invited.", "CANCEL": "This event has been cancelled."}[method] + "</p>" + details(&show)
	_, err := a.Send(c, 0)
	return err
}

// calendarMail keeps the calendar up to date with mail that has come in.
func (a *App) calendarMail(m *store.Incoming) {
	if m.Folder == store.Spam || m.Folder == store.Trash {
		return
	}
	v := a.InviteIn(m)
	if v == nil || v.State == "over" && v.Method != "CANCEL" {
		return
	}
	from := func(g *cal.Guest) bool { return g != nil && strings.EqualFold(g.Email, m.From.Email) }
	changed := false
	a.S.Tx(func(tx *sql.Tx) error {
		old := eventByUID(tx, v.Event.UID)
		if old == nil && v.One != 0 {
			old = eventByUID(tx, oneUID(v.Event.UID, v.One))
		}
		switch v.Method {
		case "REQUEST":
			if old == nil { // an invitation from a stranger only shows on the message itself
				var n int
				tx.QueryRow(`SELECT sent FROM contacts WHERE email=?`, m.From.Email).Scan(&n)
				if n == 0 || !from(v.Event.Organizer) || v.Email == "" {
					return nil
				}
			} else if old.Mine == "" || v.State == "old" || !from(old.Organizer) {
				return nil
			}
			changed = true
			_, err := enter(tx, v, "")
			return err
		case "CANCEL":
			if old == nil || old.Mine == "" || !from(old.Organizer) || old.Seq > v.Event.Seq {
				return nil
			}
			changed = true
			if v.One != 0 && old.Rule != "" {
				x := *v.Event
				x.Cancelled = true
				old.Apply(&x, v.One)
			} else {
				old.Cancelled, old.Seq = true, v.Event.Seq
			}
			return putEvent(tx, old)
		case "REPLY":
			if old == nil || old.Mine != "" || v.One != 0 {
				return nil
			}
			for _, g := range v.Event.Guests {
				for i := range old.Guests {
					if strings.EqualFold(old.Guests[i].Email, g.Email) && strings.EqualFold(g.Email, m.From.Email) {
						old.Guests[i].Status = g.Status
						changed = true
					}
				}
			}
			if changed {
				return putEvent(tx, old)
			}
		}
		return nil
	})
	if changed {
		a.calChanged()
	}
}

// WriteCalendar writes everything as an iCalendar file.
func (a *App) WriteCalendar(w io.Writer) error {
	l, err := a.AllEvents()
	if err != nil {
		return err
	}
	return cal.Write(w, "", l, a.Now(), 0)
}

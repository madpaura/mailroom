package app

import (
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"mailroom/internal/cal"
	"mailroom/internal/mimex"
	"mailroom/internal/pst"
	"mailroom/internal/store"
)

func slotsOf(t *testing.T, a *App, from, to string) string {
	t.Helper()
	z := a.Zone()
	p := func(s string) int64 { x, _ := time.ParseInLocation("2006-01-02", s, z); return x.Unix() }
	l, err := a.Slots(p(from), p(to))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range l {
		out = append(out, s.Title+" "+time.Unix(s.Start, 0).In(z).Format("01-02 15:04"))
	}
	return strings.Join(out, ", ")
}

func TestCalendarEdits(t *testing.T) {
	a := setup(t)
	a.SetZone("Europe/Berlin")
	z := a.Zone()
	at := func(s string) int64 { x, _ := time.ParseInLocation("2006-01-02 15:04", s, z); return x.Unix() }
	make := func() *cal.Event {
		e, err := a.SaveEvent(&cal.Event{Title: "gym", Start: at("2026-03-23 18:00"), End: at("2026-03-23 19:00"), Zone: "Europe/Berlin", Rule: "FREQ=WEEKLY;COUNT=5", Remind: 10}, Edit{})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := make()
	if got := slotsOf(t, a, "2026-03-01", "2026-06-01"); got != "gym 03-23 18:00, gym 03-30 18:00, gym 04-06 18:00, gym 04-13 18:00, gym 04-20 18:00" {
		t.Error(got)
	}
	form := func(title, start, end string) *cal.Event {
		x := *a.CalEvent(e.ID)
		x.Title, x.Start, x.End = title, at(start), at(end)
		return &x
	}
	// one occurrence
	if _, err := a.SaveEvent(form("spa", "2026-04-07 10:00", "2026-04-07 11:00"), Edit{Scope: "one", At: at("2026-04-06 18:00")}); err != nil {
		t.Fatal(err)
	}
	a.DeleteEvent(e.ID, Edit{Scope: "one", At: at("2026-04-13 18:00")})
	if got := slotsOf(t, a, "2026-03-01", "2026-06-01"); got != "gym 03-23 18:00, gym 03-30 18:00, spa 04-07 10:00, gym 04-20 18:00" {
		t.Error(got)
	}
	// all, from the form of a later occurrence, across the change of the clocks
	if _, err := a.SaveEvent(form("run", "2026-03-31 07:00", "2026-03-31 08:00"), Edit{Scope: "all", At: at("2026-03-30 18:00")}); err != nil {
		t.Fatal(err)
	}
	if got := slotsOf(t, a, "2026-03-01", "2026-06-01"); got != "run 03-24 07:00, run 03-31 07:00, run 04-07 07:00, run 04-14 07:00, run 04-21 07:00" {
		t.Error(got)
	}
	// this and the following
	if _, err := a.SaveEvent(form("swim", "2026-04-07 09:00", "2026-04-07 10:00"), Edit{Scope: "following", At: at("2026-04-07 07:00")}); err != nil {
		t.Fatal(err)
	}
	if got := slotsOf(t, a, "2026-03-01", "2026-06-01"); got != "run 03-24 07:00, run 03-31 07:00, swim 04-07 09:00, swim 04-14 09:00, swim 04-21 09:00" {
		t.Error(got)
	}
	a.DeleteEvent(e.ID, Edit{Scope: "following", At: at("2026-03-31 07:00")})
	if got := slotsOf(t, a, "2026-03-01", "2026-04-01"); got != "run 03-24 07:00" {
		t.Error(got)
	}
	if l, err := a.FindEvents("SWI"); err != nil || len(l) != 1 {
		t.Error(l, err)
	}
	// reminders
	if l := a.alarms(at("2026-03-24 06:00")); len(l) != 1 || l[0].at != at("2026-03-24 06:50") {
		t.Errorf("%+v", l)
	}
	for _, bad := range []*cal.Event{{Start: 100, End: 50}, {Start: 100, End: 200, Rule: "FREQ=SECONDLY"}, {Start: 100, End: 200, AllDay: true}} {
		if _, err := a.SaveEvent(bad, Edit{}); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestTasksRepeat(t *testing.T) {
	a := setup(t)
	a.SetZone("Asia/Kolkata")
	a.Now = func() time.Time { return time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC) }
	k := &Task{Title: "Pay rent", Due: "2026-05-01", Rule: "FREQ=MONTHLY"}
	if err := a.SaveTask(k); err != nil {
		t.Fatal(err)
	}
	if a.TasksDue() != 1 {
		t.Error("not due")
	}
	k.Done = a.Now().Unix()
	if err := a.SaveTask(k); err != nil || k.Due != "2026-06-01" || k.Done != 0 {
		t.Error(k, err)
	}
	if l, _ := a.Tasks(false); len(l) != 1 || l[0].Due != "2026-06-01" || a.TasksDue() != 0 {
		t.Error(l)
	}
}

func TestOutlookAppointment(t *testing.T) {
	a := setup(t)
	a.SetZone("Asia/Kolkata")
	day := func(s string) time.Time { x, _ := time.Parse("2006-01-02 15:04", s); return x }
	m := &pst.Message{Subject: "Standup", Event: &pst.Event{UID: "X1", Zone: "Pacific Standard Time", Start: day("2016-08-02 15:00"), End: day("2016-08-02 15:30"), Busy: 2, Remind: 15,
		Recur: &pst.Recur{Rule: "FREQ=WEEKLY;BYDAY=TU", First: day("2016-08-02 00:00"), From: 8 * time.Hour, To: 8*time.Hour + 30*time.Minute, Until: day("2016-09-06 00:00"),
			Skipped: []time.Time{day("2016-08-09 00:00"), day("2016-08-23 00:00")}, Exception: []pst.Exception{{Day: day("2016-08-23 00:00"), Start: day("2016-08-23 09:00"), End: day("2016-08-23 09:30"), Subject: "Late", NewSubj: true}}}}}
	e := a.eventFromPST(m, "")
	for range 2 {
		tx, _ := addTx(a, e)
		_ = tx
	}
	if got := slotsOf(t, a, "2016-08-01", "2016-10-01"); got != "Standup 08-02 20:30, Standup 08-16 20:30, Late 08-23 21:30, Standup 08-30 20:30, Standup 09-06 20:30" {
		t.Error(got)
	}
	// an all-day event is a day, not a time: 9 March in India begins on 8 March in UTC
	b := a.eventFromPST(&pst.Message{Subject: "Holi", Event: &pst.Event{Start: day("2024-03-24 18:30"), End: day("2024-03-25 18:30"), AllDay: true, Remind: -1}}, "")
	if time.Unix(b.Start, 0).UTC().Format("2006-01-02 15:04") != "2024-03-25 00:00" || b.End-b.Start != 86400 {
		t.Error(b.Start)
	}
}

func addTx(a *App, e *cal.Event) (ok bool, err error) {
	err = a.S.Tx(func(tx *sql.Tx) error { ok, err = addImported(tx, e, nil); return err })
	return
}

func TestInvitations(t *testing.T) {
	a := setup(t)
	a.SetZone("Asia/Kolkata")
	now := time.Date(2026, 1, 5, 6, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return now }
	ac := &Account{Name: "Me", Email: "me@x.y"}
	if err := a.SaveAccount(ac); err != nil {
		t.Fatal(err)
	}
	ics := func(method, seq, start, extra string) string {
		return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nMETHOD:" + method + "\r\nBEGIN:VEVENT\r\nUID:M1\r\nSEQUENCE:" + seq + "\r\nSUMMARY:Plan\r\nORGANIZER:mailto:asha@x.y\r\nATTENDEE;PARTSTAT=NEEDS-ACTION:mailto:me@x.y\r\nDTSTART:" + start + "\r\nDURATION:PT1H\r\n" + extra + "END:VEVENT\r\nEND:VCALENDAR\r\n"
	}
	n := 0
	mail := func(from, method, body string) *store.Incoming {
		t.Helper()
		n++
		raw := "From: " + from + "\r\nTo: me@x.y\r\nSubject: Plan\r\nMessage-ID: <" + string(rune('a'+n)) + "@x>\r\nMIME-Version: 1.0\r\nContent-Type: multipart/alternative; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nhi\r\n--b\r\nContent-Type: text/calendar; method=" + method + "; charset=UTF-8\r\n\r\n" + body + "\r\n--b--\r\n"
		in, err := a.receive(ac, string(rune('a'+n)), []byte(raw), nil, false)
		if err != nil || in == nil {
			t.Fatal(err)
		}
		return in
	}
	one := mail("asha@x.y", "REQUEST", ics("REQUEST", "0", "20260107T050000Z", ""))
	if got := slotsOf(t, a, "2026-01-01", "2026-02-01"); got != "" {
		t.Error("an invitation from a stranger went into the calendar:", got)
	}
	v := a.InviteIn(one)
	if v == nil || v.State != "new" || v.Email != "me@x.y" {
		t.Fatalf("%+v", v)
	}
	if err := a.Answer(one.ID, 0, "accepted", "See you", false); err != nil {
		t.Fatal(err)
	}
	if got := slotsOf(t, a, "2026-01-01", "2026-02-01"); got != "Plan 01-07 10:30" {
		t.Error(got)
	}
	var sha, rcpt string
	a.S.QueryRow(`SELECT eml,rcpt FROM outbox`).Scan(&sha, &rcpt)
	raw, _ := os.ReadFile(a.S.FilePath(sha))
	m, err := mimex.Parse(raw)
	if err != nil || rcpt != `["asha@x.y"]` || m.Subject != "Accepted: Plan" || len(m.Parts) != 1 || !strings.HasPrefix(m.Parts[0].MIME, "text/calendar") {
		t.Fatal(err, rcpt, string(raw))
	}
	r, err := cal.Read(m.Parts[0].Data, time.UTC)
	if err != nil || r.Method != "REPLY" || len(r.Events) != 1 || r.Events[0].UID != "M1" || len(r.Events[0].Guests) != 1 || r.Events[0].Guests[0].Status != "accepted" {
		t.Errorf("%v %+v %s", err, r, m.Parts[0].Data)
		for _, e := range append(r.Events, r.Loose...) {
			t.Errorf("%+v", e)
		}
	}
	// moved by the organizer, then a forged cancellation, then the real one
	mail("asha@x.y", "REQUEST", ics("REQUEST", "1", "20260108T050000Z", ""))
	if got := slotsOf(t, a, "2026-01-01", "2026-02-01"); got != "Plan 01-08 10:30" {
		t.Error(got)
	}
	e := a.CalEvent(1)
	if e.Mine != "needs" {
		t.Error("the answer to the old time still counts:", e.Mine)
	}
	if err := a.Answer(one.ID, 0, "declined", "", true); err == nil {
		t.Error("answered an outdated invitation")
	}
	mail("eve@x.y", "CANCEL", ics("CANCEL", "9", "20260108T050000Z", ""))
	if a.CalEvent(1).Cancelled {
		t.Error("cancelled by somebody else")
	}
	mail("asha@x.y", "CANCEL", ics("CANCEL", "2", "20260108T050000Z", ""))
	if !a.CalEvent(1).Cancelled {
		t.Error("not cancelled")
	}

	// my own meeting
	mine, err := a.SaveEvent(&cal.Event{Title: "Demo", Start: now.Add(48 * time.Hour).Unix(), End: now.Add(49 * time.Hour).Unix(), Remind: 5, Guests: []cal.Guest{{Email: "bo@x.y"}}}, Edit{Tell: true})
	if err != nil {
		t.Fatal(err)
	}
	var d string
	a.S.QueryRow(`SELECT draft FROM outbox WHERE draft LIKE '%METHOD:REQUEST%'`).Scan(&d)
	c := Compose{}
	json.Unmarshal([]byte(d), &c)
	if c.Method != "REQUEST" || !strings.Contains(c.Cal, "ORGANIZER;CN=\"Me\":mailto:me@x.y") || strings.Contains(c.Cal, "VALARM") {
		t.Error(c.Cal)
	}
	reply := strings.Replace(c.Cal, "PARTSTAT=NEEDS-ACTION", "PARTSTAT=DECLINED", 1)
	mail("bo@x.y", "REPLY", strings.Replace(reply, "METHOD:REQUEST", "METHOD:REPLY", 1))
	if g := a.CalEvent(mine.ID).Guests[0]; g.Status != "declined" {
		t.Error(g)
	}
}

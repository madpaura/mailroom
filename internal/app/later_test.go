package app

import (
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

func TestSnoozeAndReminders(t *testing.T) {
	a := setup(t)
	now := time.Now().Truncate(time.Second)
	a.Now = func() time.Time { return now }
	add := func(folder int64, age time.Duration, subject, id, ref, from string) int64 {
		t.Helper()
		m := &store.Incoming{Folder: folder, Date: now.Add(-age), Subject: subject, Plain: subject, MessageID: id, InReplyTo: ref, From: store.Person{Email: from}}
		if err := a.S.Tx(func(tx *sql.Tx) error { return a.S.Insert(tx, m) }); err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	list := func(folder string, limit int) (out string) {
		t.Helper()
		var cur int64
		for {
			rows, next, err := a.S.List(folder, "", cur, limit, true)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range rows {
				out += r.Subject
				if r.Pin != "" {
					out += "*"
				}
				out += " "
			}
			if cur = next; next == 0 {
				return strings.TrimSpace(out)
			}
			out += "| "
		}
	}
	day := 24 * time.Hour
	old := add(store.Inbox, 9*day, "old", "<old@x>", "", "bob@x.y")
	for i, s := range []string{"a", "b", "c", "d"} {
		add(store.Inbox, time.Duration(i+1)*day, s, "", "", "bob@x.y")
	}
	snooze := func(id int64, d time.Duration) {
		t.Helper()
		a.S.Tx(func(tx *sql.Tx) error {
			if ok, err := Snooze(tx, id, store.Inbox, now.Add(d).Unix()); !ok || err != nil {
				t.Error(ok, err)
			}
			return nil
		})
	}
	snooze(old, time.Hour)
	if got := list("1", 10); got != "a b c d" {
		t.Error(got)
	}
	if got := list("8", 10); got != "old" {
		t.Error(got)
	}
	a.wakeDue()
	if got := list("8", 10); got != "old" {
		t.Error("woke too early")
	}
	now = now.Add(time.Hour)
	a.wakeDue()
	if got := list("1", 10); got != "old* a b c d" {
		t.Error(got)
	}
	// a day later it is one among the others, on whichever page that is
	add(store.Inbox, -time.Hour, "new", "", "", "bob@x.y")
	if got := list("1", 2); got != "new old* a | b c | d" {
		t.Error(got)
	}
	// a reply wakes the conversation
	snooze(old, day)
	raw := func(from, to, extra string) []byte {
		return []byte("From: " + from + "\r\nTo: me@x.y\r\nSubject: Re\r\nMessage-ID: <" + from + extra + ">\r\nIn-Reply-To: <" + to + ">\r\nReferences: <old@x> <mine@x>\r\n" + extra + "\r\nhi\r\n")
	}
	ac := &Account{ID: 1, Email: "me@x.y"}
	if _, err := a.receive(ac, "u1", raw("bob@x.y", "old@x", ""), nil, false); err != nil {
		t.Fatal(err)
	}
	if got := list("8", 10); got != "" {
		t.Error("still snoozed after a reply:", got)
	}

	// no reply
	sent := add(store.Sent, 0, "question", "<mine@x>", "<old@x>", "me@x.y")
	remind := func() {
		a.S.Tx(func(tx *sql.Tx) error { return Remind(tx, sent, now.Add(day).Unix()) })
	}
	waiting := func() (n int) {
		a.S.QueryRow(`SELECT (SELECT count(*) FROM followup)+10*(SELECT count(*) FROM pinned WHERE why='noreply')`).Scan(&n)
		return
	}
	remind()
	a.receive(ac, "u2", raw("bob@x.y", "mine@x", "Auto-Submitted: auto-replied\r\n"), nil, false)
	if waiting() != 1 {
		t.Error("an automatic answer ended the wait")
	}
	now = now.Add(2 * day)
	a.askDue()
	if waiting() != 10 || !strings.HasPrefix(list("1", 10), "question*") {
		t.Error(waiting(), list("1", 10))
	}
	a.receive(ac, "u3", raw("carl@x.y", "mine@x", ""), nil, false)
	if waiting() != 0 {
		t.Error("a reply did not end the reminder")
	}
}

func TestSendLater(t *testing.T) {
	a := setup(t)
	now := time.Now().Truncate(time.Second)
	a.Now = func() time.Time { return now }
	ac := &Account{Name: "Me", Email: "me@x.y"}
	if err := a.SaveAccount(ac); err != nil {
		t.Fatal(err)
	}
	c := &Compose{Account: ac.ID, To: []store.Person{{Email: "b@x.y", Type: "to"}}, Subject: "Later", HTML: "hello"}
	if _, err := a.SendLater(c, now.Add(-time.Minute)); err == nil {
		t.Error("accepted a time in the past")
	}
	id, err := a.SendLater(c, now.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	r, err := a.S.Row(id)
	if err != nil || r.At != now.Add(48*time.Hour).Unix() {
		t.Error(r.At, err)
	}
	now = now.Add(48 * time.Hour)
	n, err := a.rewrite(id)
	if err != nil || n == id {
		t.Fatal(n, err)
	}
	if _, err := a.S.Row(id); err == nil {
		t.Error("the message is in the outbox twice")
	}
	var sha string
	a.S.QueryRow(`SELECT eml FROM outbox WHERE msg=?`, n).Scan(&sha)
	b, _ := os.ReadFile(a.S.FilePath(sha))
	m, err := mimex.Parse(b)
	if err != nil || m.Date.Unix() != now.Unix() {
		t.Error("date", m.Date, "want", now)
	}
	if again, err := a.rewrite(n); again != n || err != nil {
		t.Error("written twice", again, err)
	}
	if u, err := a.Unsend(n); err != nil || u.Subject != "Later" || u.Later {
		t.Error(u, err)
	}
}

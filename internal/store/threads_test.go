package store

import (
	"database/sql"
	"testing"
	"time"
)

func TestSubjectKey(t *testing.T) {
	for in, want := range map[string]string{"RE: Fwd:  Budget  2026": "budget 2026", "AW: [EXTERNAL] Re[2]: x": "x", "Report: done": "report: done", "Re:": "", "Reply needed": "reply needed", "[JIRA-1] a": "[jira-1] a"} {
		if got := SubjectKey(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func threadStore(t *testing.T) (*Store, func(n int, id, subject, refs string) *Incoming, func() []string) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	add := func(n int, id, subject, refs string) *Incoming {
		m := &Incoming{Folder: Inbox, Date: time.Unix(int64(1700000000+n*60), 0), MessageID: id, Subject: subject, InReplyTo: refs, From: Person{Name: id, Email: id}}
		if err := s.Tx(func(tx *sql.Tx) error { return s.Insert(tx, m) }); err != nil {
			t.Fatal(err)
		}
		return m
	}
	return s, add, func() (out []string) {
		l, _, err := s.List("1", "", 0, 50, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range l {
			out = append(out, r.FromName)
		}
		return
	}
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDifferentSubjectsStayApart(t *testing.T) {
	_, add, list := threadStore(t)
	add(1, "a@x", "Lunch", "")
	add(2, "b@x", "Re: Lunch", "<a@x>")
	add(3, "c@x", "Invoice 17", "<a@x>") // a new subject written as an answer
	add(4, "d@x", "RE: Invoice 17", "<c@x> <a@x>")
	add(5, "e@x", "Invoice 18", "<a@x>")
	if got := list(); !same(got, []string{"e@x", "d@x", "b@x"}) {
		t.Error(got)
	}
}

func TestLateLinkJoinsConversations(t *testing.T) {
	_, add, list := threadStore(t)
	add(1, "a@x", "Plan", "")
	add(2, "b@x", "Re: Plan", "<lost@x>")
	add(3, "c@x", "Re: Plan", "<a@x> <lost@x>")
	add(4, "d@x", "Re: Plan", "<b@x>")
	add(5, "e@x", "Re: Plan", "<lost@x>")
	if got := list(); !same(got, []string{"e@x"}) {
		t.Error(got)
	}
}

func TestOldConversationsAreSplit(t *testing.T) {
	s, add, list := threadStore(t)
	a := add(1, "a@x", "Lunch", "")
	add(2, "b@x", "Invoice 17", "")
	add(3, "c@x", "Re: Invoice 17", "<b@x>")
	add(4, "d@x", "Re: Lunch", "<a@x>")
	// as the first version stored them
	s.Exec(`UPDATE messages SET conv=?`, a.ID)
	s.Exec(`DELETE FROM threads`)
	for _, id := range []string{"a@x", "b@x", "c@x", "d@x"} {
		s.Exec(`INSERT INTO threads VALUES(?,?)`, Hash(id), a.ID)
	}
	s.Exec(`DELETE FROM settings`)
	if got := list(); !same(got, []string{"d@x"}) {
		t.Fatal(got)
	}
	for range 2 {
		if _, err := s.SplitThreads(); err != nil {
			t.Fatal(err)
		}
		if got := list(); !same(got, []string{"d@x", "c@x"}) {
			t.Fatal(got)
		}
	}
	add(5, "e@x", "Re: Invoice 17", "<c@x>")
	add(6, "f@x", "Re: Lunch", "<d@x>")
	if got := list(); !same(got, []string{"f@x", "e@x"}) {
		t.Error(got)
	}
}

func TestNewMailBeatsOldPin(t *testing.T) {
	s, add, list := threadStore(t)
	a := add(1, "a@x", "Lunch", "")
	add(5, "z@x", "Other", "")
	s.Exec(`INSERT INTO pinned VALUES(?,?,?,'snoozed')`, a.ID, Inbox, 1700000000+3*60)
	add(9, "b@x", "Re: Lunch", "<a@x>")
	if got := list(); !same(got, []string{"b@x", "z@x"}) {
		t.Error(got)
	}
}

func TestOwnMailInTheInboxStandsAlone(t *testing.T) {
	s, add, list := threadStore(t)
	a := add(1, "a@x", "Approval", "")
	b := add(2, "b@x", "Approval", "<a@x>")
	add(3, "c@x", "RE: Approval", "<a@x>")
	add(4, "d@x", "RE: Approval", "<b@x>")
	s.Exec(`INSERT INTO accounts VALUES(1,'{"email":"Me@x"}')`)
	s.Exec(`UPDATE messages SET from_email='me@X' WHERE id IN (?,?)`, a.ID, b.ID)
	if got := list(); !same(got, []string{"d@x"}) {
		t.Fatal(got)
	}
	s.Exec(`UPDATE settings SET v='2' WHERE k='threads'`)
	if _, err := s.SplitThreads(); err != nil {
		t.Fatal(err)
	}
	if got := list(); !same(got, []string{"d@x", "b@x", "a@x"}) {
		t.Fatal(got)
	}
	add(5, "e@x", "Re: Approval", "<c@x> <a@x>")
	if got := list(); !same(got, []string{"e@x", "b@x", "a@x"}) {
		t.Error(got)
	}
}

package app

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"mailroom/internal/store"
)

func TestSearchInsideAttachments(t *testing.T) {
	a := setup(t)
	pdf, err := os.ReadFile("../filetext/testdata/a.pdf")
	if err != nil {
		t.Fatal(err)
	}
	sha, n, _ := a.S.SaveFile(bytes.NewReader(pdf))
	add := func(subject, html string) int64 {
		m := &store.Incoming{Folder: store.Inbox, Date: time.Now(), Subject: subject, HTML: html, Plain: "please pay acme", From: store.Person{Name: "Bob", Email: "bob@x.y"},
			To: []store.Person{{Name: "Carla", Email: "c@x.y", Type: "to"}}, Files: []store.File{{Name: "scan.pdf", MIME: "application/pdf", Size: n, SHA: sha}}}
		if err := a.S.Tx(func(tx *sql.Tx) error { return a.S.Insert(tx, m) }); err != nil {
			t.Fatal(err)
		}
		return m.ID
	}
	one := add("one", "<p>please pay <b>acme</b></p>")
	gone := add("two", "<p>x</p>")
	find := func(q string, want int) []store.Row {
		t.Helper()
		p := a.S.Parse(q)
		rows, _, err := a.S.Search(p, 0, 10, false)
		if err != nil || len(rows) != want {
			t.Errorf("%s: %d results, want %d (%v)", q, len(rows), want, err)
		}
		for i := range rows {
			a.S.MatchSnippet(&rows[i], p.Terms)
		}
		return rows
	}
	find("zebrafish ", 0)
	a.S.Tx(func(tx *sql.Tx) error { return a.S.Delete(tx, []int64{gone}) })
	if n, err := a.readFiles(context.Background(), 10); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if a.S.QueueLen() != 0 {
		t.Error("still queued")
	}
	if r := find("zebrafish ", 1); r[0].ID != one || r[0].InFile != "scan.pdf" {
		t.Errorf("%+v", r)
	}
	// words of the message and of the file together, and everything that worked before
	if r := find("acme 4711 ", 1); r[0].InFile != "scan.pdf" {
		t.Errorf("%+v", r)
	}
	for _, q := range []string{"subject:one ", "from:bob ", "to:carla ", "filename:scan ", "acme "} {
		find(q, 1)
	}
	find("-zebrafish ", 0)
	a.S.Tx(func(tx *sql.Tx) error { return a.S.Delete(tx, []int64{one}) })
	find("zebrafish ", 0)
}

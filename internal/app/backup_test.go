package app

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mailroom/internal/store"
)

func addMail(t *testing.T, a *App, subject, file string) (int64, string) {
	t.Helper()
	sha, n, err := a.S.SaveFile(strings.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	m := &store.Incoming{Folder: store.Inbox, Date: time.Now(), Subject: subject, Text: "text of " + subject, Unread: true,
		Files: []store.File{{Name: "a.txt", MIME: "text/plain", Size: n, SHA: sha}}}
	if err := a.S.Tx(func(tx *sql.Tx) error { return a.S.Insert(tx, m) }); err != nil {
		t.Fatal(err)
	}
	return m.ID, sha
}

func TestBackupAndRestore(t *testing.T) {
	a := setup(t)
	dir := t.TempDir()
	if err := a.SetBackup(true, filepath.Join(a.S.Dir, "files"), "02:30", 2); err == nil {
		t.Error("a folder inside the data folder was accepted")
	}
	if err := a.SetBackup(true, dir, "02:30", 2); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	day := time.Date(2026, 1, 1, 2, 30, 0, 0, time.Local)
	run := func(n int) {
		t.Helper()
		if _, err := a.backup(ctx, a.backupSaved(), day.AddDate(0, 0, n)); err != nil {
			t.Fatal(err)
		}
	}
	id, one := addMail(t, a, "first", "file one")
	run(0)
	_, two := addMail(t, a, "second", "file two")
	a.S.Tx(func(tx *sql.Tx) error { return a.S.Delete(tx, []int64{id}) })
	os.Remove(a.S.FilePath(one))
	a.S.Exec(`INSERT INTO outbox(msg,send_at,eml,rcpt,account) VALUES(1,5,'','[]',1)`)
	run(1)
	if _, err := os.Stat(contentPath(dir, one)); err != nil {
		t.Error("a file the first night still needs was removed")
	}
	os.WriteFile(filepath.Join(dir, "files", one[:2], "note.txt"), nil, 0o600)

	back := func(day string, want string, sha string) *store.Store {
		t.Helper()
		data := t.TempDir()
		os.WriteFile(filepath.Join(data, "mail.db"), []byte("old"), 0o600)
		if err := Restore(dir, data, day, t.Logf); err != nil {
			t.Fatal(err)
		}
		if l, _ := filepath.Glob(filepath.Join(data, "mail.db.before-restore-*")); len(l) != 1 {
			t.Error("the old database was not kept", l)
		}
		s, err := store.Open(data)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		rows, _, err := s.Search(s.Parse("text"), 0, 10, false)
		if err != nil || len(rows) != 1 || rows[0].Subject != want {
			t.Errorf("restored %+v %v, want %s", rows, err, want)
		}
		if _, err := os.Stat(s.FilePath(sha)); err != nil {
			t.Error("the attachment did not come back")
		}
		x, _ := os.ReadFile(filepath.Join(a.S.Dir, "secret.key"))
		y, _ := os.ReadFile(filepath.Join(data, "secret.key"))
		if string(x) != string(y) || len(x) == 0 {
			t.Error("the key did not come back")
		}
		return s
	}
	back("2026-01-01", "first", one)
	s := back("", "second", two)
	var at int64
	if s.QueryRow(`SELECT send_at FROM outbox`).Scan(&at); at != giveUp {
		t.Error("restored outgoing mail would be sent again")
	}
	if err := Restore(dir, t.TempDir(), "2025-01-01", t.Logf); err == nil {
		t.Error("restored a day that does not exist")
	}

	run(2) // now the first night is dropped, and with it the only mention of file one
	if _, err := os.Stat(contentPath(dir, one)); !os.IsNotExist(err) {
		t.Error("a file nothing needs any more was kept")
	}
	if n := len(snapshots(dir)); n != 2 {
		t.Error("kept", n)
	}
	os.Remove(filepath.Join(dir, backupMark)) // the disk is not mounted
	if err := a.RunBackup(); err == nil || a.Backup().Error == "" {
		t.Error("backed up into a folder that is not the backup disk")
	}
}

func TestBackupDue(t *testing.T) {
	at := func(d, h, m int) time.Time { return time.Date(2026, 3, d, h, m, 0, 0, time.Local) }
	for _, c := range []struct {
		done, tried, now time.Time
		want             bool
	}{
		{at(1, 2, 30), at(1, 2, 30), at(1, 20, 0), false},
		{at(1, 2, 30), at(1, 2, 30), at(2, 2, 29), false},
		{at(1, 2, 30), at(1, 2, 30), at(2, 2, 30), true},
		{at(1, 2, 30), at(1, 2, 30), at(4, 9, 0), true},   // was off
		{at(1, 2, 30), at(2, 2, 30), at(2, 2, 50), false}, // failed just now
		{at(1, 2, 30), at(2, 2, 30), at(2, 3, 50), true},  // try again
		{at(1, 20, 0), at(1, 20, 0), at(2, 2, 31), true},  // by hand the evening before
	} {
		b := Backup{On: true, At: "02:30", Done: c.done.Unix(), Tried: c.tried.Unix()}
		if b.due(c.now) != c.want {
			t.Errorf("%+v", c)
		}
	}
}

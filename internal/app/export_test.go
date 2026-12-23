package app

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"mailroom/internal/pst"
	"mailroom/internal/store"
)

type item struct {
	path string
	m    pst.Message
}

func makePST(t *testing.T, name string, items ...item) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	w, err := pst.Create(p, "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range items {
		x.m.Importance = 1
		if err := w.Add(w.Folder(strings.Split(x.path, "/")), &x.m, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Finish(); err != nil {
		t.Fatal(err)
	}
	return p
}

func runImport(t *testing.T, a *App, path string, dedupe bool) Job {
	t.Helper()
	if err := a.Import(path, true, dedupe, false, false); err != nil {
		t.Fatal(err)
	}
	n := len(a.Jobs())
	wait(t, "import", func() bool { s := a.Jobs()[n-1].State; return s == "done" || s == "failed" })
	j := a.Jobs()[n-1]
	if j.State != "done" || j.Unreadable > 0 {
		t.Fatalf("%+v", j)
	}
	return j
}

// contents lists what is stored as "folder: subject", sorted.
func contents(t *testing.T, a *App) []string {
	t.Helper()
	paths, _ := a.outlookPaths()
	rs, err := a.S.Query(`SELECT folder,subject FROM messages`)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	out := []string{}
	for rs.Next() {
		var f int64
		var s string
		rs.Scan(&f, &s)
		out = append(out, strings.Join(paths[f], "/")+": "+s)
	}
	sort.Strings(out)
	return out
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

var (
	day = time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	bob = pst.Address{Name: "Bob", Email: "bob@example.com"}
	ann = []pst.Address{{Name: "Ann", Email: "ann@example.com", Type: 1}}
)

func with(id, subject, text string) pst.Message {
	return pst.Message{MessageID: id, Subject: subject, From: bob, To: ann, Date: day, Text: text}
}

func dupFiles(t *testing.T) (string, string) {
	flagged := with("<1@x>", "hello", "one")
	flagged.Flagged, flagged.Categories = true, []string{"Blue"}
	later := with("", "no id", "same")
	later.Date = day.Add(time.Second)
	longer := with("", "no id", "not the same")
	one := makePST(t, "one.pst",
		item{"Inbox", flagged}, item{"Projects/Apollo", with("<1@x>", "hello", "one")}, item{"Deleted Items", with("<1@x>", "hello", "one")},
		item{"Inbox", with("<2@x>", "to myself", "x")}, item{"Sent Items", with("<2@x>", "to myself", "x")},
		item{"Inbox", with("", "no id", "same")}, item{"Archive", with("", "no id", "same")}, item{"Inbox", later}, item{"Inbox", longer},
		item{"Drafts", with("", "draft", "d")}, item{"Drafts/Old", with("", "draft", "d")},
		item{"Deleted Items", with("<3@x>", "thrown away", "x")})
	two := makePST(t, "two.pst",
		item{"Inbox", with("<1@x>", "hello", "one")}, item{"Backup/Old", with("<2@x>", "to myself", "x")},
		item{"Inbox", with("<3@x>", "thrown away", "x")}, item{"Inbox", with("<4@x>", "new", "x")}, item{"Inbox", with("<4@x>", "[list] new", "x")})
	return one, two
}

var deduped = []string{"Projects/Apollo: hello", "Inbox: to myself", "Sent Items: to myself", "Archive: no id", "Inbox: no id", "Inbox: no id",
	"Drafts: draft", "Drafts/Old: draft", "Deleted Items: thrown away", "Inbox: thrown away", "Inbox: new", "Inbox: [list] new"}

func TestImportLeavesOutDuplicates(t *testing.T) {
	a := setup(t)
	go a.importLoop()
	one, two := dupFiles(t)
	j := runImport(t, a, one, true)
	if j.Added != 9 || j.Duplicates != 3 || j.Total != 12 {
		t.Errorf("%+v", j)
	}
	if j = runImport(t, a, two, true); j.Added != 3 || j.Duplicates != 2 {
		t.Errorf("%+v", j)
	}
	same(t, "after both files", contents(t, a), deduped...)
	for _, p := range []string{one, two} {
		if j = runImport(t, a, p, true); j.Added != 0 {
			t.Errorf("importing again added %d", j.Added)
		}
	}
	var id int64
	a.S.QueryRow(`SELECT id FROM messages WHERE subject='hello'`).Scan(&id)
	if m, err := a.S.Load(id); err != nil || !m.Starred || strings.Join(m.Labels, ",") != "Blue" {
		t.Errorf("the kept copy lost the star or label: %+v %v", m, err)
	}
}

func TestRemoveDuplicatesAlreadyStored(t *testing.T) {
	a := setup(t)
	go a.importLoop()
	one, two := dupFiles(t)
	runImport(t, a, one, false)
	runImport(t, a, two, false)
	if n := len(contents(t, a)); n != 16 {
		t.Fatal("stored", n)
	}
	// Copies of "hello", "no id" and "to myself" are extra; those already in Trash stay there.
	if _, left, err := a.Duplicates(false); left != 3 || err != nil {
		t.Fatal(left, err)
	}
	if moved, left, err := a.Duplicates(true); moved != 3 || left != 0 || err != nil {
		t.Fatal(moved, left, err)
	}
	var id int64
	a.S.QueryRow(`SELECT m.id FROM messages m JOIN folders f ON f.id=m.folder WHERE subject='hello' AND f.name='Apollo'`).Scan(&id)
	if m, err := a.S.Load(id); err != nil || !m.Starred || strings.Join(m.Labels, ",") != "Blue" {
		t.Errorf("the kept copy lost the star or label: %+v %v", m, err)
	}
	a.S.Tx(func(tx *sql.Tx) error { _, err := tx.Exec(`DELETE FROM messages WHERE folder=7`); return err })
	got := strings.Join(contents(t, a), "\n")
	for _, s := range []string{"Projects/Apollo: hello", "Backup/Old: to myself", "Sent Items: to myself", "Inbox: thrown away"} {
		if strings.Count(got, s) != 1 {
			t.Errorf("%q is not there once:\n%s", s, got)
		}
	}
	if _, left, _ := a.Duplicates(false); left != 0 {
		t.Error(left, "left")
	}
}

// state is every stored detail of every message, to compare two mailboxes.
func state(t *testing.T, a *App) map[string]int {
	t.Helper()
	paths, _ := a.outlookPaths()
	rs, err := a.S.Query(`SELECT id FROM messages`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for rs.Next() {
		var id int64
		rs.Scan(&id)
		ids = append(ids, id)
	}
	rs.Close()
	out := map[string]int{}
	for _, id := range ids {
		m, err := a.S.Load(id)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ReplaceAll(m.Text, "\r\n", "\n")
		var files, to []string
		for _, f := range m.Files {
			files = append(files, fmt.Sprint(f.Name, f.MIME, f.Size, f.CID, f.Inline, f.SHA))
		}
		for _, p := range m.To {
			to = append(to, fmt.Sprint(p.Type, p.Name, p.Email))
		}
		sort.Strings(to)
		sort.Strings(m.Labels)
		if m.From.Name == "" {
			m.From.Name = m.From.Email
		}
		out[fmt.Sprintf("%v %d %q %q %q %v|%v|%q|%q|%q|%q|%v%v%v%v%d|%v|%v", paths[m.Folder], m.Date.Unix(), m.Subject, m.From.Name, m.From.Email, to, files,
			fmt.Sprint(store.Hash(m.HTML)), fmt.Sprint(store.Hash(text)), strings.TrimSpace(m.Headers), store.NormID(m.MessageID), m.Unread, m.Starred, m.Replied, m.Forwarded, m.Importance, m.Labels, len(m.Files))]++
	}
	return out
}

func TestExportAndImportAgainIsTheSame(t *testing.T) {
	a := setup(t)
	go a.importLoop()
	if p := os.Getenv("MAILROOM_TEST_PST"); p != "" {
		runImport(t, a, p, false)
	}
	one, two := dupFiles(t)
	runImport(t, a, one, false)
	runImport(t, a, two, false)
	rs, _ := a.S.Query(`SELECT id FROM messages`)
	var ids []int64
	for rs.Next() {
		var id int64
		rs.Scan(&id)
		ids = append(ids, id)
	}
	rs.Close()
	if err := a.StartExport("All", ids); err != nil {
		t.Fatal(err)
	}
	job := func() Export { a.mu.Lock(); defer a.mu.Unlock(); return *a.export }
	wait(t, "export", func() bool { return job().State != "running" })
	if j := job(); j.State != "done" || j.Skipped != 0 {
		t.Fatalf("%+v", j)
	}
	files := a.Exports()["files"].([]ExportFile)
	if len(files) != 1 {
		t.Fatal(files)
	}
	b := setup(t)
	go b.importLoop()
	runImport(t, b, a.ExportPath(files[0].Name), false)
	x, y := state(t, a), state(t, b)
	bad := 0
	for k, n := range x {
		if y[k] != n && bad < 5 {
			bad++
			t.Errorf("lost or changed: %.900s", k)
		}
	}
	for k, n := range y {
		if x[k] != n && bad < 10 {
			bad++
			t.Errorf("came back different: %.900s", k)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(a.exportDir(), "*.part")); len(left) > 0 {
		t.Error("left behind", left)
	}
	for _, n := range []string{"../mail.db", "x/../../mail.db", "", ".pst"} {
		if a.ExportPath(n) != "" {
			t.Error("reachable:", n)
		}
	}
}

func TestLargeExportIsSplit(t *testing.T) {
	was := pst.MaxFile
	pst.MaxFile = 3 << 20
	defer func() { pst.MaxFile = was }()
	a := setup(t)
	go a.importLoop()
	const n = 300
	var ids []int64
	a.S.Tx(func(tx *sql.Tx) error {
		for i := range n {
			sha, size, err := a.S.SaveFile(strings.NewReader(fmt.Sprint(i) + strings.Repeat("0123456789", 3000)))
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				os.Remove(a.S.FilePath(sha))
			}
			m := &store.Incoming{Folder: store.Inbox, Date: day.Add(time.Duration(i) * time.Hour), Subject: fmt.Sprint("n", i), MessageID: fmt.Sprint("<", i, "@x>"), Text: "hi",
				Files: []store.File{{Name: "a.bin", MIME: "application/octet-stream", Size: size, SHA: sha}}}
			if err := a.S.Insert(tx, m); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, m.ID)
		}
		return nil
	})
	if err := a.StartExport("Big", ids); err != nil {
		t.Fatal(err)
	}
	job := func() Export { a.mu.Lock(); defer a.mu.Unlock(); return *a.export }
	wait(t, "export", func() bool { return job().State != "running" })
	if j := job(); j.State != "done" || j.Skipped != 0 || j.Missing != 1 {
		t.Fatalf("%+v", j)
	}
	files := a.Exports()["files"].([]ExportFile)
	b := setup(t)
	go b.importLoop()
	added := 0
	for i, f := range files {
		if f.Size > pst.MaxFile || !strings.Contains(f.Name, fmt.Sprintf("part %02d of %02d", i+1, len(files))) {
			t.Error(f)
		}
		added += runImport(t, b, a.ExportPath(f.Name), true).Added
	}
	if len(files) < 3 || added != n {
		t.Error(len(files), "files with", added, "messages")
	}
}

package app

import (
	"bufio"
	"database/sql"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

type fakePOP struct {
	mu   sync.Mutex
	msgs map[string]string // uid -> raw
	del  []string
}

func (f *fakePOP) serve(t *testing.T) Server {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go f.handle(c)
		}
	}()
	return Server{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Security: "none", User: "me", Pass: "secret"}
}

func (f *fakePOP) handle(c net.Conn) {
	defer c.Close()
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for u := range f.msgs {
		ids = append(ids, u)
	}
	// uid order is the arrival order
	for i := range ids {
		for j := i + 1; j < len(ids); j++ {
			if ids[j] < ids[i] {
				ids[i], ids[j] = ids[j], ids[i]
			}
		}
	}
	r := bufio.NewReader(c)
	fmt.Fprint(c, "+OK hi\r\n")
	var del []string
	for {
		l, err := r.ReadString('\n')
		if err != nil {
			return
		}
		p := strings.Fields(l)
		switch p[0] {
		case "PASS":
			if p[1] != "secret" {
				fmt.Fprint(c, "-ERR wrong password\r\n")
				continue
			}
			fmt.Fprint(c, "+OK\r\n")
		case "UIDL":
			fmt.Fprint(c, "+OK\r\n")
			for i, u := range ids {
				fmt.Fprintf(c, "%d %s\r\n", i+1, u)
			}
			fmt.Fprint(c, ".\r\n")
		case "RETR", "DELE":
			var n int
			fmt.Sscan(p[1], &n)
			if p[0] == "DELE" {
				del = append(del, ids[n-1])
				fmt.Fprint(c, "+OK\r\n")
				continue
			}
			fmt.Fprint(c, "+OK\r\n")
			for _, x := range strings.Split(strings.TrimSuffix(f.msgs[ids[n-1]], "\r\n"), "\r\n") {
				if strings.HasPrefix(x, ".") {
					x = "." + x
				}
				fmt.Fprint(c, x+"\r\n")
			}
			fmt.Fprint(c, ".\r\n")
		case "QUIT":
			for _, u := range del {
				delete(f.msgs, u)
				f.del = append(f.del, u)
			}
			fmt.Fprint(c, "+OK\r\n")
			return
		default:
			fmt.Fprint(c, "+OK\r\n")
		}
	}
}

type fakeSMTP struct {
	mu   sync.Mutex
	got  []string
	rcpt [][]string
	deny string
}

func (f *fakeSMTP) serve(t *testing.T) Server {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				fmt.Fprint(c, "220 hi\r\n")
				var rc []string
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					u := strings.ToUpper(l)
					switch {
					case strings.HasPrefix(u, "EHLO"):
						fmt.Fprint(c, "250-x\r\n250 AUTH LOGIN\r\n")
					case strings.HasPrefix(u, "AUTH"):
						fmt.Fprint(c, "334 VXNlcm5hbWU6\r\n")
						r.ReadString('\n')
						fmt.Fprint(c, "334 UGFzc3dvcmQ6\r\n")
						r.ReadString('\n')
						fmt.Fprint(c, "235 ok\r\n")
					case strings.HasPrefix(u, "RCPT"):
						f.mu.Lock()
						deny := f.deny
						f.mu.Unlock()
						if deny != "" {
							fmt.Fprint(c, deny+"\r\n")
							continue
						}
						rc = append(rc, strings.TrimSpace(l[8:]))
						fmt.Fprint(c, "250 ok\r\n")
					case strings.HasPrefix(u, "DATA"):
						fmt.Fprint(c, "354 go\r\n")
						var b strings.Builder
						for {
							x, _ := r.ReadString('\n')
							if x == ".\r\n" {
								break
							}
							b.WriteString(x)
						}
						f.mu.Lock()
						f.got, f.rcpt = append(f.got, b.String()), append(f.rcpt, rc)
						f.mu.Unlock()
						fmt.Fprint(c, "250 ok\r\n")
					case strings.HasPrefix(u, "QUIT"):
						fmt.Fprint(c, "221 bye\r\n")
						return
					default:
						fmt.Fprint(c, "250 ok\r\n")
					}
				}
			}()
		}
	}()
	return Server{Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Security: "none", User: "me", Pass: "secret"}
}

func setup(t *testing.T) *App {
	store.PlainText = mimex.Text
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	a, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func raw(id, from, subj, extra, body string) string {
	return "Message-ID: <" + id + ">\r\nFrom: " + from + "\r\nTo: Me <me@home.test>\r\nSubject: " + subj + "\r\nDate: Mon, 02 Nov 2026 10:00:00 +0000\r\n" + extra + "\r\n" + body + "\r\n"
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out waiting for " + what)
}

func folderOf(t *testing.T, a *App, subj string) int64 {
	t.Helper()
	var f int64
	if err := a.S.QueryRow(`SELECT folder FROM messages WHERE subject=?`, subj).Scan(&f); err != nil {
		t.Fatalf("%s: %v", subj, err)
	}
	return f
}

func TestReceiveRulesForwardAndSend(t *testing.T) {
	a := setup(t)
	pop := &fakePOP{msgs: map[string]string{"a1": raw("old@x", "Old <old@x.test>", "Invoice from before", "", "history")}}
	smtp := &fakeSMTP{}
	ac := &Account{Name: "Me", Email: "me@home.test", Receive: true, POP: pop.serve(t), SMTP: smtp.serve(t), KeepOnPOP: true}
	if err := a.SaveAccount(ac); err != nil {
		t.Fatal(err)
	}
	if x := a.Account(ac.ID); x.POP.Pass != "" || x.POP.Secret == "" || strings.Contains(x.POP.Secret, "secret") {
		t.Fatal("password is not encrypted at rest")
	}
	var bills int64
	a.S.Tx(func(tx *sql.Tx) error { bills, _ = store.EnsureFolder(tx, 0, []string{"Bills"}); return nil })
	a.SaveRule(&Rule{Name: "bills", Enabled: true, Conds: []Cond{{"subject", "contains", "invoice, receipt"}, {"from", "lacks", "spammer"}},
		Actions: []Action{{"move", fmt.Sprint(bills)}, {"label", "Money"}, {"star", ""}, {"forward", "boss@work.test"}, {"stop", ""}}})
	a.SaveRule(&Rule{Name: "never reached", Enabled: true, Conds: []Cond{{"subject", "contains", "invoice"}}, Actions: []Action{{"trash", ""}}})
	go a.sendLoop()

	if n, err := a.Sync(ac.ID); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if folderOf(t, a, "Invoice from before") != bills {
		t.Error("rule did not file the message")
	}
	pop.mu.Lock()
	pop.msgs["a2"] = raw("new@x", "Shop <shop@x.test>", "Invoice 42", "Content-Type: text/html; charset=utf-8\r\n", "<p>Zebra <b>caf=C3=A9</b></p>\r\n..dots\r\n.\r\nend")
	pop.msgs["a2"] = strings.Replace(pop.msgs["a2"], "\r\n\r\n", "\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", 1)
	pop.msgs["a3"] = raw("loop@x", "Bot <bot@x.test>", "Receipt auto", "Auto-Submitted: auto-generated\r\n", "x")
	pop.msgs["a4"] = raw("plain@x", "Ann <ann@x.test>", "Hello there", "", "just text")
	pop.mu.Unlock()
	if n, err := a.Sync(ac.ID); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	if n, _ := a.Sync(ac.ID); n != 0 {
		t.Error("messages were fetched twice")
	}
	if folderOf(t, a, "Hello there") != store.Inbox {
		t.Error("unmatched mail left the inbox")
	}
	wait(t, "forward", func() bool { smtp.mu.Lock(); defer smtp.mu.Unlock(); return len(smtp.got) == 1 })
	time.Sleep(100 * time.Millisecond)
	smtp.mu.Lock()
	if len(smtp.got) != 1 || smtp.rcpt[0][0] != "<boss@work.test>" && !strings.Contains(smtp.rcpt[0][0], "boss@work.test") {
		t.Errorf("only the new invoice should be forwarded, got %d %v", len(smtp.got), smtp.rcpt)
	}
	m, err := mimex.Parse([]byte(smtp.got[0]))
	smtp.mu.Unlock()
	if err != nil || m.Subject != "Fwd: Invoice 42" || m.Get("X-Mailroom-Forwarded") == "" || !strings.Contains(m.HTML, "<b>café</b>") || m.Get("Reply-To") != "<shop@x.test>" && !strings.Contains(m.Get("Reply-To"), "shop@x.test") {
		t.Errorf("forward is wrong: %v %q %q %q", err, m.Subject, m.HTML, m.Get("Reply-To"))
	}
	rows, _, err := a.S.Search(a.S.Parse("zebra cafe label:money is:starred from:shop"), 0, 10, true)
	if err != nil || len(rows) != 1 || rows[0].Subject != "Invoice 42" {
		t.Errorf("search: %v %v", rows, err)
	}
	if len(pop.del) != 0 {
		t.Error("mail was deleted although the account keeps it on the server")
	}

	// Switch to removing mail from the server; the saved password must survive.
	ac2 := a.Account(ac.ID).Public()
	ac2.KeepOnPOP = false
	a.SaveAccount(ac2)
	if _, err := a.Sync(ac.ID); err != nil {
		t.Fatal(err)
	}
	pop.mu.Lock()
	if len(pop.msgs) != 0 {
		t.Error("mail was not removed from the server")
	}
	pop.mu.Unlock()
}

func TestSendUndoFailRetry(t *testing.T) {
	a := setup(t)
	smtp := &fakeSMTP{}
	ac := &Account{Name: "Mé", Email: "me@home.test", SMTP: smtp.serve(t)}
	a.SaveAccount(ac)
	go a.sendLoop()
	sha, _, _ := a.S.SaveFile(strings.NewReader("file body"))
	to := []store.Person{{Name: "Bob", Email: "bob@x.test", Type: "to"}, {Email: "hidden@x.test", Type: "bcc"}}
	c := &Compose{Account: ac.ID, To: to, Subject: "Héllo\r\nBcc: evil@x.test", HTML: `<p>Hi</p><img src="data:image/png;base64,iVBORw0KGgo=">`,
		Files: []store.File{{Name: "a.txt", MIME: "text/plain", SHA: sha}}}
	d, err := a.SaveDraft(c)
	if err != nil {
		t.Fatal(err)
	}
	c.Draft = d
	id, err := a.Send(c, 20*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	back, err := a.Unsend(id)
	if err != nil || back.HTML != c.HTML || len(back.To) != 2 {
		t.Fatal("undo send lost something", err)
	}
	smtp.deny = "550 no such user"
	id, _ = a.Send(back, 0)
	wait(t, "failure", func() bool {
		var e string
		a.S.QueryRow(`SELECT error FROM outbox WHERE msg=?`, id).Scan(&e)
		return strings.Contains(e, "550")
	})
	smtp.mu.Lock()
	smtp.deny = ""
	smtp.mu.Unlock()
	a.Retry(id)
	wait(t, "delivery", func() bool {
		var f int64
		a.S.QueryRow(`SELECT folder FROM messages WHERE id=?`, id).Scan(&f)
		return f == store.Sent
	})
	smtp.mu.Lock()
	defer smtp.mu.Unlock()
	if len(smtp.got) != 1 || len(smtp.rcpt[0]) != 2 {
		t.Fatalf("sent %d times to %v", len(smtp.got), smtp.rcpt)
	}
	m, _ := mimex.Parse([]byte(smtp.got[0]))
	if strings.Contains(smtp.got[0], "hidden@") || m.Get("Bcc") != "" {
		t.Error("Bcc recipient leaked into the message")
	}
	if len(m.Parts) != 2 || !strings.Contains(m.HTML, "cid:") || strings.Contains(m.HTML, "data:") {
		t.Errorf("parts=%d html=%s", len(m.Parts), m.HTML)
	}
	if m.From.Name != "Mé" || !strings.HasPrefix(m.Subject, "Héllo") {
		t.Errorf("headers: %+v %q", m.From, m.Subject)
	}
}

func TestImportIsCompleteAndRepeatable(t *testing.T) {
	path := os.Getenv("MAILROOM_TEST_PST")
	if path == "" {
		t.Skip("set MAILROOM_TEST_PST to a PST file")
	}
	a := setup(t)
	go a.importLoop()
	run := func() Job {
		if err := a.Import(path, true, true, false, false); err != nil {
			t.Fatal(err)
		}
		n := len(a.Jobs())
		wait(t, "import", func() bool { s := a.Jobs()[n-1].State; return s == "done" || s == "failed" })
		return a.Jobs()[n-1]
	}
	j := run()
	t.Logf("%+v", j)
	var n int
	a.S.QueryRow(`SELECT count(*) FROM messages`).Scan(&n)
	if j.State != "done" || j.Unreadable != 0 || n != j.Added || j.Added+j.Duplicates+j.Skipped+j.Contacts != j.Total || j.Added == 0 {
		t.Errorf("import does not add up: %+v stored=%d", j, n)
	}
	k := run()
	if k.Added != 0 {
		t.Errorf("second import added %d copies", k.Added)
	}
	var diff int
	a.S.QueryRow(`SELECT count(*) FROM folders f WHERE total<>(SELECT count(*) FROM messages WHERE folder=f.id) OR unread<>(SELECT count(*) FROM messages WHERE folder=f.id AND unread=1)`).Scan(&diff)
	if diff != 0 {
		t.Errorf("%d folder counters are wrong", diff)
	}
	rs, _ := a.S.Query(`SELECT name,kind,parent,total,unread FROM folders WHERE total>0`)
	for rs.Next() {
		var n, k string
		var p, x, u int
		rs.Scan(&n, &k, &p, &x, &u)
		t.Log(n, k, p, x, u)
	}
	rs.Close()
}

// A sender must not be able to get our files into the reply by naming them.
func TestReplyEmbedsOnlyItsOwnPictures(t *testing.T) {
	a := setup(t)
	ac := &Account{Email: "me@home.test"}
	a.SaveAccount(ac)
	sha, _, _ := a.S.SaveFile(strings.NewReader("private"))
	in := &store.Incoming{Folder: store.Inbox, Date: time.Now(), Subject: "x", Files: []store.File{{Name: "private.txt", MIME: "text/plain", Size: 7, SHA: sha}}}
	if err := a.S.Tx(func(tx *sql.Tx) error { return a.S.Insert(tx, in) }); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := a.S.QueryRow(`SELECT id FROM attachments LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	m, _, _, err := a.build(&Compose{Account: ac.ID, HTML: fmt.Sprintf(`<img src="/api/file/%d"><img src="/mail/api/file/%d">`, id, id)})
	if err != nil || len(m.Parts) != 0 {
		t.Fatalf("a guessed file number was embedded: %v %+v", err, m.Parts)
	}
	pic := store.File{Name: "a & b.jpg", MIME: "image/jpeg", SHA: sha}
	for _, base := range []string{"", "/mail", "/a/b", "https://home.test/mail"} {
		m, _, _, err := a.build(&Compose{Account: ac.ID, HTML: `<p>Hi</p><img src="` + base + pic.URL() + `">`})
		if err != nil || len(m.Parts) != 1 || m.Parts[0].Name != pic.Name || m.Parts[0].MIME != pic.MIME || !strings.Contains(m.HTML, `<p>Hi</p><img src="cid:`+m.Parts[0].CID+`">`) {
			t.Errorf("base %q: %v %+v %s", base, err, m.Parts, m.HTML)
		}
	}
}

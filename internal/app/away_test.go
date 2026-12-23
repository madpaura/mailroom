package app

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAway(t *testing.T) {
	a := setup(t)
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	a.Now = func() time.Time { return now }
	ac := &Account{Name: "Me", Email: "me@x.y"}
	if err := a.SaveAccount(ac); err != nil {
		t.Fatal(err)
	}
	if a.SetAway(&Away{On: true, HTML: "<p> </p>"}) == nil {
		t.Error("an empty reply was accepted")
	}
	w := &Away{On: true, From: now.Add(-time.Hour).Unix(), To: now.Add(240 * time.Hour).Unix(), HTML: "<p>Back on Monday</p>"}
	if err := a.SetAway(w); err != nil {
		t.Fatal(err)
	}
	n := 0
	// get returns how many replies one message causes.
	get := func(from, extra string) int {
		t.Helper()
		n++
		to := "To: me@x.y\r\n"
		if strings.Contains(extra, "To: ") {
			to = ""
		}
		date := now.Format(time.RFC1123Z)
		if strings.Contains(extra, "Date: ") {
			date = ""
		} else {
			date = "Date: " + date + "\r\n"
		}
		count := func() (c int) { a.S.QueryRow(`SELECT count(*) FROM outbox`).Scan(&c); return }
		was := count()
		id := fmt.Sprintf("m%d", n)
		if _, err := a.receive(ac, id, []byte("From: "+from+"\r\n"+to+date+"Subject: hello\r\nMessage-ID: <"+id+"@x>\r\n"+extra+"\r\nhi\r\n"), nil, false); err != nil {
			t.Fatal(err)
		}
		return count() - was
	}
	if get("asha@x.y", "") != 1 {
		t.Fatal("no reply")
	}
	var sha string
	a.S.QueryRow(`SELECT eml FROM outbox`).Scan(&sha)
	raw, _ := os.ReadFile(a.S.FilePath(sha))
	for _, s := range []string{"Auto-Submitted: auto-replied", "In-Reply-To: <m1@x>", "Subject: Automatic reply: hello", "Back on Monday"} {
		if !strings.Contains(string(raw), s) {
			t.Errorf("missing %q in %s", s, raw)
		}
	}
	if get("Asha@x.y", "") != 0 {
		t.Error("a second reply to the same sender")
	}
	for from, extra := range map[string]string{
		"a@x.y": "Auto-Submitted: auto-replied\r\n", "b@x.y": "List-Id: <l.x.y>\r\n", "c@x.y": "Precedence: bulk\r\n", "d@x.y": "Return-Path: <>\r\n",
		"e@x.y": "X-Auto-Response-Suppress: DR, OOF\r\n", "f@x.y": "X-Spam-Flag: YES\r\n", "g@x.y": "To: everybody@x.y\r\n", "h@x.y": "Date: Mon, 01 Jun 2026 08:00:00 +0000\r\n",
		"no-reply@shop.z": "", "donotreply@shop.z": "", "MAILER-DAEMON@x.y": "", "news-bounces@x.y": "", "me@x.y": "",
	} {
		if get(from, extra) != 0 {
			t.Errorf("replied to %s %s", from, extra)
		}
	}
	for _, from := range []string{"noreen@x.y", "nora.reply@x.y", "Bo <bo@x.y>"} {
		if get(from, "Cc: me@x.y\r\n") != 1 {
			t.Errorf("no reply to %s", from)
		}
	}
	w.Known = true
	a.SetAway(w)
	if get("stranger@x.y", "") != 0 {
		t.Error("replied to a stranger")
	}
	w.Known = false
	a.SetAway(w)
	now = now.Add(8 * 24 * time.Hour)
	if get("asha@x.y", "") != 1 {
		t.Error("nothing after a week")
	}
	now = now.Add(8 * 24 * time.Hour)
	if get("late@x.y", "") != 0 || a.AwayNow() {
		t.Error("still on after the last day")
	}
}

func TestTemplates(t *testing.T) {
	a := setup(t)
	a.SaveTemplate(&Template{Name: "One", HTML: "1"}, false)
	a.SaveTemplate(&Template{Name: "Two", HTML: "2"}, false)
	if _, err := a.SaveTemplate(&Template{Name: "one"}, false); err == nil {
		t.Error("the same name twice")
	}
	a.SaveTemplate(&Template{ID: 1, Name: "Uno", HTML: "x"}, false)
	l, _ := a.SaveTemplate(&Template{ID: 2}, true)
	if len(l) != 1 || l[0].Name != "Uno" || l[0].HTML != "x" {
		t.Errorf("%+v", l)
	}
}

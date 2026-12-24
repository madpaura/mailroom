package app

import (
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

// A rule made from a search must pick exactly the mail the search shows.
func TestRuleFromSearchMatchesSearch(t *testing.T) {
	a := setup(t)
	add := func(from, to, subject, body string, files ...store.File) {
		in := &store.Incoming{Folder: store.Inbox, Date: time.Now(), From: store.Person{Name: strings.Split(from, "|")[0], Email: strings.Split(from, "|")[1]},
			To: []store.Person{{Name: to, Email: strings.ToLower(to) + "@home.test", Type: "to"}}, Subject: subject, Text: body, Files: files}
		if err := a.S.Tx(func(tx *sql.Tx) error { return a.S.Insert(tx, in) }); err != nil {
			t.Fatal(err)
		}
	}
	pdf := store.File{Name: "Invoice-2024.pdf", MIME: "application/pdf", Size: 6 << 20, SHA: "x"}
	add("Smith, John|john@shop.test", "Vish", "Your invoices, June", "The art of paying")
	add("Ann|ann@shop.test", "Bob", "Category list", "A party for the café team")
	add("Zoë Ray|zoe@work.test", "Vish", "Invoice 42", "See attached. Energy trading", pdf)
	add("News|news@digest.test", "Vish", "Weekly", "Invoice tips and energy")
	queries := []string{"invoice", "art ann", "art party", `"smith, john"`, `from:"john smith"`, "from:zoe", "cafe team", "café -weekly", "to:vish invoice", "filename:invoice", "invoice has:attachment",
		"invoice -has:attachment", "larger:5M", "smaller:5M shop", "invoice OR category", "from:ann OR subject:weekly", "from:shop.test invoi", "-from:digest.test", "subject:invoice -tips", "energy (invoice OR party)",
		`"energy trading"`, "body:energy", "from:john@shop.test", "cc:bob", "nothinghere",
		"from:ann;zoe", "from:ann; zoe", "from:ann@shop.test; zoe@work.test; ", "from:Zoë Ray <zoe@work.test>; ann", `from:"zoe ray";john invoice`, "-from:ann;zoe", "ann; zoe ray", "to:bob;nobody", "energy from:news ; zoe", "subject:weekly;category", `"tips; and"`, "from:ann;--; energy"}
	if path := os.Getenv("MAILROOM_TEST_PST"); path != "" {
		go a.importLoop()
		a.Import(path, true, true, false, false)
		wait(t, "import", func() bool { return a.Jobs()[0].State == "done" })
		queries = append(queries, "energy", "from:susan", `"master agreement"`, "swap OR isda", "subject:fw confirm", "to:sara has:attachment", "enron -energy", "larger:1M", "filename:doc", "legal credit from:bailey")
	}
	for _, q := range queries {
		var want, got []int64
		rows, _, err := a.S.Search(a.S.Parse("in:anywhere "+q), 0, 1e6, false)
		if err != nil {
			t.Fatal(q, err)
		}
		for _, r := range rows {
			want = append(want, r.ID)
		}
		r, skipped := RuleFromSearch(q)
		rs, _ := a.S.Query(`SELECT id FROM messages ORDER BY id DESC`)
		var ids []int64
		for rs.Next() {
			var id int64
			rs.Scan(&id)
			ids = append(ids, id)
		}
		rs.Close()
		for _, id := range ids {
			in, _ := a.S.Load(id)
			if in.Plain = in.Text; in.Plain == "" {
				in.Plain = mimex.Text(in.HTML)
			}
			if r.Matches(in) {
				got = append(got, id)
			}
		}
		if len(skipped) != 0 || !slices.Equal(got, want) {
			t.Errorf("%s: search finds %d, rule %d, skipped %v, %+v", q, len(want), len(got), skipped, r.Conds)
		}
		t.Logf("%-28s %d", q, len(want))
	}
}

func TestRuleFromSearchSkips(t *testing.T) {
	r, skipped := RuleFromSearch(`from:bank in:Inbox is:unread after:2024-01-01 -label:Old in:anywhere statement`)
	if want := []string{"in:Inbox", "is:unread", "after:2024-01-01", "-label:Old"}; !reflect.DeepEqual(skipped, want) {
		t.Errorf("skipped %q", skipped)
	}
	if fmt.Sprint(r.Conds) != "[{from words bank} {anywhere words statement*}]" {
		t.Errorf("conditions %v", r.Conds)
	}
	if _, s := RuleFromSearch("from:a OR subject:b invoice"); len(s) != 1 {
		t.Errorf("mixed alternatives must be reported, got %q", s)
	}
}

func TestRunRuleOnAllReceivedMail(t *testing.T) {
	a := setup(t)
	for i, f := range []int64{store.Inbox, store.Archive, store.Sent, store.Trash, store.Spam, store.Drafts} {
		in := &store.Incoming{Folder: f, Date: time.Now().Add(time.Duration(i) * time.Second), Subject: "Invoice"}
		if err := a.S.Tx(func(tx *sql.Tx) error { return a.S.Insert(tx, in) }); err != nil {
			t.Fatal(err)
		}
	}
	r, _ := RuleFromSearch("invoice")
	r.Actions = []Action{{Do: "star"}}
	if n, err := a.RunRule(r, 0); err != nil || n != 2 {
		t.Errorf("changed %d messages, want the inbox and archive ones: %v", n, err)
	}
}

func TestSemicolons(t *testing.T) {
	for q, want := range map[string]string{
		"from:a;b x":             "from:a|OR|from:b|x",
		"from:a; b x":            "from:a|OR|from:b|x",
		"from:Ann Lee; bob":      `from:"Ann Lee"|OR|from:bob`,
		"-to:a;b":                "-to:a|-to:b",
		`label:"Big Deal"; b x`:  `label:"Big Deal";b|x`,
		"in:inbox ann; bob":      "in:inbox|ann|OR|bob",
		"ann lee; bob k is:read": `"ann lee"|OR|"bob k"|is:read`,
		`subject:"a; b" c`:       `subject:"a; b"|c`,
		"x OR y":                 "x|OR|y",
	} {
		if got := strings.Join(store.Words(q), "|"); got != want {
			t.Errorf("%s: got %s, want %s", q, got, want)
		}
	}
	in := &store.Incoming{From: store.Person{Name: "Ann Lee", Email: "ann@x.test"}, Headers: "a; b"}
	for _, c := range []Cond{{"from", "contains", "bob@x.test; ann@x.test"}, {"from", "contains", "Bob <bob@x.test>; Ann Lee <ann@x.test>"}, {"from", "is", "bob@x.test;ann@x.test"}, {"header", "contains", "a; b"}, {"from", "lacks", "bob; carl"}} {
		if !c.test(in) {
			t.Errorf("%v does not match", c)
		}
	}
	if (Cond{"header", "contains", "z; b"}).test(in) || (Cond{"from", "lacks", "bob; ann"}).test(in) {
		t.Error("matches too much")
	}
}

func TestSearchLists(t *testing.T) {
	a := setup(t)
	for _, f := range []int64{store.Inbox, store.Archive, store.Sent} {
		if err := a.S.Tx(func(tx *sql.Tx) error {
			return a.S.Insert(tx, &store.Incoming{Folder: f, Date: time.Now().Add(time.Duration(f) * time.Second), Subject: "Hi"})
		}); err != nil {
			t.Fatal(err)
		}
	}
	for q, want := range map[string]int{"in:inbox; archive": 2, "in:inbox": 1, "-in:inbox;archive": 1, "in:none;nil": 0, "label:x;y": 0, "-label:x; y": 3} {
		rows, _, err := a.S.Search(a.S.Parse(q), 0, 10, false)
		if err != nil || len(rows) != want {
			t.Errorf("%s: %d messages, want %d, %v", q, len(rows), want, err)
		}
	}
}

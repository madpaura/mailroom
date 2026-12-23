// Command bench fills a data folder with synthetic mail and times searches.
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"time"

	"mailroom/internal/pst"
	"mailroom/internal/store"
)

func main() {
	dir := flag.String("data", "/tmp/bench", "data folder")
	n := flag.Int("n", 300000, "messages to create")
	src := flag.String("pst", "", "PST whose words are used as vocabulary")
	flag.Parse()
	s, err := store.Open(*dir)
	if err != nil {
		panic(err)
	}
	defer s.Close()
	var have int
	s.QueryRow(`SELECT count(*) FROM messages`).Scan(&have)
	if have < *n {
		fill(s, *n-have, *src)
	}
	s.QueryRow(`SELECT count(*) FROM messages`).Scan(&have)
	st, _ := os.Stat(*dir + "/mail.db")
	fmt.Printf("%d messages, database %d MB\n", have, st.Size()>>20)
	for _, q := range []string{"meeting", "meet", "me", "the", "gas contract", "energy price california", "from:user77", "from:user77 contract", "\"please let me know\"",
		"subject:report", "meeting has:attachment", "is:unread the", "in:inbox contract", "the before:2012-01-01", "zyx-not-there", "meeting -gas", "label:Red the", "is:unread has:attachment", "in:trash the"} {
		var worst, sum time.Duration
		rows := 0
		var ds []time.Duration
		for i := 0; i < 7; i++ {
			t := time.Now()
			r, _, err := s.Search(s.Parse(q), 0, 60, true)
			if err != nil {
				fmt.Println(q, err)
			}
			d := time.Since(t)
			rows = len(r)
			ds = append(ds, d)
			sum += d
			worst = max(worst, d)
		}
		sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
		fmt.Printf("%-28s rows=%2d first/worst=%8.2fms median=%8.2fms\n", q, rows, float64(worst.Microseconds())/1000, float64(ds[3].Microseconds())/1000)
	}
	for _, v := range []string{"1", "101", "all", "starred", "unread"} {
		t := time.Now()
		r, next, err := s.List(v, "", 0, 60, true)
		d := time.Since(t)
		t = time.Now()
		if next != 0 {
			s.List(v, "", next, 60, true)
		}
		fmt.Printf("list %-8s rows=%d %.2fms, next page %.2fms %v\n", v, len(r), float64(d.Microseconds())/1000, float64(time.Since(t).Microseconds())/1000, err)
	}
}

func fill(s *store.Store, n int, src string) {
	var bodies []string
	if src != "" {
		f, err := pst.Open(src)
		if err != nil {
			panic(err)
		}
		fs, _ := f.Folders()
		for _, fo := range fs {
			for _, id := range fo.Messages {
				if m, err := f.Message(id); err == nil && len(m.Text) > 50 {
					bodies = append(bodies, m.Text)
				}
			}
		}
	}
	words := strings.Fields(strings.Join(bodies, " "))
	r := rand.New(rand.NewSource(1))
	z := rand.NewZipf(r, 1.1, 5, 40000)
	folders := []int64{1, 1, 1, 3, 7}
	s.Tx(func(tx *sql.Tx) error {
		for i := 0; i < 30; i++ {
			id, _ := store.EnsureFolder(tx, 0, []string{fmt.Sprintf("Project %d", i)})
			folders = append(folders, id)
		}
		return nil
	})
	t0 := time.Now()
	for done := 0; done < n; done += 1000 {
		var ms []*store.Incoming
		folder := folders[r.Intn(len(folders))]
		for i := 0; i < 1000; i++ {
			k := r.Intn(len(words) - 400)
			body := strings.Join(words[k:k+40+r.Intn(300)], " ")
			for j := 0; j < 5; j++ { // rare words, as real mail has
				body += fmt.Sprintf(" ref%d", z.Uint64()*uint64(r.Intn(50)+1))
			}
			d := time.Date(2005, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(r.Intn(21*365*86400)) * time.Second)
			u := r.Intn(3000)
			m := &store.Incoming{Folder: folder, Date: d, Subject: strings.Join(words[k:k+3+r.Intn(6)], " "), From: store.Person{Name: fmt.Sprintf("First%d User%d", u%200, u), Email: fmt.Sprintf("user%d@corp%d.com", u, u%40)},
				To: []store.Person{{Name: "Me", Email: "me@home.com", Type: "to"}}, HTML: "<p>" + body, Plain: body, MessageID: fmt.Sprintf("<%d.%d@x>", done, i), Unread: r.Intn(50) == 0, Importance: 1}
			if r.Intn(3) == 0 && i > 0 {
				m.InReplyTo = fmt.Sprintf("<%d.%d@x>", done, i-1)
			}
			if r.Intn(6) == 0 {
				m.Files = []store.File{{Name: "report.pdf", SHA: "x", Size: 1000}}
			}
			if r.Intn(100) == 0 {
				m.Labels = []string{"Red"}
			}
			m.ID = store.NextID(d, m.MessageID)
			ms = append(ms, m)
		}
		sort.Slice(ms, func(i, j int) bool { return ms[i].ID < ms[j].ID })
		if err := s.Tx(func(tx *sql.Tx) error {
			for _, m := range ms {
				if err := s.Insert(tx, m); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			panic(err)
		}
	}
	fmt.Printf("inserted %d in %v (%.0f/s)\n", n, time.Since(t0).Round(time.Second), float64(n)/time.Since(t0).Seconds())
}

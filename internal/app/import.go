package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"mailroom/internal/cal"
	"mailroom/internal/mimex"
	"mailroom/internal/pst"
	"mailroom/internal/store"
)

// Job is one PST import. Jobs survive a restart and carry on where they were.
type Job struct {
	ID         int64  `json:"id"`
	Path       string `json:"path"`
	Name       string `json:"name"`
	Merge      bool   `json:"merge"`  // put Inbox into Inbox, Sent Items into Sent, and so on
	Dedupe     bool   `json:"dedupe"` // leave out e-mails that are already here, whichever folder or file they come from
	Upload     bool   `json:"upload"` // our own uploaded copy, removed after a clean import
	State      string `json:"state"`  // queued, running, done, failed, cancelled
	Total      int    `json:"total"`
	Done       int    `json:"done"`
	Added      int    `json:"added"`
	Duplicates int    `json:"duplicates"`
	Skipped    int    `json:"skipped"` // calendar, tasks, notes
	Contacts   int    `json:"contacts"`
	Events     int    `json:"events"`            // appointments and tasks
	OnlyCal    bool   `json:"onlyCal,omitempty"` // read nothing but calendars and tasks
	Unreadable int    `json:"unreadable"`
	Started    int64  `json:"started"`
	Finished   int64  `json:"finished"`
	Rate       int    `json:"rate"`
	Error      string `json:"error"`
	cancel     bool
}

func (a *App) loadJobs() {
	json.Unmarshal([]byte(a.S.Setting("jobs")), &a.jobs)
	for _, j := range a.jobs {
		if j.State == "running" {
			j.State = "queued"
		}
	}
}

func (a *App) Jobs() []Job {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Job, len(a.jobs))
	for i, j := range a.jobs {
		out[i] = *j
	}
	return out
}

func (a *App) saveJobs() {
	b, _ := json.Marshal(a.Jobs())
	a.S.SetSetting("jobs", string(b))
	a.Event("jobs", a.Jobs())
}

func (a *App) importing() bool {
	for _, j := range a.Jobs() {
		if j.State == "running" || j.State == "queued" {
			return true
		}
	}
	return false
}

func (a *App) Import(path string, merge, dedupe, upload, onlyCal bool) error {
	f, err := pst.Open(path)
	if err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	f.Close()
	a.mu.Lock()
	for _, j := range a.jobs {
		if j.Path == path && (j.State == "running" || j.State == "queued") {
			a.mu.Unlock()
			return fmt.Errorf("%s is already being imported", filepath.Base(path))
		}
	}
	a.jobs = append(a.jobs, &Job{ID: time.Now().UnixNano() / 1000, Path: path, Name: filepath.Base(path), Merge: merge, Dedupe: dedupe, Upload: upload, OnlyCal: onlyCal, State: "queued"})
	a.mu.Unlock()
	a.saveJobs()
	select {
	case a.kickImp <- struct{}{}:
	default:
	}
	return nil
}

func (a *App) CancelJob(id int64) {
	a.mu.Lock()
	for i, j := range a.jobs {
		if j.ID == id {
			if j.State == "running" {
				j.cancel = true
			} else {
				a.jobs = slices.Delete(a.jobs, i, i+1)
			}
			break
		}
	}
	a.mu.Unlock()
	a.saveJobs()
}

func (a *App) importLoop() {
	for {
		var job *Job
		a.mu.Lock()
		for _, j := range a.jobs {
			if j.State == "queued" {
				job = j
				break
			}
		}
		a.mu.Unlock()
		if job == nil {
			<-a.kickImp
			continue
		}
		a.runJob(job)
	}
}

var standard = map[string]int64{"inbox": store.Inbox, "sent items": store.Sent, "sent": store.Sent, "sent messages": store.Sent, "drafts": store.Drafts,
	"deleted items": store.Trash, "trash": store.Trash, "junk email": store.Spam, "junk e-mail": store.Spam, "spam": store.Spam, "archive": store.Archive, "outbox": store.Drafts}

// trimPaths drops wrapper folders shared by the whole file ("Top of Personal Folders").
// When the file says where its mailbox starts (top), a folder that holds all
// others is only a wrapper if there is an Inbox or the like right inside it.
func trimPaths(fs []pst.Folder, top bool) {
	for i := range fs {
		for k, n := range fs[i].Path {
			if n == "IPM_SUBTREE" {
				fs[i].Path = fs[i].Path[k+1:]
				break
			}
		}
	}
	for {
		var first string
		for i, f := range fs {
			if len(f.Path) == 1 && f.Path[0] != "Recovered" || len(f.Path) == 0 {
				return
			}
			if i == 0 {
				first = f.Path[0]
			}
			if f.Path[0] != "Recovered" && f.Path[0] != first {
				return
			}
			if _, std := standard[strings.ToLower(first)]; std {
				return
			}
		}
		if len(fs) == 0 || first == "Recovered" {
			return
		}
		if top && !slices.ContainsFunc(fs, func(f pst.Folder) bool { return len(f.Path) > 1 && standard[strings.ToLower(f.Path[1])] != 0 }) {
			return
		}
		for i := range fs {
			if fs[i].Path[0] != "Recovered" {
				fs[i].Path = fs[i].Path[1:]
			}
		}
	}
}

func isMail(class string) bool {
	c := strings.ToUpper(class)
	return c == "" || strings.HasPrefix(c, "IPM.NOTE") || strings.HasPrefix(c, "REPORT") || strings.HasPrefix(c, "IPM.SCHEDULE") || strings.HasPrefix(c, "IPM.POST") ||
		strings.HasPrefix(c, "IPM.RECALL") || strings.HasPrefix(c, "IPM.OUTLOOK") || c == "IPM"
}

type unit struct {
	folder int64
	key    string // folder path, part of the duplicate check
	id     uint32
}

const chunk = 1000

func (a *App) runJob(j *Job) {
	set := func(fn func()) { a.mu.Lock(); fn(); a.mu.Unlock() }
	fail := func(err error) {
		set(func() { j.State, j.Error, j.Finished = "failed", err.Error(), time.Now().Unix() })
		a.saveJobs()
	}
	set(func() {
		j.State, j.Error = "running", ""
		if j.Started == 0 {
			j.Started = time.Now().Unix()
		}
	})
	a.saveJobs()
	f, err := pst.Open(j.Path)
	if err != nil {
		fail(err)
		return
	}
	defer f.Close()
	folders, damaged := f.Folders()
	trimPaths(folders, f.Top)
	base := strings.TrimSuffix(j.Name, filepath.Ext(j.Name))
	var units []unit
	err = a.S.Tx(func(tx *sql.Tx) error {
		for _, fo := range folders {
			path := fo.Path
			var id int64
			plan := strings.HasPrefix(fo.Class, "IPF.Appointment") || strings.HasPrefix(fo.Class, "IPF.Task")
			contacts := plan || strings.HasPrefix(fo.Class, "IPF.Contact")
			if j.OnlyCal && !plan {
				continue
			}
			switch {
			case contacts:
			case j.Merge && len(path) > 0 && standard[strings.ToLower(path[0])] != 0:
				if id, err = store.EnsureFolder(tx, standard[strings.ToLower(path[0])], path[1:]); err != nil {
					return err
				}
			case j.Merge:
				id, err = store.EnsureFolder(tx, 0, path)
			default:
				id, err = store.EnsureFolder(tx, 0, append([]string{base}, path...))
			}
			if err != nil {
				return err
			}
			slices.Sort(fo.Messages)
			for _, m := range fo.Messages {
				units = append(units, unit{id, strings.Join(fo.Path, "/"), m})
			}
		}
		return nil
	})
	if err != nil {
		fail(err)
		return
	}
	var place map[int64]int
	if j.Dedupe {
		if place, err = places(a.S); err != nil {
			fail(err)
			return
		}
		// Of several copies the first one read stays, so read the folders where
		// an e-mail belongs before the Inbox, and Trash last.
		slices.SortStableFunc(units, func(x, y unit) int { return place[x.folder] - place[y.folder] })
	}
	set(func() { j.Total = len(units); j.Done = min(j.Done, len(units)) })
	a.Event("folders", nil)

	type parsed struct {
		msgs                []*store.Incoming
		people              []store.Person
		plans               []planned
		n, bad, skip, cards int
		copies              int
		err                 error
	}
	ch := make(chan parsed, 2)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(ch)
		for at := j.Done; at < len(units); at += chunk {
			part := units[at:min(at+chunk, len(units))]
			p := parsed{n: len(part)}
			var mu sync.Mutex
			var wg sync.WaitGroup
			next := make(chan int)
			seq := map[*store.Incoming]int{}
			for range max(2, runtime.NumCPU()-1) {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := range next {
						in, contacts, plan, st, err := a.readUnit(f, part[i])
						mu.Lock()
						switch st {
						case 'm':
							p.msgs = append(p.msgs, in)
							seq[in] = i
						case 'c':
							p.people = append(p.people, contacts...)
							p.cards++
						case 'p':
							p.plans = append(p.plans, plan)
						case 's':
							p.skip++
						case 'b':
							p.bad++
						case 'e':
							p.err = err
						}
						mu.Unlock()
					}
				}()
			}
			for i := range part {
				next <- i
			}
			close(next)
			wg.Wait()
			if j.Dedupe {
				p.msgs, p.copies = dropCopies(p.msgs, seq, place)
			}
			slices.SortFunc(p.msgs, func(x, y *store.Incoming) int { return int(max(-1, min(1, x.ID-y.ID))) })
			select {
			case ch <- p:
			case <-stop:
				return
			}
		}
	}()

	t0, d0 := time.Now(), j.Done
	lastSave := time.Now()
	for p := range ch {
		if p.err != nil { // the disk is full, or similar: stop and let the user retry
			fail(p.err)
			return
		}
		added, dup, plans := 0, p.copies, 0
		err := a.S.Tx(func(tx *sql.Tx) error {
			for _, m := range p.msgs {
				if j.Dedupe {
					id, err := findCopy(tx, m, place)
					if err != nil {
						return err
					}
					if id != 0 {
						dup++
						if err := addMarks(tx, id, m.Starred, m.Labels); err != nil {
							return err
						}
						continue
					}
				}
				switch err := a.S.Insert(tx, m); err {
				case nil:
					added++
					a.S.SeeContact(tx, m.From, false)
					if m.Folder == store.Sent {
						for _, t := range m.To {
							a.S.SeeContact(tx, t, true)
						}
					}
				case store.ErrDuplicate:
					dup++
				default:
					return err
				}
			}
			for _, x := range p.plans {
				ok, err := addImported(tx, x.event, x.task)
				if err != nil {
					return err
				}
				if ok {
					plans++
				} else {
					dup++
				}
			}
			for _, c := range p.people {
				a.S.SeeContact(tx, c, true)
			}
			return nil
		})
		if err != nil {
			fail(err)
			return
		}
		cancelled := false
		set(func() {
			j.Done += p.n
			j.Added += added
			j.Duplicates += dup
			j.Skipped += p.skip
			j.Contacts += p.cards
			j.Events += plans
			j.Unreadable += p.bad
			if s := time.Since(t0).Seconds(); s > 0 {
				j.Rate = int(float64(j.Done-d0) / s)
			}
			cancelled = j.cancel
		})
		if time.Since(lastSave) > 2*time.Second || cancelled {
			lastSave = time.Now()
			a.saveJobs()
			a.Event("folders", nil)
		}
		if cancelled {
			set(func() { j.State, j.Finished, j.cancel = "cancelled", time.Now().Unix(), false })
			a.saveJobs()
			return
		}
	}
	set(func() {
		j.State, j.Finished = "done", time.Now().Unix()
		if damaged > 0 {
			j.Error = fmt.Sprintf("%d damaged index pages were skipped, so some mail may be missing. Run Microsoft's scanpst.exe on the file and import it again; nothing will be duplicated.", damaged)
		}
		if j.Upload && j.Unreadable == 0 && damaged == 0 {
			os.Remove(j.Path)
		}
	})
	a.saveJobs()
	a.calChanged()
	a.Event("mail", nil)
}

// planned is an appointment or a task.
type planned struct {
	event *cal.Event
	task  *Task
}

// readUnit parses one PST item. The status is 'm'ail, 'c'ontact, 'p'lanned, 's'kipped,
// 'b'ad item, or 'e'rror writing to disk.
func (a *App) readUnit(f *pst.File, u unit) (in *store.Incoming, people []store.Person, plan planned, st byte, err error) {
	defer func() { // one corrupt item must not end a 30 GB import
		if r := recover(); r != nil {
			in, people, plan, st, err = nil, nil, planned{}, 'b', nil
		}
	}()
	m, err := f.Message(u.id)
	if err != nil {
		return nil, nil, plan, 'b', nil
	}
	if len(m.Contact) > 0 {
		for _, c := range m.Contact {
			people = append(people, store.Person{Name: c.Name, Email: c.Email})
		}
		return nil, people, plan, 'c', nil
	}
	if m.Event != nil || m.Task != nil {
		notes := strings.TrimSpace(m.Text)
		if notes == "" {
			notes = strings.TrimSpace(mimex.Text(m.HTML))
		}
		if len(notes) > 100000 {
			notes = strings.ToValidUTF8(notes[:100000], "")
		}
		if m.Event != nil {
			plan.event = a.eventFromPST(m, notes)
		} else {
			plan.task = a.taskFromPST(m, notes)
		}
		return nil, nil, plan, 'p', nil
	}
	if !isMail(m.Class) || u.folder == 0 {
		return nil, nil, plan, 's', nil
	}
	in, err = a.fromPST(m)
	if err != nil {
		return nil, nil, plan, 'e', err
	}
	in.Folder = u.folder
	in.Alone = in.Folder == store.Inbox && a.isMine(in.From.Email)
	if in.Folder == store.Drafts {
		in.Unread = false
	}
	in.Dedupe = strings.Join([]string{u.key, m.MessageID, m.Subject, m.Date.UTC().Format(time.RFC3339Nano), m.From.Email, fmt.Sprint(len(m.HTML), len(m.Text), len(m.Attach))}, "\x00")
	in.ID = store.NextID(in.Date, in.Dedupe)
	return in, nil, plan, 'm', nil
}

func toPerson(x pst.Address) store.Person {
	return store.Person{Name: x.Name, Email: x.Email, Type: map[int]string{1: "to", 2: "cc", 3: "bcc"}[x.Type]}
}

func (a *App) fromPST(m *pst.Message) (*store.Incoming, error) {
	in := &store.Incoming{Date: m.Date, Subject: strings.TrimSpace(m.Subject), From: toPerson(m.From), HTML: m.HTML, Text: m.Text, Headers: m.Headers,
		MessageID: m.MessageID, InReplyTo: m.InReplyTo, Refs: m.References, ConvKey: m.ConvKey, Unread: !m.Read, Starred: m.Flagged,
		Replied: m.Replied, Forwarded: m.Forwarded, Importance: m.Importance, Labels: m.Categories}
	in.Plain = m.Text
	if strings.TrimSpace(in.Plain) == "" {
		in.Plain = mimex.Text(m.HTML)
	}
	if m.HTML != "" {
		in.Text = "" // the HTML is what gets shown; no need to keep both
	}
	for _, r := range m.To {
		p := toPerson(r)
		if p.Type == "" {
			p.Type = "to"
		}
		in.To = append(in.To, p)
	}
	low := strings.ToLower(m.HTML)
	for i, at := range m.Attach {
		var r io.Reader
		name := filepath.Base(strings.ReplaceAll(at.Name, "\\", "/"))
		if at.Name == "" {
			name = fmt.Sprintf("attachment-%d", i+1)
		}
		typ := at.MIME
		if at.Embedded != nil {
			var b bytes.Buffer
			if err := a.writePST(&b, at.Embedded, 0); err != nil {
				continue
			}
			r, typ = &b, "message/rfc822"
			if !strings.HasSuffix(strings.ToLower(name), ".eml") {
				name = strings.TrimSuffix(name, ".msg") + ".eml"
			}
		} else if r = at.Open(); r == nil {
			continue
		}
		if typ == "" {
			typ = strings.SplitN(mime.TypeByExtension(strings.ToLower(filepath.Ext(name))), ";", 2)[0]
		}
		if typ == "" {
			typ = "application/octet-stream"
		}
		sha, n, err := a.S.SaveFile(r)
		if err != nil {
			if _, ok := err.(*os.PathError); ok {
				return nil, err
			}
			continue // unreadable inside the PST; keep the message itself
		}
		cid := at.ContentID
		in.Files = append(in.Files, store.File{Name: name, MIME: typ, Size: n, CID: cid, SHA: sha,
			Inline: cid != "" && strings.Contains(low, "cid:"+strings.ToLower(cid))})
	}
	return in, nil
}

// writePST renders a message that was attached inside another as a normal .eml file.
func (a *App) writePST(w io.Writer, m *pst.Message, depth int) error {
	out := &mimex.Mail{Subject: m.Subject, From: toPerson(m.From), Date: m.Date, HTML: m.HTML, Text: m.Text, MessageID: m.MessageID, Importance: m.Importance}
	for _, r := range m.To {
		p := toPerson(r)
		if p.Email == "" {
			p.Email = "unknown@mailroom.local"
		}
		out.To = append(out.To, p)
	}
	for _, at := range m.Attach {
		var b []byte
		p := mimex.Part{Name: at.Name, MIME: at.MIME, CID: at.ContentID}
		if at.Embedded != nil {
			if depth > 4 {
				continue
			}
			var buf bytes.Buffer
			if a.writePST(&buf, at.Embedded, depth+1) != nil {
				continue
			}
			b, p.MIME, p.Name = buf.Bytes(), "application/octet-stream", at.Name+".eml"
		} else if r := at.Open(); r != nil {
			b, _ = io.ReadAll(r)
		}
		p.Data = b
		if p.Name == "" {
			p.Name = "attachment"
		}
		out.Parts = append(out.Parts, p)
	}
	return out.Write(w, nil)
}

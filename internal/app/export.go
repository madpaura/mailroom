package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/pst"
	"mailroom/internal/store"
)

// Export is the one PST export that can run at a time.
type Export struct {
	Name    string `json:"name"`
	State   string `json:"state"` // running, done, failed, cancelled
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Rate    int    `json:"rate"`
	Skipped int    `json:"skipped"` // could not be read
	Missing int    `json:"missing"` // attachments that are gone from the disk
	Error   string `json:"error"`
	cancel  bool
}

// ExportFile is a finished PST waiting to be downloaded.
type ExportFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Time int64  `json:"time"`
}

func (a *App) exportDir() string { return filepath.Join(a.S.Dir, "export") }

// ExportPath is where a finished export is, or "" when there is none by that name.
func (a *App) ExportPath(name string) string {
	p := filepath.Join(a.exportDir(), name)
	if name != filepath.Base(name) || !strings.HasSuffix(name, ".pst") {
		return ""
	}
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return p
}

// Exports is the state of the current export and the finished files, newest first.
func (a *App) Exports() map[string]any {
	files := []ExportFile{}
	es, _ := os.ReadDir(a.exportDir())
	for _, e := range es {
		if st, err := e.Info(); err == nil && strings.HasSuffix(e.Name(), ".pst") {
			files = append(files, ExportFile{e.Name(), st.Size(), st.ModTime().Unix()})
		}
	}
	slices.SortFunc(files, func(x, y ExportFile) int {
		if x.Time != y.Time {
			return int(y.Time - x.Time)
		}
		return strings.Compare(x.Name, y.Name)
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]any{"files": files, "job": nil}
	if a.export != nil {
		out["job"] = *a.export
	}
	return out
}

// dropPartial removes what an interrupted export left behind.
func (a *App) dropPartial() {
	old, _ := filepath.Glob(filepath.Join(a.exportDir(), "*.part"))
	for _, p := range old {
		os.Remove(p)
	}
}

func (a *App) CancelExport() {
	a.mu.Lock()
	if a.export != nil {
		if a.export.State == "running" {
			a.export.cancel = true
		} else {
			a.export = nil
		}
	}
	a.mu.Unlock()
	a.Event("export", a.Exports())
}

// StartExport writes messages into one or more PST files in the background.
func (a *App) StartExport(name string, ids []int64) error {
	if len(ids) == 0 {
		return errors.New("There are no messages to export.")
	}
	paths, err := a.outlookPaths()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.exportDir(), 0o700); err != nil {
		return err
	}
	a.mu.Lock()
	if a.export != nil && a.export.State == "running" {
		a.mu.Unlock()
		return errors.New("Another export is still running. Wait for it, or cancel it first.")
	}
	job := &Export{Name: name, State: "running", Total: len(ids)}
	a.export = job
	a.mu.Unlock()
	a.dropPartial()
	a.Event("export", a.Exports())
	go func() {
		err := a.runExport(job, ids, paths)
		a.mu.Lock()
		switch {
		case err == nil:
			job.State = "done"
		case job.cancel:
			job.State = "cancelled"
		default:
			job.State, job.Error = "failed", err.Error()
		}
		a.mu.Unlock()
		if err != nil {
			a.dropPartial()
		}
		a.Event("export", a.Exports())
	}()
	return nil
}

// outlookPaths gives every folder's place in the exported file, with the
// names Outlook uses for its own folders.
func (a *App) outlookPaths() (map[int64][]string, error) {
	names := map[int64]string{store.Inbox: "Inbox", store.Drafts: "Drafts", store.Sent: "Sent Items", store.Outbox: "Drafts", store.Archive: "Archive",
		store.Spam: "Junk Email", store.Trash: "Deleted Items"}
	parent := map[int64]int64{}
	rs, err := a.S.Query(`SELECT id,parent,name FROM folders`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var id, p int64
		var n string
		if err := rs.Scan(&id, &p, &n); err != nil {
			return nil, err
		}
		if parent[id] = p; names[id] == "" {
			names[id] = n
		}
	}
	out := map[int64][]string{}
	for id := range names {
		var path []string
		for at, n := id, 0; at != 0 && n < 64; at, n = parent[at], n+1 {
			path = append([]string{names[at]}, path...)
		}
		out[id] = path
	}
	return out, rs.Err()
}

func freeSpace(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return 1 << 62
	}
	return int64(st.Bavail) * int64(st.Bsize)
}

var errCancelled = errors.New("cancelled")

func (a *App) runExport(job *Export, ids []int64, paths map[int64][]string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("unexpected problem: %v", r)
		}
	}()
	slices.Sort(ids) // oldest first; also the order they lie on the disk
	ids = slices.Compact(ids)
	a.mu.Lock()
	job.Total = len(ids)
	a.mu.Unlock()
	need := int64(0)
	sizes := map[int64]int64{}
	rs, err := a.S.Query(`SELECT id,size FROM messages`)
	if err != nil {
		return err
	}
	for rs.Next() {
		var id, n int64
		rs.Scan(&id, &n)
		sizes[id] = n
	}
	rs.Close()
	for _, id := range ids {
		need += sizes[id] + 4096
	}
	if free := freeSpace(a.exportDir()); need+need/20 > free {
		return fmt.Errorf("Not enough disk space: this export needs about %d MB, and %d MB is free.", need>>20+1, free>>20)
	}

	var parts []string
	var w *pst.Writer
	defer func() {
		if w != nil {
			w.Close()
		}
	}()
	finish := func() error {
		err := w.Finish()
		w = nil
		return err
	}
	const batch = 64
	type loaded struct {
		m   *store.Incoming
		err error
	}
	t0, last := time.Now(), time.Now()
	for at := 0; at < len(ids); at += batch {
		part := ids[at:min(at+batch, len(ids))]
		ms := make([]loaded, len(part))
		var wg sync.WaitGroup
		next := make(chan int)
		for range min(4, runtime.NumCPU()) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range next {
					ms[i].m, ms[i].err = a.S.Load(part[i])
				}
			}()
		}
		for i := range part {
			next <- i
		}
		close(next)
		wg.Wait()
		skipped, missing := 0, 0
		for i, l := range ms {
			if l.err != nil { // deleted meanwhile
				skipped++
				continue
			}
			m, files, gone := a.toPST(l.m)
			missing += gone
			size := sizes[part[i]] + int64(2*len(m.Text)+2*len(m.Headers))
			if w != nil && !w.Fits(size) {
				if err := finish(); err != nil {
					return err
				}
			}
			if w == nil {
				p := filepath.Join(a.exportDir(), fmt.Sprintf("%d.part", len(parts)+1))
				if w, err = pst.Create(p, job.Name); err != nil {
					return err
				}
				parts = append(parts, p)
			}
			if err := w.Add(w.Folder(paths[l.m.Folder]), m, files); os.IsNotExist(err) { // deleted this very moment
				skipped++
			} else if err != nil {
				return err
			}
		}
		a.mu.Lock()
		job.Done += len(part)
		job.Skipped += skipped
		job.Missing += missing
		if s := time.Since(t0).Seconds(); s > 0 {
			job.Rate = int(float64(job.Done) / s)
		}
		stop := job.cancel
		a.mu.Unlock()
		if stop {
			return errCancelled
		}
		if time.Since(last) > time.Second {
			last = time.Now()
			a.Event("export", a.Exports())
		}
	}
	if w == nil {
		return errors.New("None of these messages could be read.")
	}
	if err := finish(); err != nil {
		return err
	}
	now := a.Now()
	base := job.Name + " " + now.Format("2006-01-02 15.04.05")
	for i, p := range parts {
		n := base
		if len(parts) > 1 {
			n += fmt.Sprintf(" part %02d of %02d", i+1, len(parts))
		}
		os.Chtimes(p, now, now) // the parts of one export are listed together
		if err := os.Rename(p, filepath.Join(a.exportDir(), n+".pst")); err != nil {
			return err
		}
	}
	return nil
}

// toPST is the opposite of fromPST. It also counts attachments whose file is
// gone; those are left out.
func (a *App) toPST(in *store.Incoming) (m *pst.Message, files []pst.OutFile, gone int) {
	typ := map[string]int{"to": 1, "cc": 2, "bcc": 3}
	m = &pst.Message{Subject: in.Subject, From: pst.Address{Name: in.From.Name, Email: in.From.Email}, Date: in.Date, Read: !in.Unread,
		Draft: in.Folder == store.Drafts || in.Folder == store.Outbox, Flagged: in.Starred, Replied: in.Replied, Forwarded: in.Forwarded, Importance: in.Importance,
		MessageID: in.MessageID, References: in.Refs, Headers: in.Headers, HTML: in.HTML, Text: in.Text, Categories: in.Labels}
	if refs := strings.Fields(in.Refs); len(refs) > 0 {
		m.InReplyTo = refs[len(refs)-1]
	}
	for _, p := range in.To {
		t := typ[p.Type]
		if t == 0 {
			t = 1
		}
		m.To = append(m.To, pst.Address{Name: p.Name, Email: p.Email, Type: t})
	}
	cids := map[string]string{}
	m.HTML = fileURL.ReplaceAllStringFunc(m.HTML, func(u string) string { // pictures in a draft
		sha := fileURL.FindStringSubmatch(u)[1]
		cids[sha] = sha[:16] + "@mailroom"
		return "cid:" + cids[sha]
	})
	if strings.TrimSpace(m.Text) == "" && m.HTML != "" {
		m.Text = mimex.Text(m.HTML)
	}
	for _, f := range in.Files {
		path := a.S.FilePath(f.SHA)
		if _, err := os.Stat(path); err != nil {
			gone++
			continue
		}
		o := pst.OutFile{Name: f.Name, MIME: f.MIME, ContentID: f.CID, Inline: f.Inline, Size: f.Size, Open: func() (io.ReadCloser, error) { return os.Open(path) }}
		if c := cids[f.SHA]; c != "" {
			o.ContentID, o.Inline = c, true
		}
		files = append(files, o)
	}
	return m, files, gone
}

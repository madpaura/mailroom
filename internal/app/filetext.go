package app

import (
	"context"
	"database/sql"
	"log"
	"path/filepath"
	"strings"
	"time"

	"mailroom/internal/filetext"
)

// fileTextLoop reads the text of attachments for the search, one file at a
// time and with pauses, so that nobody notices.
func (a *App) fileTextLoop() {
	filetext.CacheDir = filepath.Join(a.S.Dir, "cache")
	if err := a.S.QueueAll(); err != nil {
		log.Print("attachment search: ", err)
	}
	var used, told time.Time
	for {
		if !strings.Contains(a.S.Setting("ui"), `"files":false`) && !a.importing() {
			n, err := a.readFiles(context.Background(), 25)
			if err != nil {
				log.Print("attachment search: ", err)
			}
			if n > 0 && err == nil {
				used = time.Now()
				if time.Since(told) > 3*time.Second {
					told = time.Now()
					a.countUnread()
				}
				continue
			}
		}
		a.countUnread()
		if !used.IsZero() && time.Since(used) > time.Minute {
			filetext.Idle()
			used = time.Time{}
		}
		time.Sleep(5 * time.Second)
	}
}

func (a *App) countUnread() {
	n := a.S.QueueLen()
	a.mu.Lock()
	changed := a.unread != n
	a.unread = n
	a.mu.Unlock()
	if changed {
		a.Event("filetext", n)
	}
}

// FilesLeft counts the messages whose attachments cannot be searched yet.
func (a *App) FilesLeft() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.unread
}

// readFiles handles a few queued messages and returns how many.
func (a *App) readFiles(ctx context.Context, limit int) (int, error) {
	ids, err := a.S.Queued(limit)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	type found struct{ sha, text, problem string }
	var got []found
	var done []int64
	start := time.Now()
	for _, id := range ids {
		files, err := a.S.Files(id)
		if err != nil {
			return 0, err
		}
		for _, f := range files {
			if f.Inline || !filetext.Wanted(f.Name, f.MIME) || a.S.HasFileText(f.SHA) {
				continue
			}
			t0 := time.Now()
			g := found{sha: f.SHA}
			t, err := filetext.Read(ctx, a.S.FilePath(f.SHA), f.Name, f.MIME)
			if g.text = t; err != nil {
				g.problem = err.Error()
			}
			got = append(got, g)
			time.Sleep(min(time.Since(t0)/3, 3*time.Second))
		}
		done = append(done, id)
		if time.Since(start) > 3*time.Second {
			break
		}
	}
	return len(done), a.S.Tx(func(tx *sql.Tx) error {
		for _, g := range got {
			if err := a.S.SaveFileText(tx, g.sha, g.text, g.problem); err != nil {
				return err
			}
		}
		for _, id := range done {
			if err := a.S.Reindex(tx, id); err != nil {
				return err
			}
		}
		return nil
	})
}

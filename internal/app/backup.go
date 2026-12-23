package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"mailroom/internal/store"
)

// A backup folder holds a dated copy of the database for each of the last few
// nights, and one shared copy of every attachment file. Attachments are named
// by their content and never change, so each night only new ones are copied.
//
//	mailroom-backup        marks the folder as ours, so an unplugged disk is noticed
//	mail-2026-12-23.db     everything except the files
//	files/ab/ab12...       attachments and original messages
//	secret.key, background

const backupMark = "mailroom-backup"

// Backup is the user's choice and the outcome of the last run.
type Backup struct {
	On   bool   `json:"on"`
	Dir  string `json:"dir"`
	At   string `json:"at"`   // time of day, 15:04
	Keep int    `json:"keep"` // how many nights

	Tried int64  `json:"tried"` // when the last run started
	Done  int64  `json:"done"`  // when the last good one started
	Error string `json:"error"`
	Size  int64  `json:"size"`

	Running  bool   `json:"running"`
	Step     string `json:"step"`
	Percent  int    `json:"percent"`
	SameDisk bool   `json:"sameDisk"`
}

func (a *App) backupSaved() Backup {
	b := Backup{Dir: a.BackupDir, At: "02:30", Keep: 3}
	json.Unmarshal([]byte(a.S.Setting("backup")), &b)
	return b
}

// Backup is the current state, for the settings page.
func (a *App) Backup() Backup {
	b := a.backupSaved()
	a.mu.Lock()
	b.Running, b.Step, b.Percent = a.bak.stop != nil, a.bak.step, a.bak.percent
	a.mu.Unlock()
	b.SameDisk = b.Dir != "" && sameDisk(b.Dir, a.S.Dir)
	return b
}

func sameDisk(x, y string) bool {
	var p, q syscall.Stat_t
	return syscall.Stat(x, &p) == nil && syscall.Stat(y, &q) == nil && p.Dev == q.Dev
}

func (a *App) saveBackup(b Backup) {
	b.Running, b.Step, b.Percent, b.SameDisk = false, "", 0, false
	j, _ := json.Marshal(b)
	a.S.SetSetting("backup", string(j))
	a.Event("backup", a.Backup())
}

// SetBackup stores the user's choice after checking the folder can be used.
func (a *App) SetBackup(on bool, dir, at string, keep int) error {
	if _, err := time.Parse("15:04", at); err != nil {
		return errors.New("Choose a time of day.")
	}
	b := a.backupSaved()
	b.On, b.At, b.Keep = on, at, min(max(keep, 1), 60)
	if dir = strings.TrimSpace(dir); dir != "" {
		dir = filepath.Clean(dir)
	}
	if on || dir != "" {
		if !filepath.IsAbs(dir) {
			return errors.New("Give the full path of a folder on the Mailroom computer.")
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return fmt.Errorf("There is no folder %s on the Mailroom computer.", dir)
		}
		if r, err := filepath.Rel(a.S.Dir, dir); err == nil && r != ".." && !strings.HasPrefix(r, "../") {
			return errors.New("That is inside Mailroom's own data folder. Choose a folder on another disk.")
		}
		if err := os.WriteFile(filepath.Join(dir, backupMark), []byte("Mailroom keeps backups in this folder.\n"), 0o600); err != nil {
			return fmt.Errorf("Mailroom may not write to %s. Change the owner of that folder to the user Mailroom runs as.", dir)
		}
	}
	if dir != b.Dir {
		b.Tried, b.Done, b.Error, b.Size = 0, 0, "", 0
	}
	b.Dir = dir
	a.saveBackup(b)
	return nil
}

// due says whether a nightly backup should start now. One that was missed,
// because the computer was off, runs as soon as possible.
func (b *Backup) due(now time.Time) bool {
	t, err := time.Parse("15:04", b.At)
	if !b.On || err != nil {
		return false
	}
	at := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if at.After(now) {
		at = at.AddDate(0, 0, -1)
	}
	if b.Done >= at.Unix() {
		return false
	}
	return b.Tried < at.Unix() || now.Unix()-b.Tried > 3600
}

func (a *App) backupLoop() {
	for {
		time.Sleep(20 * time.Second)
		if b := a.backupSaved(); b.due(time.Now()) {
			a.RunBackup()
		}
	}
}

func (a *App) CancelBackup() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bak.stop != nil {
		a.bak.stop()
	}
}

// RunBackup makes one backup now and records how it went.
func (a *App) RunBackup() error {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	a.mu.Lock()
	if a.bak.stop != nil {
		a.mu.Unlock()
		return errors.New("A backup is already running.")
	}
	a.bak = backupRun{stop: stop}
	a.mu.Unlock()
	start := time.Now()
	b := a.backupSaved()
	size, err := a.backup(ctx, b, start)
	a.mu.Lock()
	a.bak = backupRun{}
	a.mu.Unlock()
	was := b.Error
	b = a.backupSaved() // the choice may have changed meanwhile
	b.Tried = start.Unix()
	switch {
	case ctx.Err() != nil:
		b.Error = "The last backup was cancelled."
	case err != nil:
		b.Error = err.Error()
		if was != b.Error {
			a.Notify(Note{Title: "Backup failed", Body: b.Error, URL: "#/settings/backup", Tag: "backup"})
		}
	default:
		b.Error, b.Done, b.Size = "", start.Unix(), size
	}
	a.saveBackup(b)
	return err
}

type backupRun struct {
	stop    func()
	step    string
	percent int
	shown   time.Time
}

func (a *App) backupStep(step string, done, total int64) {
	a.mu.Lock()
	p := 0
	if total > 0 {
		p = int(min(100, done*100/total))
	}
	show := a.bak.step != step || time.Since(a.bak.shown) > time.Second
	a.bak.step, a.bak.percent = step, p
	if show {
		a.bak.shown = time.Now()
	}
	a.mu.Unlock()
	if show {
		a.Event("backup", a.Backup())
	}
}

func isSHA(n string) bool { return len(n) == 64 && strings.Trim(n, "0123456789abcdef") == "" }

// contentFiles lists a files folder: name to size.
func contentFiles(root string) (map[string]int64, error) {
	out := map[string]int64{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if !d.IsDir() && isSHA(d.Name()) {
			if st, err := d.Info(); err == nil {
				out[d.Name()] = st.Size()
			}
		}
		return nil
	})
	return out, err
}

func contentPath(root, sha string) string { return filepath.Join(root, "files", sha[:2], sha) }

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

// copyFile copies through a temporary name, so a file is there whole or not at
// all. With sha set, the content must match it.
func copyFile(ctx context.Context, from, to, sha string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	tmp := to + ".part"
	g, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(g, h), ctxReader{ctx, f})
	if e := g.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if sha != "" && hex.EncodeToString(h.Sum(nil)) != sha {
		return errDamaged
	}
	return os.Rename(tmp, to)
}

var errDamaged = errors.New("the file is damaged")

func snapshots(dir string) []string {
	l, _ := filepath.Glob(filepath.Join(dir, "mail-????-??-??.db"))
	slices.Sort(l)
	return l
}

func (a *App) backup(ctx context.Context, b Backup, now time.Time) (int64, error) {
	if b.Dir == "" {
		return 0, errors.New("Choose a backup folder first.")
	}
	if _, err := os.Stat(filepath.Join(b.Dir, backupMark)); err != nil {
		return 0, fmt.Errorf("The backup folder %s is not there. Is the disk connected?", b.Dir)
	}
	a.S.Sweep.Lock() // a file listed in the database copy must not vanish before it is copied
	defer a.S.Sweep.Unlock()

	have, err := contentFiles(filepath.Join(b.Dir, "files"))
	if err != nil {
		return 0, err
	}
	live, err := contentFiles(filepath.Join(a.S.Dir, "files"))
	if err != nil {
		return 0, err
	}
	var add int64
	for n, size := range live {
		if have[n] != size {
			add += size + 4096
		}
	}
	dbSize := int64(0)
	if st, err := os.Stat(filepath.Join(a.S.Dir, "mail.db")); err == nil {
		dbSize = st.Size()
	}
	if free := freeSpace(b.Dir); add+dbSize+dbSize/20 > free {
		return 0, fmt.Errorf("The backup disk is too full: %d MB are needed and %d MB are free.", (add+dbSize)>>20+1, free>>20)
	}

	a.backupStep("Copying the database", 0, 1)
	final := filepath.Join(b.Dir, "mail-"+now.Format("2006-01-02")+".db")
	tmp := final + ".part"
	os.Remove(tmp)
	defer os.Remove(tmp)
	if f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY, 0o600); err != nil { // so only we can read it
		return 0, err
	} else {
		f.Close()
	}
	quit := make(chan struct{})
	go func() {
		for {
			select {
			case <-quit:
				return
			case <-time.After(time.Second):
				if st, err := os.Stat(tmp); err == nil {
					a.backupStep("Copying the database", st.Size(), dbSize)
				}
			}
		}
	}()
	err = a.S.CopyTo(ctx, tmp)
	close(quit)
	if err != nil {
		return 0, fmt.Errorf("The database could not be copied: %w", err)
	}
	a.backupStep("Checking the database copy", 0, 0)
	if err := store.Check(ctx, tmp); err != nil {
		return 0, fmt.Errorf("The copy of the database is damaged: %w", err)
	}

	// Files that arrive from now on are not in the database copy.
	var done int64
	for n, size := range live {
		if have[n] == size {
			continue
		}
		if err := copyFile(ctx, contentPath(a.S.Dir, n), contentPath(b.Dir, n), ""); err != nil && !os.IsNotExist(err) {
			return 0, fmt.Errorf("Copying attachments stopped: %w", err)
		}
		have[n] = size
		done += size + 4096
		a.backupStep("Copying attachments", done, add)
	}
	// Whatever came between listing the files and copying the database.
	refs, err := store.Refs(ctx, tmp)
	if err != nil {
		return 0, err
	}
	for n := range refs {
		if _, ok := have[n]; !ok && isSHA(n) {
			if err := copyFile(ctx, contentPath(a.S.Dir, n), contentPath(b.Dir, n), ""); err != nil && !os.IsNotExist(err) {
				return 0, fmt.Errorf("Copying attachments stopped: %w", err)
			}
		}
	}
	for _, n := range []string{"secret.key", "background"} {
		if err := copyFile(ctx, filepath.Join(a.S.Dir, n), filepath.Join(b.Dir, n), ""); err != nil && !os.IsNotExist(err) {
			return 0, err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		return 0, err
	}
	if d, err := os.Open(b.Dir); err == nil {
		err = unix.Syncfs(int(d.Fd())) // on the disk for real, not only in memory
		d.Close()
		if err != nil {
			return 0, fmt.Errorf("The backup disk reported an error: %w", err)
		}
	}
	a.backupStep("Tidying up", 0, 0)
	if err := pruneBackup(ctx, b.Dir, b.Keep, have, live); err != nil {
		return 0, err
	}
	var size int64
	for _, n := range have {
		size += n
	}
	for _, p := range snapshots(b.Dir) {
		if st, err := os.Stat(p); err == nil {
			size += st.Size()
		}
	}
	return size, nil
}

// pruneBackup removes the oldest database copies, then the files that none of
// the remaining ones mentions.
func pruneBackup(ctx context.Context, dir string, keep int, have, live map[string]int64) error {
	l := snapshots(dir)
	for len(l) > keep {
		if err := os.Remove(l[0]); err != nil {
			return err
		}
		l = l[1:]
	}
	gone := map[string]bool{}
	for n := range have {
		if _, ok := live[n]; !ok {
			gone[n] = true
		}
	}
	for _, p := range l {
		if len(gone) == 0 {
			return nil
		}
		refs, err := store.Refs(ctx, p)
		if err != nil {
			return nil // not sure, so delete nothing
		}
		for n := range refs {
			delete(gone, n)
		}
	}
	for n := range gone {
		os.Remove(contentPath(dir, n))
		delete(have, n)
	}
	return nil
}

var snapName = regexp.MustCompile(`^mail-(\d{4}-\d\d-\d\d)\.db$`)

// Restore puts a backup into an empty or existing data folder. What was there
// is renamed, not deleted. day may be empty for the newest copy.
func Restore(dir, data, day string, say func(string, ...any)) error {
	ctx := context.Background()
	l := snapshots(dir)
	if len(l) == 0 {
		return fmt.Errorf("there is no Mailroom backup in %s", dir)
	}
	from := l[len(l)-1]
	if day != "" {
		from = filepath.Join(dir, "mail-"+day+".db")
		if !slices.Contains(l, from) {
			var days []string
			for _, p := range l {
				days = append(days, snapName.FindStringSubmatch(filepath.Base(p))[1])
			}
			return fmt.Errorf("there is no backup of %s. Choose one of: %s", day, strings.Join(days, ", "))
		}
	}
	say("Restoring %s", from)
	if err := store.Check(ctx, from); err != nil {
		return fmt.Errorf("%s is damaged: %w. Try an earlier day", from, err)
	}
	refs, err := store.Refs(ctx, from)
	if err != nil {
		return err
	}
	have, err := contentFiles(filepath.Join(data, "files"))
	if err != nil {
		return err
	}
	st, err := os.Stat(from)
	if err != nil {
		return err
	}
	need, missing, bad := st.Size(), 0, 0
	for n := range refs {
		if st, err := os.Stat(contentPath(dir, n)); err == nil && have[n] != st.Size() {
			need += st.Size() + 4096
		}
	}
	if err := os.MkdirAll(data, 0o700); err != nil {
		return err
	}
	if free := freeSpace(data); need > free {
		return fmt.Errorf("not enough disk space: %d MB are needed and %d MB are free", need>>20+1, free>>20)
	}
	i := 0
	for n := range refs {
		if i++; i%5000 == 0 {
			say("%d of %d files", i, len(refs))
		}
		src := contentPath(dir, n)
		st, err := os.Stat(src)
		if err != nil {
			if _, ok := have[n]; !ok {
				missing++
			}
			continue
		}
		if have[n] == st.Size() {
			continue
		}
		if err := copyFile(ctx, src, contentPath(data, n), n); err == errDamaged {
			bad++
		} else if err != nil {
			return err
		}
	}
	next := filepath.Join(data, "mail.db.restoring")
	if err := copyFile(ctx, from, next, ""); err != nil {
		return err
	}
	stamp := ".before-restore-" + time.Now().Format("20060102-150405")
	for _, n := range []string{"mail.db", "mail.db-wal", "mail.db-shm", "secret.key"} {
		p := filepath.Join(data, n)
		if _, err := os.Stat(p); err == nil {
			// The three database files belong together, so the stamp goes in front of the ending.
			q := filepath.Join(data, strings.Replace(n, "mail.db", "mail.db"+stamp, 1))
			if n == "secret.key" {
				q = p + stamp
			}
			if err := os.Rename(p, q); err != nil {
				return err
			}
		}
	}
	for _, n := range []string{"secret.key", "background"} {
		if err := copyFile(ctx, filepath.Join(dir, n), filepath.Join(data, n), ""); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := os.Rename(next, filepath.Join(data, "mail.db")); err != nil {
		return err
	}
	var count int
	if db, err := sql.Open("sqlite3", "file:"+filepath.Join(data, "mail.db")); err == nil {
		db.QueryRow(`SELECT count(*) FROM messages`).Scan(&count)
		// Mail that was waiting that night has probably left since. Never send it twice.
		db.Exec(`UPDATE outbox SET send_at=?, error='This came back from a backup. Check whether it was already sent before you retry.'`, int64(giveUp))
		db.Close()
	}
	say("Restored %d messages and %d files.", count, len(refs)-missing-bad)
	if missing+bad > 0 {
		say("%d attachment files were missing and %d damaged in the backup. The messages themselves are complete.", missing, bad)
	}
	return nil
}

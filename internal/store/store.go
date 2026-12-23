// Package store keeps all mail in one SQLite database plus a folder of
// attachment files named by content hash.
//
// Message ids are the message date in seconds shifted left 20 bits, so
// ordering by id is ordering by date. That lets both folder lists and
// full-text search walk an index newest-first and stop after one screenful,
// which is what keeps them fast no matter how large the mailbox is.
package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
	_ "github.com/mattn/go-sqlite3"
)

const schema = `
CREATE TABLE IF NOT EXISTS folders(
  id INTEGER PRIMARY KEY, parent INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL,
  kind TEXT NOT NULL DEFAULT '', total INTEGER NOT NULL DEFAULT 0, unread INTEGER NOT NULL DEFAULT 0);
CREATE UNIQUE INDEX IF NOT EXISTS folders_name ON folders(parent, name COLLATE NOCASE);
CREATE TABLE IF NOT EXISTS messages(
  id INTEGER PRIMARY KEY, folder INTEGER NOT NULL, conv INTEGER NOT NULL, mid INTEGER NOT NULL,
  dedupe INTEGER, unread INTEGER NOT NULL, starred INTEGER NOT NULL DEFAULT 0,
  replied INTEGER NOT NULL DEFAULT 0, forwarded INTEGER NOT NULL DEFAULT 0,
  importance INTEGER NOT NULL DEFAULT 1, size INTEGER NOT NULL DEFAULT 0, files INTEGER NOT NULL DEFAULT 0,
  account INTEGER NOT NULL DEFAULT 0, subject TEXT NOT NULL, from_name TEXT NOT NULL, from_email TEXT NOT NULL,
  to_line TEXT NOT NULL, snippet TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS m_folder ON messages(folder, id, conv);
CREATE INDEX IF NOT EXISTS m_conv ON messages(conv, folder, id);
CREATE INDEX IF NOT EXISTS m_mid ON messages(mid);
CREATE UNIQUE INDEX IF NOT EXISTS m_dedupe ON messages(dedupe) WHERE dedupe IS NOT NULL;
CREATE INDEX IF NOT EXISTS m_unread ON messages(folder, id) WHERE unread=1;
CREATE INDEX IF NOT EXISTS m_starred ON messages(id) WHERE starred=1;
CREATE TABLE IF NOT EXISTS bodies(
  id INTEGER PRIMARY KEY, html BLOB, text BLOB, headers BLOB, people TEXT NOT NULL,
  message_id TEXT NOT NULL DEFAULT '', refs TEXT NOT NULL DEFAULT '', raw TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS attachments(
  id INTEGER PRIMARY KEY, msg INTEGER NOT NULL, name TEXT NOT NULL, mime TEXT NOT NULL,
  size INTEGER NOT NULL, cid TEXT NOT NULL, inline INTEGER NOT NULL, sha TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS a_msg ON attachments(msg);
CREATE INDEX IF NOT EXISTS a_sha ON attachments(sha);
CREATE TABLE IF NOT EXISTS threads(ref INTEGER PRIMARY KEY, conv INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS labels(id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, color TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS message_labels(label INTEGER, msg INTEGER, PRIMARY KEY(label, msg)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS ml_msg ON message_labels(msg);
CREATE TABLE IF NOT EXISTS contacts(email TEXT PRIMARY KEY COLLATE NOCASE, name TEXT NOT NULL, sent INTEGER NOT NULL DEFAULT 0, seen INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS accounts(id INTEGER PRIMARY KEY, config TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS pop_seen(account INTEGER, uid TEXT, at INTEGER, PRIMARY KEY(account, uid)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS rules(id INTEGER PRIMARY KEY, pos INTEGER NOT NULL, config TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS settings(k TEXT PRIMARY KEY, v TEXT NOT NULL) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS outbox(msg INTEGER PRIMARY KEY, send_at INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', eml TEXT NOT NULL, rcpt TEXT NOT NULL, account INTEGER NOT NULL, draft TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS filetext(sha TEXT PRIMARY KEY, text BLOB, error TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS filequeue(msg INTEGER PRIMARY KEY);
CREATE TRIGGER IF NOT EXISTS a_queue AFTER INSERT ON attachments WHEN new.inline=0 BEGIN
  INSERT OR IGNORE INTO filequeue VALUES(new.msg); END;
CREATE TABLE IF NOT EXISTS devices(id INTEGER PRIMARY KEY, endpoint TEXT NOT NULL UNIQUE, name TEXT NOT NULL, config TEXT NOT NULL, added INTEGER NOT NULL, error TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS snoozed(msg INTEGER PRIMARY KEY, until INTEGER NOT NULL, folder INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS away(email TEXT PRIMARY KEY, at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS pinned(msg INTEGER PRIMARY KEY, folder INTEGER NOT NULL, at INTEGER NOT NULL, why TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS followup(msg INTEGER PRIMARY KEY, at INTEGER NOT NULL);
CREATE TRIGGER IF NOT EXISTS m_moved AFTER UPDATE OF folder ON messages WHEN old.folder<>new.folder BEGIN
  DELETE FROM snoozed WHERE msg=new.id; DELETE FROM pinned WHERE msg=new.id; END;
CREATE TRIGGER IF NOT EXISTS m_gone AFTER DELETE ON messages BEGIN
  DELETE FROM snoozed WHERE msg=old.id; DELETE FROM pinned WHERE msg=old.id; DELETE FROM followup WHERE msg=old.id; END;
CREATE TABLE IF NOT EXISTS events(id INTEGER PRIMARY KEY, uid TEXT NOT NULL UNIQUE, first INTEGER NOT NULL, last INTEGER NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS e_last ON events(last);
CREATE TABLE IF NOT EXISTS tasks(id INTEGER PRIMARY KEY, uid TEXT NOT NULL UNIQUE, due TEXT NOT NULL, done INTEGER NOT NULL, remind INTEGER NOT NULL, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions(token TEXT PRIMARY KEY, expires INTEGER NOT NULL) WITHOUT ROWID;
CREATE VIRTUAL TABLE IF NOT EXISTS fts USING fts5(subject, sender, people, body, files,
  content='', contentless_delete=1, tokenize="unicode61 remove_diacritics 2", prefix='2 3 4');
CREATE TRIGGER IF NOT EXISTS m_ins AFTER INSERT ON messages BEGIN
  UPDATE folders SET total=total+1, unread=unread+new.unread WHERE id=new.folder; END;
CREATE TRIGGER IF NOT EXISTS m_del AFTER DELETE ON messages BEGIN
  UPDATE folders SET total=total-1, unread=unread-old.unread WHERE id=old.folder; END;
CREATE TRIGGER IF NOT EXISTS m_upd AFTER UPDATE OF folder, unread ON messages
  WHEN old.folder<>new.folder OR old.unread<>new.unread BEGIN
  UPDATE folders SET total=total-1, unread=unread-old.unread WHERE id=old.folder;
  UPDATE folders SET total=total+1, unread=unread+new.unread WHERE id=new.folder; END;
`

// Built-in folder ids.
const (
	Inbox = iota + 1
	Drafts
	Sent
	Outbox
	Archive
	Spam
	Trash
	Snoozed
	firstCustom = 100
)

var builtin = []struct {
	id         int64
	name, kind string
}{{Inbox, "Inbox", "inbox"}, {Drafts, "Drafts", "drafts"}, {Sent, "Sent", "sent"}, {Outbox, "Outbox", "outbox"},
	{Archive, "Archive", "archive"}, {Spam, "Spam", "spam"}, {Trash, "Trash", "trash"}, {Snoozed, "Snoozed", "snoozed"}}

type Store struct {
	Dir string
	w   *sql.DB // the only connection that writes
	r   *sql.DB
	enc *zstd.Encoder
	dec *zstd.Decoder
	mu  sync.Mutex // serialises write transactions

	Sweep sync.Mutex // held while unused files may not be deleted
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, err
	}
	os.Chmod(dir, 0o700)
	base := "file:" + filepath.Join(dir, "mail.db") + "?_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=30000&_temp_store=MEMORY"
	w, err := sql.Open("sqlite3", base+"&_txlock=immediate&_cache_size=-131072")
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	if _, err := w.Exec(schema); err != nil {
		w.Close()
		return nil, err
	}
	w.Exec(`INSERT INTO fts(fts, rank) VALUES('hashsize', 33554432)`)
	w.Exec(`PRAGMA journal_size_limit=268435456`)
	for _, b := range builtin {
		if _, err := w.Exec(`INSERT OR IGNORE INTO folders(id,name,kind) VALUES(?,?,?)`, b.id, b.name, b.kind); err != nil {
			return nil, err
		}
		// When the user has a folder of that name already, ours needs another one.
		w.Exec(`INSERT OR IGNORE INTO folders(id,name,kind) VALUES(?,?,?)`, b.id, b.name+" mail", b.kind)
	}
	w.Exec(`INSERT OR IGNORE INTO folders(id,name,kind) VALUES(?,'','reserved')`, firstCustom)
	r, err := sql.Open("sqlite3", base+"&_query_only=1&_cache_size=-65536&_mmap_size=2147483648")
	if err != nil {
		return nil, err
	}
	r.SetMaxOpenConns(8)
	r.SetMaxIdleConns(8)
	enc, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedDefault))
	dec, _ := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(512<<20))
	return &Store{Dir: dir, w: w, r: r, enc: enc, dec: dec}, nil
}

// Warm reads the message list and its indexes once, so they are in memory
// before anyone opens a folder. Without this the first visit to each folder,
// and the first search for each word, waits for dozens of scattered disk reads.
func (s *Store) Warm() {
	for _, q := range []string{`SELECT count(*) FROM messages INDEXED BY m_folder WHERE folder>0`, `SELECT count(*) FROM messages INDEXED BY m_conv WHERE conv>0`,
		`SELECT count(*) FROM message_labels`, `SELECT total(length(snippet)) FROM messages`} {
		var n float64
		s.r.QueryRow(q).Scan(&n)
	}
}

func (s *Store) Close() {
	s.r.Close()
	s.w.Exec("PRAGMA optimize")
	s.w.Close()
}

func (s *Store) pack(v string) []byte {
	if v == "" {
		return nil
	}
	return s.enc.EncodeAll([]byte(v), nil)
}

func (s *Store) unpack(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	v, _ := s.dec.DecodeAll(b, nil)
	return string(v)
}

// Tx runs fn in a write transaction.
func (s *Store) Tx(fn func(*sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.w.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) Exec(q string, args ...any) error {
	return s.Tx(func(tx *sql.Tx) error { _, err := tx.Exec(q, args...); return err })
}

func (s *Store) Query(q string, args ...any) (*sql.Rows, error) { return s.r.Query(q, args...) }
func (s *Store) QueryRow(q string, args ...any) *sql.Row        { return s.r.QueryRow(q, args...) }

// Hash is the 63-bit key used for message ids and duplicate checks.
func Hash(v string) int64 {
	h := fnv.New64a()
	io.WriteString(h, v)
	return int64(h.Sum64() >> 1)
}

func NormID(id string) string { return strings.ToLower(strings.Trim(strings.TrimSpace(id), "<>")) }

type Person struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Type  string `json:"type,omitempty"` // to, cc, bcc
}

func (p Person) Label() string {
	if p.Name != "" {
		return p.Name
	}
	return p.Email
}

type File struct {
	ID     int64  `json:"id,omitempty"`
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	Size   int64  `json:"size"`
	CID    string `json:"cid,omitempty"`
	Inline bool   `json:"inline,omitempty"`
	SHA    string `json:"sha"`
}

// URL is where the web page shows the file, ready to be placed in HTML.
func (f File) URL() string {
	return "/api/blob/" + f.SHA + "?mime=" + url.QueryEscape(f.MIME) + "&amp;name=" + url.QueryEscape(f.Name)
}

// Incoming is a message ready to be stored.
type Incoming struct {
	ID                                  int64 // set by Insert
	Folder, Account                     int64
	Date                                time.Time
	Subject                             string
	From                                Person
	To                                  []Person
	HTML, Text, Headers                 string
	Plain                               string // searchable text; falls back to Text
	MessageID, InReplyTo, Refs          string
	ConvKey                             string
	Unread, Starred, Replied, Forwarded bool
	Importance                          int
	Files                               []File
	Labels                              []string
	Raw                                 string // content hash of the original source
	Dedupe                              string // when set, a second copy is dropped
	Size                                int64
	folderKind                          string
	measured                            bool
}

// Measure sets Size to what the message takes: its text and its files.
func (m *Incoming) Measure() {
	if m.measured {
		return
	}
	m.measured = true
	for _, f := range m.Files {
		m.Size += f.Size
	}
	m.Size += int64(len(m.HTML) + len(m.Text))
}

// FileCount is the number of attachments, without pictures shown in the text.
func (m *Incoming) FileCount() int {
	n := 0
	for _, f := range m.Files {
		if !f.Inline {
			n++
		}
	}
	return n
}

// ToLine names the first recipients, for the message list.
func (m *Incoming) ToLine() string {
	var out []string
	for _, p := range m.To {
		if p.Type != "bcc" && len(out) < 6 {
			out = append(out, p.Label())
		}
	}
	return strings.Join(out, ", ")
}

// Snippet collapses whitespace and shortens text for one-line display.
func Snippet(s string, n int) string {
	var b strings.Builder
	sp := false
	for _, r := range s {
		if r <= ' ' || r == '\u00a0' || r == '\u200c' || r == '\u200b' || r == '\ufeff' || r == '\u034f' || r == '\u00ad' {
			sp = b.Len() > 0
			continue
		}
		if sp {
			b.WriteByte(' ')
			sp = false
		}
		b.WriteRune(r)
		if b.Len() >= n {
			break
		}
	}
	return b.String()
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// NextID proposes an id for a date. Insert resolves collisions.
func NextID(t time.Time, salt string) int64 {
	sec := t.Unix()
	if sec < 1 {
		sec = 1
	}
	if sec > 1<<32 {
		sec = 1 << 32
	}
	return sec<<20 | Hash(salt)&0xfffff
}

var ErrDuplicate = errors.New("duplicate message")

// Insert stores one message inside tx. For bulk loads, insert in id order:
// the full-text index is much cheaper to build that way.
func (s *Store) Insert(tx *sql.Tx, m *Incoming) error {
	mid := NormID(m.MessageID)
	if m.ID == 0 {
		m.ID = NextID(m.Date, mid+m.Subject+m.From.Email)
	}
	var dd any
	if m.Dedupe != "" {
		h := Hash(m.Dedupe)
		var x int
		if tx.QueryRow(`SELECT 1 FROM messages WHERE dedupe=?`, h).Scan(&x) == nil {
			return ErrDuplicate
		}
		dd = h
	}
	for {
		var x int
		if tx.QueryRow(`SELECT 1 FROM messages WHERE id=?`, m.ID).Scan(&x) != nil {
			break
		}
		m.ID++
	}

	// Threading: every id this message mentions points at one conversation.
	var keys []int64
	if m.ConvKey != "" {
		keys = append(keys, Hash("ci:"+m.ConvKey))
	}
	if mid != "" {
		keys = append(keys, Hash(mid))
	}
	refs := strings.FieldsFunc(m.Refs+" "+m.InReplyTo, func(r rune) bool { return r <= ' ' || r == ',' || r == '<' || r == '>' })
	if len(refs) > 40 {
		refs = append(refs[:5:5], refs[len(refs)-35:]...)
	}
	for _, r := range refs {
		if strings.Contains(r, "@") {
			keys = append(keys, Hash(NormID(r)))
		}
	}
	conv := int64(0)
	for _, k := range keys {
		var c int64
		if tx.QueryRow(`SELECT conv FROM threads WHERE ref=?`, k).Scan(&c) == nil {
			if conv == 0 {
				conv = c
			} else if c != conv {
				if _, err := tx.Exec(`UPDATE messages SET conv=? WHERE conv=?`, conv, c); err != nil {
					return err
				}
				tx.Exec(`UPDATE threads SET conv=? WHERE ref=?`, conv, k)
			}
		}
	}
	if conv == 0 {
		conv = m.ID
	}
	for _, k := range keys {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO threads VALUES(?,?)`, k, conv); err != nil {
			return err
		}
	}

	if m.Plain == "" {
		m.Plain = m.Text
	}
	m.Measure()
	names := []string{}
	for _, f := range m.Files {
		if !f.Inline {
			names = append(names, f.Name)
		}
	}
	_, err := tx.Exec(`INSERT INTO messages(id,folder,conv,mid,dedupe,unread,starred,replied,forwarded,importance,size,files,account,subject,from_name,from_email,to_line,snippet)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.ID, m.Folder, conv, Hash(mid), dd, m.Unread, m.Starred, m.Replied, m.Forwarded, m.Importance, m.Size, m.FileCount(), m.Account,
		m.Subject, m.From.Name, m.From.Email, m.ToLine(), Snippet(m.Plain, 180))
	if err != nil {
		return err
	}
	pj, _ := json.Marshal(m.To)
	if _, err = tx.Exec(`INSERT INTO bodies VALUES(?,?,?,?,?,?,?,?)`, m.ID, s.pack(m.HTML), s.pack(m.Text), s.pack(m.Headers), string(pj),
		m.MessageID, strings.TrimSpace(m.Refs+" "+m.InReplyTo), m.Raw); err != nil {
		return err
	}
	for i := range m.Files {
		f := &m.Files[i]
		res, err := tx.Exec(`INSERT INTO attachments(msg,name,mime,size,cid,inline,sha) VALUES(?,?,?,?,?,?,?)`, m.ID, f.Name, f.MIME, f.Size, f.CID, f.Inline, f.SHA)
		if err != nil {
			return err
		}
		f.ID, _ = res.LastInsertId()
	}
	if err = index(tx, m.ID, m.Subject, m.From.Name+" "+m.From.Email, m.To, clip(m.Plain, 512<<10), names); err != nil {
		return err
	}
	for _, l := range m.Labels {
		if err := AddLabel(tx, m.ID, l); err != nil {
			return err
		}
	}
	return nil
}

var labelColors = []string{"#1a73e8", "#188038", "#d93025", "#e37400", "#9334e6", "#12858d", "#c5221f", "#5f6368", "#b80672", "#7b5e00"}

func AddLabel(tx *sql.Tx, msg int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM labels WHERE name=?`, name).Scan(&id); err != nil {
		res, err := tx.Exec(`INSERT INTO labels(name,color) VALUES(?,?)`, name, labelColors[Hash(name)%int64(len(labelColors))])
		if err != nil {
			return err
		}
		id, _ = res.LastInsertId()
	}
	_, err := tx.Exec(`INSERT OR IGNORE INTO message_labels VALUES(?,?)`, id, msg)
	return err
}

// Delete removes messages for good.
func (s *Store) Delete(tx *sql.Tx, ids []int64) error {
	for _, id := range ids {
		for _, q := range []string{`DELETE FROM fts WHERE rowid=?`, `DELETE FROM messages WHERE id=?`, `DELETE FROM bodies WHERE id=?`,
			`DELETE FROM attachments WHERE msg=?`, `DELETE FROM message_labels WHERE msg=?`, `DELETE FROM outbox WHERE msg=?`, `DELETE FROM filequeue WHERE msg=?`} {
			if _, err := tx.Exec(q, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// EnsureFolder returns the folder at path, creating what is missing.
func EnsureFolder(tx *sql.Tx, parent int64, path []string) (int64, error) {
	for _, n := range path {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		var id int64
		err := tx.QueryRow(`SELECT id FROM folders WHERE parent=? AND name=?`, parent, n).Scan(&id)
		if err == sql.ErrNoRows {
			res, err := tx.Exec(`INSERT INTO folders(parent,name) VALUES(?,?)`, parent, n)
			if err != nil {
				return 0, err
			}
			id, _ = res.LastInsertId()
		} else if err != nil {
			return 0, err
		}
		parent = id
	}
	return parent, nil
}

// SaveFile streams content into the attachment store.
func (s *Store) SaveFile(r io.Reader) (sha string, n int64, err error) {
	f, err := os.CreateTemp(filepath.Join(s.Dir, "files"), "in-*")
	if err != nil {
		return "", 0, err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	n, err = io.Copy(io.MultiWriter(f, h), r)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return "", n, err
	}
	sha = hex.EncodeToString(h.Sum(nil))
	p := s.FilePath(sha)
	if _, e := os.Stat(p); e == nil {
		return sha, n, nil
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", n, err
	}
	return sha, n, os.Rename(f.Name(), p)
}

func (s *Store) FilePath(sha string) string {
	if len(sha) != 64 || strings.Trim(sha, "0123456789abcdef") != "" {
		return filepath.Join(s.Dir, "files", "invalid")
	}
	return filepath.Join(s.Dir, "files", sha[:2], sha)
}

// SweepFiles deletes attachment files nothing refers to any more. Files newer
// than a day are kept because a draft or running import may be about to use them.
func (s *Store) SweepFiles() (n int, err error) {
	s.Sweep.Lock()
	defer s.Sweep.Unlock()
	root := filepath.Join(s.Dir, "files")
	return n, filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		st, err := d.Info()
		if err != nil || time.Since(st.ModTime()) < 24*time.Hour {
			return nil
		}
		var x int
		if s.r.QueryRow(`SELECT 1 FROM attachments WHERE sha=?1 UNION ALL SELECT 1 FROM outbox WHERE eml=?1 UNION ALL SELECT 1 FROM bodies WHERE raw=?1 LIMIT 1`, d.Name()).Scan(&x) == sql.ErrNoRows {
			if os.Remove(p) == nil {
				s.Exec(`DELETE FROM filetext WHERE sha=?`, d.Name())
				n++
			}
		}
		return nil
	})
}

func (s *Store) Setting(k string) string {
	var v string
	s.r.QueryRow(`SELECT v FROM settings WHERE k=?`, k).Scan(&v)
	return v
}

func (s *Store) SetSetting(k, v string) error {
	return s.Exec(`INSERT INTO settings VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
}

func (s *Store) SeeContact(tx *sql.Tx, p Person, sent bool) {
	if !strings.Contains(p.Email, "@") || len(p.Email) > 200 {
		return
	}
	n := 0
	if sent {
		n = 1
	}
	tx.Exec(`INSERT INTO contacts VALUES(?,?,?,1) ON CONFLICT(email) DO UPDATE SET
		name=CASE WHEN excluded.name<>'' AND name='' THEN excluded.name ELSE name END, sent=sent+excluded.sent, seen=seen+1`, p.Email, p.Name, n)
}

func timeOf(id int64) time.Time { return time.Unix(id>>20, 0) }

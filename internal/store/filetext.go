package store

import (
	"database/sql"
	"encoding/json"
	"strings"
)

// The text inside attachments is read in the background, after a message is
// stored. A trigger notes every new message with attachments in filequeue; the
// text is kept once per file content in filetext and added to the search index
// together with the message's own text, so that one search can match words from
// both.

// QueueAll notes the messages stored before this version could read files.
func (s *Store) QueueAll() error {
	return s.Tx(func(tx *sql.Tx) error {
		var x int
		if tx.QueryRow(`SELECT 1 FROM settings WHERE k='filequeue'`).Scan(&x) == nil {
			return nil
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO filequeue SELECT DISTINCT msg FROM attachments WHERE inline=0`); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO settings VALUES('filequeue','1')`)
		return err
	})
}

// Queued lists messages with unread attachments, newest first. Drafts and mail
// on its way out wait until they are sent.
func (s *Store) Queued(limit int) (ids []int64, err error) {
	rs, err := s.r.Query(`SELECT q.msg FROM filequeue q LEFT JOIN messages m ON m.id=q.msg WHERE ifnull(m.folder,0) NOT IN (2,4) ORDER BY q.msg DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var id int64
		rs.Scan(&id)
		ids = append(ids, id)
	}
	return ids, rs.Err()
}

func (s *Store) QueueLen() (n int) {
	s.r.QueryRow(`SELECT count(*) FROM filequeue q LEFT JOIN messages m ON m.id=q.msg WHERE ifnull(m.folder,0) NOT IN (2,4)`).Scan(&n)
	return
}

// HasFileText says whether the content was read before, even without success.
func (s *Store) HasFileText(sha string) bool {
	var x int
	return s.r.QueryRow(`SELECT 1 FROM filetext WHERE sha=?`, sha).Scan(&x) == nil
}

func (s *Store) FileText(sha string) string {
	var b []byte
	s.r.QueryRow(`SELECT text FROM filetext WHERE sha=?`, sha).Scan(&b)
	return s.unpack(b)
}

func (s *Store) SaveFileText(tx *sql.Tx, sha, text, problem string) error {
	_, err := tx.Exec(`INSERT OR REPLACE INTO filetext VALUES(?,?,?)`, sha, s.pack(text), problem)
	return err
}

// Reindex adds what is known about a message's attachments to the search index
// and takes the message off the queue.
func (s *Store) Reindex(tx *sql.Tx, id int64) error {
	if _, err := tx.Exec(`DELETE FROM filequeue WHERE msg=?`, id); err != nil {
		return err
	}
	rs, err := tx.Query(`SELECT a.name, a.inline, t.text FROM attachments a LEFT JOIN filetext t ON t.sha=a.sha WHERE a.msg=? ORDER BY a.id`, id)
	if err != nil {
		return err
	}
	var names, texts []string
	for rs.Next() {
		var name string
		var inline bool
		var b []byte
		if err := rs.Scan(&name, &inline, &b); err != nil {
			rs.Close()
			return err
		}
		if inline {
			continue
		}
		names = append(names, name)
		if t := s.unpack(b); t != "" {
			texts = append(texts, t)
		}
	}
	rs.Close()
	if len(texts) == 0 {
		return rs.Err()
	}
	var subject, sender, pj string
	var h, t []byte
	err = tx.QueryRow(`SELECT m.subject, m.from_name||' '||m.from_email, b.people, b.html, b.text FROM messages m JOIN bodies b ON b.id=m.id WHERE m.id=?`, id).
		Scan(&subject, &sender, &pj, &h, &t)
	if err == sql.ErrNoRows { // deleted in the meantime
		return nil
	} else if err != nil {
		return err
	}
	var to []Person
	json.Unmarshal([]byte(pj), &to)
	body := clip(s.body(h, t), 512<<10) + "\n" + clip(strings.Join(texts, "\n"), 2<<20)
	if _, err := tx.Exec(`DELETE FROM fts WHERE rowid=?`, id); err != nil {
		return err
	}
	return index(tx, id, subject, sender, to, body, names)
}

func index(tx *sql.Tx, id int64, subject, sender string, to []Person, body string, files []string) error {
	var people []string
	for _, p := range to {
		people = append(people, p.Name, p.Email)
	}
	_, err := tx.Exec(`INSERT INTO fts(rowid,subject,sender,people,body,files) VALUES(?,?,?,?,?,?)`, id, subject, sender,
		strings.Join(people, " "), body, strings.Join(files, " "))
	return err
}

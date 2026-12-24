package store

import (
	"database/sql"
	"regexp"
	"strconv"
	"strings"
)

// Conversations are found through the ids a message mentions, but only messages
// with the same subject belong together. People answer an old message to write
// about something new, and some senders repeat one id in everything they send;
// without the subject such mail would hide behind an unrelated newer message.
//
// Mail that arrives from the user's own address stands alone. It is a note to
// self or comes from a system that writes in the user's name, such as approval
// requests, and those reuse subjects and ids for things that must each be seen.

var answerMark = regexp.MustCompile(`(?i)^\s*(?:(?:re|fw|fwd|aw|wg|sv|vs|tr|rv|res|enc|antw|odp|ynt|回复|答复|转发)\s*(?:\[\d+\]|\(\d+\))?\s*[::]|\[(?:ext|external|external email|extern)\]|\(external\)|external\s*:)`)

// SubjectKey is a subject without what answering, forwarding and mail gateways put before it.
func SubjectKey(s string) string {
	for {
		loc := answerMark.FindStringIndex(s)
		if loc == nil {
			return strings.ToLower(strings.Join(strings.Fields(s), " "))
		}
		s = s[loc[1]:]
	}
}

// threadKeys are the hashes of the ids a message mentions, its own first.
func threadKeys(outlook, own, refs string) (keys []int64) {
	if outlook != "" {
		keys = append(keys, Hash("ci:"+outlook))
	}
	if own != "" {
		keys = append(keys, Hash(own))
	}
	l := strings.FieldsFunc(refs, func(r rune) bool { return r <= ' ' || r == ',' || r == '<' || r == '>' })
	if len(l) > 40 {
		l = append(l[:5:5], l[len(l)-35:]...)
	}
	for _, r := range l {
		if strings.Contains(r, "@") {
			keys = append(keys, Hash(NormID(r)))
		}
	}
	return keys
}

func withSubject(key int64, subject string) int64 {
	return Hash("s:" + strconv.FormatInt(key, 10) + ":" + subject)
}

// current is where a conversation is now: it is named after its first message,
// which moves along when two conversations turn out to be one.
func current(tx *sql.Tx, conv int64) int64 {
	c := conv
	tx.QueryRow(`SELECT conv FROM messages WHERE id=?`, conv).Scan(&c)
	return c
}

// thread returns the conversation a new message belongs to, joining those it connects.
func thread(tx *sql.Tx, id int64, subject string, keys []int64) (int64, error) {
	subject = SubjectKey(subject)
	conv := int64(0)
	for _, k := range keys {
		var c int64
		if tx.QueryRow(`SELECT conv FROM threads WHERE ref=?`, withSubject(k, subject)).Scan(&c) == nil {
			c = current(tx, c)
		} else if tx.QueryRow(`SELECT conv FROM threads WHERE ref=?`, k).Scan(&c) == nil { // written before subjects counted
			c = current(tx, c)
			var s string
			if tx.QueryRow(`SELECT subject FROM messages WHERE conv=? LIMIT 1`, c).Scan(&s) != nil || SubjectKey(s) != subject {
				continue
			}
		} else {
			continue
		}
		if conv == 0 {
			conv = c
		} else if c != conv {
			if _, err := tx.Exec(`UPDATE messages SET conv=? WHERE conv=?`, conv, c); err != nil {
				return 0, err
			}
		}
	}
	if conv == 0 {
		conv = id
	}
	for _, k := range keys {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO threads VALUES(?,?)`, withSubject(k, subject), conv); err != nil {
			return 0, err
		}
	}
	return conv, nil
}

// SplitThreads takes apart the conversations of earlier versions that hold
// different subjects. It works in small steps next to everything else and
// carries on where it stopped. It says whether anything has changed.
func (s *Store) SplitThreads() (bool, error) {
	if s.Setting("threads") == "3" {
		return false, nil
	}
	own := map[string]bool{}
	if as, err := s.r.Query(`SELECT ifnull(json_extract(config,'$.email'),'') FROM accounts`); err == nil {
		for as.Next() {
			var e string
			as.Scan(&e)
			own[strings.ToLower(e)] = e != ""
		}
		as.Close()
	}
	var mixed []int64
	rs, err := s.r.Query(`SELECT conv,subject,folder,from_email FROM messages WHERE conv IN (SELECT conv FROM messages GROUP BY conv HAVING count(*)>1) ORDER BY conv`)
	if err != nil {
		return false, err
	}
	last, first := int64(0), ""
	for rs.Next() {
		var conv, folder int64
		var subject, from string
		if err := rs.Scan(&conv, &subject, &folder, &from); err != nil {
			rs.Close()
			return false, err
		}
		subject = SubjectKey(subject)
		if conv != last {
			last, first = conv, subject
		}
		if (subject != first || folder == Inbox && own[strings.ToLower(from)]) && (len(mixed) == 0 || mixed[len(mixed)-1] != conv) {
			mixed = append(mixed, conv)
		}
	}
	rs.Close()
	if err := rs.Err(); err != nil {
		return false, err
	}
	const step = 100
	for l := mixed; len(l) > 0; l = l[min(step, len(l)):] {
		if err := s.Tx(func(tx *sql.Tx) error {
			for _, conv := range l[:min(step, len(l))] {
				if err := split(tx, conv, own); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return true, err
		}
	}
	return len(mixed) > 0, s.SetSetting("threads", "3")
}

func split(tx *sql.Tx, conv int64, mine map[string]bool) error {
	rs, err := tx.Query(`SELECT m.id,m.subject,m.folder,m.from_email,b.message_id,b.refs FROM messages m LEFT JOIN bodies b ON b.id=m.id WHERE m.conv=? ORDER BY m.id`, conv)
	if err != nil {
		return err
	}
	type group struct {
		subject string
		ids     []int64
		keys    []int64
		alone   bool
	}
	var groups []*group
	by := map[string]*group{}
	var stays *group
	for rs.Next() {
		var id, folder int64
		var subject, from string
		var own, refs sql.NullString
		if err := rs.Scan(&id, &subject, &folder, &from, &own, &refs); err != nil {
			rs.Close()
			return err
		}
		subject = SubjectKey(subject)
		alone := folder == Inbox && mine[strings.ToLower(from)]
		g := by[subject]
		if alone {
			g = &group{subject: subject, alone: true}
			groups = append(groups, g)
		} else if g == nil {
			g = &group{subject: subject}
			by[subject], groups = g, append(groups, g)
		}
		g.ids = append(g.ids, id)
		g.keys = append(g.keys, threadKeys("", NormID(own.String), refs.String)...)
		if id == conv { // a conversation is named after a message in it
			stays = g
		}
	}
	rs.Close()
	if err := rs.Err(); err != nil || len(groups) < 2 {
		return err
	}
	if stays == nil {
		stays = groups[0]
	}
	for _, g := range groups { // nothing may lead to a message that stands alone
		for _, k := range g.keys {
			if g.alone {
				if _, err := tx.Exec(`DELETE FROM threads WHERE ref IN (?,?)`, k, withSubject(k, g.subject)); err != nil {
					return err
				}
			}
		}
	}
	for _, g := range groups {
		c := conv
		if g != stays {
			for _, id := range g.ids {
				var x int
				if c = id; tx.QueryRow(`SELECT 1 FROM messages WHERE conv=? LIMIT 1`, id).Scan(&x) != nil {
					break
				}
			}
			for _, id := range g.ids {
				if _, err := tx.Exec(`UPDATE messages SET conv=? WHERE id=?`, c, id); err != nil {
					return err
				}
			}
		}
		if g.alone {
			continue
		}
		done := map[int64]bool{}
		for _, k := range g.keys {
			if !done[k] {
				done[k] = true
				if _, err := tx.Exec(`INSERT OR REPLACE INTO threads VALUES(?,?)`, withSubject(k, g.subject), c); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

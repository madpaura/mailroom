package app

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"mailroom/internal/store"
)

// How a folder counts when the same e-mail is in several.
const (
	placeCustom = iota // a folder of the user's own: the best place to keep an e-mail
	placeMain          // Inbox, Archive
	placeSent          // what the user sent is kept next to a received copy of it
	placeBin           // Trash and Spam
	placeDraft         // never treated as a copy
)

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
}

// places says what kind of place every folder is, by its position and name.
func places(q querier) (map[int64]int, error) {
	rs, err := q.Query(`SELECT id,parent,name FROM folders`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	type rec struct {
		parent int64
		name   string
	}
	all := map[int64]rec{}
	for rs.Next() {
		var id int64
		var r rec
		if err := rs.Scan(&id, &r.parent, &r.name); err != nil {
			return nil, err
		}
		all[id] = r
	}
	out := map[int64]int{}
	for id := range all {
		p := placeCustom
		for at, up := id, 0; at != 0 && up < 64; at, up = all[at].parent, up+1 {
			std := at
			if at > 100 {
				std = standard[strings.ToLower(all[at].name)]
			}
			switch std {
			case store.Sent:
				p = max(p, placeSent)
			case store.Trash, store.Spam:
				p = max(p, placeBin)
			case store.Drafts, store.Outbox:
				p = max(p, placeDraft)
			case store.Inbox, store.Archive:
				if at == id { // a folder inside the Inbox was made to organize mail
					p = max(p, placeMain)
				}
			}
		}
		out[id] = p
	}
	return out, rs.Err()
}

// sameMail is what two copies of one e-mail share, or "" when an e-mail has
// too little to be sure. Those without a Message-ID (mail sent from Outlook,
// mostly) must agree on the second, the size and the recipients too.
func sameMail(mid, id int64, subject, from string, files int, size int64, to string, sent bool) string {
	if mid != store.Hash("") {
		return fmt.Sprintf("%d\x00%t\x00%d\x00%s\x00%s", mid, sent, files, strings.ToLower(from), subject)
	}
	if id>>20 <= 1 {
		return "" // no date
	}
	return fmt.Sprintf("-\x00%d\x00%t\x00%d\x00%d\x00%s\x00%s\x00%s", id>>20, sent, files, size, strings.ToLower(from), subject, to)
}

func mailKey(m *store.Incoming, place int) string {
	if place == placeDraft {
		return ""
	}
	m.Measure()
	return sameMail(store.Hash(store.NormID(m.MessageID)), m.ID, m.Subject, m.From.Email, m.FileCount(), m.Size, m.ToLine(), place == placeSent)
}

// dropCopies leaves one of each e-mail in a batch: the one from the unit that
// comes first. seq gives the units' order.
func dropCopies(ms []*store.Incoming, seq map[*store.Incoming]int, place map[int64]int) (keep []*store.Incoming, dropped int) {
	slices.SortFunc(ms, func(x, y *store.Incoming) int { return seq[x] - seq[y] })
	first := map[string]*store.Incoming{}
	for _, m := range ms {
		k := mailKey(m, place[m.Folder])
		if f := first[k]; k != "" && f != nil {
			f.Starred = f.Starred || m.Starred
			f.Labels = append(f.Labels, m.Labels...)
			dropped++
			continue
		}
		first[k] = m
		keep = append(keep, m)
	}
	return keep, dropped
}

// findCopy looks for an e-mail that is already stored in a place at least as
// good as the new one's. Mail that was thrown away does not count.
func findCopy(tx *sql.Tx, m *store.Incoming, place map[int64]int) (int64, error) {
	p := place[m.Folder]
	key := mailKey(m, p)
	if key == "" {
		return 0, nil
	}
	mid := store.Hash(store.NormID(m.MessageID))
	where, args := `mid=?`, []any{mid}
	if mid == store.Hash("") {
		where, args = `id>=? AND id<? AND +mid=?`, []any{m.ID >> 20 << 20, (m.ID>>20 + 1) << 20, mid}
	}
	rs, err := tx.Query(`SELECT id,folder,mid,subject,from_email,files,size,to_line FROM messages WHERE `+where+` LIMIT 200`, args...)
	if err != nil {
		return 0, err
	}
	defer rs.Close()
	for rs.Next() {
		var id, folder, mid, size int64
		var subject, from, to string
		var files int
		if err := rs.Scan(&id, &folder, &mid, &subject, &from, &files, &size, &to); err != nil {
			return 0, err
		}
		q := place[folder]
		if q == placeDraft || q == placeBin && p != placeBin {
			continue
		}
		if sameMail(mid, id, subject, from, files, size, to, q == placeSent) == key {
			return id, nil
		}
	}
	return 0, rs.Err()
}

// addMarks gives a kept e-mail the star and labels of a copy that goes.
func addMarks(tx *sql.Tx, id int64, starred bool, labels []string) error {
	if starred {
		if _, err := tx.Exec(`UPDATE messages SET starred=1 WHERE id=?`, id); err != nil {
			return err
		}
	}
	for _, l := range labels {
		if err := store.AddLabel(tx, id, l); err != nil {
			return err
		}
	}
	return nil
}

const removeBatch = 20000

// Duplicates counts the extra copies among stored mail. With remove, it moves
// up to one batch of them to Trash and says how many are left.
func (a *App) Duplicates(remove bool) (moved, left int, err error) {
	place, err := places(a.S)
	if err != nil {
		return 0, 0, err
	}
	type copy struct {
		id, folder int64
		starred    bool
	}
	type pair struct{ gone, kept copy }
	better := func(x, y copy) bool { return place[x.folder] < place[y.folder] }
	best := map[int64]copy{}
	var extra []pair
	rs, err := a.S.Query(`SELECT id,folder,mid,subject,from_email,files,size,to_line,starred FROM messages WHERE folder NOT IN (?,?,?,?) ORDER BY id`,
		store.Drafts, store.Outbox, store.Trash, store.Spam)
	if err != nil {
		return 0, 0, err
	}
	defer rs.Close()
	for rs.Next() {
		var c copy
		var mid, size int64
		var subject, from, to string
		var files int
		if err := rs.Scan(&c.id, &c.folder, &mid, &subject, &from, &files, &size, &to, &c.starred); err != nil {
			return 0, 0, err
		}
		p := place[c.folder]
		if p == placeDraft {
			continue
		}
		s := sameMail(mid, c.id, subject, from, files, size, to, p == placeSent)
		if s == "" {
			continue
		}
		k := store.Hash(s)
		b, ok := best[k]
		switch {
		case !ok:
			best[k] = c
		case better(c, b):
			extra = append(extra, pair{b, c})
			best[k] = c
		default:
			extra = append(extra, pair{c, b})
		}
	}
	if err := rs.Err(); err != nil {
		return 0, 0, err
	}
	rs.Close()
	if !remove {
		return 0, len(extra), nil
	}
	todo := extra[:min(len(extra), removeBatch)]
	err = a.S.Tx(func(tx *sql.Tx) error {
		for _, x := range todo {
			res, err := tx.Exec(`UPDATE messages SET folder=? WHERE id=? AND folder=?`, store.Trash, x.gone.id, x.gone.folder)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				continue
			}
			moved++
			if x.gone.starred {
				if err := addMarks(tx, x.kept.id, true, nil); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO message_labels SELECT label,? FROM message_labels WHERE msg=?`, x.kept.id, x.gone.id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, len(extra), err
	}
	a.Event("mail", nil)
	return moved, len(extra) - len(todo), nil
}

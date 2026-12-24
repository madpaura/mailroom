package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

// Snoozed mail waits in its own folder and comes back at a set time. What comes
// back, and sent mail nobody answered, is pinned: the list shows it at the time
// it came back instead of the time it was written.

// laterLoop brings back what is due.
func (a *App) laterLoop() {
	for {
		a.wakeDue()
		a.askDue()
		time.Sleep(5 * time.Second)
	}
}

// Snooze moves a message out of the way until a moment. Sent mail, drafts and
// mail in the outbox stay where they are; ok is false for those.
func Snooze(tx *sql.Tx, id, folder, until int64) (ok bool, err error) {
	switch folder {
	case store.Drafts, store.Sent, store.Outbox:
		return false, nil
	case store.Snoozed:
		_, err = tx.Exec(`UPDATE snoozed SET until=? WHERE msg=?`, until, id)
		return true, err
	}
	if _, err = tx.Exec(`UPDATE messages SET folder=? WHERE id=?`, store.Snoozed, id); err != nil {
		return false, err
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO snoozed VALUES(?,?,?)`, id, until, folder)
	return true, err
}

// unsnooze returns the messages of a conversation to where they were.
func unsnooze(tx *sql.Tx, where string, args ...any) (back []int64, folder int64, err error) {
	rs, err := tx.Query(`SELECT s.msg, ifnull(f.id,?) FROM snoozed s JOIN messages m ON m.id=s.msg LEFT JOIN folders f ON f.id=s.folder WHERE m.folder=? AND `+where+` ORDER BY s.msg DESC`,
		append([]any{store.Inbox, store.Snoozed}, args...)...)
	if err != nil {
		return nil, 0, err
	}
	var to []int64
	for rs.Next() {
		var id, f int64
		rs.Scan(&id, &f)
		back, to = append(back, id), append(to, f)
	}
	rs.Close()
	for i, id := range back { // a trigger removes the snoozed rows
		if _, err = tx.Exec(`UPDATE messages SET folder=? WHERE id=?`, to[i], id); err != nil {
			return nil, 0, err
		}
	}
	if len(to) > 0 {
		folder = to[0]
	}
	return back, folder, nil
}

func (a *App) wakeDue() {
	now := a.Now().Unix()
	var n int
	if a.S.QueryRow(`SELECT count(*) FROM snoozed WHERE until<=?`, now).Scan(&n); n == 0 {
		return
	}
	var notes []Note
	a.S.Tx(func(tx *sql.Tx) error {
		rs, err := tx.Query(`SELECT m.conv, max(s.until) FROM snoozed s JOIN messages m ON m.id=s.msg WHERE s.until<=? GROUP BY m.conv`, now)
		if err != nil {
			return err
		}
		due := map[int64]int64{}
		for rs.Next() {
			var c, at int64
			rs.Scan(&c, &at)
			due[c] = at
		}
		rs.Close()
		for conv, at := range due {
			back, folder, err := unsnooze(tx, `m.conv=? AND s.until<=?`, conv, now)
			if err != nil || len(back) == 0 {
				continue
			}
			if _, err := tx.Exec(`INSERT OR REPLACE INTO pinned VALUES(?,?,?,'snoozed')`, back[0], folder, at); err != nil {
				return err
			}
			tx.Exec(`UPDATE messages SET unread=1 WHERE id=?`, back[0])
			var subject, name, email string
			tx.QueryRow(`SELECT subject,from_name,from_email FROM messages WHERE id=?`, back[0]).Scan(&subject, &name, &email)
			notes = append(notes, Note{Title: "Back from snooze", Body: store.Person{Name: name, Email: email}.Label() + ": " + subject, URL: fmt.Sprintf("#/m/%d", back[0]), Tag: fmt.Sprintf("m%d", back[0]), Mail: back[0]})
		}
		_, err = tx.Exec(`DELETE FROM snoozed WHERE until<=? AND msg NOT IN (SELECT id FROM messages WHERE folder=?)`, now, store.Snoozed)
		return err
	})
	a.notifyAll(notes, "snoozed messages are back")
}

// notifyAll keeps a flood, such as after a week switched off, to one note.
func (a *App) notifyAll(notes []Note, many string) {
	if len(notes) == 0 {
		return
	}
	a.Event("mail", nil)
	if len(notes) > 3 {
		a.Notify(Note{Title: fmt.Sprintf("%d %s", len(notes), many), URL: "#/f/1", Tag: many})
		return
	}
	for _, n := range notes {
		a.Notify(n)
	}
}

// Remind asks to hear about a sent message if nobody answers it in time. A
// moment of 0 cancels that.
func Remind(tx *sql.Tx, id, at int64) error {
	if _, err := tx.Exec(`DELETE FROM pinned WHERE msg=? AND why='noreply'`, id); err != nil {
		return err
	}
	if at == 0 {
		_, err := tx.Exec(`DELETE FROM followup WHERE msg=?`, id)
		return err
	}
	_, err := tx.Exec(`INSERT OR REPLACE INTO followup VALUES(?,?)`, id, at)
	return err
}

func (a *App) askDue() {
	now := a.Now().Unix()
	var n int
	if a.S.QueryRow(`SELECT count(*) FROM followup WHERE at<=?`, now).Scan(&n); n == 0 {
		return
	}
	var notes []Note
	a.S.Tx(func(tx *sql.Tx) error {
		rs, err := tx.Query(`SELECT m.id,f.at,m.subject,m.to_line FROM followup f JOIN messages m ON m.id=f.msg WHERE f.at<=? AND m.folder NOT IN (?,?)`, now, store.Trash, store.Spam)
		if err != nil {
			return err
		}
		type due struct {
			id, at      int64
			subject, to string
		}
		var all []due
		for rs.Next() {
			var d due
			rs.Scan(&d.id, &d.at, &d.subject, &d.to)
			all = append(all, d)
		}
		rs.Close()
		for _, d := range all {
			if _, err := tx.Exec(`INSERT OR REPLACE INTO pinned VALUES(?,?,?,'noreply')`, d.id, store.Inbox, d.at); err != nil {
				return err
			}
			notes = append(notes, Note{Title: "No reply yet", Body: d.to + ": " + d.subject, URL: fmt.Sprintf("#/m/%d", d.id), Tag: fmt.Sprintf("r%d", d.id)})
		}
		_, err = tx.Exec(`DELETE FROM followup WHERE at<=?`, now)
		return err
	})
	a.notifyAll(notes, "messages without a reply")
}

// answered runs when mail comes in: it ends the wait for a reply, and brings
// back the rest of the conversation if that was snoozed.
func (a *App) answered(tx *sql.Tx, in *store.Incoming, m *mimex.Mail) error {
	if in.Folder == store.Spam || in.Folder == store.Trash {
		return nil
	}
	var conv int64
	if err := tx.QueryRow(`SELECT conv FROM messages WHERE id=?`, in.ID).Scan(&conv); err != nil {
		return err
	}
	if automatic(m) { // an out-of-office note is not an answer
		return nil
	}
	convs := []int64{conv}
	if in.InReplyTo != "" { // with a new subject it starts a conversation, but it is an answer all the same
		var c int64
		if tx.QueryRow(`SELECT conv FROM messages WHERE mid=?`, store.Hash(store.NormID(in.InReplyTo))).Scan(&c) == nil && c != conv {
			convs = append(convs, c)
		}
	}
	mine := false
	for _, ac := range a.accounts(tx) {
		mine = mine || strings.EqualFold(ac.Email, in.From.Email)
	}
	for _, c := range convs {
		if _, _, err := unsnooze(tx, `m.conv=?`, c); err != nil {
			return err
		}
		if mine {
			continue
		}
		for _, q := range []string{`DELETE FROM followup WHERE msg IN (SELECT id FROM messages WHERE conv=?)`, `DELETE FROM pinned WHERE why='noreply' AND msg IN (SELECT id FROM messages WHERE conv=?)`} {
			if _, err := tx.Exec(q, c); err != nil {
				return err
			}
		}
	}
	return nil
}

// automatic recognises mail written by a program rather than a person.
func automatic(m *mimex.Mail) bool {
	as := strings.ToLower(strings.TrimSpace(m.Get("Auto-Submitted")))
	p := strings.ToLower(m.Get("Precedence"))
	return (as != "" && as != "no") || p == "bulk" || p == "junk" || p == "list" || p == "auto_reply" || m.Get("X-Autoreply") != "" || m.Get("X-Autorespond") != "" ||
		strings.TrimSpace(m.Get("Return-Path")) == "<>"
}

// rewrite writes a scheduled message again when its time has come, so that it
// carries the date on which it leaves. It returns the id of the new message.
func (a *App) rewrite(id int64) (int64, error) {
	var d string
	if err := a.S.QueryRow(`SELECT draft FROM outbox WHERE msg=?`, id).Scan(&d); err != nil {
		return 0, err
	}
	c := &Compose{}
	if err := json.Unmarshal([]byte(d), c); err != nil {
		return 0, err
	}
	if !c.Later {
		return id, nil
	}
	c.Later, c.Draft = false, 0
	return a.queue(c, a.Now(), id)
}

var errTooLate = errors.New("too late, the message is being sent right now")

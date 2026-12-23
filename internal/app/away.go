package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

// Away is the out-of-office reply.
type Away struct {
	On      bool   `json:"on"`
	From    int64  `json:"from"` // answers mail written from this moment
	To      int64  `json:"to"`   // until this one; 0 for no end
	Subject string `json:"subject"`
	HTML    string `json:"html"`
	Known   bool   `json:"known"` // only to people I have written to
	Sent    int    `json:"sent"`  // how many have had it
}

// One sender hears it again only after this long.
const awayAgain = 7 * 24 * time.Hour

// A flood of mail must not become a flood of answers.
const maxAwayPerDay = 200

func (a *App) Away() *Away {
	w := &Away{}
	json.Unmarshal([]byte(a.S.Setting("away")), w)
	a.S.QueryRow(`SELECT count(*) FROM away`).Scan(&w.Sent)
	return w
}

func (w *Away) active(now int64) bool { return w.On && now >= w.From && (w.To == 0 || now < w.To) }

// AwayNow says whether out-of-office replies are going out.
func (a *App) AwayNow() bool { return a.Away().active(a.Now().Unix()) }

func (a *App) SetAway(w *Away) error {
	if w.On {
		if strings.TrimSpace(mimex.Text(w.HTML)) == "" {
			return errors.New("write the text of the reply first")
		}
		if w.To != 0 && (w.To <= w.From || w.To <= a.Now().Unix()) {
			return errors.New("the last day is before the first day or in the past")
		}
		if len(a.Accounts()) == 0 {
			return errors.New("add an e-mail account first")
		}
	}
	if len(w.HTML) > 5<<20 {
		return errors.New("the reply is too large")
	}
	old := a.Away()
	w.Sent = 0
	b, _ := json.Marshal(w)
	if err := a.S.SetSetting("away", string(b)); err != nil {
		return err
	}
	if w.On && (!old.On || old.From != w.From) { // a new absence: everyone may hear it again
		a.S.Exec(`DELETE FROM away`)
	}
	a.Event("folders", nil)
	return nil
}

var robot = regexp.MustCompile(`(?i)^(mailer-daemon|postmaster|majordomo|listserv|bounces?|notifications?|alerts?|newsletter|(do[-_.]?)?not?[-_.]?reply.*|.*[-_.+]no[-_.]?reply|owner-.*|.*-(request|bounces?|owner)|bounce[-+=].*)@`)

// wantsAway says whether a person wrote this to me and may get an automatic
// answer, following RFC 3834.
func (a *App) wantsAway(ac *Account, in *store.Incoming, m *mimex.Mail) bool {
	if in.Folder == store.Spam || in.Folder == store.Trash || automatic(m) || m.Get("X-Mailroom-Forwarded") != "" || robot.MatchString(in.From.Email) || !strings.Contains(in.From.Email, "@") {
		return false
	}
	for k := range m.Header {
		if strings.HasPrefix(k, "List-") || k == "Feedback-Id" {
			return false
		}
	}
	for _, x := range strings.Split(strings.ToLower(m.Get("X-Auto-Response-Suppress")), ",") {
		if x = strings.TrimSpace(x); x == "all" || x == "oof" || x == "autoreply" {
			return false
		}
	}
	for _, x := range a.Accounts() {
		if strings.EqualFold(x.Email, in.From.Email) {
			return false
		}
	}
	if v := a.InviteIn(in); v != nil && v.Method == "REPLY" {
		return false
	}
	for _, p := range in.To { // addressed to me, not to a list or a hidden copy
		if p.Type != "bcc" && strings.EqualFold(p.Email, ac.Email) {
			return true
		}
	}
	return false
}

// awayReply answers a new message when the out-of-office reply is on.
func (a *App) awayReply(ac *Account, in *store.Incoming, m *mimex.Mail) {
	w, now := a.Away(), a.Now()
	if !w.active(now.Unix()) || in.Date.Unix() < w.From || !a.wantsAway(ac, in, m) {
		return
	}
	who := strings.ToLower(in.From.Email)
	ok := false
	a.S.Tx(func(tx *sql.Tx) error {
		if w.Known {
			var n int
			if tx.QueryRow(`SELECT sent FROM contacts WHERE email=?`, in.From.Email).Scan(&n); n == 0 {
				return nil
			}
		}
		var last, today int64
		tx.QueryRow(`SELECT at FROM away WHERE email=?`, who).Scan(&last)
		tx.QueryRow(`SELECT count(*) FROM away WHERE at>?`, now.Add(-24*time.Hour).Unix()).Scan(&today)
		if now.Unix()-last < int64(awayAgain/time.Second) || today >= maxAwayPerDay {
			return nil
		}
		_, err := tx.Exec(`INSERT OR REPLACE INTO away VALUES(?,?)`, who, now.Unix())
		ok = err == nil
		return err
	})
	if !ok {
		return
	}
	subject := strings.TrimSpace(w.Subject)
	if subject == "" {
		subject = "Automatic reply: " + in.Subject
	}
	to := in.From
	to.Type = "to"
	if _, err := a.Send(&Compose{Account: ac.ID, To: []store.Person{to}, Subject: subject, HTML: w.HTML, ReplyTo: in.ID, Away: true}, 0); err != nil {
		a.Event("notice", "The out-of-office reply was not sent: "+err.Error())
	}
}

// Template is a text to start or finish a message with.
type Template struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Subject string `json:"subject"`
	HTML    string `json:"html"`
}

func (a *App) Templates() []*Template {
	out := []*Template{}
	json.Unmarshal([]byte(a.S.Setting("templates")), &out)
	return out
}

// SaveTemplate stores a template, or removes the one with the same id.
func (a *App) SaveTemplate(t *Template, remove bool) ([]*Template, error) {
	a.tmpl.Lock()
	defer a.tmpl.Unlock()
	l := a.Templates()
	t.Name = strings.TrimSpace(t.Name)
	if !remove {
		if t.Name == "" {
			return nil, errors.New("give the template a name")
		}
		if len(t.HTML) > 5<<20 {
			return nil, errors.New("the template is too large; use smaller pictures")
		}
	}
	out := []*Template{}
	top, found := int64(0), false
	for _, x := range l {
		top = max(top, x.ID)
		switch {
		case x.ID != t.ID:
			if !remove && strings.EqualFold(x.Name, t.Name) {
				return nil, errors.New("there is already a template with this name")
			}
			out = append(out, x)
		case !remove:
			out, found = append(out, t), true
		}
	}
	if !remove && !found {
		t.ID = top + 1
		out = append(out, t)
	}
	b, _ := json.Marshal(out)
	return out, a.S.SetSetting("templates", string(b))
}

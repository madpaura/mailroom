package app

import (
	"bytes"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

// Compose is a message being written.
type Compose struct {
	Draft     int64          `json:"draft"`
	Account   int64          `json:"account"`
	To        []store.Person `json:"to"` // type is to, cc or bcc
	Subject   string         `json:"subject"`
	HTML      string         `json:"html"`
	Files     []store.File   `json:"files"`
	Important bool           `json:"important"`
	ReplyTo   int64          `json:"replyTo"` // the message being answered
	Forward   bool           `json:"forward"`
	Later     bool           `json:"later,omitempty"`  // sent at a time the user picked
	Remind    int64          `json:"remind,omitempty"` // seconds to wait for a reply before asking

	Cal    string `json:"cal,omitempty"`    // an invitation or an answer to one, as iCalendar
	Method string `json:"method,omitempty"` // what kind it is

	Away bool `json:"away,omitempty"` // an automatic answer

	auto    bool
	replyTo store.Person
}

func quoteForward(in *store.Incoming) string {
	var to []string
	for _, p := range in.To {
		if p.Type != "bcc" {
			to = append(to, p.Label())
		}
	}
	body := in.HTML
	if body == "" {
		body = mimex.FromText(in.Text)
	}
	e := html.EscapeString
	return `<div style="font-family:Calibri,Arial,sans-serif;font-size:11pt;border-top:1px solid #ccc;padding-top:8px;margin-bottom:12px"><b>From:</b> ` + e(in.From.Name) + " &lt;" + e(in.From.Email) +
		`&gt;<br><b>Sent:</b> ` + e(in.Date.Format("Monday, 2 January 2006 15:04")) + `<br><b>To:</b> ` + e(strings.Join(to, "; ")) + `<br><b>Subject:</b> ` + e(in.Subject) + `</div>` + body
}

// Pictures shown by the editor. Only content hashes count: an address with a
// guessable number could come from the sender of the mail being answered.
var fileURL = regexp.MustCompile(`(?:https?://[^/"'\s]+)?(?:/[\w.~-]+)*/api/blob/([0-9a-f]{64})(?:\?([^"'\s)>]*))?`)
var dataURL = regexp.MustCompile(`data:(image/[a-z0-9.+-]+);base64,([A-Za-z0-9+/=\s]+)`)

// build turns a compose into a message, embedding every picture it shows.
func (a *App) build(c *Compose) (*mimex.Mail, *Account, []store.File, error) {
	ac := a.Account(c.Account)
	if ac == nil {
		return nil, nil, nil, errors.New("choose an account to send from")
	}
	name := ac.Name
	m := &mimex.Mail{Subject: strings.TrimSpace(c.Subject), From: store.Person{Name: name, Email: ac.Email}, Date: a.Now(),
		MessageID: mimex.NewMessageID(ac.Email), Importance: 1}
	if c.Important {
		m.Importance = 2
	}
	for _, p := range c.To {
		ad, err := mail.ParseAddress(p.Email)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%q is not a valid e-mail address", p.Email)
		}
		p.Email = ad.Address
		m.To = append(m.To, p)
	}
	if c.ReplyTo != 0 && !c.auto {
		if o, err := a.S.Load(c.ReplyTo); err == nil && o.MessageID != "" {
			if !c.Forward {
				m.InReplyTo = o.MessageID
			}
			m.Refs = strings.TrimSpace(o.Refs + " " + o.MessageID)
		}
	}
	var files []store.File
	var fail error
	n := 0
	embed := func(f store.File, data []byte) string {
		for _, x := range files {
			if x.SHA == f.SHA && x.Inline {
				return "cid:" + x.CID
			}
		}
		n++
		f.CID, f.Inline = fmt.Sprintf("img%d.%s@mailroom", n, f.SHA[:10]), true
		files = append(files, f)
		m.Parts = append(m.Parts, mimex.Part{Name: f.Name, MIME: f.MIME, CID: f.CID, Data: data})
		return "cid:" + f.CID
	}
	h := c.HTML
	if c.auto { // forwarded source still uses the sender's own cid: links
		for _, f := range c.Files {
			if f.Inline {
				if b, err := os.ReadFile(a.S.FilePath(f.SHA)); err == nil {
					files = append(files, f)
					m.Parts = append(m.Parts, mimex.Part{Name: f.Name, MIME: f.MIME, CID: f.CID, Data: b})
				}
			}
		}
	} else {
		h = fileURL.ReplaceAllStringFunc(h, func(u string) string {
			g := fileURL.FindStringSubmatch(u)
			f := store.File{SHA: g[1], Name: "image", MIME: "image/png"}
			q, _ := url.ParseQuery(html.UnescapeString(g[2]))
			if v := q.Get("mime"); strings.HasPrefix(v, "image/") {
				f.MIME = v
			}
			if v := q.Get("name"); v != "" {
				f.Name = v
			}
			b, err := os.ReadFile(a.S.FilePath(f.SHA))
			if err != nil {
				return u
			}
			return embed(f, b)
		})
		h = dataURL.ReplaceAllStringFunc(h, func(u string) string {
			g := dataURL.FindStringSubmatch(u)
			b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(g[2]), ""))
			if err != nil || len(b) == 0 {
				return u
			}
			sha, sz, err := a.S.SaveFile(bytes.NewReader(b))
			if err != nil {
				fail = err
				return u
			}
			ext := strings.SplitN(strings.TrimPrefix(g[1], "image/"), "+", 2)[0]
			return embed(store.File{Name: "image." + ext, MIME: g[1], Size: sz, SHA: sha}, b)
		})
	}
	if fail != nil {
		return nil, nil, nil, fail
	}
	for _, f := range c.Files {
		if f.Inline {
			continue
		}
		b, err := os.ReadFile(a.S.FilePath(f.SHA))
		if err != nil {
			return nil, nil, nil, fmt.Errorf("attachment %q is missing", f.Name)
		}
		f.CID = ""
		files = append(files, f)
		m.Parts = append(m.Parts, mimex.Part{Name: f.Name, MIME: f.MIME, Data: b})
	}
	m.HTML = `<html><head><meta charset="utf-8"></head><body>` + h + `</body></html>`
	return m, ac, files, nil
}

// Send queues a message. It leaves after the delay, during which it can be undone.
func (a *App) Send(c *Compose, delay time.Duration) (int64, error) {
	c.Later = false
	return a.queue(c, a.Now().Add(delay), 0)
}

// SendLater queues a message for a moment in the future.
func (a *App) SendLater(c *Compose, at time.Time) (int64, error) {
	if at.Before(a.Now()) {
		return 0, errors.New("that time has already passed")
	}
	if at.After(a.Now().AddDate(5, 0, 0)) {
		return 0, errors.New("choose a time within the next five years")
	}
	c.Later = true
	return a.queue(c, at, 0)
}

// queue puts a message into the outbox, in place of an earlier one if given.
func (a *App) queue(c *Compose, at time.Time, replace int64) (int64, error) {
	if len(c.To) == 0 {
		return 0, errors.New("add at least one recipient")
	}
	m, ac, files, err := a.build(c)
	if err != nil {
		return 0, err
	}
	extra := map[string]string{}
	if c.auto {
		extra["X-Mailroom-Forwarded"] = "1"
		extra["Auto-Submitted"] = "auto-forwarded"
		if c.replyTo.Email != "" {
			extra["Reply-To"] = c.replyTo.Email
		}
	}
	if c.Away {
		extra["Auto-Submitted"] = "auto-replied"
		extra["X-Auto-Response-Suppress"] = "All"
	}
	var eml bytes.Buffer
	if c.Cal != "" {
		err = m.WriteInvite(&eml, c.Method, c.Cal)
	} else {
		err = m.Write(&eml, extra)
	}
	if err != nil {
		return 0, err
	}
	sha, _, err := a.S.SaveFile(&eml)
	if err != nil {
		return 0, err
	}
	var rcpt []string
	for _, p := range m.To {
		rcpt = append(rcpt, p.Email)
	}
	in := &store.Incoming{Folder: store.Outbox, Account: ac.ID, Date: m.Date, Subject: m.Subject, From: m.From, To: m.To, HTML: m.HTML,
		Plain: mimex.Text(m.HTML), MessageID: m.MessageID, InReplyTo: m.InReplyTo, Refs: m.Refs, Importance: m.Importance, Files: files, Raw: sha}
	rj, _ := json.Marshal(rcpt)
	dj, _ := json.Marshal(c)
	err = a.S.Tx(func(tx *sql.Tx) error {
		if replace != 0 { // gone if the user has just taken it back
			var x int
			if tx.QueryRow(`SELECT 1 FROM outbox WHERE msg=? AND send_at>=0`, replace).Scan(&x) != nil {
				return errTooLate
			}
			if err := a.S.Delete(tx, []int64{replace}); err != nil {
				return err
			}
		}
		if err := a.S.Insert(tx, in); err != nil {
			return err
		}
		if c.Draft != 0 {
			var f int64
			if tx.QueryRow(`SELECT folder FROM messages WHERE id=?`, c.Draft).Scan(&f) == nil && f == store.Drafts {
				if err := a.S.Delete(tx, []int64{c.Draft}); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(`INSERT INTO outbox(msg,send_at,eml,rcpt,account,draft) VALUES(?,?,?,?,?,?)`, in.ID, at.Unix(), sha, string(rj), ac.ID, string(dj))
		return err
	})
	if err != nil {
		return 0, err
	}
	a.wakeSender()
	a.Event("mail", nil)
	return in.ID, nil
}

func (a *App) wakeSender() {
	select {
	case a.kickOut <- struct{}{}:
	default:
	}
}

// Unsend pulls a queued message back and returns it for further editing.
func (a *App) Unsend(id int64) (*Compose, error) {
	c := &Compose{}
	err := a.S.Tx(func(tx *sql.Tx) error {
		var d string
		if tx.QueryRow(`SELECT draft FROM outbox WHERE msg=?`, id).Scan(&d) != nil {
			return errors.New("too late, the message has already been sent")
		}
		var at int64
		tx.QueryRow(`SELECT send_at FROM outbox WHERE msg=?`, id).Scan(&at)
		if at < 0 {
			return errTooLate
		}
		json.Unmarshal([]byte(d), c)
		c.Draft = 0
		return a.S.Delete(tx, []int64{id})
	})
	a.Event("mail", nil)
	return c, err
}

func (a *App) Retry(id int64) error {
	err := a.S.Exec(`UPDATE outbox SET send_at=?,attempts=0,error='' WHERE msg=? AND send_at>=0`, time.Now().Unix(), id)
	a.wakeSender()
	return err
}

const giveUp = 1 << 40 // send_at value meaning "wait for the user"

func (a *App) sendLoop() {
	// send_at<0 marks a delivery in progress. If the program died mid-send we
	// cannot know whether it went out, so ask instead of sending twice.
	a.S.Exec(`UPDATE outbox SET send_at=?, error='The app stopped while sending this. Check with the recipient before retrying.' WHERE send_at<0`, giveUp)
	for {
		var next sql.NullInt64
		a.S.QueryRow(`SELECT min(send_at) FROM outbox WHERE send_at>=0`).Scan(&next)
		wait := time.Minute
		if next.Valid {
			wait = min(wait, max(0, time.Until(time.Unix(next.Int64, 0))))
		}
		select {
		case <-a.kickOut:
			continue
		case <-time.After(wait):
		}
		a.sendDue()
	}
}

func (a *App) sendDue() {
	type job struct {
		id, account int64
		attempts    int
		eml, rcpt   string
	}
	var jobs []job
	rs, err := a.S.Query(`SELECT msg,account,attempts,eml,rcpt FROM outbox WHERE send_at BETWEEN 0 AND ?`, time.Now().Unix())
	if err != nil {
		return
	}
	for rs.Next() {
		var j job
		rs.Scan(&j.id, &j.account, &j.attempts, &j.eml, &j.rcpt)
		jobs = append(jobs, j)
	}
	rs.Close()
	for _, j := range jobs {
		if id, err := a.rewrite(j.id); err != nil {
			if err != errTooLate {
				a.S.Exec(`UPDATE outbox SET send_at=?,error=? WHERE msg=?`, giveUp, err.Error(), j.id)
				a.Event("sendfail", map[string]any{"id": j.id, "error": err.Error(), "retry": false})
				a.Event("mail", nil)
			}
			continue
		} else if id != j.id {
			continue // the new one is due at once and wakes this loop
		}
		claimed := false
		a.S.Tx(func(tx *sql.Tx) error {
			r, err := tx.Exec(`UPDATE outbox SET send_at=-1 WHERE msg=? AND send_at>=0`, j.id)
			if err == nil {
				n, _ := r.RowsAffected()
				claimed = n == 1
			}
			return err
		})
		if !claimed { // undone at the last moment
			continue
		}
		var rcpt []string
		json.Unmarshal([]byte(j.rcpt), &rcpt)
		data, err := os.ReadFile(a.S.FilePath(j.eml))
		ac := a.Account(j.account)
		if ac == nil {
			err = errors.New("the account this was sent from has been removed")
		}
		if err == nil {
			err = a.smtpSend(&ac.SMTP, ac.Email, rcpt, data)
		}
		if err != nil {
			at := time.Now().Add(time.Duration(1<<min(j.attempts, 6)) * time.Minute).Unix()
			var pe *textproto.Error
			if j.attempts >= 8 || ac == nil || (errors.As(err, &pe) && pe.Code >= 500) {
				at = giveUp
			}
			a.S.Exec(`UPDATE outbox SET send_at=?,attempts=attempts+1,error=? WHERE msg=?`, at, err.Error(), j.id)
			a.Event("sendfail", map[string]any{"id": j.id, "error": err.Error(), "retry": at != giveUp})
			a.Event("mail", nil)
			continue
		}
		a.S.Tx(func(tx *sql.Tx) error {
			tx.Exec(`UPDATE messages SET folder=? WHERE id=?`, store.Sent, j.id)
			var d string
			tx.QueryRow(`SELECT draft FROM outbox WHERE msg=?`, j.id).Scan(&d)
			c := &Compose{}
			json.Unmarshal([]byte(d), c)
			for _, p := range c.To {
				if !c.Away {
					a.S.SeeContact(tx, p, true)
				}
			}
			if c.ReplyTo != 0 && !c.Away {
				if c.Forward {
					tx.Exec(`UPDATE messages SET forwarded=1 WHERE id=?`, c.ReplyTo)
				} else {
					tx.Exec(`UPDATE messages SET replied=1 WHERE id=?`, c.ReplyTo)
				}
			}
			if c.Remind > 0 {
				if err := Remind(tx, j.id, a.Now().Unix()+c.Remind); err != nil {
					return err
				}
			}
			_, err := tx.Exec(`DELETE FROM outbox WHERE msg=?`, j.id)
			return err
		})
		a.Event("sent", j.id)
		a.Event("mail", nil)
	}
}

// passwordAuth picks PLAIN or LOGIN, whichever the server offers.
type passwordAuth struct{ user, pass, mech string }

func (p *passwordAuth) Start(si *smtp.ServerInfo) (string, []byte, error) {
	has := func(m string) bool {
		for _, x := range si.Auth {
			if strings.EqualFold(x, m) {
				return true
			}
		}
		return false
	}
	if !has("PLAIN") && has("LOGIN") {
		p.mech = "LOGIN"
		return "LOGIN", nil, nil
	}
	p.mech = "PLAIN"
	return "PLAIN", []byte("\x00" + p.user + "\x00" + p.pass), nil
}

func (p *passwordAuth) Next(from []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if p.mech == "LOGIN" {
		if strings.Contains(strings.ToLower(string(from)), "user") {
			return []byte(p.user), nil
		}
		return []byte(p.pass), nil
	}
	return nil, errors.New("unexpected sign-in step")
}

func (a *App) smtpDial(s *Server) (*smtp.Client, error) {
	conn, err := dial(s)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(15 * time.Minute))
	c, err := smtp.NewClient(conn, s.Host)
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("SMTP greeting: %w", err)
	}
	fail := func(what string, err error) (*smtp.Client, error) {
		c.Close()
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if err := c.Hello("mailroom.local"); err != nil {
		return fail("SMTP greeting", err)
	}
	if s.Security == "starttls" {
		if err := c.StartTLS(&tls.Config{ServerName: s.Host}); err != nil {
			return fail("STARTTLS", err)
		}
	}
	if s.User != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return fail("SMTP sign-in", errors.New("the server does not offer password sign-in on this port"))
		}
		if err := c.Auth(&passwordAuth{user: s.User, pass: a.unseal(s.Secret)}); err != nil {
			return fail("SMTP sign-in failed", err)
		}
	}
	return c, nil
}

func (a *App) smtpSend(s *Server, from string, rcpt []string, data []byte) error {
	c, err := a.smtpDial(s)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("sender refused: %w", err)
	}
	for _, r := range rcpt {
		if err := c.Rcpt(r); err != nil {
			return fmt.Errorf("recipient %s refused: %w", r, err)
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("message refused: %w", err)
	}
	c.Quit() // the message is accepted at this point, whatever QUIT says
	return nil
}

func (a *App) TestSMTP(ac *Account) error {
	a.resolve(ac)
	c, err := a.smtpDial(&ac.SMTP)
	if err != nil {
		return err
	}
	return c.Quit()
}

// SaveDraft stores or replaces a draft and returns its id.
func (a *App) SaveDraft(c *Compose) (int64, error) {
	in := &store.Incoming{Folder: store.Drafts, Account: c.Account, Date: time.Now(), Subject: c.Subject, To: c.To, HTML: c.HTML,
		Plain: mimex.Text(c.HTML), Files: c.Files, Importance: 1}
	if c.Important {
		in.Importance = 2
	}
	if ac := a.Account(c.Account); ac != nil {
		in.From = store.Person{Name: ac.Name, Email: ac.Email}
	}
	err := a.S.Tx(func(tx *sql.Tx) error {
		if c.Draft != 0 {
			var f int64
			if tx.QueryRow(`SELECT folder FROM messages WHERE id=?`, c.Draft).Scan(&f) == nil && f == store.Drafts {
				if err := a.S.Delete(tx, []int64{c.Draft}); err != nil {
					return err
				}
				in.ID = c.Draft
			}
		}
		if c.ReplyTo != 0 { // keeps the draft inside its conversation
			tx.QueryRow(`SELECT message_id FROM bodies WHERE id=?`, c.ReplyTo).Scan(&in.InReplyTo)
			k := "reply"
			if c.Forward {
				k = "forward"
			}
			in.Headers = "X-Mailroom-" + k + ": " + strconv.FormatInt(c.ReplyTo, 10)
		}
		return a.S.Insert(tx, in)
	})
	a.Event("mail", nil)
	return in.ID, err
}

// OpenDraft turns a stored draft (ours, or one imported from Outlook) back into a compose.
func (a *App) OpenDraft(id int64, base string) (*Compose, error) {
	in, err := a.S.Load(id)
	if err != nil {
		return nil, err
	}
	if in.Folder != store.Drafts {
		return nil, errors.New("not a draft")
	}
	c := &Compose{Draft: id, Account: in.Account, To: in.To, Subject: in.Subject, HTML: in.HTML, Files: []store.File{}, Important: in.Importance == 2}
	if c.HTML == "" {
		c.HTML = mimex.FromText(in.Text)
	}
	cids := map[string]string{}
	for _, f := range in.Files {
		if f.Inline {
			cids[strings.ToLower(f.CID)] = base + f.URL()
		} else {
			c.Files = append(c.Files, f)
		}
	}
	c.HTML, _ = mimex.Clean(c.HTML, func(cid string) string { return cids[strings.ToLower(cid)] })
	if v, ok := strings.CutPrefix(in.Headers, "X-Mailroom-reply: "); ok {
		c.ReplyTo, _ = strconv.ParseInt(v, 10, 64)
	} else if v, ok := strings.CutPrefix(in.Headers, "X-Mailroom-forward: "); ok {
		c.ReplyTo, _ = strconv.ParseInt(v, 10, 64)
		c.Forward = true
	}
	return c, nil
}

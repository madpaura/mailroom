package app

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"net/textproto"
	"sort"
	"strconv"
	"strings"
	"time"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

type popConn struct {
	c net.Conn
	t *textproto.Conn
}

// dial connects to a mail server, honouring the chosen security mode.
func dial(s *Server) (net.Conn, error) {
	addr := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	d := &net.Dialer{Timeout: 20 * time.Second}
	var c net.Conn
	var err error
	if s.Security == "tls" {
		c, err = tls.DialWithDialer(d, "tcp", addr, &tls.Config{ServerName: s.Host})
	} else {
		c, err = d.Dial("tcp", addr)
	}
	if err != nil {
		return nil, fmt.Errorf("could not connect to %s: %w", addr, err)
	}
	return c, nil
}

func (p *popConn) cmd(f string, a ...any) (string, error) {
	p.c.SetDeadline(time.Now().Add(60 * time.Second))
	if f != "" {
		if err := p.t.PrintfLine(f, a...); err != nil {
			return "", err
		}
	}
	l, err := p.t.ReadLine()
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(l, "+OK") {
		return "", errors.New("server said: " + strings.TrimSpace(strings.TrimPrefix(l, "-ERR")))
	}
	return l, nil
}

func (a *App) popLogin(s *Server) (*popConn, error) {
	c, err := dial(s)
	if err != nil {
		return nil, err
	}
	p := &popConn{c, textproto.NewConn(c)}
	fail := func(what string, err error) (*popConn, error) {
		c.Close()
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	if _, err := p.cmd(""); err != nil {
		return fail("POP3 greeting", err)
	}
	if s.Security == "starttls" {
		if _, err := p.cmd("STLS"); err != nil {
			return fail("the server refused STARTTLS", err)
		}
		tc := tls.Client(c, &tls.Config{ServerName: s.Host})
		tc.SetDeadline(time.Now().Add(20 * time.Second))
		if err := tc.Handshake(); err != nil {
			return fail("STARTTLS", err)
		}
		p = &popConn{tc, textproto.NewConn(tc)}
	}
	pass := a.unseal(s.Secret)
	if strings.ContainsAny(s.User+pass, "\r\n") {
		return fail("POP3 sign-in", errors.New("invalid characters in user name or password"))
	}
	if _, err := p.cmd("USER %s", s.User); err != nil {
		return fail("POP3 user name rejected", err)
	}
	if _, err := p.cmd("PASS %s", pass); err != nil {
		return fail("POP3 sign-in failed", err)
	}
	return p, nil
}

func (p *popConn) uidl() (map[string]int, error) {
	if _, err := p.cmd("UIDL"); err != nil {
		return nil, err
	}
	lines, err := p.t.ReadDotLines()
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(lines))
	for _, l := range lines {
		f := strings.Fields(l)
		if len(f) == 2 {
			n, _ := strconv.Atoi(f[0])
			out[f[1]] = n
		}
	}
	return out, nil
}

const maxMessage = 256 << 20

func (p *popConn) retr(n int) ([]byte, error) {
	if _, err := p.cmd("RETR %d", n); err != nil {
		return nil, err
	}
	p.c.SetDeadline(time.Now().Add(10 * time.Minute))
	// Undo dot-stuffing by hand: textproto's reader would also rewrite line endings.
	r := p.t.R
	var b bytes.Buffer
	for {
		l, err := r.ReadSlice('\n')
		if err == bufio.ErrBufferFull { // very long line: dot rules only apply at its start
			b.Write(dedot(l))
			for err == bufio.ErrBufferFull {
				l, err = r.ReadSlice('\n')
				b.Write(l)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if s := bytes.TrimRight(l, "\r\n"); len(s) == 1 && s[0] == '.' {
			return b.Bytes(), nil
		}
		b.Write(dedot(l))
		if b.Len() > maxMessage {
			return nil, errors.New("message is larger than 256 MB")
		}
	}
}

func dedot(l []byte) []byte {
	if len(l) > 0 && l[0] == '.' {
		return l[1:]
	}
	return l
}

func (a *App) TestPOP(ac *Account) (int, error) {
	a.resolve(ac)
	p, err := a.popLogin(&ac.POP)
	if err != nil {
		return 0, err
	}
	defer p.c.Close()
	u, err := p.uidl()
	p.cmd("QUIT")
	return len(u), err
}

func (a *App) syncLoop() {
	last := map[int64]time.Time{}
	for {
		for _, ac := range a.Accounts() {
			every := time.Duration(max(1, ac.EveryMin)) * time.Minute
			if ac.Receive && !ac.Syncing && time.Since(last[ac.ID]) >= every {
				last[ac.ID] = time.Now()
				go a.Sync(ac.ID)
			}
		}
		time.Sleep(5 * time.Second)
	}
}

// Sync fetches new mail for one account.
func (a *App) Sync(id int64) (int, error) {
	a.mu.Lock()
	st := a.status[id]
	if st == nil {
		st = &Account{}
		a.status[id] = st
	}
	if st.Syncing {
		a.mu.Unlock()
		return 0, nil
	}
	st.Syncing = true
	a.mu.Unlock()
	a.Event("accounts", nil)
	n, err := a.fetch(id)
	a.mu.Lock()
	st.Syncing, st.LastSync, st.LastError = false, time.Now().Unix(), ""
	if err != nil {
		st.LastError = err.Error()
	}
	a.mu.Unlock()
	a.Event("accounts", nil)
	return n, err
}

func (a *App) fetch(id int64) (int, error) {
	ac := a.Account(id)
	if ac == nil {
		return 0, errors.New("no such account")
	}
	p, err := a.popLogin(&ac.POP)
	if err != nil {
		return 0, err
	}
	defer p.c.Close()
	uids, err := p.uidl()
	if err != nil {
		return 0, fmt.Errorf("the server did not list its messages: %w", err)
	}
	seen := map[string]int64{}
	rs, err := a.S.Query(`SELECT uid,at FROM pop_seen WHERE account=?`, id)
	if err != nil {
		return 0, err
	}
	for rs.Next() {
		var u string
		var t int64
		rs.Scan(&u, &t)
		seen[u] = t
	}
	rs.Close()
	first := len(seen) == 0
	var todo []string
	for u := range uids {
		if _, ok := seen[u]; !ok {
			todo = append(todo, u)
		}
	}
	sort.Slice(todo, func(i, j int) bool { return uids[todo[i]] < uids[todo[j]] })
	rules := a.Rules()
	got := 0
	var fresh []*store.Incoming
	if !first {
		defer func() { a.tellNew(fresh) }()
	}
	lastEvent := time.Now()
	for i, u := range todo {
		raw, err := p.retr(uids[u])
		if err != nil {
			return got, fmt.Errorf("stopped after %d of %d new messages: %w", i, len(todo), err)
		}
		in, err := a.receive(ac, u, raw, rules, first)
		if err != nil {
			return got, err
		}
		if in != nil {
			got++
			fresh = append(fresh, &store.Incoming{ID: in.ID, Folder: in.Folder, Unread: in.Unread, From: in.From, Subject: in.Subject, Plain: store.Snippet(in.Plain, 200)})
		}
		seen[u] = time.Now().Unix()
		if time.Since(lastEvent) > 2*time.Second {
			lastEvent = time.Now()
			a.Event("sync", map[string]any{"account": id, "done": i + 1, "total": len(todo)})
			a.Event("mail", nil)
		}
	}
	// Only now, with everything safely stored, tidy the server.
	for u, n := range uids {
		if t := seen[u]; t > 0 && (!ac.KeepOnPOP || (ac.KeepDays > 0 && time.Now().Unix()-t > int64(ac.KeepDays)*86400)) {
			if _, err := p.cmd("DELE %d", n); err != nil {
				break
			}
		}
	}
	_, err = p.cmd("QUIT")
	// Forget ids the server no longer lists, so the table stays small.
	a.S.Tx(func(tx *sql.Tx) error {
		for u, t := range seen {
			if _, ok := uids[u]; !ok && time.Now().Unix()-t > 30*86400 {
				tx.Exec(`DELETE FROM pop_seen WHERE account=? AND uid=?`, id, u)
			}
		}
		return nil
	})
	if got > 0 {
		a.Event("mail", map[string]any{"new": got})
	}
	return got, err
}

// receive stores one downloaded message and applies the rules to it. The
// result is nil when the message was here already.
// isMine tells whether an address belongs to one of the accounts.
func (a *App) isMine(email string) bool {
	for _, ac := range a.Accounts() {
		if strings.EqualFold(ac.Email, email) {
			return true
		}
	}
	return false
}

func (a *App) receive(ac *Account, uid string, raw []byte, rules []*Rule, first bool) (*store.Incoming, error) {
	m, err := mimex.Parse(raw)
	if err != nil { // keep unreadable mail as plain source rather than lose it
		m = &mimex.Mail{Subject: "(message could not be decoded)", Text: string(raw), Date: time.Now(), Importance: 1}
	}
	sha, _, err := a.S.SaveFile(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	in, err := a.incoming(m)
	if err != nil {
		return nil, err
	}
	in.Folder, in.Account, in.Unread, in.Raw = store.Inbox, ac.ID, true, sha
	in.Alone = a.isMine(in.From.Email)
	if spam := strings.ToLower(m.Get("X-Spam-Flag")); spam == "yes" {
		in.Folder = store.Spam
	}
	out := a.applyRules(rules, in, m)
	stored := true
	err = a.S.Tx(func(tx *sql.Tx) error {
		if in.MessageID != "" { // already here from a PST import or another account
			var x int
			if tx.QueryRow(`SELECT 1 FROM messages WHERE mid=? AND folder NOT IN (?,?,?)`, store.Hash(store.NormID(in.MessageID)), store.Sent, store.Drafts, store.Outbox).Scan(&x) == nil {
				stored = false
			}
		}
		if stored {
			if err := a.S.Insert(tx, in); err != nil {
				return err
			}
			a.S.SeeContact(tx, in.From, false)
			if err := a.answered(tx, in, m); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT OR REPLACE INTO pop_seen VALUES(?,?,?)`, ac.ID, uid, time.Now().Unix())
		return err
	})
	if err == nil && stored && !first {
		for _, f := range out {
			a.autoForward(ac, f, in, m)
		}
	}
	if err != nil || !stored {
		return nil, err
	}
	if !first {
		a.calendarMail(in)
		a.awayReply(ac, in, m)
	}
	return in, nil
}

// incoming converts parsed mail, saving its attachments to disk.
func (a *App) incoming(m *mimex.Mail) (*store.Incoming, error) {
	in := &store.Incoming{Date: m.Date, Subject: m.Subject, From: m.From, To: m.To, HTML: m.HTML, Text: m.Text, Headers: m.RawHeaders,
		MessageID: m.MessageID, InReplyTo: m.InReplyTo, Refs: m.Refs, Importance: m.Importance}
	in.Plain = m.Text
	if strings.TrimSpace(in.Plain) == "" {
		in.Plain = mimex.Text(m.HTML)
	}
	low := strings.ToLower(m.HTML)
	for _, p := range m.Parts {
		sha, n, err := a.S.SaveFile(bytes.NewReader(p.Data))
		if err != nil {
			return nil, err
		}
		in.Files = append(in.Files, store.File{Name: p.Name, MIME: p.MIME, Size: n, CID: p.CID, SHA: sha,
			Inline: p.CID != "" && strings.Contains(low, "cid:"+strings.ToLower(p.CID))})
	}
	return in, nil
}

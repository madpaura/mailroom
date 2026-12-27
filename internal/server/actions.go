package server

import (
	"database/sql"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mailroom/internal/app"
	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

func dataURI(typ string, b []byte) string {
	if !strings.HasPrefix(typ, "image/") {
		return ""
	}
	return "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(b)
}

type prior struct {
	ID         int64 `json:"id"`
	Folder     int64 `json:"folder"`
	Unread     bool  `json:"unread"`
	Starred    bool  `json:"starred"`
	Importance int   `json:"importance"`
}

// choice names messages: by id, by conversation, or everything in a view or search.
type choice struct {
	IDs    []int64 `json:"ids"`
	Conv   bool    `json:"conv"` // ids stand for whole conversations
	View   string  `json:"view"`
	Filter string  `json:"filter"`
	Query  string  `json:"q"`
	All    bool    `json:"all"` // everything in the view or search
}

// chosen resolves a choice. Whole conversations leave out what lies in Drafts,
// Outbox, Spam and Trash, unless one of those is being viewed; withSent says
// whether they include what the user sent.
func (s *Server) chosen(in choice, withSent bool) ([]int64, error) {
	ids := in.IDs
	if in.All {
		ids = nil
		cur := int64(0)
		for {
			var rows []store.Row
			var err error
			if in.Query != "" {
				rows, cur, err = s.S.Search(s.S.Parse(in.Query), cur, 100000, false)
			} else {
				rows, cur, err = s.S.List(in.View, in.Filter, cur, 100000, false)
			}
			if err != nil {
				return nil, err
			}
			for _, x := range rows {
				ids = append(ids, x.ID)
			}
			if cur == 0 {
				break
			}
		}
		return ids, nil
	}
	if !in.Conv {
		return ids, nil
	}
	view, _ := strconv.ParseInt(in.View, 10, 64)
	seen := map[int64]bool{}
	var out []int64
	for _, id := range ids {
		q, args := `SELECT id FROM messages WHERE conv=(SELECT conv FROM messages WHERE id=?)`, []any{id}
		if view != 0 {
			q += ` AND folder=?`
			args = append(args, view)
		} else if withSent {
			q += ` AND folder NOT IN (2,4,6,7)`
		} else {
			q += ` AND folder NOT IN (2,3,4,6,7)`
		}
		rs, err := s.S.Query(q, args...)
		if err != nil {
			return nil, err
		}
		for rs.Next() {
			var x int64
			rs.Scan(&x)
			if !seen[x] {
				seen[x] = true
				out = append(out, x)
			}
		}
		rs.Close()
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}

// act changes many messages at once and returns what is needed to undo it.
func (s *Server) act(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		choice
		Do    string `json:"do"`
		Value string `json:"value"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Conv = in.Conv && in.Do != "star"
	ids, err := s.chosen(in.choice, in.Do != "move" && in.Do != "delete" && in.Do != "snooze" && in.Do != "unsnooze")
	if err != nil {
		return nil, err
	}

	if in.Do == "snooze" || in.Do == "remind" && in.Value != "0" {
		if t, _ := strconv.ParseInt(in.Value, 10, 64); t <= time.Now().Unix() || t > time.Now().AddDate(20, 0, 0).Unix() {
			return nil, bad("Choose a time in the future.")
		}
	}

	before := []prior{}
	err = s.S.Tx(func(tx *sql.Tx) error {
		target, _ := strconv.ParseInt(in.Value, 10, 64)
		if in.Do == "move" || in.Do == "delete" { // putting a conversation away also ends "no reply yet"
			for _, id := range in.IDs {
				if _, err := tx.Exec(`DELETE FROM pinned WHERE why='noreply' AND msg IN (SELECT id FROM messages WHERE conv=(SELECT conv FROM messages WHERE id=?))`, id); err != nil {
					return err
				}
			}
		}
		if in.Do == "move" {
			var k string
			if tx.QueryRow(`SELECT kind FROM folders WHERE id=? AND kind<>'reserved'`, target).Scan(&k) != nil || k == "outbox" {
				return bad("That folder does not exist.")
			}
			if k == "snoozed" {
				return bad("Use Snooze and pick a time to put mail there.")
			}
		}
		for _, id := range ids {
			p := prior{ID: id}
			if tx.QueryRow(`SELECT folder,unread,starred,importance FROM messages WHERE id=?`, id).Scan(&p.Folder, &p.Unread, &p.Starred, &p.Importance) != nil {
				continue
			}
			var err error
			switch in.Do {
			case "read":
				_, err = tx.Exec(`UPDATE messages SET unread=0 WHERE id=? AND unread=1`, id)
			case "unread":
				_, err = tx.Exec(`UPDATE messages SET unread=1 WHERE id=?`, id)
			case "star":
				_, err = tx.Exec(`UPDATE messages SET starred=? WHERE id=?`, in.Value == "1", id)
			case "move":
				if p.Folder == store.Outbox {
					var at int64
					if tx.QueryRow(`SELECT send_at FROM outbox WHERE msg=?`, id).Scan(&at) == nil && at < 0 {
						continue // being sent right now
					}
					tx.Exec(`DELETE FROM outbox WHERE msg=?`, id)
				}
				_, err = tx.Exec(`UPDATE messages SET folder=? WHERE id=?`, target, id)
			case "snooze":
				var ok bool
				if ok, err = app.Snooze(tx, id, p.Folder, target); err == nil && !ok {
					continue
				}
			case "unsnooze":
				if err = tx.QueryRow(`SELECT f.id FROM snoozed s JOIN folders f ON f.id=s.folder WHERE s.msg=?`, id).Scan(&target); err != nil {
					target = store.Inbox
				}
				_, err = tx.Exec(`UPDATE messages SET folder=? WHERE id=? AND folder=?`, target, id, store.Snoozed)
			case "remind":
				err = app.Remind(tx, id, target)
			case "delete": // for good; only from trash, spam and drafts
				if p.Folder != store.Trash && p.Folder != store.Spam && p.Folder != store.Drafts {
					continue
				}
				err = s.S.Delete(tx, []int64{id})
			case "label":
				err = store.AddLabel(tx, id, in.Value)
			case "unlabel":
				_, err = tx.Exec(`DELETE FROM message_labels WHERE msg=? AND label=(SELECT id FROM labels WHERE name=?)`, id, in.Value)
			default:
				return bad("unknown action")
			}
			if err != nil {
				return err
			}
			before = append(before, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	n := len(before)
	if n > 20000 || in.Do == "delete" {
		before = nil
	}
	s.A.Event("folders", nil)
	return map[string]any{"count": n, "undo": before}, nil
}

func (s *Server) undo(w http.ResponseWriter, r *http.Request) (any, error) {
	var in []prior
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	err := s.S.Tx(func(tx *sql.Tx) error {
		for _, p := range in {
			if _, err := tx.Exec(`UPDATE messages SET folder=?,unread=?,starred=? WHERE id=? AND EXISTS(SELECT 1 FROM folders WHERE id=?)`, p.Folder, p.Unread, p.Starred, p.ID, p.Folder); err != nil {
				return err
			}
		}
		return nil
	})
	s.A.Event("mail", nil)
	return map[string]any{}, err
}

func (s *Server) folder(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Do     string `json:"do"` // create, rename, move, delete, empty
		ID     int64  `json:"id"`
		Parent int64  `json:"parent"`
		Name   string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	id := in.ID
	err := s.S.Tx(func(tx *sql.Tx) error {
		custom := in.ID > 100
		switch in.Do {
		case "create":
			if in.Name == "" {
				return bad("Give the folder a name.")
			}
			var err error
			id, err = store.EnsureFolder(tx, in.Parent, []string{in.Name})
			return err
		case "rename":
			if !custom || in.Name == "" {
				return bad("This folder cannot be renamed.")
			}
			if _, err := tx.Exec(`UPDATE folders SET name=? WHERE id=?`, in.Name, in.ID); err != nil {
				return bad("A folder with that name already exists here.")
			}
		case "move":
			if !custom {
				return bad("This folder cannot be moved.")
			}
			for p := in.Parent; p != 0; { // a folder must not end up inside itself
				if p == in.ID {
					return bad("A folder cannot be moved into itself.")
				}
				if tx.QueryRow(`SELECT parent FROM folders WHERE id=?`, p).Scan(&p) != nil {
					return bad("That folder does not exist.")
				}
			}
			if _, err := tx.Exec(`UPDATE folders SET parent=? WHERE id=?`, in.Parent, in.ID); err != nil {
				return bad("A folder with that name already exists there.")
			}
		case "delete": // its mail goes to Trash
			if !custom {
				return bad("This folder cannot be deleted.")
			}
			const tree = `WITH RECURSIVE t(id) AS (SELECT ?1 UNION SELECT f.id FROM folders f JOIN t ON f.parent=t.id) `
			if _, err := tx.Exec(tree+`UPDATE messages SET folder=7 WHERE folder IN (SELECT id FROM t)`, in.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(tree+`DELETE FROM folders WHERE id IN (SELECT id FROM t)`, in.ID); err != nil {
				return err
			}
		case "empty":
			if in.ID != store.Trash && in.ID != store.Spam {
				return bad("Only Trash and Spam can be emptied.")
			}
			rs, err := tx.Query(`SELECT id FROM messages WHERE folder=?`, in.ID)
			if err != nil {
				return err
			}
			var ids []int64
			for rs.Next() {
				var x int64
				rs.Scan(&x)
				ids = append(ids, x)
			}
			rs.Close()
			return s.S.Delete(tx, ids)
		}
		return nil
	})
	s.A.Event("mail", nil)
	return map[string]any{"id": id}, err
}

var colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Server) label(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Color  string `json:"color"`
		Delete bool   `json:"delete"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if !colorRe.MatchString(in.Color) {
		in.Color = "#1a73e8"
	}
	err := s.S.Tx(func(tx *sql.Tx) error {
		if in.Delete {
			tx.Exec(`DELETE FROM message_labels WHERE label=?`, in.ID)
			_, err := tx.Exec(`DELETE FROM labels WHERE id=?`, in.ID)
			return err
		}
		if in.Name == "" {
			return bad("Give the label a name.")
		}
		var err error
		if in.ID != 0 {
			_, err = tx.Exec(`UPDATE labels SET name=?,color=? WHERE id=?`, in.Name, in.Color, in.ID)
		} else {
			_, err = tx.Exec(`INSERT INTO labels(name,color) VALUES(?,?)`, in.Name, in.Color)
		}
		if err != nil {
			return bad("A label with that name already exists.")
		}
		return nil
	})
	s.A.Event("mail", nil)
	return map[string]any{}, err
}

func (s *Server) account(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Do      string      `json:"do"` // save, delete, test, sync
		Account app.Account `json:"account"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	ac := &in.Account
	for _, x := range []*app.Server{&ac.POP, &ac.SMTP} {
		x.Host, x.User = strings.TrimSpace(x.Host), strings.TrimSpace(x.User)
	}
	switch in.Do {
	case "delete":
		return map[string]any{}, s.A.DeleteAccount(ac.ID)
	case "sync":
		for _, x := range s.A.Accounts() {
			if x.Receive && (ac.ID == 0 || ac.ID == x.ID) {
				go s.A.Sync(x.ID)
			}
		}
		return map[string]any{}, nil
	case "test":
		out := map[string]string{}
		if ac.Receive {
			c := *ac
			if n, err := s.A.TestPOP(&c); err != nil {
				out["popError"] = err.Error()
			} else {
				out["pop"] = fmt.Sprintf("Receiving works. %d messages on the server.", n)
			}
		}
		if err := s.A.TestSMTP(ac); err != nil {
			out["smtpError"] = err.Error()
		} else {
			out["smtp"] = "Sending works."
		}
		return out, nil
	}
	if _, err := mail.ParseAddress(ac.Email); err != nil {
		return nil, bad("Enter a valid e-mail address.")
	}
	if ac.SMTP.Host == "" || (ac.Receive && ac.POP.Host == "") {
		return nil, bad("Enter the mail server names.")
	}
	ac.EveryMin = max(1, ac.EveryMin)
	if err := s.A.SaveAccount(ac); err != nil {
		return nil, err
	}
	return map[string]any{"id": ac.ID}, nil
}

// ruleFrom turns a search into a rule for the editor.
func (s *Server) ruleFrom(w http.ResponseWriter, r *http.Request) (any, error) {
	rule, skipped := app.RuleFromSearch(r.URL.Query().Get("q"))
	return map[string]any{"rule": rule, "skipped": skipped}, nil
}

func checkRule(r *app.Rule) error {
	if len(r.Conds) == 0 || len(r.Actions) == 0 {
		return bad("A rule needs at least one condition and one action.")
	}
	for _, c := range r.Conds {
		if c.Op == "regex" {
			if _, err := regexp.Compile(c.Value); err != nil {
				return bad("That pattern is not valid: %v", err)
			}
		}
		if c.Field != "files" && strings.Trim(c.Value, " ,") == "" {
			return bad("Fill in every condition.")
		}
	}
	for _, a := range r.Actions {
		if a.Do == "forward" {
			for _, e := range strings.Split(a.Value, ",") {
				if _, err := mail.ParseAddress(strings.TrimSpace(e)); err != nil {
					return bad("%q is not a valid address to forward to.", e)
				}
			}
		}
		if (a.Do == "move" || a.Do == "label") && a.Value == "" {
			return bad("Choose where the rule should put the mail.")
		}
	}
	return nil
}

func (s *Server) rule(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Do     string   `json:"do"` // save, delete, run, order
		Rule   app.Rule `json:"rule"`
		Folder int64    `json:"folder"`
		Order  []int64  `json:"order"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	switch in.Do {
	case "delete":
		return map[string]any{}, s.S.Exec(`DELETE FROM rules WHERE id=?`, in.Rule.ID)
	case "order":
		return map[string]any{}, s.S.Tx(func(tx *sql.Tx) error {
			for i, id := range in.Order {
				if _, err := tx.Exec(`UPDATE rules SET pos=? WHERE id=?`, i, id); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := checkRule(&in.Rule); err != nil {
		return nil, err
	}
	if in.Do == "run" {
		n, err := s.A.RunRule(&in.Rule, in.Folder)
		return map[string]any{"count": n}, err
	}
	if err := s.A.SaveRule(&in.Rule); err != nil {
		return nil, err
	}
	return map[string]any{"id": in.Rule.ID}, nil
}

// compose prepares a reply, forward, or stored draft for the editor.
func (s *Server) compose(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	id, _ := strconv.ParseInt(q.Get("id"), 10, 64)
	kind := q.Get("kind")
	if kind == "draft" {
		return s.A.OpenDraft(id, s.Base)
	}
	m, err := s.S.Load(id)
	if err != nil {
		return nil, err
	}
	accounts := s.A.Accounts()
	own := map[string]int64{}
	for _, a := range accounts {
		own[strings.ToLower(a.Email)] = a.ID
	}
	c := &app.Compose{ReplyTo: id, Account: m.Account, To: []store.Person{}, Files: []store.File{}}
	if s.A.Account(c.Account) == nil {
		c.Account = 0
		for _, p := range append(append([]store.Person{}, m.To...), m.From) {
			if a := own[strings.ToLower(p.Email)]; a != 0 {
				c.Account = a
				break
			}
		}
		if c.Account == 0 && len(accounts) > 0 {
			c.Account = accounts[0].ID
		}
	}
	body := m.HTML
	if strings.TrimSpace(body) == "" {
		body = mimex.FromText(m.Text)
	} else {
		body, _ = mimex.Clean(body, s.fileURLs(m.Files))
	}
	e := htmlEscape
	base := regexp.MustCompile(`(?i)^((re|fw|fwd|aw|wg|sv)\s*:\s*)+`).ReplaceAllString(m.Subject, "")
	if kind == "forward" {
		c.Forward = true
		c.Subject = "Fwd: " + base
		for _, f := range m.Files {
			if !f.Inline {
				c.Files = append(c.Files, f)
			}
		}
		var to []string
		for _, p := range m.To {
			if p.Type != "bcc" {
				to = append(to, p.Label())
			}
		}
		c.HTML = `<div><br></div><div style="border-top:1px solid #ccc;padding-top:8px;margin-bottom:12px"><b>From:</b> ` + e(m.From.Name) + ` &lt;` + e(m.From.Email) + `&gt;<br><b>Sent:</b> ` +
			e(m.Date.Format("Monday, 2 January 2006 15:04")) + `<br><b>To:</b> ` + e(strings.Join(to, "; ")) + `<br><b>Subject:</b> ` + e(m.Subject) + `</div>` + body
		return c, nil
	}
	c.Subject = "Re: " + base
	from := m.From
	if own[strings.ToLower(from.Email)] != 0 && (m.Folder == store.Sent || kind == "all") { // following up on my own message
		for _, p := range m.To {
			if p.Type == "to" {
				c.To = append(c.To, p)
			}
		}
	} else {
		if l, err := mail.ParseAddressList(header(m.Headers, "Reply-To")); err == nil && len(l) > 0 {
			from = store.Person{Name: l[0].Name, Email: l[0].Address}
		}
		from.Type = "to"
		if from.Email != "" {
			c.To = append(c.To, from)
		}
	}
	if kind == "all" {
		have := map[string]bool{}
		for _, p := range c.To {
			have[strings.ToLower(p.Email)] = true
		}
		for _, p := range m.To {
			k := strings.ToLower(p.Email)
			if have[k] || own[k] != 0 || p.Email == "" || p.Type == "bcc" {
				continue
			}
			have[k] = true
			p.Type = "cc"
			c.To = append(c.To, p)
		}
	}
	c.HTML = `<div><br></div><div>On ` + e(m.Date.Format("Mon, 2 Jan 2006 at 15:04")) + `, ` + e(from.Label()) + ` wrote:</div><blockquote>` + body + `</blockquote>`
	return c, nil
}

func (s *Server) draft(w http.ResponseWriter, r *http.Request) (any, error) {
	var c app.Compose
	if err := decode(r, &c); err != nil {
		return nil, err
	}
	id, err := s.A.SaveDraft(&c)
	return map[string]any{"id": id}, err
}

func (s *Server) send(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		app.Compose
		Delay int   `json:"delay"`
		At    int64 `json:"at"` // send at this time instead
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.At > 0 {
		id, err := s.A.SendLater(&in.Compose, time.Unix(in.At, 0))
		if err != nil {
			return nil, bad("%v", err)
		}
		return map[string]any{"id": id}, nil
	}
	id, err := s.A.Send(&in.Compose, time.Duration(min(max(in.Delay, 0), 60))*time.Second)
	if err != nil {
		return nil, bad("%v", err)
	}
	return map[string]any{"id": id}, nil
}

func (s *Server) unsend(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct{ ID int64 }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	c, err := s.A.Unsend(in.ID)
	if err != nil {
		return nil, bad("%v", err)
	}
	return c, nil
}

func (s *Server) retry(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct{ ID int64 }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	return map[string]any{}, s.A.Retry(in.ID)
}

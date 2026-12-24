package app

import (
	"database/sql"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

type Cond struct {
	Field string `json:"field"` // from, to, subject, body, header, any, anywhere, filename, files, size, account
	Op    string `json:"op"`    // contains, lacks, words, nowords, is, starts, ends, regex, yes, no, over, under
	Value string `json:"value"` // several alternatives may be separated by commas or semicolons
}

type Action struct {
	Do    string `json:"do"` // move, label, read, star, important, trash, forward, stop
	Value string `json:"value,omitempty"`
}

type Rule struct {
	ID      int64    `json:"id"`
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	Any     bool     `json:"any"` // match any condition instead of all
	Conds   []Cond   `json:"conds"`
	Actions []Action `json:"actions"`
}

func (a *App) Rules() []*Rule {
	out := []*Rule{}
	rs, err := a.S.Query(`SELECT id,config FROM rules ORDER BY pos,id`)
	if err != nil {
		return out
	}
	defer rs.Close()
	for rs.Next() {
		r := &Rule{}
		var c string
		var id int64
		rs.Scan(&id, &c)
		json.Unmarshal([]byte(c), r)
		r.ID = id
		out = append(out, r)
	}
	return out
}

func (a *App) SaveRule(r *Rule) error {
	c, _ := json.Marshal(r)
	return a.S.Tx(func(tx *sql.Tx) error {
		if r.ID != 0 {
			_, err := tx.Exec(`UPDATE rules SET config=? WHERE id=?`, string(c), r.ID)
			return err
		}
		res, err := tx.Exec(`INSERT INTO rules(pos,config) VALUES((SELECT coalesce(max(pos),0)+1 FROM rules),?)`, string(c))
		if err == nil {
			r.ID, _ = res.LastInsertId()
		}
		return err
	})
}

// foldWords reduces text to its words the way the search index does: lower case,
// no accents, single spaces between words and one at each end.
func foldWords(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			s = norm.NFD.String(s)
			break
		}
	}
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte(' ')
	gap := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r):
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			if gap && b.Len() > 1 {
				b.WriteByte(' ')
			}
			gap = false
			b.WriteRune(unicode.ToLower(r))
		default:
			gap = true
		}
	}
	b.WriteByte(' ')
	return b.String()
}

// hasWords looks for whole words or phrases, as search does. want may list
// alternatives with commas; a final * matches the beginning of a word.
func hasWords(have, want string) bool {
	have = foldWords(have)
	for _, w := range strings.Split(want, ",") {
		f := foldWords(w)
		if strings.TrimSpace(f) == "" {
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(w), "*") {
			f = strings.TrimSuffix(f, " ")
		}
		if strings.Contains(have, f) {
			return true
		}
	}
	return false
}

func match(op, have, want string) bool {
	if op == "words" || op == "nowords" {
		return hasWords(have, want) == (op == "words")
	}
	if op == "regex" {
		re, err := regexp.Compile("(?i)" + want)
		return err == nil && re.MatchString(have)
	}
	have = strings.ToLower(have)
	hit := false
	for _, w := range strings.Split(strings.ToLower(want), ",") {
		if w = strings.TrimSpace(w); w == "" {
			continue
		}
		switch op {
		case "is":
			hit = hit || have == w
		case "starts":
			hit = hit || strings.HasPrefix(have, w)
		case "ends":
			hit = hit || strings.HasSuffix(have, w)
		default:
			hit = hit || strings.Contains(have, w)
		}
	}
	return hit != (op == "lacks")
}

func (c Cond) test(in *store.Incoming) bool {
	// Semicolons separate too, as in Outlook, but headers and patterns are full of them.
	if c.Op != "regex" && c.Field != "header" {
		c.Value = strings.ReplaceAll(c.Value, ";", ",")
		if c.Field == "from" || c.Field == "to" { // pasted as Ann Lee <ann@example.com>
			c.Value = strings.NewReplacer("<", "", ">", "").Replace(c.Value)
		}
	}
	people := func(ps ...store.Person) bool {
		if c.Op == "lacks" || c.Op == "nowords" {
			for _, p := range ps {
				if !match(c.Op, p.Name+" "+p.Email, c.Value) {
					return false
				}
			}
			return true
		}
		for _, p := range ps {
			if match(c.Op, p.Email, c.Value) || match(c.Op, p.Name, c.Value) || ((c.Op == "contains" || c.Op == "words") && match(c.Op, p.Name+" "+p.Email, c.Value)) {
				return true
			}
		}
		return false
	}
	switch c.Field {
	case "anywhere", "filename":
		var ps []string
		for _, f := range in.Files {
			if !f.Inline {
				ps = append(ps, f.Name)
			}
		}
		if c.Field == "anywhere" {
			ps = append(ps, in.Subject, in.From.Name+" "+in.From.Email, in.Plain)
			for _, p := range in.To {
				ps = append(ps, p.Name+" "+p.Email)
			}
		}
		// A negative condition must hold for every part, a positive one for any.
		neg := c.Op == "lacks" || c.Op == "nowords"
		for _, p := range ps {
			if match(c.Op, p, c.Value) != neg {
				return !neg
			}
		}
		return neg
	case "from":
		return people(in.From)
	case "to":
		return people(in.To...)
	case "subject":
		return match(c.Op, in.Subject, c.Value)
	case "body":
		return match(c.Op, in.Plain, c.Value)
	case "header":
		return match(c.Op, in.Headers, c.Value)
	case "any":
		return match(c.Op, in.From.Name+" "+in.From.Email+" "+in.Subject+" "+in.Plain, c.Value)
	case "files":
		has := false
		for _, f := range in.Files {
			has = has || !f.Inline
		}
		return has == (c.Op != "no")
	case "size":
		n, _ := strconv.ParseFloat(c.Value, 64)
		var size int64
		for _, f := range in.Files {
			size += f.Size
		}
		size += int64(len(in.HTML) + len(in.Text))
		return (float64(size) > n*1024*1024) == (c.Op != "under")
	case "account":
		return strconv.FormatInt(in.Account, 10) == c.Value
	}
	return false
}

func (r *Rule) Matches(in *store.Incoming) bool {
	if len(r.Conds) == 0 {
		return false
	}
	for _, c := range r.Conds {
		if c.test(in) == r.Any {
			return r.Any
		}
	}
	return !r.Any
}

type forward struct {
	rule *Rule
	to   string
}

// applyRules changes in according to the rules and returns the forwards to make.
func (a *App) applyRules(rules []*Rule, in *store.Incoming, m *mimex.Mail) (out []forward) {
	for _, r := range rules {
		if !r.Enabled || !r.Matches(in) {
			continue
		}
		stop := false
		for _, ac := range r.Actions {
			switch ac.Do {
			case "move":
				if id, err := strconv.ParseInt(ac.Value, 10, 64); err == nil && a.folderExists(id) {
					in.Folder = id
				}
			case "trash":
				in.Folder = store.Trash
			case "label":
				in.Labels = append(in.Labels, ac.Value)
			case "read":
				in.Unread = false
			case "star":
				in.Starred = true
			case "important":
				in.Importance = 2
			case "forward":
				out = append(out, forward{r, ac.Value})
			case "stop":
				stop = true
			}
		}
		if stop {
			break
		}
	}
	return
}

func (a *App) folderExists(id int64) bool {
	var x int
	return a.S.QueryRow(`SELECT 1 FROM folders WHERE id=? AND kind<>'reserved'`, id).Scan(&x) == nil
}

const maxForwardsPerDay = 300

// autoForward sends a copy on. Mail that is itself automatic, or that this app
// already forwarded, is never forwarded, which is what prevents mail loops.
func (a *App) autoForward(ac *Account, f forward, in *store.Incoming, m *mimex.Mail) {
	auto := strings.ToLower(m.Get("Auto-Submitted"))
	if m.Get("X-Mailroom-Forwarded") != "" || (auto != "" && auto != "no") || m.Get("Return-Path") == "<>" {
		return
	}
	var to []store.Person
	for _, e := range strings.FieldsFunc(f.to, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		if strings.Contains(e, "@") && !strings.EqualFold(e, ac.Email) && !strings.EqualFold(e, in.From.Email) {
			to = append(to, store.Person{Email: e, Type: "to"})
		}
	}
	if len(to) == 0 {
		return
	}
	day := time.Now().Format("2006-01-02")
	a.mu.Lock()
	if fwdDay != day {
		fwdDay, fwdCount = day, 0
	}
	fwdCount++
	over := fwdCount > maxForwardsPerDay
	a.mu.Unlock()
	if over {
		a.Event("notice", "Auto-forward paused until tomorrow: more than 300 messages were forwarded today.")
		return
	}
	c := &Compose{Account: ac.ID, To: to, Subject: "Fwd: " + strings.TrimPrefix(in.Subject, "Fwd: "), HTML: quoteForward(in), Files: in.Files,
		auto: true, replyTo: in.From}
	if _, err := a.Send(c, 0); err != nil {
		a.Event("notice", "Auto-forward failed: "+err.Error())
	}
}

var fwdDay string
var fwdCount int

// RunRule applies one rule to mail already stored in a folder, or with folder 0
// to all received mail outside Spam and Trash. It never forwards.
func (a *App) RunRule(r *Rule, folder int64) (int, error) {
	one := *r
	in, args := `folder=?`, []any{folder}
	if folder == 0 {
		in, args = `folder NOT IN (?,?,?,?,?,?)`, []any{store.Drafts, store.Sent, store.Outbox, store.Spam, store.Trash, store.Snoozed}
	}
	one.Enabled = true
	hits := 0
	cursor := int64(1 << 62)
	for {
		var ids []int64
		rs, err := a.S.Query(`SELECT id FROM messages WHERE `+in+` AND id<? ORDER BY id DESC LIMIT 1000`, append(args[:len(args):len(args)], cursor)...)
		if err != nil {
			return hits, err
		}
		for rs.Next() {
			var id int64
			rs.Scan(&id)
			ids = append(ids, id)
		}
		rs.Close()
		if len(ids) == 0 {
			break
		}
		cursor = ids[len(ids)-1]
		type change struct {
			id int64
			in *store.Incoming
		}
		var todo []change
		for _, id := range ids {
			in, err := a.S.Load(id)
			if err != nil {
				continue
			}
			if in.Plain = in.Text; in.Plain == "" {
				in.Plain = mimex.Text(in.HTML)
			}
			in.Labels = nil
			if one.Matches(in) {
				a.applyRules([]*Rule{&one}, in, nil)
				todo = append(todo, change{id, in})
			}
		}
		err = a.S.Tx(func(tx *sql.Tx) error {
			for _, c := range todo {
				if _, err := tx.Exec(`UPDATE messages SET folder=?,unread=?,starred=?,importance=? WHERE id=?`, c.in.Folder, c.in.Unread, c.in.Starred, c.in.Importance, c.id); err != nil {
					return err
				}
				for _, l := range c.in.Labels {
					if err := store.AddLabel(tx, c.id, l); err != nil {
						return err
					}
				}
			}
			return nil
		})
		if err != nil {
			return hits, err
		}
		hits += len(todo)
	}
	a.Event("mail", nil)
	return hits, nil
}

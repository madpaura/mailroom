package store

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Row is one line in a message list. With conversations on, it stands for the
// newest message and Count says how many messages the conversation has.
type Row struct {
	ID         int64    `json:"id"`
	Folder     int64    `json:"folder"`
	Conv       int64    `json:"conv"`
	Date       int64    `json:"date"`
	Unread     bool     `json:"unread"`
	Starred    bool     `json:"starred"`
	Replied    bool     `json:"replied,omitempty"`
	Forwarded  bool     `json:"forwarded,omitempty"`
	Importance int      `json:"importance"`
	Size       int64    `json:"size"`
	Files      int      `json:"files"`
	Account    int64    `json:"account"`
	Subject    string   `json:"subject"`
	FromName   string   `json:"fromName"`
	FromEmail  string   `json:"fromEmail"`
	To         string   `json:"to"`
	Snippet    string   `json:"snippet"`
	Count      int      `json:"count"`
	People     []Person `json:"people,omitempty"` // who wrote in the conversation, latest first
	Labels     []int64  `json:"labels,omitempty"`
	Error      string   `json:"error,omitempty"`
	At         int64    `json:"at,omitempty"`     // when it comes back, leaves, or came back
	Pin        string   `json:"pin,omitempty"`    // why it is listed at that time: snoozed or noreply
	InFile     string   `json:"inFile,omitempty"` // the attachment a search hit was found in
}

const cols = `m.id,m.folder,m.conv,m.unread,m.starred,m.replied,m.forwarded,m.importance,m.size,m.files,m.account,m.subject,m.from_name,m.from_email,m.to_line,m.snippet`

func scanRow(rs *sql.Rows) (r Row, err error) {
	err = rs.Scan(&r.ID, &r.Folder, &r.Conv, &r.Unread, &r.Starred, &r.Replied, &r.Forwarded, &r.Importance, &r.Size, &r.Files, &r.Account,
		&r.Subject, &r.FromName, &r.FromEmail, &r.To, &r.Snippet)
	r.Date = r.ID >> 20
	r.Count = 1
	return
}

// Query is a parsed search.
type Query struct {
	Match  string   // FTS5 expression, may be empty
	Terms  []string // lower-case words, for highlighting
	where  []string
	args   []any
	inAny  bool
	from   int64 // id bounds
	before int64
	index  string
}

func (q *Query) cond(c string, args ...any) {
	q.where = append(q.where, c)
	q.args = append(q.args, args...)
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

func hasToken(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
}

// Split breaks a search into words, keeping quoted phrases (and key:"a b") whole.
func Split(s string) []string {
	var out []string
	var b strings.Builder
	in := false
	for _, r := range s {
		if r == '"' {
			in = !in
		}
		if !in && (unicode.IsSpace(r) || r == '(' || r == ')') {
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
			continue
		}
		b.WriteRune(r)
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

// textCols maps the search operators that look at text to their index column.
var textCols = map[string]string{"from": "sender", "to": "people", "cc": "people", "subject": "subject", "filename": "files", "body": "body"}

// list splits at semicolons outside quotes and drops empty parts.
func list(s string) []string {
	var out []string
	in, start := false, 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] == '"' {
			in = !in
		}
		if i == len(s) || (s[i] == ';' && !in) {
			if p := strings.TrimSpace(s[start:i]); hasToken(p) {
				out = append(out, p)
			}
			start = i + 1
		}
	}
	return out
}

// lastSemi is the position of the last semicolon outside quotes, or -1.
func lastSemi(s string) int {
	in, at := false, -1
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			in = !in
		} else if s[i] == ';' && !in {
			at = i
		}
	}
	return at
}

// Words splits a search like Split and writes out lists made with semicolons:
// from:ann;bob and from:ann; bob become from:ann OR from:bob. Several words
// before a semicolon belong together, as in from:Ann Lee; bob.
func Words(text string) []string {
	bare := func(w string) bool {
		return w != "OR" && w != "AND" && w[0] != '-' && (w[0] == '"' || strings.IndexByte(w, ':') <= 0)
	}
	var out []string
	ws := Split(text)
	for i := 0; i < len(ws); i++ {
		w := ws[i]
		prefix, key := "", ""
		if len(w) > 1 && w[0] == '-' {
			prefix = "-"
		}
		if k := strings.IndexByte(w, ':'); k > 0 && w[len(prefix)] != '"' {
			prefix, key = w[:k+1], strings.ToLower(w[len(prefix):k])
		}
		inList := key == "label" || key == "in" || key == "folder"
		if w == "OR" || w == "AND" || (key != "" && textCols[key] == "" && !inList) {
			out = append(out, w)
			continue
		}
		if inList && lastSemi(w) < 0 { // in:Inbox ann; bob looks for people in the Inbox
			out = append(out, w)
			continue
		}
		run := []string{w[len(prefix):]}
		for j := i + 1; j < len(ws) && bare(ws[j]); j++ {
			run = append(run, ws[j])
		}
		end := 0 // how many words of run the list takes
		for j, r := range run {
			if at := lastSemi(r); at >= 0 {
				if end = j + 1; at == len(r)-1 && end < len(run) {
					end++
				}
			}
		}
		if end == 0 {
			out = append(out, w)
			continue
		}
		if prefix == "" {
			end = len(run)
		}
		i += end - 1
		parts := list(strings.Join(run[:end], " "))
		for j, p := range parts {
			if strings.IndexFunc(p, unicode.IsSpace) >= 0 && !strings.Contains(p, `"`) {
				parts[j] = `"` + p + `"`
			}
		}
		if inList {
			out = append(out, prefix+strings.Join(parts, ";"))
			continue
		}
		for j, p := range parts {
			if j > 0 && !strings.HasPrefix(prefix, "-") {
				out = append(out, "OR")
			}
			out = append(out, prefix+p)
		}
	}
	return out
}

func parseDay(v string) (time.Time, bool) {
	for _, l := range []string{"2006-1-2", "2006/1/2", "2006-1", "2006/1", "2006"} {
		if t, err := time.ParseInLocation(l, v, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseAge(v string) (time.Time, bool) {
	if len(v) < 2 {
		return time.Time{}, false
	}
	n, err := strconv.Atoi(v[:len(v)-1])
	if err != nil {
		return time.Time{}, false
	}
	now := time.Now()
	switch v[len(v)-1] {
	case 'd':
		return now.AddDate(0, 0, -n), true
	case 'w':
		return now.AddDate(0, 0, -7*n), true
	case 'm':
		return now.AddDate(0, -n, 0), true
	case 'y':
		return now.AddDate(-n, 0, 0), true
	}
	return time.Time{}, false
}

// ParseSize reads 500k, 5M or 1G as bytes.
func ParseSize(v string) int64 {
	v = strings.TrimSuffix(strings.ToLower(v), "b")
	mul := int64(1)
	switch {
	case strings.HasSuffix(v, "k"):
		mul, v = 1<<10, v[:len(v)-1]
	case strings.HasSuffix(v, "m"):
		mul, v = 1<<20, v[:len(v)-1]
	case strings.HasSuffix(v, "g"):
		mul, v = 1<<30, v[:len(v)-1]
	}
	f, _ := strconv.ParseFloat(v, 64)
	return int64(f * float64(mul))
}

// Parse understands Gmail-style operators: from: to: subject: filename: in:
// label: has:attachment is:unread is:starred before: after: older_than:
// newer_than: larger: smaller: "exact phrase" -exclude and OR, also written
// as a list with semicolons (see Words). The last bare word
// also matches as a prefix, so results appear while typing.
func (s *Store) Parse(text string) *Query {
	q := &Query{before: 1 << 62}
	var pos, neg []string
	or := false
	words := Words(text)
	typing := !strings.HasSuffix(text, " ")
	for i, w := range words {
		if w == "OR" && len(pos) > 0 {
			or = true
			continue
		}
		if w == "AND" {
			continue
		}
		not := len(w) > 1 && w[0] == '-'
		if not {
			w = w[1:]
		}
		key, val := "", w
		if k := strings.IndexByte(w, ':'); k > 0 && !strings.HasPrefix(w, `"`) {
			key, val = strings.ToLower(w[:k]), w[k+1:]
		}
		var alts []string // for label: and in:
		for _, p := range list(val) {
			alts = append(alts, strings.ReplaceAll(p, `"`, ""))
		}
		phrase := strings.Contains(val, `"`)
		val = strings.ReplaceAll(val, `"`, "")
		sign := func(c string) string {
			if not {
				return "NOT (" + c + ")"
			}
			return c
		}
		handled := true
		if val == "" && key != "" { // still typing the value
			continue
		}
		switch key {
		case "is":
			switch strings.ToLower(val) {
			case "unread":
				q.cond(sign("m.unread=1"))
			case "read":
				q.cond(sign("m.unread=0"))
			case "starred", "flagged":
				q.cond(sign("m.starred=1"))
			case "important":
				q.cond(sign("m.importance=2"))
			case "replied":
				q.cond(sign("m.replied=1"))
			}
		case "has":
			if strings.HasPrefix(strings.ToLower(val), "att") || val == "file" {
				q.cond(sign("m.files>0"))
			} else if strings.HasPrefix(val, "label") {
				q.cond(sign("m.id IN (SELECT msg FROM message_labels)"))
			}
		case "in", "folder":
			if v := strings.ToLower(val); v == "anywhere" || v == "all" {
				q.inAny = true
				break
			}
			var ids []string
			for _, name := range alts {
				if rs, err := s.r.Query(`WITH RECURSIVE t(id) AS (SELECT id FROM folders WHERE name=?1 COLLATE NOCASE OR kind=lower(?1) UNION SELECT f.id FROM folders f JOIN t ON f.parent=t.id) SELECT id FROM t`, name); err == nil {
					for rs.Next() {
						var id int64
						rs.Scan(&id)
						ids = append(ids, strconv.FormatInt(id, 10))
					}
					rs.Close()
				}
			}
			if !not {
				q.inAny = true
			}
			q.cond(sign("m.folder IN (" + strings.Join(ids, ",") + ")"))
		case "label":
			var names []any
			for _, name := range alts {
				names = append(names, name)
			}
			q.cond(sign("m.id IN (SELECT msg FROM message_labels WHERE label IN (SELECT id FROM labels WHERE name IN (NULL"+strings.Repeat(",?", len(names))+")))"), names...)
		case "after", "since", "newer":
			if t, ok := parseDay(val); ok {
				q.from = max(q.from, t.Unix()<<20)
			}
		case "before", "older":
			if t, ok := parseDay(val); ok {
				q.before = min(q.before, t.Unix()<<20)
			}
		case "newer_than":
			if t, ok := parseAge(val); ok {
				q.from = max(q.from, t.Unix()<<20)
			}
		case "older_than":
			if t, ok := parseAge(val); ok {
				q.before = min(q.before, t.Unix()<<20)
			}
		case "larger":
			q.cond(sign("m.size>?"), ParseSize(val))
		case "smaller":
			q.cond(sign("m.size<?"), ParseSize(val))
		default:
			handled = false
		}
		if handled {
			continue
		}
		col := textCols[key]
		if col == "" {
			val = strings.ReplaceAll(w, `"`, "")
		}
		if !hasToken(val) {
			continue
		}
		e := quote(val)
		if i == len(words)-1 && typing && !phrase && len([]rune(val)) >= 2 {
			e += "*"
		}
		if col != "" {
			e = col + " : " + e
		}
		if not {
			neg = append(neg, e)
			continue
		}
		q.Terms = append(q.Terms, strings.ToLower(val))
		if or {
			pos[len(pos)-1] = "(" + pos[len(pos)-1] + " OR " + e + ")"
			or = false
		} else {
			pos = append(pos, e)
		}
	}
	q.Match = strings.Join(pos, " AND ")
	if len(neg) > 0 {
		n := "(" + strings.Join(neg, " OR ") + ")"
		if q.Match != "" {
			q.Match = "(" + q.Match + ") NOT " + n
		} else {
			q.cond("m.id NOT IN (SELECT rowid FROM fts WHERE fts MATCH ?)", n)
		}
	}
	if !q.inAny {
		q.cond(fmt.Sprintf("m.folder NOT IN (%d,%d)", Trash, Spam))
	}
	return q
}

// Search returns up to limit results older than the cursor id.
func (s *Store) Search(q *Query, cursor int64, limit int, group bool) ([]Row, int64, error) {
	if cursor <= 0 || cursor > q.before {
		cursor = q.before
	}
	sqlText, args := q.sql(cols, cursor)
	if q.Match != "" {
		sqlText += " ORDER BY fts.rowid DESC"
	} else {
		sqlText += " ORDER BY m.id DESC"
	}
	return s.collect(sqlText, args, limit, group)
}

// sql selects columns of everything that matches and is older than the cursor.
func (q *Query) sql(what string, cursor int64) (string, []any) {
	var sqlText string
	var args []any
	if q.Match != "" {
		sqlText = `SELECT ` + what + ` FROM fts CROSS JOIN messages m ON m.id=fts.rowid WHERE fts MATCH ? AND fts.rowid<? AND fts.rowid>=?`
		args = []any{q.Match, cursor, q.from}
	} else {
		sqlText = `SELECT ` + what + ` FROM messages m WHERE m.id<? AND m.id>=?`
		args = []any{cursor, q.from}
	}
	for _, w := range q.where {
		sqlText += " AND " + w
	}
	return sqlText, append(args, q.args...)
}

// IDs returns every message that matches, newest first. Those in the folders
// named in without are left out.
func (s *Store) IDs(q *Query, without ...int64) ([]int64, error) {
	text, args := q.sql("m.id", q.before)
	for _, f := range without {
		text += " AND m.folder<>" + strconv.FormatInt(f, 10)
	}
	rs, err := s.r.Query(text+" ORDER BY m.id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []int64
	for rs.Next() {
		var id int64
		if err := rs.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rs.Err()
}

// Check finds what Parse would silently pass over or can never match: dates it
// cannot read, unknown states, folders and labels that do not exist. A person
// sees that in the results, a program that acts on them does not.
func (s *Store) Check(text string) error {
	some := false
	for _, w := range Words(text) {
		if w == "OR" || w == "AND" {
			continue
		}
		if len(w) > 1 && w[0] == '-' {
			w = w[1:]
		}
		key, val := "", w
		if k := strings.IndexByte(w, ':'); k > 0 && !strings.HasPrefix(w, `"`) {
			key, val = strings.ToLower(w[:k]), w[k+1:]
		}
		var alts []string
		for _, p := range list(val) {
			alts = append(alts, strings.ReplaceAll(p, `"`, ""))
		}
		val = strings.ReplaceAll(val, `"`, "")
		ok, hint := true, ""
		switch key {
		case "is":
			switch strings.ToLower(val) {
			case "unread", "read", "starred", "flagged", "important", "replied":
			default:
				ok, hint = false, "is: takes unread, read, starred, important or replied"
			}
		case "has":
			v := strings.ToLower(val)
			ok, hint = strings.HasPrefix(v, "att") || val == "file" || strings.HasPrefix(val, "label"), "has: takes attachment or label"
		case "after", "since", "newer", "before", "older":
			_, ok = parseDay(val)
			hint = "write dates as 2026-01-31"
		case "newer_than", "older_than":
			_, ok = parseAge(val)
			hint = "write ages as 7d, 2w, 3m or 1y"
		case "larger", "smaller":
			ok, hint = ParseSize(val) > 0, "write sizes as 500k or 5M"
		case "in", "folder", "label":
			if v := strings.ToLower(val); key != "label" && (v == "anywhere" || v == "all") {
				break
			}
			ok, hint = len(alts) > 0, "name a folder or label"
			for _, a := range alts {
				q := `SELECT count(*) FROM folders WHERE kind<>'reserved' AND (name=?1 COLLATE NOCASE OR kind=lower(?1))`
				if hint = "there is no folder " + a; key == "label" {
					q, hint = `SELECT count(*) FROM labels WHERE name=?1`, "there is no label "+a
				}
				var n int
				if s.r.QueryRow(q, a).Scan(&n); n == 0 {
					return fmt.Errorf("%s", hint)
				}
			}
		default:
			if !hasToken(val) {
				if key != "" {
					return fmt.Errorf("%s: has no value", key)
				}
				continue
			}
		}
		if !ok {
			return fmt.Errorf("%q cannot be searched: %s", w, hint)
		}
		some = true
	}
	if !some {
		return fmt.Errorf("the search is empty")
	}
	return nil
}

// collect streams rows, folding conversations, and stops as soon as it has enough.
func (s *Store) collect(q string, args []any, limit int, group bool) ([]Row, int64, error) {
	rs, err := s.r.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rs.Close()
	out := []Row{}
	seen := map[int64]bool{}
	var next int64
	for rs.Next() {
		r, err := scanRow(rs)
		if err != nil {
			return nil, 0, err
		}
		if group && seen[r.Conv] {
			continue
		}
		if len(out) == limit {
			next = out[len(out)-1].ID
			break
		}
		seen[r.Conv] = true
		out = append(out, r)
	}
	if err := rs.Err(); err != nil {
		return nil, 0, err
	}
	rs.Close()
	return out, next, s.decorate(out, group)
}

func (s *Store) decorate(rows []Row, group bool) error {
	for i := range rows {
		r := &rows[i]
		scope, arg := "msg=?", r.ID
		if group {
			var n, un, st, files int
			err := s.r.QueryRow(`SELECT count(*),max(unread),max(starred),max(files) FROM messages WHERE conv=? AND (folder=? OR folder NOT IN (5+1,7,2,4))`, r.Conv, r.Folder).Scan(&n, &un, &st, &files)
			if err == nil && n > 1 {
				r.Count, r.Unread, r.Starred, r.Files = n, un == 1, st == 1, files
			}
			if r.Count > 1 {
				ps, err := s.r.Query(`SELECT from_name,from_email FROM messages WHERE conv=? AND folder NOT IN (6,7,2,4) GROUP BY lower(from_email) ORDER BY max(id) DESC LIMIT 5`, r.Conv)
				if err != nil {
					return err
				}
				for ps.Next() {
					var p Person
					ps.Scan(&p.Name, &p.Email)
					r.People = append(r.People, p)
				}
				ps.Close()
				scope, arg = "msg IN (SELECT id FROM messages WHERE conv=?)", r.Conv
			}
		}
		rs, err := s.r.Query(`SELECT DISTINCT label FROM message_labels WHERE `+scope, arg)
		if err != nil {
			return err
		}
		for rs.Next() {
			var l int64
			rs.Scan(&l)
			r.Labels = append(r.Labels, l)
		}
		rs.Close()
		if r.Folder == Outbox {
			s.r.QueryRow(`SELECT error, CASE WHEN json_extract(draft,'$.later') AND send_at BETWEEN 0 AND 1<<39 THEN send_at ELSE 0 END FROM outbox WHERE msg=?`, r.ID).Scan(&r.Error, &r.At)
		} else if r.Folder == Snoozed {
			s.r.QueryRow(`SELECT until FROM snoozed WHERE msg=?`, r.ID).Scan(&r.At)
		} else if r.Folder == Sent && r.At == 0 {
			s.r.QueryRow(`SELECT at FROM followup WHERE msg=?`, r.ID).Scan(&r.At)
		}
	}
	return nil
}

// List returns a folder, or a virtual view ("starred", "unread", "all", "label:ID"), newest first.
func (s *Store) List(view, filter string, cursor int64, limit int, group bool) ([]Row, int64, error) {
	if cursor <= 0 {
		cursor = 1 << 62
	}
	where, args := "", []any{cursor}
	inFolder := false
	switch {
	case view == "starred":
		where = " AND m.starred=1 AND m.folder<>7"
	case view == "all":
		where = " AND m.folder NOT IN (6,7)"
	case view == "unread":
		where = " AND m.unread=1 AND m.folder NOT IN (6,7)"
	case strings.HasPrefix(view, "label:"):
		id, _ := strconv.ParseInt(view[6:], 10, 64)
		where = " AND m.id IN (SELECT msg FROM message_labels WHERE label=?) AND m.folder<>7"
		args = append(args, id)
	default:
		id, err := strconv.ParseInt(view, 10, 64)
		if err != nil {
			return nil, 0, err
		}
		inFolder = true
		where = " AND m.folder=?"
		args = append(args, id)
	}
	switch filter {
	case "unread":
		where += " AND m.unread=1"
	case "starred":
		where += " AND m.starred=1"
	case "files":
		where += " AND m.files>0"
	}
	if group && inFolder && filter == "" {
		// Skip messages whose conversation already appeared on an earlier page.
		where += " AND NOT EXISTS (SELECT 1 FROM messages n WHERE n.conv=m.conv AND n.folder=m.folder AND n.id>m.id)"
	}
	q := `SELECT ` + cols + ` FROM messages m WHERE m.id<?` + where + ` ORDER BY m.id DESC`
	if !inFolder {
		return s.collect(q, args, limit, group)
	}
	folder := args[1].(int64)
	if folder == Snoozed { // what comes back first is on top; there is never much
		rows, _, err := s.collect(`SELECT `+cols+` FROM messages m LEFT JOIN snoozed s ON s.msg=m.id WHERE m.id<?`+where+` ORDER BY ifnull(s.until,0), m.id DESC`, args, 1000, group)
		return rows, 0, err
	}
	pins, err := s.pins(folder, filter, group)
	if err != nil {
		return nil, 0, err
	}
	// Pinned messages leave their old place and go where their new time puts them.
	taken := map[int64]bool{}
	for _, p := range pins {
		taken[p.Conv], taken[p.ID] = group, true
	}
	rows, next, err := s.collect(q, args, limit, group)
	if err != nil {
		return nil, 0, err
	}
	out := []Row{}
	put := func(until int64) {
		for len(pins) > 0 && pins[0].At >= until {
			if pins[0].At < cursor>>20 { // else it was on an earlier page
				out = append(out, pins[0])
			}
			pins = pins[1:]
		}
	}
	for _, r := range rows {
		put(r.Date)
		if !taken[r.ID] && !(group && taken[r.Conv]) {
			out = append(out, r)
		}
	}
	if next == 0 {
		put(0)
	}
	return out, next, nil
}

// pins lists what is pinned in a folder, latest first.
func (s *Store) pins(folder int64, filter string, group bool) ([]Row, error) {
	where := ""
	switch filter {
	case "unread":
		where = " AND m.unread=1"
	case "files":
		where = " AND m.files>0"
	case "starred":
		where = " AND m.starred=1"
	}
	if group { // whatever came after that puts the conversation where it belongs
		where += " AND NOT EXISTS (SELECT 1 FROM messages n WHERE n.conv=m.conv AND n.folder=p.folder AND n.id>=(p.at+1)<<20)"
	}
	rs, err := s.r.Query(`SELECT `+cols+` FROM pinned p JOIN messages m ON m.id=p.msg WHERE p.folder=?`+where+` ORDER BY p.at DESC, m.id DESC`, folder)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []Row{}
	seen := map[int64]bool{}
	for rs.Next() {
		r, err := scanRow(rs)
		if err != nil {
			return nil, err
		}
		if !group || !seen[r.Conv] {
			seen[r.Conv] = true
			out = append(out, r)
		}
	}
	rs.Close()
	err = s.decorate(out, group)
	for i := range out {
		s.r.QueryRow(`SELECT at,why FROM pinned WHERE msg=?`, out[i].ID).Scan(&out[i].At, &out[i].Pin)
	}
	return out, err
}

// MatchSnippet picks the part of a message around the first search hit.
func (s *Store) MatchSnippet(r *Row, terms []string) {
	if len(terms) == 0 {
		return
	}
	head := strings.ToLower(r.Subject + " " + r.FromName + " " + r.FromEmail + " " + r.Snippet)
	var rest []string
	for _, t := range terms {
		if !strings.Contains(head, t) {
			rest = append(rest, t)
		}
	}
	if len(rest) == 0 {
		return
	}
	var h, tx []byte
	if s.r.QueryRow(`SELECT html,text FROM bodies WHERE id=?`, r.ID).Scan(&h, &tx) != nil {
		return
	}
	if v := around(s.body(h, tx), rest); v != "" {
		r.Snippet = v
		return
	}
	if r.Files == 0 {
		return
	}
	files, _ := s.Files(r.ID)
	for _, f := range files {
		if !f.Inline {
			if v := around(s.FileText(f.SHA), rest); v != "" {
				r.Snippet, r.InFile = v, f.Name
				return
			}
		}
	}
}

// body is the searchable text of a message.
func (s *Store) body(html, text []byte) string {
	t := s.unpack(text)
	if strings.TrimSpace(t) == "" && PlainText != nil {
		t = PlainText(s.unpack(html))
	}
	return t
}

// around cuts out the text near the first of the terms.
func around(text string, terms []string) string {
	low := strings.ToLower(text)
	if len(low) != len(text) {
		text = low
	}
	for _, t := range terms {
		if i := strings.Index(low, t); i >= 0 {
			from := max(0, i-60)
			for from > 0 && text[from]&0xC0 == 0x80 {
				from--
			}
			return "…" + Snippet(text[from:], 180)
		}
	}
	return ""
}

// PlainText converts HTML to text; set by the program to avoid an import cycle.
var PlainText func(string) string

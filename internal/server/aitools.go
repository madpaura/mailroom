package server

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"mailroom/internal/ai"
	"mailroom/internal/app"
	"mailroom/internal/cal"
	"mailroom/internal/mimex"
	"mailroom/internal/store"
)

// The tools of the assistant. Each reads its arguments and returns a step that
// says what it will do; assistant.go decides whether it may run or has to ask.
// Everything is worked out before asking, so a click runs what was shown.

type tool struct {
	name, about string
	schema      json.RawMessage
	make        func(*Server, *aiChat, json.RawMessage) (*step, error)
}

// nested is a property with a schema of its own.
type nested struct {
	name, schema string
}

// schema writes a JSON schema from lines such as "query:string! What to look
// for". The type can be a list of choices, a|b, or strings; ! means required.
func schema(props ...any) json.RawMessage {
	ps, need := map[string]any{}, []string{}
	for _, p := range props {
		if n, ok := p.(nested); ok {
			ps[n.name] = json.RawMessage(n.schema)
			continue
		}
		head, about, _ := strings.Cut(p.(string), " ")
		name, typ, _ := strings.Cut(head, ":")
		if strings.HasSuffix(typ, "!") {
			typ, need = typ[:len(typ)-1], append(need, name)
		}
		o := map[string]any{"type": typ}
		switch {
		case typ == "strings":
			o = map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
		case strings.Contains(typ, "|"):
			o = map[string]any{"type": "string", "enum": strings.Split(typ, "|")}
		}
		if about != "" {
			o["description"] = about
		}
		ps[name] = o
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "properties": ps, "required": need})
	return b
}

// typed wraps a tool function that takes its arguments as a struct.
func typed[T any](f func(*Server, *aiChat, *T) (*step, error)) func(*Server, *aiChat, json.RawMessage) (*step, error) {
	return func(s *Server, c *aiChat, raw json.RawMessage) (*step, error) {
		in := new(T)
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, in); err != nil {
				return nil, fmt.Errorf("the arguments do not fit: %v", err)
			}
		}
		return f(s, c, in)
	}
}

// strs is a list of texts; a single one will do.
type strs []string

func (l *strs) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		if *l = nil; one != "" {
			*l = strs{one}
		}
		return nil
	}
	return json.Unmarshal(b, (*[]string)(l))
}

// num is a number, which some models write as text.
type num int64

func (n *num) UnmarshalJSON(b []byte) error {
	t := strings.Trim(string(b), `"`)
	if t == "" || t == "null" {
		return nil
	}
	f, err := strconv.ParseFloat(t, 64)
	*n = num(f)
	return err
}

const searchHelp = `Words, combined with: from: to: subject: body: filename: in:Folder label:Name has:attachment is:unread is:read is:starred is:important is:replied after:2026-01-31 before:2026-01-31 newer_than:7d older_than:1y larger:5M smaller:100k. Several people: from:ann@x.com;bob@y.com. A name with spaces: from:"Ann Lee". Also "exact phrase", -exclude, one OR two. Every word must occur, in the message or its attachments; the last word also matches as the beginning of a longer one. Spam and Trash are only included with in:Spam, in:Trash or in:anywhere.`

const when = " (local time, like 2026-01-31T09:00)"

var tools = []tool{
	{"overview", "Lists folders with their number of messages, labels, rules, favourite searches, templates and accounts.", schema(), typed(aiOverview)},
	{"search_mail", "Finds messages, newest first. With conversations switched on, one line stands for the newest message of each.",
		schema("query:string! "+searchHelp, "limit:integer Up to 50, normally 20", "before:string Name of the last message of the previous page, to read on"), typed(aiSearch)},
	{"read_message", "Reads one message, draft or invitation.", schema("id:string!", "from:integer Character to start at, for a long message"), typed(aiRead)},
	{"read_conversation", "Reads all messages of the conversation a message belongs to, oldest first.", schema("id:string!"), typed(aiConversation)},
	{"read_attachment", "Reads the text of an attachment (PDF, Office, text).", schema("id:string! The message", "name:string! The file", "from:integer Character to start at"), typed(aiAttachment)},
	{"find_contacts", "Finds people and their addresses by the beginning of a name or address.", schema("name:string!"), typed(aiContacts)},
	{"show_in_app", "Shows something in the main window: a search, a folder, a message, the calendar or the tasks.",
		schema("query:string A search", "folder:string", "id:string A message", "page:calendar|tasks|starred|unread|all"), typed(aiGo)},
	{"change_mail", "Changes messages: give ids, or a query for everything that matches it. trash can be undone. move needs folder, label and unlabel need label (a new label is created), snooze and remind need until. remind asks the user again if nobody has answered a message they sent.",
		schema("do:read|unread|star|unstar|archive|move|trash|spam|not_spam|label|unlabel|snooze|unsnooze|remind!", "ids:strings", "query:string As in search_mail", "folder:string Name or path like Work/Invoices", "label:string",
			"until:string"+when, "only_these:boolean Leave the rest of each conversation alone"), typed(aiChange)},
	{"manage_folder", "Creates, renames, moves, deletes or empties a folder. Deleting moves its mail to Trash. Only Trash and Spam can be emptied, which deletes for good.",
		schema("do:create|rename|move|delete|empty!", "folder:string! Name or path like Work/Invoices", "new_name:string", "new_parent:string Path, or empty for the top"), typed(aiFolder)},
	{"manage_label", "Creates, renames, recolours or deletes a label.", schema("do:create|rename|colour|delete!", "label:string!", "new_name:string", "colour:string Like #1a73e8"), typed(aiLabel)},
	{"save_rule", "Creates a rule that handles new mail by itself, or changes one (give its id and only what changes).",
		schema("id:integer Of an existing rule", "name:string", "any:boolean One matching condition is enough",
			nested{"conditions", `{"type":"array","items":{"type":"object","properties":{"field":{"type":"string","enum":["from","to","subject","body","any","anywhere","filename","header","files","size"],"description":"any is sender, subject and text; anywhere also recipients and attachments; files is whether there are attachments; size is in MB"},"op":{"type":"string","enum":["contains","lacks","words","nowords","is","starts","ends","regex","yes","no","over","under"],"description":"yes and no only for files, over and under only for size"},"value":{"type":"string","description":"Alternatives separated by commas"}},"required":["field","op"]}}`},
			nested{"actions", `{"type":"array","items":{"type":"object","properties":{"do":{"type":"string","enum":["move","label","read","star","important","trash","forward","stop"]},"value":{"type":"string","description":"The folder, label or address to forward to"}},"required":["do"]}}`},
			"enabled:boolean", "apply_now:boolean Also use it on the mail already there (never forwards)"), typed(aiRule)},
	{"delete_rule", "Deletes a rule.", schema("id:integer!"), typed(aiDropRule)},
	{"pin_search", "Keeps a search in the menu as a favourite.", schema("name:string!", "query:string!"), typed(aiPin)},
	{"save_draft", "Stores a message in Drafts. Nothing is sent. For an answer give reply_to; recipients, subject and the quoted text follow from it. To change a draft give draft and only what changes.",
		schema("draft:string An existing draft to change", "reply_to:string The message to answer or forward", "kind:reply|reply_all|forward With reply_to; normally reply", "to:strings Like Ann Lee <ann@example.com>", "cc:strings", "bcc:strings", "subject:string",
			"body:string Plain text with empty lines between paragraphs, without signature and quoted text", "from:string Which of the user's addresses to send from", "high_importance:boolean",
			nested{"attach", `{"type":"array","description":"Files from other messages","items":{"type":"object","properties":{"id":{"type":"string","description":"The message"},"name":{"type":"string","description":"The file"}},"required":["id","name"]}}`}), typed(aiDraft)},
	{"ask_to_send", "Shows a stored draft to the user with a Send button. It is sent only if they press it.",
		schema("draft:string!", "at:string Send at this time instead of now"+when, "remind_days:integer Remind the user if nobody answers in so many days"), typed(aiSend)},
	{"cancel_sending", "Takes a message out of the Outbox before it leaves and puts it back into Drafts.", schema("id:string!"), typed(aiUnsend)},
	{"list_events", "Lists calendar events in a period, or finds them by words.", schema("from:string"+when, "to:string"+when, "query:string"), typed(aiEvents)},
	{"save_event", "Creates or changes a calendar event. Guests get an invitation by e-mail.",
		schema("id:integer Of an existing event; give only what changes", "title:string", "start:string"+when+"; only the date if it lasts all day", "end:string The same; for all-day events the last day", "all_day:boolean", "where:string", "notes:string", "guests:strings Addresses",
			"repeat:string An iCalendar RRULE such as FREQ=WEEKLY;BYDAY=MO", "remind_minutes:integer Before the start; -1 for none", "occurrence:integer For one date of a repeating event: its at from list_events"), typed(aiEvent)},
	{"delete_event", "Deletes a calendar event. Guests are told.", schema("id:integer!", "occurrence:integer Only this date of a repeating event: its at from list_events"), typed(aiDropEvent)},
	{"answer_invitation", "Answers a meeting invitation that arrived by mail.", schema("id:string! The message", "answer:accepted|tentative|declined!", "note:string A line to the organizer"), typed(aiInvite)},
	{"list_tasks", "Lists open tasks, or finished ones.", schema("finished:boolean"), typed(aiTasks)},
	{"save_task", "Creates, changes, finishes or deletes a task.", schema("id:integer Of an existing task; give only what changes", "title:string", "due:string Like 2026-01-31", "notes:string", "high:boolean Important", "remind:string"+when, "repeat:string RRULE", "mail:string The message it is about", "finished:boolean", "delete:boolean"), typed(aiTask)},
	{"set_out_of_office", "Turns the automatic out-of-office reply on or off.", schema("on:boolean!", "first_day:string Like 2026-01-31", "last_day:string Empty for no end", "subject:string", "text:string", "only_known:boolean Only answer people the user has written to"), typed(aiAway)},
	{"save_template", "Stores a text the user can insert when writing. {name} becomes the recipient's first name.", schema("name:string!", "subject:string", "text:string!"), typed(aiTemplate)},
	{"check_for_mail", "Fetches new mail from all accounts now.", schema(), typed(aiSync)},
	{"export_to_pst", "Writes the messages that match a query to an Outlook file, in the background.", schema("query:string! As in search_mail"), typed(aiExport)},
}

func (s *Server) aiTools() []ai.Tool {
	var out []ai.Tool
	for _, t := range tools {
		out = append(out, ai.Tool{Name: t.name, About: t.about, Schema: t.schema})
	}
	return out
}

func (s *Server) aiTool(c *aiChat, k ai.Call) (*step, error) {
	for _, t := range tools {
		if t.name == k.Name {
			return t.make(s, c, k.Args)
		}
	}
	return nil, fmt.Errorf("there is no tool %q", k.Name)
}

// api runs one of the handlers of the web page, so that the assistant is held
// to the same checks. in is the JSON the page would send.
func (s *Server) api(f handler, in any) (any, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	r, err := http.NewRequest("POST", "/", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return f(nil, r)
}

type o = map[string]any

// ---- small helpers ----

func (s *Server) paths() map[int64]string {
	fs, _ := s.folders()
	by := map[int64]folder{}
	for _, f := range fs {
		by[f.ID] = f
	}
	out := map[int64]string{}
	for _, f := range fs {
		p := f.Name
		for x, n := by[f.Parent], 0; x.ID != 0 && n < 50; x, n = by[x.Parent], n+1 {
			p = x.Name + "/" + p
		}
		out[f.ID] = p
	}
	return out
}

// folderNamed finds a folder by its path, or by its name if only one has it.
func (s *Server) folderNamed(v string) (int64, string, error) {
	v = strings.Trim(strings.TrimSpace(v), "/")
	if v == "" {
		return 0, "", errors.New("name the folder")
	}
	paths := s.paths()
	var hits []int64
	for id, p := range paths {
		if strings.EqualFold(p, v) {
			return id, p, nil
		}
		if strings.EqualFold(p[strings.LastIndexByte(p, '/')+1:], v) {
			hits = append(hits, id)
		}
	}
	if len(hits) == 1 {
		return hits[0], paths[hits[0]], nil
	}
	if len(hits) > 1 {
		var l []string
		for _, id := range hits {
			l = append(l, paths[id])
		}
		sort.Strings(l)
		return 0, "", fmt.Errorf("several folders have that name: %s", strings.Join(l, ", "))
	}
	return 0, "", fmt.Errorf("there is no folder %q; see overview, or create it with manage_folder", v)
}

func (s *Server) moment(v string) (time.Time, error) {
	v = strings.TrimSpace(v)
	for _, l := range []string{"2006-01-02T15:04", "2006-01-02 15:04", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(l, v, s.A.Zone()); err == nil {
			return t, nil
		}
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("%q is not a time like 2026-01-31T09:00", v)
}

func (s *Server) later(v string) (time.Time, error) {
	t, err := s.moment(v)
	if err == nil && !t.After(s.A.Now()) {
		err = errors.New("that time has passed")
	}
	return t, err
}

func (s *Server) nice(sec int64) string {
	return time.Unix(sec, 0).In(s.A.Zone()).Format("Mon 2 Jan 2006, 15:04")
}

func count(n int, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %ss", n, one)
}

func searchHash(q string) string { return "#/search/" + url.PathEscape(q) }

func (s *Server) msgIn(c *aiChat, ref string) (int64, *store.Incoming, error) {
	id, err := c.id(ref)
	if err != nil {
		return 0, nil, err
	}
	m, err := s.S.Load(id)
	if err != nil {
		return 0, nil, fmt.Errorf("%s is no longer there", ref)
	}
	return id, m, nil
}

// rows are the first few of a list of messages, for a card.
func (s *Server) rows(ids []int64) (out []store.Row, more int) {
	for _, id := range ids[:min(len(ids), 5)] {
		if r, err := s.S.Row(id); err == nil {
			out = append(out, r)
		}
	}
	return out, max(0, len(ids)-5)
}

func subject(v string) string {
	if v = strings.TrimSpace(v); v == "" {
		return "(no subject)"
	}
	return clipText(v, 80)
}

// ---- reading ----

func did(text, out string) *step {
	return &step{card: card{Text: text}, out: out, run: func() error { return nil }}
}

func aiOverview(s *Server, c *aiChat, _ *struct{}) (*step, error) {
	fs, err := s.folders()
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	paths := s.paths()
	b.WriteString("Folders (messages, unread):\n")
	for _, f := range fs {
		fmt.Fprintf(&b, "- %s (%d, %d)\n", paths[f.ID], f.Total, f.Unread)
	}
	b.WriteString("Labels: ")
	var l []string
	rs, err := s.S.Query(`SELECT name FROM labels ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	for rs.Next() {
		var n string
		rs.Scan(&n)
		l = append(l, n)
	}
	rs.Close()
	b.WriteString(strings.Join(l, ", ") + "\nRules:\n")
	for _, r := range s.A.Rules() {
		on := ""
		if !r.Enabled {
			on = " (off)"
		}
		fmt.Fprintf(&b, "- id %d%s %s: %s\n", r.ID, on, r.Name, strings.Join(s.ruleLines(r), "; "))
	}
	b.WriteString("Favourite searches:\n")
	for _, f := range s.ui().Searches {
		fmt.Fprintf(&b, "- %s: %s\n", f.Name, f.Q)
	}
	b.WriteString("Templates: ")
	l = nil
	for _, t := range s.A.Templates() {
		l = append(l, t.Name)
	}
	b.WriteString(strings.Join(l, ", ") + "\nAccounts: ")
	l = nil
	for _, a := range s.A.Accounts() {
		l = append(l, a.Email)
	}
	b.WriteString(strings.Join(l, ", "))
	if s.A.AwayNow() {
		b.WriteString("\nThe out-of-office reply is on.")
	}
	return did("Looked at folders, labels and rules", b.String()), nil
}

// line describes a message in a list.
func (s *Server) line(c *aiChat, r *store.Row, paths map[int64]string, labels map[int64]string) string {
	who := r.FromName + " <" + r.FromEmail + ">"
	if r.Folder == store.Sent || r.Folder == store.Drafts || r.Folder == store.Outbox {
		who = "to " + r.To
	}
	v := []string{c.ref(r.ID), time.Unix(r.Date, 0).In(s.A.Zone()).Format("2006-01-02 15:04"), who, subject(r.Subject), "in " + paths[r.Folder]}
	if r.Count > 1 {
		v = append(v, fmt.Sprintf("conversation of %d", r.Count))
	}
	for _, x := range []struct {
		on bool
		t  string
	}{{r.Unread, "unread"}, {r.Starred, "starred"}, {r.Files > 0, "attachments"}, {r.Replied, "answered"}} {
		if x.on {
			v = append(v, x.t)
		}
	}
	for _, l := range r.Labels {
		v = append(v, "label "+labels[l])
	}
	return strings.Join(append(v, clipText(r.Snippet, 140)), " | ")
}

func (s *Server) labelNames() map[int64]string {
	out := map[int64]string{}
	if rs, err := s.S.Query(`SELECT id,name FROM labels`); err == nil {
		defer rs.Close()
		for rs.Next() {
			var id int64
			var n string
			rs.Scan(&id, &n)
			out[id] = n
		}
	}
	return out
}

func aiSearch(s *Server, c *aiChat, in *struct {
	Query  string
	Limit  num
	Before string
}) (*step, error) {
	if in.Query = strings.TrimSpace(in.Query); in.Query != "" {
		if err := s.S.Check(in.Query); err != nil {
			return nil, err
		}
	}
	cur := int64(0)
	if in.Before != "" {
		var err error
		if cur, err = c.id(in.Before); err != nil {
			return nil, err
		}
	}
	if in.Limit < 1 {
		in.Limit = 20
	}
	q := s.S.Parse(in.Query)
	rows, next, err := s.S.Search(q, cur, int(min(in.Limit, 50)), s.grouped())
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	paths, labels := s.paths(), s.labelNames()
	for i := range rows {
		s.S.MatchSnippet(&rows[i], q.Terms)
		b.WriteString(s.line(c, &rows[i], paths, labels) + "\n")
	}
	out, n := "Nothing found.", len(rows)
	if n > 0 {
		all, err := s.S.IDs(q)
		if err != nil {
			return nil, err
		}
		out = fmt.Sprintf("%d messages match in all.", len(all))
		if next != 0 {
			out += " There are more; read on with before."
		}
		out += "\n" + fence(b.String())
	}
	st := did(fmt.Sprintf("Searched for %q", in.Query), out)
	if in.Query == "" {
		st.Text = "Looked at the newest mail"
	} else {
		st.Hash = searchHash(in.Query)
	}
	st.Note = "Nothing found"
	if n > 0 {
		st.Note = fmt.Sprintf("%d found", n)
		if next != 0 {
			st.Note = fmt.Sprintf("Read the newest %d", n)
		}
	}
	return st, nil
}

// part cuts out a piece of a long text.
func part(t string, from, size int) string {
	r := []rune(t)
	if from < 0 || from >= len(r) {
		from = 0
	}
	end := min(len(r), from+size)
	v := string(r[from:end])
	if end < len(r) {
		v += fmt.Sprintf("\n(cut here; %d more characters, read on with from=%d)", len(r)-end, end)
	}
	return v
}

func (s *Server) describe(c *aiChat, id int64, m *store.Incoming, from, size int) string {
	var b strings.Builder
	line := func(k, v string) {
		if v != "" {
			b.WriteString(k + ": " + v + "\n")
		}
	}
	line("From", m.From.Name+" <"+m.From.Email+">")
	for _, k := range []string{"to", "cc", "bcc"} {
		var l []string
		for _, p := range m.To {
			if p.Type == k {
				l = append(l, p.Name+" <"+p.Email+">")
			}
		}
		line(strings.ToUpper(k[:1])+k[1:], strings.Join(l, ", "))
	}
	line("Date", s.nice(m.Date.Unix()))
	line("Subject", m.Subject)
	var l []string
	for _, f := range m.Files {
		if !f.Inline {
			l = append(l, fmt.Sprintf("%s (%d KB)", f.Name, f.Size/1024+1))
		}
	}
	line("Attachments", strings.Join(l, ", "))
	b.WriteString("\n" + part(plain(m), from, size))
	head := c.ref(id) + ", in " + s.paths()[m.Folder]
	if len(m.Labels) > 0 {
		head += ", labels " + strings.Join(m.Labels, ", ")
	}
	if v := s.A.InviteIn(m); v != nil {
		head += ", holds a meeting invitation"
	}
	if unsubscribe(m.Headers) != "" {
		head += ", a mailing list (the user can press Unsubscribe above the message)"
	}
	return head + "\n" + fence(b.String())
}

func aiRead(s *Server, c *aiChat, in *struct {
	ID   string
	From num
}) (*step, error) {
	id, m, err := s.msgIn(c, in.ID)
	if err != nil {
		return nil, err
	}
	st := did("Read “"+subject(m.Subject)+"”", s.describe(c, id, m, int(in.From), 20000))
	st.Hash = fmt.Sprintf("#/m/%d", id)
	return st, nil
}

func aiConversation(s *Server, c *aiChat, in *struct{ ID string }) (*step, error) {
	id, m, err := s.msgIn(c, in.ID)
	if err != nil {
		return nil, err
	}
	var conv int64
	if err := s.S.QueryRow(`SELECT conv FROM messages WHERE id=?`, id).Scan(&conv); err != nil {
		return nil, err
	}
	rows, err := s.S.Conversation(conv, m.Folder)
	if err != nil {
		return nil, err
	}
	var l []string
	if len(rows) > 30 {
		l = append(l, fmt.Sprintf("(only the newest 30 of %d messages)", len(rows)))
		rows = rows[len(rows)-30:]
	}
	for _, r := range rows {
		if x, err := s.S.Load(r.ID); err == nil {
			l = append(l, s.describe(c, r.ID, x, 0, 40000/len(rows)))
		}
	}
	st := did("Read the conversation “"+subject(m.Subject)+"”", strings.Join(l, "\n\n"))
	st.Hash = fmt.Sprintf("#/m/%d", id)
	return st, nil
}

// fileOf finds an attachment by its name.
func fileOf(m *store.Incoming, name string) (store.File, error) {
	var l []string
	for _, f := range m.Files {
		if !f.Inline {
			if strings.EqualFold(f.Name, strings.TrimSpace(name)) {
				return f, nil
			}
			l = append(l, f.Name)
		}
	}
	return store.File{}, fmt.Errorf("the message has no file %q; it has: %s", name, strings.Join(l, ", "))
}

func aiAttachment(s *Server, c *aiChat, in *struct {
	ID, Name string
	From     num
}) (*step, error) {
	_, m, err := s.msgIn(c, in.ID)
	if err != nil {
		return nil, err
	}
	f, err := fileOf(m, in.Name)
	if err != nil {
		return nil, err
	}
	t := s.S.FileText(f.SHA)
	if strings.TrimSpace(t) == "" {
		return nil, errors.New("this file has no text that can be read: it is a picture or scan, is protected, has not been read yet, or searching in attachments is off")
	}
	return did("Read the attachment "+f.Name, fence(part(t, int(in.From), 30000))), nil
}

func aiContacts(s *Server, c *aiChat, in *struct{ Name string }) (*step, error) {
	r, err := http.NewRequest("GET", "/?q="+url.QueryEscape(in.Name), nil)
	if err != nil {
		return nil, err
	}
	v, err := s.contacts(nil, r)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, p := range v.([]store.Person) {
		fmt.Fprintf(&b, "%s <%s>\n", p.Name, p.Email)
	}
	out := "Nobody found. A search such as from:" + in.Name + " may still find mail."
	if b.Len() > 0 {
		out = "The most used first:\n" + fence(b.String())
	}
	return did(fmt.Sprintf("Looked for %q in your contacts", in.Name), out), nil
}

func aiGo(s *Server, c *aiChat, in *struct{ Query, Folder, ID, Page string }) (*step, error) {
	st := did("", "It is on the screen now.")
	st.Go = true
	switch {
	case in.ID != "":
		id, m, err := s.msgIn(c, in.ID)
		if err != nil {
			return nil, err
		}
		st.Text, st.Hash = "Opened “"+subject(m.Subject)+"”", fmt.Sprintf("#/m/%d", id)
	case in.Query != "":
		if err := s.S.Check(in.Query); err != nil {
			return nil, err
		}
		ids, err := s.S.IDs(s.S.Parse(in.Query))
		if err != nil {
			return nil, err
		}
		st.Text, st.Hash = "Showing the search "+in.Query, searchHash(strings.TrimSpace(in.Query))
		st.out = fmt.Sprintf("The search is on the screen now; %d messages match.", len(ids))
	case in.Folder != "":
		id, p, err := s.folderNamed(in.Folder)
		if err != nil {
			return nil, err
		}
		st.Text, st.Hash = "Showing "+p, fmt.Sprintf("#/f/%d", id)
	case in.Page == "calendar" || in.Page == "tasks" || in.Page == "starred" || in.Page == "unread" || in.Page == "all":
		st.Text, st.Hash = "Showing "+strings.Replace(in.Page, "all", "all mail", 1), "#/"+in.Page
	default:
		return nil, errors.New("say what to show")
	}
	return st, nil
}

// ---- organizing ----

func aiChange(s *Server, c *aiChat, in *struct {
	Do     string
	IDs    strs
	Query  string
	Folder string
	Label  string
	Until  string
	Only   bool `json:"only_these"`
}) (*step, error) {
	do, value, verb, tail := in.Do, "", "", ""
	leaves := false
	switch in.Do {
	case "read", "unread":
		verb, tail = "Mark", " as "+in.Do
	case "star", "unstar":
		do, value, verb = "star", map[bool]string{true: "1", false: "0"}[in.Do == "star"], map[bool]string{true: "Star", false: "Remove the star from"}[in.Do == "star"]
	case "archive", "trash", "spam", "not_spam", "move":
		var id int64
		switch in.Do {
		case "archive":
			id, verb = store.Archive, "Archive"
		case "trash":
			id, verb, tail = store.Trash, "Move", " to Trash"
		case "spam":
			id, verb, tail = store.Spam, "Move", " to Spam"
		case "not_spam":
			id, verb, tail = store.Inbox, "Move", " to Inbox"
		default:
			var p string
			var err error
			if id, p, err = s.folderNamed(in.Folder); err != nil {
				return nil, err
			}
			verb, tail = "Move", " to "+p
		}
		do, value, leaves = "move", strconv.FormatInt(id, 10), true
	case "label", "unlabel":
		if value = strings.TrimSpace(in.Label); value == "" {
			return nil, errors.New("name the label")
		}
		if verb, tail = "Label", " as "+value; in.Do == "unlabel" {
			verb, tail = "Remove the label "+value+" from", ""
		}
	case "snooze", "remind":
		t, err := s.later(in.Until)
		if err != nil {
			return nil, err
		}
		value, verb, tail = strconv.FormatInt(t.Unix(), 10), "Snooze", " until "+s.nice(t.Unix())
		if leaves = in.Do == "snooze"; in.Do == "remind" {
			verb, tail = "Remind me of", " if nobody has answered by "+s.nice(t.Unix())
		}
	case "unsnooze":
		verb, tail, leaves = "Bring back", "", false
	default:
		return nil, fmt.Errorf("change_mail cannot do %q", in.Do)
	}

	var ids []int64
	var err error
	if in.Query = strings.TrimSpace(in.Query); in.Query != "" {
		if len(in.IDs) > 0 {
			return nil, errors.New("give either ids or a query, not both")
		}
		if err := s.S.Check(in.Query); err != nil {
			return nil, err
		}
		var without []int64
		if low := strings.ToLower(in.Query); leaves && !strings.Contains(low, "in:") && !strings.Contains(low, "folder:") {
			without = []int64{store.Drafts, store.Sent, store.Outbox} // "everything from Ann" is not about what I wrote
		}
		if ids, err = s.S.IDs(s.S.Parse(in.Query), without...); err != nil {
			return nil, err
		}
		if in.Do == "remind" {
			return nil, errors.New("give the ids of the messages to be reminded of")
		}
	} else {
		pick := choice{Conv: s.grouped() && !in.Only && do != "star" && do != "remind"}
		for _, r := range in.IDs {
			id, _, err := s.msgIn(c, r)
			if err != nil {
				return nil, err
			}
			pick.IDs = append(pick.IDs, id)
		}
		if ids, err = s.chosen(pick, !leaves && do != "unsnooze"); err != nil {
			return nil, err
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("no message matches")
	}
	st := &step{write: true}
	st.Text = verb + " " + count(len(ids), "message") + tail
	st.Rows, st.More = s.rows(ids)
	if len(ids) > aiMany {
		st.ask, st.OK = "This changes many messages at once.", verb
		if len([]rune(verb)) > 12 {
			st.OK = "Do it"
		}
		if in.Query != "" {
			st.Hash = searchHash(in.Query)
		}
	}
	st.run = func() error {
		var fresh []int64
		if do == "label" { // for undo: only those that do not have it yet
			for _, id := range ids {
				var x int
				if s.S.QueryRow(`SELECT 1 FROM message_labels WHERE msg=? AND label=(SELECT id FROM labels WHERE name=?)`, id, value).Scan(&x) != nil {
					fresh = append(fresh, id)
				}
			}
		} else if do == "unlabel" {
			for _, id := range ids {
				var x int
				if s.S.QueryRow(`SELECT 1 FROM message_labels WHERE msg=? AND label=(SELECT id FROM labels WHERE name=?)`, id, value).Scan(&x) == nil {
					fresh = append(fresh, id)
				}
			}
		}
		v, err := s.api(s.act, o{"ids": ids, "do": do, "value": value})
		if err != nil {
			return err
		}
		r := v.(map[string]any)
		n := r["count"].(int)
		if st.out = fmt.Sprintf("Done: %s changed.", count(n, "message")); n == 0 {
			return errors.New("none of these messages can be changed like that")
		}
		s.A.Event("mail", nil)
		switch was, _ := r["undo"].([]prior); {
		case do == "label" || do == "unlabel":
			back := map[string]string{"label": "unlabel", "unlabel": "label"}[do]
			st.undo = func() error {
				_, err := s.api(s.act, o{"ids": fresh, "do": back, "value": value})
				s.A.Event("mail", nil)
				return err
			}
		case do == "remind":
			st.undo = func() error {
				_, err := s.api(s.act, o{"ids": ids, "do": "remind", "value": "0"})
				s.A.Event("mail", nil)
				return err
			}
		case len(was) > 0 && do != "unsnooze":
			st.undo = func() error { _, err := s.api(s.undo, was); return err }
		}
		return nil
	}
	return st, nil
}

func aiFolder(s *Server, c *aiChat, in *struct {
	Do, Folder string
	Name       string  `json:"new_name"`
	Parent     *string `json:"new_parent"`
}) (*step, error) {
	st := &step{write: true}
	if in.Do == "create" {
		var path []string
		for _, p := range strings.Split(in.Folder, "/") {
			if p = strings.TrimSpace(p); p != "" {
				path = append(path, p)
			}
		}
		if len(path) == 0 {
			return nil, errors.New("name the folder")
		}
		if id, p, err := s.folderNamed(strings.Join(path, "/")); err == nil && strings.EqualFold(p, strings.Join(path, "/")) {
			return did("The folder "+p+" is already there", fmt.Sprintf("The folder %s is already there (%d).", p, id)), nil
		}
		st.Text = "Create the folder " + strings.Join(path, "/")
		st.run = func() error {
			var id int64
			err := s.S.Tx(func(tx *sql.Tx) (err error) { id, err = store.EnsureFolder(tx, 0, path); return })
			st.Hash, st.out = fmt.Sprintf("#/f/%d", id), "The folder is there now."
			s.A.Event("folders", nil)
			return err
		}
		return st, nil
	}
	id, p, err := s.folderNamed(in.Folder)
	if err != nil {
		return nil, err
	}
	req := o{"do": in.Do, "id": id}
	if in.Do != "empty" && id <= 100 {
		return nil, fmt.Errorf("%s belongs to Mailroom and cannot be changed", p)
	}
	var total int
	s.S.QueryRow(`SELECT total FROM folders WHERE id=?`, id).Scan(&total)
	switch in.Do {
	case "rename":
		if strings.TrimSpace(in.Name) == "" || strings.Contains(in.Name, "/") {
			return nil, errors.New("give new_name, without a slash")
		}
		req["name"] = in.Name
		st.Text = "Rename the folder " + p + " to " + in.Name
	case "move":
		if in.Parent == nil {
			return nil, errors.New("give new_parent")
		}
		parent, to := int64(0), "the top"
		if strings.Trim(*in.Parent, "/ ") != "" {
			if parent, to, err = s.folderNamed(*in.Parent); err != nil {
				return nil, err
			}
		}
		req["parent"] = parent
		st.Text = "Move the folder " + p + " to " + to
	case "delete":
		st.Text, st.ask, st.OK, st.Danger = "Delete the folder "+p, "Its mail and that of its subfolders moves to Trash ("+count(total, "message")+" in the folder itself).", "Delete", true
	case "empty":
		if id != store.Trash && id != store.Spam {
			return nil, errors.New("only Trash and Spam can be emptied")
		}
		st.Text, st.ask, st.OK, st.Danger = "Empty "+p, count(total, "message")+" will be deleted for good. This cannot be undone.", "Delete for good", true
	default:
		return nil, fmt.Errorf("manage_folder cannot do %q", in.Do)
	}
	st.run = func() error {
		_, err := s.api(s.folder, req)
		st.out = "Done."
		return err
	}
	return st, nil
}

func aiLabel(s *Server, c *aiChat, in *struct {
	Do, Label string
	Name      string `json:"new_name"`
	Colour    string
}) (*step, error) {
	in.Label, in.Name = strings.TrimSpace(in.Label), strings.TrimSpace(in.Name)
	if in.Label == "" {
		return nil, errors.New("name the label")
	}
	if in.Colour != "" && !colorRe.MatchString(in.Colour) {
		return nil, errors.New("write the colour like #1a73e8")
	}
	var id int64
	var name, colour string
	var used int
	found := s.S.QueryRow(`SELECT id,name,color FROM labels WHERE name=?`, in.Label).Scan(&id, &name, &colour) == nil
	if found == (in.Do == "create") {
		return nil, fmt.Errorf("the label %q is %s", in.Label, map[bool]string{true: "already there", false: "not there"}[found])
	}
	s.S.QueryRow(`SELECT count(*) FROM message_labels WHERE label=?`, id).Scan(&used)
	if in.Colour != "" {
		colour = in.Colour
	}
	st, req := &step{write: true}, o{"id": id, "name": name, "color": colour}
	switch in.Do {
	case "create":
		st.Text, req["name"] = "Create the label "+in.Label, in.Label
	case "rename":
		if in.Name == "" {
			return nil, errors.New("give new_name")
		}
		st.Text, req["name"] = "Rename the label "+name+" to "+in.Name, in.Name
	case "colour":
		if in.Colour == "" {
			return nil, errors.New("give the colour")
		}
		st.Text = "Change the colour of the label " + name
	case "delete":
		st.Text, req["delete"], st.OK, st.Danger = "Delete the label "+name, true, "Delete", true
		st.ask = fmt.Sprintf("It is taken off %s. The messages stay.", count(used, "message"))
	default:
		return nil, fmt.Errorf("manage_label cannot do %q", in.Do)
	}
	st.run = func() error {
		_, err := s.api(s.label, req)
		st.out = "Done."
		return err
	}
	return st, nil
}

// ruleLines puts a rule into words.
func (s *Server) ruleLines(r *app.Rule) []string {
	fields := map[string]string{"from": "the sender", "to": "a recipient", "subject": "the subject", "body": "the text", "any": "the sender, subject or text", "anywhere": "the message", "filename": "an attachment's name", "header": "a header", "size": "the size in MB", "account": "the account"}
	ops := map[string]string{"contains": "contains", "lacks": "does not contain", "words": "has the words", "nowords": "does not have the words", "is": "is", "starts": "starts with", "ends": "ends with", "regex": "matches the pattern", "over": "is over", "under": "is under"}
	var cs, as []string
	for _, x := range r.Conds {
		if x.Field == "files" {
			cs = append(cs, map[bool]string{true: "it has no attachment", false: "it has an attachment"}[x.Op == "no"])
			continue
		}
		cs = append(cs, fields[x.Field]+" "+ops[x.Op]+" “"+x.Value+"”")
	}
	paths := s.paths()
	for _, x := range r.Actions {
		switch x.Do {
		case "move":
			id, _ := strconv.ParseInt(x.Value, 10, 64)
			as = append(as, "move it to "+paths[id])
		case "label":
			as = append(as, "label it "+x.Value)
		case "forward":
			as = append(as, "forward it to "+x.Value)
		default:
			as = append(as, map[string]string{"read": "mark it as read", "star": "star it", "important": "mark it as important", "trash": "move it to Trash", "stop": "skip the rules after this one"}[x.Do])
		}
	}
	and := " and "
	if r.Any {
		and = " or "
	}
	return []string{"If " + strings.Join(cs, and), "Then " + strings.Join(as, ", ")}
}

func aiRule(s *Server, c *aiChat, in *struct {
	ID      num
	Name    string
	Any     *bool
	Conds   []app.Cond   `json:"conditions"`
	Actions []app.Action `json:"actions"`
	Enabled *bool
	Now     bool `json:"apply_now"`
}) (*step, error) {
	r := &app.Rule{Enabled: true}
	if in.ID != 0 {
		r = nil
		for _, x := range s.A.Rules() {
			if x.ID == int64(in.ID) {
				r = x
			}
		}
		if r == nil {
			return nil, errors.New("there is no such rule")
		}
	}
	if in.Any != nil {
		r.Any = *in.Any
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	fits := map[string]string{"files": "yes no", "size": "over under"}
	for i, x := range in.Conds {
		ops := fits[x.Field]
		switch x.Field {
		case "files", "size":
		case "from", "to", "subject", "body", "any", "anywhere", "filename", "header":
			ops = "contains lacks words nowords is starts ends regex"
		default:
			return nil, fmt.Errorf("a condition cannot look at %q", x.Field)
		}
		ok := false
		for _, v := range strings.Fields(ops) {
			ok = ok || v == x.Op
		}
		if !ok {
			return nil, fmt.Errorf("for %s use one of: %s", x.Field, ops)
		}
		if n, err := strconv.ParseFloat(strings.TrimSpace(x.Value), 64); x.Field == "size" && (err != nil || n < 0) {
			return nil, errors.New("give the size as a number of MB")
		}
		in.Conds[i].Value = strings.TrimSpace(x.Value)
	}
	if len(in.Conds) > 0 {
		r.Conds = in.Conds
	}
	for i, x := range in.Actions {
		switch x.Do {
		case "move":
			id, _, err := s.folderNamed(x.Value)
			if err != nil {
				return nil, err
			}
			if id == store.Outbox || id == store.Snoozed || id == store.Drafts {
				return nil, errors.New("a rule cannot move mail there")
			}
			in.Actions[i].Value = strconv.FormatInt(id, 10)
		case "label", "forward":
		case "read", "star", "important", "trash", "stop":
			in.Actions[i].Value = ""
		default:
			return nil, fmt.Errorf("a rule cannot do %q", x.Do)
		}
	}
	if len(in.Actions) > 0 {
		r.Actions = in.Actions
	}
	if in.Name = strings.TrimSpace(in.Name); in.Name != "" {
		r.Name = in.Name
	}
	if err := checkRule(r); err != nil {
		return nil, err
	}
	st := &step{write: true, ask: "Rules work by themselves on all new mail."}
	st.Lines = s.ruleLines(r)
	if r.Name == "" {
		r.Name = clipText(strings.TrimPrefix(st.Lines[0], "If "), 60)
	}
	if st.Text, st.OK = "Create the rule “"+r.Name+"”", "Create rule"; r.ID != 0 {
		st.Text, st.OK = "Change the rule “"+r.Name+"”", "Save rule"
	}
	if !r.Enabled {
		st.Lines = append(st.Lines, "The rule is switched off")
	}
	if in.Now {
		st.Lines = append(st.Lines, "It is also used now on the mail already here")
	}
	for _, x := range r.Actions {
		if x.Do == "forward" {
			st.Danger, st.ask = true, "Matching mail will be sent on to "+x.Value+" automatically, without asking you each time."
		}
	}
	st.Hash = "#/settings/rules"
	st.run = func() error {
		if _, err := s.api(s.rule, o{"do": "save", "rule": r}); err != nil {
			return err
		}
		s.A.Event("folders", nil)
		st.out = "The rule is saved and works on new mail."
		if in.Now {
			n, err := s.A.RunRule(r, 0)
			if err != nil {
				return err
			}
			st.out += fmt.Sprintf(" It matched %s already here.", count(n, "message"))
			st.Lines[len(st.Lines)-1] = "Used on " + count(n, "message") + " already here"
		}
		return nil
	}
	return st, nil
}

func aiDropRule(s *Server, c *aiChat, in *struct{ ID num }) (*step, error) {
	for _, r := range s.A.Rules() {
		if r.ID == int64(in.ID) {
			st := &step{write: true, ask: "It stops working on new mail.", card: card{Text: "Delete the rule “" + r.Name + "”", Lines: s.ruleLines(r), OK: "Delete", Danger: true}}
			st.run = func() error {
				_, err := s.api(s.rule, o{"do": "delete", "rule": r})
				s.A.Event("folders", nil)
				st.out = "The rule is deleted."
				return err
			}
			return st, nil
		}
	}
	return nil, errors.New("there is no such rule")
}

type favourite struct {
	Name string `json:"name"`
	Q    string `json:"q"`
}

type uiSettings struct {
	Undo     *int        `json:"undo"`
	Searches []favourite `json:"searches"`
}

// ui reads the settings of the web page that matter here.
func (s *Server) ui() (u uiSettings) {
	json.Unmarshal([]byte(s.S.Setting("ui")), &u)
	return
}

func (s *Server) setSearches(l []favourite) error {
	all := map[string]any{}
	json.Unmarshal([]byte(s.S.Setting("ui")), &all)
	all["searches"] = l
	b, _ := json.Marshal(all)
	defer s.A.Event("folders", nil)
	return s.S.SetSetting("ui", string(b))
}

func aiPin(s *Server, c *aiChat, in *struct{ Name, Query string }) (*step, error) {
	in.Name, in.Query = strings.TrimSpace(in.Name), strings.TrimSpace(in.Query)
	if err := s.S.Check(in.Query); err != nil {
		return nil, err
	}
	if in.Name == "" {
		in.Name = in.Query
	}
	st := &step{write: true, card: card{Text: "Pin the search “" + in.Name + "”", Lines: []string{in.Query}, Hash: searchHash(in.Query)}, out: "It is in the menu under Favourites."}
	st.run = func() error {
		was := s.ui().Searches
		l := []favourite{}
		for _, f := range was {
			if f.Q != in.Query {
				l = append(l, f)
			}
		}
		st.undo = func() error {
			l := []favourite{}
			for _, f := range s.ui().Searches {
				if f.Q != in.Query {
					l = append(l, f)
				}
			}
			return s.setSearches(l)
		}
		return s.setSearches(append(l, favourite{in.Name, in.Query}))
	}
	return st, nil
}

// ---- writing ----

// people reads addresses like Ann Lee <ann@example.com>.
func people(l strs, typ string) ([]store.Person, error) {
	var out []store.Person
	for _, v := range l {
		if strings.TrimSpace(v) == "" {
			continue
		}
		as, err := mail.ParseAddressList(strings.ReplaceAll(v, ";", ","))
		if err != nil {
			return nil, fmt.Errorf("%q is not an e-mail address; look it up with find_contacts", v)
		}
		for _, a := range as {
			out = append(out, store.Person{Name: a.Name, Email: a.Address, Type: typ})
		}
	}
	return out, nil
}

// startOf prepares an empty answer or forward, as the web page would.
func (s *Server) startOf(id int64, kind string) (*app.Compose, error) {
	kind = map[string]string{"": "reply", "reply": "reply", "reply_all": "all", "forward": "forward"}[kind]
	if kind == "" {
		return nil, errors.New("kind is reply, reply_all or forward")
	}
	r, err := http.NewRequest("GET", fmt.Sprintf("/?kind=%s&id=%d", kind, id), nil)
	if err != nil {
		return nil, err
	}
	v, err := s.compose(nil, r)
	if err != nil {
		return nil, err
	}
	return v.(*app.Compose), nil
}

// body puts a text above the signature and the quoted message.
func (s *Server) body(c *app.Compose, text string) (string, error) {
	sig, own := "", aiHTML(text)
	if a := s.A.Account(c.Account); a != nil && a.Signature != "" {
		sig = `<div class="mr-sig"><br>` + a.Signature + `</div>`
	}
	if c.ReplyTo == 0 {
		return own + "<div><br></div>" + sig, nil
	}
	kind := "reply"
	if c.Forward {
		kind = "forward"
	}
	q, err := s.startOf(c.ReplyTo, kind)
	if err != nil { // the message it answers is gone
		return own + "<div><br></div>" + sig, nil
	}
	return own + "<div><br></div>" + sig + strings.TrimPrefix(q.HTML, "<div><br></div>"), nil
}

func (s *Server) mailCard(c *app.Compose) *aiMail {
	m := &aiMail{ID: c.Draft, To: c.To, Subject: c.Subject, Text: part(mimex.Text(c.HTML), 0, 20000)}
	if a := s.A.Account(c.Account); a != nil {
		m.From = a.Email
	}
	for _, f := range c.Files {
		m.Files = append(m.Files, f.Name)
	}
	for _, p := range c.To {
		var n int
		if s.S.QueryRow(`SELECT sent FROM contacts WHERE email=?`, p.Email).Scan(&n); n == 0 {
			m.New = append(m.New, p.Email)
		}
	}
	return m
}

func aiDraft(s *Server, c *aiChat, in *struct {
	Draft         string
	ReplyTo       string `json:"reply_to"`
	Kind          string
	To, Cc, Bcc   *strs
	Subject, Body *string
	From          string
	High          *bool `json:"high_importance"`
	Attach        []struct{ ID, Name string }
}) (*step, error) {
	accounts := s.A.Accounts()
	if len(accounts) == 0 {
		return nil, errors.New("the user has to add an e-mail account first, in Settings, Accounts")
	}
	m := &app.Compose{Account: accounts[0].ID, To: []store.Person{}, Files: []store.File{}}
	st := &step{write: true, card: card{Text: "Write a draft"}}
	switch {
	case in.Draft != "":
		id, err := c.id(in.Draft)
		if err != nil {
			return nil, err
		}
		if m, err = s.A.OpenDraft(id, s.Base); err != nil {
			return nil, fmt.Errorf("%s is not a draft any more", in.Draft)
		}
		st.Text = "Change the draft"
	case in.ReplyTo != "":
		id, _, err := s.msgIn(c, in.ReplyTo)
		if err != nil {
			return nil, err
		}
		if m, err = s.startOf(id, in.Kind); err != nil {
			return nil, err
		}
	}
	if s.A.Account(m.Account) == nil {
		m.Account = accounts[0].ID
	}
	if in.From != "" {
		ok := false
		for _, a := range accounts {
			if strings.EqualFold(a.Email, strings.TrimSpace(in.From)) {
				m.Account, ok = a.ID, true
			}
		}
		if !ok {
			return nil, errors.New("from has to be one of the user's own addresses")
		}
	}
	for _, x := range []struct {
		typ string
		l   *strs
	}{{"to", in.To}, {"cc", in.Cc}, {"bcc", in.Bcc}} {
		if x.l == nil {
			continue
		}
		l, err := people(*x.l, x.typ)
		if err != nil {
			return nil, err
		}
		keep := []store.Person{}
		for _, p := range m.To {
			if p.Type != x.typ {
				keep = append(keep, p)
			}
		}
		m.To = append(keep, l...)
	}
	if in.Subject != nil && (*in.Subject != "" || in.ReplyTo == "") {
		m.Subject = strings.TrimSpace(*in.Subject)
	}
	if in.High != nil {
		m.Important = *in.High
	}
	if in.Body != nil || in.Draft == "" {
		text := ""
		if in.Body != nil {
			text = *in.Body
		}
		var err error
		if m.HTML, err = s.body(m, text); err != nil {
			return nil, err
		}
	}
	for _, x := range in.Attach {
		_, from, err := s.msgIn(c, x.ID)
		if err != nil {
			return nil, err
		}
		f, err := fileOf(from, x.Name)
		if err != nil {
			return nil, err
		}
		f.ID = 0
		m.Files = append(m.Files, f)
	}
	st.Mail = s.mailCard(m)
	st.run = func() error {
		if in.Draft != "" {
			if old, err := s.A.OpenDraft(m.Draft, s.Base); err == nil {
				st.undo = func() error {
					if _, err := s.A.OpenDraft(old.Draft, s.Base); err != nil {
						return errors.New("the draft is no longer there")
					}
					_, err := s.A.SaveDraft(old)
					return err
				}
			}
		}
		id, err := s.A.SaveDraft(m)
		if err != nil {
			return err
		}
		if st.Text = "Draft saved"; in.Draft != "" {
			st.Text = "Draft changed"
		}
		m.Draft, st.Mail.ID = id, id
		st.out = "Saved in Drafts as " + c.ref(id) + ". It has not been sent."
		if len(m.To) == 0 {
			st.out += " It has no recipient yet."
		}
		return nil
	}
	return st, nil
}

// aiSend is the only way from the assistant to the outbox, and it always asks.
func aiSend(s *Server, c *aiChat, in *struct {
	Draft, At string
	Days      num `json:"remind_days"`
}) (*step, error) {
	id, err := c.id(in.Draft)
	if err != nil {
		return nil, err
	}
	m, err := s.A.OpenDraft(id, s.Base)
	if err != nil {
		return nil, fmt.Errorf("%s is not a draft; store the message with save_draft first", in.Draft)
	}
	if len(m.To) == 0 {
		return nil, errors.New("the draft has no recipient")
	}
	for _, p := range m.To {
		if _, err := mail.ParseAddress(p.Email); err != nil {
			return nil, fmt.Errorf("%q is not a valid e-mail address", p.Email)
		}
	}
	if s.A.Account(m.Account) == nil {
		return nil, errors.New("the draft has no account to send from; set from with save_draft")
	}
	if in.Days < 0 || in.Days > 365 {
		return nil, errors.New("remind_days is between 1 and 365")
	}
	st := &step{write: true, ask: "Nothing is sent until you press Send."}
	st.Text, st.OK, st.Mail = "Send this message?", "Send", s.mailCard(m)
	var at time.Time
	if in.At != "" {
		if at, err = s.later(in.At); err != nil {
			return nil, err
		}
		st.Text, st.OK = "Send this message on "+s.nice(at.Unix())+"?", "Schedule"
	}
	if in.Days > 0 {
		st.Lines = append(st.Lines, "You will be reminded if nobody answers in "+count(int(in.Days), "day"))
	}
	shown, _ := json.Marshal(m)
	st.run = func() error {
		now, err := s.A.OpenDraft(id, s.Base)
		if err != nil {
			return errors.New("the draft is no longer there, so nothing was sent")
		}
		if b, _ := json.Marshal(now); !bytes.Equal(b, shown) {
			return errors.New("the draft has changed since it was shown here, so nothing was sent; ask again to see the new version")
		}
		now.Remind = int64(in.Days) * 86400
		if !at.IsZero() {
			st.Sent, err = s.A.SendLater(now, at)
			st.Text, st.out = "Will be sent on "+s.nice(at.Unix()), "The user agreed. The message is in the Outbox and leaves at that time."
		} else {
			wait := 10
			if u := s.ui().Undo; u != nil {
				wait = min(max(*u, 0), 60)
			}
			st.Sent, err = s.A.Send(now, time.Duration(wait)*time.Second)
			var to []string
			for _, p := range now.To {
				to = append(to, p.Email)
			}
			st.Text, st.out = "Being sent to "+strings.Join(to, ", "), "The user agreed and the message is on its way."
		}
		if err != nil {
			st.Sent, st.Text = 0, "Not sent"
		}
		return err
	}
	return st, nil
}

func aiUnsend(s *Server, c *aiChat, in *struct{ ID string }) (*step, error) {
	id, m, err := s.msgIn(c, in.ID)
	if err != nil {
		return nil, err
	}
	if m.Folder != store.Outbox {
		return nil, errors.New("this message is not in the Outbox")
	}
	st := &step{write: true, card: card{Text: "Stop sending “" + subject(m.Subject) + "”"}}
	st.run = func() error {
		x, err := s.A.Unsend(id)
		if err != nil {
			return err
		}
		n, err := s.A.SaveDraft(x)
		if err != nil {
			return err
		}
		st.out, st.Hash = "It will not be sent and is in Drafts as "+c.ref(n)+".", "#/f/2"
		return nil
	}
	return st, nil
}

// ---- planning ----

func (s *Server) span(x app.Slot) string {
	if x.AllDay {
		a, b := time.Unix(x.Start, 0).UTC(), time.Unix(x.End-1, 0).UTC()
		if a.YearDay() == b.YearDay() && a.Year() == b.Year() {
			return a.Format("Mon 2006-01-02") + " all day"
		}
		return a.Format("Mon 2006-01-02") + " to " + b.Format("Mon 2006-01-02") + " all day"
	}
	z := s.A.Zone()
	a, b := time.Unix(x.Start, 0).In(z), time.Unix(x.End, 0).In(z)
	if a.Format("2006-01-02") == b.Format("2006-01-02") {
		return a.Format("Mon 2006-01-02 15:04") + "-" + b.Format("15:04")
	}
	return a.Format("Mon 2006-01-02 15:04") + " to " + b.Format("Mon 2006-01-02 15:04")
}

func aiEvents(s *Server, c *aiChat, in *struct{ From, To, Query string }) (*step, error) {
	var l []app.Slot
	var err error
	title := fmt.Sprintf("Searched the calendar for %q", in.Query)
	if in.Query != "" {
		l, err = s.A.FindEvents(in.Query)
	} else {
		day := func(v string, end bool) (time.Time, error) {
			if t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(v), s.A.Zone()); err == nil {
				if end {
					t = t.AddDate(0, 0, 1)
				}
				return t, nil
			}
			return s.moment(v)
		}
		a, b := s.A.Now(), time.Time{}
		if in.From != "" {
			if a, err = day(in.From, false); err != nil {
				return nil, err
			}
		}
		if b = a.AddDate(0, 0, 7); in.To != "" {
			if b, err = day(in.To, true); err != nil {
				return nil, err
			}
		}
		if !b.After(a) || b.Sub(a) > 800*24*time.Hour {
			return nil, errors.New("choose a period of up to two years")
		}
		title = "Looked at the calendar"
		l, err = s.A.Slots(a.Unix(), b.Unix())
	}
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, x := range l[:min(len(l), 100)] {
		fmt.Fprintf(&b, "id %d | %s | %s", x.ID, s.span(x), x.Title)
		if x.Where != "" {
			b.WriteString(" | at " + x.Where)
		}
		if x.Repeats {
			fmt.Fprintf(&b, " | repeats, at=%d", x.At)
		}
		if x.Guests > 0 {
			b.WriteString(" | " + count(x.Guests, "guest"))
		}
		if x.Mine != "" {
			b.WriteString(" | invitation, my answer: " + x.Mine)
		}
		if x.Busy == "free" {
			b.WriteString(" | free")
		}
		b.WriteString("\n")
	}
	out := "Nothing in the calendar."
	if len(l) > 0 {
		out = fence(b.String())
	}
	return did(title, out), nil
}

func aiEvent(s *Server, c *aiChat, in *struct {
	ID           num
	Title        *string
	Start, End   string
	AllDay       *bool `json:"all_day"`
	Where, Notes *string
	Guests       *strs
	Repeat       *string
	Remind       *num `json:"remind_minutes"`
	Occurrence   num
}) (*step, error) {
	st := &step{write: true}
	z := s.A.Zone()
	e := &cal.Event{Busy: "busy", Remind: 15, Zone: z.String()}
	ed := app.Edit{Scope: "all"}
	if in.ID != 0 {
		old := s.A.CalEvent(int64(in.ID))
		if old == nil {
			return nil, errors.New("there is no such event")
		}
		if old.Mine != "" {
			return nil, errors.New("this is somebody else's meeting; only its organizer can change it")
		}
		e = old
		if in.Occurrence != 0 && old.Rule != "" {
			l := old.Between(int64(in.Occurrence)-86400, int64(in.Occurrence)+86400*2, 100)
			ok := false
			for _, x := range l {
				if x.At == int64(in.Occurrence) {
					e.Start, e.End, ok = x.Start, x.End, true
				}
			}
			if !ok {
				return nil, errors.New("the event does not take place then; take at from list_events")
			}
			ed = app.Edit{Scope: "one", At: int64(in.Occurrence)}
		}
	} else if in.Start == "" {
		return nil, errors.New("give the start")
	}
	if in.Title != nil {
		e.Title = strings.TrimSpace(*in.Title)
	}
	if in.Where != nil {
		e.Where = *in.Where
	}
	if in.Notes != nil {
		e.Notes = *in.Notes
	}
	if in.Repeat != nil {
		e.Rule = strings.TrimPrefix(strings.TrimSpace(*in.Repeat), "RRULE:")
		if err := cal.CheckRule(e.Rule); err != nil {
			return nil, err
		}
	}
	if in.Remind != nil {
		e.Remind = int(*in.Remind)
	}
	was := e.AllDay
	if in.AllDay != nil {
		e.AllDay = *in.AllDay
	}
	if e.AllDay != was && in.ID != 0 && in.Start == "" {
		return nil, errors.New("give start and end too")
	}
	if in.Start != "" || in.End != "" {
		length := e.End - e.Start
		if e.AllDay {
			day := func(v string) (int64, error) {
				t, err := time.Parse("2006-01-02", clipText(strings.TrimSpace(v), 10))
				if err != nil {
					err = fmt.Errorf("%q is not a day like 2026-01-31", v)
				}
				return t.Unix(), err
			}
			var err error
			if in.Start != "" {
				if e.Start, err = day(in.Start); err != nil {
					return nil, err
				}
				e.End = e.Start + max(length, 86400)
				if in.ID == 0 || !was {
					e.End = e.Start + 86400
				}
			}
			if in.End != "" {
				if e.End, err = day(in.End); err != nil {
					return nil, err
				}
				e.End += 86400
			}
		} else {
			if in.Start != "" {
				t, err := s.moment(in.Start)
				if err != nil {
					return nil, err
				}
				if e.Start = t.Unix(); length <= 0 || was {
					length = 3600
				}
				e.End = e.Start + length
			}
			if in.End != "" {
				t, err := s.moment(in.End)
				if err != nil {
					return nil, err
				}
				e.End = t.Unix()
			}
		}
	}
	if e.End < e.Start {
		return nil, errors.New("the end is before the start")
	}
	if in.Guests != nil {
		l, err := people(*in.Guests, "to")
		if err != nil {
			return nil, err
		}
		had := e.Guests
		e.Guests = nil
		for _, p := range l {
			e.Guests = append(e.Guests, cal.Guest{Name: p.Name, Email: p.Email})
		}
		if len(l) == 0 && len(had) > 0 {
			return nil, errors.New("to take all guests off, delete the event and make a new one")
		}
	}
	st.Text = "Add to the calendar: " + e.Title
	if in.ID != 0 {
		st.Text = "Change in the calendar: " + e.Title
	}
	st.Lines = []string{s.span(app.Slot{Start: e.Start, End: e.End, AllDay: e.AllDay})}
	if e.Where != "" {
		st.Lines = append(st.Lines, e.Where)
	}
	if e.Rule != "" && ed.Scope == "all" {
		st.Lines = append(st.Lines, "Repeats ("+e.Rule+")")
	}
	if len(e.Guests) > 0 {
		var l []string
		for _, g := range e.Guests {
			l = append(l, g.Email)
		}
		ed.Tell = true
		st.Lines = append(st.Lines, "Guests: "+strings.Join(l, ", "))
		if e.Notes != "" {
			st.Lines = append(st.Lines, "Notes: "+e.Notes)
		}
		st.ask, st.OK = "The guests get an invitation by e-mail.", "Save and invite"
	}
	st.Hash = "#/calendar"
	st.run = func() error {
		x, err := s.A.SaveEvent(e, ed)
		if err != nil {
			return err
		}
		st.out = fmt.Sprintf("Saved as event %d.", x.ID)
		if in.ID == 0 && !ed.Tell {
			st.undo = func() error { return s.A.DeleteEvent(x.ID, app.Edit{Scope: "all"}) }
		}
		return nil
	}
	return st, nil
}

func aiDropEvent(s *Server, c *aiChat, in *struct{ ID, Occurrence num }) (*step, error) {
	e := s.A.CalEvent(int64(in.ID))
	if e == nil {
		return nil, errors.New("there is no such event")
	}
	st := &step{write: true, card: card{Text: "Delete from the calendar: " + e.Title, OK: "Delete", Danger: true}, ask: "This cannot be undone."}
	ed := app.Edit{Scope: "all"}
	start, end := e.Start, e.End
	if e.Rule != "" {
		if in.Occurrence != 0 {
			ed = app.Edit{Scope: "one", At: int64(in.Occurrence)}
			start, end = ed.At, ed.At+e.End-e.Start
			st.ask = "Only this date is removed. This cannot be undone."
		} else {
			st.ask = "All dates of this repeating event are removed. This cannot be undone."
		}
	}
	st.Lines = []string{s.span(app.Slot{Start: start, End: end, AllDay: e.AllDay})}
	if e.Mine == "" && len(e.Guests) > 0 {
		ed.Tell = true
		st.ask += " The guests are told by e-mail."
	}
	st.run = func() error { st.out = "Deleted."; return s.A.DeleteEvent(e.ID, ed) }
	return st, nil
}

func aiInvite(s *Server, c *aiChat, in *struct{ ID, Answer, Note string }) (*step, error) {
	id, m, err := s.msgIn(c, in.ID)
	if err != nil {
		return nil, err
	}
	v := s.A.InviteIn(m)
	if v == nil || v.Event == nil {
		return nil, errors.New("this message has no invitation")
	}
	word := map[string]string{"accepted": "Accept", "tentative": "Answer maybe to", "declined": "Decline"}[in.Answer]
	if word == "" {
		return nil, errors.New("the answer is accepted, tentative or declined")
	}
	st := &step{write: true, ask: "The organizer gets your answer by e-mail.", card: card{Text: word + ": " + v.Event.Title, OK: "Send answer", Hash: fmt.Sprintf("#/m/%d", id)}}
	st.Lines = []string{s.span(app.Slot{Start: v.Event.Start, End: v.Event.End, AllDay: v.Event.AllDay})}
	if o := v.Event.Organizer; o != nil {
		st.Lines = append(st.Lines, "Organizer: "+o.Email)
	}
	if in.Note != "" {
		st.Lines = append(st.Lines, "Your note: "+in.Note)
	}
	st.run = func() error {
		st.out = "The answer is on its way."
		return s.A.Answer(id, 0, in.Answer, in.Note, false)
	}
	return st, nil
}

func aiTasks(s *Server, c *aiChat, in *struct{ Finished bool }) (*step, error) {
	l, err := s.A.Tasks(in.Finished)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	for _, t := range l[:min(len(l), 200)] {
		fmt.Fprintf(&b, "id %d | %s", t.ID, t.Title)
		if t.Due != "" {
			b.WriteString(" | due " + t.Due)
		}
		if t.High {
			b.WriteString(" | important")
		}
		if t.Mail != 0 {
			b.WriteString(" | about " + c.ref(t.Mail))
		}
		if t.Notes != "" {
			b.WriteString(" | " + clipText(strings.ReplaceAll(t.Notes, "\n", " "), 200))
		}
		b.WriteString("\n")
	}
	if len(l) == 0 {
		b.WriteString("No tasks.")
	}
	return did("Looked at the tasks", fence(b.String())), nil
}

func aiTask(s *Server, c *aiChat, in *struct {
	ID         num
	Title, Due *string
	Notes      *string
	High       *bool
	Remind     string
	Repeat     *string
	Mail       string
	Finished   *bool
	Delete     bool
}) (*step, error) {
	t := &app.Task{}
	if in.ID != 0 {
		for _, done := range []bool{false, true} {
			l, err := s.A.Tasks(done)
			if err != nil {
				return nil, err
			}
			for _, x := range l {
				if x.ID == int64(in.ID) {
					t = x
				}
			}
		}
		if t.ID == 0 {
			return nil, errors.New("there is no such task")
		}
	}
	old := *t
	st := &step{write: true, card: card{Hash: "#/tasks"}}
	if in.Delete {
		if t.ID == 0 {
			return nil, errors.New("give the id of the task")
		}
		st.Text, st.ask, st.OK, st.Danger = "Delete the task “"+t.Title+"”", "This cannot be undone.", "Delete", true
		st.run = func() error { st.out = "Deleted."; return s.A.DeleteTask(t.ID) }
		return st, nil
	}
	if in.Title != nil {
		t.Title = strings.TrimSpace(*in.Title)
	}
	if t.Title == "" {
		return nil, errors.New("give the task a title")
	}
	if in.Due != nil {
		t.Due = strings.TrimSpace(*in.Due)
	}
	if in.Notes != nil {
		t.Notes = *in.Notes
	}
	if in.High != nil {
		t.High = *in.High
	}
	if in.Repeat != nil {
		t.Rule = strings.TrimPrefix(strings.TrimSpace(*in.Repeat), "RRULE:")
	}
	if in.Remind != "" {
		x, err := s.later(in.Remind)
		if err != nil {
			return nil, err
		}
		t.Remind = x.Unix()
	}
	if in.Mail != "" {
		id, _, err := s.msgIn(c, in.Mail)
		if err != nil {
			return nil, err
		}
		t.Mail = id
	}
	st.Text = "Add the task “" + t.Title + "”"
	if t.ID != 0 {
		st.Text = "Change the task “" + t.Title + "”"
	}
	if in.Finished != nil {
		if t.Done = 0; *in.Finished {
			t.Done, st.Text = s.A.Now().Unix(), "Finish the task “"+t.Title+"”"
		}
	}
	if t.Due != "" {
		st.Lines = append(st.Lines, "Due "+t.Due)
	}
	if t.Remind > s.A.Now().Unix() {
		st.Lines = append(st.Lines, "Reminder on "+s.nice(t.Remind))
	}
	st.run = func() error {
		if err := s.A.SaveTask(t); err != nil {
			return err
		}
		st.out = fmt.Sprintf("Saved as task %d.", t.ID)
		st.undo = func() error {
			if old.ID == 0 {
				return s.A.DeleteTask(t.ID)
			}
			x := old
			return s.A.SaveTask(&x)
		}
		return nil
	}
	return st, nil
}

func aiAway(s *Server, c *aiChat, in *struct {
	On      bool
	First   string `json:"first_day"`
	Last    string `json:"last_day"`
	Subject string
	Text    string
	Known   *bool `json:"only_known"`
}) (*step, error) {
	w := s.A.Away()
	st := &step{write: true, card: card{Text: "Turn off the out-of-office reply", OK: "Turn off", Hash: "#/settings/away"}, ask: "This changes what others get as an answer."}
	w.On = in.On
	if in.On {
		z, now := s.A.Zone(), s.A.Now()
		day := func(v string) (time.Time, error) {
			t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(v), z)
			if err != nil {
				err = fmt.Errorf("%q is not a day like 2026-01-31", v)
			}
			return t, err
		}
		w.From, w.To = now.Unix(), 0
		first, last := "today", "until you turn it off"
		if in.First != "" {
			t, err := day(in.First)
			if err != nil {
				return nil, err
			}
			if t.After(now) { // starting today means now, so that older mail gets no late answer
				w.From, first = t.Unix(), t.Format("Mon 2 Jan 2006")
			}
		}
		if in.Last != "" {
			t, err := day(in.Last)
			if err != nil {
				return nil, err
			}
			w.To, last = t.AddDate(0, 0, 1).Unix(), "to "+t.Format("Mon 2 Jan 2006")
		}
		if strings.TrimSpace(in.Text) != "" {
			w.HTML = aiHTML(in.Text)
		}
		if in.Subject != "" {
			w.Subject = in.Subject
		}
		if in.Known != nil {
			w.Known = *in.Known
		}
		text := strings.TrimSpace(mimex.Text(w.HTML))
		if text == "" {
			return nil, errors.New("give the text of the reply")
		}
		who := "Everyone who writes to you gets it, at most once a week"
		if w.Known {
			who = "Only people you have written to get it, at most once a week"
		}
		st.Text, st.OK = "Turn on the out-of-office reply", "Turn on"
		st.ask = "Others get this automatically, without asking you each time."
		st.Lines = []string{"From " + first + " " + last, who}
		if w.Subject != "" {
			st.Lines = append(st.Lines, "Subject: "+w.Subject)
		}
		st.Lines = append(st.Lines, text)
	}
	st.run = func() error { st.out = "Done."; return s.A.SetAway(w) }
	return st, nil
}

func aiTemplate(s *Server, c *aiChat, in *struct{ Name, Subject, Text string }) (*step, error) {
	if strings.TrimSpace(in.Text) == "" {
		return nil, errors.New("give the text")
	}
	st := &step{write: true, card: card{Text: "Save the template “" + in.Name + "”", Lines: []string{clipText(in.Text, 1000)}, Hash: "#/settings/templates"}}
	st.run = func() error {
		t := &app.Template{Name: in.Name, Subject: in.Subject, HTML: aiHTML(in.Text)}
		if _, err := s.A.SaveTemplate(t, false); err != nil {
			return err
		}
		st.out = "Saved."
		st.undo = func() error {
			_, err := s.A.SaveTemplate(&app.Template{ID: t.ID}, true)
			s.A.Event("folders", nil)
			return err
		}
		s.A.Event("folders", nil)
		return nil
	}
	return st, nil
}

func aiSync(s *Server, c *aiChat, _ *struct{}) (*step, error) {
	st := did("Check for new mail", "Started. New mail appears in the Inbox in a moment.")
	st.run = func() error { _, err := s.api(s.account, o{"do": "sync", "account": o{}}); return err }
	return st, nil
}

func aiExport(s *Server, c *aiChat, in *struct{ Query string }) (*step, error) {
	if err := s.S.Check(in.Query); err != nil {
		return nil, err
	}
	ids, err := s.S.IDs(s.S.Parse(in.Query))
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, errors.New("no message matches")
	}
	st := &step{write: true, card: card{Text: "Export " + count(len(ids), "message") + " to an Outlook file", Hash: "#/settings/import"}}
	st.run = func() error {
		st.out = "The export runs in the background. The file will be in Settings, Import and export."
		v, err := s.api(s.export, o{"all": true, "q": in.Query})
		if err == nil {
			s.A.Event("export", v)
		}
		return err
	}
	return st, nil
}

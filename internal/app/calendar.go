package app

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"mailroom/internal/cal"
	"mailroom/internal/pst"
	"mailroom/internal/store"
)

// Task is something to do.
type Task struct {
	ID     int64    `json:"id"`
	UID    string   `json:"uid"`
	Title  string   `json:"title"`
	Notes  string   `json:"notes"`
	Due    string   `json:"due"` // 2026-01-31, or empty
	Done   int64    `json:"done"`
	High   bool     `json:"high"`
	Remind int64    `json:"remind,omitempty"`
	Rule   string   `json:"rule,omitempty"` // finishing it moves it to the next date
	Labels []string `json:"labels,omitempty"`
	Mail   int64    `json:"mail,omitempty"` // the message it came from
}

// Zone is the time zone of the user, as their browser told us.
func (a *App) Zone() *time.Location {
	if z := a.S.Setting("zone"); z != "" {
		return cal.Load(z)
	}
	return time.Local
}

func (a *App) SetZone(z string) {
	if z != "" && z != a.S.Setting("zone") && cal.Known(z) {
		a.S.SetSetting("zone", z)
	}
}

func newUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b) + "@mailroom"
}

type getter interface {
	QueryRow(string, ...any) *sql.Row
}

func eventByUID(db getter, uid string) *cal.Event {
	return scanEvent(db.QueryRow(`SELECT id,data FROM events WHERE uid=?`, uid))
}

func (a *App) CalEvent(id int64) *cal.Event { return eventByID(a.S, id) }

func eventByID(db getter, id int64) *cal.Event {
	return scanEvent(db.QueryRow(`SELECT id,data FROM events WHERE id=?`, id))
}

func scanEvent(r *sql.Row) *cal.Event {
	e := &cal.Event{}
	var id int64
	var d string
	if r.Scan(&id, &d) != nil || json.Unmarshal([]byte(d), e) != nil {
		return nil
	}
	e.ID = id
	return e
}

// putEvent stores an event under its UID.
func putEvent(tx *sql.Tx, e *cal.Event) error {
	if e.UID == "" {
		e.UID = newUID()
	}
	d, _ := json.Marshal(e)
	return tx.QueryRow(`INSERT INTO events(uid,first,last,data) VALUES(?,?,?,?) ON CONFLICT(uid) DO UPDATE SET first=excluded.first,last=excluded.last,data=excluded.data RETURNING id`,
		e.UID, e.First(), e.Last(), string(d)).Scan(&e.ID)
}

// events runs fn for everything that may happen in a period.
func (a *App) events(from, to int64, fn func(*cal.Event)) error {
	rs, err := a.S.Query(`SELECT id,data FROM events WHERE first<? AND last>=?`, to, from)
	if err != nil {
		return err
	}
	defer rs.Close()
	for rs.Next() {
		var id int64
		var d string
		rs.Scan(&id, &d)
		e := &cal.Event{}
		if json.Unmarshal([]byte(d), e) == nil {
			e.ID = id
			fn(e)
		}
	}
	return rs.Err()
}

// Slot is an occurrence as the calendar page draws it.
type Slot struct {
	ID        int64    `json:"id"`
	At        int64    `json:"at"`
	Start     int64    `json:"start"`
	End       int64    `json:"end"`
	Title     string   `json:"title"`
	Where     string   `json:"where,omitempty"`
	AllDay    bool     `json:"allDay,omitempty"`
	Busy      string   `json:"busy"`
	Mine      string   `json:"mine,omitempty"`
	Repeats   bool     `json:"repeats,omitempty"`
	Private   bool     `json:"private,omitempty"`
	Cancelled bool     `json:"cancelled,omitempty"`
	Guests    int      `json:"guests,omitempty"`
	Labels    []string `json:"labels,omitempty"`
}

func slot(e *cal.Event, o cal.Occurrence) Slot {
	s := Slot{ID: e.ID, At: o.At, Start: o.Start, End: o.End, Title: e.Title, Where: e.Where, AllDay: e.AllDay, Busy: e.Busy, Mine: e.Mine,
		Repeats: e.Rule != "", Private: e.Private, Cancelled: e.Cancelled, Guests: len(e.Guests), Labels: e.Labels}
	if o.Change != nil {
		if o.Title != "" {
			s.Title = o.Title
		}
		if o.Where != "" {
			s.Where = o.Where
		}
	}
	return s
}

// Slots lists what happens in a period, in order. Declined events are left out.
func (a *App) Slots(from, to int64) ([]Slot, error) {
	out := []Slot{}
	err := a.events(from, to, func(e *cal.Event) {
		if e.Mine == "declined" {
			return
		}
		for _, o := range e.Between(from, to, 1000) {
			out = append(out, slot(e, o))
		}
	})
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].End > out[j].End
	})
	return out, err
}

// FindEvents looks for events by words, newest first.
func (a *App) FindEvents(q string) ([]Slot, error) {
	words := strings.Fields(strings.ToLower(q))
	out := []Slot{}
	now := a.Now().Unix()
	err := a.events(0, 1<<41, func(e *cal.Event) {
		text := e.Title + " " + e.Where + " " + e.Notes
		for _, g := range e.Guests {
			text += " " + g.Name + " " + g.Email
		}
		text = strings.ToLower(text)
		for _, w := range words {
			if !strings.Contains(text, w) {
				return
			}
		}
		o := cal.Occurrence{At: e.Start, Start: e.Start, End: e.End}
		if e.Rule != "" { // the next one is the most useful
			if l := e.Between(now, now+366*86400, 1); len(l) > 0 {
				o = l[0]
			}
		}
		out = append(out, slot(e, o))
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Start > out[j].Start })
	return out[:min(len(out), 200)], err
}

var ruleEnd = regexp.MustCompile(`;?(UNTIL|COUNT)=[^;]*`)

// endBefore shortens a repetition so that its last occurrence is before a moment.
func endBefore(e *cal.Event, at int64) {
	t := time.Unix(at-1, 0).UTC()
	e.Rule = ruleEnd.ReplaceAllString(e.Rule, "") + ";UNTIL=" + t.Format("20060102T150405Z")
	keep := e.Changes[:0]
	for _, c := range e.Changes {
		if c.At < at {
			keep = append(keep, c)
		}
	}
	e.Changes = keep
}

// Edit says which part of a repeating event is meant.
type Edit struct {
	Scope string `json:"scope"` // all, one, following
	At    int64  `json:"at"`    // the regular start of the occurrence
	Tell  bool   `json:"tell"`  // let the guests know by mail
}

// SaveEvent creates or changes an event. n holds the wanted state; for one
// occurrence only its times and texts count.
func (a *App) SaveEvent(n *cal.Event, ed Edit) (*cal.Event, error) {
	n.Title = strings.TrimSpace(n.Title)
	if n.Title == "" {
		n.Title = "(no title)"
	}
	if n.End < n.Start || n.AllDay && n.End <= n.Start {
		return nil, errors.New("the end is before the start")
	}
	if n.Start < -2208988800 || n.End > 7258118400 { // 1900 to 2200
		return nil, errors.New("choose a date between 1900 and 2200")
	}
	if n.AllDay && (n.Start%86400 != 0 || n.End%86400 != 0) {
		return nil, errors.New("an all-day event needs whole days")
	}
	if err := cal.CheckRule(n.Rule); err != nil {
		return nil, err
	}
	if n.Remind < -1 || n.Remind > 60*24*60 {
		n.Remind = -1
	}
	var out, old *cal.Event
	err := a.S.Tx(func(tx *sql.Tx) error {
		if n.ID != 0 {
			if old = eventByID(tx, n.ID); old == nil {
				return errors.New("this event has been deleted")
			}
		}
		if old == nil {
			n.UID, n.Skip, n.Changes, n.Seq = newUID(), nil, nil, 0
			out = n
			return putEvent(tx, n)
		}
		// What the form does not show stays.
		n.UID, n.Organizer, n.Mine, n.Seq, n.Labels, n.Stamp, n.Account = old.UID, old.Organizer, old.Mine, old.Seq+1, old.Labels, old.Stamp, old.Account
		if old.Mine != "" { // somebody else's meeting: only my own settings can change
			busy, remind := n.Busy, n.Remind
			*n = *old
			n.Busy, n.Remind = busy, remind
			out = n
			return putEvent(tx, n)
		}
		for i, g := range n.Guests { // keep answers
			n.Guests[i].Status = "needs"
			for _, o := range old.Guests {
				if strings.EqualFold(o.Email, g.Email) && old.Start == n.Start && old.End == n.End {
					n.Guests[i].Status = o.Status
				}
			}
		}
		switch {
		case old.Rule != "" && ed.Scope == "one":
			e := *old
			e.Seq++
			e.Apply(n, ed.At)
			out = &e
		case old.Rule != "" && ed.Scope == "following" && ed.At > old.Start:
			first := *old
			if rest := left(old, ed.At); rest >= 0 && ruleEnd.FindString(n.Rule) == ruleEnd.FindString(old.Rule) {
				n.Rule = ruleEnd.ReplaceAllString(n.Rule, "") + fmt.Sprintf(";COUNT=%d", rest)
			}
			endBefore(&first, ed.At)
			first.Seq++
			if err := putEvent(tx, &first); err != nil {
				return err
			}
			n.ID, n.UID, n.Seq, n.Skip, n.Changes = 0, newUID(), 0, nil, nil
			out = n
		default:
			// The form shows one occurrence; the series keeps its first day.
			n.Skip, n.Changes = old.Skip, old.Changes
			if old.Rule != "" && ed.At != 0 && ed.At != old.Start {
				move, length := n.Start-ed.At, n.End-n.Start
				l := old.Location()
				if d := time.Unix(ed.At, 0).In(l); !old.AllDay && !n.AllDay { // by the clock, so that daylight saving does not shift it
					w := time.Unix(n.Start, 0).In(l)
					days := int(time.Date(w.Year(), w.Month(), w.Day(), 12, 0, 0, 0, time.UTC).Sub(time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, time.UTC)).Hours() / 24)
					s := time.Unix(old.Start, 0).In(l)
					n.Start = time.Date(s.Year(), s.Month(), s.Day()+days, w.Hour(), w.Minute(), 0, 0, l).Unix()
				} else {
					n.Start = old.Start + move
				}
				n.End = n.Start + length
			}
			if n.Rule == "" || n.Rule != old.Rule || n.Start != old.Start || n.AllDay != old.AllDay {
				n.Skip, n.Changes = nil, nil // they name times that are no longer there
			}
			out = n
		}
		return putEvent(tx, out)
	})
	if err != nil {
		return nil, err
	}
	a.calChanged()
	if ed.Tell && out.Mine == "" && len(out.Guests) > 0 {
		only := int64(0)
		if ed.Scope == "one" && old != nil && old.Rule != "" {
			only = ed.At
		}
		if err := a.invite(out, "REQUEST", only, out.Guests); err != nil {
			return out, fmt.Errorf("the event is saved, but the invitations were not sent: %w", err)
		}
		if old != nil && only == 0 {
			var gone []cal.Guest
			for _, g := range old.Guests {
				if !hasGuest(out.Guests, g.Email) {
					gone = append(gone, g)
				}
			}
			if len(gone) > 0 {
				a.invite(out, "CANCEL", 0, gone)
			}
		}
	}
	return out, nil
}

// left counts the occurrences from a moment on, or gives -1 when the rule has no count.
func left(e *cal.Event, at int64) int {
	if !strings.Contains(e.Rule, "COUNT=") {
		return -1
	}
	x := *e
	x.Skip, x.Changes = nil, nil
	return len(x.Between(at, x.Last()+1, 20000))
}

func hasGuest(l []cal.Guest, email string) bool {
	for _, g := range l {
		if strings.EqualFold(g.Email, email) {
			return true
		}
	}
	return false
}

// DeleteEvent removes an event, one occurrence, or all from one on.
func (a *App) DeleteEvent(id int64, ed Edit) error {
	var old, tell *cal.Event
	only := int64(0)
	err := a.S.Tx(func(tx *sql.Tx) error {
		if old = eventByID(tx, id); old == nil {
			return errors.New("this event has been deleted")
		}
		e := *old
		e.Seq++
		tell = &e
		switch {
		case old.Rule != "" && ed.Scope == "one":
			only = ed.At
			keep := e.Changes[:0:0]
			for _, c := range e.Changes {
				if c.At != ed.At {
					keep = append(keep, c)
				}
			}
			e.Changes = keep
			e.Skip = append(append([]int64{}, e.Skip...), ed.At)
			return putEvent(tx, &e)
		case old.Rule != "" && ed.Scope == "following" && ed.At > old.Start:
			endBefore(&e, ed.At)
			return putEvent(tx, &e)
		}
		_, err := tx.Exec(`DELETE FROM events WHERE id=?`, id)
		return err
	})
	if err != nil {
		return err
	}
	a.calChanged()
	if ed.Tell && old.Mine == "" && len(old.Guests) > 0 {
		method := "CANCEL"
		if ed.Scope == "following" && ed.At > old.Start {
			method = "REQUEST"
		}
		return a.invite(tell, method, only, tell.Guests)
	}
	return nil
}

func (a *App) calChanged() {
	a.mu.Lock()
	a.agenda = nil
	a.mu.Unlock()
	a.Event("calendar", nil)
}

// ---- tasks ----

func (a *App) Tasks(done bool) ([]*Task, error) {
	q := `SELECT id,data FROM tasks WHERE done=0`
	if done {
		q = `SELECT id,data FROM tasks WHERE done>0 ORDER BY done DESC LIMIT 200`
	}
	rs, err := a.S.Query(q)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []*Task{}
	for rs.Next() {
		t := &Task{}
		var id int64
		var d string
		rs.Scan(&id, &d)
		json.Unmarshal([]byte(d), t)
		t.ID = id
		out = append(out, t)
	}
	if !done {
		sort.SliceStable(out, func(i, j int) bool {
			x, y := out[i], out[j]
			if (x.Due == "") != (y.Due == "") {
				return x.Due != ""
			}
			if x.Due != y.Due {
				return x.Due < y.Due
			}
			return x.High && !y.High
		})
	}
	return out, rs.Err()
}

func putTask(tx *sql.Tx, t *Task) error {
	if t.UID == "" {
		t.UID = newUID()
	}
	d, _ := json.Marshal(t)
	return tx.QueryRow(`INSERT INTO tasks(uid,due,done,remind,data) VALUES(?,?,?,?,?) ON CONFLICT(uid) DO UPDATE SET due=excluded.due,done=excluded.done,remind=excluded.remind,data=excluded.data RETURNING id`,
		t.UID, t.Due, t.Done, t.Remind, string(d)).Scan(&t.ID)
}

// SaveTask stores a task. Finishing one that repeats moves it to its next date instead.
func (a *App) SaveTask(t *Task) error {
	if t.Title = strings.TrimSpace(t.Title); t.Title == "" {
		return errors.New("give the task a name")
	}
	if t.Due != "" {
		if _, err := time.Parse("2006-01-02", t.Due); err != nil {
			return errors.New("that is not a date")
		}
	}
	if err := cal.CheckRule(t.Rule); err != nil {
		return err
	}
	err := a.S.Tx(func(tx *sql.Tx) error {
		if t.ID != 0 {
			if tx.QueryRow(`SELECT uid FROM tasks WHERE id=?`, t.ID).Scan(&t.UID) != nil {
				return errors.New("this task has been deleted")
			}
		} else {
			t.UID = ""
		}
		if t.Done > 0 && t.Rule != "" && t.Due != "" {
			d, _ := time.Parse("2006-01-02", t.Due)
			today := a.Now().In(a.Zone()).Format("2006-01-02")
			e := cal.Event{Start: d.Unix(), End: d.Unix() + 86400, AllDay: true, Rule: t.Rule}
			for _, o := range e.Between(d.Unix()+86400, d.AddDate(30, 0, 0).Unix(), 5000) {
				if n := time.Unix(o.Start, 0).UTC().Format("2006-01-02"); n > t.Due && n >= today {
					if t.Remind > 0 {
						t.Remind += o.Start - d.Unix()
					}
					t.Due, t.Done = n, 0
					break
				}
			}
		}
		return putTask(tx, t)
	})
	a.Event("calendar", nil)
	return err
}

func (a *App) DeleteTask(id int64) error {
	defer a.Event("calendar", nil)
	return a.S.Exec(`DELETE FROM tasks WHERE id=?`, id)
}

// TasksDue counts open tasks for today or earlier.
func (a *App) TasksDue() (n int) {
	a.S.QueryRow(`SELECT count(*) FROM tasks WHERE done=0 AND due<>'' AND due<=?`, a.Now().In(a.Zone()).Format("2006-01-02")).Scan(&n)
	return
}

// ---- reminders ----

type alarm struct {
	at int64
	Note
}

// alarms lists the reminders of the coming hours. It is worked out now and then
// and whenever the calendar changes.
func (a *App) alarms(from int64) []alarm {
	const ahead = 6 * 3600
	a.mu.Lock()
	l, ok := a.agenda, a.agenda != nil && from < a.agendaTo-3600
	a.mu.Unlock()
	if ok {
		return l
	}
	l = []alarm{}
	z := a.Zone()
	to := from + ahead
	a.events(from-86400, to+61*86400, func(e *cal.Event) {
		if e.Remind < 0 || e.Mine == "declined" || e.Cancelled {
			return
		}
		lead := int64(e.Remind) * 60
		for _, o := range e.Between(from+lead-86400, to+lead+86400, 1000) {
			start := o.Start
			if e.AllDay { // midnight where the user is
				d := time.Unix(start, 0).UTC()
				start = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, z).Unix()
			}
			if t := start - lead; t > from && t <= to {
				s := slot(e, o)
				body := time.Unix(start, 0).In(z).Format("Mon 2 Jan, 15:04")
				if e.AllDay {
					body = time.Unix(start, 0).In(z).Format("Mon 2 Jan, all day")
				}
				if s.Where != "" {
					body += "\n" + s.Where
				}
				l = append(l, alarm{t, Note{Title: s.Title, Body: body, URL: fmt.Sprintf("#/calendar/event/%d/%d", e.ID, o.At), Tag: fmt.Sprintf("e%d-%d", e.ID, o.At)}})
			}
		}
	})
	a.mu.Lock()
	a.agenda, a.agendaTo = l, to
	a.mu.Unlock()
	return l
}

func (a *App) alarmLoop() {
	last := a.Now().Unix()
	fmt.Sscan(a.S.Setting("alarms"), &last)
	for {
		now := a.Now().Unix()
		last = max(last, now-2*3600) // older ones are of no use any more
		a.ring(last, now)
		if now/300 != last/300 {
			a.S.SetSetting("alarms", fmt.Sprint(now))
		}
		last = now
		time.Sleep(10 * time.Second)
	}
}

// ring sends the reminders whose time lies in from (not included) to to.
func (a *App) ring(from, to int64) {
	var notes []Note
	for _, x := range a.alarms(from) {
		if x.at > from && x.at <= to {
			notes = append(notes, x.Note)
		}
	}
	rs, err := a.S.Query(`SELECT id,data FROM tasks WHERE done=0 AND remind>? AND remind<=?`, from, to)
	if err == nil {
		for rs.Next() {
			var id int64
			var d string
			t := Task{}
			rs.Scan(&id, &d)
			json.Unmarshal([]byte(d), &t)
			n := Note{Title: "Task: " + t.Title, URL: "#/tasks", Tag: fmt.Sprintf("t%d", id)}
			if t.Due != "" {
				n.Body = "Due " + t.Due
			}
			notes = append(notes, n)
		}
		rs.Close()
	}
	for _, n := range notes[:min(len(notes), 10)] {
		a.Notify(n)
	}
}

// ---- Outlook ----

var busyNames = []string{"free", "tentative", "busy", "away"}

// zoneOf finds the time zone an Outlook appointment was made in.
func (a *App) zoneOf(e *pst.Event) *time.Location {
	if e.Zone != "" && cal.Known(e.Zone) {
		return cal.Load(e.Zone)
	}
	if e.Bias != nil {
		// Prefer the user's own zone if it has the same offsets.
		if n := cal.ByOffset(-e.Bias.Standard, -e.Bias.Daylight, e.Start.Year()); n != "" {
			own := a.Zone()
			same := true
			for _, m := range []time.Month{1, 7} {
				t := time.Date(e.Start.Year(), m, 1, 12, 0, 0, 0, time.UTC)
				_, x := t.In(own).Zone()
				_, y := t.In(cal.Load(n)).Zone()
				same = same && x == y
			}
			if same {
				return own
			}
			return cal.Load(n)
		}
	}
	return a.Zone()
}

// eventFromPST converts an Outlook appointment.
func (a *App) eventFromPST(m *pst.Message, notes string) *cal.Event {
	p := m.Event
	z := a.zoneOf(p)
	e := &cal.Event{UID: p.UID, Title: strings.TrimSpace(m.Subject), Where: strings.TrimSpace(p.Where), Notes: notes, Start: p.Start.Unix(), End: p.End.Unix(), AllDay: p.AllDay,
		Zone: z.String(), Busy: "busy", Remind: p.Remind, Private: p.Private, Labels: m.Categories}
	if e.Title == "" {
		e.Title = "(no title)"
	}
	if p.Busy >= 0 && p.Busy < len(busyNames) {
		e.Busy = busyNames[p.Busy]
	}
	day := func(t time.Time) int64 { // a local midnight as a date
		t = t.In(z).Add(12 * time.Hour)
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix()
	}
	if e.AllDay {
		if e.Start, e.End = day(p.Start), day(p.End); e.End <= e.Start {
			e.End = e.Start + 86400
		}
	}
	if r := p.Recur; r != nil && cal.CheckRule(r.Rule) == nil {
		// wall gives the moment of a time on the clock in the event's zone
		wall := func(t time.Time) int64 {
			if e.AllDay {
				return t.Truncate(24 * time.Hour).Unix()
			}
			return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, z).Unix()
		}
		e.Rule = r.Rule
		e.Start, e.End = wall(r.First.Add(r.From)), wall(r.First.Add(r.To))
		if e.AllDay && e.End <= e.Start {
			e.End = e.Start + 86400
		}
		if r.Count > 0 {
			e.Rule += fmt.Sprintf(";COUNT=%d", r.Count)
		} else if !r.Until.IsZero() {
			e.Rule += ";UNTIL=" + time.Unix(wall(r.Until.Add(r.From)), 0).UTC().Format("20060102T150405Z")
		}
		moved := map[time.Time]bool{}
		for _, x := range r.Exception {
			moved[x.Day] = true
			c := cal.Change{At: wall(x.Day.Add(r.From)), Start: wall(x.Start), End: wall(x.End)}
			if x.NewSubj {
				c.Title = strings.TrimSpace(x.Subject)
			}
			if x.NewPlac {
				c.Where = strings.TrimSpace(x.Where)
			}
			e.Changes = append(e.Changes, c)
		}
		for _, d := range r.Skipped {
			if d = d.Truncate(24 * time.Hour); !moved[d] {
				e.Skip = append(e.Skip, wall(d.Add(r.From)))
			}
		}
	}
	if p.State&1 != 0 { // a meeting
		if p.State&2 != 0 {
			e.Mine = map[int]string{2: "tentative", 3: "accepted", 4: "declined"}[p.Response]
			if e.Mine == "" {
				e.Mine = "needs"
			}
		}
		if m.From.Email != "" {
			e.Organizer = &cal.Guest{Name: m.From.Name, Email: m.From.Email}
		}
		for _, t := range m.To {
			if t.Email != "" && !strings.EqualFold(t.Email, m.From.Email) && t.Type != 3 {
				e.Guests = append(e.Guests, cal.Guest{Name: t.Name, Email: t.Email, Optional: t.Type == 2, Status: "needs"})
			}
		}
	}
	e.Cancelled = p.State&4 != 0
	if e.UID == "" {
		e.UID = fmt.Sprintf("%x@outlook", uint64(store.Hash(fmt.Sprint(e.Title, "\x00", e.Start, "\x00", e.End, "\x00", e.Where, "\x00", e.Rule))))
	}
	return e
}

func (a *App) taskFromPST(m *pst.Message, notes string) *Task {
	p := m.Task
	t := &Task{Title: strings.TrimSpace(m.Subject), Notes: notes, High: m.Importance == 2, Labels: m.Categories}
	if t.Title == "" {
		t.Title = "(no title)"
	}
	if !p.Due.IsZero() {
		t.Due = p.Due.Format("2006-01-02")
	}
	if p.Done {
		if t.Done = p.Finished.Unix(); p.Finished.IsZero() {
			t.Done = max(1, m.Date.Unix())
		}
	} else if p.Remind.After(a.Now()) {
		t.Remind = p.Remind.Unix()
	}
	if p.Recur != nil && !p.Done && cal.CheckRule(p.Recur.Rule) == nil {
		if t.Rule = p.Recur.Rule; !p.Recur.Until.IsZero() {
			t.Rule += ";UNTIL=" + p.Recur.Until.Format("20060102T150405Z")
		}
	}
	t.UID = fmt.Sprintf("%x@outlook", uint64(store.Hash(fmt.Sprint(t.Title, "\x00", t.Due, "\x00", m.Date.Unix(), "\x00", len(notes)))))
	return t
}

// addImported stores an event or task unless it is here already; what the user
// has changed since an earlier import stays.
func addImported(tx *sql.Tx, e *cal.Event, t *Task) (bool, error) {
	var x int
	if e != nil {
		if tx.QueryRow(`SELECT 1 FROM events WHERE uid=?`, e.UID).Scan(&x) == nil {
			return false, nil
		}
		return true, putEvent(tx, e)
	}
	if tx.QueryRow(`SELECT 1 FROM tasks WHERE uid=?`, t.UID).Scan(&x) == nil {
		return false, nil
	}
	return true, putTask(tx, t)
}

// ImportICS adds the content of an iCalendar file.
func (a *App) ImportICS(b []byte) (added, had int, err error) {
	f, err := cal.Read(b, a.Zone())
	if err != nil {
		return 0, 0, err
	}
	err = a.S.Tx(func(tx *sql.Tx) error {
		count := func(ok bool, err error) error {
			if ok {
				added++
			} else {
				had++
			}
			return err
		}
		for _, e := range append(f.Events, f.Loose...) {
			if e.Rule == "" {
				e.Skip = nil
			}
			if err := count(addImported(tx, e, nil)); err != nil {
				return err
			}
		}
		for _, d := range f.Todos {
			t := &Task{UID: d.UID, Title: d.Title, Notes: d.Notes, High: d.High}
			if t.UID == "" {
				t.UID = fmt.Sprintf("%x@ics", uint64(store.Hash(d.Title+d.Notes+d.Due.String())))
			}
			if !d.Due.IsZero() {
				t.Due = d.Due.Format("2006-01-02")
			}
			if d.Done {
				t.Done = a.Now().Unix()
			}
			if err := count(addImported(tx, nil, t)); err != nil {
				return err
			}
		}
		return nil
	})
	a.calChanged()
	return
}

// AllEvents returns the whole calendar, for an export.
func (a *App) AllEvents() (out []*cal.Event, err error) {
	err = a.events(-1<<40, 1<<41, func(e *cal.Event) { out = append(out, e) })
	return
}

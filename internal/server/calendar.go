package server

import (
	"errors"
	"io"
	"net/http"
	"strconv"

	"mailroom/internal/app"
	"mailroom/internal/cal"
)

func (s *Server) calendar(w http.ResponseWriter, r *http.Request) (any, error) {
	q := r.URL.Query()
	s.A.SetZone(q.Get("zone"))
	if v := q.Get("q"); v != "" {
		return s.A.FindEvents(v)
	}
	from, _ := strconv.ParseInt(q.Get("from"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("to"), 10, 64)
	if to <= from || to-from > 800*86400 {
		return nil, bad("choose a period of up to two years")
	}
	return s.A.Slots(from, to)
}

func (s *Server) event(w http.ResponseWriter, r *http.Request) (any, error) {
	e := s.A.CalEvent(pathID(r))
	if e == nil {
		return nil, httpError{404, "This event has been deleted."}
	}
	return e, nil
}

func (s *Server) saveEvent(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		app.Edit
		Do    string     `json:"do"` // save or delete
		Event *cal.Event `json:"event"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Event == nil {
		return nil, bad("no event given")
	}
	if in.Do == "delete" {
		if err := s.A.DeleteEvent(in.Event.ID, in.Edit); err != nil {
			return nil, bad("%v", err)
		}
		return map[string]any{}, nil
	}
	e, err := s.A.SaveEvent(in.Event, in.Edit)
	if err != nil {
		return nil, bad("%v", err)
	}
	return e, nil
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Msg    int64  `json:"msg"`
		Event  int64  `json:"event"`
		Answer string `json:"answer"`
		Note   string `json:"note"`
		Quiet  bool   `json:"quiet"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if err := s.A.Answer(in.Msg, in.Event, in.Answer, in.Note, in.Quiet); err != nil {
		return nil, bad("%v", err)
	}
	return map[string]any{}, nil
}

func (s *Server) tasks(w http.ResponseWriter, r *http.Request) (any, error) {
	return s.A.Tasks(r.URL.Query().Get("done") != "")
}

func (s *Server) saveTask(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		Do   string    `json:"do"`
		Task *app.Task `json:"task"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Task == nil {
		return nil, bad("no task given")
	}
	if in.Do == "delete" {
		return map[string]any{}, s.A.DeleteTask(in.Task.ID)
	}
	if err := s.A.SaveTask(in.Task); err != nil {
		return nil, bad("%v", err)
	}
	return in.Task, nil
}

func (s *Server) importCalendar(w http.ResponseWriter, r *http.Request) (any, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 64<<20+1))
	if err != nil {
		return nil, err
	}
	if len(b) > 64<<20 {
		return nil, bad("The file is too large.")
	}
	n, had, err := s.A.ImportICS(b)
	if err != nil {
		return nil, bad("%v", err)
	}
	return map[string]any{"added": n, "had": had}, nil
}

func (s *Server) exportCalendar(w http.ResponseWriter, r *http.Request) (any, error) {
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="calendar.ics"`)
	if err := s.A.WriteCalendar(w); err != nil {
		return nil, errors.New("the calendar could not be written")
	}
	return nil, nil
}

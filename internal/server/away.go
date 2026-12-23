package server

import (
	"net/http"

	"mailroom/internal/app"
)

func (s *Server) away(w http.ResponseWriter, r *http.Request) (any, error) { return s.A.Away(), nil }

func (s *Server) setAway(w http.ResponseWriter, r *http.Request) (any, error) {
	in := &app.Away{}
	if err := decode(r, in); err != nil {
		return nil, err
	}
	if err := s.A.SetAway(in); err != nil {
		return nil, bad("%v", err)
	}
	return s.A.Away(), nil
}

func (s *Server) template(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		app.Template
		Remove bool `json:"remove"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	l, err := s.A.SaveTemplate(&in.Template, in.Remove)
	if err != nil {
		return nil, bad("%v", err)
	}
	return l, nil
}

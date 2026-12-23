package server

import (
	"mime"
	"net/http"
	"os"
	"strings"

	"mailroom/internal/store"
)

// export starts, cancels or removes a PST export.
func (s *Server) export(w http.ResponseWriter, r *http.Request) (any, error) {
	var in struct {
		choice
		Folder int64  `json:"folder"` // with its subfolders
		Whole  bool   `json:"whole"`  // all mail
		Bin    bool   `json:"bin"`    // with whole: Trash and Spam too
		Cancel bool   `json:"cancel"`
		Remove string `json:"remove"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	switch {
	case in.Cancel:
		s.A.CancelExport()
		return s.A.Exports(), nil
	case in.Remove != "":
		if p := s.A.ExportPath(in.Remove); p != "" {
			if err := os.Remove(p); err != nil {
				return nil, err
			}
		}
		x := s.A.Exports()
		s.A.Event("export", x)
		return x, nil
	}
	const tree = `WITH RECURSIVE t(id) AS (SELECT id FROM folders WHERE id IN (?,?) UNION SELECT f.id FROM folders f JOIN t ON f.parent=t.id) SELECT id FROM messages WHERE folder `
	var ids []int64
	var err error
	name := "Selected mail"
	switch {
	case in.Whole && in.Bin:
		name = "Mailroom"
		ids, err = s.ids(`SELECT id FROM messages`)
	case in.Whole:
		name = "Mailroom"
		ids, err = s.ids(tree+`NOT IN (SELECT id FROM t)`, store.Trash, store.Spam)
	case in.Folder != 0:
		if err := s.S.QueryRow(`SELECT name FROM folders WHERE id=? AND kind<>'reserved'`, in.Folder).Scan(&name); err != nil {
			return nil, err
		}
		ids, err = s.ids(tree+`IN (SELECT id FROM t)`, in.Folder, in.Folder)
	default:
		if in.All && in.Query != "" {
			name = "Search results"
		}
		ids, err = s.chosen(in.choice, true)
	}
	if err != nil {
		return nil, err
	}
	if err := s.A.StartExport(strings.TrimLeft(safeName(name), "."), ids); err != nil {
		return nil, bad("%v", err)
	}
	return s.A.Exports(), nil
}

func (s *Server) ids(q string, args ...any) ([]int64, error) {
	rs, err := s.S.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	var out []int64
	for rs.Next() {
		var x int64
		if err := rs.Scan(&x); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rs.Err()
}

func (s *Server) exported(w http.ResponseWriter, r *http.Request) (any, error) {
	name := r.URL.Query().Get("name")
	p := s.A.ExportPath(name)
	if p == "" {
		return nil, os.ErrNotExist
	}
	w.Header().Set("Content-Type", "application/vnd.ms-outlook")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	http.ServeFile(w, r, p)
	return nil, nil
}

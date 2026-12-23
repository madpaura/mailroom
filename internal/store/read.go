package store

import (
	"database/sql"
	"encoding/json"
)

// Load reads a whole message back.
func (s *Store) Load(id int64) (*Incoming, error) {
	m := &Incoming{ID: id}
	var h, t, hd []byte
	var people string
	err := s.r.QueryRow(`SELECT m.folder,m.account,m.subject,m.from_name,m.from_email,m.unread,m.starred,m.replied,m.forwarded,m.importance,
		b.html,b.text,b.headers,b.people,b.message_id,b.refs,b.raw FROM messages m JOIN bodies b ON b.id=m.id WHERE m.id=?`, id).
		Scan(&m.Folder, &m.Account, &m.Subject, &m.From.Name, &m.From.Email, &m.Unread, &m.Starred, &m.Replied, &m.Forwarded, &m.Importance,
			&h, &t, &hd, &people, &m.MessageID, &m.Refs, &m.Raw)
	if err != nil {
		return nil, err
	}
	m.Date = timeOf(id)
	m.HTML, m.Text, m.Headers = s.unpack(h), s.unpack(t), s.unpack(hd)
	json.Unmarshal([]byte(people), &m.To)
	if m.To == nil {
		m.To = []Person{}
	}
	if m.Files, err = s.Files(id); err != nil {
		return nil, err
	}
	rs, err := s.r.Query(`SELECT l.name FROM labels l JOIN message_labels x ON x.label=l.id WHERE x.msg=?`, id)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var n string
		rs.Scan(&n)
		m.Labels = append(m.Labels, n)
	}
	return m, nil
}

func (s *Store) Files(id int64) ([]File, error) {
	out := []File{}
	rs, err := s.r.Query(`SELECT id,name,mime,size,cid,inline,sha FROM attachments WHERE msg=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	for rs.Next() {
		var f File
		if err := rs.Scan(&f.ID, &f.Name, &f.MIME, &f.Size, &f.CID, &f.Inline, &f.SHA); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rs.Err()
}

// Row is the list entry of one message.
func (s *Store) Row(id int64) (Row, error) {
	rs, err := s.r.Query(`SELECT `+cols+` FROM messages m WHERE m.id=?`, id)
	if err != nil {
		return Row{}, err
	}
	defer rs.Close()
	if !rs.Next() {
		return Row{}, sql.ErrNoRows
	}
	r, err := scanRow(rs)
	rs.Close()
	one := []Row{r}
	if err == nil {
		err = s.decorate(one, false)
	}
	return one[0], err
}

func (s *Store) File(id int64) (f File, err error) {
	err = s.r.QueryRow(`SELECT id,name,mime,size,cid,inline,sha FROM attachments WHERE id=?`, id).
		Scan(&f.ID, &f.Name, &f.MIME, &f.Size, &f.CID, &f.Inline, &f.SHA)
	return
}

// Conversation lists the messages of a conversation, oldest first. Trash and
// spam copies are only included when viewing those folders.
func (s *Store) Conversation(conv, folder int64) ([]Row, error) {
	rs, err := s.r.Query(`SELECT `+cols+` FROM messages m WHERE m.conv=? AND (m.folder=? OR m.folder NOT IN (6,7)) ORDER BY m.id LIMIT 500`, conv, folder)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []Row{}
	for rs.Next() {
		r, err := scanRow(rs)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	rs.Close()
	return out, s.decorate(out, false)
}

package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"path/filepath"
)

func openRead(p string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: p}
	db, err := sql.Open("sqlite3", u.String()+"?mode=ro&_busy_timeout=30000&_cache_size=-32768")
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

// CopyTo writes a complete, compact copy of the database as it is right now.
// Mail can keep arriving meanwhile.
func (s *Store) CopyTo(ctx context.Context, p string) error {
	db, err := openRead(filepath.Join(s.Dir, "mail.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `VACUUM INTO ?`, p)
	return err
}

// Check reads a whole database file and reports the first problem.
func Check(ctx context.Context, p string) error {
	db, err := openRead(p)
	if err != nil {
		return err
	}
	defer db.Close()
	var r string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&r); err != nil {
		return err
	}
	if r != "ok" {
		return fmt.Errorf("%s", r)
	}
	var n int
	return db.QueryRowContext(ctx, `SELECT count(*) FROM bodies`).Scan(&n)
}

// Refs lists the content files a database mentions.
func Refs(ctx context.Context, p string) (map[string]bool, error) {
	db, err := openRead(p)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rs, err := db.QueryContext(ctx, `SELECT sha FROM attachments UNION SELECT raw FROM bodies WHERE raw<>'' UNION SELECT eml FROM outbox`)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := map[string]bool{}
	for rs.Next() {
		var n string
		if err := rs.Scan(&n); err != nil {
			return nil, err
		}
		if len(n) == 64 {
			out[n] = true
		}
	}
	return out, rs.Err()
}

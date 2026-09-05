package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// WITHOUT ROWID stores the row in the primary key's b-tree, so a slug lookup is
// one descent rather than an index probe followed by a row fetch.
const schema = `
CREATE TABLE IF NOT EXISTS links (
  slug       TEXT    PRIMARY KEY,
  url        TEXT    NOT NULL,
  created_by TEXT    NOT NULL,
  created_at INTEGER NOT NULL
) STRICT, WITHOUT ROWID;`

// slugAttempts bounds the retry loop that resolves a slug collision.
const slugAttempts = 5

var (
	errNotFound      = errors.New("no such link")
	errSlugExhausted = errors.New("no free slug after retrying")
)

type store struct {
	db *sql.DB
}

func openStore(path string) (*store, error) {
	// The pragmas travel in the DSN so that they apply to every connection the
	// pool opens, not just the first one.
	dsn := path + "?" + strings.Join([]string{
		"_pragma=journal_mode(WAL)",
		"_pragma=synchronous(NORMAL)",
		"_pragma=busy_timeout(5000)",
	}, "&")

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}

	// A single connection serialises every query. At point-lookup latency that
	// costs nothing and it rules out SQLITE_BUSY.
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(context.Background(), schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema to %s: %w", path, err)
	}

	return &store{db: db}, nil
}

func (s *store) close() error {
	return s.db.Close()
}

// create stores url under a fresh slug and returns it.
func (s *store) create(ctx context.Context, url, createdBy string) (string, error) {
	for range slugAttempts {
		slug := newSlug()

		_, err := s.db.ExecContext(ctx,
			`INSERT INTO links (slug, url, created_by, created_at) VALUES (?, ?, ?, ?)`,
			slug, url, createdBy, time.Now().Unix())
		if err == nil {
			return slug, nil
		}

		if !isSlugTaken(err) {
			return "", fmt.Errorf("insert link: %w", err)
		}
	}

	return "", errSlugExhausted
}

// lookup returns the url behind slug, or errNotFound.
func (s *store) lookup(ctx context.Context, slug string) (string, error) {
	var url string

	err := s.db.QueryRowContext(ctx, `SELECT url FROM links WHERE slug = ?`, slug).Scan(&url)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", errNotFound
	case err != nil:
		return "", fmt.Errorf("look up %q: %w", slug, err)
	}

	return url, nil
}

// isSlugTaken reports whether err is the primary key conflict raised when a
// generated slug is already in use.
func isSlugTaken(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}

	return sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY
}

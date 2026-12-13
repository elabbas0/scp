// Package db holds the SQLite schema and queries.
package db

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS users(
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE COLLATE NOCASE,
  pass TEXT NOT NULL,
  level INTEGER NOT NULL DEFAULT 1,
  bio TEXT NOT NULL DEFAULT '',
  banned INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  seen_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS sessions(
  id TEXT PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
  expires INTEGER NOT NULL
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS pages(
  id INTEGER PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  kind TEXT NOT NULL DEFAULT 'page',
  title TEXT NOT NULL,
  subtitle TEXT NOT NULL DEFAULT '',
  format TEXT NOT NULL DEFAULT 'md',
  html TEXT NOT NULL DEFAULT '',
  css TEXT NOT NULL DEFAULT '',
  meta TEXT NOT NULL DEFAULT '{}',
  min_level INTEGER NOT NULL DEFAULT 0,
  locked INTEGER NOT NULL DEFAULT 0,
  series TEXT NOT NULL DEFAULT '',
  num INTEGER,
  obj_class TEXT NOT NULL DEFAULT '',
  author TEXT NOT NULL DEFAULT '',
  owner_id INTEGER,
  origin TEXT NOT NULL DEFAULT '',
  base_rating INTEGER NOT NULL DEFAULT 0,
  rating INTEGER NOT NULL DEFAULT 0,
  rev INTEGER NOT NULL DEFAULT 0,
  local_edits INTEGER NOT NULL DEFAULT 0,
  tags TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS pages_kind ON pages(kind, series, num);
CREATE INDEX IF NOT EXISTS pages_updated ON pages(updated_at DESC);
CREATE INDEX IF NOT EXISTS pages_rating ON pages(kind, rating DESC);
CREATE INDEX IF NOT EXISTS pages_created ON pages(created_at DESC);
CREATE TABLE IF NOT EXISTS tags(
  tag TEXT NOT NULL,
  page_id INTEGER NOT NULL REFERENCES pages ON DELETE CASCADE,
  PRIMARY KEY(tag, page_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS tags_page ON tags(page_id);
CREATE TABLE IF NOT EXISTS revisions(
  id INTEGER PRIMARY KEY,
  page_id INTEGER NOT NULL REFERENCES pages ON DELETE CASCADE,
  rev INTEGER NOT NULL,
  user_id INTEGER,
  user_name TEXT NOT NULL DEFAULT '',
  at INTEGER NOT NULL,
  comment TEXT NOT NULL DEFAULT '',
  title TEXT NOT NULL DEFAULT '',
  format TEXT NOT NULL DEFAULT 'md',
  source BLOB,
  css BLOB,
  UNIQUE(page_id, rev)
);
CREATE INDEX IF NOT EXISTS revisions_at ON revisions(at DESC);
CREATE TABLE IF NOT EXISTS votes(
  page_id INTEGER NOT NULL REFERENCES pages ON DELETE CASCADE,
  user_id INTEGER NOT NULL REFERENCES users ON DELETE CASCADE,
  v INTEGER NOT NULL,
  PRIMARY KEY(page_id, user_id)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS audit(
  id INTEGER PRIMARY KEY,
  at INTEGER NOT NULL,
  user_id INTEGER,
  user_name TEXT NOT NULL DEFAULT '',
  action TEXT NOT NULL,
  target TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT ''
);
CREATE VIRTUAL TABLE IF NOT EXISTS fts USING fts5(
  title, body, content='', contentless_delete=1,
  tokenize='unicode61 remove_diacritics 2'
);
`

// DB wraps a writer connection and a pool of readers.
type DB struct {
	W  *sql.DB // single writer
	R  *sql.DB // readers
	mu sync.Mutex
}

func dsn(path string, ro bool) string {
	p := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(1)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-32000)&_pragma=mmap_size(268435456)"
	if ro {
		p += "&_pragma=query_only(1)"
	}
	return p
}

func Open(path string) (*DB, error) {
	w, err := sql.Open("sqlite", dsn(path, false))
	if err != nil {
		return nil, err
	}
	w.SetMaxOpenConns(1)
	if _, err := w.Exec(schema); err != nil {
		return nil, fmt.Errorf("schema: %w", err)
	}
	r, err := sql.Open("sqlite", dsn(path, true))
	if err != nil {
		return nil, err
	}
	r.SetMaxOpenConns(max(4, runtime.NumCPU()))
	r.SetConnMaxIdleTime(5 * time.Minute)
	return &DB{W: w, R: r}, nil
}

func (d *DB) Close() {
	d.R.Close()
	d.W.Close()
}

// Tx runs f in a write transaction.
func (d *DB) Tx(f func(*sql.Tx) error) error {
	tx, err := d.W.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	if err := f(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

var ErrNotFound = errors.New("not found")

func now() int64 { return time.Now().Unix() }

// Gzip compresses revision sources; they are read rarely.
func Gzip(s string) []byte {
	if s == "" {
		return nil
	}
	var b bytes.Buffer
	w, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	w.Write([]byte(s))
	w.Close()
	return b.Bytes()
}

func Gunzip(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return string(b)
	}
	out, _ := io.ReadAll(r)
	return string(out)
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

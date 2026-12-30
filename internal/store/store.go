// Package store provides the companion's local data layer, independent of HTTP.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrInvalid     = errors.New("invalid input")
	ErrNotFound    = errors.New("not found")
	ErrTooLarge    = errors.New("content too large")
	ErrUnsupported = errors.New("unsupported format")
	ErrConflict    = errors.New("conflict")
)

//go:embed schema.sql
var schema string

//go:embed schema_v2.sql
var schemaV2 string

//go:embed schema_v3.sql
var schemaV3 string

//go:embed schema_v4.sql
var schemaV4 string

//go:embed schema_v5.sql
var schemaV5 string

//go:embed schema_v6.sql
var schemaV6 string

//go:embed schema_v7.sql
var schemaV7 string

type Store struct {
	db        *sql.DB
	assetsDir string
	identity  string
}

func Open(directory string) (*Store, error) {
	directory, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	assetsDir := filepath.Join(directory, "assets")
	if err := os.MkdirAll(assetsDir, 0700); err != nil {
		return nil, err
	}
	// Reapply foreign key checking to every connection. This companion has one
	// logical writer; uploads don't need a connection while bytes are in flight.
	dsn := url.URL{Scheme: "file", Path: filepath.Join(directory, "library.sqlite3")}
	query := dsn.Query()
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "journal_mode(WAL)")
	dsn.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil {
		migrations := [...]string{schema, schemaV2, schemaV3, schemaV4, schemaV5, schemaV6, schemaV7}
		if version < 0 || version > len(migrations) {
			err = fmt.Errorf("unsupported database schema version %d", version)
		} else {
			for _, migration := range migrations[version:] {
				if _, err = db.Exec(migration); err != nil {
					break
				}
			}
		}
	}
	var identity string
	if err == nil {
		err = db.QueryRow("SELECT id FROM library_identity WHERE singleton = 1").Scan(&identity)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, assetsDir: assetsDir, identity: identity}, nil
}

func (s *Store) Close() error      { return s.db.Close() }
func (s *Store) LibraryID() string { return s.identity }

func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func missing(err error, subject string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrNotFound, subject)
	}
	return err
}

func now() int64 { return time.Now().UnixMilli() }
func id() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return hex.EncodeToString(b[:])
}

func page(limit, offset int) error {
	if limit < 1 || limit > 200 || offset < 0 {
		return fmt.Errorf("%w: limit must be 1–200 and offset non-negative", ErrInvalid)
	}
	return nil
}

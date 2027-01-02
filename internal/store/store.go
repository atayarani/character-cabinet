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
	"syscall"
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

//go:embed schema_v8.sql
var schemaV8 string

//go:embed schema_v9.sql
var schemaV9 string

type Store struct {
	db        *sql.DB
	assetsDir string
	identity  string
	readOnly  bool
}

const databaseName = "library.sqlite3"

var migrations = [...]*string{&schema, &schemaV2, &schemaV3, &schemaV4, &schemaV5, &schemaV6, &schemaV7, &schemaV8, &schemaV9}

var (
	ErrNoLibrary     = errors.New("no library exists at this location")
	ErrUpgradeNeeded = errors.New("the library needs a schema upgrade: back it up and approve the upgrade first")
)

// Library states reported by Inspect.
const (
	StateMissing = "missing"
	StateCurrent = "current"
	StateUpgrade = "upgrade"
	StateNewer   = "newer"
	StateInvalid = "invalid"
)

type Info struct {
	State     string `json:"state"`
	Version   int    `json:"version"`
	LibraryID string `json:"library_id,omitempty"`
}

// Inspect reads the schema version and identity. It does not create or migrate a library.
func Inspect(directory string) (Info, error) {
	path, err := filepath.Abs(filepath.Join(directory, databaseName))
	if err != nil {
		return Info{}, err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return Info{State: StateMissing}, nil
	} else if err != nil {
		return Info{}, err
	}
	db, err := openDB(path, true)
	if err != nil {
		return Info{}, err
	}
	defer db.Close()
	info := Info{State: StateInvalid}
	if err := db.QueryRow("PRAGMA user_version").Scan(&info.Version); err != nil {
		return info, err
	}
	switch {
	case info.Version <= 0:
		return info, nil
	case info.Version > len(migrations):
		info.State = StateNewer
	case info.Version < len(migrations):
		info.State = StateUpgrade
	default:
		info.State = StateCurrent
	}
	// Schema v3 added the identity.
	if info.Version >= 3 {
		if err := db.QueryRow("SELECT id FROM library_identity WHERE singleton = 1").Scan(&info.LibraryID); err != nil {
			return Info{State: StateInvalid, Version: info.Version}, err
		}
	}
	return info, nil
}

// Create initializes a new, empty library. It refuses a location that holds library data.
func Create(directory string) (*Store, error) {
	for _, name := range []string{databaseName, databaseName + "-wal", databaseName + "-journal"} {
		if _, err := os.Lstat(filepath.Join(directory, name)); !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s already exists in %s", ErrConflict, name, directory)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(directory, "assets")); len(entries) != 0 || (err != nil && !errors.Is(err, os.ErrNotExist)) {
		return nil, fmt.Errorf("%w: %s holds assets without a database. Restore a backup instead", ErrConflict, directory)
	}
	return Open(directory)
}

// OpenExisting opens a current library for writing. It never creates or migrates one.
func OpenExisting(directory string) (*Store, error) {
	if err := requireCurrent(directory); err != nil {
		return nil, err
	}
	return Open(directory)
}

// OpenReadOnly opens a current library without write access to the database.
func OpenReadOnly(directory string) (*Store, error) {
	directory, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	if err := requireCurrent(directory); err != nil {
		return nil, err
	}
	db, err := openDB(filepath.Join(directory, databaseName), true)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, assetsDir: filepath.Join(directory, "assets"), readOnly: true}
	if err := db.QueryRow("SELECT id FROM library_identity WHERE singleton = 1").Scan(&s.identity); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func requireCurrent(directory string) error {
	info, err := Inspect(directory)
	if err != nil {
		return err
	}
	switch info.State {
	case StateMissing:
		return ErrNoLibrary
	case StateUpgrade:
		return ErrUpgradeNeeded
	case StateNewer:
		return fmt.Errorf("unsupported database schema version %d", info.Version)
	case StateInvalid:
		return errors.New("the library database is empty or damaged")
	}
	if assets, err := os.Stat(filepath.Join(directory, "assets")); err != nil || !assets.IsDir() {
		return errors.New("the library has no assets directory. Restore a backup")
	}
	return nil
}

func openDB(path string, readOnly bool) (*sql.DB, error) {
	// Reapply foreign key checking to every connection. This companion has one
	// logical writer; uploads don't need a connection while bytes are in flight.
	dsn := url.URL{Scheme: "file", Path: path}
	query := dsn.Query()
	query.Add("_pragma", "busy_timeout(5000)")
	query.Add("_pragma", "foreign_keys(1)")
	if readOnly {
		query.Set("mode", "ro")
		query.Add("_pragma", "query_only(1)")
	} else {
		query.Add("_pragma", "journal_mode(WAL)")
	}
	dsn.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Open creates or migrates a library. Call it only for explicit initialization,
// an approved upgrade, or a restore. Ordinary startup uses OpenExisting.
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
	db, err := openDB(filepath.Join(directory, databaseName), false)
	if err != nil {
		return nil, err
	}
	var version int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err == nil {
		if version < 0 || version > len(migrations) {
			err = fmt.Errorf("unsupported database schema version %d", version)
		} else {
			for i := version; i < len(migrations); i++ {
				if i == 7 {
					err = migrateToV8(context.Background(), db, assetsDir)
				} else {
					_, err = db.Exec(*migrations[i])
				}
				if err != nil {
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

// LockWriter takes the exclusive writer lock for a library directory. Close releases it.
func LockWriter(directory string) (*os.File, error) {
	file, err := os.OpenFile(filepath.Join(directory, "companion.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return nil, fmt.Errorf("another companion owns the library in %s", directory)
	}
	return file, nil
}

// ReadOnly reports whether OpenReadOnly opened the store.
func (s *Store) ReadOnly() bool { return s.readOnly }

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

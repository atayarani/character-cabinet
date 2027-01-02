package store

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func digest(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

// downgrade turns a current library into a real schema v6 library.
func downgrade(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec("DROP TABLE conversations; DROP TABLE version_only_lorebooks; DROP TABLE card_version_state; DROP TABLE card_versions; DROP TABLE card_rating_keys; DROP TABLE card_ratings; PRAGMA user_version = 6"); err != nil {
		t.Fatal(err)
	}
}

func TestOrdinaryOpenNeverCreatesOrMigrates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "library")
	for name, open := range map[string]func(string) (*Store, error){"writer": OpenExisting, "reader": OpenReadOnly} {
		if _, err := open(dir); !errors.Is(err, ErrNoLibrary) {
			t.Fatalf("%s opened a missing library: %v", name, err)
		}
	}
	if info, err := Inspect(dir); err != nil || info.State != StateMissing {
		t.Fatalf("Inspect = %+v, %v", info, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the missing library was recreated: %v", err)
	}

	s, err := Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := s.LibraryID()
	downgrade(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(dir, databaseName)
	before := digest(t, database)
	for name, open := range map[string]func(string) (*Store, error){"writer": OpenExisting, "reader": OpenReadOnly} {
		if _, err := open(dir); !errors.Is(err, ErrUpgradeNeeded) {
			t.Fatalf("%s accepted a pending upgrade: %v", name, err)
		}
	}
	info, err := Inspect(dir)
	if err != nil || info != (Info{State: StateUpgrade, Version: 6, LibraryID: id}) {
		t.Fatalf("Inspect = %+v, %v", info, err)
	}
	if digest(t, database) != before {
		t.Fatal("a pending upgrade changed the database")
	}
	if _, err := Create(dir); !errors.Is(err, ErrConflict) {
		t.Fatalf("Create replaced a library: %v", err)
	}
	if err := os.Remove(database); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "assets", "orphan"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Create(dir); !errors.Is(err, ErrConflict) {
		t.Fatalf("Create ignored orphan assets: %v", err)
	}
}

func TestReadOnlyOpenLeavesTheDatabaseAndWAL(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	writer, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.CreateCard(ctx, []byte(`{"name":"Only in the WAL"}`), nil, nil); err != nil {
		t.Fatal(err)
	}
	// Copy the files while the writer holds them. The copy is a crashed library with a hot WAL.
	crashed := t.TempDir()
	if err := os.Mkdir(filepath.Join(crashed, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{databaseName, databaseName + "-wal"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(crashed, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	database, wal := filepath.Join(crashed, databaseName), filepath.Join(crashed, databaseName+"-wal")
	before, walBefore := digest(t, database), digest(t, wal)
	reader, err := OpenReadOnly(crashed)
	if err != nil {
		t.Fatal(err)
	}
	cards, err := reader.ListCards(ctx, 10, 0)
	if err != nil || len(cards) != 1 {
		t.Fatalf("cards = %v, %v", cards, err)
	}
	if _, err := reader.CreateCard(ctx, []byte(`{"name":"Refused"}`), nil, nil); err == nil {
		t.Fatal("a read-only store accepted a write")
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if digest(t, database) != before || digest(t, wal) != walBefore {
		t.Fatal("read-only access changed the database or ran recovery")
	}
}

func TestLockWriterIsExclusive(t *testing.T) {
	dir := t.TempDir()
	first, err := LockWriter(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LockWriter(dir); err == nil {
		t.Fatal("a second writer took the lock")
	}
	first.Close()
	second, err := LockWriter(dir)
	if err != nil {
		t.Fatal(err)
	}
	second.Close()
}

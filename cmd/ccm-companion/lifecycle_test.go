package main

import (
	"database/sql"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atayarani/character-cabinet/internal/store"
)

// pendingLibrary makes a schema v6 library with one asset.
func pendingLibrary(t *testing.T) (dir, asset string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "library")
	s, err := store.Create(dir)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := s.PutAsset(t.Context(), "application/json", strings.NewReader(`{"name":"Asset"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("DROP TABLE conversations; DROP TABLE version_only_lorebooks; DROP TABLE card_version_state; DROP TABLE card_versions; DROP TABLE card_rating_keys; DROP TABLE card_ratings; PRAGMA user_version = 6"); err != nil {
		t.Fatal(err)
	}
	return dir, filepath.Join(dir, "assets", stored.SHA256)
}

func state(t *testing.T, dir string) string {
	t.Helper()
	info, err := store.Inspect(dir)
	if err != nil {
		t.Fatal(err)
	}
	return info.State
}

func TestOrdinaryStartupDoesNotUpgradeOrCreate(t *testing.T) {
	dir, _ := pendingLibrary(t)
	if _, _, err := openLibrary(dir, false); err == nil || !strings.Contains(err.Error(), "ccm-companion migrate") {
		t.Fatalf("startup accepted a pending upgrade: %v", err)
	}
	missing := filepath.Join(t.TempDir(), "gone")
	if _, _, err := openLibrary(missing, false); err == nil || !strings.Contains(err.Error(), "ccm-companion init") {
		t.Fatalf("startup accepted a missing library: %v", err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("startup recreated the missing library")
	}
	if state(t, dir) != store.StateUpgrade {
		t.Fatal("startup upgraded the library")
	}
}

func TestMigrateNeedsAStoppedCompanionAndAVerifiedBackup(t *testing.T) {
	dir, asset := pendingLibrary(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	err = libraryFiles(dir, port, []string{"migrate"})
	listener.Close()
	if err == nil || state(t, dir) != store.StateUpgrade {
		t.Fatalf("migrate ran beside a listener: %v", err)
	}

	original, err := os.ReadFile(asset)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(asset, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := migrateLibrary(dir); err == nil || !strings.Contains(err.Error(), "did not change") || state(t, dir) != store.StateUpgrade {
		t.Fatalf("a failed backup did not block the upgrade: %v", err)
	}
	if err := os.WriteFile(asset, original, 0600); err != nil {
		t.Fatal(err)
	}

	backup, err := migrateLibrary(dir)
	if err != nil {
		t.Fatal(err)
	}
	if state(t, dir) != store.StateCurrent || state(t, backup) != store.StateUpgrade {
		t.Fatal("expected a current library and a backup at the old version")
	}
	// The backup restores the old version and its asset into a disposable location.
	scratch := filepath.Join(t.TempDir(), "restored")
	if _, err := restoreLibrary(scratch, backup); err != nil {
		t.Fatal(err)
	}
	restored, err := os.ReadFile(filepath.Join(scratch, "assets", filepath.Base(asset)))
	if err != nil || string(restored) != string(original) {
		t.Fatalf("restored asset = %q, %v", restored, err)
	}
	if left, _ := filepath.Glob(filepath.Join(dir+"-backups", ".*")); len(left) != 0 {
		t.Fatalf("verification left %v", left)
	}
}

func TestFailingUpgradeLeavesTheOriginal(t *testing.T) {
	dir, _ := pendingLibrary(t)
	db, err := sql.Open("sqlite", filepath.Join(dir, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	// The v7 migration cannot create a table that already exists.
	_, err = db.Exec("CREATE TABLE card_ratings (conflict)")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	// The test restore rehearses the upgrade on a copy and fails first.
	if _, err := migrateLibrary(dir); err == nil || !strings.Contains(err.Error(), "did not change") || state(t, dir) != store.StateUpgrade {
		t.Fatalf("a failing upgrade touched the original: %v", err)
	}
}

func TestBackupRefusesASharedBackupDirectory(t *testing.T) {
	dir, _ := pendingLibrary(t)
	if err := os.Symlink(t.TempDir(), dir+"-backups"); err != nil {
		t.Fatal(err)
	}
	if _, err := verifiedBackup(dir); err == nil || !strings.Contains(err.Error(), "private directory") {
		t.Fatalf("backup followed a link: %v", err)
	}
}

// The documented recovery for a library that was older than schema v3.
func TestRestorePreIdentityBackupAfterUpgrade(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "library")
	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, databaseName))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"schema.sql", "schema_v2.sql"} {
		migration, err := os.ReadFile(filepath.Join("..", "..", "internal", "store", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(migration)); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	backup, err := migrateLibrary(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restoreLibrary(dir, backup); err == nil || !strings.Contains(err.Error(), "different library") {
		t.Fatalf("restore replaced an identified library with an unidentified backup: %v", err)
	}
	if err := os.Rename(dir, dir+".upgraded"); err != nil {
		t.Fatal(err)
	}
	if _, err := restoreLibrary(dir, backup); err != nil {
		t.Fatal(err)
	}
	if state(t, dir) != store.StateCurrent || state(t, dir+".upgraded") != store.StateCurrent {
		t.Fatal("expected a restored library beside the preserved one")
	}
}

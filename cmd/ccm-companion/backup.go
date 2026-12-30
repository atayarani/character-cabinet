package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atayarani/character-cabinet/internal/store"
	"github.com/atayarani/desktop-kit/companion"
)

const databaseName = "library.sqlite3"

func libraryFiles(override string, port int, args []string) error {
	data, err := appDirectory(override, "XDG_DATA_HOME", ".local/share")
	if err != nil {
		return err
	}
	switch {
	case len(args) == 1 && args[0] == "status":
		info, err := store.Inspect(data)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(info)
	case len(args) == 1 && args[0] == "init":
		if err := os.MkdirAll(data, 0700); err != nil {
			return err
		}
		lock, err := store.LockWriter(data)
		if err != nil {
			return err
		}
		defer lock.Close()
		db, err := store.Create(data)
		if err != nil {
			return err
		}
		fmt.Println(db.LibraryID())
		return db.Close()
	case len(args) == 1 && args[0] == "migrate":
		listener, err := companion.ListenLoopback(port)
		if err != nil {
			return fmt.Errorf("stop the companion before the upgrade: %w", err)
		}
		defer listener.Close()
		path, err := migrateLibrary(data)
		if path != "" {
			fmt.Println(path)
		}
		return err
	case len(args) == 1 && args[0] == "backup":
		path, err := verifiedBackup(data)
		if err == nil {
			fmt.Println(path)
		}
		return err
	case len(args) == 2 && args[0] == "restore":
		if port < 1 || port > 65535 {
			return errors.New("restore requires the companion's configured port")
		}
		listener, err := companion.ListenLoopback(port)
		if err != nil {
			return fmt.Errorf("stop the companion before restoring: %w", err)
		}
		defer listener.Close()
		if _, err := os.Stat(data); err == nil {
			lock, err := store.LockWriter(data)
			if err != nil {
				return err
			}
			defer lock.Close()
		}
		path, err := restoreLibrary(data, args[1])
		if err == nil {
			fmt.Println("Library restored.")
			if path != "" {
				fmt.Printf("Previous library: %s\n", path)
			}
		}
		return err
	default:
		return errors.New("expected init, status, migrate, backup, or restore BACKUP_DIRECTORY")
	}
}

// migrateLibrary upgrades the schema only after a verified backup. It returns
// the backup path, also when the upgrade fails.
func migrateLibrary(data string) (string, error) {
	info, err := store.Inspect(data)
	if err != nil {
		return "", err
	}
	if info.State != store.StateUpgrade {
		return "", fmt.Errorf("the library does not need an upgrade (state: %s)", info.State)
	}
	lock, err := store.LockWriter(data)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	backup, err := verifiedBackup(data)
	if err != nil {
		return "", fmt.Errorf("backup failed; the library did not change: %w", err)
	}
	db, err := store.Open(data)
	if err != nil {
		return backup, fmt.Errorf("upgrade failed; the backup is in %s: %w", backup, err)
	}
	return backup, db.Close()
}

// verifiedBackup makes a backup, then restores it into a disposable directory.
// The restore also rehearses any pending upgrade on the copy.
func verifiedBackup(data string) (string, error) {
	path, err := backupLibrary(data)
	if err != nil {
		return "", err
	}
	scratch, err := os.MkdirTemp(filepath.Dir(path), ".verify-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(scratch)
	if _, err := restoreLibrary(filepath.Join(scratch, "library"), path); err != nil {
		return "", fmt.Errorf("the backup in %s did not pass a test restore: %w", path, err)
	}
	return path, nil
}

func libraryDB(path, options string) (*sql.DB, error) {
	uri := url.URL{Scheme: "file", Path: path, RawQuery: options}
	return sql.Open("sqlite", uri.String())
}

func backupLibrary(data string) (string, error) {
	root := data + "-backups"
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	// The backup holds private notes. Refuse a link or a shared directory.
	if info, err := os.Lstat(root); err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("%s must be a private directory with mode 0700", root)
	}
	stage, err := os.MkdirTemp(root, ".partial-"+timestamp()+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	db, err := libraryDB(filepath.Join(data, databaseName), "mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	snapshot := filepath.Join(stage, databaseName)
	if _, err := db.Exec("VACUUM INTO ?", snapshot); err != nil {
		return "", err
	}
	f, err := os.OpenFile(snapshot, os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	if err := errors.Join(f.Chmod(0600), f.Sync(), f.Close()); err != nil {
		return "", err
	}
	if _, err := copyLibraryAssets(stage, data); err != nil {
		return "", err
	}
	path := filepath.Join(root, strings.Replace(filepath.Base(stage), ".partial-", "backup-", 1))
	return path, os.Rename(stage, path)
}

func restoreLibrary(data, backup string) (string, error) {
	backup, err := filepath.Abs(backup)
	if err != nil {
		return "", err
	}
	// Both renames stay on the same filesystem. Keep the old directory intact.
	stage, err := os.MkdirTemp(filepath.Dir(data), ".ccm-restore-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	if err := copyLibraryFile(filepath.Join(backup, databaseName), filepath.Join(stage, databaseName), "", 0); err != nil {
		return "", err
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		if _, err := os.Lstat(filepath.Join(backup, databaseName+suffix)); !errors.Is(err, os.ErrNotExist) {
			return "", errors.New("restore requires a standalone backup database without a WAL or journal")
		}
	}
	identity, err := copyLibraryAssets(stage, backup)
	if err != nil {
		return "", err
	}
	current, err := libraryDB(filepath.Join(data, databaseName), "mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return "", err
	}
	var currentID string
	readErr := current.QueryRow("SELECT id FROM library_identity WHERE singleton = 1").Scan(&currentID)
	if err := current.Close(); err != nil {
		return "", err
	}
	if readErr == nil && currentID != identity {
		return "", errors.New("backup belongs to a different library")
	}
	check, err := store.Open(stage)
	if err != nil {
		return "", err
	}
	if err := check.Close(); err != nil {
		return "", err
	}
	if _, err := os.Lstat(data); errors.Is(err, os.ErrNotExist) {
		return "", os.Rename(stage, data)
	} else if err != nil {
		return "", err
	}
	previous, err := os.MkdirTemp(filepath.Dir(data), filepath.Base(data)+"-pre-restore-"+timestamp()+"-")
	if err != nil {
		return "", err
	}
	old := filepath.Join(previous, "library")
	if err := os.Rename(data, old); err != nil {
		_ = os.Remove(previous)
		return "", err
	}
	if err := os.Rename(stage, data); err != nil {
		if rollbackErr := os.Rename(old, data); rollbackErr != nil {
			return "", fmt.Errorf("previous library remains at %s: %w", old, errors.Join(err, rollbackErr))
		}
		_ = os.Remove(previous)
		return "", err
	}
	return old, nil
}

func timestamp() string { return time.Now().UTC().Format("20060102T150405Z") }

func copyLibraryAssets(stage, source string) (string, error) {
	db, err := libraryDB(filepath.Join(stage, databaseName), "mode=ro&immutable=1")
	if err != nil {
		return "", err
	}
	defer db.Close()
	var identity, result string
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return "", err
	}
	if version >= 3 || version < 1 {
		if err := db.QueryRow("SELECT id FROM library_identity WHERE singleton = 1").Scan(&identity); err != nil {
			return "", err
		}
	}
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return "", err
	}
	if result != "ok" {
		return "", errors.New("backup database failed its integrity check")
	}
	if err := db.QueryRow("SELECT 1 FROM pragma_foreign_key_check LIMIT 1").Scan(&result); !errors.Is(err, sql.ErrNoRows) {
		return "", errors.New("backup database failed its foreign key check")
	}
	assets := filepath.Join(stage, "assets")
	if err := os.Mkdir(assets, 0700); err != nil {
		return "", err
	}
	rows, err := db.Query("SELECT sha256, byte_count FROM assets")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var digest string
		var size int64
		if err := rows.Scan(&digest, &size); err != nil {
			return "", err
		}
		decoded, err := hex.DecodeString(digest)
		if err != nil || len(decoded) != sha256.Size || size <= 0 || size > store.MaxImage {
			return "", errors.New("invalid asset record in backup database")
		}
		if err := copyLibraryFile(filepath.Join(source, "assets", digest), filepath.Join(assets, digest), digest, size); err != nil {
			return "", fmt.Errorf("asset %s: %w", digest, err)
		}
	}
	return identity, rows.Err()
}

func copyLibraryFile(source, path, digest string, size int64) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (digest != "" && info.Size() != size) {
		return errors.New("expected a regular file of the recorded size")
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	if digest == "" {
		if _, err := io.Copy(out, in); err != nil {
			return err
		}
	} else {
		hash := sha256.New()
		n, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(in, size+1))
		if err != nil {
			return err
		}
		if n != size || hex.EncodeToString(hash.Sum(nil)) != digest {
			return errors.New("file does not match its recorded size and SHA-256")
		}
	}
	return errors.Join(out.Sync(), out.Close())
}

package desktop_test

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

var helperBuild struct {
	sync.Once
	dir, path string
	err       error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if helperBuild.dir != "" {
		_ = os.RemoveAll(helperBuild.dir)
	}
	os.Exit(code)
}

func bundledHelper(t *testing.T) string {
	t.Helper()
	helperBuild.Do(func() {
		if helperBuild.dir, helperBuild.err = os.MkdirTemp("", "ccm-helper-"); helperBuild.err != nil {
			return
		}
		helperBuild.path = filepath.Join(helperBuild.dir, "ccm-companion")
		out, err := exec.Command("go", "build", "-o", helperBuild.path, "../../cmd/ccm-companion").CombinedOutput()
		if err != nil {
			t.Log(string(out))
			helperBuild.err = err
		}
	})
	if helperBuild.err != nil {
		t.Fatal(helperBuild.err)
	}
	return helperBuild.path
}

func freePort(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port
}

func portFree(port int) bool {
	listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return false
	}
	listener.Close()
	return true
}

func sessionOptions(t *testing.T) desktop.SessionOptions {
	t.Helper()
	root := t.TempDir()
	return desktop.SessionOptions{
		Port: freePort(t), Helper: bundledHelper(t),
		ConfigDir: filepath.Join(root, "config"), DataDir: filepath.Join(root, "data", "library"),
		LaunchAgent: filepath.Join(root, "LaunchAgents", "local.ccm-companion.plist"),
	}
}

func newSession(t *testing.T, opts desktop.SessionOptions) (*desktop.Session, *desktop.Library) {
	t.Helper()
	library := desktop.NewLibrary(nil)
	session := desktop.NewSession(library, opts)
	t.Cleanup(func() { _ = session.ServiceShutdown() })
	return session, library
}

func expect(t *testing.T, status desktop.SessionStatus, phase string) desktop.SessionStatus {
	t.Helper()
	if status.Phase != phase {
		t.Fatalf("phase = %q (%s), want %q", status.Phase, status.Message, phase)
	}
	return status
}

func fileDigest(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(data)
}

// initialize runs first-run setup and quits, leaving a paired library with one card.
func initialize(t *testing.T, opts desktop.SessionOptions) (libraryID, cardID string) {
	t.Helper()
	session, library := newSession(t, opts)
	expect(t, session.Connect(), desktop.PhaseInitialize)
	status := expect(t, session.InitializeLibrary(), desktop.PhaseReady)
	card, err := library.CreateCard(t.Context(), libraryclient.NewCard{Document: json.RawMessage(`{"name":"Saved"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	return status.LibraryID, card.ID
}

func TestFirstRunRelaunchAndOwnedCompanion(t *testing.T) {
	opts := sessionOptions(t)
	session, library := newSession(t, opts)
	if _, err := library.ListCards(t.Context(), 10, 0); err == nil {
		t.Fatal("an unconnected library returned cards")
	}
	status := expect(t, session.Connect(), desktop.PhaseInitialize)
	if status.ReadOnly {
		t.Fatalf("unexpected read-only: %s", status.Reason)
	}
	for _, path := range []string{opts.ConfigDir, filepath.Dir(opts.DataDir)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("opening the app created %s", path)
		}
	}
	if err := session.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}

	id, cardID := initialize(t, opts)
	if !portFree(opts.Port) {
		t.Fatal("the owned companion still runs after quit")
	}
	for path, mode := range map[string]os.FileMode{
		opts.ConfigDir: 0700, filepath.Join(opts.ConfigDir, "desktop.json"): 0600, filepath.Join(opts.ConfigDir, "pairing-token"): 0600,
	} {
		info, err := os.Lstat(path)
		if err != nil || info.Mode().Perm() != mode {
			t.Fatalf("%s: %v, %v", path, info, err)
		}
	}
	// Relaunch needs no further approval and keeps the edit.
	session, library = newSession(t, opts)
	status = expect(t, session.Connect(), desktop.PhaseReady)
	if status.LibraryID != id || status.Location != opts.DataDir || !strings.HasPrefix(status.Companion, "Started by this app") {
		t.Fatalf("status = %+v", status)
	}
	if card, err := library.GetCard(t.Context(), cardID); err != nil || card.Title != "Saved" {
		t.Fatalf("card = %+v, %v", card, err)
	}
	backup, err := session.Backup()
	if err != nil {
		t.Fatal(err)
	}
	if info, err := store.Inspect(backup); err != nil || info.LibraryID != id {
		t.Fatalf("backup = %+v, %v", info, err)
	}
}

func TestStartingTheBundledCompanionNeedsApproval(t *testing.T) {
	opts := sessionOptions(t)
	created, err := store.Create(opts.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	created.Close()
	database := filepath.Join(opts.DataDir, "library.sqlite3")
	before := fileDigest(t, database)

	session, library := newSession(t, opts)
	expect(t, session.Connect(), desktop.PhaseStart)
	if !portFree(opts.Port) {
		t.Fatal("the companion started without approval")
	}
	// "Open read-only" before any write access.
	status, err := session.SetReadOnly(true)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, status, desktop.PhaseStart)
	status = expect(t, session.StartCompanion(), desktop.PhaseReady)
	if !status.ReadOnly || !status.CanAllowEditing {
		t.Fatalf("status = %+v", status)
	}
	if _, err := library.ListCards(t.Context(), 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := session.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if fileDigest(t, database) != before {
		t.Fatal("read-only first run changed the database")
	}
}

func TestExistingCompanionIsReusedAndLeftRunning(t *testing.T) {
	opts := sessionOptions(t)
	id, _ := initialize(t, opts)
	existing := exec.Command(opts.Helper, "-data-dir", opts.DataDir, "-config-dir", opts.ConfigDir, "-port", strconv.Itoa(opts.Port))
	if err := existing.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = existing.Process.Kill(); _, _ = existing.Process.Wait() })
	for deadline := time.Now().Add(10 * time.Second); portFree(opts.Port); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the existing companion did not start")
		}
	}

	session, _ := newSession(t, opts)
	status := expect(t, session.Connect(), desktop.PhaseReady)
	if status.LibraryID != id || !strings.HasPrefix(status.Companion, "Existing companion") {
		t.Fatalf("status = %+v", status)
	}
	if err := session.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if portFree(opts.Port) {
		t.Fatal("quit stopped a companion that the app did not start")
	}

	// A wrong or missing token blocks editing. It does not start a competitor.
	token := filepath.Join(opts.ConfigDir, "pairing-token")
	if err := os.WriteFile(token, []byte(base64.RawURLEncoding.EncodeToString(make([]byte, 32))), 0600); err != nil {
		t.Fatal(err)
	}
	session, library := newSession(t, opts)
	expect(t, session.Connect(), desktop.PhaseRecovery)
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	status = expect(t, session.Connect(), desktop.PhaseRecovery)
	if !strings.Contains(status.Message, "pairing token") {
		t.Fatal(status.Message)
	}
	if _, err := library.ListCards(t.Context(), 10, 0); err == nil {
		t.Fatal("recovery still served cards")
	}
}

func TestChangedLibraryNeedsApproval(t *testing.T) {
	opts := sessionOptions(t)
	first, _ := initialize(t, opts)
	if err := os.RemoveAll(opts.DataDir); err != nil {
		t.Fatal(err)
	}
	// The paired library is missing. The app must not recreate it.
	session, _ := newSession(t, opts)
	expect(t, session.Connect(), desktop.PhaseRecovery)
	expect(t, session.InitializeLibrary(), desktop.PhaseRecovery)
	if _, err := os.Stat(opts.DataDir); !os.IsNotExist(err) {
		t.Fatal("the missing library was recreated")
	}

	replacement, err := store.Create(opts.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	second := replacement.LibraryID()
	replacement.Close()

	flagged := opts
	flagged.ExpectedID = first
	strict, _ := newSession(t, flagged)
	expect(t, strict.Connect(), desktop.PhaseRecovery)

	status := expect(t, session.Connect(), desktop.PhasePairing)
	if status.ExpectedID != first || status.LibraryID != second || !portFree(opts.Port) {
		t.Fatalf("status = %+v", status)
	}
	expect(t, session.ApprovePairing(first), desktop.PhasePairing)
	if config, err := desktop.LoadConfig(opts.ConfigDir); err != nil || config.LibraryID != first {
		t.Fatalf("pairing changed without approval: %+v, %v", config, err)
	}
	expect(t, session.ApprovePairing(second), desktop.PhaseReady)
	if config, err := desktop.LoadConfig(opts.ConfigDir); err != nil || config.LibraryID != second {
		t.Fatalf("config = %+v, %v", config, err)
	}
}

func TestPendingUpgradeNeedsApproval(t *testing.T) {
	opts := sessionOptions(t)
	id, _ := initialize(t, opts)
	database := filepath.Join(opts.DataDir, "library.sqlite3")
	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE conversations; DROP TABLE version_only_lorebooks; DROP TABLE card_version_state; DROP TABLE card_versions; DROP TABLE card_rating_keys; DROP TABLE card_ratings; PRAGMA user_version = 6"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	before := fileDigest(t, database)

	readOnly := opts
	readOnly.ReadOnly = true
	reader, _ := newSession(t, readOnly)
	expect(t, reader.Connect(), desktop.PhaseRecovery)
	if _, err := reader.UpgradeLibrary(true); err == nil {
		t.Fatal("read-only mode upgraded the library")
	}

	session, _ := newSession(t, opts)
	expect(t, session.Connect(), desktop.PhaseUpgrade)
	if _, err := session.UpgradeLibrary(false); err == nil {
		t.Fatal("upgrade ran without approval")
	}
	if fileDigest(t, database) != before {
		t.Fatal("startup changed a library with a pending upgrade")
	}
	backup, err := session.UpgradeLibrary(true)
	if err != nil {
		t.Fatal(err)
	}
	if status := expect(t, session.Connect(), desktop.PhaseReady); status.LibraryID != id {
		t.Fatalf("status = %+v", status)
	}
	if info, err := store.Inspect(backup); err != nil || info.State != store.StateUpgrade || info.LibraryID != id {
		t.Fatalf("backup = %+v, %v", info, err)
	}
}

func TestReadOnlyFlagAndInAppChoice(t *testing.T) {
	opts := sessionOptions(t)
	_, cardID := initialize(t, opts)
	database := filepath.Join(opts.DataDir, "library.sqlite3")
	before := fileDigest(t, database)

	flagged := opts
	flagged.ReadOnly = true
	session, library := newSession(t, flagged)
	status := expect(t, session.Connect(), desktop.PhaseReady)
	if !status.ReadOnly || status.CanAllowEditing || status.Reason != "The app started with -read-only." {
		t.Fatalf("status = %+v", status)
	}
	if _, err := session.SetReadOnly(false); err == nil {
		t.Fatal("the flag did not take precedence")
	}
	if _, err := library.SetCardRating(t.Context(), cardID, "like", ""); err == nil {
		t.Fatal("-read-only accepted a write")
	}
	if _, err := library.ListCards(t.Context(), 10, 0); err != nil {
		t.Fatal(err)
	}
	if err := session.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if fileDigest(t, database) != before {
		t.Fatal("read-only browsing changed the database")
	}
	if config, err := desktop.LoadConfig(opts.ConfigDir); err != nil || config.ReadOnly {
		t.Fatalf("the flag was saved: %+v, %v", config, err)
	}

	// The in-app choice persists. Allowing edits replaces the read-only companion.
	session, library = newSession(t, opts)
	expect(t, session.Connect(), desktop.PhaseReady)
	if status, err := session.SetReadOnly(true); err != nil || !status.ReadOnly {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if _, err := library.SetCardRating(t.Context(), cardID, "like", ""); err == nil {
		t.Fatal("in-app read-only accepted a write")
	}
	if err := session.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	session, library = newSession(t, opts)
	if status := expect(t, session.Connect(), desktop.PhaseReady); !status.ReadOnly || !status.CanAllowEditing {
		t.Fatalf("status = %+v", status)
	}
	if status, err := session.SetReadOnly(false); err != nil || status.ReadOnly || status.Phase != desktop.PhaseReady {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if _, err := library.SetCardRating(t.Context(), cardID, "like", ""); err != nil {
		t.Fatal(err)
	}
}

func TestIncompatibleCompanionsBlockEditing(t *testing.T) {
	opts := sessionOptions(t)
	id := strings.Repeat("a", 32)
	if err := os.Mkdir(opts.ConfigDir, 0700); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	if err := os.WriteFile(filepath.Join(opts.ConfigDir, "pairing-token"), []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	var version int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-CCM-Library-ID", id)
		_, _ = w.Write([]byte(`{"api_version":` + strconv.Itoa(version) + `,"card_ratings":1,"duplicate_merge":1}`))
	}))
	defer server.Close()
	opts.Port = server.Listener.Addr().(*net.TCPAddr).Port
	session, _ := newSession(t, opts)
	version = 2
	expect(t, session.Connect(), desktop.PhaseRecovery)
	version = 1 // An older build without the current capabilities.
	status := expect(t, session.Connect(), desktop.PhaseReady)
	if !status.ReadOnly || status.CanAllowEditing || !strings.Contains(status.Reason, "older") {
		t.Fatalf("status = %+v", status)
	}
}

func TestSessionRecoveryScreens(t *testing.T) {
	opts := sessionOptions(t)
	if err := os.MkdirAll(filepath.Dir(opts.LaunchAgent), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opts.LaunchAgent, nil, 0600); err != nil {
		t.Fatal(err)
	}
	session, _ := newSession(t, opts)
	if status := expect(t, session.Connect(), desktop.PhaseRecovery); !strings.Contains(status.Message, "persistent companion") {
		t.Fatal(status.Message)
	}

	missing := sessionOptions(t)
	missing.Helper = filepath.Join(t.TempDir(), "absent")
	session, _ = newSession(t, missing)
	expect(t, session.Connect(), desktop.PhaseRecovery)

	// Unsafe or invalid preferences are rejected and left unchanged.
	unsafe := sessionOptions(t)
	if err := os.Mkdir(unsafe.ConfigDir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(unsafe.ConfigDir, "desktop.json")
	for name, write := range map[string]func() error{
		"shared mode": func() error { return os.WriteFile(path, []byte(`{}`), 0644) },
		"symlink": func() error {
			target := filepath.Join(t.TempDir(), "target")
			if err := os.WriteFile(target, []byte(`{}`), 0600); err != nil {
				return err
			}
			return os.Symlink(target, path)
		},
		"unknown field": func() error { return os.WriteFile(path, []byte(`{"token":"x"}`), 0600) },
		"trailing data": func() error { return os.WriteFile(path, []byte(`{}{}`), 0600) },
	} {
		_ = os.Remove(path)
		if err := write(); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(path)
		session, _ = newSession(t, unsafe)
		expect(t, session.Connect(), desktop.PhaseRecovery)
		if _, err := session.SetReadOnly(false); err == nil {
			t.Fatalf("%s: the preference was replaced", name)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(after, before) {
			t.Fatalf("%s: the file changed", name)
		}
	}
}

// The API also rejects writes, so another client cannot use a read-only companion to write.
func TestReadOnlyCompanionAPI(t *testing.T) {
	dir := t.TempDir()
	writer, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	writer.Close()
	db, err := store.OpenReadOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	handler := api.New(db, "127.0.0.1:1", "", "secret", nil)
	call := func(method, path string) int {
		request := httptest.NewRequest(method, "http://127.0.0.1:1"+path, strings.NewReader(`{}`))
		request.Header.Set("Authorization", "Bearer secret")
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response.Code
	}
	for _, write := range [][2]string{
		{"POST", "/v1/assets"}, {"POST", "/v1/site-covers"}, {"POST", "/v1/cards"}, {"PATCH", "/v1/cards/x"},
		{"DELETE", "/v1/cards/x"}, {"PUT", "/v1/cards/x/rating"}, {"POST", "/v1/imports"}, {"POST", "/v1/site-imports"},
		{"POST", "/v1/site-documents"}, {"POST", "/v1/lorebooks"}, {"POST", "/v1/duplicate-cards/merge"},
		{"POST", "/v1/cards/x/gallery/remove"}, {"PUT", "/v1/migration/ardia/cards/x"},
	} {
		if got := call(write[0], write[1]); got != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403", write[0], write[1], got)
		}
	}
	if got := call("GET", "/v1/cards"); got != http.StatusOK {
		t.Errorf("GET /v1/cards = %d", got)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, "assets")); err != nil || len(entries) != 0 {
		t.Fatalf("a rejected upload left files: %v, %v", entries, err)
	}
}

func TestTargetFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"-read-only"}, false},
		{[]string{"-port", "1234"}, true},
		{[]string{"-data-dir", "/tmp/x"}, true},
		{[]string{"-library-id", "a"}, true},
		{[]string{"-config-dir", "/tmp/x", "-port", "1234"}, false},
	} {
		flags := flag.NewFlagSet("test", flag.ContinueOnError)
		flags.Bool("read-only", false, "")
		for _, name := range []string{"port", "data-dir", "library-id", "config-dir"} {
			flags.String(name, "", "")
		}
		if err := flags.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		if got := desktop.TransientTarget(flags); got != tc.want {
			t.Errorf("%v = %v, want %v", tc.args, got, tc.want)
		}
	}
}

func TestFlagTargetsNeverRewriteThePreference(t *testing.T) {
	opts := sessionOptions(t)
	paired := strings.Repeat("b", 32)
	if err := desktop.SaveConfig(opts.ConfigDir, desktop.Config{LibraryID: paired, ManagedCompanion: true}); err != nil {
		t.Fatal(err)
	}
	preference := filepath.Join(opts.ConfigDir, "desktop.json")
	before := fileDigest(t, preference)
	opts.Transient = true
	session, _ := newSession(t, opts)
	// The saved pairing and approval belong to the default target.
	expect(t, session.Connect(), desktop.PhaseInitialize)
	expect(t, session.InitializeLibrary(), desktop.PhaseReady)
	if status, err := session.SetReadOnly(true); err != nil || !status.ReadOnly || status.Phase != desktop.PhaseReady {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if status, err := session.SetReadOnly(false); err != nil || status.ReadOnly || status.Phase != desktop.PhaseReady {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if fileDigest(t, preference) != before {
		t.Fatal("a flag target rewrote the saved preference")
	}
}

func TestNormalSessionLeavesLibraryContentUnchanged(t *testing.T) {
	opts := sessionOptions(t)
	_, cardID := initialize(t, opts)
	database := filepath.Join(opts.DataDir, "library.sqlite3")
	before := fileDigest(t, database)
	session, library := newSession(t, opts)
	if status := expect(t, session.Connect(), desktop.PhaseReady); status.ReadOnly {
		t.Fatal(status.Reason)
	}
	ctx := t.Context()
	if _, err := library.ListCards(ctx, 10, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := library.GetCard(ctx, cardID); err != nil {
		t.Fatal(err)
	}
	if _, err := library.ListLorebooks(ctx, 10, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := library.ScanDuplicates(ctx); err != nil {
		t.Fatal(err)
	}
	if err := session.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	if fileDigest(t, database) != before {
		t.Fatal("an ordinary read-write session changed the library without an edit")
	}
}

// Kill the companion during writes. Every confirmed write must survive.
func TestInterruptedWritesLeaveRecoverableData(t *testing.T) {
	opts := sessionOptions(t)
	initialize(t, opts)
	companion := exec.Command(opts.Helper, "-data-dir", opts.DataDir, "-config-dir", opts.ConfigDir, "-port", strconv.Itoa(opts.Port))
	if err := companion.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = companion.Process.Kill() })
	for deadline := time.Now().Add(10 * time.Second); portFree(opts.Port); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the companion did not start")
		}
	}
	session, library := newSession(t, opts)
	expect(t, session.Connect(), desktop.PhaseReady)
	ctx := t.Context()

	// Leave one asset upload half sent.
	body, upload := io.Pipe()
	uploaded := make(chan error, 1)
	go func() {
		_, err := desktop.ClientOf(library).PutAsset(ctx, "application/json", body)
		uploaded <- err
	}()
	if _, err := upload.Write([]byte(`{"name":"Half`)); err != nil {
		t.Fatal(err)
	}
	var confirmed []string
	killed := make(chan struct{})
	for i := 0; ; i++ {
		if i == 20 {
			go func() { defer close(killed); _ = companion.Process.Kill() }()
		}
		card, err := library.CreateCard(ctx, libraryclient.NewCard{Document: json.RawMessage(`{"name":"Card"}`)})
		if err != nil {
			break
		}
		confirmed = append(confirmed, card.ID)
	}
	<-killed
	_, _ = companion.Process.Wait()
	_ = upload.CloseWithError(io.ErrUnexpectedEOF)
	if err := <-uploaded; err == nil {
		t.Fatal("the interrupted upload reported success")
	}

	recovered, err := store.OpenExisting(opts.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range confirmed {
		if _, err := recovered.GetCard(ctx, id); err != nil {
			t.Fatalf("a confirmed card was lost: %v", err)
		}
	}
	if err := recovered.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(opts.DataDir, "library.sqlite3"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var integrity string
	var assets int
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity = %q, %v", integrity, err)
	}
	if err := db.QueryRow("SELECT count(*) FROM assets").Scan(&assets); err != nil || assets != 0 {
		t.Fatalf("a partial asset was recorded: %d, %v", assets, err)
	}
}

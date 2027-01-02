package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
	"github.com/atayarani/desktop-kit/companion"
)

// Session phases. Only PhaseReady shows the library.
const (
	PhaseReady      = "ready"
	PhaseInitialize = "initialize"
	PhaseStart      = "start"
	PhaseUpgrade    = "upgrade"
	PhasePairing    = "pairing"
	PhaseRecovery   = "recovery"
)

type SessionOptions struct {
	Port      int
	ConfigDir string
	DataDir   string
	// ExpectedID and ReadOnly come from flags. They are never saved.
	ExpectedID string
	ReadOnly   bool
	// Transient is set for a target from flags. The saved preference is not
	// rewritten, and its pairing and approval do not apply to that target.
	Transient bool
	// Helper is the bundled ccm-companion. LaunchAgent is the persistent service file.
	Helper      string
	LaunchAgent string
}

// SessionStatus is what the web view shows. It never holds the pairing token.
type SessionStatus struct {
	Phase   string `json:"phase"`
	Message string `json:"message"`
	// ReadOnly and Reason describe the write mode. CanAllowEditing is false
	// when only a restart or a new companion can change it.
	ReadOnly        bool   `json:"readOnly"`
	Reason          string `json:"reason"`
	CanAllowEditing bool   `json:"canAllowEditing"`
	LibraryID       string `json:"libraryID"`
	ExpectedID      string `json:"expectedID"`
	Location        string `json:"location"`
	Companion       string `json:"companion"`
}

// Session connects the desktop to one companion for the lifetime of the app.
type Session struct {
	mu      sync.Mutex
	opts    SessionOptions
	library *Library
	config  Config
	status  SessionStatus
	child   *child
	// loaded marks that a transient config is now held in memory.
	loaded bool
}

func NewSession(library *Library, opts SessionOptions) *Session {
	return &Session{library: library, opts: opts}
}

// UserDirectory resolves an application XDG directory. A relative XDG value is unset.
func UserDirectory(override, variable, fallback string) (string, error) {
	if override != "" {
		return filepath.Abs(override)
	}
	base := os.Getenv(variable)
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", fmt.Errorf("set HOME or %s to an absolute path", variable)
		}
		base = filepath.Join(home, fallback)
	}
	return filepath.Join(base, "character-card-manager"), nil
}

// Connect connects once. Later calls return the current state, or retry after a failure.
func (s *Session) Connect() SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Phase != PhaseReady {
		s.connect()
	}
	return s.status
}

// StartCompanion records the approval to run the bundled companion.
func (s *Session) StartCompanion() SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Phase == PhaseStart {
		s.config.ManagedCompanion = true
		s.connect()
	}
	return s.status
}

// InitializeLibrary creates a new, empty library after an explicit request.
func (s *Session) InitializeLibrary() SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Phase != PhaseInitialize || s.readOnlyRequested() {
		return s.status
	}
	// Check again. The screen can be old.
	s.connect()
	if s.status.Phase != PhaseInitialize {
		return s.status
	}
	if _, err := s.helper("init"); err != nil {
		s.fail("Could not create the library. %v", err)
		return s.status
	}
	s.config.ManagedCompanion = true
	s.connect()
	return s.status
}

// UpgradeLibrary changes the schema only after approval and a verified backup.
// It returns the backup directory.
func (s *Session) UpgradeLibrary(approved bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !approved {
		return "", errors.New("approve the upgrade first")
	}
	if s.readOnlyRequested() {
		return "", libraryclient.ErrReadOnly
	}
	if s.status.Phase != PhaseUpgrade {
		return "", errors.New("the library does not need an upgrade")
	}
	s.connect()
	if s.status.Phase != PhaseUpgrade {
		return "", errors.New(s.status.Message)
	}
	backup, err := s.helper("migrate")
	if err != nil {
		return "", err
	}
	s.config.ManagedCompanion = true
	s.connect()
	return backup, nil
}

// ApprovePairing replaces the remembered library with the one on screen.
func (s *Session) ApprovePairing(libraryID string) SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Phase != PhasePairing || libraryID != s.status.LibraryID {
		return s.status
	}
	config := s.config
	config.LibraryID = libraryID
	if err := s.save(config); err != nil {
		s.fail("Could not save the pairing. %v", err)
		return s.status
	}
	s.connect()
	return s.status
}

// SetReadOnly saves the in-app choice. The -read-only flag takes precedence.
func (s *Session) SetReadOnly(readOnly bool) (SessionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.opts.ReadOnly && !readOnly {
		return s.status, errors.New("the app started with -read-only. Start it without that flag to edit")
	}
	config, err := s.load()
	if err != nil {
		return s.status, err
	}
	config.ReadOnly = readOnly
	if err := s.save(config); err != nil {
		return s.status, err
	}
	s.config.ReadOnly = readOnly
	client := s.library.client.Load()
	switch {
	case s.status.Phase != PhaseReady:
		s.connect()
	case !readOnly && s.child != nil && s.child.readOnly:
		s.connect() // Replace the read-only companion that this app started.
	default:
		s.use(client)
	}
	return s.status, nil
}

// Backup writes a verified snapshot with its assets and returns the directory.
func (s *Session) Backup() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.Phase != PhaseReady {
		return "", errors.New("connect to the library before a backup")
	}
	info, err := s.inspect()
	if err != nil {
		return "", err
	}
	if info.LibraryID != s.status.LibraryID {
		return "", fmt.Errorf("the companion's library is not at %s. Back it up with ccm-companion -data-dir", s.opts.DataDir)
	}
	return s.helper("backup")
}

// ServiceShutdown stops only the companion that this app started.
func (s *Session) ServiceShutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopChild()
	return nil
}

func (s *Session) load() (Config, error) {
	if s.opts.Transient && s.loaded {
		return s.config, nil
	}
	config, err := LoadConfig(s.opts.ConfigDir)
	if s.opts.Transient {
		// Only the read-only choice carries over, because it is the safe one.
		config = Config{ReadOnly: config.ReadOnly}
		s.loaded = err == nil
	}
	return config, err
}

func (s *Session) save(config Config) error {
	if s.opts.Transient {
		s.config, s.loaded = config, true
		return nil
	}
	return SaveConfig(s.opts.ConfigDir, config)
}

func (s *Session) readOnlyRequested() bool { return s.opts.ReadOnly || s.config.ReadOnly }

func (s *Session) set(phase, format string, args ...any) {
	s.status.Phase = phase
	s.status.Message = fmt.Sprintf(format, args...)
}

func (s *Session) fail(format string, args ...any) { s.set(PhaseRecovery, format, args...) }

// reset starts a fresh attempt and reads the saved preference.
func (s *Session) reset() bool {
	s.stopChild()
	s.library.client.Store(nil)
	s.status = SessionStatus{Location: s.opts.DataDir}
	config, err := s.load()
	// Keep an approval given during this session until the save succeeds.
	config.ManagedCompanion = config.ManagedCompanion || s.config.ManagedCompanion
	s.config = config
	s.mode(nil)
	if err != nil {
		s.fail("%v. Fix or remove that file, then select Try again.", err)
		return false
	}
	return true
}

func (s *Session) token() (string, error) {
	data, err := companion.ReadPrivateFile(filepath.Join(s.opts.ConfigDir, "pairing-token"), 128)
	return string(data), err
}

func (s *Session) dial() (*libraryclient.Client, error) {
	token, err := s.token()
	if err != nil {
		return nil, fmt.Errorf("could not read the pairing token in %s: %w", s.opts.ConfigDir, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := libraryclient.Connect(ctx, s.opts.Port, token, "")
	if err != nil {
		return nil, err
	}
	// An older companion may not have an archive token. Keep core access working.
	if archive, err := companion.ReadPrivateFile(filepath.Join(s.opts.ConfigDir, "archive-token"), 128); err == nil {
		if withArchive, err := client.WithArchiveToken(string(archive)); err == nil {
			client = withArchive
		}
	}
	return client, nil
}

// expected is the library that the user paired, if any.
func (s *Session) expected() string {
	if s.opts.ExpectedID != "" {
		return s.opts.ExpectedID
	}
	return s.config.LibraryID
}

// pair reports whether id is acceptable. Otherwise it asks for approval.
func (s *Session) pair(id string) bool {
	want := s.expected()
	if want == "" || want == id {
		return true
	}
	s.status.LibraryID, s.status.ExpectedID = id, want
	if s.opts.ExpectedID != "" {
		s.fail("The library %s is not the library %s that -library-id requires.", id, want)
	} else {
		s.set(PhasePairing, "This is a different library from the one you used before. Approve it only if you expect the change.")
	}
	return false
}

func (s *Session) connect() {
	if !s.reset() {
		return
	}
	if s.opts.Port < 1 || s.opts.Port > 65535 {
		s.fail("The companion port must be between 1 and 65535.")
		return
	}
	listener, err := companion.ListenLoopback(s.opts.Port)
	if err != nil {
		s.connectExisting()
		return
	}
	_ = listener.Close()

	// Nothing serves the port. Do not compete with a persistent service.
	if s.opts.LaunchAgent != "" {
		if _, err := os.Lstat(s.opts.LaunchAgent); !errors.Is(err, os.ErrNotExist) {
			s.fail("A persistent companion is installed (%s) but does not answer on port %d. Start it, then select Try again. Run make status and make logs for details. If an upgrade is pending, run make migrate first.", s.opts.LaunchAgent, s.opts.Port)
			return
		}
	}
	if info, err := os.Stat(s.opts.Helper); err != nil || info.IsDir() {
		s.fail("No companion answers on port %d, and this copy has no bundled companion. Install the app from the disk image, or start ccm-companion.", s.opts.Port)
		return
	}
	info, err := s.inspect()
	if err != nil {
		s.fail("Could not read the library at %s. %v", s.opts.DataDir, err)
		return
	}
	switch info.State {
	case store.StateMissing:
		switch {
		case s.expected() != "":
			s.fail("The paired library %s is not at %s. It was not recreated. Restore a backup or reconnect its disk, then select Try again.", s.expected(), s.opts.DataDir)
		case s.readOnlyRequested():
			s.fail("There is no library at %s. Allow editing to create one.", s.opts.DataDir)
		default:
			s.set(PhaseInitialize, "No library exists at %s. Create a new, empty library only if you do not have one elsewhere.", s.opts.DataDir)
		}
		return
	case store.StateNewer:
		s.fail("A newer app created this library. Update Character Cabinet.")
		return
	case store.StateInvalid:
		s.fail("The library database at %s is empty or damaged. Restore a backup.", s.opts.DataDir)
		return
	}
	// Libraries older than schema v3 have no identity yet.
	if info.LibraryID != "" && !s.pair(info.LibraryID) {
		return
	}
	if info.State == store.StateUpgrade {
		if s.readOnlyRequested() {
			s.fail("This library needs an upgrade. The app does not upgrade it in read-only mode.")
		} else {
			s.set(PhaseUpgrade, "This library uses schema version %d and needs an upgrade. The app first makes and test-restores a backup. Older app builds cannot open the upgraded library.", info.Version)
		}
		return
	}
	if !s.config.ManagedCompanion {
		s.set(PhaseStart, "No companion is running. Character Cabinet can start its bundled companion while the app is open, and stop it when you quit.")
		return
	}
	if err := s.startChild(s.readOnlyRequested()); err != nil {
		s.fail("The bundled companion did not start. %v", err)
		return
	}
	client, err := s.dial()
	if err != nil {
		s.stopChild()
		s.fail("Could not connect to the bundled companion. %v", err)
		return
	}
	s.ready(client, "Started by this app. It stops when you quit.")
}

func (s *Session) connectExisting() {
	client, err := s.dial()
	if err != nil {
		s.fail("Something uses port %d, but it is not a companion that this app can verify. The app did not change or replace it. %v", s.opts.Port, err)
		return
	}
	if s.pair(client.LibraryID()) {
		s.ready(client, fmt.Sprintf("Existing companion on port %d. It keeps running when you quit.", s.opts.Port))
	}
}

func (s *Session) ready(client *libraryclient.Client, source string) {
	if s.opts.ExpectedID == "" {
		s.config.LibraryID = client.LibraryID()
	}
	if err := s.save(s.config); err != nil {
		s.stopChild()
		s.fail("Could not save the settings. %v", err)
		return
	}
	s.set(PhaseReady, "")
	s.status.LibraryID, s.status.Companion = client.LibraryID(), source
	s.status.Location = "Owned by the companion (location not verified)"
	if info, err := s.inspect(); err == nil && info.LibraryID == client.LibraryID() {
		s.status.Location = s.opts.DataDir
	}
	s.use(client)
}

// use publishes the client with the current write mode.
func (s *Session) use(client *libraryclient.Client) {
	// Start from a writable copy. The mode can have changed.
	writable := client.Writable()
	if s.mode(writable) {
		writable = writable.ReadOnly()
	}
	s.library.client.Store(writable)
}

// mode sets the indicator and reports whether the session is read-only.
func (s *Session) mode(client *libraryclient.Client) bool {
	reason, allow := "", false
	switch {
	case s.opts.ReadOnly:
		reason = "The app started with -read-only."
	case client != nil && client.ServerReadOnly() && (s.child == nil || !s.child.readOnly):
		reason = "The running companion is read-only."
	case client != nil && !client.ServerReadOnly() && !client.EditingSupported():
		reason = "The running companion is older than this app. Update and restart it to edit."
	case s.config.ReadOnly:
		reason, allow = "You chose read-only.", true
	}
	s.status.ReadOnly, s.status.Reason, s.status.CanAllowEditing = reason != "", reason, allow
	return reason != ""
}

// helper runs one bundled companion command and returns its output.
func (s *Session) helper(command string) (string, error) {
	cmd := exec.Command(s.opts.Helper, "-data-dir", s.opts.DataDir, "-port", strconv.Itoa(s.opts.Port), command)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("companion %s: %w: %s", command, err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func (s *Session) inspect() (store.Info, error) {
	var info store.Info
	out, err := s.helper("status")
	if err == nil {
		err = json.Unmarshal([]byte(out), &info)
	}
	return info, err
}

// child is the companion process that this app owns.
type child struct {
	cmd      *exec.Cmd
	stdin    io.Closer
	done     chan struct{}
	readOnly bool
}

func (s *Session) startChild(readOnly bool) error {
	args := []string{"-data-dir", s.opts.DataDir, "-config-dir", s.opts.ConfigDir, "-port", strconv.Itoa(s.opts.Port), "-exit-with-stdin"}
	if readOnly {
		args = append(args, "-read-only")
	}
	cmd := exec.Command(s.opts.Helper, args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	c := &child{cmd: cmd, stdin: stdin, done: make(chan struct{}), readOnly: readOnly}
	// The companion logs its address only after it holds the port and the library.
	ready := make(chan error, 1)
	go func() {
		defer close(c.done)
		var last string
		started := false
		lines := bufio.NewScanner(stderr)
		for lines.Scan() {
			last = lines.Text()
			if !started && strings.Contains(last, "CCM data API on ") {
				started = true
				ready <- nil
			}
		}
		_, _ = io.Copy(io.Discard, stderr)
		err := cmd.Wait()
		if !started {
			ready <- fmt.Errorf("%s (%v)", last, err)
		}
	}()
	select {
	case err = <-ready:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		err = errors.New("timed out")
	}
	if err != nil {
		_ = stdin.Close()
		<-c.done
		return err
	}
	s.child = c
	return nil
}

func (s *Session) stopChild() {
	if s.child == nil {
		return
	}
	_ = s.child.stdin.Close()
	select {
	case <-s.child.done:
	case <-time.After(12 * time.Second):
		_ = s.child.cmd.Process.Kill()
		<-s.child.done
	}
	s.child = nil
}

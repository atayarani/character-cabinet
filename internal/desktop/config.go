package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/atayarani/desktop-kit/companion"
)

const configName = "desktop.json"

// Config is the saved Finder preference. It holds no credentials.
type Config struct {
	LibraryID string `json:"libraryID,omitempty"`
	// ManagedCompanion records the approval to start the bundled companion.
	ManagedCompanion bool `json:"managedCompanion,omitempty"`
	ReadOnly         bool `json:"readOnly,omitempty"`
}

// TransientTarget reports a target flag that would change the default saved
// preference. A separate -config-dir has its own preference.
func TransientTarget(flags *flag.FlagSet) bool {
	set := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
	return !set["config-dir"] && (set["port"] || set["data-dir"] || set["library-id"])
}

// privateDirectory rejects a link and a directory that other users can access.
func privateDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 || !ok || int(stat.Uid) != os.Getuid() {
		return fmt.Errorf("%s must be your own directory with mode 0700", dir)
	}
	return nil
}

// LoadConfig returns an empty Config when no preference exists.
func LoadConfig(dir string) (Config, error) {
	var config Config
	path := filepath.Join(dir, configName)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return config, nil
	}
	if err := privateDirectory(dir); err != nil {
		return config, err
	}
	data, err := companion.ReadPrivateFile(path, 4<<10)
	if err != nil {
		return config, fmt.Errorf("unsafe %s: %w", path, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	err = decoder.Decode(&config)
	if err == nil {
		if _, extra := decoder.Token(); extra != io.EOF {
			err = errors.New("unexpected data after the settings")
		}
	}
	if err != nil {
		return Config{}, fmt.Errorf("invalid %s: %w", path, err)
	}
	return config, nil
}

// SaveConfig replaces the preference atomically with a mode 0600 file.
func SaveConfig(dir string, config Config) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := privateDirectory(dir); err != nil {
		return err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".desktop-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, configName))
}

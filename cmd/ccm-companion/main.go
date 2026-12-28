// ccm-companion runs the local Character Card Manager data API.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/atayarani/character-cabinet/internal/api"
	"github.com/atayarani/character-cabinet/internal/concepts"
	"github.com/atayarani/character-cabinet/internal/store"
	"github.com/atayarani/desktop-kit/companion"
)

func main() {
	dataDir := flag.String("data-dir", "", "library directory (default: $XDG_DATA_HOME/character-card-manager or ~/.local/share/character-card-manager)")
	configDir := flag.String("config-dir", "", "pairing token directory (default: $XDG_CONFIG_HOME/character-card-manager or ~/.config/character-card-manager)")
	port := flag.Int("port", 8765, "loopback port; 0 selects a free port")
	origin := flag.String("origin", "", "exact chrome-extension:// origin to allow; omit for CLI-only use")
	conceptModel := flag.String("concepts-model", "", "local EmbeddingGemma 2 GGUF path; omit to disable Similar concepts")
	conceptRunner := flag.String("concepts-llama-server", "llama-server", "llama-server executable for Similar concepts")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: ccm-companion [flags] [backup | restore BACKUP_DIRECTORY]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 0 {
		if err := libraryFiles(*dataDir, *port, flag.Args()); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := run(*dataDir, *configDir, *port, *origin, *conceptModel, *conceptRunner); err != nil {
		log.Fatal(err)
	}
}

func appDirectory(override, variable, homeFallback string) (string, error) {
	if override != "" {
		return filepath.Abs(override)
	}
	base := os.Getenv(variable)
	// The XDG spec treats relative base directories as unset.
	if !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return "", fmt.Errorf("cannot resolve the home directory: set %s to an absolute path or pass a directory flag", variable)
		}
		base = filepath.Join(home, homeFallback)
	}
	return filepath.Join(base, "character-card-manager"), nil
}

func run(dataOverride, configOverride string, port int, origin, conceptModel, conceptRunner string) error {
	dataDir, err := appDirectory(dataOverride, "XDG_DATA_HOME", ".local/share")
	if err != nil {
		return err
	}
	configDir, err := appDirectory(configOverride, "XDG_CONFIG_HOME", ".config")
	if err != nil {
		return err
	}
	if origin != "" && !companion.ValidExtensionOrigin(origin) {
		return errors.New("-origin must be an exact chrome-extension:// origin with no trailing slash")
	}
	listener, err := companion.ListenLoopback(port)
	if err != nil {
		return err
	}
	defer listener.Close()
	db, err := store.Open(dataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return err
	}
	tokenPath := filepath.Join(configDir, "pairing-token")
	token, err := pairingToken(tokenPath)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var similarConcepts func(string) []store.CardSummary
	if conceptModel != "" {
		index := concepts.New(db, dataDir, conceptRunner, conceptModel)
		similarConcepts = index.Similar
		worker, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			index.Run(worker)
		}()
		defer func() { cancel(); <-done }()
	}
	host := listener.Addr().String()
	srv := &http.Server{
		Handler:           api.New(db, host, origin, token, similarConcepts),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       2 * time.Minute,
		WriteTimeout:      2 * time.Minute,
		IdleTimeout:       30 * time.Second,
	}
	log.Printf("CCM data API on http://%s; library: %s; pairing token file: %s", host, dataDir, tokenPath)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(listener) }()
	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	deadline, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(deadline); err != nil {
		_ = srv.Close()
		return err
	}
	return nil
}

func pairingToken(path string) (string, error) {
	data, err := companion.ReadPrivateFile(path, 128)
	if err == nil {
		token := strings.TrimSpace(string(data))
		if decoded, err := base64.RawURLEncoding.DecodeString(token); err != nil || len(decoded) != 32 {
			return "", errors.New("invalid existing pairing-token file")
		}
		return token, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var key [32]byte
	rand.Read(key[:])
	token := base64.RawURLEncoding.EncodeToString(key[:])
	staged, err := os.CreateTemp(filepath.Dir(path), ".pairing-")
	if err != nil {
		return "", err
	}
	defer os.Remove(staged.Name())
	if _, err := fmt.Fprintln(staged, token); err != nil {
		staged.Close()
		return "", err
	}
	if err := staged.Close(); err != nil {
		return "", err
	}
	if err := os.Link(staged.Name(), path); err != nil {
		if errors.Is(err, os.ErrExist) {
			return pairingToken(path)
		}
		return "", err
	}
	return token, nil
}

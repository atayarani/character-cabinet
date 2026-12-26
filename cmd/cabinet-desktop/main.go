//go:build desktop

// cabinet-desktop runs the Character Cabinet desktop app.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/desktop-kit/companion"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed web
var frontend embed.FS

func main() {
	port := flag.Int("port", 8765, "local companion port")
	config := flag.String("config-dir", "", "directory containing the companion pairing-token")
	expectedID := flag.String("library-id", "", "expected companion library ID, from a previous connection")
	flag.Parse()
	if err := run(*port, *config, *expectedID); err != nil {
		log.Fatal(err)
	}
}

func readToken(config string) (string, error) {
	if config == "" {
		base := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(base) {
			home, err := os.UserHomeDir()
			if err != nil || !filepath.IsAbs(home) {
				return "", errors.New("set an absolute XDG_CONFIG_HOME or pass -config-dir")
			}
			base = filepath.Join(home, ".config")
		}
		config = filepath.Join(base, "character-card-manager")
	}
	data, err := companion.ReadPrivateFile(filepath.Join(config, "pairing-token"), 128)
	return string(data), err
}

func run(port int, config, expectedID string) error {
	token, err := readToken(config)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	client, err := libraryclient.Connect(ctx, port, token, expectedID)
	cancel()
	if err != nil {
		return err
	}
	web, err := fs.Sub(frontend, "web")
	if err != nil {
		return err
	}
	app := application.New(application.Options{
		Name: "Character Cabinet",
		Services: []application.Service{
			application.NewServiceWithOptions(desktop.NewLibrary(client), application.ServiceOptions{Route: desktop.AssetRoute}),
			application.NewService(&FileImporter{client: client}),
		},
		Assets: application.AssetOptions{Handler: application.BundledAssetFileServer(web)},
		Mac:    application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Character Cabinet",
		URL:       "/",
		Width:     1120,
		Height:    800,
		MinWidth:  440,
		MinHeight: 460,
	})
	return app.Run()
}

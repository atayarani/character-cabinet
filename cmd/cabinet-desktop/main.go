//go:build desktop

// cabinet-desktop runs the Character Cabinet desktop app.
package main

import (
	"embed"
	"flag"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/atayarani/character-cabinet/internal/desktop"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed web
var frontend embed.FS

func main() {
	port := flag.Int("port", 8765, "local companion port")
	config := flag.String("config-dir", "", "directory containing the companion pairing-token")
	data := flag.String("data-dir", "", "library directory for the bundled companion and backups")
	expectedID := flag.String("library-id", "", "expected companion library ID, from a previous connection")
	readOnly := flag.Bool("read-only", false, "browse without changing the library")
	flag.Parse()
	if flag.NArg() != 0 {
		log.Fatal("unexpected arguments")
	}
	opts := desktop.SessionOptions{Port: *port, ConfigDir: *config, DataDir: *data, ExpectedID: *expectedID, ReadOnly: *readOnly}
	opts.Transient = desktop.TransientTarget(flag.CommandLine)
	if err := run(opts); err != nil {
		log.Fatal(err)
	}
}

func run(opts desktop.SessionOptions) error {
	var err error
	if opts.ConfigDir, err = desktop.UserDirectory(opts.ConfigDir, "XDG_CONFIG_HOME", ".config"); err != nil {
		return err
	}
	if opts.DataDir, err = desktop.UserDirectory(opts.DataDir, "XDG_DATA_HOME", ".local/share"); err != nil {
		return err
	}
	if executable, err := os.Executable(); err == nil {
		opts.Helper = filepath.Join(filepath.Dir(executable), "..", "Helpers", "ccm-companion")
	}
	if home, err := os.UserHomeDir(); err == nil {
		opts.LaunchAgent = filepath.Join(home, "Library", "LaunchAgents", "local.ccm-companion.plist")
	}
	web, err := fs.Sub(frontend, "web")
	if err != nil {
		return err
	}
	// The web view connects through the session, so a failure shows a recovery screen.
	library := desktop.NewLibrary(nil)
	session := desktop.NewSession(library, opts)
	defer session.ServiceShutdown()
	app := application.New(application.Options{
		Name: "Character Cabinet",
		Services: []application.Service{
			application.NewServiceWithOptions(library, application.ServiceOptions{Route: desktop.AssetRoute}),
			application.NewService(session),
			application.NewService(&FileImporter{library: library}),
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

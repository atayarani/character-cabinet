//go:build desktop

package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"

	"github.com/wailsapp/wails/v3/pkg/application"
)

type FileImporter struct {
	library *desktop.Library
}

func (i *FileImporter) ImportFiles(ctx context.Context, kind string) ([]desktop.FileImportResult, error) {
	var label, pattern, message string
	switch kind {
	case "card":
		label, pattern, message = "Character cards", "*.png;*.apng;*.json", "Select PNG, APNG, or JSON character cards."
	case "lorebook":
		label, pattern, message = "Lorebooks", "*.json", "Select standalone JSON lorebooks."
	default:
		return nil, errors.New("select cards or lorebooks to import")
	}
	client := desktop.ClientOf(i.library)
	if client.IsReadOnly() {
		return nil, libraryclient.ErrReadOnly
	}
	dialog := application.Get().Dialog.OpenFile().
		SetTitle("Import "+label).
		SetMessage(message).
		SetButtonText("Import").
		AddFilter(label, pattern)
	if window, ok := ctx.Value(application.WindowKey).(application.Window); ok {
		dialog.AttachToWindow(window)
	}
	paths, err := dialog.PromptForMultipleSelection()
	if err != nil {
		return nil, err
	}
	// Read the client again. The mode can change while the picker is open.
	return desktop.ImportFiles(ctx, desktop.ClientOf(i.library), kind, paths), nil
}

func (i *FileImporter) ExportPNG(ctx context.Context, id string) (bool, error) {
	client := desktop.ClientOf(i.library)
	card, err := client.GetCard(ctx, id)
	if err != nil {
		return false, err
	}
	title := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, card.Title)
	name := []rune(strings.Trim(title, " ."))
	if len(name) == 0 {
		name = []rune("Character")
	}
	dialog := application.Get().Dialog.SaveFile().
		SetFilename(string(name[:min(len(name), 60)])+".png").
		SetMessage("Export the saved card as a PNG.").
		SetButtonText("Export").
		AddFilter("PNG card", "*.png")
	if window, ok := ctx.Value(application.WindowKey).(application.Window); ok {
		dialog.AttachToWindow(window)
	}
	path, err := dialog.PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	if !strings.EqualFold(filepath.Ext(path), ".png") {
		return false, errors.New("choose a filename that ends in .png")
	}
	err = desktop.ExportCardPNG(ctx, client, id, path)
	return err == nil, err
}

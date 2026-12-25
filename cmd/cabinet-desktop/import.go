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
	client *libraryclient.Client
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
	return desktop.ImportFiles(ctx, i.client, kind, paths), nil
}

func (i *FileImporter) ExportPNG(ctx context.Context, id string) (bool, error) {
	card, err := i.client.GetCard(ctx, id)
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
	err = desktop.ExportCardPNG(ctx, i.client, id, path)
	return err == nil, err
}

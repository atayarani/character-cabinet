//go:build desktop

package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/atayarani/character-cabinet/internal/desktop"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"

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

// PreviewConversationFile reads only a file selected in the native picker.
func (i *FileImporter) PreviewConversationFile(ctx context.Context) (*store.Conversation, error) {
	dialog := application.Get().Dialog.OpenFile().
		SetTitle("Preview conversation").
		SetMessage("Select a JSONL chat or text file.").
		SetButtonText("Preview").
		AddFilter("Conversation", "*.jsonl;*.txt")
	if window, ok := ctx.Value(application.WindowKey).(application.Window); ok {
		dialog.AttachToWindow(window)
	}
	path, err := dialog.PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("could not open the selected file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("select a readable regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, store.MaxDocument+1))
	if err != nil {
		return nil, errors.New("could not read the selected file")
	}
	if len(data) > store.MaxDocument {
		return nil, errors.New("the selected file is too large")
	}
	conversation, err := desktop.ParseConversation(data)
	if err != nil {
		return nil, err
	}
	if conversation.Title == "" {
		name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		if utf8.ValidString(name) {
			conversation.Title = name
		}
	}
	return &conversation, nil
}

func (i *FileImporter) ExportPNG(ctx context.Context, id string) (bool, error) {
	return i.export(ctx, id, ".png")
}

func (i *FileImporter) ExportCharX(ctx context.Context, id string) (bool, error) {
	return i.export(ctx, id, ".charx")
}

func (i *FileImporter) export(ctx context.Context, id, extension string) (bool, error) {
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
	label := "PNG card"
	message := "Export the saved card as a PNG."
	if extension == ".charx" {
		label = "CharX character"
		message = "Export the saved character and gallery as CharX."
	}
	dialog := application.Get().Dialog.SaveFile().
		SetFilename(string(name[:min(len(name), 60)])+extension).
		SetMessage(message).
		SetButtonText("Export").
		AddFilter(label, "*"+extension)
	if window, ok := ctx.Value(application.WindowKey).(application.Window); ok {
		dialog.AttachToWindow(window)
	}
	path, err := dialog.PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	if !strings.EqualFold(filepath.Ext(path), extension) {
		return false, errors.New("choose a filename that ends in " + extension)
	}
	if extension == ".charx" {
		err = desktop.ExportCardCharX(ctx, client, id, path)
	} else {
		err = desktop.ExportCardPNG(ctx, client, id, path)
	}
	var pathError *os.PathError
	var linkError *os.LinkError
	if errors.As(err, &pathError) || errors.As(err, &linkError) {
		return false, errors.New("could not write the export file")
	}
	return err == nil, err
}

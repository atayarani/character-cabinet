package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

type FileImportResult struct {
	Filename string `json:"filename"`
	ID       string `json:"id,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ImportFiles reads files selected by Go's native file picker. Do not bind a
// method that accepts these paths from the web view.
func ImportFiles(ctx context.Context, client *libraryclient.Client, kind string, paths []string) []FileImportResult {
	results := make([]FileImportResult, 0, len(paths))
	for _, path := range paths {
		if ctx.Err() != nil {
			break
		}
		result := FileImportResult{Filename: filepath.Base(path)}
		id, err := importFile(ctx, client, kind, path, result.Filename)
		if err != nil {
			result.Error = err.Error()
		} else {
			result.ID = id
		}
		results = append(results, result)
	}
	return results
}

func importFile(ctx context.Context, client *libraryclient.Client, kind, path, filename string) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	mediaType, limit := "application/json", int64(store.MaxDocument)
	switch kind {
	case "card":
		switch ext {
		case ".png", ".apng":
			mediaType, limit = "image/png", store.MaxImage
		case ".json":
		default:
			return "", errors.New("select a PNG, APNG, or JSON card file")
		}
	case "lorebook":
		if ext != ".json" {
			return "", errors.New("select a JSON lorebook file")
		}
	default:
		return "", errors.New("select cards or lorebooks to import")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("the selected file is not a readable regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", errors.New("could not open the selected file")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return "", errors.New("the selected file changed before import")
	}
	if opened.Size() == 0 || opened.Size() > limit {
		return "", fmt.Errorf("select a nonempty file of at most %d MiB", limit>>20)
	}

	asset, err := client.PutAsset(ctx, mediaType, file)
	if err != nil {
		return "", fmt.Errorf("upload failed: %w", err)
	}
	source, err := json.Marshal(map[string]string{"filename": filename})
	if err != nil {
		return "", err
	}
	imported, err := client.Import(ctx, store.ImportRequest{Kind: kind, Asset: asset.SHA256, Source: source})
	var failure *libraryclient.HTTPError
	if errors.As(err, &failure) && failure.Status >= 400 && failure.Status < 500 {
		return "", fmt.Errorf("import rejected: %w", err)
	}
	id := imported.CardID
	if kind == "lorebook" {
		id = imported.LorebookID
	}
	if err != nil || id == nil || *id == "" {
		return "", errors.New("could not confirm the import. Check the library before trying again")
	}
	return *id, nil
}

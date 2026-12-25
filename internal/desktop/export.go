package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/atayarani/character-cabinet/internal/cardpng"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
)

// ExportCardPNG saves a working card without changing its source asset.
func ExportCardPNG(ctx context.Context, client *libraryclient.Client, id, path string) error {
	card, err := client.GetCard(ctx, id)
	if err != nil {
		return err
	}
	var book json.RawMessage
	if card.Lorebook != nil {
		linked, err := client.GetLorebook(ctx, card.Lorebook.ID, &card.Lorebook.Revision)
		if err != nil {
			return err
		}
		book = linked.Document
	}
	chunks, err := cardpng.Metadata(card.Document, book, "")
	if err != nil {
		return err
	}
	var source io.Reader
	if card.CoverAsset != nil {
		asset, reader, err := client.OpenAsset(ctx, *card.CoverAsset)
		if err != nil {
			return err
		}
		defer reader.Close()
		if asset.MediaType != "image/png" {
			return errors.New("card artwork is not PNG or APNG")
		}
		source = reader
	}
	out, err := os.CreateTemp(filepath.Dir(path), ".ccm-export-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	if err := cardpng.Write(ctx, out, source, chunks); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(out.Name(), path)
}

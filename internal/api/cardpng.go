package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/atayarani/character-cabinet/internal/cardpng"
	"github.com/atayarani/character-cabinet/internal/store"
)

func (s server) exportCardPNG(w http.ResponseWriter, r *http.Request) {
	in, err := decode[struct {
		Creator string `json:"creator"`
	}](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	creator := strings.TrimSpace(in.Creator)
	if utf8.RuneCountInString(creator) > 512 {
		reply(w, 0, nil, fmt.Errorf("%w: creator name must be at most 512 characters", store.ErrInvalid))
		return
	}
	ctx := r.Context()
	card, err := s.store.GetCard(ctx, r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	var book json.RawMessage
	if card.Lorebook != nil {
		linked, err := s.store.GetLorebook(ctx, card.Lorebook.ID, &card.Lorebook.Revision)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		book = linked.Document
	}
	metadata, err := cardpng.Metadata(card.Document, book, creator)
	if err != nil {
		reply(w, 0, nil, fmt.Errorf("%w: %v", store.ErrInvalid, err))
		return
	}
	var artwork io.Reader
	if card.CoverAsset != nil {
		asset, err := s.store.GetAsset(ctx, *card.CoverAsset)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		if asset.MediaType != "image/png" {
			reply(w, 0, nil, fmt.Errorf("%w: card artwork is not PNG or APNG", store.ErrUnsupported))
			return
		}
		file, err := s.store.OpenAsset(asset)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		defer file.Close()
		artwork = file
	}
	w.Header().Set("Content-Type", "image/png")
	if err := cardpng.Write(ctx, w, artwork, metadata); err != nil {
		// Do not send a truncated file as a successful export.
		panic(http.ErrAbortHandler)
	}
}

// Package desktop exposes the library to the Wails web view.
package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"

	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

const AssetRoute = "/library-assets"

type Library struct {
	client     *libraryclient.Client
	thumbSlots chan struct{}
}

func NewLibrary(client *libraryclient.Client) *Library {
	return &Library{client: client, thumbSlots: make(chan struct{}, 2)}
}

func (l *Library) LibraryID() string { return l.client.LibraryID() }

func (l *Library) ListCards(ctx context.Context, limit, offset int) ([]store.CardSummary, error) {
	return l.client.ListCards(ctx, limit, offset)
}

func (l *Library) GetSimilarConcepts(ctx context.Context, id string) ([]store.CardSummary, error) {
	return l.client.SimilarConcepts(ctx, id)
}

func (l *Library) GetCard(ctx context.Context, id string) (store.Card, error) {
	return l.client.GetCard(ctx, id)
}

func (l *Library) CreateCard(ctx context.Context, card libraryclient.NewCard) (store.Card, error) {
	return l.client.CreateCard(ctx, card)
}

func (l *Library) PatchCard(ctx context.Context, id string, patch store.CardPatch) (store.Card, error) {
	return l.client.PatchCard(ctx, id, patch)
}

func (l *Library) SetCardRating(ctx context.Context, id, rating string) (store.Card, error) {
	return l.client.SetCardRating(ctx, id, rating)
}

func (l *Library) DeleteCard(ctx context.Context, id string) error {
	return l.client.DeleteCard(ctx, id)
}

func (l *Library) RemoveGalleryImages(ctx context.Context, id string, assets []string) ([]string, error) {
	return l.client.RemoveGalleryImages(ctx, id, assets)
}

func (l *Library) ListLorebooks(ctx context.Context, limit, offset int) ([]store.LorebookSummary, error) {
	return l.client.ListLorebooks(ctx, limit, offset)
}

func (l *Library) GetLorebook(ctx context.Context, id string, revision *int64) (store.Lorebook, error) {
	return l.client.GetLorebook(ctx, id, revision)
}

func (l *Library) CreateLorebook(ctx context.Context, doc json.RawMessage) (store.Lorebook, error) {
	return l.client.CreateLorebook(ctx, doc)
}

func (l *Library) ReviseLorebook(ctx context.Context, id string, doc json.RawMessage) (store.Lorebook, error) {
	return l.client.ReviseLorebook(ctx, id, doc)
}

// LorebookDraft keeps JSON numbers and unknown fields out of the web view's JSON parser.
type LorebookDraft struct {
	store.LorebookSummary
	Text   string                `json:"text"`
	Origin *store.LorebookOrigin `json:"origin,omitempty"`
}

func (l *Library) ReadLorebookDraft(ctx context.Context, id string, revision *int64) (LorebookDraft, error) {
	return lorebookDraft(l.client.GetLorebook(ctx, id, revision))
}

func (l *Library) SaveLorebookDraft(ctx context.Context, id string, text string) (LorebookDraft, error) {
	doc := json.RawMessage(text)
	if !json.Valid(doc) {
		return LorebookDraft{}, errors.New("invalid lorebook JSON")
	}
	if id == "" {
		return lorebookDraft(l.client.CreateLorebook(ctx, doc))
	}
	return lorebookDraft(l.client.ReviseLorebook(ctx, id, doc))
}

func lorebookDraft(book store.Lorebook, err error) (LorebookDraft, error) {
	if err != nil {
		return LorebookDraft{}, err
	}
	var text bytes.Buffer
	if err := json.Indent(&text, book.Document, "", "  "); err != nil {
		return LorebookDraft{}, err
	}
	if text.Len() > store.MaxDocument {
		return LorebookDraft{LorebookSummary: book.LorebookSummary, Text: string(book.Document), Origin: book.Origin}, nil
	}
	return LorebookDraft{LorebookSummary: book.LorebookSummary, Text: text.String(), Origin: book.Origin}, nil
}

// ServeHTTP uses the Wails asset server, not a second listening port. Wails
// strips AssetRoute before calling this handler. It does not bind ServeHTTP.
func (l *Library) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Only GET is supported", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || !strings.HasPrefix(r.URL.Path, "/") {
		http.NotFound(w, r)
		return
	}
	hash, thumb := strings.CutPrefix(strings.TrimPrefix(r.URL.Path, "/"), "thumb/")
	if strings.Contains(hash, "/") || len(hash) != 64 {
		http.NotFound(w, r)
		return
	}
	if thumb {
		select {
		case l.thumbSlots <- struct{}{}:
			defer func() { <-l.thumbSlots }()
		case <-r.Context().Done():
			return
		}
	}
	asset, stream, err := l.client.OpenAsset(r.Context(), hash)
	if err != nil {
		var failure *libraryclient.HTTPError
		if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
			http.NotFound(w, r)
			return
		}
		// Never return upstream headers, credentials, or response bodies.
		http.Error(w, "Companion asset is unavailable", http.StatusBadGateway)
		return
	}
	defer stream.Close()
	// This is an image route, not a route for serving arbitrary documents.
	if asset.MediaType != "image/png" {
		http.NotFound(w, r)
		return
	}
	if thumb {
		data, err := thumbnailPNG(stream)
		if err != nil {
			http.Error(w, "Thumbnail unavailable", http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		_, _ = w.Write(data)
		return
	}
	w.Header().Set("Content-Type", asset.MediaType)
	if asset.Size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(asset.Size, 10))
	}
	if _, err := io.Copy(w, stream); err != nil {
		log.Printf("desktop artwork stream interrupted: %v", err)
	}
}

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
	"sync/atomic"

	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

const AssetRoute = "/library-assets"

type Library struct {
	client     atomic.Pointer[libraryclient.Client]
	thumbSlots chan struct{}
}

// NewLibrary accepts a nil client. A Session connects it later.
func NewLibrary(client *libraryclient.Client) *Library {
	l := &Library{thumbSlots: make(chan struct{}, 2)}
	l.client.Store(client)
	return l
}

// c returns a client that fails every request until the library connects.
func (l *Library) c() *libraryclient.Client {
	if client := l.client.Load(); client != nil {
		return client
	}
	return &libraryclient.Client{}
}

// ClientOf is a function, not a method, so Wails does not bind it to the web view.
func ClientOf(l *Library) *libraryclient.Client { return l.c() }

func (l *Library) LibraryID() string { return l.c().LibraryID() }

func (l *Library) ListCards(ctx context.Context, limit, offset int) ([]store.CardSummary, error) {
	return l.c().ListCards(ctx, limit, offset)
}

func (l *Library) GetSimilarConcepts(ctx context.Context, id string) ([]store.CardSummary, error) {
	return l.c().SimilarConcepts(ctx, id)
}

func (l *Library) GetCard(ctx context.Context, id string) (store.Card, error) {
	return l.c().GetCard(ctx, id)
}

func (l *Library) CreateCard(ctx context.Context, card libraryclient.NewCard) (store.Card, error) {
	return l.c().CreateCard(ctx, card)
}

func (l *Library) PatchCard(ctx context.Context, id string, patch store.CardPatch) (store.Card, error) {
	return l.c().PatchCard(ctx, id, patch)
}

func (l *Library) SetCardRating(ctx context.Context, id, rating, previous string) (store.Card, error) {
	return l.c().SetCardRating(ctx, id, rating, previous)
}

func (l *Library) DeleteCard(ctx context.Context, id string) error {
	return l.c().DeleteCard(ctx, id)
}

func (l *Library) RemoveGalleryImages(ctx context.Context, id string, assets []string) ([]string, error) {
	return l.c().RemoveGalleryImages(ctx, id, assets)
}

func (l *Library) SupportsCardVersions() bool {
	return l.c().SupportsCardVersions()
}

func (l *Library) ListCardVersions(ctx context.Context, id string) (store.CardVersionList, error) {
	return l.c().ListCardVersions(ctx, id)
}

func (l *Library) GetCardVersion(ctx context.Context, id string, version int) (store.CardVersion, error) {
	return l.c().GetCardVersion(ctx, id, version)
}

func (l *Library) ApplyCardVersion(ctx context.Context, id string, version int, req store.ApplyCardVersionRequest) (store.ApplyCardVersionResult, error) {
	return l.c().ApplyCardVersion(ctx, id, version, req)
}

func (l *Library) ListLorebooks(ctx context.Context, limit, offset int) ([]store.LorebookSummary, error) {
	return l.c().ListLorebooks(ctx, limit, offset)
}

func (l *Library) GetLorebook(ctx context.Context, id string, revision *int64) (store.Lorebook, error) {
	return l.c().GetLorebook(ctx, id, revision)
}

func (l *Library) CreateLorebook(ctx context.Context, doc json.RawMessage) (store.Lorebook, error) {
	return l.c().CreateLorebook(ctx, doc)
}

func (l *Library) ReviseLorebook(ctx context.Context, id string, doc json.RawMessage) (store.Lorebook, error) {
	return l.c().ReviseLorebook(ctx, id, doc, nil)
}

// LorebookDraft keeps JSON numbers and unknown fields out of the web view's JSON parser.
type LorebookDraft struct {
	store.LorebookSummary
	Text   string                `json:"text"`
	Origin *store.LorebookOrigin `json:"origin,omitempty"`
}

func (l *Library) ReadLorebookDraft(ctx context.Context, id string, revision *int64) (LorebookDraft, error) {
	return lorebookDraft(l.c().GetLorebook(ctx, id, revision))
}

// SaveLorebookDraft rejects a draft whose base revision is not the latest one.
func (l *Library) SaveLorebookDraft(ctx context.Context, id string, text string, base int64) (LorebookDraft, error) {
	doc := json.RawMessage(text)
	if !json.Valid(doc) {
		return LorebookDraft{}, errors.New("invalid lorebook JSON")
	}
	if id == "" {
		return lorebookDraft(l.c().CreateLorebook(ctx, doc))
	}
	book, err := l.c().ReviseLorebook(ctx, id, doc, &base)
	var failure *libraryclient.HTTPError
	if errors.As(err, &failure) && failure.Status == http.StatusConflict {
		return LorebookDraft{}, errors.New("the lorebook changed. Copy your edits, then reopen the lorebook")
	}
	return lorebookDraft(book, err)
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
	asset, stream, err := l.c().OpenAsset(r.Context(), hash)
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

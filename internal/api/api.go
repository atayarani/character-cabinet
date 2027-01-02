// Package api exposes the store to paired, local clients.
package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/atayarani/character-cabinet/internal/store"
)

type server struct {
	store *store.Store
}

// New serves requests for one numeric loopback host:port and at most one
// browser origin. Local CLI requests without Origin still require the token.
func New(db *store.Store, host, origin, token string, similarConcepts func(string) []store.CardSummary) http.Handler {
	return NewWithArchiveToken(db, host, origin, token, "", similarConcepts)
}

// NewWithArchiveToken requires a separate credential for private conversations.
func NewWithArchiveToken(db *store.Store, host, origin, token, archiveToken string, similarConcepts func(string) []store.CardSummary) http.Handler {
	s := server{store: db}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, _ *http.Request) {
		health := map[string]int{"api_version": 1, "ardia_migration": 1, "ardia_library": 1, "ardia_site_import": 1, "ardia_site_processing": 1, "ardia_png_export": 1, "chub_gallery": 1, "site_gallery": 1, "chub_site_data": 1, "site_documents": 1, "duplicate_review": 1, "duplicate_merge": 1, "card_ratings": 1, "edit_preconditions": 1, "card_versions": 1}
		if similarConcepts != nil {
			health["similar_concepts"] = 1
		}
		if archiveToken != "" && archiveToken != token {
			health["conversations"] = 1
		}
		if db.ReadOnly() {
			health["read_only"] = 1
		}
		reply(w, http.StatusOK, health, nil)
	})
	mux.HandleFunc("PUT /v1/migration/ardia/cards/{id}", s.copyArdiaCard)
	mux.HandleFunc("GET /v1/migration/ardia/cards/{id}", s.getArdiaReceipt)
	mux.HandleFunc("POST /v1/assets", s.putAsset)
	mux.HandleFunc("POST /v1/site-covers", s.putSiteCover)
	mux.HandleFunc("GET /v1/assets/{sha}", s.getAsset)
	mux.HandleFunc("GET /v1/cards", s.listCards)
	mux.HandleFunc("GET /v1/duplicate-cards", s.scanDuplicates)
	mux.HandleFunc("POST /v1/duplicate-cards/preview", s.previewDuplicateMerge)
	mux.HandleFunc("POST /v1/duplicate-cards/merge", s.mergeDuplicateCards)
	mux.HandleFunc("POST /v1/conversations", s.saveConversation)
	mux.HandleFunc("GET /v1/conversations", s.listConversations)
	mux.HandleFunc("PATCH /v1/conversations/{id}", s.relinkConversation)
	mux.HandleFunc("GET /v1/conversations/{id}", s.getConversation)
	mux.HandleFunc("DELETE /v1/conversations/{id}", s.deleteConversation)
	mux.HandleFunc("POST /v1/cards", s.createCard)
	mux.HandleFunc("GET /v1/cards/{id}", s.getCard)
	mux.HandleFunc("GET /v1/cards/{id}/ardia-receipt", s.getCardArdiaReceipt)
	mux.HandleFunc("GET /v1/cards/{id}/concepts", func(w http.ResponseWriter, r *http.Request) {
		cards := []store.CardSummary{}
		if similarConcepts != nil {
			cards = similarConcepts(r.PathValue("id"))
		}
		reply(w, http.StatusOK, cards, nil)
	})
	mux.HandleFunc("POST /v1/cards/{id}/png", s.exportCardPNG)
	mux.HandleFunc("PATCH /v1/cards/{id}", s.patchCard)
	mux.HandleFunc("PUT /v1/cards/{id}/rating", s.setCardRating)
	mux.HandleFunc("DELETE /v1/cards/{id}", s.deleteCard)
	mux.HandleFunc("POST /v1/cards/{id}/gallery/remove", s.removeGalleryImages)
	mux.HandleFunc("GET /v1/cards/{id}/versions", s.listCardVersions)
	mux.HandleFunc("GET /v1/cards/{id}/versions/{version}", s.getCardVersion)
	mux.HandleFunc("POST /v1/cards/{id}/versions/{version}/apply", s.applyCardVersion)
	mux.HandleFunc("GET /v1/ratings", s.listRatings)
	mux.HandleFunc("GET /v1/lorebooks", s.listLorebooks)
	mux.HandleFunc("POST /v1/lorebooks", s.createLorebook)
	mux.HandleFunc("GET /v1/lorebooks/{id}", s.getLorebook)
	mux.HandleFunc("POST /v1/lorebooks/{id}/revisions", s.reviseLorebook)
	mux.HandleFunc("GET /v1/imports", s.listImports)
	mux.HandleFunc("POST /v1/imports", s.importAsset)
	mux.HandleFunc("POST /v1/site-imports", s.importSiteCard)
	mux.HandleFunc("POST /v1/site-documents", s.importSiteDocument)
	mux.HandleFunc("GET /v1/presets", s.listPresets)
	mux.HandleFunc("GET /v1/imports/{id}", s.getImport)
	mux.HandleFunc("POST /v1/imports/{id}/lorebooks", s.attachLorebook)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Vary", "Origin")
		requestOrigin := r.Header.Get("Origin")
		_, hasOrigin := r.Header["Origin"]
		archivePath := r.URL.Path == "/v1/conversations" || strings.HasPrefix(r.URL.Path, "/v1/conversations/")
		if r.Host != host || (archivePath && hasOrigin) || (requestOrigin != "" && requestOrigin != origin) {
			problem(w, http.StatusForbidden, "Unexpected Host or Origin")
			return
		}
		if requestOrigin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Expose-Headers", "X-CCM-Library-ID")
		}
		if r.Method == http.MethodOptions && requestOrigin != "" {
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-CCM-Library-ID")
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		credential := token
		if archivePath {
			credential = archiveToken
			if archiveToken == token {
				credential = ""
			}
		}
		if credential == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+credential)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			problem(w, http.StatusUnauthorized, "Pairing token required")
			return
		}
		w.Header().Set("X-CCM-Library-ID", db.LibraryID())
		pinned := r.Header.Get("X-CCM-Library-ID")
		if pinned != "" && pinned != db.LibraryID() {
			problem(w, http.StatusConflict, "This is not the library paired with Ardia")
			return
		}
		if db.ReadOnly() && !readRequest(r) {
			problem(w, http.StatusForbidden, "This companion is read-only")
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// readRequest reports whether a request cannot change the library. The two
// POST routes only compute a preview or an export.
func readRequest(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	return r.Method == http.MethodPost && (r.URL.Path == "/v1/duplicate-cards/preview" ||
		strings.HasPrefix(r.URL.Path, "/v1/cards/") && strings.HasSuffix(r.URL.Path, "/png"))
}

func problem(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message}, nil)
}

func reply(w http.ResponseWriter, status int, value any, err error) {
	if err != nil {
		var size *http.MaxBytesError
		switch {
		case errors.Is(err, store.ErrInvalid):
			problem(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, store.ErrNotFound):
			problem(w, http.StatusNotFound, err.Error())
		case errors.Is(err, store.ErrConflict):
			problem(w, http.StatusConflict, err.Error())
		case errors.Is(err, store.ErrUnsupported):
			problem(w, http.StatusUnsupportedMediaType, err.Error())
		case errors.Is(err, store.ErrTooLarge), errors.As(err, &size):
			problem(w, http.StatusRequestEntityTooLarge, "Content too large")
		default:
			log.Printf("store error: %v", err)
			problem(w, http.StatusInternalServerError, "Store operation failed")
		}
		return
	}
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func decode[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var value T
	if mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mediaType != "application/json" {
		return value, fmt.Errorf("%w: expected application/json", store.ErrUnsupported)
	}
	body := http.MaxBytesReader(w, r.Body, store.MaxDocument+(64<<10))
	d := json.NewDecoder(body)
	d.DisallowUnknownFields()
	if err := d.Decode(&value); err != nil {
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			return value, err
		}
		return value, fmt.Errorf("%w: invalid request document", store.ErrInvalid)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			return value, err
		}
		return value, fmt.Errorf("%w: expected one request document", store.ErrInvalid)
	}
	return value, nil
}

func pagination(r *http.Request) (limit, offset int, err error) {
	limit = 100
	query := r.URL.Query()
	if v := query.Get("limit"); v != "" {
		limit, err = strconv.Atoi(v)
		if err != nil {
			return 0, 0, fmt.Errorf("%w: limit must be an integer", store.ErrInvalid)
		}
	}
	if v := query.Get("offset"); v != "" {
		offset, err = strconv.Atoi(v)
		if err != nil {
			return 0, 0, fmt.Errorf("%w: offset must be an integer", store.ErrInvalid)
		}
	}
	return
}

func (s server) putAsset(w http.ResponseWriter, r *http.Request) {
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	a, err := s.store.PutAsset(r.Context(), mediaType, r.Body)
	reply(w, http.StatusCreated, a, err)
}

func (s server) putSiteCover(w http.ResponseWriter, r *http.Request) {
	asset, err := s.store.PutSiteCover(r.Context(), r.Body)
	reply(w, http.StatusCreated, asset, err)
}

func (s server) getAsset(w http.ResponseWriter, r *http.Request) {
	a, err := s.store.GetAsset(r.Context(), r.PathValue("sha"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	file, err := s.store.OpenAsset(a)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	defer file.Close()
	w.Header().Set("Content-Type", a.MediaType)
	w.Header().Set("ETag", `"`+a.SHA256+`"`)
	http.ServeContent(w, r, a.SHA256, time.Time{}, file)
}

func (s server) listCards(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := pagination(r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	cards, err := s.store.ListCards(r.Context(), limit, offset)
	reply(w, http.StatusOK, cards, err)
}

func (s server) scanDuplicates(w http.ResponseWriter, r *http.Request) {
	groups, err := s.store.ScanDuplicates(r.Context())
	reply(w, http.StatusOK, groups, err)
}

func (s server) createCard(w http.ResponseWriter, r *http.Request) {
	type input struct {
		Document json.RawMessage `json:"document"`
		Cover    *string         `json:"cover_asset"`
		Metadata json.RawMessage `json:"metadata"`
	}
	in, err := decode[input](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	card, err := s.store.CreateCard(r.Context(), in.Document, in.Cover, in.Metadata)
	reply(w, http.StatusCreated, card, err)
}

func (s server) getCard(w http.ResponseWriter, r *http.Request) {
	card, err := s.store.GetCard(r.Context(), r.PathValue("id"))
	reply(w, http.StatusOK, card, err)
}

func (s server) patchCard(w http.ResponseWriter, r *http.Request) {
	patch, err := decode[store.CardPatch](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	card, err := s.store.PatchCard(r.Context(), r.PathValue("id"), patch)
	reply(w, http.StatusOK, card, err)
}

func (s server) setCardRating(w http.ResponseWriter, r *http.Request) {
	in, err := decode[struct {
		Rating   json.RawMessage `json:"rating"`
		IfRating json.RawMessage `json:"if_rating"`
	}](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	rating, err := ratingValue(in.Rating)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	var expected *string
	if in.IfRating != nil {
		value, err := ratingValue(in.IfRating)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		expected = &value
	}
	card, err := s.store.SetCardRatingIf(r.Context(), r.PathValue("id"), rating, expected)
	reply(w, http.StatusOK, card, err)
}

// ratingValue reads like, dislike, or null (unrated, as an empty string).
func ratingValue(in json.RawMessage) (string, error) {
	raw := bytes.TrimSpace(in)
	invalid := fmt.Errorf("%w: rating must be like, dislike, or null", store.ErrInvalid)
	if len(raw) == 0 {
		return "", invalid
	}
	var rating string
	if !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &rating); err != nil || (rating != "like" && rating != "dislike") {
			return "", invalid
		}
	}
	return rating, nil
}

func (s server) listRatings(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := pagination(r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	ratings, err := s.store.ListRatings(r.Context(), r.URL.Query().Get("rating"), limit, offset)
	reply(w, http.StatusOK, ratings, err)
}

func (s server) deleteCard(w http.ResponseWriter, r *http.Request) {
	reply(w, http.StatusNoContent, nil, s.store.DeleteCard(r.Context(), r.PathValue("id")))
}

func (s server) removeGalleryImages(w http.ResponseWriter, r *http.Request) {
	in, err := decode[struct {
		Assets []string `json:"assets"`
	}](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	remaining, err := s.store.RemoveGalleryImages(r.Context(), r.PathValue("id"), in.Assets)
	reply(w, http.StatusOK, remaining, err)
}

func (s server) listLorebooks(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := pagination(r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	books, err := s.store.ListLorebooks(r.Context(), limit, offset)
	reply(w, http.StatusOK, books, err)
}

type document struct {
	Document json.RawMessage `json:"document"`
}

func (s server) createLorebook(w http.ResponseWriter, r *http.Request) {
	in, err := decode[document](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	book, err := s.store.CreateLorebook(r.Context(), in.Document)
	reply(w, http.StatusCreated, book, err)
}

func (s server) getLorebook(w http.ResponseWriter, r *http.Request) {
	var revision *int64
	if raw := r.URL.Query().Get("revision"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			problem(w, http.StatusBadRequest, "Revision must be an integer")
			return
		}
		revision = &n
	}
	book, err := s.store.GetLorebook(r.Context(), r.PathValue("id"), revision)
	reply(w, http.StatusOK, book, err)
}

func (s server) reviseLorebook(w http.ResponseWriter, r *http.Request) {
	in, err := decode[struct {
		Document   json.RawMessage `json:"document"`
		IfRevision *int64          `json:"if_revision"`
	}](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	book, err := s.store.ReviseLorebookIf(r.Context(), r.PathValue("id"), in.Document, in.IfRevision)
	reply(w, http.StatusCreated, book, err)
}

func (s server) listImports(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := pagination(r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	imports, err := s.store.ListImports(r.Context(), r.URL.Query().Get("card_id"), limit, offset)
	reply(w, http.StatusOK, imports, err)
}

func (s server) listPresets(w http.ResponseWriter, r *http.Request) {
	limit, offset, err := pagination(r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	presets, err := s.store.ListPresets(r.Context(), limit, offset)
	reply(w, http.StatusOK, presets, err)
}

func (s server) importSiteDocument(w http.ResponseWriter, r *http.Request) {
	in, err := decode[store.SiteDocumentImport](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.ImportSiteDocument(r.Context(), in)
	status := http.StatusCreated
	if result.Duplicate {
		status = http.StatusOK
	}
	reply(w, status, result, err)
}

func (s server) importSiteCard(w http.ResponseWriter, r *http.Request) {
	client, outcome := "local", "rejected"
	if r.Header.Get("Origin") != "" {
		client = "extension"
	}
	defer func() {
		log.Printf("POST /v1/site-imports client=%s result=%s", client, outcome)
	}()
	in, err := decode[store.SiteImport](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.ImportSiteCard(r.Context(), in)
	status := http.StatusCreated
	if err == nil {
		outcome = "saved"
		if result.Duplicate {
			outcome, status = "duplicate", http.StatusOK
		}
	}
	reply(w, status, result, err)
}

func versionParam(r *http.Request) (int, error) {
	v, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("%w: version must be a positive integer", store.ErrInvalid)
	}
	return v, nil
}

func (s server) listCardVersions(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListCardVersions(r.Context(), r.PathValue("id"))
	reply(w, http.StatusOK, list, err)
}

func (s server) getCardVersion(w http.ResponseWriter, r *http.Request) {
	v, err := versionParam(r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	version, err := s.store.GetCardVersion(r.Context(), r.PathValue("id"), v)
	reply(w, http.StatusOK, version, err)
}

func (s server) applyCardVersion(w http.ResponseWriter, r *http.Request) {
	v, err := versionParam(r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	in, err := decode[store.ApplyCardVersionRequest](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.ApplyCardVersion(r.Context(), r.PathValue("id"), v, in)
	reply(w, http.StatusOK, result, err)
}

func (s server) importAsset(w http.ResponseWriter, r *http.Request) {
	in, err := decode[store.ImportRequest](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.Import(r.Context(), in)
	reply(w, http.StatusCreated, result, err)
}

func (s server) getImport(w http.ResponseWriter, r *http.Request) {
	result, err := s.store.GetImport(r.Context(), r.PathValue("id"))
	reply(w, http.StatusOK, result, err)
}

func (s server) attachLorebook(w http.ResponseWriter, r *http.Request) {
	in, err := decode[store.BookLink](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.AttachLorebook(r.Context(), r.PathValue("id"), in)
	reply(w, http.StatusCreated, result, err)
}

func (s server) copyArdiaCard(w http.ResponseWriter, r *http.Request) {
	in, err := decode[store.ArdiaCardCopy](w, r)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.store.CopyArdiaCard(r.Context(), r.PathValue("id"), in)
	status := http.StatusCreated
	if result.Status == "already_copied" {
		status = http.StatusOK
	}
	reply(w, status, result, err)
}

func (s server) getArdiaReceipt(w http.ResponseWriter, r *http.Request) {
	receipt, err := s.store.GetArdiaReceipt(r.Context(), r.PathValue("id"))
	reply(w, http.StatusOK, receipt, err)
}

func (s server) getCardArdiaReceipt(w http.ResponseWriter, r *http.Request) {
	receipt, err := s.store.GetArdiaReceiptByCard(r.Context(), r.PathValue("id"))
	reply(w, http.StatusOK, receipt, err)
}

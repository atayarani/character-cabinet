// Package libraryclient connects the desktop app to the running local companion.
package libraryclient

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atayarani/character-cabinet/internal/store"
	kitclient "github.com/atayarani/desktop-kit/client"
)

const libraryHeader = "X-CCM-Library-ID"

var (
	ErrUnavailable  = errors.New("companion unavailable")
	ErrWrongLibrary = errors.New("the companion is serving a different library")
	ErrReadOnly     = errors.New("the desktop is read-only. Allow editing to make changes")

	libraryIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
	itemIDPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	assetIDPattern   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	localHTTP        = kitclient.NewLocal(kitclient.Timeouts{
		Request:  2 * time.Minute,
		Dial:     3 * time.Second,
		IdleConn: 90 * time.Second,
	})
)

type Client struct {
	base            string
	token           string
	archiveToken    string
	libraryID       string
	duplicateReview bool
	duplicateMerge  bool
	cardRatings     bool
	preconditions   bool
	cardVersions    bool
	conversations   bool
	serverReadOnly  bool
	readOnly        bool
}

type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("companion HTTP %d: %s", e.Status, e.Message)
}

// Connect authenticates an API v1 companion and pins its library identity.
// Pass an empty expectedID for the first connection only. Reconnect with the
// ID returned by LibraryID so a port or token change cannot switch libraries.
func Connect(ctx context.Context, port int, token, expectedID string) (*Client, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("companion port must be between 1 and 65535")
	}
	token = strings.TrimSpace(token)
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != 32 || len(token) != 43 {
		return nil, errors.New("invalid companion pairing token")
	}
	if expectedID != "" && !libraryIDPattern.MatchString(expectedID) {
		return nil, errors.New("invalid expected library ID")
	}
	c := &Client{base: "http://127.0.0.1:" + strconv.Itoa(port) + "/v1", token: token, libraryID: expectedID}
	res, err := c.request(ctx, http.MethodGet, "/health", "", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var health struct {
		Version         int `json:"api_version"`
		DuplicateReview int `json:"duplicate_review"`
		DuplicateMerge  int `json:"duplicate_merge"`
		CardRatings     int `json:"card_ratings"`
		Preconditions   int `json:"edit_preconditions"`
		CardVersions    int `json:"card_versions"`
		Conversations   int `json:"conversations"`
		ReadOnly        int `json:"read_only"`
	}
	id := res.Header.Get(libraryHeader)
	if err := readJSON(res.Body, &health); err != nil {
		return nil, err
	}
	if health.Version != 1 || !libraryIDPattern.MatchString(id) {
		return nil, errors.New("companion did not identify an API v1 library")
	}
	c.libraryID = id
	c.duplicateReview = health.DuplicateReview == 1
	c.duplicateMerge = health.DuplicateMerge == 1
	c.cardRatings = health.CardRatings == 1
	c.preconditions = health.Preconditions == 1
	c.cardVersions = health.CardVersions == 1
	c.conversations = health.Conversations == 1
	c.serverReadOnly = health.ReadOnly == 1
	return c, nil
}

func (c *Client) LibraryID() string { return c.libraryID }

func (c *Client) SupportsDuplicateReview() bool { return c.duplicateReview }

func (c *Client) SupportsDuplicateMerge() bool { return c.duplicateMerge }

func (c *Client) SupportsCardVersions() bool { return c.cardVersions }

func (c *Client) SupportsConversations() bool { return c.conversations && c.archiveToken != "" }

// EditingSupported reports whether the companion has the capabilities that
// the current desktop needs before it writes.
func (c *Client) EditingSupported() bool {
	return c.duplicateMerge && c.cardRatings && c.preconditions && !c.serverReadOnly
}

// ServerReadOnly reports whether the companion itself rejects writes.
func (c *Client) ServerReadOnly() bool { return c.serverReadOnly }

// ReadOnly returns a copy that refuses every request that can change the library.
func (c *Client) ReadOnly() *Client {
	clone := *c
	clone.readOnly = true
	return &clone
}

func (c *Client) IsReadOnly() bool { return c.readOnly }

// WithArchiveToken returns a client with a separate local archive credential.
func (c *Client) WithArchiveToken(token string) (*Client, error) {
	token = strings.TrimSpace(token)
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(decoded) != 32 || len(token) != 43 || token == c.token {
		return nil, errors.New("invalid archive token")
	}
	clone := *c
	clone.archiveToken = token
	return &clone, nil
}

// Writable returns a copy without the desktop write gate.
func (c *Client) Writable() *Client {
	clone := *c
	clone.readOnly = false
	return &clone
}

func (c *Client) request(ctx context.Context, method, path, mediaType string, body io.Reader) (*http.Response, error) {
	// This is the single write gate for the desktop. The merge preview only reads.
	if c.readOnly && method != http.MethodGet && path != "/duplicate-cards/preview" {
		return nil, ErrReadOnly
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	credential := c.token
	if path == "/conversations" || strings.HasPrefix(path, "/conversations/") {
		credential = c.archiveToken
		if credential == "" {
			return nil, errors.New("private conversation archive is unavailable")
		}
	}
	req.Header.Set("Authorization", "Bearer "+credential)
	if c.libraryID != "" {
		req.Header.Set(libraryHeader, c.libraryID)
	}
	if mediaType != "" {
		req.Header.Set("Content-Type", mediaType)
	}
	res, err := localHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	id := res.Header.Get(libraryHeader)
	if c.libraryID != "" && id != "" && id != c.libraryID {
		res.Body.Close()
		return nil, ErrWrongLibrary
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		defer res.Body.Close()
		var problem struct {
			Message string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&problem)
		if problem.Message == "" {
			problem.Message = http.StatusText(res.StatusCode)
		}
		return nil, &HTTPError{Status: res.StatusCode, Message: problem.Message}
	}
	if c.libraryID != "" && id != c.libraryID {
		res.Body.Close()
		return nil, errors.New("companion did not identify the paired library")
	}
	return res, nil
}

func readJSON(body io.Reader, out any) error {
	// Lists contain summaries. A detail response can contain both a full
	// card document and its private metadata.
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New("companion JSON response is too large")
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("invalid companion JSON response: %w", err)
	}
	return nil
}

func (c *Client) json(ctx context.Context, method, path string, input, out any) error {
	var body io.Reader
	var mediaType string
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body, mediaType = bytes.NewReader(data), "application/json"
	}
	res, err := c.request(ctx, method, path, mediaType, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	return readJSON(res.Body, out)
}

func itemPath(collection, id string) (string, error) {
	if !itemIDPattern.MatchString(id) {
		return "", errors.New("invalid library item ID")
	}
	return collection + "/" + id, nil
}

func listPath(collection string, limit, offset int) (string, error) {
	if limit < 1 || limit > 200 || offset < 0 {
		return "", errors.New("limit must be 1–200 and offset non-negative")
	}
	params := url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
	return collection + "?" + params.Encode(), nil
}

func (c *Client) ListCards(ctx context.Context, limit, offset int) ([]store.CardSummary, error) {
	path, err := listPath("/cards", limit, offset)
	if err != nil {
		return nil, err
	}
	var cards []store.CardSummary
	err = c.json(ctx, http.MethodGet, path, nil, &cards)
	return cards, err
}

func (c *Client) ScanDuplicates(ctx context.Context) ([]store.DuplicateGroup, error) {
	groups := []store.DuplicateGroup{}
	err := c.json(ctx, http.MethodGet, "/duplicate-cards", nil, &groups)
	if groups == nil {
		groups = []store.DuplicateGroup{}
	}
	return groups, err
}

func (c *Client) ListImports(ctx context.Context, cardID string, limit, offset int) ([]store.Import, error) {
	path, err := listPath("/imports", limit, offset)
	if err != nil {
		return nil, err
	}
	if cardID != "" {
		if !itemIDPattern.MatchString(cardID) {
			return nil, errors.New("invalid library item ID")
		}
		path += "&card_id=" + url.QueryEscape(cardID)
	}
	imports := []store.Import{}
	err = c.json(ctx, http.MethodGet, path, nil, &imports)
	return imports, err
}

func (c *Client) GetArdiaReceiptByCard(ctx context.Context, cardID string) (*store.ArdiaReceipt, error) {
	path, err := itemPath("/cards", cardID)
	if err != nil {
		return nil, err
	}
	var receipt store.ArdiaReceipt
	if err := c.json(ctx, http.MethodGet, path+"/ardia-receipt", nil, &receipt); err != nil {
		var failure *HTTPError
		if errors.As(err, &failure) && failure.Status == http.StatusNotFound {
			return nil, nil
		}
		return nil, err
	}
	return &receipt, nil
}

func (c *Client) SimilarConcepts(ctx context.Context, id string) ([]store.CardSummary, error) {
	path, err := itemPath("/cards", id)
	if err != nil {
		return nil, err
	}
	cards := []store.CardSummary{}
	err = c.json(ctx, http.MethodGet, path+"/concepts", nil, &cards)
	return cards, err
}

func (c *Client) GetCard(ctx context.Context, id string) (store.Card, error) {
	var card store.Card
	path, err := itemPath("/cards", id)
	if err == nil {
		err = c.json(ctx, http.MethodGet, path, nil, &card)
	}
	return card, err
}

type NewCard struct {
	Document   json.RawMessage `json:"document"`
	CoverAsset *string         `json:"cover_asset,omitempty"`
	Metadata   json.RawMessage `json:"metadata,omitempty"`
}

func (c *Client) CreateCard(ctx context.Context, in NewCard) (store.Card, error) {
	var card store.Card
	err := c.json(ctx, http.MethodPost, "/cards", in, &card)
	return card, err
}

func (c *Client) PatchCard(ctx context.Context, id string, patch store.CardPatch) (store.Card, error) {
	var card store.Card
	path, err := itemPath("/cards", id)
	if err == nil {
		err = c.json(ctx, http.MethodPatch, path, patch, &card)
	}
	return card, err
}

// SetCardRating changes a rating only if it is still the previous one.
func (c *Client) SetCardRating(ctx context.Context, id, rating, previous string) (store.Card, error) {
	var card store.Card
	if rating != "" && rating != "like" && rating != "dislike" {
		return card, errors.New("rating must be like, dislike, or empty")
	}
	path, err := itemPath("/cards", id)
	if err != nil {
		return card, err
	}
	optional := func(value string) *string {
		if value == "" {
			return nil
		}
		return &value
	}
	err = c.json(ctx, http.MethodPut, path+"/rating", map[string]*string{"rating": optional(rating), "if_rating": optional(previous)}, &card)
	return card, err
}

func (c *Client) ListRatings(ctx context.Context, rating string, limit, offset int) ([]store.CardRating, error) {
	if rating != "" && rating != "like" && rating != "dislike" {
		return nil, errors.New("rating filter must be like, dislike, or empty")
	}
	path, err := listPath("/ratings", limit, offset)
	if err != nil {
		return nil, err
	}
	if rating != "" {
		path += "&rating=" + url.QueryEscape(rating)
	}
	ratings := []store.CardRating{}
	err = c.json(ctx, http.MethodGet, path, nil, &ratings)
	return ratings, err
}

func (c *Client) DeleteCard(ctx context.Context, id string) error {
	path, err := itemPath("/cards", id)
	if err != nil {
		return err
	}
	return c.json(ctx, http.MethodDelete, path, nil, nil)
}

func (c *Client) RemoveGalleryImages(ctx context.Context, id string, assets []string) ([]string, error) {
	path, err := itemPath("/cards", id)
	if err != nil {
		return nil, err
	}
	var remaining []string
	err = c.json(ctx, http.MethodPost, path+"/gallery/remove", map[string][]string{"assets": assets}, &remaining)
	return remaining, err
}

func (c *Client) ListCardVersions(ctx context.Context, id string) (store.CardVersionList, error) {
	var list store.CardVersionList
	path, err := itemPath("/cards", id)
	if err == nil {
		err = c.json(ctx, http.MethodGet, path+"/versions", nil, &list)
	}
	return list, err
}

func (c *Client) GetCardVersion(ctx context.Context, id string, version int) (store.CardVersion, error) {
	var cv store.CardVersion
	if version <= 0 {
		return cv, errors.New("version must be positive")
	}
	path, err := itemPath("/cards", id)
	if err == nil {
		err = c.json(ctx, http.MethodGet, fmt.Sprintf("%s/versions/%d", path, version), nil, &cv)
	}
	return cv, err
}

func (c *Client) ApplyCardVersion(ctx context.Context, id string, version int, req store.ApplyCardVersionRequest) (store.ApplyCardVersionResult, error) {
	var result store.ApplyCardVersionResult
	if version <= 0 {
		return result, errors.New("version must be positive")
	}
	path, err := itemPath("/cards", id)
	if err == nil {
		err = c.json(ctx, http.MethodPost, fmt.Sprintf("%s/versions/%d/apply", path, version), req, &result)
	}
	return result, err
}

func (c *Client) ListLorebooks(ctx context.Context, limit, offset int) ([]store.LorebookSummary, error) {
	path, err := listPath("/lorebooks", limit, offset)
	if err != nil {
		return nil, err
	}
	var books []store.LorebookSummary
	err = c.json(ctx, http.MethodGet, path, nil, &books)
	return books, err
}

func (c *Client) GetLorebook(ctx context.Context, id string, revision *int64) (store.Lorebook, error) {
	var book store.Lorebook
	path, err := itemPath("/lorebooks", id)
	if err != nil {
		return book, err
	}
	if revision != nil {
		path += "?revision=" + strconv.FormatInt(*revision, 10)
	}
	err = c.json(ctx, http.MethodGet, path, nil, &book)
	return book, err
}

func (c *Client) CreateLorebook(ctx context.Context, doc json.RawMessage) (store.Lorebook, error) {
	return c.writeLorebook(ctx, "/lorebooks", map[string]any{"document": doc})
}

// ReviseLorebook appends a revision. A non-nil base must still be the latest.
func (c *Client) ReviseLorebook(ctx context.Context, id string, doc json.RawMessage, base *int64) (store.Lorebook, error) {
	path, err := itemPath("/lorebooks", id)
	if err != nil {
		return store.Lorebook{}, err
	}
	body := map[string]any{"document": doc}
	if base != nil {
		body["if_revision"] = *base
	}
	return c.writeLorebook(ctx, path+"/revisions", body)
}

func (c *Client) writeLorebook(ctx context.Context, path string, body map[string]any) (store.Lorebook, error) {
	var book store.Lorebook
	err := c.json(ctx, http.MethodPost, path, body, &book)
	return book, err
}

func (c *Client) Import(ctx context.Context, request store.ImportRequest) (store.Import, error) {
	var result store.Import
	err := c.json(ctx, http.MethodPost, "/imports", request, &result)
	return result, err
}

func (c *Client) PutAsset(ctx context.Context, mediaType string, body io.Reader) (store.Asset, error) {
	var asset store.Asset
	res, err := c.request(ctx, http.MethodPost, "/assets", mediaType, body)
	if err != nil {
		return asset, err
	}
	defer res.Body.Close()
	err = readJSON(res.Body, &asset)
	return asset, err
}

// OpenAsset streams the original bytes. The caller must close the returned body.
func (c *Client) OpenAsset(ctx context.Context, hash string) (store.Asset, io.ReadCloser, error) {
	if !assetIDPattern.MatchString(hash) {
		return store.Asset{}, nil, errors.New("invalid asset SHA-256")
	}
	res, err := c.request(ctx, http.MethodGet, "/assets/"+hash, "", nil)
	if err != nil {
		return store.Asset{}, nil, err
	}
	asset := store.Asset{SHA256: hash, MediaType: res.Header.Get("Content-Type"), Size: res.ContentLength}
	return asset, res.Body, nil
}

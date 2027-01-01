package store

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	VersionKindUpstream   = "upstream"
	VersionKindCheckpoint = "checkpoint"

	BaselineKnown   = "known"
	BaselineUnknown = "unknown"

	SiteResultCreated        = "created"
	SiteResultUnchanged      = "unchanged"
	SiteResultGalleryUpdated = "gallery_updated"
	SiteResultVersionSaved   = "version_saved"
)

type CardVersionSummary struct {
	ID               string          `json:"id"`
	Version          int             `json:"version"`
	Kind             string          `json:"kind"`
	CoverAsset       *string         `json:"cover_asset,omitempty"`
	LorebookID       *string         `json:"lorebook_id,omitempty"`
	LorebookRevision *int64          `json:"lorebook_revision,omitempty"`
	Source           json.RawMessage `json:"source"`
	ContentHash      string          `json:"content_hash"`
	CreatedAt        int64           `json:"created_at"`
	// ChangedFields compares an upstream version with the previous upstream version.
	ChangedFields []string `json:"changed_fields,omitempty"`
}

// VersionDifferences reports the components that differ from the working copy.
type VersionDifferences struct {
	Content  bool `json:"content"`
	Cover    bool `json:"cover"`
	Lorebook bool `json:"lorebook"`
}

type CardVersion struct {
	CardVersionSummary
	Document    json.RawMessage    `json:"document"`
	Lorebook    json.RawMessage    `json:"lorebook,omitempty"`
	Differences VersionDifferences `json:"differences"`
	StateToken  string             `json:"state_token"`
}

type CardVersionList struct {
	CardID                string               `json:"card_id"`
	BaselineState         string               `json:"baseline_state"`
	AppliedVersion        *int                 `json:"applied_version,omitempty"`
	LatestUpstreamVersion *int                 `json:"latest_upstream_version,omitempty"`
	UpdateAvailable       bool                 `json:"update_available"`
	StateToken            string               `json:"state_token"`
	Versions              []CardVersionSummary `json:"versions"`
}

type ApplyCardVersionRequest struct {
	StateToken string `json:"state_token"`
	Content    *bool  `json:"content,omitempty"`
	Cover      *bool  `json:"cover,omitempty"`
	Lorebook   *bool  `json:"lorebook,omitempty"`
}

type ApplyCardVersionResult struct {
	Card              Card   `json:"card"`
	CheckpointVersion *int   `json:"checkpoint_version,omitempty"`
	AppliedVersion    *int   `json:"applied_version,omitempty"`
	StateToken        string `json:"state_token"`
}

// checkpointSource records the upstream version that the working copy used.
type checkpointSource struct {
	AppliedVersion *int `json:"applied_version"`
}

// cardSnapshot is one complete card state. An empty artwork hash means no cover.
type cardSnapshot struct {
	document, book json.RawMessage
	cover          *string
	artwork        string
	bookID         *string
	bookRevision   *int64
}

func ptrInt(v int) *int { return &v }

// canonicalJSON ignores whitespace and key order. It keeps the exact number text.
func canonicalJSON(raw json.RawMessage) ([]byte, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return []byte("null"), nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

func sameJSON(a, b json.RawMessage) (bool, error) {
	x, err := canonicalJSON(a)
	if err != nil {
		return false, err
	}
	y, err := canonicalJSON(b)
	return bytes.Equal(x, y), err
}

// canonicalCard covers every character field, but not the format wrapper.
func canonicalCard(doc json.RawMessage) ([]byte, error) {
	fields, _, err := cardFields(doc)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return canonicalJSON(raw)
}

func sameCard(a, b json.RawMessage) (bool, error) {
	x, err := canonicalCard(a)
	if err != nil {
		return false, err
	}
	y, err := canonicalCard(b)
	return bytes.Equal(x, y), err
}

func (c cardSnapshot) hash() (string, error) {
	doc, err := canonicalCard(c.document)
	if err != nil {
		return "", err
	}
	book, err := canonicalJSON(c.book)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(bytes.Join([][]byte{doc, book, []byte(c.artwork)}, []byte{0}))
	return hex.EncodeToString(sum[:]), nil
}

// artworkHash covers the image and animation chunks. It skips text and time
// chunks, because a site can rewrite the card text without changing the art.
func artworkHash(assetsDir string, asset *string) (string, error) {
	if asset == nil {
		return "", nil
	}
	f, err := os.Open(filepath.Join(assetsDir, *asset))
	if err != nil {
		return "", err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	h := sha256.New()
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || !bytes.Equal(header[:], pngSignature) {
		return "", fmt.Errorf("%w: invalid PNG signature", ErrInvalid)
	}
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return "", fmt.Errorf("%w: incomplete PNG", ErrInvalid)
		}
		var out io.Writer = h
		switch string(header[4:]) {
		case "tEXt", "zTXt", "iTXt", "tIME":
			out = io.Discard
		}
		_, _ = out.Write(header[:])
		if _, err := io.CopyN(out, r, int64(binary.BigEndian.Uint32(header[:4]))+4); err != nil {
			return "", fmt.Errorf("%w: incomplete PNG", ErrInvalid)
		}
		if string(header[4:]) == "IEND" {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
	}
}

func workingSnapshot(ctx context.Context, q querier, cardID string) (cardSnapshot, error) {
	var c cardSnapshot
	var doc string
	var book sql.NullString
	err := q.QueryRowContext(ctx, `
		SELECT d.document, c.cover_asset, l.lorebook_id, r.revision, r.document
		FROM cards c JOIN card_documents d ON d.card_id = c.id
		LEFT JOIN card_lorebooks l ON l.card_id = c.id
		LEFT JOIN lorebook_revisions r ON r.lorebook_id = l.lorebook_id AND r.revision = COALESCE(l.pinned_revision,
			(SELECT MAX(revision) FROM lorebook_revisions WHERE lorebook_id = l.lorebook_id))
		WHERE c.id = ?`, cardID).Scan(&doc, &c.cover, &c.bookID, &c.bookRevision, &book)
	c.document, c.book = json.RawMessage(doc), json.RawMessage(book.String)
	return c, missing(err, "card")
}

// differences compares a saved version with the working copy.
func differences(assetsDir string, saved, working cardSnapshot) (VersionDifferences, error) {
	var d VersionDifferences
	same, err := sameCard(saved.document, working.document)
	if err != nil {
		return d, err
	}
	d.Content = !same
	if same, err = sameJSON(saved.book, working.book); err != nil {
		return d, err
	}
	d.Lorebook = !same
	if saved.cover != nil && working.cover != nil && *saved.cover == *working.cover {
		return d, nil
	}
	artwork, err := artworkHash(assetsDir, working.cover)
	d.Cover = artwork != saved.artwork
	return d, err
}

const versionColumns = `v.id, v.version, v.kind, v.cover_asset, v.artwork_hash, v.lorebook_id, v.lorebook_revision,
	v.source, v.content_hash, v.created_at, v.document, r.document
	FROM card_versions v LEFT JOIN lorebook_revisions r ON r.lorebook_id = v.lorebook_id AND r.revision = v.lorebook_revision`

func readVersion(row interface{ Scan(...any) error }) (CardVersionSummary, cardSnapshot, error) {
	var v CardVersionSummary
	var c cardSnapshot
	var source, doc string
	var book sql.NullString
	err := row.Scan(&v.ID, &v.Version, &v.Kind, &v.CoverAsset, &c.artwork, &v.LorebookID, &v.LorebookRevision,
		&source, &v.ContentHash, &v.CreatedAt, &doc, &book)
	v.Source = json.RawMessage(source)
	c.document, c.book = json.RawMessage(doc), json.RawMessage(book.String)
	c.cover, c.bookID, c.bookRevision = v.CoverAsset, v.LorebookID, v.LorebookRevision
	return v, c, missing(err, "card version")
}

func insertVersion(ctx context.Context, tx *sql.Tx, cardID, kind string, c cardSnapshot, source any, createdAt int64) (int, error) {
	hash, err := c.hash()
	if err != nil {
		return 0, err
	}
	raw, err := json.Marshal(source)
	if err != nil {
		return 0, err
	}
	var version int
	err = tx.QueryRowContext(ctx, `
		INSERT INTO card_versions (id, card_id, version, kind, document, cover_asset, artwork_hash,
			lorebook_id, lorebook_revision, source, content_hash, created_at)
		VALUES (?1, ?2, (SELECT COALESCE(MAX(version), 0) + 1 FROM card_versions WHERE card_id = ?2), ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11)
		RETURNING version`,
		id(), cardID, kind, string(c.document), c.cover, c.artwork, c.bookID, c.bookRevision, string(raw), hash, createdAt).Scan(&version)
	return version, err
}

func setVersionState(ctx context.Context, tx *sql.Tx, cardID string, applied *int, baseline string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO card_version_state VALUES (?, ?, ?)
		ON CONFLICT(card_id) DO UPDATE SET applied_version = excluded.applied_version, baseline_state = excluded.baseline_state`,
		cardID, applied, baseline)
	return err
}

// versionState returns a nil version number if there is none.
func versionState(ctx context.Context, q querier, cardID string) (applied, latest *int, baseline string, err error) {
	err = q.QueryRowContext(ctx, `
		SELECT s.applied_version, COALESCE(s.baseline_state, 'unknown'),
			(SELECT MAX(version) FROM card_versions WHERE card_id = c.id AND kind = 'upstream')
		FROM cards c LEFT JOIN card_version_state s ON s.card_id = c.id WHERE c.id = ?`, cardID).
		Scan(&applied, &baseline, &latest)
	return applied, latest, baseline, missing(err, "card")
}

func updatePending(applied, latest *int) bool {
	return latest != nil && (applied == nil || *latest > *applied)
}

// siteSave is one upstream card that a browser sent.
type siteSave struct {
	source       SiteSource
	snapshot     cardSnapshot
	asset        string // The original file, or empty for structured site data.
	gallery      []string
	missingCover bool // The client could not supply a cover.
	// receipt records the original file with the lorebook of the new version.
	receipt func(cardSnapshot) error
}

func (s *Store) recordFirstVersion(ctx context.Context, tx *sql.Tx, cardID string, in siteSave) (int, error) {
	version, err := insertVersion(ctx, tx, cardID, VersionKindUpstream, in.snapshot, in.source, now())
	if err != nil {
		return 0, err
	}
	return version, setVersionState(ctx, tx, cardID, &version, BaselineKnown)
}

// recordSiteSave adds a changed upstream card to the history of an existing
// card. It never changes the working copy.
func (s *Store) recordSiteSave(ctx context.Context, tx *sql.Tx, cardID string, bySource bool, in siteSave) (SiteImportResult, error) {
	result := SiteImportResult{CardID: cardID, Duplicate: true, Result: SiteResultUnchanged}
	if err := tx.QueryRowContext(ctx, "SELECT title FROM cards WHERE id = ?", cardID).Scan(&result.CardName); err != nil {
		return result, missing(err, "card")
	}
	added, err := addGalleryAssets(ctx, tx, cardID, in.gallery)
	if err != nil {
		return result, err
	}
	if added {
		result.Result = SiteResultGalleryUpdated
	}
	applied, latest, _, err := versionState(ctx, tx, cardID)
	if err != nil {
		return result, err
	}
	if latest == nil {
		if err := recoverVersions(ctx, tx, s.assetsDir, cardID, in.asset); err != nil {
			return result, err
		}
		if applied, latest, _, err = versionState(ctx, tx, cardID); err != nil {
			return result, err
		}
	}
	working, err := workingSnapshot(ctx, tx, cardID)
	if err != nil {
		return result, err
	}
	snapshot := in.snapshot
	books := []cardSnapshot{working}
	if latest != nil {
		_, previous, err := readVersion(tx.QueryRowContext(ctx, "SELECT "+versionColumns+" WHERE v.card_id = ? AND v.version = ?", cardID, *latest))
		if err != nil {
			return result, err
		}
		books = []cardSnapshot{previous, working}
		// A failed cover download is not an upstream change.
		if in.missingCover {
			snapshot.cover, snapshot.artwork = previous.cover, previous.artwork
		}
	}
	hash, err := snapshot.hash()
	if err != nil {
		return result, err
	}
	err = tx.QueryRowContext(ctx, "SELECT version FROM card_versions WHERE card_id = ? AND kind = 'upstream' AND content_hash = ?", cardID, hash).
		Scan(&result.Version)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	// A similar card from another source is a duplicate, not an update to this source.
	if !bySource && latest != nil {
		result.Version = *latest
		return result, nil
	}

	if len(snapshot.book) != 0 {
		for _, other := range books {
			same, err := sameJSON(snapshot.book, other.book)
			if err != nil {
				return result, err
			}
			if same {
				snapshot.bookID, snapshot.bookRevision = other.bookID, other.bookRevision
				break
			}
		}
		if snapshot.bookID == nil {
			l, err := newLorebook(ctx, tx, snapshot.book)
			if err != nil {
				return result, err
			}
			if err := recordLorebookOrigin(ctx, tx, l.ID, cardID, "imported"); err != nil {
				return result, err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO version_only_lorebooks VALUES (?)", l.ID); err != nil {
				return result, err
			}
			snapshot.bookID, snapshot.bookRevision = &l.ID, &l.Revision
		}
	}
	if in.receipt != nil {
		if err := in.receipt(snapshot); err != nil {
			return result, err
		}
	}
	if result.Version, err = insertVersion(ctx, tx, cardID, VersionKindUpstream, snapshot, in.source, now()); err != nil {
		return result, err
	}
	diff, err := differences(s.assetsDir, snapshot, working)
	if err != nil {
		return result, err
	}
	matchesWorking := diff == VersionDifferences{}
	if matchesWorking {
		applied = &result.Version
	}
	if !matchesWorking || latest != nil {
		result.Result, result.Duplicate = SiteResultVersionSaved, false
	}
	return result, setVersionState(ctx, tx, cardID, applied, BaselineKnown)
}

// recoverVersions rebuilds upstream versions from the import receipts of a
// card without versions. A receipt for asset counts even without a site.
func recoverVersions(ctx context.Context, tx *sql.Tx, assetsDir, cardID, asset string) error {
	working, err := workingSnapshot(ctx, tx, cardID)
	if err != nil {
		return err
	}
	type receipt struct {
		asset, mediaType, source, site string
		bookID                         *string
		bookRevision                   *int64
		book                           sql.NullString
		importedAt                     int64
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT i.asset, a.media_type, i.source, COALESCE(json_extract(i.source, '$.site'), ''),
			i.lorebook_id, i.lorebook_revision, r.document, i.imported_at
		FROM imports i JOIN assets a ON a.sha256 = i.asset
		LEFT JOIN lorebook_revisions r ON r.lorebook_id = i.lorebook_id AND r.revision = i.lorebook_revision
		WHERE i.card_id = ? AND i.kind = 'card' ORDER BY i.imported_at, i.id`, cardID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var receipts []receipt
	for rows.Next() {
		var r receipt
		if err := rows.Scan(&r.asset, &r.mediaType, &r.source, &r.site, &r.bookID, &r.bookRevision, &r.book, &r.importedAt); err != nil {
			return err
		}
		if r.site != "" || r.asset == asset {
			receipts = append(receipts, r)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}

	workingText, err := duplicateCanonical(string(working.document), true)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var applied *int
	exact := false
	for _, r := range receipts {
		c := cardSnapshot{book: json.RawMessage(r.book.String), bookID: r.bookID, bookRevision: r.bookRevision}
		// An unreadable original leaves the baseline unknown. It must not block the upgrade.
		if c.document, err = originalDocument(assetsDir, r.asset, r.mediaType); err != nil {
			continue
		}
		if r.mediaType == "image/png" {
			c.cover = &r.asset
			if c.artwork, err = artworkHash(assetsDir, c.cover); err != nil {
				continue
			}
		}
		// These sites can fill blank fields that the original file does not have.
		if r.site == "chub" || r.site == "characterhub" || r.site == "character_tavern" {
			filled, err := sitePNGDocument(r.site, c.document, working.document)
			if err == nil && filled != nil {
				if same, err := sameCard(filled, working.document); err == nil && same {
					c.document = filled
				}
			}
		}
		hash, err := c.hash()
		if err != nil || seen[hash] {
			continue
		}
		seen[hash] = true
		version, err := insertVersion(ctx, tx, cardID, VersionKindUpstream, c, json.RawMessage(r.source), r.importedAt)
		if err != nil {
			return err
		}
		if applied == nil {
			applied = &version // The card came from its first import.
		}
		if exact {
			continue
		}
		diff, err := differences(assetsDir, c, working)
		if err != nil {
			return err
		}
		// A merge keeps the receipts of both cards and combines their tags.
		text, err := duplicateCanonical(string(c.document), true)
		if err != nil {
			return err
		}
		if exact = diff == (VersionDifferences{}); exact || text == workingText {
			applied = &version
		}
	}
	baseline := BaselineUnknown
	if applied != nil {
		baseline = BaselineKnown
	}
	return setVersionState(ctx, tx, cardID, applied, baseline)
}

func originalDocument(assetsDir, asset, mediaType string) (json.RawMessage, error) {
	f, err := os.Open(filepath.Join(assetsDir, asset))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var raw json.RawMessage
	if mediaType == "image/png" {
		raw, err = pngDocument(f, true)
	} else {
		raw, err = io.ReadAll(io.LimitReader(f, MaxDocument+1))
	}
	if err != nil {
		return nil, err
	}
	doc, _, _, err := cardParts(raw)
	return doc, err
}

func migrateToV8(ctx context.Context, db *sql.DB, assetsDir string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, schemaV8); err != nil {
		return err
	}
	var encoded string
	if err := tx.QueryRowContext(ctx, "SELECT json_group_array(id) FROM cards").Scan(&encoded); err != nil {
		return err
	}
	var cards []string
	if err := json.Unmarshal([]byte(encoded), &cards); err != nil {
		return err
	}
	for _, cardID := range cards {
		if err := recoverVersions(ctx, tx, assetsDir, cardID, ""); err != nil {
			return fmt.Errorf("card %s: %w", cardID, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "PRAGMA user_version = 8"); err != nil {
		return err
	}
	return tx.Commit()
}

// cardStateToken covers the working copy, its lorebook, and the version history.
func cardStateToken(ctx context.Context, q querier, cardID string) (string, error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, query := range []string{
		`SELECT json_array(id, title, cover_asset, updated_at) FROM cards WHERE id = ?`,
		`SELECT document FROM card_documents WHERE card_id = ?`,
		`SELECT document FROM card_metadata WHERE card_id = ?`,
		`SELECT json_array(lorebook_id, pinned_revision, (SELECT MAX(revision) FROM lorebook_revisions r WHERE r.lorebook_id = l.lorebook_id))
			FROM card_lorebooks l WHERE card_id = ?`,
		`SELECT json_array(applied_version, baseline_state) FROM card_version_state WHERE card_id = ?`,
		`SELECT json_group_array(id ORDER BY version) FROM card_versions WHERE card_id = ?`,
	} {
		var part string
		if err := q.QueryRowContext(ctx, query, cardID).Scan(&part); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		_ = enc.Encode(part)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Store) ListCardVersions(ctx context.Context, cardID string) (CardVersionList, error) {
	list := CardVersionList{CardID: cardID, Versions: []CardVersionSummary{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return list, err
	}
	defer tx.Rollback()
	list.AppliedVersion, list.LatestUpstreamVersion, list.BaselineState, err = versionState(ctx, tx, cardID)
	if err != nil {
		return list, err
	}
	list.UpdateAvailable = updatePending(list.AppliedVersion, list.LatestUpstreamVersion)
	if list.StateToken, err = cardStateToken(ctx, tx, cardID); err != nil {
		return list, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+versionColumns+" WHERE v.card_id = ? ORDER BY v.version", cardID)
	if err != nil {
		return list, err
	}
	defer rows.Close()
	var previous *cardSnapshot
	for rows.Next() {
		v, c, err := readVersion(rows)
		if err != nil {
			return list, err
		}
		if v.Kind == VersionKindUpstream {
			if previous != nil {
				if v.ChangedFields, err = changedFields(*previous, c); err != nil {
					return list, err
				}
			}
			previous = &c
		}
		list.Versions = append([]CardVersionSummary{v}, list.Versions...)
	}
	return list, rows.Err()
}

func (s *Store) GetCardVersion(ctx context.Context, cardID string, version int) (CardVersion, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return CardVersion{}, err
	}
	defer tx.Rollback()
	summary, saved, err := readVersion(tx.QueryRowContext(ctx, "SELECT "+versionColumns+" WHERE v.card_id = ? AND v.version = ?", cardID, version))
	if err != nil {
		return CardVersion{}, err
	}
	working, err := workingSnapshot(ctx, tx, cardID)
	if err != nil {
		return CardVersion{}, err
	}
	result := CardVersion{CardVersionSummary: summary, Document: saved.document}
	if len(saved.book) != 0 {
		result.Lorebook = saved.book
	}
	if result.Differences, err = differences(s.assetsDir, saved, working); err != nil {
		return CardVersion{}, err
	}
	result.StateToken, err = cardStateToken(ctx, tx, cardID)
	return result, err
}

// ApplyCardVersion copies the selected parts of a version to the working copy.
// It saves the working copy as a checkpoint first.
func (s *Store) ApplyCardVersion(ctx context.Context, cardID string, version int, req ApplyCardVersionRequest) (ApplyCardVersionResult, error) {
	content, cover, lorebook := true, true, true
	if req.Content != nil || req.Cover != nil || req.Lorebook != nil {
		selected := func(v *bool) bool { return v != nil && *v }
		content, cover, lorebook = selected(req.Content), selected(req.Cover), selected(req.Lorebook)
	}
	if !content && !cover && !lorebook {
		return ApplyCardVersionResult{}, fmt.Errorf("%w: select at least one part to apply", ErrInvalid)
	}
	var result ApplyCardVersionResult
	err := s.write(ctx, func(tx *sql.Tx) error {
		applied, _, _, err := versionState(ctx, tx, cardID)
		if err != nil {
			return err
		}
		token, err := cardStateToken(ctx, tx, cardID)
		if err != nil {
			return err
		}
		if req.StateToken != token {
			return fmt.Errorf("%w: the card or its version history changed, reopen the card", ErrConflict)
		}
		target, saved, err := readVersion(tx.QueryRowContext(ctx, "SELECT "+versionColumns+" WHERE v.card_id = ? AND v.version = ?", cardID, version))
		if err != nil {
			return err
		}
		working, err := workingSnapshot(ctx, tx, cardID)
		if err != nil {
			return err
		}
		diff, err := differences(s.assetsDir, saved, working)
		if err != nil {
			return err
		}
		content, cover, lorebook = content && diff.Content, cover && diff.Cover, lorebook && diff.Lorebook
		if content || cover || lorebook {
			if working.artwork, err = artworkHash(s.assetsDir, working.cover); err != nil {
				return err
			}
			checkpoint, err := insertVersion(ctx, tx, cardID, VersionKindCheckpoint, working, checkpointSource{applied}, now())
			if err != nil {
				return err
			}
			result.CheckpointVersion = &checkpoint
			if _, err := tx.ExecContext(ctx, "UPDATE cards SET updated_at = ? WHERE id = ?", now(), cardID); err != nil {
				return err
			}
		}
		if content {
			_, title, _, err := cardParts(saved.document)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE card_documents SET document = ? WHERE card_id = ?", string(saved.document), cardID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE cards SET title = ? WHERE id = ?", title, cardID); err != nil {
				return err
			}
		}
		if cover {
			if _, err := tx.ExecContext(ctx, "UPDATE cards SET cover_asset = ? WHERE id = ?", saved.cover, cardID); err != nil {
				return err
			}
		}
		if lorebook {
			// Link the saved revision. Other cards can share the current lorebook.
			var link *BookLink
			if saved.bookID != nil {
				link = &BookLink{ID: *saved.bookID, PinnedRevision: saved.bookRevision}
			}
			if err := setBookLink(ctx, tx, cardID, link); err != nil {
				return err
			}
		}
		// A version counts as applied only if no part still differs.
		if diff.Content == content && diff.Cover == cover && diff.Lorebook == lorebook {
			applied = &target.Version
			if target.Kind == VersionKindCheckpoint {
				var source checkpointSource
				if err := json.Unmarshal(target.Source, &source); err != nil {
					return err
				}
				applied = source.AppliedVersion
			}
			if err := setVersionState(ctx, tx, cardID, applied, BaselineKnown); err != nil {
				return err
			}
		}
		result.AppliedVersion = applied
		if result.Card, err = getCard(ctx, tx, cardID); err != nil {
			return err
		}
		result.StateToken, err = cardStateToken(ctx, tx, cardID)
		return err
	})
	if err != nil {
		return ApplyCardVersionResult{}, err
	}
	return result, nil
}

var versionFieldLabels = []struct{ label, key, legacy string }{
	{"name", "name", "char_name"}, {"description", "description", "char_persona"}, {"personality", "personality", ""},
	{"scenario", "scenario", "world_scenario"}, {"first message", "first_mes", "char_greeting"},
	{"greetings", "alternate_greetings", ""}, {"example messages", "mes_example", "example_dialogue"},
	{"tags", "tags", ""}, {"creator notes", "creator_notes", ""}, {"creator", "creator", ""},
	{"card version", "character_version", ""}, {"system prompt", "system_prompt", ""},
	{"post-history instructions", "post_history_instructions", ""}, {"extensions", "extensions", ""},
}

func changedFields(before, after cardSnapshot) ([]string, error) {
	a, _, err := cardFields(before.document)
	if err != nil {
		return nil, err
	}
	b, _, err := cardFields(after.document)
	if err != nil {
		return nil, err
	}
	var changed []string
	for _, field := range versionFieldLabels {
		differs := false
		for _, key := range []string{field.key, field.legacy} {
			same, err := sameJSON(a[key], b[key])
			if err != nil {
				return nil, err
			}
			differs = differs || !same
			delete(a, key)
			delete(b, key)
		}
		if differs {
			changed = append(changed, field.label)
		}
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if same, err := sameJSON(x, y); err != nil {
		return nil, err
	} else if !same {
		changed = append(changed, "other fields")
	}
	if before.artwork != after.artwork {
		changed = append(changed, "artwork")
	}
	if same, err := sameJSON(before.book, after.book); err != nil {
		return nil, err
	} else if !same {
		changed = append(changed, "lorebook")
	}
	return changed, nil
}

func canonicalSourceURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if port := u.Port(); port != "" && port != "443" && port != "80" {
		host += ":" + port
	}
	// The page path identifies the card. Sites use the query and fragment for view state.
	return host + strings.TrimRight(u.EscapedPath(), "/")
}

// findSiteCard matches the site and remote ID, then the site and page URL. Two
// matches are a conflict unless only one of them holds this exact content.
func findSiteCard(ctx context.Context, tx *sql.Tx, source SiteSource, contentHash string) (string, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT card_id, COALESCE(json_extract(document, '$.importSourceSite'), ''),
			COALESCE(json_extract(document, '$.importSourceUrl'), ''), COALESCE(json_extract(document, '$.importSourceRemoteId'), '')
		FROM card_metadata WHERE json_extract(document, '$.importSource') = 'url'
		UNION SELECT card_id, COALESCE(json_extract(source, '$.site'), ''),
			COALESCE(json_extract(source, '$.url'), ''), COALESCE(json_extract(source, '$.remote_id'), '')
		FROM imports WHERE kind = 'card' AND card_id IS NOT NULL
		UNION SELECT card_id, COALESCE(json_extract(source, '$.site'), ''),
			COALESCE(json_extract(source, '$.url'), ''), COALESCE(json_extract(source, '$.remote_id'), '')
		FROM card_versions WHERE kind = 'upstream'`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	page := canonicalSourceURL(source.URL)
	byID, byURL, otherID := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var card, site, address, remoteID string
		if err := rows.Scan(&card, &site, &address, &remoteID); err != nil {
			return "", err
		}
		// Older private metadata has a page URL without a site name.
		if site != source.Site && site != "" {
			continue
		}
		if site != "" && source.RemoteID != "" && remoteID != "" {
			if remoteID == source.RemoteID {
				byID[card] = true
			} else {
				otherID[card] = true
			}
		}
		if page != "" && canonicalSourceURL(address) == page {
			byURL[card] = true
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return "", err
	}
	matches := byID
	if len(matches) == 0 {
		matches = byURL
		for card := range otherID {
			delete(matches, card)
		}
	}
	var match, exact string
	exactCount := 0
	for card := range matches {
		match = card
		var found bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM card_versions WHERE card_id = ? AND kind = 'upstream' AND content_hash = ?)",
			card, contentHash).Scan(&found); err != nil {
			return "", err
		}
		if found {
			exact = card
			exactCount++
		}
	}
	switch {
	case len(matches) < 2:
		return match, nil
	case exactCount == 1:
		return exact, nil
	}
	return "", fmt.Errorf("%w: %d library cards use this source, merge or delete the extra cards first", ErrConflict, len(matches))
}

// mergeCardVersions moves the history of a merged card after the survivor's history.
func mergeCardVersions(ctx context.Context, tx *sql.Tx, survivorID, otherID string) error {
	applied, latest, baseline, err := versionState(ctx, tx, survivorID)
	if err != nil {
		return err
	}
	otherApplied, otherLatest, otherBaseline, err := versionState(ctx, tx, otherID)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM card_version_state WHERE card_id = ?", otherID); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT o.id, o.version, o.kind, o.source, s.version FROM card_versions o
		LEFT JOIN card_versions s ON s.card_id = ? AND s.kind = 'upstream' AND o.kind = 'upstream' AND s.content_hash = o.content_hash
		WHERE o.card_id = ? ORDER BY o.version`, survivorID, otherID)
	if err != nil {
		return err
	}
	defer rows.Close()
	type moved struct {
		id, kind, source string
		version          int
		same             *int
	}
	var versions []moved
	for rows.Next() {
		var m moved
		if err := rows.Scan(&m.id, &m.version, &m.kind, &m.source, &m.same); err != nil {
			return err
		}
		versions = append(versions, m)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	numbers := map[int]int{}
	for _, m := range versions {
		if m.same != nil {
			numbers[m.version] = *m.same // The survivor already has this content.
			continue
		}
		if m.kind == VersionKindCheckpoint {
			var source checkpointSource
			if err := json.Unmarshal([]byte(m.source), &source); err != nil {
				return err
			}
			if source.AppliedVersion != nil {
				source.AppliedVersion = ptrInt(numbers[*source.AppliedVersion])
			}
			raw, err := json.Marshal(source)
			if err != nil {
				return err
			}
			m.source = string(raw)
		}
		var number int
		if err := tx.QueryRowContext(ctx, `
			UPDATE card_versions SET card_id = ?1, source = ?2,
				version = (SELECT COALESCE(MAX(version), 0) + 1 FROM card_versions WHERE card_id = ?1)
			WHERE id = ?3 RETURNING version`, survivorID, m.source, m.id).Scan(&number); err != nil {
			return err
		}
		numbers[m.version] = number
	}
	_, mergedLatest, _, err := versionState(ctx, tx, survivorID)
	if err != nil {
		return err
	}
	switch {
	case !updatePending(applied, latest) && !updatePending(otherApplied, otherLatest):
		applied = mergedLatest // Neither card had an update to review.
	case latest == nil && otherApplied != nil:
		applied = ptrInt(numbers[*otherApplied])
	}
	if otherBaseline == BaselineKnown {
		baseline = BaselineKnown
	}
	return setVersionState(ctx, tx, survivorID, applied, baseline)
}

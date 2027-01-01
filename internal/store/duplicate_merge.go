package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

type DuplicateMergePreview struct {
	StateToken     string            `json:"state_token"`
	PairStateToken string            `json:"pair_state_token"`
	BlockedReasons []string          `json:"blocked_reasons"`
	Tags           []string          `json:"tags"`
	GalleryAssets  []string          `json:"gallery_assets"`
	ImportCount    int               `json:"import_count"`
	CoverAsset     string            `json:"cover_asset"`
	Lorebook       *ResolvedBookLink `json:"lorebook"`
}

type mergeCard struct {
	id, title, document   string
	cover, metadata, book sql.NullString
	pin                   sql.NullInt64
}

// mergeFields retains repeated JSON members and rejects ambiguous tag locations.
func mergeFields(raw string) (duplicateObject, duplicateObject, int, []string, error) {
	if duplicateLossyUnicode(raw) {
		return nil, nil, 0, nil, fmt.Errorf("invalid Unicode")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	value, err := duplicateJSON(dec)
	if err != nil {
		return nil, nil, 0, nil, err
	}
	top, ok := value.(duplicateObject)
	if !ok {
		return nil, nil, 0, nil, fmt.Errorf("not an object")
	}
	fields := top
	dataIndex := -1
	for i, m := range top {
		if m.name == "data" {
			if dataIndex >= 0 {
				return nil, nil, 0, nil, fmt.Errorf("repeated data")
			}
			dataIndex = i
		}
	}
	if dataIndex >= 0 {
		fields, ok = top[dataIndex].value.(duplicateObject)
		if !ok {
			return nil, nil, 0, nil, fmt.Errorf("invalid data")
		}
	}
	tagIndex := -1
	tags := []string{}
	for i, m := range fields {
		if m.name == "tags" {
			if tagIndex >= 0 {
				return nil, nil, 0, nil, fmt.Errorf("repeated tags")
			}
			tagIndex = i
			list, ok := m.value.([]any)
			if !ok {
				return nil, nil, 0, nil, fmt.Errorf("tags are not an array")
			}
			for _, v := range list {
				tag, ok := v.(string)
				if !ok || strings.TrimSpace(tag) == "" {
					return nil, nil, 0, nil, fmt.Errorf("invalid tag")
				}
				tags = append(tags, tag)
			}
		}
	}
	return top, fields, dataIndex, tags, nil
}

// mergeDocumentTags changes only the tags value and retains all other JSON bytes.
func mergeDocumentTags(raw string, tags []string) (string, error) {
	object := []byte(raw)
	offset := 0
	find := func(input []byte, name string) (start, end int, found bool, count int, err error) {
		dec := json.NewDecoder(bytes.NewReader(input))
		if _, err = dec.Token(); err != nil {
			return
		}
		for dec.More() {
			var token json.Token
			if token, err = dec.Token(); err != nil {
				return
			}
			var value json.RawMessage
			if err = dec.Decode(&value); err != nil {
				return
			}
			count++
			if token == name {
				end = int(dec.InputOffset())
				start = end - len(value)
				found = true
			}
		}
		_, err = dec.Token()
		return
	}
	start, end, found, _, err := find(object, "data")
	if err != nil {
		return "", err
	}
	if found {
		offset = start
		object = object[start:end]
	}
	start, end, found, count, err := find(object, "tags")
	if err != nil {
		return "", err
	}
	if !found && len(tags) == 0 {
		return raw, nil
	}
	encoded, err := json.Marshal(tags)
	if err != nil {
		return "", err
	}
	if !found {
		start = len(bytes.TrimRight(object, " \t\r\n")) - 1
		end = start
		prefix := `"tags":`
		if count > 0 {
			prefix = "," + prefix
		}
		encoded = append([]byte(prefix), encoded...)
	}
	start += offset
	end += offset
	return raw[:start] + string(encoded) + raw[end:], nil
}

func (s *Store) PreviewDuplicateMerge(ctx context.Context, survivorID, otherID, coverAsset string) (DuplicateMergePreview, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DuplicateMergePreview{}, err
	}
	defer tx.Rollback()
	p, _, err := previewDuplicateMerge(ctx, tx, survivorID, otherID, coverAsset)
	return p, err
}

func previewDuplicateMerge(ctx context.Context, tx *sql.Tx, survivorID, otherID, coverAsset string) (DuplicateMergePreview, string, error) {
	p := DuplicateMergePreview{BlockedReasons: []string{}, Tags: []string{}, GalleryAssets: []string{}, CoverAsset: coverAsset}
	if survivorID == "" || otherID == "" || survivorID == otherID {
		return p, "", fmt.Errorf("%w: select two different cards", ErrInvalid)
	}
	cards := make([]mergeCard, 2)
	for i, id := range []string{survivorID, otherID} {
		c := &cards[i]
		c.id = id
		err := tx.QueryRowContext(ctx, `SELECT c.title,d.document,c.cover_asset,m.document,l.lorebook_id,l.pinned_revision FROM cards c JOIN card_documents d ON d.card_id=c.id LEFT JOIN card_metadata m ON m.card_id=c.id LEFT JOIN card_lorebooks l ON l.card_id=c.id WHERE c.id=?`, id).Scan(&c.title, &c.document, &c.cover, &c.metadata, &c.book, &c.pin)
		if err != nil {
			return p, "", missing(err, "card")
		}
	}
	a, b := cards[0], cards[1]
	keyA, err := duplicateCanonical(a.document, true)
	if err != nil {
		return p, "", err
	}
	keyB, err := duplicateCanonical(b.document, true)
	if err != nil {
		return p, "", err
	}
	if keyA != keyB || a.title != b.title {
		p.BlockedReasons = append(p.BlockedReasons, "Card content differs")
	}
	if a.metadata.Valid != b.metadata.Valid {
		p.BlockedReasons = append(p.BlockedReasons, "Private metadata differs")
	} else if a.metadata.Valid {
		x, e := duplicateCanonical(a.metadata.String, false)
		if e != nil {
			return p, "", e
		}
		y, e := duplicateCanonical(b.metadata.String, false)
		if e != nil {
			return p, "", e
		}
		if x != y {
			p.BlockedReasons = append(p.BlockedReasons, "Private metadata differs")
		}
	}
	if a.book.Valid && b.book.Valid && (a.book != b.book || a.pin != b.pin) {
		p.BlockedReasons = append(p.BlockedReasons, "Lorebook links differ")
	}
	link := a
	if !link.book.Valid {
		link = b
	}
	if link.book.Valid {
		var pin *int64
		if link.pin.Valid {
			pin = &link.pin.Int64
		}
		revision, err := bookRevision(ctx, tx, link.book.String, pin)
		if err != nil {
			return p, "", err
		}
		p.Lorebook = &ResolvedBookLink{BookLink: BookLink{ID: link.book.String, PinnedRevision: pin}, Revision: revision}
	}
	if coverAsset != "" && (!a.cover.Valid || a.cover.String != coverAsset) && (!b.cover.Valid || b.cover.String != coverAsset) {
		return p, "", fmt.Errorf("%w: cover must belong to a selected card", ErrInvalid)
	}
	if coverAsset == "" && (a.cover.Valid || b.cover.Valid) {
		return p, "", fmt.Errorf("%w: select a card cover", ErrInvalid)
	}
	_, _, _, tagsA, e1 := mergeFields(a.document)
	_, _, _, tagsB, e2 := mergeFields(b.document)
	mergedDoc := a.document
	if e1 != nil || e2 != nil {
		p.BlockedReasons = append(p.BlockedReasons, "Tags cannot be merged safely")
	} else {
		seen := map[string]bool{}
		for _, tag := range append(tagsA, tagsB...) {
			key := cases.Lower(language.Und).String(strings.TrimFunc(norm.NFKC.String(tag), func(r rune) bool {
				return r == '\ufeff' || (r != '\u0085' && unicode.IsSpace(r))
			}))
			if !seen[key] {
				seen[key] = true
				p.Tags = append(p.Tags, tag)
			}
		}
		mergedDoc, err = mergeDocumentTags(a.document, p.Tags)
		if err != nil {
			return p, "", err
		}
		if len(mergedDoc) > MaxDocument {
			p.BlockedReasons = append(p.BlockedReasons, "Merged document exceeds the size limit")
		}
	}
	var receipts int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM ardia_copies WHERE card_id IN (?,?)`, survivorID, otherID).Scan(&receipts); err != nil {
		return p, "", err
	}
	if receipts > 1 {
		p.BlockedReasons = append(p.BlockedReasons, "Both cards have Ardia receipts")
	}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM imports WHERE card_id IN (?,?)`, survivorID, otherID).Scan(&p.ImportCount); err != nil {
		return p, "", err
	}
	seenGallery := map[string]bool{}
	add := func(asset string) {
		if asset != "" && !seenGallery[asset] {
			seenGallery[asset] = true
			p.GalleryAssets = append(p.GalleryAssets, asset)
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT asset FROM card_gallery WHERE card_id IN (?,?) ORDER BY CASE card_id WHEN ? THEN 0 ELSE 1 END,position`, survivorID, otherID, survivorID)
	if err != nil {
		return p, "", err
	}
	for rows.Next() {
		var asset string
		if err := rows.Scan(&asset); err != nil {
			rows.Close()
			return p, "", err
		}
		add(asset)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return p, "", err
	}
	if a.cover.Valid && a.cover.String != coverAsset {
		add(a.cover.String)
	}
	if b.cover.Valid && b.cover.String != coverAsset {
		add(b.cover.String)
	}
	// Hash every card-owned row and linked revision, including provenance and receipt fields.
	queries := []string{
		`SELECT coalesce(json_group_array(json_array(id,title,cover_asset,created_at,updated_at)),'[]') FROM (SELECT * FROM cards WHERE id IN (?,?) ORDER BY id)`,
		`SELECT coalesce(json_group_array(json_array(card_id,document)),'[]') FROM (SELECT * FROM card_documents WHERE card_id IN (?,?) ORDER BY card_id)`,
		`SELECT coalesce(json_group_array(json_array(card_id,document)),'[]') FROM (SELECT * FROM card_metadata WHERE card_id IN (?,?) ORDER BY card_id)`,
		`SELECT coalesce(json_group_array(json_array(card_id,lorebook_id,pinned_revision)),'[]') FROM (SELECT * FROM card_lorebooks WHERE card_id IN (?,?) ORDER BY card_id)`,
		`SELECT coalesce(json_group_array(json_array(lorebook_id,revision,title,document,created_at)),'[]') FROM (SELECT * FROM lorebook_revisions WHERE lorebook_id IN (SELECT lorebook_id FROM card_lorebooks WHERE card_id IN (?,?)) ORDER BY lorebook_id,revision)`,
		`SELECT coalesce(json_group_array(json_array(position,card_id,asset)),'[]') FROM (SELECT * FROM card_gallery WHERE card_id IN (?,?) ORDER BY position)`,
		`SELECT coalesce(json_group_array(json_array(id,kind,asset,card_id,lorebook_id,lorebook_revision,source,imported_at)),'[]') FROM (SELECT * FROM imports WHERE card_id IN (?,?) ORDER BY id)`,
		`SELECT coalesce(json_group_array(json_array(import_id,lorebook_id,revision,relation)),'[]') FROM (SELECT * FROM image_lorebooks WHERE import_id IN (SELECT id FROM imports WHERE card_id IN (?,?)) ORDER BY import_id,lorebook_id,revision,relation)`,
		`SELECT coalesce(json_group_array(json_array(source_id,card_id,payload_sha256,metadata,copied_at)),'[]') FROM (SELECT * FROM ardia_copies WHERE card_id IN (?,?) ORDER BY source_id)`,
		`SELECT coalesce(json_group_array(json_array(lorebook_id,card_id,card_title,kind)),'[]') FROM (SELECT * FROM lorebook_origins WHERE card_id IN (?,?) ORDER BY lorebook_id)`,
		`SELECT coalesce(json_group_array(json_array(id,card_id,version,kind,content_hash)),'[]') FROM (SELECT * FROM card_versions WHERE card_id IN (?,?) ORDER BY card_id,version)`,
		`SELECT coalesce(json_group_array(json_array(card_id,applied_version,baseline_state)),'[]') FROM (SELECT * FROM card_version_state WHERE card_id IN (?,?) ORDER BY card_id)`,
	}
	h := sha256.New()
	enc := json.NewEncoder(h)
	pair := []string{survivorID, otherID}
	if pair[0] > pair[1] {
		pair[0], pair[1] = pair[1], pair[0]
	}
	_ = enc.Encode(pair)
	for _, q := range queries {
		var part string
		if err := tx.QueryRowContext(ctx, q, survivorID, otherID).Scan(&part); err != nil {
			return p, "", err
		}
		_ = enc.Encode(part)
	}
	p.PairStateToken = hex.EncodeToString(h.Sum(nil))
	h.Reset()
	_ = enc.Encode([]string{p.PairStateToken, survivorID, otherID, coverAsset})
	p.StateToken = hex.EncodeToString(h.Sum(nil))
	return p, mergedDoc, nil
}

func (s *Store) MergeDuplicates(ctx context.Context, survivorID, otherID, coverAsset, stateToken string) (DuplicateMergePreview, error) {
	var result DuplicateMergePreview
	err := s.write(ctx, func(tx *sql.Tx) error {
		p, document, err := previewDuplicateMerge(ctx, tx, survivorID, otherID, coverAsset)
		if err != nil {
			return err
		}
		result = p
		if stateToken == "" || stateToken != p.StateToken {
			return fmt.Errorf("%w: merge preview is stale", ErrConflict)
		}
		if len(p.BlockedReasons) > 0 {
			return fmt.Errorf("%w: %s", ErrConflict, strings.Join(p.BlockedReasons, ", "))
		}
		statements := []struct {
			q    string
			args []any
		}{
			{`UPDATE imports SET card_id=? WHERE card_id=?`, []any{survivorID, otherID}},
			{`UPDATE ardia_copies SET card_id=? WHERE card_id=?`, []any{survivorID, otherID}},
			{`UPDATE lorebook_origins SET card_id=? WHERE card_id=?`, []any{survivorID, otherID}},
			{`INSERT INTO card_lorebooks SELECT ?,lorebook_id,pinned_revision FROM card_lorebooks WHERE card_id=? AND NOT EXISTS (SELECT 1 FROM card_lorebooks WHERE card_id=?)`, []any{survivorID, otherID, survivorID}},
			{`DELETE FROM card_gallery WHERE card_id IN (?,?)`, []any{survivorID, otherID}},
			{`UPDATE card_documents SET document=? WHERE card_id=?`, []any{document, survivorID}},
			{`UPDATE cards SET cover_asset=?,updated_at=? WHERE id=?`, []any{nullableCover(coverAsset), now(), survivorID}},
		}
		for _, stmt := range statements {
			if _, err := tx.ExecContext(ctx, stmt.q, stmt.args...); err != nil {
				return err
			}
		}
		for _, asset := range p.GalleryAssets {
			if _, err := tx.ExecContext(ctx, `INSERT INTO card_gallery(card_id,asset) VALUES (?,?)`, survivorID, asset); err != nil {
				return err
			}
		}
		if err := mergeCardVersions(ctx, tx, survivorID, otherID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM card_ratings WHERE card_id=?`, otherID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM cards WHERE id=?`, otherID)
		return err
	})
	return result, err
}
func nullableCover(cover string) any {
	if cover == "" {
		return nil
	}
	return cover
}

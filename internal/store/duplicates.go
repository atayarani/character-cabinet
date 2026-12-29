package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// DuplicatePair classifies two cards in a group. Conflicts do not affect matching.
type DuplicatePair struct {
	CardIDs          [2]string `json:"card_ids"`
	Classification   string    `json:"classification"`
	MetadataConflict bool      `json:"metadata_conflict"`
	LorebookConflict bool      `json:"lorebook_conflict"`
}

type DuplicateGroup struct {
	CardIDs []string        `json:"card_ids"`
	Pairs   []DuplicatePair `json:"pairs"`
}

type duplicateCard struct {
	id, document, metadata     string
	cover, book, pin, revision sql.NullString
	metadataPresent            bool
}

// duplicateObject preserves repeated members and their relative order.
type duplicateMember struct {
	name  string
	value any
}
type duplicateObject []duplicateMember

func duplicateWriteJSON(out *bytes.Buffer, value any) error {
	switch v := value.(type) {
	case duplicateObject:
		out.WriteByte('{')
		for i, member := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			key, err := json.Marshal(member.name)
			if err != nil {
				return err
			}
			out.Write(key)
			out.WriteByte(':')
			if err := duplicateWriteJSON(out, member.value); err != nil {
				return err
			}
		}
		out.WriteByte('}')
	case []any:
		out.WriteByte('[')
		for i, member := range v {
			if i > 0 {
				out.WriteByte(',')
			}
			if err := duplicateWriteJSON(out, member); err != nil {
				return err
			}
		}
		out.WriteByte(']')
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return err
		}
		out.Write(raw)
	}
	return nil
}

// Go replaces invalid UTF-8 and unpaired surrogate escapes when decoding JSON.
// Preserve the entire raw value when that replacement could lose information.
func duplicateLossyUnicode(raw string) bool {
	if !utf8.ValidString(raw) {
		return true
	}
	inString := false
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] == '"':
			inString = !inString
		case inString && raw[i] == '\\':
			i++
			if i >= len(raw) || raw[i] != 'u' || i+4 >= len(raw) {
				continue
			}
			value, err := strconv.ParseUint(raw[i+1:i+5], 16, 16)
			if err != nil {
				continue
			}
			i += 4
			if value >= 0xdc00 && value <= 0xdfff {
				return true
			}
			if value >= 0xd800 && value <= 0xdbff {
				if i+6 >= len(raw) || raw[i+1:i+3] != `\u` {
					return true
				}
				low, err := strconv.ParseUint(raw[i+3:i+7], 16, 16)
				if err != nil || low < 0xdc00 || low > 0xdfff {
					return true
				}
				i += 6
			}
		}
	}
	return false
}

func duplicateJSON(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delim {
	case '{':
		obj := duplicateObject{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("invalid object key")
			}
			value, err := duplicateJSON(dec)
			if err != nil {
				return nil, err
			}
			obj = append(obj, duplicateMember{name, value})
		}
		_, err = dec.Token()
		sort.SliceStable(obj, func(i, j int) bool { return obj[i].name < obj[j].name })
		return obj, err
	case '[':
		values := []any{}
		for dec.More() {
			value, err := duplicateJSON(dec)
			if err != nil {
				return nil, err
			}
			values = append(values, value)
		}
		_, err = dec.Token()
		return values, err
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter %q", delim)
	}
}

func duplicateCanonical(raw string, removeTags bool) (string, error) {
	if duplicateLossyUnicode(raw) {
		if !json.Valid([]byte(raw)) {
			return "", fmt.Errorf("invalid JSON")
		}
		return "\x00" + raw, nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	value, err := duplicateJSON(dec)
	if err != nil {
		return "", err
	}
	if _, err = dec.Token(); err != io.EOF {
		if err == nil {
			err = fmt.Errorf("extra JSON value")
		}
		return "", err
	}
	if removeTags {
		obj, ok := value.(duplicateObject)
		if !ok {
			return "", fmt.Errorf("document is not an object")
		}
		dataIndex, dataCount := -1, 0
		for i, member := range obj {
			if member.name == "data" {
				dataIndex = i
				dataCount++
			}
		}
		// Repeated data or tags have ambiguous meaning. Keep them for conservative matching.
		if dataCount <= 1 {
			fields := obj
			if dataCount == 1 {
				fields, ok = obj[dataIndex].value.(duplicateObject)
				if !ok {
					return "", fmt.Errorf("document data is not an object")
				}
			}
			tagIndex, tagCount := -1, 0
			for i, member := range fields {
				if member.name == "tags" {
					tagIndex = i
					tagCount++
				}
			}
			if tagCount == 1 {
				fields = append(fields[:tagIndex], fields[tagIndex+1:]...)
				if dataCount == 1 {
					obj[dataIndex].value = fields
				} else {
					value = fields
				}
			}
		}
	}
	var encoded bytes.Buffer
	if err := duplicateWriteJSON(&encoded, value); err != nil {
		return "", err
	}
	return "\x01" + encoded.String(), nil
}

// MaxDuplicatePairs bounds the total pair output for one scan.
const MaxDuplicatePairs = 100000

// MaxDuplicateScanBytes bounds peak single-card working memory and retained duplicate state.
const MaxDuplicateScanBytes = 32 << 20

// MaxDuplicateStreamBytes bounds total raw card and metadata bytes streamed in one scan.
const MaxDuplicateStreamBytes = 256 << 20

// MaxDuplicateResponseBytes keeps JSON responses within the Go client's 16 MiB limit.
const MaxDuplicateResponseBytes = 16 << 20

const duplicateScanQuery = `SELECT c.id, d.document, c.cover_asset, m.document,
	l.lorebook_id, l.pinned_revision,
	CASE WHEN l.lorebook_id IS NULL THEN NULL ELSE COALESCE(l.pinned_revision,
	(SELECT MAX(r.revision) FROM lorebook_revisions r WHERE r.lorebook_id = l.lorebook_id)) END
	FROM cards c JOIN card_documents d ON d.card_id = c.id
	LEFT JOIN card_metadata m ON m.card_id = c.id
	LEFT JOIN card_lorebooks l ON l.card_id = c.id`

func scanDuplicateRow(rows *sql.Rows) (duplicateCard, sql.NullString, error) {
	var c duplicateCard
	var metadata sql.NullString
	err := rows.Scan(&c.id, &c.document, &c.cover, &metadata, &c.book, &c.pin, &c.revision)
	return c, metadata, err
}

func duplicateCardInputBytes(c duplicateCard, metadata sql.NullString) int {
	return len(c.id) + len(c.document) + len(metadata.String) + len(c.cover.String) + len(c.book.String) + len(c.pin.String) + len(c.revision.String) + 512
}

// ScanDuplicates reads a consistent snapshot and does not change library data.
// Pass 1 retains only SHA-256 keys per card to avoid holding full documents in memory.
// Pass 2 re-reads candidate groups to verify exact canonical equality and eliminate hash-collision risk.
func (s *Store) ScanDuplicates(ctx context.Context) ([]DuplicateGroup, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, duplicateScanQuery+` ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	buckets := map[[32]byte][]string{}
	var order [][32]byte
	remainingRetained := MaxDuplicateScanBytes
	remainingStream := MaxDuplicateStreamBytes
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		c, metadata, err := scanDuplicateRow(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		inputBytes := duplicateCardInputBytes(c, metadata)
		if inputBytes > remainingStream {
			rows.Close()
			return nil, fmt.Errorf("%w: duplicate scan exceeds %d streamed bytes", ErrTooLarge, MaxDuplicateStreamBytes)
		}
		remainingStream -= inputBytes
		if inputBytes > remainingRetained {
			rows.Close()
			return nil, fmt.Errorf("%w: duplicate scan exceeds %d working bytes", ErrTooLarge, MaxDuplicateScanBytes)
		}
		key, err := duplicateCanonical(c.document, true)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("card %s document: %w", c.id, err)
		}
		if _, err := duplicateCanonical(c.document, false); err != nil {
			rows.Close()
			return nil, err
		}
		var metaCanonical string
		if metadata.Valid {
			metaCanonical, err = duplicateCanonical(metadata.String, false)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("card %s metadata: %w", c.id, err)
			}
		}
		// Ensure single-card peak memory plus retained hash state stays within MaxDuplicateScanBytes.
		if inputBytes+len(key)+len(metaCanonical) > remainingRetained {
			rows.Close()
			return nil, fmt.Errorf("%w: duplicate scan exceeds %d working bytes", ErrTooLarge, MaxDuplicateScanBytes)
		}
		retainedCard := len(c.id) + 128
		if retainedCard > remainingRetained {
			rows.Close()
			return nil, fmt.Errorf("%w: duplicate scan exceeds %d retained bytes", ErrTooLarge, MaxDuplicateScanBytes)
		}
		remainingRetained -= retainedCard
		sum := sha256.Sum256([]byte(key))
		if _, exists := buckets[sum]; !exists {
			order = append(order, sum)
		}
		buckets[sum] = append(buckets[sum], c.id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	result := []DuplicateGroup{}
	remainingPairs := MaxDuplicatePairs
	remainingResponse := MaxDuplicateResponseBytes - 2 // outer JSON array brackets
	for _, sum := range order {
		ids := buckets[sum]
		if len(ids) < 2 {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		groups, keys, err := loadDuplicateCandidates(ctx, tx, ids, &remainingRetained)
		if err != nil {
			return nil, err
		}
		matched, err := duplicateGroupsWithLimits(ctx, groups, keys, &remainingPairs, &remainingResponse, len(result) > 0)
		if err != nil {
			return nil, err
		}
		result = append(result, matched...)
	}
	return result, nil
}

func loadDuplicateCandidates(ctx context.Context, tx *sql.Tx, ids []string, remainingRetained *int) (map[string][]duplicateCard, []string, error) {
	placeholders := strings.TrimRight(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := tx.QueryContext(ctx, duplicateScanQuery+` WHERE c.id IN (`+placeholders+`) ORDER BY c.id`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	groups := map[string][]duplicateCard{}
	var keys []string
	for rows.Next() {
		c, metadata, err := scanDuplicateRow(rows)
		if err != nil {
			return nil, nil, err
		}
		key, err := duplicateCanonical(c.document, true)
		if err != nil {
			return nil, nil, fmt.Errorf("card %s document: %w", c.id, err)
		}
		c.document, err = duplicateCanonical(c.document, false)
		if err != nil {
			return nil, nil, err
		}
		c.metadataPresent = metadata.Valid
		if metadata.Valid {
			c.metadata, err = duplicateCanonical(metadata.String, false)
			if err != nil {
				return nil, nil, fmt.Errorf("card %s metadata: %w", c.id, err)
			}
		}
		retainedBytes := len(key) + len(c.document) + len(c.metadata) + 512
		if retainedBytes > *remainingRetained {
			return nil, nil, fmt.Errorf("%w: duplicate candidate group exceeds %d bytes", ErrTooLarge, MaxDuplicateScanBytes)
		}
		*remainingRetained -= retainedBytes
		if _, exists := groups[key]; !exists {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], c)
	}
	return groups, keys, rows.Err()
}

func duplicateGroups(ctx context.Context, groups map[string][]duplicateCard, keys []string) ([]DuplicateGroup, error) {
	remainingPairs := MaxDuplicatePairs
	remainingResponse := MaxDuplicateResponseBytes - 2
	return duplicateGroupsWithLimits(ctx, groups, keys, &remainingPairs, &remainingResponse, false)
}

func duplicateGroupsWithLimits(ctx context.Context, groups map[string][]duplicateCard, keys []string, remainingPairs, remainingResponse *int, hasPrevious bool) ([]DuplicateGroup, error) {
	result := []DuplicateGroup{}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		cards := groups[key]
		if len(cards) < 2 {
			continue
		}
		// Check before multiplication to avoid overflow and unbounded allocation.
		if len(cards) > MaxDuplicatePairs+1 || int64(len(cards))*int64(len(cards)-1)/2 > int64(*remainingPairs) {
			return nil, fmt.Errorf("%w: duplicate scan exceeds %d pairs", ErrTooLarge, MaxDuplicatePairs)
		}
		*remainingPairs -= int(int64(len(cards)) * int64(len(cards)-1) / 2)
		group := DuplicateGroup{CardIDs: make([]string, 0, len(cards)), Pairs: []DuplicatePair{}}
		for i, a := range cards {
			group.CardIDs = append(group.CardIDs, a.id)
			for _, b := range cards[i+1:] {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				classification := "near"
				if a.document == b.document && a.cover == b.cover {
					classification = "exact"
				}
				group.Pairs = append(group.Pairs, DuplicatePair{CardIDs: [2]string{a.id, b.id}, Classification: classification,
					MetadataConflict: a.metadataPresent != b.metadataPresent || a.metadata != b.metadata,
					LorebookConflict: a.book.Valid && b.book.Valid && (a.book != b.book || a.pin != b.pin || a.revision != b.revision)})
			}
		}
		encoded, err := json.Marshal(group)
		if err != nil {
			return nil, err
		}
		size := len(encoded)
		if hasPrevious || len(result) > 0 {
			size++ // JSON array comma separator
		}
		if size > *remainingResponse {
			return nil, fmt.Errorf("%w: duplicate scan response exceeds %d bytes", ErrTooLarge, MaxDuplicateResponseBytes)
		}
		*remainingResponse -= size
		result = append(result, group)
	}
	return result, nil
}

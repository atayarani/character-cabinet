package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type Asset struct {
	SHA256    string `json:"sha256"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"byte_count"`
}

func (s *Store) GetAsset(ctx context.Context, digest string) (Asset, error) {
	if len(digest) != 64 {
		return Asset{}, fmt.Errorf("%w: expected an asset SHA-256", ErrInvalid)
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return Asset{}, fmt.Errorf("%w: expected an asset SHA-256", ErrInvalid)
	}
	var a Asset
	err := s.db.QueryRowContext(ctx, "SELECT sha256, media_type, byte_count FROM assets WHERE sha256 = ?", digest).
		Scan(&a.SHA256, &a.MediaType, &a.Size)
	return a, missing(err, "asset")
}

func (s *Store) OpenAsset(a Asset) (*os.File, error) {
	// Callers use a record looked up by GetAsset, never a request path.
	return os.Open(filepath.Join(s.assetsDir, a.SHA256))
}

func (s *Store) PutAsset(ctx context.Context, mediaType string, body io.Reader) (Asset, error) {
	var limit int64
	switch mediaType {
	case "image/png", "image/apng":
		mediaType, limit = "image/png", MaxImage
	case "application/json":
		limit = MaxDocument
	default:
		return Asset{}, fmt.Errorf("%w: expected PNG, APNG or JSON", ErrUnsupported)
	}
	tmp, err := os.CreateTemp(s.assetsDir, ".incoming-")
	if err != nil {
		return Asset{}, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, digest), io.LimitReader(body, limit+1))
	if err != nil {
		return Asset{}, err
	}
	if n > limit {
		return Asset{}, ErrTooLarge
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return Asset{}, err
	}
	switch mediaType {
	case "image/png":
		if _, err := pngDocument(tmp, false); err != nil {
			return Asset{}, err
		}
	case "application/json":
		raw, err := io.ReadAll(tmp)
		if err != nil {
			return Asset{}, err
		}
		if _, err := object(raw); err != nil {
			return Asset{}, err
		}
	}
	if err := tmp.Sync(); err != nil {
		return Asset{}, err
	}
	if err := tmp.Close(); err != nil {
		return Asset{}, err
	}
	hash := hex.EncodeToString(digest.Sum(nil))
	// Publish the entire file first. Identical uploads share the immutable file.
	// If the SQL insert fails, the complete unreferenced file can be reclaimed later.
	if err := os.Link(tmp.Name(), filepath.Join(s.assetsDir, hash)); err != nil && !os.IsExist(err) {
		return Asset{}, err
	}
	if _, err := s.db.ExecContext(ctx, "INSERT OR IGNORE INTO assets VALUES (?, ?, ?, ?)", hash, mediaType, n, now()); err != nil {
		return Asset{}, err
	}
	return Asset{SHA256: hash, MediaType: mediaType, Size: n}, nil
}

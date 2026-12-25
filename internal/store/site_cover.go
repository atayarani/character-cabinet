package store

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"

	_ "golang.org/x/image/webp"
)

// PutSiteCover converts a browser-fetched cover, not an original card file.
// PNGs pass through without recompression, including APNGs.
func (s *Store) PutSiteCover(ctx context.Context, body io.Reader) (Asset, error) {
	r := bufio.NewReader(body)
	if signature, _ := r.Peek(8); string(signature) == "\x89PNG\r\n\x1a\n" {
		return s.PutAsset(ctx, "image/png", r)
	}
	const maxEncoded = 32 << 20
	raw, err := io.ReadAll(io.LimitReader(r, maxEncoded+1))
	if err != nil {
		return Asset{}, err
	}
	if len(raw) > maxEncoded {
		return Asset{}, ErrTooLarge
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return Asset{}, fmt.Errorf("%w: unsupported site cover image", ErrUnsupported)
	}
	const maxPixels = 16 << 20
	if config.Width < 1 || config.Height < 1 || config.Width > maxPixels/config.Height {
		return Asset{}, ErrTooLarge
	}
	cover, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return Asset{}, fmt.Errorf("%w: invalid site cover image", ErrInvalid)
	}
	var output bytes.Buffer
	if err := png.Encode(&output, cover); err != nil {
		return Asset{}, err
	}
	return s.PutAsset(ctx, "image/png", &output)
}

func WriteDefaultCover(w io.Writer) error {
	cover := image.NewRGBA(image.Rect(0, 0, 320, 320))
	draw.Draw(cover, cover.Bounds(), image.NewUniform(color.RGBA{37, 44, 58, 255}), image.Point{}, draw.Src)
	return png.Encode(w, cover)
}

package desktop

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io"
)

const thumbnailEdge = 320

func thumbnailPNG(r io.Reader) ([]byte, error) {
	// Check dimensions before allocating decoded pixels, without buffering the artwork.
	const maxPixels = 16_000_000
	const maxEdge = 8192
	var prefix bytes.Buffer
	cfg, err := png.DecodeConfig(io.TeeReader(io.LimitReader(r, 8<<20), &prefix))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxEdge || cfg.Height > maxEdge ||
		cfg.Width > maxPixels/cfg.Height {
		return nil, errors.New("thumbnail pixel limit exceeded")
	}
	// image/png decodes the default PNG image of an APNG.
	src, err := png.Decode(io.MultiReader(&prefix, r))
	if err != nil {
		return nil, err
	}
	bounds := src.Bounds()
	dst := src
	if edge := max(bounds.Dx(), bounds.Dy()); edge > thumbnailEdge {
		width := max(1, bounds.Dx()*thumbnailEdge/edge)
		height := max(1, bounds.Dy()*thumbnailEdge/edge)
		small := image.NewNRGBA(image.Rect(0, 0, width, height))
		for y := range height {
			for x := range width {
				small.Set(x, y, src.At(bounds.Min.X+x*bounds.Dx()/width, bounds.Min.Y+y*bounds.Dy()/height))
			}
		}
		dst = small
	}
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	err = encoder.Encode(&out, dst)
	return out.Bytes(), err
}

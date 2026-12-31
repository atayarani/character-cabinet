package desktop

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"testing"
)

// Encode indexed rows independently of the validator, including Adam7 passes.
func charxPaletteRows(width, height int, depth byte, interlace bool, filter byte, invalidPass int) []byte {
	xs, ys, dx, dy := []int{0}, []int{0}, []int{1}, []int{1}
	if interlace {
		xs, ys = []int{0, 4, 0, 2, 0, 1, 0}, []int{0, 0, 4, 0, 2, 0, 1}
		dx, dy = []int{8, 8, 4, 4, 2, 2, 1}, []int{8, 8, 8, 4, 4, 2, 2}
	}
	var output []byte
	for pass := range xs {
		if width <= xs[pass] || height <= ys[pass] {
			continue
		}
		w := (width - xs[pass] + dx[pass] - 1) / dx[pass]
		h := (height - ys[pass] + dy[pass] - 1) / dy[pass]
		prev := make([]byte, (w*int(depth)+7)/8)
		for y := 0; y < h; y++ {
			row := make([]byte, len(prev))
			for x := 0; x < w; x++ {
				value := (x + y + pass) % 2
				if pass == invalidPass && y == h-1 && x == w-1 {
					value = 2
				}
				// For one-bit images use one palette entry and index 1 as invalid.
				if depth == 1 {
					value = (x + y + pass) % 1
					if pass == invalidPass && y == h-1 && x == w-1 {
						value = 1
					}
				}
				bit := x * int(depth)
				row[bit/8] |= byte(value) << (8 - int(depth) - bit%8)
			}
			// Padding bits are not pixels and can contain any value.
			if remainder := w * int(depth) % 8; remainder != 0 {
				row[len(row)-1] |= byte((1 << (8 - remainder)) - 1)
			}
			output = append(output, filter)
			for i, v := range row {
				a, b, c := 0, int(prev[i]), 0
				if i > 0 {
					a, c = int(row[i-1]), int(prev[i-1])
				}
				predictor := 0
				switch filter {
				case 1:
					predictor = a
				case 2:
					predictor = b
				case 3:
					predictor = (a + b) / 2
				case 4:
					p := a + b - c
					abs := func(n int) int {
						if n < 0 {
							return -n
						}
						return n
					}
					distances := []int{abs(p - a), abs(p - b), abs(p - c)}
					predictor = a
					if distances[1] < distances[0] {
						predictor = b
					}
					if distances[2] < distances[0] && distances[2] < distances[1] {
						predictor = c
					}
				}
				output = append(output, v-byte(predictor))
			}
			prev = row
		}
	}
	return output
}

func charxPalettePNG(t *testing.T, width, height int, depth, interlace byte, rows []byte) []byte {
	t.Helper()
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(height))
	ihdr[8], ihdr[9], ihdr[12] = depth, 3, interlace
	source := append([]byte("\x89PNG\r\n\x1a\n"), charxTestChunk("IHDR", ihdr)...)
	palette := []byte{0, 0, 0}
	if depth != 1 {
		palette = append(palette, 255, 255, 255)
	}
	source = append(source, charxTestChunk("PLTE", palette)...)
	var compressed bytes.Buffer
	z := zlib.NewWriter(&compressed)
	if _, err := z.Write(rows); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	source = append(source, charxTestChunk("IDAT", compressed.Bytes())...)
	return append(source, charxTestChunk("IEND", nil)...)
}

func TestCharXIndexedPaletteFilters(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	for _, depth := range []byte{1, 2, 4, 8} {
		for _, interlace := range []byte{0, 1} {
			for filter := byte(0); filter < 5; filter++ {
				for invalid := -1; invalid < 7; invalid++ {
					if interlace == 0 && invalid > 0 {
						continue
					}
					t.Run(fmt.Sprintf("depth%d_interlace%d_filter%d_invalid%d", depth, interlace, filter, invalid), func(t *testing.T) {
						rows := charxPaletteRows(19, 17, depth, interlace == 1, filter, invalid)
						source := charxPalettePNG(t, 19, 17, depth, interlace, rows)
						err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(source), "")
						if (err != nil) != (invalid >= 0) {
							t.Fatalf("error = %v, invalid pass %d", err, invalid)
						}
					})
				}
			}
		}
	}
}

func TestCharXIndexedPaletteBufferBoundary(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	for _, filter := range []byte{1, 2, 3, 4} {
		for _, invalid := range []int{-1, 0} {
			rows := charxPaletteRows(32769, 3, 8, false, filter, invalid)
			source := charxPalettePNG(t, 32769, 3, 8, 0, rows)
			err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(source), "")
			if (err != nil) != (invalid >= 0) {
				t.Fatalf("filter %d invalid %d: %v", filter, invalid, err)
			}
		}
	}
}

func TestCharXIndexedPaletteAPNGFrame(t *testing.T) {
	t.Setenv("CCM_CHARX_MAX_DECODED_BYTES", "1073741824")
	for _, invalid := range []int{-1, 0} {
		source := charxPalettePNG(t, 2, 2, 8, 0, charxPaletteRows(2, 2, 8, false, 0, -1))
		// Add animation control before the default image, then a separate frame.
		idat := bytes.Index(source, []byte("IDAT")) - 4
		actl := make([]byte, 8)
		binary.BigEndian.PutUint32(actl, 1)
		source = append(append(bytes.Clone(source[:idat]), charxTestChunk("acTL", actl)...), source[idat:len(source)-12]...)
		frame := make([]byte, 26)
		binary.BigEndian.PutUint32(frame[4:], 2)
		binary.BigEndian.PutUint32(frame[8:], 2)
		source = append(source, charxTestChunk("fcTL", frame)...)
		var compressed bytes.Buffer
		z := zlib.NewWriter(&compressed)
		if _, err := z.Write(charxPaletteRows(2, 2, 8, false, 4, invalid)); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		data := binary.BigEndian.AppendUint32(nil, 1)
		data = append(data, compressed.Bytes()...)
		source = append(source, charxTestChunk("fdAT", data)...)
		source = append(source, charxTestChunk("IEND", nil)...)
		err := writeCharXPNG(context.Background(), io.Discard, bytes.NewReader(source), "")
		if (err != nil) != (invalid >= 0) {
			t.Fatalf("invalid %d: %v", invalid, err)
		}
	}
}

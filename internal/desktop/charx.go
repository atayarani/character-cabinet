package desktop

import (
	"archive/zip"
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/atayarani/character-cabinet/internal/cardpng"
	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

type charxAsset struct {
	Type string `json:"type"`
	Name string `json:"name"`
	URI  string `json:"uri"`
	Ext  string `json:"ext"`
}

// ExportCardCharX exports the working card and its linked gallery without changing the library.
func ExportCardCharX(ctx context.Context, client *libraryclient.Client, id, destination string) error {
	card, err := client.GetCard(ctx, id)
	if err != nil {
		return err
	}
	var book json.RawMessage
	if card.Lorebook != nil {
		linked, err := client.GetLorebook(ctx, card.Lorebook.ID, &card.Lorebook.Revision)
		if err != nil {
			return err
		}
		book = linked.Document
	}
	// Metadata is the same portable document used by PNG export.
	chunks, err := cardpng.Metadata(card.Document, book, "")
	if err != nil {
		return err
	}
	n := int(binary.BigEndian.Uint32(chunks[:4]))
	second := chunks[12+n:]
	n = int(binary.BigEndian.Uint32(second[:4]))
	document, err := base64.StdEncoding.DecodeString(string(second[8+len("ccv3")+1 : 8+n]))
	if err != nil {
		return err
	}
	var top, fields map[string]json.RawMessage
	if err = json.Unmarshal(document, &top); err != nil {
		return err
	}
	if err = json.Unmarshal(top["data"], &fields); err != nil {
		return err
	}
	var previous []json.RawMessage
	if raw := fields["assets"]; len(raw) > 0 && string(raw) != "null" {
		if err = json.Unmarshal(raw, &previous); err != nil {
			return fmt.Errorf("invalid card assets: %w", err)
		}
	}
	assets := []json.RawMessage{}
	add := func(a charxAsset) { raw, _ := json.Marshal(a); assets = append(assets, raw) }
	add(charxAsset{"icon", "main", "embeded://assets/icon/main.png", "png"})
	for _, raw := range previous {
		var a charxAsset
		if err = json.Unmarshal(raw, &a); err != nil {
			return fmt.Errorf("invalid card asset: %w", err)
		}
		uri := strings.ToLower(strings.TrimSpace(a.URI))
		if strings.EqualFold(a.Type, "icon") && strings.EqualFold(a.Name, "main") {
			continue
		}
		if strings.HasPrefix(uri, "embeded://") || strings.HasPrefix(uri, "embedded://") || strings.HasPrefix(uri, "__asset:") {
			return errors.New("card references an embedded asset that is not available for export")
		}
		assets = append(assets, raw)
	}
	names := make([]string, len(card.GalleryAssets))
	seen := map[string]bool{}
	for i, hash := range card.GalleryAssets {
		digest := sha256.Sum256([]byte(hash))
		name := fmt.Sprintf("gallery_%03d_%x", i+1, digest[:6])
		if seen[name] {
			return errors.New("gallery filename collision")
		}
		seen[name] = true
		names[i] = "assets/gallery/" + name + ".png"
		add(charxAsset{"x_gallery", name, "embeded://" + names[i], "png"})
	}
	fields["assets"], err = json.Marshal(assets)
	if err != nil {
		return err
	}
	top["data"], err = json.Marshal(fields)
	if err != nil {
		return err
	}
	document, err = json.Marshal(top)
	if err != nil {
		return err
	}
	if len(document) > store.MaxDocument {
		return errors.New("the card and linked lorebook exceed the export size limit")
	}
	out, err := os.CreateTemp(filepath.Dir(destination), ".ccm-export-*.charx")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	archive := zip.NewWriter(out)
	entry, err := archive.Create("card.json")
	if err != nil {
		return err
	}
	if _, err = entry.Write(document); err != nil {
		return err
	}
	writeImage := func(name string, hash *string) error {
		if path.IsAbs(name) || path.Clean(name) != name || strings.HasPrefix(name, "../") || strings.Contains(name, "\\") {
			return errors.New("invalid archive path")
		}
		w, err := archive.Create(name)
		if err != nil {
			return err
		}
		if hash == nil {
			var blank bytes.Buffer
			if err := store.WriteDefaultCover(&blank); err != nil {
				return err
			}
			return writeCharXPNG(ctx, w, &blank, "")
		}
		asset, r, err := client.OpenAsset(ctx, *hash)
		if err != nil {
			return err
		}
		defer r.Close()
		if asset.MediaType != "image/png" {
			return errors.New("card artwork is not PNG or APNG")
		}
		if asset.Size > store.MaxImage {
			return errors.New("image exceeds the export size limit")
		}
		if err := writeCharXPNG(ctx, w, r, *hash); err != nil {
			return fmt.Errorf("invalid or unreadable artwork: %w", err)
		}
		return nil
	}
	if err = writeCharXCover(ctx, archive, client, card.CoverAsset); err != nil {
		return fmt.Errorf("cover image: %w", err)
	}
	for i, hash := range card.GalleryAssets {
		if err = writeImage(names[i], &hash); err != nil {
			return fmt.Errorf("gallery image %d: %w", i+1, err)
		}
	}
	if err = archive.Close(); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return os.Rename(out.Name(), destination)
}

// writeCharXPNG validates the original stream while removing stale card chunks.
func writeCharXPNG(ctx context.Context, out io.Writer, source io.Reader, expected string) error {
	tmp, err := os.CreateTemp("", ".ccm-charx-image-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	out = io.MultiWriter(out, tmp)
	digest := sha256.New()
	r := io.TeeReader(io.LimitReader(source, store.MaxImage+1), digest)
	var header [8]byte
	if _, err := io.ReadFull(r, header[:]); err != nil || string(header[:]) != "\x89PNG\r\n\x1a\n" {
		return errors.New("invalid PNG signature")
	}
	if _, err := out.Write(header[:]); err != nil {
		return err
	}
	var total int64 = 8
	haveData := false
	for first := true; ; first = false {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		total += size + 12
		if total > store.MaxImage || (first && (kind != "IHDR" || size != 13)) || (!first && kind == "IHDR") || (kind == "IEND" && (size != 0 || !haveData)) {
			return errors.New("invalid PNG chunk")
		}
		if kind == "IDAT" {
			haveData = true
		}
		crc := crc32.NewIEEE()
		crc.Write(header[4:])
		// Inspect only the keyword. Copy all other bytes in bounded buffers.
		prefixLen := int64(0)
		if kind == "tEXt" || kind == "iTXt" || kind == "zTXt" {
			prefixLen = min(size, 6)
		}
		prefix := make([]byte, prefixLen)
		if _, err := io.ReadFull(r, prefix); err != nil {
			return err
		}
		crc.Write(prefix)
		skip := bytes.HasPrefix(prefix, []byte("chara\x00")) || bytes.HasPrefix(prefix, []byte("ccv3\x00"))
		target := io.Writer(io.Discard)
		if !skip {
			if _, err := out.Write(header[:]); err != nil {
				return err
			}
			if _, err := out.Write(prefix); err != nil {
				return err
			}
			target = out
		}
		if _, err := io.CopyN(io.MultiWriter(target, crc), charxContextReader{ctx, r}, size-prefixLen); err != nil {
			return err
		}
		var checksum [4]byte
		if _, err := io.ReadFull(r, checksum[:]); err != nil {
			return err
		}
		if binary.BigEndian.Uint32(checksum[:]) != crc.Sum32() {
			return errors.New("invalid PNG checksum")
		}
		if !skip {
			if _, err := out.Write(checksum[:]); err != nil {
				return err
			}
		}
		if kind == "IEND" {
			break
		}
	}
	var extra [1]byte
	n, err := io.ReadFull(r, extra[:])
	if n != 0 || err != io.EOF {
		return errors.New("invalid PNG trailing data")
	}
	if expected != "" && fmt.Sprintf("%x", digest.Sum(nil)) != expected {
		return errors.New("asset checksum mismatch")
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return validateCharXPNG(ctx, tmp)

}

type charxContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r charxContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// validateCharXPNG checks each independent PNG or APNG zlib stream without
// allocating an image or a scanline in memory. The input chunks already have valid CRCs.
func validateCharXPNG(ctx context.Context, file *os.File) error {
	const variable = "CCM_CHARX_MAX_DECODED_BYTES"
	limit := uint64(1 << 30)
	if value, ok := os.LookupEnv(variable); ok {
		var err error
		limit, err = strconv.ParseUint(value, 10, 64)
		if err != nil || limit == 0 {
			return errors.New("CCM_CHARX_MAX_DECODED_BYTES must be a positive uint64 in decimal bytes; correct it and retry")
		}
	}
	compressed, err := os.CreateTemp("", ".ccm-charx-deflate-*")
	if err != nil {
		return err
	}
	defer os.Remove(compressed.Name())
	defer compressed.Close()
	if _, err = file.Seek(8, io.SeekStart); err != nil {
		return err
	}
	var width, height uint32
	var depth, color, interlace byte
	var palette int
	seenAncillary := make(map[string]bool)
	var seenIHDR, seenPLTE, seenTRNS, seenIDAT, endedIDAT, seenIEND bool
	var animated, frameControl, frameData, defaultFrame bool
	var frames, declared, sequence uint64
	var frameWidth, frameHeight uint32
	var streamBytes int64
	remaining := limit
	fail := func() error { return errors.New("invalid PNG or APNG structure") }
	flush := func(w, h uint32) error {
		if streamBytes == 0 {
			return fail()
		}
		if _, err := compressed.Seek(0, io.SeekStart); err != nil {
			return err
		}
		if err := validateCharXScanlines(ctx, io.LimitReader(compressed, streamBytes), w, h, depth, color, interlace, palette, &remaining); err != nil {
			if errors.Is(err, errCharXDecodedBudget) {
				return fmt.Errorf("image exceeds the decoded data validation limit of %d bytes; set %s to a larger byte count and retry", limit, variable)
			}
			return err
		}
		if err := compressed.Truncate(0); err != nil {
			return err
		}
		if _, err := compressed.Seek(0, io.SeekStart); err != nil {
			return err
		}
		streamBytes = 0
		return nil
	}
	for !seenIEND {
		if err := ctx.Err(); err != nil {
			return err
		}
		var header [8]byte
		if _, err := io.ReadFull(file, header[:]); err != nil {
			return err
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:])
		// PNG chunk names contain letters only, and the reserved bit is zero.
		for i, c := range header[4:] {
			if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) || (i == 2 && c >= 'a') {
				return fail()
			}
		}
		if !seenIHDR && kind != "IHDR" {
			return fail()
		}
		if seenIDAT && kind != "IDAT" && !endedIDAT {
			if err := flush(width, height); err != nil {
				return err
			}
			endedIDAT = true
		}
		var data [32]byte
		switch kind {
		case "IHDR":
			if seenIHDR || size != 13 {
				return fail()
			}
			if _, err := io.ReadFull(file, data[:13]); err != nil {
				return err
			}
			width = binary.BigEndian.Uint32(data[:4])
			height = binary.BigEndian.Uint32(data[4:8])
			depth, color, interlace = data[8], data[9], data[12]
			valid := (color == 0 && (depth == 1 || depth == 2 || depth == 4 || depth == 8 || depth == 16)) || (color == 2 && (depth == 8 || depth == 16)) || (color == 3 && (depth == 1 || depth == 2 || depth == 4 || depth == 8)) || ((color == 4 || color == 6) && (depth == 8 || depth == 16))
			if width == 0 || height == 0 || width > 0x7fffffff || height > 0x7fffffff || !valid || data[10] != 0 || data[11] != 0 || interlace > 1 {
				return fail()
			}
			seenIHDR = true
		case "PLTE":
			if seenPLTE || seenTRNS || seenIDAT || size == 0 || size > 768 || size%3 != 0 || color == 0 || color == 4 {
				return fail()
			}
			palette = int(size / 3)
			if color == 3 && palette > 1<<depth {
				return fail()
			}
			seenPLTE = true
			if _, err := file.Seek(size, io.SeekCurrent); err != nil {
				return err
			}
		case "tRNS":
			if seenTRNS || seenIDAT || (color == 3 && (!seenPLTE || size == 0 || size > int64(palette))) || (color == 0 && size != 2) || (color == 2 && size != 6) || color == 4 || color == 6 {
				return fail()
			}
			seenTRNS = true
			if _, err := file.Seek(size, io.SeekCurrent); err != nil {
				return err
			}
		case "gAMA", "cHRM", "sRGB", "pHYs":
			expected := map[string]int64{"gAMA": 4, "cHRM": 32, "sRGB": 1, "pHYs": 9}[kind]
			if seenAncillary[kind] || seenIDAT || (kind != "pHYs" && seenPLTE) || size != expected {
				return fail()
			}
			seenAncillary[kind] = true
			if _, err := io.ReadFull(file, data[:size]); err != nil {
				return err
			}
			if (kind == "gAMA" && binary.BigEndian.Uint32(data[:4]) == 0) || (kind == "sRGB" && data[0] > 3) || (kind == "pHYs" && data[8] > 1) {
				return fail()
			}
		case "acTL":
			if animated || seenIDAT || size != 8 {
				return fail()
			}
			if _, err := io.ReadFull(file, data[:8]); err != nil {
				return err
			}
			declared = uint64(binary.BigEndian.Uint32(data[:4]))
			if declared == 0 {
				return fail()
			}
			animated = true
		case "fcTL":
			if !animated || size != 26 {
				return fail()
			}
			if frameControl && !frameData {
				return fail()
			}
			if frameControl && !defaultFrame {
				if err := flush(frameWidth, frameHeight); err != nil {
					return err
				}
			}
			if _, err := io.ReadFull(file, data[:26]); err != nil {
				return err
			}
			if uint64(binary.BigEndian.Uint32(data[:4])) != sequence {
				return fail()
			}
			sequence++
			frameWidth = binary.BigEndian.Uint32(data[4:8])
			frameHeight = binary.BigEndian.Uint32(data[8:12])
			x := binary.BigEndian.Uint32(data[12:16])
			y := binary.BigEndian.Uint32(data[16:20])
			if frameWidth == 0 || frameHeight == 0 || uint64(x)+uint64(frameWidth) > uint64(width) || uint64(y)+uint64(frameHeight) > uint64(height) || data[24] > 2 || data[25] > 1 {
				return fail()
			}
			defaultFrame = !seenIDAT
			if defaultFrame && (x != 0 || y != 0 || frameWidth != width || frameHeight != height) {
				return fail()
			}
			frameControl, frameData = true, false
			frames++
		case "IDAT":
			if endedIDAT || (color == 3 && !seenPLTE) {
				return fail()
			}
			seenIDAT = true
			if frameControl {
				frameData = true
			}
			if _, err := io.CopyN(compressed, charxContextReader{ctx, file}, size); err != nil {
				return err
			}
			streamBytes += size
		case "fdAT":
			if !animated || !seenIDAT || !frameControl || defaultFrame || size < 4 {
				return fail()
			}
			if _, err := io.ReadFull(file, data[:4]); err != nil {
				return err
			}
			if uint64(binary.BigEndian.Uint32(data[:4])) != sequence {
				return fail()
			}
			sequence++
			if _, err := io.CopyN(compressed, charxContextReader{ctx, file}, size-4); err != nil {
				return err
			}
			streamBytes += size - 4
			frameData = true
		case "IEND":
			if size != 0 || !seenIDAT || (animated && (frames != declared || !frameControl || !frameData)) {
				return fail()
			}
			if frameControl && !defaultFrame {
				if err := flush(frameWidth, frameHeight); err != nil {
					return err
				}
			}
			seenIEND = true
		default:
			if header[4] >= 'A' && header[4] <= 'Z' {
				return fail()
			}
			if _, err := file.Seek(size, io.SeekCurrent); err != nil {
				return err
			}
		}
		if _, err := file.Seek(4, io.SeekCurrent); err != nil {
			return err
		}
	}
	return ctx.Err()
}

var errCharXDecodedBudget = errors.New("decoded data validation limit exceeded")

func validateCharXScanlines(ctx context.Context, source io.Reader, width, height uint32, depth, color, interlace byte, palette int, remaining *uint64) error {
	input := bufio.NewReader(charxContextReader{ctx, source})
	z, err := zlib.NewReader(input)
	if err != nil {
		return fmt.Errorf("invalid PNG compressed data: %w", err)
	}
	defer z.Close()
	channels := map[byte]uint64{0: 1, 2: 3, 3: 1, 4: 2, 6: 4}[color]
	// Adam7 pass origins and steps. A non-interlaced image has one pass.
	xs, ys := []uint64{0}, []uint64{0}
	dx, dy := []uint64{1}, []uint64{1}
	if interlace == 1 {
		xs = []uint64{0, 4, 0, 2, 0, 1, 0}
		ys = []uint64{0, 0, 4, 0, 2, 0, 1}
		dx = []uint64{8, 8, 4, 4, 2, 2, 1}
		dy = []uint64{8, 8, 8, 4, 4, 2, 2}
	}
	var previous *os.File
	if color == 3 {
		previous, err = os.CreateTemp("", ".ccm-charx-row-*")
		if err != nil {
			return err
		}
		defer os.Remove(previous.Name())
		defer previous.Close()
	}
	var buf, upper [32768]byte
	for pass := range xs {
		if uint64(width) <= xs[pass] || uint64(height) <= ys[pass] {
			continue
		}
		w := (uint64(width) - xs[pass] + dx[pass] - 1) / dx[pass]
		h := (uint64(height) - ys[pass] + dy[pass] - 1) / dy[pass]
		row := (w*channels*uint64(depth) + 7) / 8
		if row+1 > *remaining/h {
			return errCharXDecodedBudget
		}
		*remaining -= (row + 1) * h
		for y := uint64(0); y < h; y++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var filter [1]byte
			if _, err := io.ReadFull(z, filter[:]); err != nil {
				return fmt.Errorf("invalid PNG scanline: %w", err)
			}
			if filter[0] > 4 {
				return errors.New("invalid PNG filter")
			}
			var leftByte, upperLeft byte
			for left := row; left > 0; {
				n := min(left, uint64(len(buf)))
				if _, err := io.ReadFull(z, buf[:n]); err != nil {
					return fmt.Errorf("invalid PNG scanline: %w", err)
				}
				if color == 3 {
					offset := row - left
					if y == 0 {
						clear(upper[:n])
					} else if _, err := previous.ReadAt(upper[:n], int64(offset)); err != nil {
						return err
					}
					for i := uint64(0); i < n; i++ {
						up := upper[i]
						var predictor byte
						switch filter[0] {
						case 1:
							predictor = leftByte
						case 2:
							predictor = up
						case 3:
							predictor = byte((int(leftByte) + int(up)) / 2)
						case 4:
							predictor = charxPaeth(leftByte, up, upperLeft)
						}
						buf[i] += predictor
						leftByte, upperLeft = buf[i], up
						for bit := uint64(0); bit < 8 && (offset+i)*8+bit < w*uint64(depth); bit += uint64(depth) {
							index := (buf[i] >> (8 - uint64(depth) - bit)) & byte((1<<depth)-1)
							if int(index) >= palette {
								return errors.New("invalid PNG palette index")
							}
						}
					}
					if _, err := previous.WriteAt(buf[:n], int64(offset)); err != nil {
						return err
					}
				}
				left -= n
			}
		}
	}
	var extra [1]byte
	n, err := z.Read(extra[:])
	if n != 0 || err != io.EOF {
		return errors.New("invalid PNG decompressed length or checksum")
	}
	if err := z.Close(); err != nil {
		return err
	}
	return ctx.Err()
}

func charxPaeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	abs := func(x int) int {
		if x < 0 {
			return -x
		}
		return x
	}
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

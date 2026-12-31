package desktop

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"

	"github.com/atayarani/character-cabinet/internal/libraryclient"
	"github.com/atayarani/character-cabinet/internal/store"
)

// writeCharXCover keeps the animated artwork while giving SillyTavern a still icon.
func writeCharXCover(ctx context.Context, archive *zip.Writer, client *libraryclient.Client, hash *string) error {
	file, err := os.CreateTemp("", ".ccm-charx-cover-*.png")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	var source io.Reader
	if hash == nil {
		var blank bytes.Buffer
		if err := store.WriteDefaultCover(&blank); err != nil {
			return err
		}
		source = &blank
	} else {
		asset, reader, err := client.OpenAsset(ctx, *hash)
		if err != nil {
			return err
		}
		defer reader.Close()
		if asset.MediaType != "image/png" || asset.Size > store.MaxImage {
			return errors.New("invalid cover artwork")
		}
		source = reader
	}
	expected := ""
	if hash != nil {
		expected = *hash
	}
	if err := writeCharXPNG(ctx, file, source, expected); err != nil {
		return err
	}
	if _, err := file.Seek(8, io.SeekStart); err != nil {
		return err
	}
	animated := false
	for {
		var header [8]byte
		if _, err := io.ReadFull(file, header[:]); err != nil {
			return err
		}
		kind := string(header[4:])
		if kind == "acTL" {
			animated = true
		}
		if kind == "IEND" {
			break
		}
		if _, err := file.Seek(int64(binary.BigEndian.Uint32(header[:4]))+4, io.SeekCurrent); err != nil {
			return err
		}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	icon, err := archive.Create("assets/icon/main.png")
	if err != nil {
		return err
	}
	if !animated {
		_, err = io.Copy(icon, charxContextReader{ctx, file})
		return err
	}
	if err := writeStillPNG(ctx, icon, file); err != nil {
		return err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	original, err := archive.Create("assets/icon/animated.png")
	if err != nil {
		return err
	}
	_, err = io.Copy(original, charxContextReader{ctx, file})
	return err
}

// writeStillPNG removes animation chunks while preserving the default image.
func writeStillPNG(ctx context.Context, out io.Writer, source io.Reader) error {
	r := charxContextReader{ctx, source}
	var signature [8]byte
	if _, err := io.ReadFull(r, signature[:]); err != nil {
		return err
	}
	if _, err := out.Write(signature[:]); err != nil {
		return err
	}
	for {
		var header [8]byte
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return err
		}
		kind := string(header[4:])
		target := out
		if kind == "acTL" || kind == "fcTL" || kind == "fdAT" {
			target = io.Discard
		} else if _, err := out.Write(header[:]); err != nil {
			return err
		}
		if _, err := io.CopyN(target, r, int64(binary.BigEndian.Uint32(header[:4]))+4); err != nil {
			return err
		}
		if kind == "IEND" {
			return nil
		}
	}
}

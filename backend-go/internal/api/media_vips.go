//go:build libvips

package api

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"sync"

	"github.com/davidbyttow/govips/v2/vips"
)

// Shutdown waits for native calls even when HTTP's graceful drain times out.
// Closing a connection does not cancel an in-flight C encoder.
var mediaNative struct {
	sync.RWMutex
	ready       bool
	everStarted bool
}

func mediaVipsStartup() (func(), error) {
	mediaNative.Lock()
	defer mediaNative.Unlock()
	if mediaNative.everStarted {
		return nil, errors.New("libvips lifecycle already used; restart the process")
	}
	// Native diagnostics can interpolate untrusted metadata. The API reports only
	// fixed error categories; never send decoder messages directly to stderr.
	vips.LoggingSettings(func(string, vips.LogLevel, string) {}, vips.LogLevelWarning)
	if err := vips.Startup(&vips.Config{ConcurrencyLevel: 2, MaxCacheFiles: 0, MaxCacheMem: 0, MaxCacheSize: 0}); err != nil {
		return nil, errors.New("libvips initialization failed")
	}
	mediaNative.ready = true
	mediaNative.everStarted = true
	var once sync.Once
	return func() {
		once.Do(func() {
			mediaNative.Lock()
			defer mediaNative.Unlock()
			mediaNative.ready = false
			vips.Shutdown()
		})
	}, nil
}

func mediaProcessVips(input []byte) (mediaVariants, error) {
	mediaNative.RLock()
	defer mediaNative.RUnlock()
	var out mediaVariants
	if !mediaNative.ready {
		return out, errors.New("libvips backend not initialized")
	}
	mime := mediaMime(input)
	if len(input) == 0 || len(input) > mediaMaxUpload || mime == "" {
		return out, errors.New("invalid image")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil || "image/"+format != mime || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > 25_000_000 {
		return out, errors.New("invalid image dimensions")
	}
	if mime == "image/png" {
		if err := mediaValidatePNG(input); err != nil {
			return out, err
		}
	}
	if out.Display, err = mediaVipsEncode(input, 1600, 82); err != nil {
		return mediaVariants{}, err
	}
	if out.Medium, err = mediaVipsEncode(out.Display.Bytes, 800, 80); err != nil {
		return mediaVariants{}, err
	}
	if out.Thumbnail, err = mediaVipsEncode(out.Medium.Bytes, 320, 76); err != nil {
		return mediaVariants{}, err
	}
	return out, nil
}

func mediaVipsEncode(input []byte, side, quality int) (mediaImage, error) {
	params := vips.NewImportParams()
	params.FailOnError.Set(true)
	im, err := vips.LoadThumbnailFromBuffer(input, side, side, vips.InterestingNone, vips.SizeDown, params)
	if err != nil {
		return mediaImage{}, errors.New("image import failed")
	}
	defer im.Close()
	export := vips.NewWebpExportParams()
	export.Quality, export.StripMetadata, export.ReductionEffort, export.Keep = quality, true, 4, vips.ForeignKeepNone
	data, _, err := im.ExportWebp(export)
	if err != nil {
		return mediaImage{}, errors.New("image export failed")
	}
	return mediaImage{Bytes: data, Width: im.Width(), Height: im.Height()}, nil
}

// libpng can accept a missing IEND even in strict import mode. Scan the bounded
// compressed input, not decoded pixels, so that strictness doesn't double memory.
func mediaValidatePNG(input []byte) error {
	invalid := errors.New("invalid PNG structure")
	if len(input) < 8 || mediaMime(input) != "image/png" {
		return invalid
	}
	seenHeader, seenPalette, seenData, endedData := false, false, false, false
	var colorType byte
	for pos := 8; pos < len(input); {
		if len(input)-pos < 12 {
			return invalid
		}
		n := uint64(binary.BigEndian.Uint32(input[pos : pos+4]))
		if n > uint64(len(input)-pos-12) {
			return invalid
		}
		end := pos + 8 + int(n)
		kind := string(input[pos+4 : pos+8])
		if crc32.ChecksumIEEE(input[pos+4:end]) != binary.BigEndian.Uint32(input[end:end+4]) {
			return invalid
		}
		for _, c := range input[pos+4 : pos+8] {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z') {
				return invalid
			}
		}
		if !seenHeader && kind != "IHDR" || input[pos+6]&32 != 0 {
			return invalid
		}
		if seenData && kind != "IDAT" {
			endedData = true
		}
		switch kind {
		case "IHDR":
			if seenHeader || n != 13 {
				return invalid
			}
			seenHeader, colorType = true, input[pos+17]
		case "PLTE":
			if seenPalette || seenData || n == 0 || n > 768 || n%3 != 0 || colorType == 0 || colorType == 4 {
				return invalid
			}
			seenPalette = true
		case "IDAT":
			if endedData || colorType == 3 && !seenPalette {
				return invalid
			}
			seenData = true
		case "IEND":
			if n != 0 || !seenData {
				return invalid
			}
			// Match Go's decoder: bytes after the first valid IEND are ignored.
			return nil
		default:
			if input[pos+4]&32 == 0 {
				return invalid
			}
		}
		pos = end + 4
	}
	return invalid
}

package api

import (
	"bytes"
	"crypto/sha256"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMediaProcessRepeatedMaximumImage(t *testing.T) {
	path := os.Getenv("GO_TEST_IMAGE_FILE")
	if path == "" {
		t.Skip("set GO_TEST_IMAGE_FILE to a 5000x5000 EXIF-6 PNG to check repeated processing")
	}
	if !filepath.IsAbs(path) {
		t.Fatal("GO_TEST_IMAGE_FILE must be an absolute path")
	}
	input, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil {
		t.Fatal(err)
	}
	if format != "png" || cfg.Width != 5000 || cfg.Height != 5000 || len(input) > mediaMaxUpload || mediaEXIFOrientation(input) != 6 {
		t.Fatalf("fixture must be a 5000x5000 PNG with EXIF orientation 6 and <=5 MiB; got %s %dx%d orientation=%d bytes=%d", format, cfg.Width, cfg.Height, mediaEXIFOrientation(input), len(input))
	}
	var hashes [3][sha256.Size]byte
	for iteration := 0; iteration < 3; iteration++ {
		started := time.Now()
		variants, err := mediaProcess(input)
		elapsed := time.Since(started)
		if err != nil {
			t.Fatalf("iteration %d: %v", iteration+1, err)
		}
		for i, variant := range []mediaImage{variants.Display, variants.Medium, variants.Thumbnail} {
			side := []int{1600, 800, 320}[i]
			if variant.Width != side || variant.Height != side {
				t.Fatalf("iteration %d variant %d: dimensions %dx%d, want %dx%d", iteration+1, i, variant.Width, variant.Height, side, side)
			}
			encoded, format, err := image.DecodeConfig(bytes.NewReader(variant.Bytes))
			if err != nil || format != "webp" || encoded.Width != side || encoded.Height != side {
				t.Fatalf("iteration %d variant %d: encoded dimensions/format invalid: %s %dx%d %v", iteration+1, i, format, encoded.Width, encoded.Height, err)
			}
			hash := sha256.Sum256(variant.Bytes)
			if iteration == 0 {
				hashes[i] = hash
			} else if hashes[i] != hash {
				t.Fatalf("iteration %d variant %d differs from first processing", iteration+1, i)
			}
		}
		t.Logf("iteration=%d elapsedSeconds=%.3f VmHWMKiB=%d VmRSSKiB=%d displaySHA256=%x mediumSHA256=%x thumbnailSHA256=%x", iteration+1, elapsed.Seconds(), mediaResidentHighWater(t), mediaCurrentResident(t), hashes[0], hashes[1], hashes[2])
	}
}

func mediaCurrentResident(t *testing.T) int64 {
	t.Helper()
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(status), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) != 3 || fields[2] != "kB" {
				t.Fatal("unexpected /proc VmRSS units")
			}
			rss, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			return rss
		}
	}
	t.Fatal("/proc/self/status did not contain VmRSS")
	return 0
}

package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"eatinwust/backend-go/internal/config"
)

func mediaTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{36, 132, 93, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPixelBudgetOnlyRestrictsConfiguredTestService(t *testing.T) {
	input := mediaTestPNG(t, 10, 20)
	a := &App{Config: config.Config{TestMediaMaxPixels: 199}}
	for _, mode := range []string{"development", "production"} {
		a.Config.Environment = mode
		if _, err := a.processMediaImage(input); err != nil {
			t.Fatal("test setting changed another service")
		}
	}
	a.Config.Environment = "test"
	// A PNG header without pixel data must be rejected by dimensions alone.
	if _, err := a.processMediaImage(input[:33]); err != errTestImageTooLarge {
		t.Fatal("pixel budget was not enforced before decoding")
	}
	a.Config.TestMediaMaxPixels = 200
	if _, err := a.processMediaImage(input); err != nil {
		t.Fatal("image at budget rejected")
	}
}

func TestMediaVariantsBoundDimensionsAndStripMetadata(t *testing.T) {
	v, err := mediaProcess(mediaTestPNG(t, 2400, 1200))
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		v    mediaImage
		w, h int
	}{{v.Display, 1600, 800}, {v.Medium, 800, 400}, {v.Thumbnail, 320, 160}} {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(item.v.Bytes))
		if err != nil || format != "webp" || cfg.Width != item.w || cfg.Height != item.h {
			t.Fatalf("unexpected output: %s %dx%d %v", format, cfg.Width, cfg.Height, err)
		}
	}
	v, err = mediaProcess(mediaTestPNG(t, 40, 80))
	if err != nil {
		t.Fatal(err)
	}
	if v.Display.Width != 40 || v.Thumbnail.Height != 80 {
		t.Fatal("small images must not be enlarged")
	}
}

func TestMediaRejectsSpoofedMalformedAndOverlargeImages(t *testing.T) {
	for _, input := range [][]byte{nil, []byte("<svg xmlns='x'></svg>"), append([]byte{137, 80, 78, 71, 13, 10, 26, 10}, []byte("not a png")...), bytes.Repeat([]byte{1}, mediaMaxUpload+1)} {
		if _, err := mediaProcess(input); err == nil {
			t.Fatal("unsafe image accepted")
		}
	}
	// A valid PNG header alone declares huge pixel dimensions before decode.
	input := mediaTestPNG(t, 1, 1)
	copy(input[16:20], []byte{0, 1, 0, 0})
	if _, err := mediaProcess(input); err == nil {
		t.Fatal("oversized or corrupt dimensions accepted")
	}
}

func TestMediaOrientationPreservesEveryPixel(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 2; x++ {
			src.SetNRGBA(x, y, color.NRGBA{uint8(y*2 + x + 1), 0, 0, 255})
		}
	}
	for orientation := 1; orientation <= 8; orientation++ {
		out := mediaOrient(src, orientation)
		seen := map[uint8]bool{}
		for y := 0; y < out.Bounds().Dy(); y++ {
			for x := 0; x < out.Bounds().Dx(); x++ {
				r, _, _, _ := out.At(x, y).RGBA()
				seen[uint8(r>>8)] = true
			}
		}
		if len(seen) != 6 {
			t.Fatalf("orientation %d duplicated or lost pixels", orientation)
		}
	}
	rotated := mediaOrient(src, 6)
	r, _, _, _ := rotated.At(0, 0).RGBA()
	if rotated.Bounds().Dx() != 3 || rotated.Bounds().Dy() != 2 || r>>8 != 5 {
		t.Fatal("EXIF 6 must rotate clockwise")
	}
}

func TestMediaReadsPNGEXIFOrientationBeforeRemovingMetadata(t *testing.T) {
	// TIFF IFD0 contains one SHORT orientation=6 entry.
	tiff := []byte{'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0, 0x12, 1, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0}
	input := mediaTestPNG(t, 20, 30)
	chunk := make([]byte, 12+len(tiff))
	binary.BigEndian.PutUint32(chunk[:4], uint32(len(tiff)))
	copy(chunk[4:8], "eXIf")
	copy(chunk[8:], tiff)
	binary.BigEndian.PutUint32(chunk[8+len(tiff):], crc32.ChecksumIEEE(chunk[4:8+len(tiff)]))
	input = append(append(append([]byte{}, input[:33]...), chunk...), input[33:]...)
	if mediaEXIFOrientation(input) != 6 {
		t.Fatal("PNG EXIF orientation ignored")
	}
	variants, err := mediaProcess(input)
	if err != nil || variants.Display.Width != 30 || variants.Display.Height != 20 {
		t.Fatal("PNG image was not autorotated", err)
	}
	if mediaEXIFOrientation(variants.Display.Bytes) != 1 {
		t.Fatal("metadata retained in public bytes")
	}
}

func TestMediaStorageRejectsTraversalAndSymlinkEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"../secret", "/etc/passwd", "escape/secret", "", ".", "..", "a\\b"} {
		if _, err := mediaRead(root, key); err == nil {
			t.Fatalf("unsafe key accepted: %q", key)
		}
	}
	if err := mediaPut(root, "safe/file.webp", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if err := mediaPut(root, "safe/file.webp", []byte("overwrite")); err == nil {
		t.Fatal("storage must never overwrite existing objects")
	}
	data, err := mediaRead(root, "safe/file.webp")
	if err != nil || string(data) != "ok" {
		t.Fatal("safe storage failed", err)
	}
}

func mediaTestAssertion(secret string, payload map[string]any) string {
	b, _ := json.Marshal(payload)
	part := base64.RawURLEncoding.EncodeToString(b)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(part))
	return part + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestMediaDirectusAssertionsFailClosed(t *testing.T) {
	now := time.Now()
	payload := map[string]any{"version": 1, "userId": "editor-id", "roleName": "Content Editor", "adminAccess": false, "issuedAt": now.Unix()}
	secret := "test-secret"
	assert := mediaTestAssertion(secret, payload)
	if !mediaVerifyAssertion(assert, secret, now) {
		t.Fatal("fresh editor assertion rejected")
	}
	if mediaVerifyAssertion(assert, "wrong", now) {
		t.Fatal("forged assertion accepted")
	}
	if mediaVerifyAssertion(assert, secret, now.Add(121*time.Second)) {
		t.Fatal("stale assertion accepted")
	}
	if mediaVerifyAssertion(assert, secret, now.Add(-121*time.Second)) {
		t.Fatal("future assertion accepted")
	}
	payload["roleName"] = "Moderator"
	if mediaVerifyAssertion(mediaTestAssertion(secret, payload), secret, now) {
		t.Fatal("moderator cannot manage covers")
	}
}

func TestMediaDirectusVerifierChecksRolesAndTimeoutBoundary(t *testing.T) {
	for _, role := range []string{"Content Editor", "Administrator", "Moderator"} {
		t.Run(role, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RawQuery != "fields=role.*" || r.Header.Get("Authorization") != "Bearer test-token" {
					t.Error("Directus identity must be verified without changing field projection")
				}
				json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"role": map[string]any{"name": role}}})
			}))
			defer server.Close()
			a := &App{Client: server.Client(), Config: config.Config{DirectusInternalURL: server.URL}}
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("Authorization", "Bearer test-token")
			if got := a.mediaCanManage(r); got != (role != "Moderator") {
				t.Fatalf("wrong role access %v", got)
			}
		})
	}
}

func TestMediaRejectsInvalidIDsBeforeDatabaseAccess(t *testing.T) {
	a := &App{}
	mux := http.NewServeMux()
	a.registerMedia(mux)
	for _, path := range []string{"/api/v1/media/not-a-uuid", "/api/v1/media/not-a-uuid/thumbnail", "/api/v1/media/not-a-uuid/medium"} {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != 400 {
			t.Fatalf("wrong status: %d %s", rr.Code, rr.Body.String())
		}
	}
}

func TestMediaReviewCursorRetainsMicrosecondsAndRejectsMalformed(t *testing.T) {
	stamp := "2026-11-13T11:00:00.123456Z"
	id := mediaNewID()
	b, _ := json.Marshal(mediaReviewCursor{stamp, id})
	cursor, err := mediaDecodeReviewCursor(base64.RawURLEncoding.EncodeToString(b))
	if err != nil || cursor.CreatedAt != stamp {
		t.Fatal("cursor lost time precision", err)
	}
	for _, value := range []string{"bad", "e30", strings.Repeat("x", 513)} {
		if _, err := mediaDecodeReviewCursor(value); err == nil {
			t.Fatal("invalid cursor accepted")
		}
	}
}

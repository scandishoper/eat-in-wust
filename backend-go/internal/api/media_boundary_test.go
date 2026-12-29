package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"eatinwust/backend-go/internal/config"
)

func TestMediaBoundaryDirectusRejectsMalformedIdentityResponses(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"rejected-token", `{"data":{"role":{"name":"Administrator"}}}`, 401},
		{"upstream-error", `{"data":{"role":{"name":"Administrator"}}}`, 503},
		{"invalid-json", `{"data":{"role":`, 200},
		{"null-role", `{"data":{"role":null}}`, 200},
		{"string-admin-access", `{"data":{"role":{"admin_access":"true"}}}`, 200},
		{"trailing-json", `{"data":{"role":{"name":"Administrator"}}} {"error":"invalid response"}`, 200},
		{"wrong-case-fields", `{"Data":{"Role":{"Name":"Administrator"}}}`, 200},
		{"oversized-identity", `{"data":{"role":{"name":"Administrator"}}}` + strings.Repeat(" ", 65537), 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); w.Write([]byte(test.body)) }))
			defer upstream.Close()
			a := &App{Client: upstream.Client(), Config: config.Config{DirectusInternalURL: upstream.URL}}
			r := httptest.NewRequest("PUT", "/api/v1/admin/dishes/dish/cover", nil)
			r.Header.Set("Authorization", "Bearer rejected-or-malformed-token")
			if a.mediaCanManage(r) {
				t.Fatal("malformed or rejected Directus identity granted dish management")
			}
		})
	}
}

func TestMediaBoundaryDirectusRejectsAssertionsAtRouteBoundary(t *testing.T) {
	secret := "private-test-assertion-secret"
	now := time.Now().Unix()
	payload := func(issuedAt int64) map[string]any {
		return map[string]any{"version": 1, "userId": "editor", "roleName": "Content Editor", "issuedAt": issuedAt}
	}
	for _, test := range []struct{ name, assertion, authorization string }{
		{"absent", "", ""},
		{"forged", mediaTestAssertion("wrong-secret", payload(now)), ""},
		{"expired", mediaTestAssertion(secret, payload(now-300)), ""},
		{"future", mediaTestAssertion(secret, payload(now+300)), ""},
		{"truncated", "not-a-valid-assertion", ""},
		{"rejected-token", "", "Bearer rejected-token"},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
			defer upstream.Close()
			a := &App{Client: upstream.Client(), Config: config.Config{DirectusInternalURL: upstream.URL, DirectusBackofficeSharedSecret: secret}}
			mux := http.NewServeMux()
			a.registerMedia(mux)
			r := httptest.NewRequest("DELETE", "/api/v1/admin/dishes/dish/cover", nil)
			r.Header.Set("X-Directus-Backoffice-Assertion", test.assertion)
			r.Header.Set("Authorization", test.authorization)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != 403 || !strings.Contains(w.Body.String(), "DISH_MANAGEMENT_REQUIRED") {
				t.Fatalf("untrusted management request was not denied: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestMediaBoundaryDirectusNetworkFailureDoesNotAuthorize(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":{"role":{"name":"Administrator"}}}`))
	}))
	base := upstream.URL
	client := upstream.Client()
	upstream.Close()
	a := &App{Client: client, Config: config.Config{DirectusInternalURL: base}}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Authorization", "Bearer unavailable-token")
	if a.mediaCanManage(r) {
		t.Fatal("unreachable Directus granted access")
	}
}

func mediaBoundaryMultipart(t *testing.T, purposes []string, files [][]byte, mime string) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, purpose := range purposes {
		if err := writer.WriteField("purpose", purpose); err != nil {
			t.Fatal(err)
		}
	}
	for i, file := range files {
		headers := textproto.MIMEHeader{}
		headers.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="image-%d.jpg"`, i))
		headers.Set("Content-Type", mime)
		part, err := writer.CreatePart(headers)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = part.Write(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return body.Bytes(), writer.FormDataContentType()
}

func TestMediaBoundaryRejectedUploadsHaveNoDatabaseOrFileEffects(t *testing.T) {
	valid := mediaTestPNG(t, 12, 10)
	for _, test := range []struct {
		name     string
		purposes []string
		files    [][]byte
		code     string
	}{
		{"multiple-files", []string{"COMMENT"}, [][]byte{valid, valid}, "INVALID_IMAGE"},
		{"duplicate-purpose", []string{"COMMENT", "AVATAR"}, [][]byte{valid}, "INVALID_PURPOSE"},
		{"invalid-purpose", []string{"PUBLIC"}, [][]byte{valid}, "INVALID_PURPOSE"},
		{"missing-purpose", nil, [][]byte{valid}, "INVALID_PURPOSE"},
		{"missing-file", []string{"COMMENT"}, nil, "MEDIA_REQUIRED"},
		{"spoofed-jpeg", []string{"COMMENT"}, [][]byte{[]byte("<script>not an image</script>")}, "INVALID_IMAGE"},
		{"forged-image-header", []string{"COMMENT"}, [][]byte{append([]byte{255, 216, 255}, []byte("truncated")...)}, "INVALID_IMAGE"},
		{"over-5MiB", []string{"COMMENT"}, [][]byte{bytes.Repeat([]byte{1}, mediaMaxUpload+1)}, "INVALID_IMAGE"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pool := integrationDB(t)
			f := mediaSeed(t, pool)
			a := mediaTestApp(t, pool)
			mux := http.NewServeMux()
			a.registerMedia(mux)
			body, contentType := mediaBoundaryMultipart(t, test.purposes, test.files, "image/jpeg")
			r := httptest.NewRequest("POST", "/api/v1/media/uploads", bytes.NewReader(body))
			r.Header.Set("Content-Type", contentType)
			r.Header.Set("Authorization", "Bearer "+f.Token)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != 400 || !strings.Contains(w.Body.String(), test.code) {
				t.Fatalf("unsafe upload accepted or wrong error: %d %s", w.Code, w.Body.String())
			}
			var count int
			err := pool.QueryRow(context.Background(), `SELECT (SELECT COUNT(*) FROM media_assets)+(SELECT COUNT(*) FROM media_asset_variants)`).Scan(&count)
			if err != nil || count != 0 {
				t.Fatal("rejected upload wrote database records", count, err)
			}
			err = filepath.WalkDir(a.Config.MediaStorageRoot, func(path string, entry fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !entry.IsDir() {
					t.Errorf("rejected upload left an object: %s", path)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

type mediaBoundaryUnreadBody struct{ reads atomic.Int64 }

func (b *mediaBoundaryUnreadBody) Read([]byte) (int, error) {
	b.reads.Add(1)
	return 0, fmt.Errorf("body must not be read when image processing is busy")
}
func (b *mediaBoundaryUnreadBody) Close() error { return nil }

func TestMediaBoundaryBusyAdmissionDoesNotReadRequestBody(t *testing.T) {
	a := &App{}
	mux := http.NewServeMux()
	a.registerMedia(mux)
	mediaImageSlots <- struct{}{}
	defer func() { <-mediaImageSlots }()
	body := &mediaBoundaryUnreadBody{}
	r := httptest.NewRequest("POST", "/api/v1/media/uploads", nil)
	r.Body = body
	r.Header.Set("Content-Type", "multipart/form-data; boundary=blocked")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "MEDIA_BUSY") || body.reads.Load() != 0 {
		t.Fatalf("busy upload buffered body: code=%d reads=%d", w.Code, body.reads.Load())
	}
}

func TestMediaBoundaryAvatarRemainsPrivateUntilApproved(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	mux := http.NewServeMux()
	a.registerMedia(mux)
	ctx := context.Background()
	v, err := mediaProcess(mediaTestPNG(t, 20, 20))
	if err != nil {
		t.Fatal(err)
	}
	id, err := a.mediaPersist(ctx, "AVATAR", "PENDING_REVIEW", f.User, "avatars", v, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := mediaRequest(t, mux, "PUT", "/api/v1/me/avatar", f.Token, []byte(fmt.Sprintf(`{"mediaId":%q}`, id)))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"avatarUrl":null`) {
		t.Fatal("pending avatar attachment leaked a URL", w.Code, w.Body.String())
	}
	profile := func() map[string]any {
		t.Helper()
		w := mediaRequest(t, mux, "GET", "/api/v1/me/profile", f.Token, nil)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		var response struct {
			Data map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		return response.Data
	}
	if profile()["avatarFileId"] != "" {
		t.Fatal("pending avatar leaked through profile")
	}
	for _, suffix := range []string{"", "/medium", "/thumbnail"} {
		if w := mediaRequest(t, mux, "GET", "/api/v1/media/"+id+suffix, "", nil); w.Code != 404 {
			t.Fatal("pending avatar public", w.Code)
		}
	}
	var other string
	if err = pool.QueryRow(ctx, `INSERT INTO users(nickname)VALUES('other') RETURNING id::text`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	otherAvatar, err := a.mediaPersist(ctx, "AVATAR", "PENDING_REVIEW", other, "avatars", v, nil)
	if err != nil {
		t.Fatal(err)
	}
	if w := mediaRequest(t, mux, "PUT", "/api/v1/me/avatar", f.Token, []byte(fmt.Sprintf(`{"mediaId":%q}`, otherAvatar))); w.Code != 409 {
		t.Fatal("another user's avatar attached", w.Code)
	}
	if _, err = pool.Exec(ctx, `UPDATE media_assets SET status='APPROVED' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if profile()["avatarFileId"] != "/api/v1/media/"+id {
		t.Fatal("approved avatar not exposed")
	}
	if _, err = pool.Exec(ctx, `UPDATE media_assets SET deleted_at=NOW() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	if profile()["avatarFileId"] != "" {
		t.Error("soft-deleted approved avatar remains exposed through profile")
	}
	if w := mediaRequest(t, mux, "GET", "/api/v1/media/"+id, "", nil); w.Code != 404 {
		t.Fatal("deleted avatar bytes are public", w.Code)
	}
}

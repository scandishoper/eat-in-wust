package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"eatinwust/backend-go/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

type mediaFixture struct{ User, Dish, Stall, Token string }

func mediaSeed(t *testing.T, pool *pgxpool.Pool) mediaFixture {
	t.Helper()
	ctx := context.Background()
	var f mediaFixture
	var canteen, floor string
	for _, q := range []struct {
		query string
		out   *string
		args  []any
	}{
		{`INSERT INTO users(nickname) VALUES('图片测试同学') RETURNING id::text`, &f.User, nil},
		{`INSERT INTO canteens(external_id,name) VALUES('media-canteen','媒体测试食堂') RETURNING id::text`, &canteen, nil},
	} {
		if err := pool.QueryRow(ctx, q.query, q.args...).Scan(q.out); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO floors(external_id,canteen_id,name,level) VALUES('media-floor',$1,'一楼',1) RETURNING id::text`, canteen).Scan(&floor); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO stalls(external_id,floor_id,name) VALUES('media-stall',$1,'测试窗口') RETURNING id::text`, floor).Scan(&f.Stall); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO dishes(external_id,stall_id,name,price) VALUES('media-dish',$1,'测试菜',8) RETURNING id::text`, f.Stall).Scan(&f.Dish); err != nil {
		t.Fatal(err)
	}
	f.Token = strings.Repeat("t", 43)
	if _, err := pool.Exec(ctx, `INSERT INTO user_sessions(user_id,token_digest,expires_at) VALUES($1,$2,NOW()+INTERVAL '1 day')`, f.User, tokenDigest(f.Token)); err != nil {
		t.Fatal(err)
	}
	return f
}

func mediaTestApp(t *testing.T, pool *pgxpool.Pool) *App {
	t.Helper()
	return &App{DB: pool, Client: &http.Client{Timeout: 5 * time.Second}, Config: config.Config{WeChatAppID: "test-app", WeChatAppSecret: "test-secret", MediaStorageRoot: t.TempDir(), MediaStorageMaxBytes: 1 << 30, MediaStorageMinFreeBytes: 0, DirectusBackofficeSharedSecret: "test-assertion-secret"}}
}

func mediaRequest(t *testing.T, mux http.Handler, method, path, token string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestMediaPostgresUploadPublicVisibilityAndOwnerChecks(t *testing.T) {
	pool := integrationDB(t)
	fixture := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	mux := http.NewServeMux()
	a.registerMedia(mux)
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	if err := writer.WriteField("purpose", "COMMENT"); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", "food.png")
	if err != nil {
		t.Fatal(err)
	}
	part.Write(mediaTestPNG(t, 100, 80))
	writer.Close()
	r := httptest.NewRequest("POST", "/api/v1/media/uploads", &form)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	r.Header.Set("Authorization", "Bearer "+fixture.Token)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 201 {
		t.Fatalf("upload failed: %d %s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	id := response.Data.ID
	if !validUUID(id) || response.Data.Status != "PENDING_REVIEW" {
		t.Fatal("invalid upload response")
	}
	get := func(variant string, want int) {
		t.Helper()
		request := httptest.NewRequest("GET", "/api/v1/media/"+id+variant, nil)
		request.Header.Set("If-None-Match", "*")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, request)
		if w.Code != want {
			t.Fatalf("public variant %q returned %d: %s", variant, w.Code, w.Body.String())
		}
		if want == 200 && (mediaMime(w.Body.Bytes()) != "image/webp" || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("ETag") != "") {
			t.Fatal("public bytes must be WebP without shared caching")
		}
	}
	get("", 404)
	var comment string
	ctx := context.Background()
	if err = pool.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,content,rating_snapshot) VALUES($1,$2,'测试图片评价',4.5) RETURNING id::text`, fixture.User, fixture.Dish).Scan(&comment); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,0)`, comment, id); err != nil {
		t.Fatal(err)
	}
	get("", 404)
	if _, err = pool.Exec(ctx, `UPDATE comments SET status='PUBLISHED' WHERE id=$1`, comment); err != nil {
		t.Fatal(err)
	}
	get("", 200)
	get("/medium", 200)
	get("/thumbnail", 200)
	if _, err = pool.Exec(ctx, `UPDATE comments SET status='DELETED' WHERE id=$1`, comment); err != nil {
		t.Fatal(err)
	}
	get("", 404)
	// An approved but unattached cover must remain private; attaching it requires
	// a backoffice identity, not the ordinary owner's application session.
	v, err := mediaProcess(mediaTestPNG(t, 30, 40))
	if err != nil {
		t.Fatal(err)
	}
	cover, err := a.mediaPersist(ctx, "DISH_COVER", "APPROVED", nil, "dish-covers", v, nil)
	if err != nil {
		t.Fatal(err)
	}
	w = mediaRequest(t, mux, "PUT", "/api/v1/admin/dishes/media-dish/cover", fixture.Token, []byte(fmt.Sprintf(`{"mediaId":%q}`, cover)))
	if w.Code != 403 {
		t.Fatal("ordinary user changed dish cover", w.Code)
	}
	w = mediaRequest(t, mux, "GET", "/api/v1/media/"+cover, "", nil)
	if w.Code != 404 {
		t.Fatal("unattached cover became public")
	}
	assertion := mediaTestAssertion(a.Config.DirectusBackofficeSharedSecret, map[string]any{"version": 1, "userId": "editor", "roleName": "Content Editor", "issuedAt": time.Now().Unix()})
	r = httptest.NewRequest("PUT", "/api/v1/admin/dishes/media-dish/cover", strings.NewReader(fmt.Sprintf(`{"mediaId":%q}`, cover)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Directus-Backoffice-Assertion", assertion)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("editor could not attach cover: %s", w.Body.String())
	}
	w = mediaRequest(t, mux, "GET", "/api/v1/media/"+cover, "", nil)
	if w.Code != 200 {
		t.Fatal("attached cover unavailable", w.Body.String())
	}
	private, err := a.mediaPersist(ctx, "CATALOG_SUBMISSION", "APPROVED", fixture.User, "catalog-submissions", v, nil)
	if err != nil {
		t.Fatal(err)
	}
	w = mediaRequest(t, mux, "GET", "/api/v1/media/"+private, "", nil)
	if w.Code != 404 {
		t.Fatal("private submission bytes leaked")
	}
}

func TestMediaPostgresQuotaIsAtomicAcrossConcurrentUploads(t *testing.T) {
	pool := integrationDB(t)
	a := mediaTestApp(t, pool)
	v, err := mediaProcess(mediaTestPNG(t, 20, 20))
	if err != nil {
		t.Fatal(err)
	}
	size := int64(len(v.Display.Bytes) + len(v.Medium.Bytes) + len(v.Thumbnail.Bytes))
	a.Config.MediaStorageMaxBytes = size * 2
	var wg sync.WaitGroup
	results := make(chan error, 6)
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := a.mediaPersist(context.Background(), "DISH_COVER", "APPROVED", nil, "dish-covers", v, nil)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success, quota := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if err == errMediaQuota {
			quota++
		} else {
			t.Fatal(err)
		}
	}
	if success != 2 || quota != 4 {
		t.Fatalf("concurrent quota overshoot: success %d quota %d", success, quota)
	}
	var count int
	if err = pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM media_asset_variants`).Scan(&count); err != nil || count != 2 {
		t.Fatal("variants were not committed atomically", count, err)
	}
}

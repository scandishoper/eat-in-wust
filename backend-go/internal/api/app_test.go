package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"eatinwust/backend-go/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

func coreRequest(handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	return w
}
func coreApp(pool *pgxpool.Pool) *App {
	return &App{DB: pool, Config: config.Config{WeChatAppID: "test-app", WeChatAppSecret: "test-secret", PublicRoot: "../../public", MediaStorageMaxBytes: 1 << 30}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestHealthAndRedactedErrors(t *testing.T) {
	app := coreApp(nil)
	h := app.Handler()
	for _, test := range []struct {
		path   string
		status int
	}{{"/health", 200}, {"/health/db", 503}, {"/unknown", 404}, {"/api/v1/me", 401}, {"/api/v1/canteens", 500}} {
		w := coreRequest(h, "GET", test.path, "", "")
		if w.Code != test.status {
			t.Fatalf("%s status %d body %s", test.path, w.Code, w.Body.String())
		}
		if w.Header().Get("X-Request-ID") == "" {
			t.Fatal("missing trace ID")
		}
		if strings.Contains(w.Body.String(), "panic") {
			t.Fatal("internal error leaked")
		}
	}
}

type unreadBody struct{}

func (unreadBody) Read([]byte) (int, error) { panic("busy upload must not read body") }
func (unreadBody) Close() error             { return nil }
func TestBusyImageAdmissionDoesNotBufferRequestBody(t *testing.T) {
	mediaImageSlots <- struct{}{}
	defer func() { <-mediaImageSlots }()
	r := httptest.NewRequest("POST", "/api/v1/media/uploads", nil)
	r.Body = unreadBody{}
	w := httptest.NewRecorder()
	coreApp(nil).Handler().ServeHTTP(w, r)
	if w.Code != 429 || !strings.Contains(w.Body.String(), "MEDIA_BUSY") {
		t.Fatalf("unbounded upload admission: %d %s", w.Code, w.Body.String())
	}
}
func TestJSONBoundsAndScores(t *testing.T) {
	h := coreApp(nil).Handler()
	for _, body := range []string{`{"score":0}`, `{"score":5.5}`, `{"score":4.1}`, `{"score":null}`, `{}`, `{"score":"4"}`, `{"SCORE":4}`, `{"score":4,"userId":"forged"}`, `{"score":4} {}`, strings.Repeat("x", 1<<20)} {
		w := coreRequest(h, "PUT", "/api/v1/dishes/test/rating", "", body)
		if w.Code != 400 {
			t.Fatalf("bad score accepted: %d", w.Code)
		}
	}
	for _, s := range []float64{1, 1.5, 2, 2.5, 3, 3.5, 4, 4.5, 5} {
		if !validScore(s) {
			t.Fatalf("valid score rejected %v", s)
		}
	}
}

func TestSubmissionValidationUsesExactEnumsAndPerFieldBounds(t *testing.T) {
	for _, primary := range []string{"rice|noodles", "rice|other", "RICE", ""} {
		b := submissionBody{Type: "STALL", FloorID: "floor", Name: "name", PrimaryCategory: primary, MediaIDs: []string{"10000000-0000-4000-8000-000000000001"}}
		if validateSubmission(&b, nil) {
			t.Fatalf("combined/unknown category accepted: %s", primary)
		}
	}
	text := strings.Repeat("x", 61)
	b := submissionBody{Type: "STALL", FloorID: "floor", Name: text, Description: text, PrimaryCategory: "rice", MediaIDs: []string{"10000000-0000-4000-8000-000000000001"}}
	if validateSubmission(&b, nil) {
		t.Fatal("same description text must not override the shorter name bound")
	}
}

func TestConcurrentFirstLoginAndLogout(t *testing.T) {
	pool := integrationDB(t)
	app := coreApp(pool)
	app.ExchangeCode = func(context.Context, string) (Identity, error) { return Identity{OpenID: "fake-openid"}, nil }
	h := app.Handler()
	var wg sync.WaitGroup
	tokens := make(chan string, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := coreRequest(h, "POST", "/api/v1/auth/wechat", "", `{"code":"fake-code"}`)
			if w.Code != 200 {
				t.Errorf("login failed %d %s", w.Code, w.Body.String())
				return
			}
			var response struct {
				Data struct {
					Token string `json:"token"`
				}
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Error(err)
			}
			tokens <- response.Data.Token
		}()
	}
	wg.Wait()
	close(tokens)
	var users, identities, sessions int
	if err := pool.QueryRow(context.Background(), `SELECT (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM user_identities),(SELECT COUNT(*) FROM user_sessions)`).Scan(&users, &identities, &sessions); err != nil {
		t.Fatal(err)
	}
	if users != 1 || identities != 1 || sessions != 12 {
		t.Fatalf("concurrent login left duplicates: %d %d %d", users, identities, sessions)
	}
	seen := map[string]bool{}
	for token := range tokens {
		if seen[token] || len(token) != 43 {
			t.Fatal("token not random")
		}
		seen[token] = true
		me := coreRequest(h, "GET", "/api/v1/me", token, "")
		if me.Code != 200 || strings.Contains(me.Body.String(), "fake-openid") || strings.Contains(me.Body.String(), "status") {
			t.Fatalf("unsafe me: %s", me.Body.String())
		}
		if w := coreRequest(h, "POST", "/api/v1/auth/logout", token, ""); w.Code != 200 {
			t.Fatal(w.Body.String())
		}
		if w := coreRequest(h, "GET", "/api/v1/me", token, ""); w.Code != 401 {
			t.Fatal("revoked token accepted")
		}
	}
}

func coreFixture(t *testing.T, pool *pgxpool.Pool) (userID, token, dishID string) {
	t.Helper()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `INSERT INTO users(nickname) VALUES('测试用户') RETURNING id::text`).Scan(&userID); err != nil {
		t.Fatal(err)
	}
	token = strings.Repeat("t", 32) + randomHex(8)
	if _, err := pool.Exec(ctx, `INSERT INTO user_sessions(user_id,token_digest,expires_at) VALUES($1,$2,NOW()+INTERVAL '1 day')`, userID, tokenDigest(token)); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `WITH c AS(INSERT INTO canteens(external_id,name) VALUES('test-canteen','测试食堂') RETURNING id), f AS(INSERT INTO floors(external_id,canteen_id,name,level) SELECT 'test-floor',id,'一楼',1 FROM c RETURNING id),s AS(INSERT INTO stalls(external_id,floor_id,name,primary_category) SELECT 'test-stall',id,'测试窗口','rice' FROM f RETURNING id) INSERT INTO dishes(external_id,stall_id,name,price) SELECT 'test-dish',id,'测试菜品',12 FROM s RETURNING id::text`).Scan(&dishID); err != nil {
		t.Fatal(err)
	}
	return
}

func TestRatingConcurrencyExperienceAndOwnership(t *testing.T) {
	pool := integrationDB(t)
	uid, token, _ := coreFixture(t, pool)
	h := coreApp(pool).Handler()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := coreRequest(h, "PUT", "/api/v1/dishes/test-dish/rating", token, `{"score":4.5}`)
			if w.Code != 200 {
				t.Errorf("rating failed: %d %s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	var count, events int
	if err := pool.QueryRow(context.Background(), `SELECT (SELECT COUNT(*) FROM ratings),(SELECT COUNT(*) FROM experience_events WHERE user_id=$1)`, uid).Scan(&count, &events); err != nil {
		t.Fatal(err)
	}
	if count != 1 || events != 1 {
		t.Fatalf("duplicate rating/reward %d/%d", count, events)
	}
	w := coreRequest(h, "GET", "/api/v1/dishes/test-dish/rating", token, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"currentUserRating": {`) && !strings.Contains(w.Body.String(), `"currentUserRating":{"`) {
		t.Fatalf("missing personal rating: %s", w.Body.String())
	}
	if w := coreRequest(h, "GET", "/api/v1/stalls/test-stall/rating-summary", "", ""); w.Code != 200 {
		t.Fatalf("summary %s", w.Body.String())
	}
	if _, err := pool.Exec(context.Background(), `UPDATE users SET status='MUTED' WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	if w := coreRequest(h, "DELETE", "/api/v1/dishes/test-dish/rating", token, ""); w.Code != 403 {
		t.Fatalf("muted user changed rating %s", w.Body.String())
	}
}

func TestSubmissionMediaOwnershipAndDuplicateQueue(t *testing.T) {
	pool := integrationDB(t)
	uid, token, _ := coreFixture(t, pool)
	h := coreApp(pool).Handler()
	ctx := context.Background()
	var mediaID string
	if err := pool.QueryRow(ctx, `INSERT INTO media_assets(owner_user_id,provider,bucket,object_key,mime_type,size_bytes,purpose,status) VALUES($1,'local','local','test-submission.webp','image/webp',10,'CATALOG_SUBMISSION','PENDING_REVIEW') RETURNING id::text`, uid).Scan(&mediaID); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"type":"STALL","floorId":"test-floor","name":"新窗口","primaryCategory":"rice","mediaIds":["%s"]}`, mediaID)
	w := coreRequest(h, "POST", "/api/v1/catalog-submissions", token, body)
	if w.Code != 201 {
		t.Fatalf("submission failed %d %s", w.Code, w.Body.String())
	}
	if w = coreRequest(h, "POST", "/api/v1/catalog-submissions", token, body); w.Code != 409 {
		t.Fatalf("duplicate accepted: %s", w.Body.String())
	}
	if w = coreRequest(h, "GET", "/api/v1/me/catalog-submissions", token, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "新窗口") {
		t.Fatalf("missing own queue %s", w.Body.String())
	}
	if _, err := pool.Exec(ctx, `UPDATE media_assets SET purpose='COMMENT' WHERE id=$1`, mediaID); err != nil {
		t.Fatal(err)
	}
	body = strings.Replace(body, "新窗口", "另一个窗口", 1)
	if w = coreRequest(h, "POST", "/api/v1/catalog-submissions", token, body); w.Code != 409 {
		t.Fatalf("wrong purpose accepted: %s", w.Body.String())
	}
}

func TestExpiredAndForbiddenSessions(t *testing.T) {
	pool := integrationDB(t)
	uid, token, _ := coreFixture(t, pool)
	h := coreApp(pool).Handler()
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `UPDATE user_sessions SET expires_at=$1 WHERE user_id=$2`, time.Now().Add(-time.Hour), uid); err != nil {
		t.Fatal(err)
	}
	if w := coreRequest(h, "PUT", "/api/v1/dishes/test-dish/rating", token, `{"score":4}`); w.Code != 401 {
		t.Fatalf("expired session %s", w.Body.String())
	}
}

func BenchmarkHealth(b *testing.B) {
	h := coreApp(nil).Handler()
	b.ReportAllocs()
	for b.Loop() {
		w := coreRequest(h, "GET", "/health", "", "")
		if w.Code != 200 {
			b.Fatal(w.Code)
		}
	}
}

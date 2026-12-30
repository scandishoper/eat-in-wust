package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type authTestTransport func(*http.Request) (*http.Response, error)

func TestExistingSessionsNeverEnableProviderLogin(t *testing.T) {
	pool := integrationDB(t)
	_, token, _ := coreFixture(t, pool)
	app := &App{DB: pool}
	app.Config.Environment = "test"
	h := app.Handler()
	me := func(value string) int { return coreRequest(h, "GET", "/api/v1/me", value, "").Code }
	if me(token) != 503 {
		t.Fatal("session verification should be off by default")
	}
	app.Config.AcceptExistingTestSessions = true
	if me("") != 401 || me(randomHex(32)) != 401 || me(token) != 200 {
		t.Fatal("test mode must still require an active database session")
	}
	if coreRequest(h, "POST", "/api/v1/auth/wechat", "", `{"code":"local-demo"}`).Code != 503 {
		t.Fatal("session verification enabled WeChat login")
	}
	for _, env := range []string{"production", "development", ""} {
		app.Config.Environment = env
		if me(token) != 503 {
			t.Fatal("test option leaked into another environment")
		}
	}
	app.Config.Environment = "test"
	if coreRequest(h, "POST", "/api/v1/auth/logout", token, "").Code != 200 || me(token) != 401 {
		t.Fatal("revoked session accepted")
	}
}

func (f authTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWeChatRejectsIncompleteOversizedAndTrailingUpstreamJSON(t *testing.T) {
	for name, payload := range map[string]string{
		"malformed":              `{"openid":`,
		"trailing second object": `{"openid":"fake-identity"} {"other":true}`,
		"trailing garbage":       `{"openid":"fake-identity"}not-json`,
		"oversized padding":      `{"openid":"fake-identity"}` + strings.Repeat(" ", 65536),
		"oversized valid object": `{"openid":"fake-identity","session_key":"` + strings.Repeat("x", 65536) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			app := coreApp(nil)
			app.Client = &http.Client{Transport: authTestTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload)), Header: http.Header{}}, nil
			})}
			_, err := app.exchangeWeChat(context.Background(), "fake-code")
			if !errors.Is(err, errWeChatUnavailable) {
				t.Fatalf("invalid upstream response accepted: %v", err)
			}
		})
	}
}

func TestWeChatFailuresCannotCreateSessionsOrExposeUpstreamSecrets(t *testing.T) {
	for _, test := range []struct {
		name, payload      string
		status, wantStatus int
		wantCode           string
		network            bool
	}{
		{"invalid code", `{"errcode":40029,"errmsg":"private-upstream-message","session_key":"private-session-key"}`, 200, 401, "WECHAT_CODE_INVALID", false},
		{"provider error", `{"errcode":500,"errmsg":"private-upstream-message"}`, 503, 401, "WECHAT_CODE_INVALID", false},
		{"malformed response", `private-upstream-message`, 200, 502, "WECHAT_SERVICE_UNAVAILABLE", false},
		{"wrong-case identity", `{"OpenID":"fake-identity"}`, 200, 401, "WECHAT_CODE_INVALID", false},
		{"network error", "", 0, 502, "WECHAT_SERVICE_UNAVAILABLE", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			app := coreApp(nil)
			app.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			app.Client = &http.Client{Transport: authTestTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Scheme != "https" || req.URL.Host != "api.weixin.qq.com" || req.URL.Path != "/sns/jscode2session" || req.URL.Query().Get("grant_type") != "authorization_code" || req.URL.Query().Get("js_code") != "private-login-code" {
					t.Errorf("invalid code-exchange target or parameters")
				}
				if test.network {
					return nil, errors.New("transport: secret=test-secret code=private-login-code")
				}
				return &http.Response{StatusCode: test.status, Body: io.NopCloser(strings.NewReader(test.payload)), Header: http.Header{}}, nil
			})}
			w := coreRequest(app.Handler(), "POST", "/api/v1/auth/wechat", "", `{"code":"private-login-code"}`)
			if w.Code != test.wantStatus || !strings.Contains(w.Body.String(), test.wantCode) {
				t.Fatalf("failure status/code: %d %s", w.Code, w.Body.String())
			}
			for _, secret := range []string{"test-secret", "private-login-code", "private-session-key", "private-upstream-message"} {
				if strings.Contains(w.Body.String()+logs.String(), secret) {
					t.Fatalf("upstream secret escaped in response or logs")
				}
			}
		})
	}
}

func TestCanceledWeChatExchangeStopsAtTheHTTPBoundary(t *testing.T) {
	app := coreApp(nil)
	called := make(chan struct{}, 1)
	app.Client = &http.Client{Transport: authTestTransport(func(req *http.Request) (*http.Response, error) {
		called <- struct{}{}
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := app.exchangeWeChat(ctx, "fake-code"); done <- err }()
	select {
	case <-called:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream request never started")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, errWeChatUnavailable) {
			t.Fatalf("wrong cancellation result: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("canceled exchange did not stop")
	}
}

func TestBlockedAccountsCannotLoginAndFailureRollsBackNewUser(t *testing.T) {
	pool := integrationDB(t)
	uid, _, _ := coreFixture(t, pool)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `INSERT INTO user_identities(user_id,provider,provider_app_id,provider_user_id) VALUES($1,'wechat-mini-program','test-app','existing-identity')`, uid); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET status='BANNED' WHERE id=$1`, uid); err != nil {
		t.Fatal(err)
	}
	app := coreApp(pool)
	app.ExchangeCode = func(context.Context, string) (Identity, error) { return Identity{OpenID: "existing-identity"}, nil }
	h := app.Handler()
	w := coreRequest(h, "POST", "/api/v1/auth/wechat", "", `{"code":"fake-code"}`)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "USER_NOT_ACTIVE") {
		t.Fatalf("blocked user logged in: %d %s", w.Code, w.Body.String())
	}
	// Force a database-side failure after the identity would have been inserted.
	if _, err := pool.Exec(ctx, `CREATE FUNCTION deny_test_session() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'sensitive database detail'; END $$; CREATE TRIGGER deny_test_session BEFORE INSERT ON user_sessions FOR EACH ROW EXECUTE FUNCTION deny_test_session()`); err != nil {
		t.Fatal(err)
	}
	app.ExchangeCode = func(context.Context, string) (Identity, error) { return Identity{OpenID: "new-identity"}, nil }
	w = coreRequest(h, "POST", "/api/v1/auth/wechat", "", `{"code":"fake-code"}`)
	if w.Code != 500 || strings.Contains(w.Body.String(), "sensitive") {
		t.Fatalf("unsafe database failure: %d %s", w.Code, w.Body.String())
	}
	var users, identities, sessions int
	if err := pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM users),(SELECT COUNT(*) FROM user_identities),(SELECT COUNT(*) FROM user_sessions)`).Scan(&users, &identities, &sessions); err != nil {
		t.Fatal(err)
	}
	if users != 1 || identities != 1 || sessions != 1 {
		t.Fatalf("failed login left partial identity/session state: %d/%d/%d", users, identities, sessions)
	}
}

func TestAuthUnconfiguredAndInvalidBearerMatrix(t *testing.T) {
	unconfigured := &App{}
	mux := http.NewServeMux()
	unconfigured.registerAuth(mux)
	for _, test := range []struct{ method, path, body string }{{"GET", "/api/v1/me", ""}, {"POST", "/api/v1/auth/logout", ""}, {"POST", "/api/v1/auth/wechat", `{"code":"test"}`}} {
		if w := coreRequest(mux, test.method, test.path, "", test.body); w.Code != 503 {
			t.Fatalf("unconfigured %s: %d", test.path, w.Code)
		}
	}
	app := coreApp(nil)
	h := app.Handler()
	for _, header := range []string{"", "Basic credentials", "bearer " + strings.Repeat("a", 32), "Bearer short", "Bearer " + strings.Repeat("a", 32) + " extra", "Bearer " + strings.Repeat("a", 32) + "="} {
		r := httptest.NewRequest("GET", "/api/v1/me", nil)
		r.Header.Set("Authorization", header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("malformed bearer reached database or became authenticated: %d", w.Code)
		}
	}
}

func TestWeChatSuccessStoresOnlyTokenDigestAndPublishesSafeUser(t *testing.T) {
	pool := integrationDB(t)
	app := coreApp(pool)
	app.Client = &http.Client{Transport: authTestTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"openid":"private-openid","unionid":"private-unionid","session_key":"private-session-key"}`))}, nil
	})}
	w := coreRequest(app.Handler(), "POST", "/api/v1/auth/wechat", "", `{"code":"private-login-code"}`)
	if w.Code != 200 {
		t.Fatalf("code exchange failed: %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Data struct {
			Token     string         `json:"token"`
			ExpiresAt time.Time      `json:"expiresAt"`
			User      map[string]any `json:"user"`
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Data.Token) != 43 || len(body.Data.User) != 2 || body.Data.User["nickname"] != "微信用户" {
		t.Fatal("invalid public session DTO")
	}
	if duration := time.Until(body.Data.ExpiresAt); duration < 29*24*time.Hour || duration > 30*24*time.Hour+time.Minute {
		t.Fatal("unexpected session expiry")
	}
	for _, private := range []string{"private-openid", "private-unionid", "private-session-key", "private-login-code", "userId", "session_key"} {
		if strings.Contains(w.Body.String(), private) {
			t.Fatal("private identity escaped into public response")
		}
	}
	var storedDigest, openID, unionID string
	if err := pool.QueryRow(context.Background(), `SELECT s.token_digest,i.provider_user_id,i.union_id FROM user_sessions s JOIN user_identities i ON i.user_id=s.user_id`).Scan(&storedDigest, &openID, &unionID); err != nil {
		t.Fatal(err)
	}
	if storedDigest != tokenDigest(body.Data.Token) || storedDigest == body.Data.Token || openID != "private-openid" || unionID != "private-unionid" {
		t.Fatal("session storage did not preserve digest-only semantics")
	}
}

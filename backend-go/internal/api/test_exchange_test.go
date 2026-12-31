package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"eatinwust/backend-go/internal/config"
)

func localExchange(t *testing.T, handler http.HandlerFunc) *App {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "exchange.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	s := http.Server{Handler: handler, ReadHeaderTimeout: 3 * time.Second}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close() })
	return &App{Config: config.Config{Environment: "test", TestExchangeSocket: socket, WeChatAppID: "test-exchange-v1"}}
}

func TestLocalExchangeOnlyAcceptsOpaqueSubjects(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	for _, tc := range []struct {
		result int
		data   string
		want   int
	}{
		{401, "expired one-use code", 401},
		{429, "try later", 429},
		{503, "private diagnostics", 502},
		{307, "redirect", 502},
		{200, `{"openid":"private","session_key":"hidden"}`, 502},
		{200, strings.Repeat("a", 65), 502},
		{200, strings.Repeat("a", 63), 502},
		{200, strings.Repeat("z", 64), 502},
	} {
		var calls atomic.Int32
		app := localExchange(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if tc.result == 307 {
				w.Header().Set("Location", "http://localhost/other")
			}
			w.WriteHeader(tc.result)
			_, _ = io.WriteString(w, tc.data)
		})
		w := coreRequest(app.Handler(), "POST", "/api/v1/auth/wechat", "", `{"code":"private-login-code"}`)
		if w.Code != tc.want || calls.Load() != 1 || strings.Contains(w.Body.String(), tc.data) || strings.Contains(w.Body.String(), "private-login-code") {
			t.Fatalf("exchange response %d was retried or leaked, or produced login status %d", tc.result, w.Code)
		}
	}
	app := &App{Config: config.Config{TestExchangeSocket: filepath.Join(t.TempDir(), "not-present")}}
	for _, mode := range []string{"production", "development", "test"} {
		app.Config.Environment = mode
		want := 503
		if mode == "test" {
			want = 502
		}
		if coreRequest(app.Handler(), "POST", "/api/v1/auth/wechat", "", `{"code":"private-login-code"}`).Code != want {
			t.Fatal("unavailable socket must not enable another environment or trigger fallback")
		}
	}
}

func TestExchangeCreatesOnlyLocalUsersAndSessions(t *testing.T) {
	pool := integrationDB(t)
	subject := strings.Repeat("a1", 32)
	app := localExchange(t, func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.Host != "localhost" || r.RequestURI != "/exchange" ||
			r.Header.Get("Content-Type") != "text/plain" || r.Header.Get("Authorization") != "" ||
			(string(data) != "one-use-code-one" && string(data) != "one-use-code-two") {
			t.Errorf("unexpected request to exchange")
			w.WriteHeader(401)
			return
		}
		_, _ = io.WriteString(w, subject)
	})
	app.DB = pool
	h := app.Handler()
	var tokens []string
	for _, code := range []string{"one-use-code-one", "one-use-code-two"} {
		w := coreRequest(h, "POST", "/api/v1/auth/wechat", "caller-token-must-not-pass", `{"code":"`+code+`"}`)
		var resp struct{ Data struct{ Token string } }
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &resp) != nil || resp.Data.Token == "" ||
			strings.Contains(w.Body.String(), subject) || strings.Contains(w.Body.String(), code) {
			t.Fatalf("local login failed or leaked identity, HTTP %d", w.Code)
		}
		tokens = append(tokens, resp.Data.Token)
	}
	var ok bool
	err := pool.QueryRow(context.Background(), `SELECT (SELECT count(*)=1 FROM users) AND
		(SELECT count(*)=1 FROM user_identities WHERE provider_app_id='test-exchange-v1'
		 AND provider_user_id=$1 AND union_id IS NULL) AND (SELECT count(*)=2 FROM user_sessions)`, "test_"+subject).Scan(&ok)
	if err != nil || !ok || tokens[0] == tokens[1] {
		t.Fatal("expected one pseudonymous identity with distinct server sessions")
	}
	if coreRequest(h, "POST", "/api/v1/auth/logout", tokens[0], "").Code != 200 ||
		coreRequest(h, "GET", "/api/v1/me", tokens[0], "").Code != 401 ||
		coreRequest(h, "GET", "/api/v1/me", tokens[1], "").Code != 200 {
		t.Fatal("invalid test session lifecycle")
	}
}

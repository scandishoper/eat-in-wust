package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"eatinwust/backend-go/internal/observability"
)

func TestMetricsCaptureRecoveredStatusAndOnlyMatchedTemplates(t *testing.T) {
	m := observability.New(nil)
	app := coreApp(nil)
	app.Metrics = m
	handler := app.Handler()
	for _, id := range []string{"private-one", "private-two"} {
		request := httptest.NewRequest("GET", "/api/v1/dishes/"+id+"?token=do-not-export", nil)
		request.Header.Set("Authorization", "Bearer secret-token")
		w := httptest.NewRecorder()
		// The nil DB causes a real panic after ServeMux has assigned Pattern.
		handler.ServeHTTP(w, request)
		if w.Code != 500 || !strings.Contains(w.Body.String(), `"code":"INTERNAL_SERVER_ERROR"`) || w.Header().Get("X-Request-ID") == "" {
			t.Fatalf("recovery behavior changed: %d %s", w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `eat_http_requests_total{method="GET",route="/api/v1/dishes/{id}",status="500"} 2`) {
		t.Fatalf("panic was not attributed to the recovered template/status: %s", w.Body.String())
	}
	for _, secret := range []string{"private-one", "private-two", "do-not-export", "secret-token", "requestId"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("metric leaked request data: %s", secret)
		}
	}
	for _, test := range []struct{ method, path string }{{"GET", "/unknown/private-path"}, {"ATTACKER-VERB", "/unknown/another-path"}} {
		if got := coreRequest(handler, test.method, test.path, "", ""); got.Code != 404 {
			t.Fatal("fallback status changed")
		}
	}
	w = httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `method="OTHER",route="fallback",status="404"`) || strings.Contains(w.Body.String(), "private-path") {
		t.Fatal("fallback labels were not bounded")
	}
}

func TestMetricsPreserveHealthResponseAndStayOffBusinessListener(t *testing.T) {
	plain, observed := coreApp(nil), coreApp(nil)
	observed.Metrics = observability.New(nil)
	a := coreRequest(plain.Handler(), "GET", "/health", "", "")
	h := observed.Handler()
	b := coreRequest(h, "GET", "/health", "", "")
	if a.Code != b.Code || a.Body.String() != b.Body.String() || a.Header().Get("Content-Type") != b.Header().Get("Content-Type") || a.Header().Get("X-Content-Type-Options") != b.Header().Get("X-Content-Type-Options") {
		t.Fatal("enabling metrics changed the health response")
	}
	for _, handler := range []http.Handler{plain.Handler(), h} {
		if got := coreRequest(handler, "GET", "/metrics", "", ""); got.Code != 404 {
			t.Fatal("metrics became publicly available on the business mux")
		}
		if got := coreRequest(handler, "GET", "/debug/pprof", "", ""); got.Code != 404 {
			t.Fatal("a profiling route was registered on the business mux")
		}
	}
}

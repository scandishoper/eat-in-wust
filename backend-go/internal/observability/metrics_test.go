package observability

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

func gathered(t *testing.T, m *Metrics, name string) *dto.MetricFamily {
	t.Helper()
	families, err := m.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() == name {
			return f
		}
	}
	return nil
}

func TestHTTPMetricsBoundRouteMethodAndStatusLabels(t *testing.T) {
	m := New(nil)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /dishes/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201); io.WriteString(w, "dish") })
	for _, path := range []string{"/dishes/private-alice?token=secret-one", "/dishes/private-bob?token=secret-two"} {
		r := httptest.NewRequest("GET", path, nil)
		m.CaptureHTTP(httptest.NewRecorder(), r, func(w http.ResponseWriter) { mux.ServeHTTP(w, r) })
	}
	requests := gathered(t, m, "eat_http_requests_total")
	if requests == nil || len(requests.Metric) != 1 || requests.Metric[0].GetCounter().GetValue() != 2 {
		t.Fatalf("one template must aggregate both IDs: %v", requests)
	}
	labels := map[string]string{}
	for _, label := range requests.Metric[0].Label {
		labels[label.GetName()] = label.GetValue()
	}
	if labels["method"] != "GET" || labels["route"] != "/dishes/{id}" || labels["status"] != "201" {
		t.Fatalf("wrong bounded labels: %v", labels)
	}
	for _, test := range []struct{ method, path string }{{"POST", "/dishes/x"}, {"EVIL-METHOD", "/unrecognized?secret=keep-private"}} {
		r := httptest.NewRequest(test.method, test.path, nil)
		m.CaptureHTTP(httptest.NewRecorder(), r, func(w http.ResponseWriter) { mux.ServeHTTP(w, r) })
	}
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	for _, secret := range []string{"private-alice", "private-bob", "secret-one", "secret-two", "EVIL-METHOD", "keep-private"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("request data leaked into metric labels: %s", secret)
		}
	}
	if !strings.Contains(w.Body.String(), `method="OTHER"`) || !strings.Contains(w.Body.String(), `status="405"`) || !strings.Contains(w.Body.String(), `route="unmatched"`) {
		t.Fatal("unmatched/method errors did not use bounded labels")
	}
}

func TestCaptureKeepsWriterInterfacesAndResponseSemantics(t *testing.T) {
	m := New(nil)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/stream", nil)
	r.Pattern = "GET /stream"
	m.CaptureHTTP(w, r, func(response http.ResponseWriter) {
		flusher, ok := response.(http.Flusher)
		if !ok {
			t.Fatal("metrics wrapper removed an existing Flusher")
		}
		if _, ok := response.(http.Hijacker); ok {
			t.Fatal("metrics wrapper invented a Hijacker")
		}
		response.Header().Set("X-Original", "present")
		response.WriteHeader(202)
		io.WriteString(response, "first")
		flusher.Flush()
		io.WriteString(response, " second")
	})
	if w.Code != 202 || w.Body.String() != "first second" || w.Header().Get("X-Original") != "present" || !w.Flushed {
		t.Fatalf("metrics changed response: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
	if got := gathered(t, m, "eat_http_request_duration_seconds").Metric[0].GetHistogram(); got.GetSampleCount() != 1 || len(got.Bucket) != 12 {
		t.Fatalf("duration histogram missing observation or configured buckets: %v", got)
	}
}

func TestConcurrentRequestsExposeInflightAndRegistriesArePrivate(t *testing.T) {
	m, other := New(nil), New(nil)
	entered, release := make(chan struct{}, 8), make(chan struct{})
	var wait sync.WaitGroup
	for range 8 {
		wait.Go(func() {
			r := httptest.NewRequest("GET", "/waiting", nil)
			r.Pattern = "GET /waiting"
			m.CaptureHTTP(httptest.NewRecorder(), r, func(w http.ResponseWriter) { entered <- struct{}{}; <-release; w.WriteHeader(204) })
		})
	}
	for range 8 {
		<-entered
	}
	if value := gathered(t, m, "eat_http_requests_in_flight").Metric[0].GetGauge().GetValue(); value != 8 {
		t.Fatalf("inflight=%v", value)
	}
	close(release)
	wait.Wait()
	if value := gathered(t, m, "eat_http_requests_in_flight").Metric[0].GetGauge().GetValue(); value != 0 {
		t.Fatalf("completed handlers retained inflight=%v", value)
	}
	if gathered(t, other, "eat_http_requests_total") != nil {
		t.Fatal("a separate registry inherited HTTP samples")
	}
}

type countedPool struct {
	pool  *pgxpool.Pool
	calls atomic.Int32
}

func (p *countedPool) Stat() *pgxpool.Stat { p.calls.Add(1); return p.pool.Stat() }

func TestPoolCollectionUsesOneSnapshotAndNeverDials(t *testing.T) {
	pc, err := pgxpool.ParseConfig("postgresql://unused@127.0.0.1:1/unused?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pc.MaxConns = 7
	var dials atomic.Int32
	pc.BeforeConnect = func(context.Context, *pgx.ConnConfig) error { dials.Add(1); return io.ErrUnexpectedEOF }
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	source := &countedPool{pool: pool}
	collector := newPoolCollector(source)
	ch := make(chan prometheus.Metric, 10)
	collector.Collect(ch)
	close(ch)
	if source.calls.Load() != 1 || len(ch) != 10 {
		t.Fatal("one collection must use exactly one pool snapshot")
	}
	m := New(pool)
	for _, name := range []string{"eat_db_pool_connections", "eat_db_pool_acquires_total", "eat_db_pool_acquire_duration_seconds_total", "eat_db_pool_empty_acquires_total", "eat_db_pool_empty_acquire_wait_seconds_total", "eat_db_pool_canceled_acquires_total", "go_goroutines", "process_cpu_seconds_total"} {
		if gathered(t, m, name) == nil {
			t.Fatalf("missing family %s", name)
		}
	}
	for _, metric := range gathered(t, m, "eat_db_pool_connections").Metric {
		if metric.Label[0].GetValue() == "max" && metric.GetGauge().GetValue() != 7 {
			t.Fatal("pool maximum was not captured")
		}
	}
	if dials.Load() != 0 {
		t.Fatal("scraping metrics opened a PostgreSQL connection")
	}
}

func TestMetricsListenerHasOnlyItsOwnRoutesAndDoesNotCountScrapes(t *testing.T) {
	m := New(nil)
	server := httptest.NewServer(m.Handler())
	defer server.Close()
	for _, test := range []struct {
		method, path string
		status       int
	}{{"GET", "/metrics", 200}, {"GET", "/health", 404}, {"GET", "/debug/pprof", 404}, {"POST", "/metrics", 405}} {
		req, _ := http.NewRequest(test.method, server.URL+test.path, nil)
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != test.status {
			t.Fatalf("%s %s: got %d", test.method, test.path, resp.StatusCode)
		}
	}
	if gathered(t, m, "eat_http_requests_total") != nil {
		t.Fatal("scraping the dedicated endpoint counted as business traffic")
	}
}

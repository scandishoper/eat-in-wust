// Package observability exports bounded application metrics on a separate listener.
package observability

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/felixge/httpsnoop"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics owns a private registry. Creating a second app does not register with
// global state or retain another app's HTTP labels or database pool.
type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	inflight prometheus.Gauge
}

// New registers HTTP, Go runtime, process and pool metrics. Collecting pool
// statistics does not acquire a connection or execute a SQL query.
func New(pool *pgxpool.Pool) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "eat_http_requests_total", Help: "Completed HTTP requests by bounded method, route template and status.",
		}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "eat_http_request_duration_seconds", Help: "HTTP handler duration including response writes, in seconds.",
			Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30},
		}, []string{"method", "route"}),
		inflight: prometheus.NewGauge(prometheus.GaugeOpts{Name: "eat_http_requests_in_flight", Help: "HTTP requests currently being handled."}),
	}
	var source poolStatsSource
	if pool != nil {
		source = pool
	}
	m.registry.MustRegister(m.requests, m.duration, m.inflight, collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), newPoolCollector(source))
	return m
}

// CaptureHTTP must surround the application's panic recovery as well as its mux,
// so that the recorded status is the response actually sent. The mux updates the
// same request's Pattern before the bounded template labels are read.
func (m *Metrics) CaptureHTTP(w http.ResponseWriter, r *http.Request, serve func(http.ResponseWriter)) {
	m.inflight.Inc()
	defer m.inflight.Dec()
	observed := httpsnoop.CaptureMetricsFn(w, serve)
	method, route := methodLabel(r.Method), routeLabel(r.Pattern)
	status := "other"
	if observed.Code >= 100 && observed.Code <= 599 {
		status = strconv.Itoa(observed.Code)
	}
	m.requests.WithLabelValues(method, route, status).Inc()
	m.duration.WithLabelValues(method, route).Observe(observed.Duration.Seconds())
}

func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
		return method
	default:
		return "OTHER"
	}
}

func routeLabel(pattern string) string {
	if pattern == "" {
		return "unmatched"
	}
	if _, route, found := strings.Cut(pattern, " "); found {
		pattern = route
	}
	if pattern == "/" {
		return "fallback"
	}
	return pattern
}

// Handler serves only metrics and does not instrument its own scrape traffic.
// It is attached to a private mux rather than the business or default mux.
func (m *Metrics) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{MaxRequestsInFlight: 2, Timeout: 5 * time.Second}))
	return mux
}

type poolStatsSource interface{ Stat() *pgxpool.Stat }

type poolCollector struct {
	source poolStatsSource
	conns  *prometheus.Desc
	counts []*prometheus.Desc
}

func newPoolCollector(source poolStatsSource) *poolCollector {
	names := []struct{ name, help string }{
		{"eat_db_pool_acquires_total", "Successful connection acquisitions since pool startup."},
		{"eat_db_pool_acquire_duration_seconds_total", "Total time spent in successful pool acquisitions, in seconds."},
		{"eat_db_pool_empty_acquires_total", "Successful acquisitions that waited because the pool was empty."},
		{"eat_db_pool_empty_acquire_wait_seconds_total", "Total successful acquisition wait while the pool was empty, in seconds."},
		{"eat_db_pool_canceled_acquires_total", "Connection acquisitions canceled by their context."},
	}
	c := &poolCollector{source: source, conns: prometheus.NewDesc("eat_db_pool_connections", "Pool connections by state, including the configured maximum.", []string{"state"}, nil)}
	for _, n := range names {
		c.counts = append(c.counts, prometheus.NewDesc(n.name, n.help, nil, nil))
	}
	return c
}

func (c *poolCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.conns
	for _, d := range c.counts {
		ch <- d
	}
}

func (c *poolCollector) Collect(ch chan<- prometheus.Metric) {
	var connections [5]float64
	var counters [5]float64
	if c.source != nil {
		// One immutable snapshot keeps the state gauges mutually consistent.
		s := c.source.Stat()
		connections = [5]float64{float64(s.AcquiredConns()), float64(s.IdleConns()), float64(s.ConstructingConns()), float64(s.TotalConns()), float64(s.MaxConns())}
		counters = [5]float64{float64(s.AcquireCount()), s.AcquireDuration().Seconds(), float64(s.EmptyAcquireCount()), s.EmptyAcquireWaitTime().Seconds(), float64(s.CanceledAcquireCount())}
	}
	for i, state := range []string{"acquired", "idle", "constructing", "total", "max"} {
		ch <- prometheus.MustNewConstMetric(c.conns, prometheus.GaugeValue, connections[i], state)
	}
	for i, d := range c.counts {
		ch <- prometheus.MustNewConstMetric(d, prometheus.CounterValue, counters[i])
	}
}

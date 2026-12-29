// Package api implements the existing /api/v1 contract on net/http.
package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"eatinwust/backend-go/internal/config"
	"eatinwust/backend-go/internal/observability"
	"github.com/jackc/pgx/v5/pgxpool"
)

// App owns shared resources. Its fields are configured before serving requests.
type App struct {
	DB           *pgxpool.Pool
	schemaLayout SchemaLayout
	Config       config.Config
	Client       *http.Client
	Logger       *slog.Logger
	Metrics      *observability.Metrics
	// ExchangeCode is an injectable external boundary; nil uses WeChat HTTPS.
	ExchangeCode func(context.Context, string) (Identity, error)
}

type requestIDKey struct{}

// Handler registers all modules and applies bounded, redacted request handling.
func (a *App) Handler() http.Handler {
	if a.Client == nil {
		a.Client = &http.Client{Timeout: 110 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	if a.Logger == nil {
		a.Logger = slog.Default()
	}
	mux := a.routes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// ANCHOR(go-redacted-errors): SQL and upstream errors can contain identity or credentials.
		// Log only the error type and a server-generated request ID, never raw errors/URLs/bodies.
		id := randomHex(16)
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))
		w.Header().Set("X-Request-ID", id)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		serve := func(response http.ResponseWriter) {
			defer func() {
				if recovered := recover(); recovered != nil {
					a.Logger.Error("request failed", "requestId", id, "type", errorType(recovered))
					writeError(response, r, 500, "INTERNAL_SERVER_ERROR", "Internal server error")
				}
			}()
			mux.ServeHTTP(response, r)
		}
		if a.Metrics == nil {
			serve(w)
			return
		}
		// ANCHOR(go-http-metric-labels): Read this cloned request's mux pattern
		// after dispatch, and include recovery in the captured response status.
		a.Metrics.CaptureHTTP(w, r, serve)
	})
}

func (a *App) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]any{"status": "ok"}) })
	mux.HandleFunc("GET /health/db", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if a.DB == nil || a.DB.Ping(ctx) != nil {
			writeError(w, r, 503, "DATABASE_UNAVAILABLE", "Database unavailable")
			return
		}
		writeJSON(w, 200, map[string]any{"status": "ok", "database": "reachable"})
	})
	a.registerAuth(mux)
	a.registerRatings(mux)
	a.registerSubmissions(mux)
	a.registerCatalog(mux)
	a.registerAnnouncements(mux)
	a.registerComments(mux)
	a.registerReplies(mux)
	a.registerMedia(mux)
	if a.isProd0026() {
		a.registerOperations(mux)
		a.registerOperationsPublishing(mux)
		a.registerOperationsHomepage(mux)
		a.registerOperationsReview(mux)
	}
	if a.isProd0026() {
		a.registerEngagement(mux)
		a.registerMealRecords(mux)
		a.registerCatalogLeads(mux)
		mux.HandleFunc("GET /api/v1/community/posts", a.communityPosts)
		mux.HandleFunc("POST /api/v1/community/posts", a.createCommunityPost)
		mux.HandleFunc("GET /api/v1/community/posts/{id}", a.communityPost)
		mux.HandleFunc("GET /api/v1/community/profiles/{id}", a.communityProfile)
		mux.HandleFunc("GET /api/v1/community/profiles/{id}/posts", a.communityProfilePosts)
		mux.HandleFunc("GET /api/v1/me/community/posts", a.ownCommunityPosts)
		mux.HandleFunc("GET /api/v1/me/community/profile", a.ownCommunityProfile)
		mux.HandleFunc("PUT /api/v1/me/community/profile", a.updateCommunityProfile)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { writeError(w, r, 404, "NOT_FOUND", "Route not found") })
	return mux
}

func errorType(value any) string {
	switch value.(type) {
	case error:
		return "operation_error"
	default:
		return "panic"
	}
}
func randomHex(size int) string {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
func writeData(w http.ResponseWriter, data any) { writeJSON(w, 200, map[string]any{"data": data}) }
func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	id, _ := r.Context().Value(requestIDKey{}).(string)
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message, "requestId": id}})
}

// decodeBody caps JSON at 1 MiB and rejects trailing values and unknown fields.
func decodeBody(w http.ResponseWriter, r *http.Request, target any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, r, 400, "BAD_REQUEST", "Expected application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	encoded, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, r, 400, "BAD_REQUEST", "Invalid request body")
		return false
	}
	if err := decodeJSON(encoded, target); err != nil {
		writeError(w, r, 400, "BAD_REQUEST", "Invalid request body")
		return false
	}
	return true
}

// decodeBusinessBody distinguishes transport failures from an endpoint's
// explicit body validation, preserving the legacy client-facing error code.
func decodeBusinessBody(w http.ResponseWriter, r *http.Request, target any, code, message string) bool {
	if r.Body == http.NoBody && r.Header.Get("Content-Type") == "" {
		writeError(w, r, 400, code, message)
		return false
	}
	var raw json.RawMessage
	if !decodeBody(w, r, &raw) {
		return false
	}
	if err := decodeJSON(raw, target); err != nil {
		writeError(w, r, 400, code, message)
		return false
	}
	return true
}

func decodeJSON(encoded []byte, target any) error {
	// Go's decoder matches keys without case sensitivity. The existing strict
	// schemas accept only exact JSON tag spellings, so check the object keys first.
	typ := reflect.TypeOf(target)
	if typ != nil && typ.Kind() == reflect.Pointer && typ.Elem().Kind() == reflect.Struct {
		var fields map[string]json.RawMessage
		if json.Unmarshal(encoded, &fields) != nil || fields == nil {
			return errors.New("expected JSON object")
		}
		allowed := map[string]bool{}
		typ = typ.Elem()
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if name == "" {
				name = field.Name
			}
			if name != "-" {
				allowed[name] = true
			}
		}
		for key := range fields {
			if !allowed[key] {
				return errors.New("unknown JSON field")
			}
		}
	}
	d := json.NewDecoder(bytes.NewReader(encoded))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err == nil {
		var extra any
		if err = d.Decode(&extra); errors.Is(err, io.EOF) {
			return nil
		}
	} else {
		return err
	}
	return errors.New("trailing JSON value")
}

func queryInt(r *http.Request, key string, fallback, min, max int) (int, error) {
	s, ok := r.URL.Query()[key]
	if !ok {
		return fallback, nil
	}
	if len(s) != 1 {
		return 0, errors.New("invalid query")
	}
	n, err := strconv.Atoi(s[0])
	if err != nil || n < min || n > max {
		return 0, errors.New("invalid query")
	}
	return n, nil
}

// Match the legacy UUID schema: RFC versions 1–8 and variant bits, plus the
// explicitly permitted nil/max UUIDs. Shape-only matching silently widened it.
var uuidPattern = regexp.MustCompile(`(?i)^(?:[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

func validUUID(value string) bool { return uuidPattern.MatchString(value) }

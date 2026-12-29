package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDiscussionCursorPreservesMicroseconds(t *testing.T) {
	row := map[string]any{"id": "10000000-0000-4000-8000-000000000001", "created_at": "2026-10-02T08:00:00.123456Z"}
	cursor := discussionEncodeCursor(row)
	position, err := discussionReadCursor(cursor)
	if err != nil || position.Time != "2026-10-02T08:00:00.123456Z" {
		t.Fatalf("lost microseconds: %+v %v", position, err)
	}
	for _, raw := range []string{"invalid", strings.Repeat("a", 513), base64.RawURLEncoding.EncodeToString([]byte(`{"time":"2026-01-01T00:00:00Z","id":"invalid"}`)), base64.RawURLEncoding.EncodeToString([]byte(`{"time":"2026-01-01T00:00:00Z","id":"10000000-0000-4000-8000-000000000001","forged":true}`)), base64.RawURLEncoding.EncodeToString([]byte(`{"time":"2026-01-01T00:00:00Z","id":"10000000-0000-4000-8000-000000000001"} trailing`))} {
		if _, err := discussionReadCursor(raw); err == nil {
			t.Fatalf("accepted malformed cursor %s", raw)
		}
	}
	comment := commentEncodeCursor(row, "created_at")
	value, err := commentReadCursor(comment)
	if err != nil || value.CreatedAt != "2026-10-02T08:00:00.123456Z" {
		t.Fatalf("comment cursor: %+v %v", value, err)
	}
	old, _ := json.Marshal(map[string]string{"createdAt": "2026-10-02T08:00:00.123Z", "id": row["id"].(string)})
	if _, err := commentReadCursor(base64.RawURLEncoding.EncodeToString(old)); err != nil {
		t.Fatalf("old cursor no longer accepted: %v", err)
	}
}

func TestDiscussionTombstoneRedactsTarget(t *testing.T) {
	row := map[string]any{"id": "public-id", "comment_id": "public-root", "user_id": "internal-user", "request_key": "internal-key",
		"target_nickname": "private target", "target_unavailable": true, "reply_to_reply_id": "target-id", "content": "public text",
		"status": "PUBLISHED", "created_at": "2026-10-02T08:00:00.123456Z", "updated_at": "2026-10-02T08:00:00Z"}
	result := discussionMapReply(row, "internal-user")
	if result["replyToLabel"] != "已不可见的回复" || result["isMine"] != true {
		t.Fatalf("incorrect tombstone: %v", result)
	}
	encoded, _ := json.Marshal(result)
	for _, secret := range []string{"internal-user", "internal-key", "private target", "user_id", "request_key"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("leaked %s in %s", secret, encoded)
		}
	}
	if result["createdAt"] != time.Date(2026, 10, 2, 8, 0, 0, 123456000, time.UTC).UnixMilli() {
		t.Fatal("public time must remain epoch milliseconds")
	}
}

func TestDiscussionValidationBeforeDatabase(t *testing.T) {
	app := &App{}
	mux := http.NewServeMux()
	app.registerComments(mux)
	app.registerReplies(mux)
	cases := []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/api/v1/comments/feed?cursor=invalid", "", 400},
		{"GET", "/api/v1/comments/feed?limit=0", "", 400},
		{"GET", "/api/v1/comments/feed?canteenIds=" + strings.Repeat("x", 161), "", 400},
		{"GET", "/api/v1/comments/not-uuid/replies", "", 400},
		{"GET", "/api/v1/comments/10000000-0000-4000-8000-000000000001/replies?cursor=invalid", "", 400},
		{"GET", "/api/v1/me/reply-notifications/unread", "", 200},
		{"POST", "/api/v1/comments/10000000-0000-4000-8000-000000000001/replies", `{"content":" ","requestKey":"10000000-0000-4000-8000-000000000002"}`, 400},
		{"POST", "/api/v1/comments/10000000-0000-4000-8000-000000000001/replies", `{"content":"hello","requestKey":"invalid"}`, 400},
		{"POST", "/api/v1/comments/10000000-0000-4000-8000-000000000001/replies", `{"content":"hello","requestKey":"10000000-0000-4000-8000-000000000002","userId":"forged"}`, 400},
		{"POST", "/api/v1/comments/10000000-0000-4000-8000-000000000001/replies", `{"content":"hello","requestKey":"10000000-0000-4000-8000-000000000002","replyToReplyId":null}`, 400},
		{"POST", "/api/v1/dishes/test/comments", `{"content":" "}`, 400},
		{"POST", "/api/v1/dishes/test/comments", `{"content":"ok","mediaIds":["invalid"]}`, 400},
		{"POST", "/api/v1/dishes/test/comments", `{"content":"ok","ratingSnapshot":5}`, 400},
		{"POST", "/api/v1/dishes/test/comments", `{"content":"ok","mediaIds":null}`, 400},
		{"POST", "/api/v1/dishes/test/comments", `{"content":"` + strings.Repeat("🙂", 501) + `"}`, 400},
		{"POST", "/api/v1/dishes/test/comments", `{"content":"` + strings.Repeat("🙂", 500) + `"}`, 503},
	}
	for _, test := range cases {
		t.Run(test.path+test.body[:min(20, len(test.body))], func(t *testing.T) {
			r := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			if test.body != "" {
				r.Header.Set("Content-Type", "application/json")
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Fatalf("want %d got %d: %s", test.status, w.Code, w.Body.String())
			}
		})
	}
}

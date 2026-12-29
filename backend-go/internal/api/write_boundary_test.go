package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestWriteValidationPreservesBusinessErrorCodesAndUnicodeNames(t *testing.T) {
	pool := integrationDB(t)
	uid, token, _ := coreFixture(t, pool)
	h := coreApp(pool).Handler()
	for _, body := range []string{`{"score":"4"}`, `{"score":4,"extra":true}`, `{"SCORE":4}`, `[]`, `null`, `"value"`, `{"score":null}`} {
		w := coreRequest(h, "PUT", "/api/v1/dishes/test-dish/rating", token, body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"INVALID_SCORE"`) {
			t.Errorf("score validation %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	for _, test := range []struct{ body, token string }{
		{`{"displayName":" "}`, token},
		{`{"displayName":"` + strings.Repeat("x", 21) + `"}`, token},
		{`{"displayName":" "}`, ""},
	} {
		w := coreRequest(h, "PUT", "/api/v1/me/profile", test.token, test.body)
		if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"BAD_REQUEST"`) {
			t.Errorf("profile validation must match schema errors: %d %s", w.Code, w.Body.String())
		}
	}
	for _, count := range []int{11, 20} {
		name := strings.Repeat("🙂", count)
		body, _ := json.Marshal(map[string]string{"displayName": name})
		w := coreRequest(h, "PUT", "/api/v1/me/profile", token, string(body))
		if w.Code != 200 {
			t.Errorf("valid %d-character Unicode name rejected: %d %s", count, w.Code, w.Body.String())
			continue
		}
		var saved string
		if err := pool.QueryRow(context.Background(), `SELECT nickname FROM users WHERE id=$1`, uid).Scan(&saved); err != nil {
			t.Fatal(err)
		}
		if saved != name {
			t.Error("Unicode nickname did not survive storage")
		}
	}
	name := strings.Repeat("🙂", 21)
	body, _ := json.Marshal(map[string]string{"displayName": name})
	if w := coreRequest(h, "PUT", "/api/v1/me/profile", token, string(body)); w.Code != 400 {
		t.Fatal("oversized Unicode nickname accepted")
	}
}

func TestUUIDValidationMatchesLegacyVersionAndVariantRules(t *testing.T) {
	for _, id := range []string{"10000000-0000-4000-0000-000000000001", "10000000-0000-9000-8000-000000000001", "10000000-0000-0000-8000-000000000001"} {
		if validUUID(id) {
			t.Errorf("invalid UUID version/variant accepted: %s", id)
		}
		w := coreRequest(coreApp(nil).Handler(), "GET", "/api/v1/comments/"+id+"/replies", "", "")
		if w.Code != 400 {
			t.Errorf("invalid UUID reached the database instead of schema rejection: %d", w.Code)
		}
	}
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "ffffffff-ffff-ffff-ffff-ffffffffffff", "10000000-0000-4000-8000-000000000001", "10000000-0000-8000-b000-000000000001", "AAAAAAAA-AAAA-4AAA-AAAA-AAAAAAAAAAAA"} {
		if !validUUID(id) {
			t.Errorf("legacy-valid UUID rejected: %s", id)
		}
	}
}

func TestDiscussionCursorQuerySchemaPrecedesAuthentication(t *testing.T) {
	h := coreApp(nil).Handler()
	for _, path := range []string{"/api/v1/me/reply-notifications", "/api/v1/comments/10000000-0000-4000-8000-000000000001/replies"} {
		for _, query := range []string{"?cursor=", "?cursor=" + strings.Repeat("x", 513), "?cursor=first&cursor=second"} {
			w := coreRequest(h, "GET", path+query, "", "")
			if w.Code != 400 || !strings.Contains(w.Body.String(), `"code":"BAD_REQUEST"`) {
				t.Errorf("cursor schema must reject before session/query: %d %s", w.Code, w.Body.String())
			}
		}
	}
}

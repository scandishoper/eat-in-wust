package api

import (
	"context"
	"strings"
	"testing"
)

func TestCommentReportHTTPValidationOwnershipAndIdempotency(t *testing.T) {
	fixture := discussionSetup(t)
	path := "/api/v1/comments/" + fixture.rootID + "/reports"
	for _, body := range []any{map[string]any{}, map[string]any{"reason": "invalid"}, map[string]any{"reason": nil}, map[string]any{"reason": "spam", "description": nil}, map[string]any{"reason": "spam", "extra": true}} {
		status, result := discussionRequest(fixture.handler, "POST", path, "", body)
		if status != 400 || result["error"].(map[string]any)["code"] != "BAD_REQUEST" {
			t.Fatalf("schema rejection precedes auth: %d %v", status, result)
		}
	}
	status, result := discussionRequest(fixture.handler, "POST", path, fixture.tokens[0], map[string]any{"reason": "spam"})
	if status != 403 || result["error"].(map[string]any)["code"] != "CANNOT_REPORT_OWN_COMMENT" {
		t.Fatalf("self report allowed: %d %v", status, result)
	}
	status, result = discussionRequest(fixture.handler, "POST", path, fixture.tokens[1], map[string]any{"reason": "other", "description": strings.Repeat("🙂", 301)})
	if status != 400 || result["error"].(map[string]any)["code"] != "INVALID_REPORT" {
		t.Fatalf("description business bound lost: %d %v", status, result)
	}
	for _, first := range []bool{true, false} {
		status, result = discussionRequest(fixture.handler, "POST", path, fixture.tokens[1], map[string]any{"reason": "other", "description": "  " + strings.Repeat("🙂", 300) + "  "})
		data := discussionData(t, status, result, 200)
		if data["created"] != first || data["alreadyReported"] == first {
			t.Fatalf("incorrect duplicate report behavior: %v", data)
		}
	}
	var count int
	var description, statusDB string
	if err := fixture.pool.QueryRow(context.Background(), `SELECT COUNT(*),MAX(description),MAX(status::text) FROM comment_reports WHERE comment_id=$1`, fixture.rootID).Scan(&count, &description, &statusDB); err != nil {
		t.Fatal(err)
	}
	if count != 1 || description != strings.Repeat("🙂", 300) || statusDB != "PENDING" {
		t.Fatal("report did not preserve one normalized pending row")
	}
	if _, err := fixture.pool.Exec(context.Background(), `UPDATE comments SET status='REJECTED' WHERE id=$1`, fixture.rootID); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(fixture.handler, "POST", path, fixture.tokens[2], map[string]any{"reason": "spam"})
	if status != 404 || result["error"].(map[string]any)["code"] != "COMMENT_NOT_REPORTABLE" {
		t.Fatalf("hidden comment remained reportable: %d %v", status, result)
	}
}

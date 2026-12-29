package api

import (
	"context"
	"net/http/httptest"
	"testing"

	"eatinwust/backend-go/internal/config"
)

func TestReplyGroupHidesRootAndPreservesCursor(t *testing.T) {
	first := map[string]any{
		"id": "b273dc44-2e62-47a9-8629-545ea5b81201", "created_at": "2026-11-30T01:02:03.123456Z",
		"status": "PUBLISHED", "content": "visible",
	}
	group := replyGroupDTO(map[string]any{"id": "root", "status": "DELETED", "content": "private", "child_count": 2},
		[]map[string]any{first, {"content": "next"}}, 1, "")
	if group.Root != nil || len(group.Items) != 1 {
		t.Fatalf("group projection: %v", group)
	}
	cursor, err := discussionReadCursor(group.NextCursor)
	if err != nil || cursor.Time != first["created_at"] || cursor.ID != first["id"] {
		t.Fatalf("lost cursor precision: %+v %v", cursor, err)
	}
}

func TestProductionDiscussionRouteBoundary(t *testing.T) {
	const comment = "/api/v1/comments/7f3fab15-cfda-4f0a-8c93-b15807c96f48"
	const branch = comment + "/reply-groups/7f3fab15-cfda-4f0a-8c93-b15807c96f48?cursor=invalid"
	prod := (&App{schemaLayout: SchemaLayout0026}).Handler()
	legacy := (&App{schemaLayout: SchemaLayout0019}).Handler()
	for _, check := range []struct {
		method, path string
		status       int
	}{
		{"PUT", comment + "/like", 401},
		{"DELETE", comment + "/like", 401},
		{"PUT", "/api/v1/replies/7f3fab15-cfda-4f0a-8c93-b15807c96f48/like", 401},
		{"DELETE", "/api/v1/replies/7f3fab15-cfda-4f0a-8c93-b15807c96f48/like", 401},
		{"POST", "/api/v1/comments/reads", 400},
		{"GET", branch, 400},
	} {
		prodResponse := httptest.NewRecorder()
		prod.ServeHTTP(prodResponse, httptest.NewRequest(check.method, check.path, nil))
		if prodResponse.Code != check.status || prodResponse.Header().Get("Cache-Control") != "private, no-store" {
			t.Errorf("%s %s production response: %d %s", check.method, check.path, prodResponse.Code, prodResponse.Body)
		}
		legacyResponse := httptest.NewRecorder()
		legacy.ServeHTTP(legacyResponse, httptest.NewRequest(check.method, check.path, nil))
		if legacyResponse.Code != 404 {
			t.Errorf("%s %s exposed on 0019: %d", check.method, check.path, legacyResponse.Code)
		}
	}
}

func TestProductionDiscussionEngagementAndGroups(t *testing.T) {
	f := discussionSetupWithDB(t, integrationProductionDB(t))
	ctx := context.Background()
	app := &App{DB: f.pool, schemaLayout: SchemaLayout0026, Config: config.Config{WeChatAppID: "discussion-test", WeChatAppSecret: "test"}}
	api := app.Handler()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	get := func(method, path, token string, body any, want int) map[string]any {
		t.Helper()
		status, result := discussionRequest(api, method, path, token, body)
		return discussionData(t, status, result, want)
	}
	postID, branchID, first, second, third := discussionUUID(), discussionUUID(), discussionUUID(), discussionUUID(), discussionUUID()
	exec(`INSERT INTO comments(id,user_id,content,community_kind) VALUES($1,$2,'哪里有汤？','QUESTION')`, postID, f.users[0])
	exec(`UPDATE comments SET status='PUBLISHED' WHERE id=$1`, postID)
	exec(`INSERT INTO comment_replies(id,comment_id,user_id,request_key,content) VALUES($1,$2,$3,$1,'隐藏的分支')`, branchID, postID, f.users[1])
	exec(`UPDATE comment_replies SET status='PUBLISHED' WHERE id=$1`, branchID)
	for i, child := range []string{first, second, third} {
		exec(`INSERT INTO comment_replies(id,comment_id,user_id,reply_to_reply_id,request_key,content,created_at)
			VALUES($1,$2,$3,$4,$1,'可见回复',timestamp with time zone '2026-11-30T00:00:01Z'+$5::int*interval '1 microsecond')`,
			child, postID, f.users[0], branchID, i)
		exec(`UPDATE comment_replies SET status='PUBLISHED' WHERE id=$1`, child)
	}
	exec(`UPDATE comment_replies SET status='DELETED' WHERE id=$1`, branchID)

	review := "/api/v1/comments/" + f.rootID
	post := "/api/v1/comments/" + postID
	reply := "/api/v1/replies/" + first
	for _, target := range []string{review, reply} {
		for i := 0; i < 2; i++ {
			like := get("PUT", target+"/like", f.tokens[2], nil, 200)
			if like["likeCount"] != float64(1) || like["likedByMe"] != true {
				t.Fatalf("duplicate like response: %v", like)
			}
		}
	}
	for i := 0; i < 2; i++ {
		reads := get("POST", "/api/v1/comments/reads", f.tokens[2], map[string]any{"commentIds": []string{f.rootID, f.rootID, postID}}, 200)
		if reads["accepted"] != true {
			t.Fatal(reads)
		}
	}
	exec(`WITH previous_reads AS (
		INSERT INTO comments(user_id,content,community_kind)
		SELECT $1,'earlier post','QUESTION' FROM generate_series(1,999) RETURNING id
	) INSERT INTO comment_reads(comment_id,viewer_id) SELECT id,$2 FROM previous_reads`, f.users[0], f.users[1])
	get("POST", "/api/v1/comments/reads", f.tokens[1], map[string]any{"commentIds": []string{f.rootID, postID}}, 200)
	var readCount int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM comment_reads WHERE viewer_id=$1
		AND read_day=(now() AT TIME ZONE 'Asia/Shanghai')::date`, f.users[1]).Scan(&readCount); err != nil || readCount != 1000 {
		t.Fatalf("daily read cap: count=%d err=%v", readCount, err)
	}
	exec(`DELETE FROM comment_reads WHERE viewer_id=$1 AND comment_id=ANY($2::uuid[])`, f.users[1], []string{f.rootID, postID})
	for _, endpoint := range []string{"/api/v1/comments/feed", "/api/v1/dishes/discussion-dish/comments", "/api/v1/stalls/discussion-stall/comments", "/api/v1/me/comments"} {
		viewer := f.tokens[2]
		if endpoint == "/api/v1/me/comments" {
			viewer = f.tokens[0]
		}
		items := get("GET", endpoint, viewer, nil, 200)["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("legacy reviews at %s: %v", endpoint, items)
		}
		item := items[0].(map[string]any)
		if item["id"] != f.rootID || item["kind"] != "REVIEW" ||
			item["likeCount"] != float64(1) || item["likedByMe"] != (viewer == f.tokens[2]) {
			t.Fatalf("legacy review DTO at %s: %v", endpoint, item)
		}
		if endpoint == "/api/v1/me/comments" {
			if item["readCount"] != float64(1) || item["authorProfileId"] != "" {
				t.Fatalf("own review: %v", item)
			}
		} else if item["authorProfileId"] == "" {
			t.Fatalf("missing public profile ID: %v", item)
		}
	}

	thread := get("GET", post+"/replies?grouped=1&focusId="+first, f.tokens[2], nil, 200)
	comment := thread["comment"].(map[string]any)
	if comment["kind"] != "QUESTION" || comment["dishId"] != "" || comment["locationText"] != "" {
		t.Fatalf("nullable thread location: %v", comment)
	}
	group := thread["groups"].([]any)[0].(map[string]any)
	items := group["items"].([]any)
	item := items[0].(map[string]any)
	if group["root"] != nil || len(items) != 2 || group["replyCount"] != float64(3) ||
		item["id"] != first || item["branchRootId"] != branchID || item["isRootAuthor"] != true ||
		item["likedByMe"] != true || item["targetUnavailable"] != true {
		t.Fatalf("group: %v", group)
	}
	if thread["focusedReply"].(map[string]any)["id"] != first {
		t.Fatalf("focused reply: %v", thread)
	}
	page := get("GET", post+"/reply-groups/"+branchID+"?cursor="+group["nextCursor"].(string), f.tokens[2], nil, 200)
	children := page["items"].([]any)
	if page["root"] != nil || len(children) != 1 || children[0].(map[string]any)["id"] != third {
		t.Fatalf("branch page: %v", page)
	}
	for _, target := range []string{review, reply} {
		like := get("DELETE", target+"/like", f.tokens[2], nil, 200)
		if like["likeCount"] != float64(0) || like["likedByMe"] != false {
			t.Fatalf("unlike: %v", like)
		}
	}
	notifications := get("GET", "/api/v1/me/reply-notifications", f.tokens[1], nil, 200)["items"].([]any)
	if len(notifications) != 3 {
		t.Fatalf("community notifications: %v", notifications)
	}
	for _, raw := range notifications {
		n := raw.(map[string]any)
		if n["commentId"] != postID || n["dishName"] != nil || n["stallName"] != nil {
			t.Fatalf("nullable notification location: %v", n)
		}
	}
	exec(`UPDATE comments SET status='DELETED' WHERE id=$1`, postID)
	status, data := discussionRequest(api, "GET", post+"/reply-groups/"+branchID, "", nil)
	if status != 404 || data["error"].(map[string]any)["code"] != "REPLY_GROUP_UNAVAILABLE" {
		t.Fatalf("hidden group: %d %v", status, data)
	}
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"eatinwust/backend-go/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

type discussionFixture struct {
	pool           *pgxpool.Pool
	handler        http.Handler
	users          [3]string
	tokens         [3]string
	dishID, rootID string
}

func discussionUUID() string {
	s := randomHex(16)
	return s[:8] + "-" + s[8:12] + "-4" + s[13:16] + "-8" + s[17:20] + "-" + s[20:]
}

func discussionSetup(t *testing.T) *discussionFixture {
	t.Helper()
	return discussionSetupWithDB(t, integrationDB(t))
}

func discussionSetupWithDB(t *testing.T, pool *pgxpool.Pool) *discussionFixture {
	t.Helper()
	f := &discussionFixture{pool: pool, dishID: discussionUUID(), rootID: discussionUUID()}
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	canteen, floor, stall := discussionUUID(), discussionUUID(), discussionUUID()
	exec(`INSERT INTO canteens(id,external_id,name,short_name) VALUES($1,'discussion-canteen','测试食堂','测试')`, canteen)
	exec(`INSERT INTO floors(id,external_id,canteen_id,name,level) VALUES($1,'discussion-floor',$2,'一楼',1)`, floor, canteen)
	exec(`INSERT INTO stalls(id,external_id,floor_id,name) VALUES($1,'discussion-stall',$2,'测试窗口')`, stall, floor)
	exec(`INSERT INTO dishes(id,external_id,stall_id,name,price) VALUES($1,'discussion-dish',$2,'测试面',12)`, f.dishID, stall)
	for i := range f.users {
		f.users[i], f.tokens[i] = discussionUUID(), randomHex(32)
		exec(`INSERT INTO users(id,nickname) VALUES($1,$2)`, f.users[i], fmt.Sprintf("同学%d", i))
		exec(`INSERT INTO user_sessions(user_id,token_digest,expires_at) VALUES($1,$2,NOW()+INTERVAL '1 day')`, f.users[i], tokenDigest(f.tokens[i]))
	}
	exec(`INSERT INTO comments(id,user_id,dish_id,content,rating_snapshot) VALUES($1,$2,$3,'原评论',4.5)`, f.rootID, f.users[0], f.dishID)
	exec(`UPDATE comments SET status='PUBLISHED' WHERE id=$1`, f.rootID)
	app := &App{DB: pool, Config: config.Config{WeChatAppID: "discussion-test", WeChatAppSecret: "test", PublicRoot: "../../public", MediaStorageRoot: t.TempDir()}}
	f.handler = app.Handler()
	return f
}

func discussionRequest(handler http.Handler, method, path, token string, body any) (int, map[string]any) {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	var result map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	return w.Code, result
}

func discussionData(t *testing.T, status int, result map[string]any, want int) map[string]any {
	t.Helper()
	if status != want {
		t.Fatalf("want HTTP %d got %d: %v", want, status, result)
	}
	data, ok := result["data"].(map[string]any)
	if !ok {
		t.Fatalf("missing data: %v", result)
	}
	return data
}

func TestDiscussionPostgresLifecycle(t *testing.T) {
	f := discussionSetup(t)
	ctx := context.Background()
	base := "/api/v1/comments/" + f.rootID + "/replies"
	body := map[string]any{"content": " 汤好喝吗？ ", "requestKey": discussionUUID()}
	status, result := discussionRequest(f.handler, "POST", base, "", body)
	if status != 401 {
		t.Fatalf("anonymous write: %d %v", status, result)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET status='MUTED' WHERE id=$1`, f.users[1]); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "POST", base, f.tokens[1], body)
	if status != 403 {
		t.Fatalf("muted write: %d %v", status, result)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET status='ACTIVE' WHERE id=$1`, f.users[1]); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "POST", base, f.tokens[1], body)
	first := discussionData(t, status, result, 201)["id"].(string)
	status, result = discussionRequest(f.handler, "POST", base, f.tokens[1], body)
	data := discussionData(t, status, result, 200)
	if data["id"] != first || data["replayed"] != true {
		t.Fatalf("incorrect replay: %v", data)
	}
	body["content"] = "不同内容"
	status, result = discussionRequest(f.handler, "POST", base, f.tokens[1], body)
	if status != 409 {
		t.Fatalf("conflicting payload: %d %v", status, result)
	}
	var jobs int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM reply_moderation_jobs WHERE reply_id=$1`, first).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("duplicate jobs: %d %v", jobs, err)
	}
	status, result = discussionRequest(f.handler, "GET", base, "", nil)
	data = discussionData(t, status, result, 200)
	if len(data["items"].([]any)) != 0 || len(data["ownReplies"].([]any)) != 0 {
		t.Fatalf("leaked pending reply: %v", data)
	}
	status, result = discussionRequest(f.handler, "GET", base, f.tokens[1], nil)
	data = discussionData(t, status, result, 200)
	if len(data["ownReplies"].([]any)) != 1 {
		t.Fatalf("own pending missing: %v", data)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE comment_replies SET status='PUBLISHED' WHERE id=$1`, first); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "GET", "/api/v1/me/reply-notifications/unread", f.tokens[0], nil)
	if discussionData(t, status, result, 200)["count"] != float64(1) {
		t.Fatal("publish did not notify root author")
	}
	status, result = discussionRequest(f.handler, "POST", base, f.tokens[2], map[string]any{"content": "味道不错", "requestKey": discussionUUID(), "replyToReplyId": first})
	second := discussionData(t, status, result, 201)["id"].(string)
	if _, err := f.pool.Exec(ctx, `UPDATE comment_replies SET status='PUBLISHED' WHERE id=$1`, second); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "POST", "/api/v1/replies/"+first+"/reports", f.tokens[1], map[string]any{"reason": "spam"})
	if status != 403 {
		t.Fatalf("self report: %d %v", status, result)
	}
	status, result = discussionRequest(f.handler, "POST", "/api/v1/replies/"+first+"/reports", f.tokens[2], map[string]any{"reason": "spam"})
	if discussionData(t, status, result, 200)["created"] != true {
		t.Fatal("report not created")
	}
	status, result = discussionRequest(f.handler, "POST", "/api/v1/replies/"+first+"/reports", f.tokens[2], map[string]any{"reason": "spam"})
	if discussionData(t, status, result, 200)["alreadyReported"] != true {
		t.Fatal("report not deduplicated")
	}
	status, result = discussionRequest(f.handler, "DELETE", "/api/v1/replies/"+first, f.tokens[2], nil)
	if status != 404 {
		t.Fatalf("cross-owner delete: %d %v", status, result)
	}
	status, result = discussionRequest(f.handler, "DELETE", "/api/v1/replies/"+first, f.tokens[1], nil)
	discussionData(t, status, result, 200)
	status, result = discussionRequest(f.handler, "GET", base, "", nil)
	data = discussionData(t, status, result, 200)
	items := data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["targetUnavailable"] != true {
		t.Fatalf("missing target tombstone: %v", data)
	}
	root := data["comment"].(map[string]any)
	if root["replyCount"] != float64(1) {
		t.Fatalf("wrong reply summary: %v", root)
	}
	encoded, _ := json.Marshal(data)
	for _, forbidden := range []string{"user_id", "request_key", f.users[0], f.tokens[1]} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("public identity leak: %s", forbidden)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE comments SET status='DELETED' WHERE id=$1`, f.rootID); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "GET", base, "", nil)
	if status != 404 {
		t.Fatalf("hidden root visible: %d %v", status, result)
	}
	for _, token := range f.tokens {
		status, result = discussionRequest(f.handler, "GET", "/api/v1/me/reply-notifications/unread", token, nil)
		if discussionData(t, status, result, 200)["count"] != float64(0) {
			t.Fatal("hidden root notifications visible")
		}
	}
}

func TestDiscussionPostgresConcurrentReplay(t *testing.T) {
	f := discussionSetup(t)
	body := map[string]any{"content": "并发重试", "requestKey": discussionUUID()}
	const count = 8
	statuses := make(chan int, count)
	ids := make(chan string, count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, result := discussionRequest(f.handler, "POST", "/api/v1/comments/"+f.rootID+"/replies", f.tokens[1], body)
			statuses <- status
			if data, ok := result["data"].(map[string]any); ok {
				ids <- discussionString(data["id"])
			}
		}()
	}
	wg.Wait()
	close(statuses)
	close(ids)
	created := 0
	for status := range statuses {
		if status == 201 {
			created++
		} else if status != 200 {
			t.Fatalf("concurrent replay got HTTP %d", status)
		}
	}
	if created != 1 {
		t.Fatalf("want one creation got %d", created)
	}
	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if first != id {
			t.Fatalf("concurrent request created another reply %s", id)
		}
	}
}

func TestDiscussionPostgresMicrosecondPagination(t *testing.T) {
	f := discussionSetup(t)
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		_, err := f.pool.Exec(ctx, `INSERT INTO comment_replies(comment_id,user_id,request_key,content,created_at)
 VALUES($1,$2,$3,$4,$5)`, f.rootID, f.users[1], discussionUUID(), fmt.Sprintf("回复%d", i), fmt.Sprintf("2026-10-02T08:00:00.12345%dZ", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE comment_replies SET status='PUBLISHED' WHERE comment_id=$1`, f.rootID); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/comments/" + f.rootID + "/replies?limit=1"
	seen := map[string]bool{}
	for page := 0; page < 3; page++ {
		status, result := discussionRequest(f.handler, "GET", path, "", nil)
		data := discussionData(t, status, result, 200)
		items := data["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("missing page %d: %v", page, data)
		}
		id := items[0].(map[string]any)["id"].(string)
		if seen[id] {
			t.Fatalf("duplicate item %s", id)
		}
		seen[id] = true
		cursor, _ := data["nextCursor"].(string)
		if page < 2 {
			position, err := discussionReadCursor(cursor)
			if err != nil || !strings.Contains(position.Time, ".12345") {
				t.Fatalf("lost SQL microseconds: %s %v", cursor, err)
			}
			path = "/api/v1/comments/" + f.rootID + "/replies?limit=1&cursor=" + cursor
		} else if cursor != "" {
			t.Fatalf("unexpected extra cursor %s", cursor)
		}
	}
}

func TestCommentsPostgresRatingAndModeration(t *testing.T) {
	f := discussionSetup(t)
	ctx := context.Background()
	path := "/api/v1/dishes/discussion-dish/comments"
	body := map[string]any{"content": "新评价"}
	status, result := discussionRequest(f.handler, "POST", path, f.tokens[1], body)
	if status != 409 {
		t.Fatalf("rating required: %d %v", status, result)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO ratings(user_id,dish_id,score) VALUES($1,$2,4.5)`, f.users[1], f.dishID); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "POST", path, f.tokens[1], body)
	data := discussionData(t, status, result, 201)
	id := data["id"].(string)
	if data["ratingSnapshot"] != 4.5 || data["status"] != "pending" {
		t.Fatalf("wrong pending comment: %v", data)
	}
	var jobs int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM comment_moderation_jobs WHERE comment_id=$1`, id).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("missing atomic moderation job: %d %v", jobs, err)
	}
	status, result = discussionRequest(f.handler, "GET", path, "", nil)
	for _, item := range discussionData(t, status, result, 200)["items"].([]any) {
		if item.(map[string]any)["id"] == id {
			t.Fatal("pending comment publicly exposed")
		}
	}
	if _, err := f.pool.Exec(ctx, `UPDATE comments SET status='PUBLISHED' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "GET", "/api/v1/comments/feed?canteenIds=discussion-canteen", f.tokens[1], nil)
	found := false
	for _, item := range discussionData(t, status, result, 200)["items"].([]any) {
		if item.(map[string]any)["id"] == id {
			found = true
			if item.(map[string]any)["isMine"] != true {
				t.Fatal("ownership missing")
			}
		}
	}
	if !found {
		t.Fatal("published comment missing from feed")
	}
	status, result = discussionRequest(f.handler, "DELETE", "/api/v1/comments/"+id, f.tokens[2], nil)
	if status != 404 {
		t.Fatalf("cross-user delete %d %v", status, result)
	}
	status, result = discussionRequest(f.handler, "DELETE", "/api/v1/comments/"+id, f.tokens[1], nil)
	discussionData(t, status, result, 200)
	var score float64
	if err := f.pool.QueryRow(ctx, `SELECT score::float8 FROM ratings WHERE user_id=$1 AND dish_id=$2`, f.users[1], f.dishID).Scan(&score); err != nil || score != 4.5 {
		t.Fatalf("delete altered rating: %f %v", score, err)
	}
}

func TestDiscussionPostgresUnapprovedMediaHidesWholeThread(t *testing.T) {
	f := discussionSetup(t)
	ctx := context.Background()
	mediaID := discussionUUID()
	if _, err := f.pool.Exec(ctx, `INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,mime_type,size_bytes,purpose,status)
 VALUES($1,$2,'local','media',$3,'image/webp',100,'COMMENT','APPROVED')`, mediaID, f.users[0], "comments/"+mediaID+".webp"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,0)`, f.rootID, mediaID); err != nil {
		t.Fatal(err)
	}
	replyID := discussionUUID()
	if _, err := f.pool.Exec(ctx, `INSERT INTO comment_replies(id,comment_id,user_id,request_key,content) VALUES($1,$2,$3,$4,'公开回复')`, replyID, f.rootID, f.users[1], discussionUUID()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE comment_replies SET status='PUBLISHED' WHERE id=$1`, replyID); err != nil {
		t.Fatal(err)
	}
	status, result := discussionRequest(f.handler, "GET", "/api/v1/comments/"+f.rootID+"/replies", "", nil)
	data := discussionData(t, status, result, 200)
	if len(data["comment"].(map[string]any)["images"].([]any)) != 1 {
		t.Fatal("approved image missing")
	}
	if _, err := f.pool.Exec(ctx, `UPDATE media_assets SET status='REJECTED' WHERE id=$1`, mediaID); err != nil {
		t.Fatal(err)
	}
	status, result = discussionRequest(f.handler, "GET", "/api/v1/comments/"+f.rootID+"/replies", f.tokens[0], nil)
	if status != 404 {
		t.Fatalf("thread exposed rejected media root: %d %v", status, result)
	}
	status, result = discussionRequest(f.handler, "GET", "/api/v1/comments/feed", "", nil)
	if len(discussionData(t, status, result, 200)["items"].([]any)) != 0 {
		t.Fatal("rejected media comment leaked into feed")
	}
	status, result = discussionRequest(f.handler, "GET", "/api/v1/me/reply-notifications/unread", f.tokens[0], nil)
	if discussionData(t, status, result, 200)["count"] != float64(0) {
		t.Fatal("hidden-media root notification leaked")
	}
	status, result = discussionRequest(f.handler, "POST", "/api/v1/comments/"+f.rootID+"/replies", f.tokens[2], map[string]any{"content": "无法回复", "requestKey": discussionUUID()})
	if status != 404 {
		t.Fatalf("accepted reply on hidden-media root: %d %v", status, result)
	}
}

func TestCommentsPostgresMediaOwnershipAndSingleAttachment(t *testing.T) {
	f := discussionSetup(t)
	ctx := context.Background()
	mediaID := discussionUUID()
	if _, err := f.pool.Exec(ctx, `INSERT INTO ratings(user_id,dish_id,score) VALUES($1,$3,4.5),($2,$3,4)`, f.users[1], f.users[2], f.dishID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,mime_type,size_bytes,purpose,status)
 VALUES($1,$2,'local','media',$3,'image/webp',100,'COMMENT','PENDING_REVIEW')`, mediaID, f.users[1], "comments/"+mediaID+".webp"); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"content": "", "mediaIds": []string{mediaID}}
	path := "/api/v1/dishes/discussion-dish/comments"
	status, result := discussionRequest(f.handler, "POST", path, f.tokens[2], body)
	if status != 409 {
		t.Fatalf("foreign media accepted: %d %v", status, result)
	}
	status, result = discussionRequest(f.handler, "POST", path, f.tokens[1], body)
	discussionData(t, status, result, 201)
	status, result = discussionRequest(f.handler, "POST", path, f.tokens[1], body)
	if status != 409 {
		t.Fatalf("reused media accepted: %d %v", status, result)
	}
	var count int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM comment_media WHERE media_id=$1`, mediaID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("want one media attachment got %d: %v", count, err)
	}
}

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

const notificationListPath = "/api/v1/me/reply-notifications"

// The HTTP API creates pending replies; publishing stays with the existing
// database/Directus moderation boundary and its notification trigger.
func notificationPublish(t *testing.T, f *discussionFixture, rootID string, author int, content string, target string) (string, string) {
	t.Helper()
	body := map[string]any{"content": content, "requestKey": discussionUUID()}
	if target != "" {
		body["replyToReplyId"] = target
	}
	status, response := discussionRequest(f.handler, "POST", "/api/v1/comments/"+rootID+"/replies", f.tokens[author], body)
	data := discussionData(t, status, response, 201)
	if data["status"] != "pending" {
		t.Fatalf("reply must start pending: %v", data)
	}
	replyID := data["id"].(string)
	ctx := context.Background()
	var count int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM reply_notifications WHERE reply_id=$1`, replyID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("pending reply unexpectedly notified: count=%d error=%v", count, err)
	}
	// Advance this fixture's rate-limit clock without waiting ten wall seconds.
	if _, err := f.pool.Exec(ctx, `UPDATE comment_replies SET created_at=NOW()-INTERVAL '20 seconds' WHERE id=$1`, replyID); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := f.pool.Exec(ctx, `UPDATE comment_replies SET status='PUBLISHED' WHERE id=$1`, replyID); err != nil {
			t.Fatal(err)
		}
	}
	var notificationID string
	if err := f.pool.QueryRow(ctx, `SELECT id::text FROM reply_notifications WHERE reply_id=$1`, replyID).Scan(&notificationID); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM reply_notifications WHERE reply_id=$1`, replyID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("publication replay duplicated notifications: count=%d error=%v", count, err)
	}
	return replyID, notificationID
}

func notificationGet(t *testing.T, f *discussionFixture, token, suffix string) map[string]any {
	t.Helper()
	status, response := discussionRequest(f.handler, "GET", notificationListPath+suffix, token, nil)
	return discussionData(t, status, response, 200)
}

func notificationUnread(t *testing.T, f *discussionFixture, token string) float64 {
	t.Helper()
	status, response := discussionRequest(f.handler, "GET", notificationListPath+"/unread", token, nil)
	return discussionData(t, status, response, 200)["count"].(float64)
}

func notificationRequireError(t *testing.T, status int, response map[string]any, wantStatus int, wantCode string) {
	t.Helper()
	if status != wantStatus {
		t.Fatalf("want HTTP %d got %d: %v", wantStatus, status, response)
	}
	problem, ok := response["error"].(map[string]any)
	if !ok || problem["code"] != wantCode {
		t.Fatalf("want %s got %v", wantCode, response)
	}
}

func TestNotificationHTTPListMicrosecondsOwnershipAndReadReplay(t *testing.T) {
	f := discussionSetup(t)
	ctx := context.Background()
	type expectedNotification struct {
		id, replyID, content, timestamp string
		author                          int
	}
	entries := make([]expectedNotification, 0, 3)
	for i := 1; i <= 3; i++ {
		author := 1 + (i % 2)
		content := fmt.Sprintf("公开通知内容%d", i)
		replyID, id := notificationPublish(t, f, f.rootID, author, content, "")
		stamp := fmt.Sprintf("2026-10-02T08:00:00.12345%dZ", i)
		if _, err := f.pool.Exec(ctx, `UPDATE reply_notifications SET created_at=$2::timestamptz WHERE id=$1`, id, stamp); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, expectedNotification{id, replyID, content, stamp, author})
	}
	// A targeted reply notifies the reply author rather than the root author.
	_, otherID := notificationPublish(t, f, f.rootID, 1, "通知被回复者", entries[0].replyID)
	if notificationUnread(t, f, f.tokens[0]) != 3 || notificationUnread(t, f, f.tokens[2]) != 1 {
		t.Fatal("notification trigger selected the wrong recipient")
	}
	seen := map[string]bool{}
	suffix := "?limit=1"
	for page := 0; page < 3; page++ {
		data := notificationGet(t, f, f.tokens[0], suffix)
		items := data["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("page %d must contain one item: %v", page, data)
		}
		item := items[0].(map[string]any)
		expected := entries[2-page]
		timestamp, err := time.Parse(time.RFC3339Nano, expected.timestamp)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"id": expected.id, "replyId": expected.replyID, "commentId": f.rootID, "content": expected.content,
			"authorLabel": fmt.Sprintf("同学%d", expected.author), "dishName": "测试面", "stallName": "测试窗口", "unread": true, "createdAt": float64(timestamp.UnixMilli())}
		if !reflect.DeepEqual(item, want) {
			t.Fatalf("notification DTO mismatch:\nwant %v\ngot %v", want, item)
		}
		if seen[expected.id] {
			t.Fatalf("duplicate notification %s", expected.id)
		}
		seen[expected.id] = true
		cursor, _ := data["nextCursor"].(string)
		if page < 2 {
			position, err := discussionReadCursor(cursor)
			if err != nil || position.Time != expected.timestamp || position.ID != expected.id {
				t.Fatalf("notification cursor lost microseconds: %+v %v", position, err)
			}
			suffix = "?limit=1&cursor=" + cursor
		} else if cursor != "" {
			t.Fatalf("last page must omit its cursor: %v", data)
		}
		encoded, _ := json.Marshal(data)
		for _, secret := range []string{f.users[0], f.tokens[0], "recipient_user_id", "user_id", "request_key"} {
			if strings.Contains(string(encoded), secret) {
				t.Fatalf("notification leaks internal identity %s", secret)
			}
		}
	}
	status, response := discussionRequest(f.handler, "PUT", notificationListPath+"/"+otherID+"/read", f.tokens[0], nil)
	notificationRequireError(t, status, response, 404, "NOTIFICATION_NOT_FOUND")
	if notificationUnread(t, f, f.tokens[2]) != 1 {
		t.Fatal("foreign mark-read changed another recipient's unread count")
	}
	path := notificationListPath + "/" + entries[0].id + "/read"
	var readAt time.Time
	for repetition := 0; repetition < 2; repetition++ {
		status, response = discussionRequest(f.handler, "PUT", path, f.tokens[0], nil)
		if discussionData(t, status, response, 200)["read"] != true {
			t.Fatal("single mark-read did not return read:true")
		}
		var stored time.Time
		if err := f.pool.QueryRow(ctx, `SELECT read_at FROM reply_notifications WHERE id=$1`, entries[0].id).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		if repetition == 0 {
			readAt = stored
		} else if !stored.Equal(readAt) {
			t.Fatal("repeated mark-read changed the original read timestamp")
		}
	}
	if notificationUnread(t, f, f.tokens[0]) != 2 {
		t.Fatal("single mark-read did not reduce unread count")
	}
	items := notificationGet(t, f, f.tokens[0], "")["items"].([]any)
	if len(items) != 3 || items[2].(map[string]any)["unread"] != false {
		t.Fatal("read notifications should remain listed with unread:false")
	}
	for repetition := 0; repetition < 2; repetition++ {
		status, response = discussionRequest(f.handler, "PUT", notificationListPath+"/read-all", f.tokens[0], nil)
		if discussionData(t, status, response, 200)["read"] != true || notificationUnread(t, f, f.tokens[0]) != 0 {
			t.Fatal("mark-all-read must be idempotent")
		}
	}
	if notificationUnread(t, f, f.tokens[2]) != 1 {
		t.Fatal("mark-all-read touched another recipient")
	}
}

func TestNotificationHTTPAuthenticationAndMutedReadSemantics(t *testing.T) {
	f := discussionSetup(t)
	_, id := notificationPublish(t, f, f.rootID, 1, "账号状态读取边界", "")
	for _, token := range []string{"", strings.Repeat("invalid-session-", 3)} {
		for _, test := range []struct{ method, suffix string }{{"GET", ""}, {"PUT", "/" + id + "/read"}, {"PUT", "/read-all"}} {
			status, response := discussionRequest(f.handler, test.method, notificationListPath+test.suffix, token, nil)
			notificationRequireError(t, status, response, 401, "AUTH_REQUIRED")
		}
		if notificationUnread(t, f, token) != 0 {
			t.Fatal("anonymous/invalid session unread should be zero")
		}
	}
	// Legacy notifications deliberately allow existing MUTED sessions to read
	// and mark their inbox; only participation writes require ACTIVE status.
	if _, err := f.pool.Exec(context.Background(), `UPDATE users SET status='MUTED' WHERE id=$1`, f.users[0]); err != nil {
		t.Fatal(err)
	}
	if len(notificationGet(t, f, f.tokens[0], "")["items"].([]any)) != 1 || notificationUnread(t, f, f.tokens[0]) != 1 {
		t.Fatal("MUTED recipient lost read access")
	}
	status, response := discussionRequest(f.handler, "PUT", notificationListPath+"/"+id+"/read", f.tokens[0], nil)
	discussionData(t, status, response, 200)
	status, response = discussionRequest(f.handler, "PUT", notificationListPath+"/read-all", f.tokens[0], nil)
	discussionData(t, status, response, 200)
	if notificationUnread(t, f, f.tokens[0]) != 0 {
		t.Fatal("MUTED recipient could not mark notifications read")
	}
	status, response = discussionRequest(f.handler, "GET", notificationListPath+"?cursor=invalid", f.tokens[0], nil)
	notificationRequireError(t, status, response, 400, "INVALID_CURSOR")
	t.Run("authenticate_before_parsing_cursor_like_Fastify", func(t *testing.T) {
		status, response := discussionRequest(f.handler, "GET", notificationListPath+"?cursor=invalid", "", nil)
		notificationRequireError(t, status, response, 401, "AUTH_REQUIRED")
	})
}

func TestNotificationHTTPHiddenRootAndMediaVisibility(t *testing.T) {
	for _, boundary := range []string{"deleted_root", "rejected_root", "rejected_media", "deleted_media", "rejected_reply"} {
		t.Run(boundary, func(t *testing.T) {
			f := discussionSetup(t)
			ctx := context.Background()
			visibleRoot := discussionUUID()
			if _, err := f.pool.Exec(ctx, `INSERT INTO comments(id,user_id,dish_id,content,rating_snapshot) VALUES($1,$2,$3,'另一条公开评论',4)`, visibleRoot, f.users[0], f.dishID); err != nil {
				t.Fatal(err)
			}
			if _, err := f.pool.Exec(ctx, `UPDATE comments SET status='PUBLISHED' WHERE id=$1`, visibleRoot); err != nil {
				t.Fatal(err)
			}
			hiddenReply, hiddenID := notificationPublish(t, f, f.rootID, 1, "随后不可见的通知", "")
			_, visibleID := notificationPublish(t, f, visibleRoot, 2, "持续公开的通知", "")
			if len(notificationGet(t, f, f.tokens[0], "")["items"].([]any)) != 2 || notificationUnread(t, f, f.tokens[0]) != 2 {
				t.Fatal("expected two visible unread notifications before hiding")
			}
			switch boundary {
			case "deleted_root", "rejected_root":
				state := "DELETED"
				if boundary == "rejected_root" {
					state = "REJECTED"
				}
				if _, err := f.pool.Exec(ctx, `UPDATE comments SET status=$2 WHERE id=$1`, f.rootID, state); err != nil {
					t.Fatal(err)
				}
			case "rejected_reply":
				if _, err := f.pool.Exec(ctx, `UPDATE comment_replies SET status='REJECTED' WHERE id=$1`, hiddenReply); err != nil {
					t.Fatal(err)
				}
			default:
				mediaID := discussionUUID()
				if _, err := f.pool.Exec(ctx, `INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,mime_type,size_bytes,purpose,status)
 VALUES($1,$2,'local','media',$3,'image/webp',100,'COMMENT','APPROVED')`, mediaID, f.users[0], "notification-fixture/"+mediaID+".webp"); err != nil {
					t.Fatal(err)
				}
				if _, err := f.pool.Exec(ctx, `INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,0)`, f.rootID, mediaID); err != nil {
					t.Fatal(err)
				}
				if boundary == "rejected_media" {
					if _, err := f.pool.Exec(ctx, `UPDATE media_assets SET status='REJECTED' WHERE id=$1`, mediaID); err != nil {
						t.Fatal(err)
					}
				} else if _, err := f.pool.Exec(ctx, `UPDATE media_assets SET deleted_at=NOW() WHERE id=$1`, mediaID); err != nil {
					t.Fatal(err)
				}
			}
			items := notificationGet(t, f, f.tokens[0], "?limit=1")["items"].([]any)
			if len(items) != 1 || items[0].(map[string]any)["id"] != visibleID || notificationUnread(t, f, f.tokens[0]) != 1 {
				t.Fatalf("%s: notification list/unread did not apply the same visibility boundary: %v", boundary, items)
			}
			var hiddenStillStored bool
			if err := f.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reply_notifications WHERE id=$1 AND read_at IS NULL)`, hiddenID).Scan(&hiddenStillStored); err != nil || !hiddenStillStored {
				t.Fatalf("visibility must not destroy or mark hidden notifications read: exists=%v error=%v", hiddenStillStored, err)
			}
		})
	}
}

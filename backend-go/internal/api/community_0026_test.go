package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommunityRequestHashMatchesProduction(t *testing.T) {
	const payload = `{"publishToProfile":true,"foodName":"  ","requestKey":"53a330de-d62c-4ed7-9cee-b9f4d06e35d1","content":" 问 <面>\u2028 & \\u2029 ","kind":"QUESTION"}`
	var body communityPostBody
	if err := decodeJSON([]byte(payload), &body); err != nil || !body.normalize() {
		t.Fatalf("valid community request rejected: %v", err)
	}
	if got := body.requestHash(); got != "1e95157d595c78b29fdedbf3c35d9a760668d09324938bf7531704b6b633ff9e" {
		t.Fatalf("request hash differs from production: %s", got)
	}
}

func TestProductionCommunityRoutes(t *testing.T) {
	ctx := context.Background()
	pool := integrationProductionDB(t)
	f := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	if err := app.DetectSchemaLayout(ctx); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	call := func(method, path, token, body string, status int) map[string]any {
		t.Helper()
		reply := coreRequest(h, method, "/api/v1"+path, token, body)
		if reply.Code != status || reply.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s returned %d %q: %s", method, path, reply.Code, reply.Header().Get("Cache-Control"), reply.Body)
		}
		var response struct{ Data map[string]any }
		if err := json.Unmarshal(reply.Body.Bytes(), &response); err != nil {
			t.Fatalf("invalid JSON response: %v", err)
		}
		return response.Data
	}
	expectItems := func(path, token string, count int) map[string]any {
		t.Helper()
		data := call("GET", path, token, "", 200)
		items, ok := data["items"].([]any)
		if !ok || len(items) != count {
			t.Fatalf("%s returned unexpected items: %v", path, data)
		}
		if count == 0 {
			return nil
		}
		return items[0].(map[string]any)
	}

	call("GET", "/me/community/posts", "", "", 401)
	profile := call("GET", "/me/community/profile", f.Token, "", 200)
	profilePath := "/community/profiles/" + profile["id"].(string)
	if profile["opened"] != false || profile["includeHistory"] != false ||
		call("GET", profilePath, "", "", 200)["opened"] != false {
		t.Fatalf("initial profile state: %v", profile)
	}

	key := mediaNewID()
	post := fmt.Sprintf(`{"kind":"QUESTION","content":"  窗口在哪里？  ","requestKey":%q,"publishToProfile":true}`, key)
	call("POST", "/community/posts", f.Token, post[:len(post)-1]+`,"unknown":true}`, 400)
	created := call("POST", "/community/posts", f.Token, post, 201)
	if created["status"] != "PENDING_REVIEW" || created["replayed"] != false {
		t.Fatalf("unexpected creation response: %v", created)
	}
	if replay := call("POST", "/community/posts", f.Token, post, 200); replay["replayed"] != true || replay["id"] != created["id"] {
		t.Fatalf("unexpected replay response: %v", replay)
	}
	call("POST", "/community/posts", f.Token, fmt.Sprintf(`{"kind":"QUESTION","content":"改过的问题","requestKey":%q,"publishToProfile":true}`, key), 409)
	call("POST", "/community/posts", f.Token, fmt.Sprintf(`{"kind":"QUESTION","content":"另一个问题","requestKey":%q,"publishToProfile":true}`, mediaNewID()), 429)
	id := created["id"].(string)
	path := "/community/posts/" + id
	call("GET", path, "", "", 404)
	own := call("GET", path, f.Token, "", 200)
	if own["kind"] != "QUESTION" || own["authorProfileId"] != profile["id"] || own["isMine"] != true ||
		own["ratingSnapshot"] != float64(0) || own["dishId"] != "" || own["stallId"] != "" || own["locationText"] != "" || own["content"] != "窗口在哪里？" {
		t.Fatalf("incorrect community DTO: %v", own)
	}
	expectItems("/me/community/posts", f.Token, 1)
	expectItems("/community/posts", "", 0)
	if _, err := pool.Exec(ctx, "UPDATE comments SET status='PUBLISHED' WHERE id=$1", id); err != nil {
		t.Fatal(err)
	}
	if opened := call("GET", profilePath, "", "", 200)["opened"]; opened != true {
		t.Fatalf("publishing did not open the profile: %v", opened)
	}
	expectItems("/community/posts?kind=QUESTION", "", 1)
	expectItems("/community/posts?kind=MEAL", "", 0)
	expectItems(profilePath+"/posts", "", 1)
	if got := call("GET", path, "", "", 200); got["isMine"] != false || got["status"] != "approved" {
		t.Fatalf("public post has incorrect visibility state: %v", got)
	}
	call("PUT", "/me/community/profile", f.Token, `{"opened":null,"includeHistory":true}`, 400)
	call("PUT", "/me/community/profile", f.Token, `{"opened":false,"includeHistory":true}`, 200)
	expectItems(profilePath+"/posts", "", 0)
	if updated := call("GET", "/me/community/profile", f.Token, "", 200); updated["opened"] != false || updated["includeHistory"] != true {
		t.Fatalf("incorrect updated profile: %v", updated)
	}
	var historicalID string
	if err := pool.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,rating_snapshot,content,created_at)
 VALUES($1,$2,4.5,'早先的评价',NOW()-INTERVAL '1 day') RETURNING id::text`, f.User, f.Dish).Scan(&historicalID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE comments SET status='PUBLISHED' WHERE id=$1", historicalID); err != nil {
		t.Fatal(err)
	}
	call("PUT", "/me/community/profile", f.Token, `{"opened":true,"includeHistory":true}`, 200)
	first := call("GET", profilePath+"/posts?limit=1.0", "", "", 200)
	next, ok := first["nextCursor"].(string)
	if !ok {
		t.Fatalf("first profile page is missing its cursor: %v", first)
	}
	if item := expectItems(profilePath+"/posts?limit=1&cursor="+next, "", 1); item["id"] != historicalID {
		t.Fatalf("profile cursor lost the historical review: %v", item)
	}
	call("PUT", "/me/community/profile", f.Token, `{"opened":true,"includeHistory":false}`, 200)
	expectItems(profilePath+"/posts", "", 1)
}

func TestProductionReviewMealPhotoPromotionRollbackAndReplay(t *testing.T) {
	ctx := context.Background()
	pool := integrationProductionDB(t)
	f := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	if err := app.DetectSchemaLayout(ctx); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	const path = "/api/v1/dishes/media-dish/comments"
	submit := func(body string, status int, code string) map[string]any {
		t.Helper()
		reply := coreRequest(h, "POST", path, f.Token, body)
		if reply.Code != status || reply.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("comment submission returned %d: %s", reply.Code, reply.Body)
		}
		var response struct {
			Data  map[string]any
			Error struct{ Code string }
		}
		if err := json.Unmarshal(reply.Body.Bytes(), &response); err != nil || response.Error.Code != code {
			t.Fatalf("unexpected JSON response: %s (%v)", reply.Body, err)
		}
		return response.Data
	}
	submit(`{"content":"尚未评分"}`, 409, "RATING_REQUIRED")
	submit(fmt.Sprintf(`{"content":"","mealMediaIds":[%q]}`, mediaNewID()), 400, "INVALID_MEAL_MEDIA")
	if _, err := pool.Exec(ctx, "INSERT INTO ratings (user_id,dish_id,score) VALUES ($1,$2,4.5)", f.User, f.Dish); err != nil {
		t.Fatal(err)
	}
	var mealID string
	if err := pool.QueryRow(ctx, `INSERT INTO meal_records(user_id,dish_id,eaten_at,snapshot,request_key)
 VALUES($1,$2,now(),'{}',$3) RETURNING id::text`, f.User, f.Dish, mediaNewID()).Scan(&mealID); err != nil {
		t.Fatal(err)
	}
	variants, err := mediaProcess(mediaTestPNG(t, 30, 40))
	if err != nil {
		t.Fatal(err)
	}
	photoID, err := app.mediaPersist(ctx, "MEAL_RECORD", "UPLOADED", f.User, "meal-records", variants, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "UPDATE media_assets SET width=NULL,height=NULL WHERE id=$1", photoID); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, "INSERT INTO meal_record_media(meal_record_id,media_id,sort_order) VALUES($1,$2,0)", mealID, photoID); err != nil {
		t.Fatal(err)
	}

	// Inject an insert failure after all three objects have been copied.
	if _, err := pool.Exec(ctx, `ALTER TABLE comments ADD CONSTRAINT test_promotion_rollback CHECK (content <> 'rollback')`); err != nil {
		t.Fatal(err)
	}
	requestKey := strings.ToUpper(mediaNewID())
	request := func(content, key string) string {
		return fmt.Sprintf(`{"content":%q,"mealRecordId":%q,"mealMediaIds":[%q],"requestKey":%q,"publishToProfile":true}`, content, mealID, photoID, key)
	}
	submit(request("rollback", requestKey), 500, "INTERNAL_SERVER_ERROR")
	files, err := os.ReadDir(filepath.Join(app.Config.MediaStorageRoot, "comments", "meal-promotions"))
	if (err != nil && !errors.Is(err, os.ErrNotExist)) || len(files) != 0 {
		t.Fatalf("compensation left copied objects: %v (%v)", files, err)
	}
	var commentCount, copiedCount, requestCount, jobCount int
	var linkedID *string
	if err = pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM comments),(SELECT count(*) FROM media_assets WHERE purpose='COMMENT'),
 (SELECT count(*) FROM comment_create_requests),(SELECT count(*) FROM comment_moderation_jobs),linked_comment_id::text
 FROM meal_records WHERE id=$1`, mealID).Scan(&commentCount, &copiedCount, &requestCount, &jobCount, &linkedID); err != nil || commentCount != 0 || copiedCount != 0 || requestCount != 0 || jobCount != 0 || linkedID != nil {
		t.Fatalf("failure left committed changes: comments=%d copies=%d requests=%d jobs=%d link=%v err=%v",
			commentCount, copiedCount, requestCount, jobCount, linkedID, err)
	}
	created := submit(request("", requestKey), 201, "")
	if created["kind"] != "REVIEW" || created["ratingSnapshot"] != 4.5 {
		t.Fatalf("incorrect review response: %v", created)
	}
	id := created["id"].(string)
	if replay := submit(request("另一次重试", requestKey), 200, ""); replay["id"] != id {
		t.Fatalf("request-key replay returned a different comment: %v", replay)
	}
	if replay := submit(request("关联饭迹重试", mediaNewID()), 200, ""); replay["id"] != id {
		t.Fatalf("meal replay returned a different comment: %v", replay)
	}
	var copiedID, purpose, status, display, thumbnail, medium string
	var opened bool
	var width, height *int
	if err = pool.QueryRow(ctx, `SELECT a.id::text,a.purpose::text,a.status::text,a.object_key,a.thumbnail_object_key,v.object_key, a.width, a.height,
 u.profile_opened_at IS NOT NULL
 FROM meal_records m JOIN comments c ON c.id=m.linked_comment_id AND c.profile_visible
 JOIN users u ON u.id=c.user_id JOIN comment_media l ON l.comment_id=c.id
 JOIN media_assets a ON a.id=l.media_id JOIN media_asset_variants v ON v.media_id=a.id AND v.variant='medium'
 WHERE m.id=$1 AND c.id=$2`, mealID, id).Scan(&copiedID, &purpose, &status, &display, &thumbnail, &medium, &width, &height, &opened); err != nil || copiedID == photoID || purpose != "COMMENT" || status != "PENDING_REVIEW" || !opened {
		t.Fatalf("promotion did not create an independent private pending image: %q %q %q %t (%v)", copiedID, purpose, status, opened, err)
	}
	if width != nil || height != nil {
		t.Fatalf("promoted legacy photo acquired dimensions: %v %v", width, height)
	}
	for _, key := range []string{display, thumbnail, medium} {
		if data, err := mediaRead(app.Config.MediaStorageRoot, key); err != nil || len(data) == 0 {
			t.Fatalf("promoted object is missing: %v", err)
		}
	}
}

func TestProductionCommentRequestKeyRaceRollsBackLosingInsert(t *testing.T) {
	pool := integrationProductionDB(t)
	fixture := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := app.DetectSchemaLayout(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO ratings(user_id,dish_id,score) VALUES($1,$2,4.5)", fixture.User, fixture.Dish); err != nil {
		t.Fatal(err)
	}
	const requestKey = "AAF7215C-1107-43E1-A244-A96526D4A6C0"
	winner, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer winner.Rollback(context.Background())
	if _, err := winner.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))",
		"comment:"+fixture.User+":"+strings.ToLower(requestKey)); err != nil {
		t.Fatal(err)
	}
	var commentID string
	if err := winner.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,content,rating_snapshot)
		VALUES($1,$2,'winner',4.5) RETURNING id::text`, fixture.User, fixture.Dish).Scan(&commentID); err != nil {
		t.Fatal(err)
	}
	if _, err := winner.Exec(ctx, "INSERT INTO comment_moderation_jobs(comment_id) VALUES($1)", commentID); err != nil {
		t.Fatal(err)
	}
	if _, err := winner.Exec(ctx, "INSERT INTO comment_create_requests(user_id,request_key,comment_id) VALUES($1,$2,$3)",
		fixture.User, strings.ToLower(requestKey), commentID); err != nil {
		t.Fatal(err)
	}

	h := app.Handler()
	req := httptest.NewRequest("POST", "/api/v1/dishes/media-dish/comments",
		strings.NewReader(fmt.Sprintf(`{"content":"loser","requestKey":%q}`, requestKey))).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+fixture.Token)
	req.Header.Set("Content-Type", "application/json")
	response := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		response <- w
	}()
	for {
		var waiting bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM pg_stat_activity WHERE datname=current_database()
			AND wait_event_type='Lock' AND query LIKE 'INSERT INTO comment_create_requests%')`).Scan(&waiting); err != nil {
			t.Fatalf("Go writer did not reach the mapping insert under the verbatim uppercase lock: %v", err)
		}
		if waiting {
			break
		}
		select {
		case w := <-response:
			t.Fatalf("Go writer finished before the winner committed: %d %s", w.Code, w.Body)
		case <-ctx.Done():
			t.Fatal("Go writer did not reach the mapping insert")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := winner.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case w := <-response:
		var response struct{ Data struct{ ID string } }
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || response.Data.ID != commentID {
			t.Fatalf("replayed winner: %d %s (%v)", w.Code, w.Body, err)
		}
	case <-ctx.Done():
		t.Fatal("Go writer did not return the committed winner")
	}
	var comments, jobs int
	if err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM comments),(SELECT count(*) FROM comment_moderation_jobs)").Scan(&comments, &jobs); err != nil || comments != 1 || jobs != 1 {
		t.Fatalf("committed comments=%d jobs=%d: %v", comments, jobs, err)
	}
}

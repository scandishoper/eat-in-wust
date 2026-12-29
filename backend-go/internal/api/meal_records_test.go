package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestMealCursorAndShanghaiMonth(t *testing.T) {
	const id = "468b3019-b48a-46ca-a9a2-0bc17c66da59"
	at, err := time.Parse(time.RFC3339Nano, "2026-02-28T16:00:00.123456Z")
	if err != nil {
		t.Fatal(err)
	}
	month, start, end, err := mealMonthBounds("", at)
	if err != nil || month != "2026-03" || start.UTC().Format(time.RFC3339) != "2026-02-28T16:00:00Z" ||
		end.UTC().Format(time.RFC3339) != "2026-03-31T16:00:00Z" {
		t.Fatalf("month %s spans %s through %s: %v", month, start, end, err)
	}
	cooked, gotID, err := parseMealCursor(encodeMealCursor(at, id))
	if err != nil || !cooked.Equal(at) || *gotID != id {
		t.Fatalf("cursor lost timestamp precision/ID: %v %v %v", cooked, gotID, err)
	}
}

func TestMealSourceRejectsClientCatalogMetadata(t *testing.T) {
	var body updateMealBody
	const conflicting = `{"source":{"dishId":"catalog-dish","shopName":"different shop"}}`
	if err := decodeJSON([]byte(conflicting), &body); err != nil || !body.Source.present || body.Source.value.validate() == nil {
		t.Fatalf("client-provided dish metadata passed validation: %v", err)
	}
	for _, invalid := range []string{`{"source":{"DishId":"catalog-dish"}}`, `{"source":null}`, `{"mediaIds":null}`, `{"eatenAt":"2026-03-01"}`} {
		if err := decodeJSON([]byte(invalid), &body); err == nil {
			t.Errorf("invalid meal update accepted: %s", invalid)
		}
	}
}

func TestProductionPrivateMealRoutes(t *testing.T) {
	ctx := context.Background()
	pool := integrationProductionDB(t)
	fixture := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	app.Config.MealOpenWritesEnabled = true
	if err := app.DetectSchemaLayout(ctx); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	issue := func(userID, token string) {
		t.Helper()
		if _, err := pool.Exec(ctx, `INSERT INTO user_sessions(user_id,token_digest,expires_at) VALUES($1,$2,NOW()+INTERVAL '1 day')`, userID, tokenDigest(token)); err != nil {
			t.Fatal(err)
		}
	}
	other, banned := mediaNewID(), mediaNewID()
	if _, err := pool.Exec(ctx, `INSERT INTO users(id,status) VALUES($1,'ACTIVE'),($2,'BANNED')`, other, banned); err != nil {
		t.Fatal(err)
	}
	otherToken, bannedToken := strings.Repeat("o", 43), strings.Repeat("b", 43)
	issue(other, otherToken)
	issue(banned, bannedToken)
	call := func(method, suffix, token, body string, status int, code string) any {
		t.Helper()
		res := coreRequest(h, method, mealRecordsPath+suffix, token, body)
		if res.Code != status {
			t.Fatalf("%s %s: wanted %d, got %d %s", method, suffix, status, res.Code, res.Body)
		}
		if status != 401 && status != 403 && res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s exposes private data to caches", method, suffix)
		}
		var envelope struct {
			Data  any
			Error struct{ Code string }
		}
		if err := json.Unmarshal(res.Body.Bytes(), &envelope); err != nil {
			t.Fatalf("%s %s malformed response: %v", method, suffix, err)
		}
		if envelope.Error.Code != code {
			t.Fatalf("%s %s: wanted %s, got %s", method, suffix, code, res.Body)
		}
		return envelope.Data
	}
	get := func(suffix string) any {
		t.Helper()
		return call("GET", suffix, fixture.Token, "", 200, "")
	}
	call("GET", "/capabilities", "", "", 401, "AUTH_REQUIRED")
	call("GET", "/capabilities", bannedToken, "", 403, "USER_FORBIDDEN")
	caps := get("/capabilities").(map[string]any)
	if len(caps) != 4 || caps["openRecords"] != true || caps["photoFirst"] != true || caps["commentImport"] != true || caps["catalogLeads"] != true {
		t.Fatalf("capabilities: %v", caps)
	}
	image := mediaImage{Bytes: []byte("independent test variant"), Width: 10, Height: 10}
	variants := mediaVariants{Display: image, Medium: image, Thumbnail: image}
	assetID, err := app.mediaPersist(ctx, "MEAL_RECORD", "UPLOADED", fixture.User, "meal-records", variants, nil)
	if err != nil {
		t.Fatal(err)
	}
	call("GET", "/media/"+assetID+"/thumbnail", fixture.Token, "", 404, "MEAL_MEDIA_NOT_FOUND")
	createKey := mediaNewID()
	const at = "2026-02-28T16:00:00.123456Z"
	const month = "?month=2026-03"
	create := fmt.Sprintf(`{"dishId":"media-dish","eatenAt":%q,"requestKey":%q,"mealPeriod":"DINNER","verdict":"GOOD","note":"  测试  ","mediaIds":[%q]}`, at, createKey, assetID)
	call("POST", "", fixture.Token, fmt.Sprintf(`{"requestKey":%q,"note":""}`, mediaNewID()), 400, "MEAL_CONTENT_REQUIRED")
	call("POST", "", fixture.Token, fmt.Sprintf(`{"requestKey":%q,"note":"valid","unexpected":true}`, mediaNewID()), 400, "INVALID_MEAL")
	record := call("POST", "", fixture.Token, create, 201, "").(map[string]any)
	id := record["id"].(string)
	item := "/" + id
	if record["dishId"] != "media-dish" || record["locationText"] != "媒体测试食堂 · 一楼 · 测试窗口" ||
		record["eatenAt"] != "2026-02-28T16:00:00.123Z" || len(record["photos"].([]any)) != 1 || record["note"] != "测试" {
		t.Fatalf("wrong snapshot/DTO: %v", record)
	}
	if replay := call("POST", "", fixture.Token, create, 201, "").(map[string]any); replay["id"] != id {
		t.Fatalf("request-key replay created %v instead of %s", replay, id)
	}
	if got := get(item).(map[string]any); got["id"] != id {
		t.Fatal(got)
	}
	call("GET", item, otherToken, "", 404, "MEAL_NOT_FOUND")
	call("PUT", item, otherToken, `{"note":"unauthorized"}`, 404, "MEAL_NOT_FOUND")
	call("PUT", item+"/source", otherToken, `{"foodName":"unauthorized"}`, 404, "MEAL_NOT_FOUND")
	call("DELETE", item, otherToken, "", 404, "MEAL_NOT_FOUND")
	call("GET", "/media/"+assetID+"/thumbnail", otherToken, "", 404, "MEAL_MEDIA_NOT_FOUND")
	for _, variant := range []string{"thumbnail", "medium", "display"} {
		r := httptest.NewRequest("GET", mealRecordsPath+"/media/"+assetID+"/"+variant, nil)
		r.Header.Set("Authorization", "Bearer "+fixture.Token)
		r.Header.Set("If-None-Match", "*")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "private, no-store" ||
			w.Body.String() != string(image.Bytes) {
			t.Fatalf("private media %s: %d, %v, %q", variant, w.Code, w.Header(), w.Body.String())
		}
	}
	if _, err := pool.Exec(ctx, `DELETE FROM media_asset_variants WHERE media_id=$1 AND variant='medium'`, assetID); err != nil {
		t.Fatal(err)
	}
	call("GET", "/media/"+assetID+"/medium", fixture.Token, "", 404, "MEAL_MEDIA_NOT_FOUND")

	if firstPage := get(month + "&limit=1").(map[string]any); len(firstPage["items"].([]any)) != 1 || firstPage["nextCursor"] != nil {
		t.Fatalf("meal list: %v", firstPage)
	}
	call("GET", month+"&cursor=invalid", fixture.Token, "", 400, "INVALID_CURSOR")
	call("GET", "/overview?month=2101-01", fixture.Token, "", 400, "INVALID_MEAL")
	if overview := get("/overview" + month).(map[string]any); overview["total"] != float64(1) {
		t.Fatalf("month overview: %v", overview)
	}
	if dishes := get("/recent-dishes").([]any); len(dishes) != 1 || dishes[0].(map[string]any)["dishId"] != "media-dish" {
		t.Fatalf("recent dishes: %v", dishes)
	}
	if foods := get("/recent-foods").([]any); len(foods) != 1 || foods[0].(map[string]any)["photo"].(map[string]any)["id"] != assetID {
		t.Fatalf("recent foods: %v", foods)
	}
	summary := get("/summary" + month).(map[string]any)
	if summary["total"] != float64(1) || summary["good"] != float64(1) || summary["distinctDishes"] != float64(1) ||
		len(summary["photos"].([]any)) != 1 || len(summary["highlights"].([]any)) != 1 || len(summary["canteens"].([]any)) != 1 {
		t.Fatalf("monthly summary: %v", summary)
	}
	photos := get("/photos" + month).(map[string]any)
	if photos["nextCursor"] != nil || photos["items"].([]any)[0].(map[string]any)["id"] != assetID {
		t.Fatalf("photo page: %v", photos)
	}
	updated := call("PUT", item, fixture.Token, `{"verdict":null,"note":null}`, 200, "").(map[string]any)
	if updated["verdict"] != nil || updated["note"] != "" || updated["mealPeriod"] != "DINNER" || len(updated["photos"].([]any)) != 1 {
		t.Fatalf("partial update: %v", updated)
	}
	updated = call("PUT", item+"/source", fixture.Token, `{"foodName":"拌饭","shopName":"测试小店","locationText":"武科大"}`, 200, "").(map[string]any)
	if updated["sourceKind"] != "CUSTOM" || updated["dishId"] != nil || updated["locationText"] != "武科大 · 测试小店" {
		t.Fatalf("updated source: %v", updated)
	}

	commentID, commentAsset := seedMealImport(t, app, fixture, variants)
	if _, err := pool.Exec(ctx, "UPDATE media_assets SET width=NULL,height=NULL WHERE id=$1", commentAsset); err != nil {
		t.Fatal(err)
	}
	importBody := fmt.Sprintf(`{"commentId":%q,"eatenAt":%q,"requestKey":%q}`, commentID, at, mediaNewID())
	call("POST", "/from-comment", otherToken, importBody, 404, "COMMENT_NOT_AVAILABLE")
	linked := call("POST", "/from-comment", fixture.Token, importBody, 200, "").(map[string]any)
	if linked["linkedCommentId"] != commentID || linked["commentStatus"] != "PENDING_REVIEW" || linked["note"] != "可复制的照片" {
		t.Fatalf("import response: %v", linked)
	}
	linkedAsset := linked["photos"].([]any)[0].(map[string]any)["id"].(string)
	if linkedAsset == commentAsset {
		t.Fatal("import reused public comment asset instead of making it private")
	}
	var width, height *int
	if err := pool.QueryRow(ctx, "SELECT width,height FROM media_assets WHERE id=$1", linkedAsset).Scan(&width, &height); err != nil || width != nil || height != nil {
		t.Fatalf("copied legacy dimensions = %v, %v, error = %v", width, height, err)
	}
	if again := call("POST", "/from-comment", fixture.Token, importBody, 200, "").(map[string]any); again["id"] != linked["id"] {
		t.Fatalf("comment import replay: %v", again)
	}
	call("PUT", "/"+linked["id"].(string)+"/source", fixture.Token, `{"foodName":"不可修改"}`, 409, "LINKED_MEAL_SOURCE_LOCKED")

	page := get(month + "&limit=1").(map[string]any)
	next := page["nextCursor"].(string)
	page2 := get(month + "&limit=1&cursor=" + next).(map[string]any)
	if page2["nextCursor"] != nil || len(page2["items"].([]any)) != 1 ||
		page["items"].([]any)[0].(map[string]any)["id"] == page2["items"].([]any)[0].(map[string]any)["id"] {
		t.Fatalf("unstable pagination: %v then %v", page, page2)
	}

	call("DELETE", item, fixture.Token, "", 200, "")
	call("DELETE", item, fixture.Token, "", 200, "")
	call("GET", item, fixture.Token, "", 404, "MEAL_NOT_FOUND")
	call("GET", "/media/"+assetID+"/thumbnail", fixture.Token, "", 404, "MEAL_MEDIA_NOT_FOUND")
	call("POST", "", fixture.Token, create, 409, "MEAL_DELETED")

	brokenComment, brokenAsset := seedMealImport(t, app, fixture, variants)
	var key string
	if err := pool.QueryRow(ctx, `SELECT object_key FROM media_asset_variants WHERE media_id=$1 AND variant='medium'`, brokenAsset).Scan(&key); err != nil {
		t.Fatal(err)
	}
	mediaRemove(app.Config.MediaStorageRoot, key)
	brokenBody := fmt.Sprintf(`{"commentId":%q,"eatenAt":%q,"requestKey":%q}`, brokenComment, at, mediaNewID())
	call("POST", "/from-comment", fixture.Token, brokenBody, 500, "MEAL_OPERATION_FAILED")
	var attempted int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM meal_records WHERE linked_comment_id=$1`, brokenComment).Scan(&attempted); err != nil || attempted != 0 {
		t.Fatalf("failed import left records: %d %v", attempted, err)
	}
	files, err := os.ReadDir(filepath.Join(app.Config.MediaStorageRoot, "meals/comment-copies"))
	if err != nil || len(files) != 3 {
		t.Fatalf("failed import left copied files: %v %v", files, err)
	}

	disabled := *app
	disabled.Config.MealOpenWritesEnabled = false
	h = disabled.Handler()
	if capabilities := get("/capabilities").(map[string]any); capabilities["openRecords"] != false ||
		capabilities["photoFirst"] != false || capabilities["commentImport"] != false || capabilities["catalogLeads"] != false {
		t.Fatalf("open-write switch did not change capabilities: %v", capabilities)
	}
	call("POST", "/from-comment", fixture.Token, importBody, 503, "MEAL_OPEN_DISABLED")
	call("POST", "", fixture.Token, fmt.Sprintf(`{"requestKey":%q,"note":"无权创建开放饭迹"}`, mediaNewID()), 503, "MEAL_OPEN_DISABLED")
	call("POST", "", fixture.Token, fmt.Sprintf(`{"requestKey":%q,"dishId":"media-dish"}`, mediaNewID()), 201, "")
}

func seedMealImport(t *testing.T, app *App, fixture mediaFixture, variants mediaVariants) (string, string) {
	t.Helper()
	ctx := context.Background()
	var commentID string
	if err := app.DB.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,content,rating_snapshot)
		VALUES($1,$2,'可复制的照片',4.5) RETURNING id::text`, fixture.User, fixture.Dish).Scan(&commentID); err != nil {
		t.Fatal(err)
	}
	assetID, err := app.mediaPersist(ctx, "COMMENT", "PENDING_REVIEW", fixture.User, "comments", variants, func(tx pgx.Tx, assetID string) error {
		_, err := tx.Exec(ctx, `INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,0)`, commentID, assetID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return commentID, assetID
}

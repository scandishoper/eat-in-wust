package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	operationsCatalogPath    = "/api/v1/admin/operations"
	operationsPublishingPath = "/api/v1/admin/publishing"
	operationsHomepagePath   = "/api/v1/admin/homepage"
	operationsTestActor      = "f9f3b880-098c-48ac-a2a1-51c38d375d9e"
)

func TestOperations0026RouteBoundary(t *testing.T) {
	app := coreApp(nil)
	legacy := app.Handler()
	app.schemaLayout = SchemaLayout0026
	app.Config.DirectusBackofficeSharedSecret = "operations-test-assertion-secret"
	production := app.Handler()
	assertion := operationsTestAssertion(app, "Moderator")
	for _, route := range []struct{ method, path string }{
		{"GET", operationsCatalogPath + "/overview"},
		{"GET", operationsCatalogPath + "/locations"},
		{"GET", operationsCatalogPath + "/stalls"},
		{"GET", operationsCatalogPath + "/stalls/test"},
		{"GET", operationsCatalogPath + "/stalls/test/dishes"},
		{"POST", operationsCatalogPath + "/stalls"},
		{"POST", operationsCatalogPath + "/stalls/test/dishes"},
		{"PUT", operationsCatalogPath + "/stalls/test"},
		{"PUT", operationsCatalogPath + "/dishes/test"},
		{"PUT", operationsCatalogPath + "/stalls/test/cover"},
		{"PUT", operationsCatalogPath + "/dishes/test/cover"},
		{"GET", operationsCatalogPath + "/stalls/test/activity"},
		{"GET", operationsCatalogPath + "/dishes/test/activity"},
		{"POST", operationsCatalogPath + "/stalls/test/cover/copy"},
		{"POST", operationsCatalogPath + "/dishes/test/cover/copy"},
		{"GET", operationsPublishingPath + "/announcements"},
		{"GET", operationsPublishingPath + "/announcements/" + operationsTestActor},
		{"POST", operationsPublishingPath + "/announcements"},
		{"POST", operationsPublishingPath + "/announcements/" + operationsTestActor + "/command"},
		{"GET", operationsPublishingPath + "/insights"},
		{"GET", operationsHomepagePath + "/scopes"},
		{"GET", operationsHomepagePath + "/catalog?kind=dishes"},
		{"GET", operationsHomepagePath + "/all"},
		{"POST", operationsHomepagePath + "/all/command"},
	} {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			var body map[string]any
			if route.method != "GET" {
				body = map[string]any{}
			}
			operationsTestRequest(t, legacy, route.method, route.path, "", body, 404)
			for _, proof := range []string{"", assertion} {
				denied := operationsTestRequest(t, production, route.method, route.path, proof, body, 403)
				if strings.HasPrefix(route.path, operationsCatalogPath) && denied["error"].(map[string]any)["code"] != "CATALOG_MANAGEMENT_REQUIRED" {
					t.Fatalf("catalog denial = %v", denied)
				}
			}
		})
	}
	editor := operationsTestAssertion(app, "Content Editor")
	for _, path := range []string{
		operationsCatalogPath + "/stalls",
		operationsPublishingPath + "/announcements",
		operationsHomepagePath + "/all/command",
	} {
		operationsTestRequest(t, production, "POST", path, editor, map[string]any{}, 400)
	}
}

func operationsTestAssertion(app *App, role string) string {
	return mediaTestAssertion(app.Config.DirectusBackofficeSharedSecret, map[string]any{
		"version": 1, "userId": operationsTestActor, "roleName": role, "issuedAt": time.Now().Unix(),
	})
}

func operationsTestRequest(t *testing.T, h http.Handler, method, path, assertion string, body map[string]any, status int) map[string]any {
	t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(payload))
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if assertion != "" {
		r.Header.Set("X-Directus-Backoffice-Assertion", assertion)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if strings.HasPrefix(path, "/api/v1/admin/") && status != 404 && w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%s %s cache policy = %q", method, path, w.Header().Get("Cache-Control"))
	}
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatalf("%s %s response: %v", method, path, err)
	}
	return result
}

func TestOperations0026Workflows(t *testing.T) {
	pool := integrationProductionDB(t)
	catalogPerfExec(t, pool, `
CREATE TABLE directus_users (id uuid PRIMARY KEY, first_name text, last_name text);
INSERT INTO directus_users VALUES ('f9f3b880-098c-48ac-a2a1-51c38d375d9e', 'Test', 'Editor');
INSERT INTO canteens(external_id,name) VALUES ('ops-canteen','测试食堂');
INSERT INTO floors(external_id,canteen_id,name,level)
SELECT 'ops-floor',id,'一楼',1 FROM canteens WHERE external_id='ops-canteen';
INSERT INTO media_assets(id,provider,bucket,object_key,mime_type,size_bytes,purpose,status) VALUES
 ('10000000-0000-4000-8000-000000000001','local','local','ops-stall.webp','image/webp',1,'STALL_COVER','APPROVED'),
 ('10000000-0000-4000-8000-000000000002','local','local','ops-dish.webp','image/webp',1,'DISH_COVER','APPROVED');`)
	app := mediaTestApp(t, pool)
	if err := app.DetectSchemaLayout(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	assertion := operationsTestAssertion(app, "Content Editor")
	var sequence int
	key := func() string {
		sequence++
		return fmt.Sprintf("43bc7909-e286-4334-91ec-%012d", sequence)
	}
	call := func(t *testing.T, method, path string, body map[string]any, status int) map[string]any {
		t.Helper()
		return operationsTestRequest(t, h, method, path, assertion, body, status)
	}
	object := func(result map[string]any) map[string]any { return result["data"].(map[string]any) }
	rows := func(result map[string]any) []any { return result["data"].([]any) }
	var stallID, dishID string

	if !t.Run("catalog create edit covers and audit", func(t *testing.T) {
		base := operationsCatalogPath
		if locations := rows(call(t, "GET", base+"/locations", nil, 200)); len(locations) != 1 || locations[0].(map[string]any)["id"] != "ops-floor" {
			t.Fatalf("locations = %v", locations)
		}
		stall := map[string]any{"name": "档口", "floorId": "ops-floor", "primaryCategory": "rice", "requestKey": key()}
		call(t, "POST", base+"/stalls", map[string]any{"name": ""}, 400)
		created := object(call(t, "POST", base+"/stalls", stall, 200))
		stallID = created["id"].(string)
		var requestHash string
		err := pool.QueryRow(context.Background(), "SELECT request_hash FROM catalog_operations WHERE actor_id=$1 AND request_key=$2",
			operationsTestActor, stall["requestKey"]).Scan(&requestHash)
		// Computed with Node JSON.stringify and createHash using the parsed defaults.
		const nodeHash = "cc8ad2c857d977b2fd22a10c869c7aae62f9afa8e01375d0ed101f4d5e0f0be7"
		if err != nil || requestHash != nodeHash {
			t.Fatalf("catalog audit request hash = %q, error = %v", requestHash, err)
		}
		if replay := object(call(t, "POST", base+"/stalls", stall, 200)); replay["id"] != stallID || replay["replayed"] != true {
			t.Fatalf("stall replay = %v", replay)
		}
		stall["name"] = "新档口"
		call(t, "POST", base+"/stalls", stall, 409)
		delete(stall, "requestKey")
		stallPath := base + "/stalls/" + stallID
		stall["version"] = object(call(t, "GET", stallPath, nil, 200))["ops_revision"]
		call(t, "PUT", stallPath, stall, 200)
		call(t, "PUT", stallPath, stall, 409)

		dish := map[string]any{"name": "番茄饭", "category": "rice", "price": 12.25, "requestKey": key()}
		dishesPath := stallPath + "/dishes"
		created = object(call(t, "POST", dishesPath, dish, 200))
		dishID = created["id"].(string)
		if replay := object(call(t, "POST", dishesPath, dish, 200)); replay["id"] != dishID || replay["replayed"] != true {
			t.Fatalf("dish replay = %v", replay)
		}
		delete(dish, "requestKey")
		dish["price"] = 13.5
		dish["version"] = rows(call(t, "GET", dishesPath, nil, 200))[0].(map[string]any)["ops_revision"]
		dishPath := base + "/dishes/" + dishID
		call(t, "PUT", dishPath, dish, 200)
		call(t, "PUT", dishPath, dish, 409)

		const stallCover = "10000000-0000-4000-8000-000000000001"
		const dishCover = "10000000-0000-4000-8000-000000000002"
		version := object(call(t, "GET", stallPath, nil, 200))["ops_revision"]
		call(t, "PUT", stallPath+"/cover", map[string]any{"mediaId": dishCover, "version": version}, 409)
		call(t, "PUT", stallPath+"/cover", map[string]any{"mediaId": stallCover, "version": version}, 200)
		version = rows(call(t, "GET", dishesPath, nil, 200))[0].(map[string]any)["ops_revision"]
		call(t, "PUT", dishPath+"/cover", map[string]any{"mediaId": dishCover, "version": version}, 200)
		call(t, "POST", dishPath+"/cover/copy", map[string]any{"mediaId": stallCover, "version": version.(float64) + 1}, 409)
		stallResult := object(call(t, "GET", stallPath, nil, 200))
		call(t, "POST", stallPath+"/cover/copy", map[string]any{"mediaId": stallCover, "version": stallResult["ops_revision"]}, 409)
		if stallResult["cover_id"] != stallCover || stallResult["cover_mode"] != "MANUAL" || stallResult["name"] != "新档口" {
			t.Fatalf("stall after cover bind = %v", stallResult)
		}
		dishResult := rows(call(t, "GET", dishesPath+"?q=番茄", nil, 200))[0].(map[string]any)
		if dishResult["cover_id"] != dishCover || dishResult["price"] != 13.5 || dishResult["stall_id"] != stallID {
			t.Fatalf("dish after cover bind = %v", dishResult)
		}
		for _, path := range []string{stallPath, dishPath} {
			activity := rows(call(t, "GET", path+"/activity", nil, 200))
			if len(activity) != 3 {
				t.Fatalf("%s activity = %v", path, activity)
			}
			latest := activity[0].(map[string]any)
			if latest["actor"] != "Test Editor" || latest["cover_changed"] != true || latest["action"] != "UPDATE" {
				t.Fatalf("%s cover activity = %v", path, latest)
			}
		}
		overview := object(call(t, "GET", base+"/overview", nil, 200))
		if overview["missing_stall_covers"] != float64(0) || overview["missing_dish_covers"] != float64(0) {
			t.Fatalf("overview after cover binds = %v", overview)
		}
		if list := call(t, "GET", base+"/stalls?canteen=ops-canteen&category=rice", nil, 200); list["total"] != float64(1) {
			t.Fatalf("filtered stalls = %v", list)
		}
		ctx := context.Background()
		sourceImage, err := app.processMediaImage(mediaTestPNG(t, 24, 24))
		if err != nil {
			t.Fatal(err)
		}
		if err := mediaPut(app.Config.MediaStorageRoot, "ops-dish.webp", sourceImage.Display.Bytes); err != nil {
			t.Fatal(err)
		}
		copyPath := stallPath + "/cover/copy"
		call(t, "POST", copyPath, map[string]any{"mediaId": dishCover, "version": stall["version"]}, 409)
		files, err := filepath.Glob(filepath.Join(app.Config.MediaStorageRoot, "stall-covers", "*", "*", "*.webp"))
		if err != nil || len(files) != 0 {
			t.Fatalf("failed cover copy left files %v, glob error %v", files, err)
		}
		var covers int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM media_assets WHERE purpose='STALL_COVER'").Scan(&covers); err != nil || covers != 1 {
			t.Fatalf("failed cover copy left %d stall assets, query error %v", covers, err)
		}
		call(t, "POST", copyPath, map[string]any{"mediaId": dishCover, "version": stallResult["ops_revision"]}, 200)
		copied := object(call(t, "GET", stallPath, nil, 200))["cover_id"]
		if copied == nil || copied == dishCover || copied == stallCover {
			t.Fatalf("copied stall cover = %v", copied)
		}
	}) {
		t.Fatal("catalog workflow did not provide homepage fixture")
	}

	t.Run("announcement save publish archive and restore", func(t *testing.T) {
		base := operationsPublishingPath + "/announcements"
		fields := map[string]any{"title": "测试公告", "summary": "摘要", "body": "公告正文", "popupEnabled": true, "showCommunityGroup": false, "startsAt": nil, "endsAt": nil, "image": "logo"}
		saved := object(call(t, "POST", base, map[string]any{"action": "save", "requestKey": key(), "fields": fields}, 200))
		if saved["state"] != "draft" {
			t.Fatalf("announcement draft = %v", saved)
		}
		path := base + "/" + saved["id"].(string)
		publish := map[string]any{"action": "publish", "requestKey": key(), "version": saved["version"], "fields": fields}
		published := object(call(t, "POST", path+"/command", publish, 200))
		if replay := object(call(t, "POST", path+"/command", publish, 200)); replay["replayed"] != true || replay["version"] != published["version"] {
			t.Fatalf("publish replay = %v", replay)
		}
		detail := object(call(t, "GET", path, nil, 200))
		if detail["state"] != "live" || detail["popup_active"] != true || detail["body"] != "公告正文" || len(detail["version"].(string)) != 64 {
			t.Fatalf("published detail = %v", detail)
		}
		live := rows(call(t, "GET", base+"?state=live&q=测试公告", nil, 200))
		if len(live) != 1 || live[0].(map[string]any)["body"] != nil {
			t.Fatalf("live listing = %v", live)
		}
		archive := map[string]any{"action": "archive", "requestKey": key(), "version": saved["version"]}
		call(t, "POST", path+"/command", archive, 409)
		if _, err := pool.Exec(context.Background(), "UPDATE announcements SET summary=$2 WHERE id=$1", saved["id"], "Directus edit"); err != nil {
			t.Fatal(err)
		}
		archive["version"] = published["version"]
		call(t, "POST", path+"/command", archive, 409)
		archive["version"] = object(call(t, "GET", path, nil, 200))["version"]
		archived := object(call(t, "POST", path+"/command", archive, 200))
		restored := object(call(t, "POST", path+"/command", map[string]any{
			"action": "restore", "requestKey": key(), "version": archived["version"],
		}, 200))
		detail = object(call(t, "GET", path, nil, 200))
		if archived["state"] != "archived" || restored["state"] != "draft" || detail["popup_active"] != false || len(detail["activity"].([]any)) != 4 {
			t.Fatalf("archive and restore = %v / %v / %v", archived, restored, detail)
		}
		catalogPerfExec(t, pool, `
INSERT INTO users(id,nickname) VALUES ('10000000-0000-4000-8000-000000000010','洞察测试同学');
INSERT INTO ratings(user_id,dish_id,score)
SELECT '10000000-0000-4000-8000-000000000010',d.id,4 FROM dishes d;
INSERT INTO comments(user_id,dish_id,rating_snapshot,content,status)
SELECT '10000000-0000-4000-8000-000000000010',d.id,4,fixture.content,'PENDING_REVIEW'
FROM dishes d CROSS JOIN (VALUES ('洞察测试评价'), ('待审洞察测试评价')) AS fixture(content);
UPDATE comments SET status='PUBLISHED'
WHERE user_id='10000000-0000-4000-8000-000000000010' AND content='洞察测试评价';`)
		insightsPath := operationsPublishingPath + "/insights"
		call(t, "GET", insightsPath+"?days=8", nil, 400)
		for _, days := range []int{7, 30} {
			insights := object(call(t, "GET", fmt.Sprintf("%s?days=%d", insightsPath, days), nil, 200))
			coverage := insights["coverage"].([]any)
			totals := insights["totals"].(map[string]any)
			if insights["days"] != float64(days) || insights["timeZone"] != "Asia/Shanghai" || len(insights["daily"].([]any)) != days ||
				len(coverage) != 1 || coverage[0].(map[string]any)["covered_dishes"] != float64(1) ||
				totals["ratings"] != float64(1) || totals["comments"] != float64(1) {
				t.Fatalf("insights = %v", insights)
			}
		}
	})

	t.Run("homepage draft publication and previous restore", func(t *testing.T) {
		base := operationsHomepagePath
		scopes := rows(call(t, "GET", base+"/scopes", nil, 200))
		if len(scopes) != 2 || scopes[0].(map[string]any)["id"] != "all" {
			t.Fatalf("scopes = %v", scopes)
		}
		catalog := rows(call(t, "GET", base+"/catalog?kind=dishes&scope=ops-canteen", nil, 200))
		if len(catalog) != 1 || catalog[0].(map[string]any)["id"] != dishID {
			t.Fatalf("homepage catalog = %v", catalog)
		}
		feed := func() map[string]any {
			t.Helper()
			return object(operationsTestRequest(t, h, "GET", "/api/v1/home/feed", "", nil, 200))
		}
		path := base + "/all"
		initial := object(call(t, "GET", path, nil, 200))
		if initial["version"] != float64(0) || initial["published"] != nil || feed()["recommendationMode"] != "AUTO" {
			t.Fatalf("default homepage layout = %v", initial)
		}
		commandPath := path + "/command"
		saved := object(call(t, "POST", commandPath, map[string]any{"action": "save", "version": 0, "requestKey": key(),
			"config": map[string]any{"recommendationMode": "MANUAL", "dishIds": []string{dishID}, "stallMode": "MANUAL", "stallIds": []string{stallID}},
		}, 200))
		if feed()["recommendationMode"] != "AUTO" {
			t.Fatal("draft changed the public feed")
		}
		call(t, "POST", commandPath, map[string]any{"action": "publish", "version": 0, "requestKey": key()}, 409)
		publish := map[string]any{"action": "publish", "version": saved["version"], "requestKey": key()}
		published := object(call(t, "POST", commandPath, publish, 200))
		if replay := object(call(t, "POST", commandPath, publish, 200)); replay["replayed"] != true || replay["version"] != published["version"] {
			t.Fatalf("homepage publish replay = %v", replay)
		}
		public := feed()
		recommendations := public["recommendations"].([]any)
		if public["recommendationMode"] != "MANUAL" || len(recommendations) != 1 || recommendations[0].(map[string]any)["id"] != dishID {
			t.Fatalf("published homepage = %v", public)
		}
		detail := object(call(t, "GET", path, nil, 200))
		if detail["canRestore"] != true || detail["version"] != published["version"] {
			t.Fatalf("published layout metadata = %v", detail)
		}
		restored := object(call(t, "POST", commandPath, map[string]any{"action": "restore", "version": published["version"], "requestKey": key()}, 200))
		if restored["action"] != "restore" || feed()["recommendationMode"] != "AUTO" {
			t.Fatalf("restored homepage = %v", restored)
		}
	})
}

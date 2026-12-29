package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestHomepageVersionMatchesJSONStringify(t *testing.T) {
	content := map[string]any{
		"schemaVersion": 1, "scope": "all", "recommendationMode": "MANUAL",
		"recommendations": []map[string]any{{
			"id": "a", "canteenId": "c", "floorId": "f", "stallId": "s",
			"name": "<&雪\u2028😀", "initial": "<", "category": "其他", "price": 12.5,
			"unit": "份", "tags": []string{"T", "a\u2029b", "\\u2028"}, "description": "a\"b\n\u0001",
			"sortOrder": 0, "canteenName": "", "floorName": "", "stallName": "", "stallAddress": "",
			"locationText": "食堂待补充 · 楼层待补充 · 窗口待补充", "rating": nil, "ratingCount": 0, "reviewCount": 0, "cover": nil,
		}},
		"stalls": []map[string]any{catalogStallFeed(catalogRow{
			"id": "s", "canteen_id": "c", "floor_id": "f", "name": "窗口", "floor_name": "一楼", "primary_category": "rice",
			"average_rating": 4.333333333333333, "rating_count": 3, "derived_cover_media_id": "10000000-0000-4000-8000-000000000001",
		})},
	}
	// Calculated with Node createHash('sha256').update(JSON.stringify(content)).
	const expected = "696198dab9242a5d81e502292294aa7ef4efe9254178661b77e6f3757bd6c76f"
	if got := homepageVersion(content); got != expected {
		t.Fatalf("version = %s, want %s", got, expected)
	}
	if got := homepageJitter("2026-12-02", "all", "饭😀"); got != 0.0735 {
		t.Fatalf("UTF-16 hash jitter = %v", got)
	}
}

func TestHomepageRecommendationsMatchProductionOrder(t *testing.T) {
	makeDish := func(id, stall, category string, rating float64, count int32) catalogDishRow {
		return catalogDishRow{ID: id, Name: id, StallID: stall, Category: pgtype.Text{String: category, Valid: true},
			AverageRating: pgtype.Float8{Float64: rating, Valid: count > 0}, RatingCount: count}
	}
	rows := []catalogDishRow{
		makeDish("a", "window-1", "rice", 4, 6),
		makeDish("b", "window-1", "rice", 5, 9),
		makeDish("c", "window-2", "rice", 4.5, 7),
		makeDish("d", "window-3", "snack", 4, 6),
		makeDish("e", "window-2", "drink", 0, 0),
		makeDish("饭😀", "window-4", "drink", 0, 0),
		makeDish("x", "window-4", "drink", 4, 2),
	}
	// Expected orders from the live homepageRecommendations implementation.
	for mode, want := range map[string][]string{
		"AUTO":   {"b", "x", "d", "c", "a", "饭😀", "e"},
		"MIXED":  {"c", "a", "x", "d", "b", "饭😀", "e"},
		"MANUAL": {"c", "a"},
	} {
		layout := homepageLayout{RecommendationMode: mode, DishIDs: []string{"c", "missing", "a"}}
		gotMode, selected := homepageRecommendations(rows, layout, "all", "2026-12-02")
		ids := make([]string, 0, len(selected))
		for _, row := range selected {
			ids = append(ids, row.ID)
		}
		if gotMode != mode || !reflect.DeepEqual(ids, want) {
			t.Errorf("mode %s got %s %v, want %v", mode, gotMode, ids, want)
		}
	}
}

func TestCatalogProductionSearchTerms(t *testing.T) {
	for query, expected := range map[string][]string{
		"　ＡＢＣ，西红柿／牛肉热干面 ": {"abc", "西红柿", "牛肉", "热干面"},
		"鸡蛋番茄土豆盖饭":        {"鸡蛋", "番茄", "土豆", "盖饭"},
		"剁椒鱼头 鸡蛋 鸡蛋":      {"剁椒鱼头", "鸡蛋"},
		"重庆小面":            {"重庆小", "面"},
		"100％＿\\":         {"100%_\\"},
	} {
		if got := catalogSearchTerms(catalogNormalizeSearch(query)); !reflect.DeepEqual(got, expected) {
			t.Errorf("%q terms = %q, want %q", query, got, expected)
		}
	}
}

func TestCatalogUnknownSearchTermsMatchIntlSegmenter(t *testing.T) {
	if !catalogICUAvailable() {
		t.Skip("libicuuc is required to verify Intl.Segmenter parity")
	}
	for query, expected := range map[string][]string{
		"武汉大学":   {"武汉", "大学"},
		"糖醋里脊":   {"糖醋", "里脊"},
		"量子计算研究": {"量子", "计算", "研究"},
		"鹦鹉红烧":   {"鹦鹉", "红烧"},
		"武科大北苑":  {"武科大北苑"},
	} {
		if got := catalogSearchTerms(catalogNormalizeSearch(query)); !reflect.DeepEqual(got, expected) {
			t.Errorf("%q terms = %q, want %q", query, got, expected)
		}
	}
}

func TestHomeFeedRouteBoundary(t *testing.T) {
	app := coreApp(nil)
	if got := coreRequest(app.Handler(), "GET", "/api/v1/home/feed", "", ""); got.Code != http.StatusNotFound {
		t.Fatalf("0019 home route status %d", got.Code)
	}
	app.schemaLayout = SchemaLayout0026
	if got := coreRequest(app.Handler(), "GET", "/api/v1/home/feed?canteenId=", "", ""); got.Code != http.StatusBadRequest {
		t.Fatalf("empty canteen status %d body %s", got.Code, got.Body)
	}
}

func TestCatalogProductionParity(t *testing.T) {
	pool := integrationProductionDB(t)
	catalogPerfExec(t, pool, `
INSERT INTO canteens(external_id,name,short_name) VALUES ('c-a','甲食堂','甲'), ('c-b','乙食堂','乙');
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 'floor-'||external_id,id,'一楼',1 FROM canteens;
INSERT INTO stalls(external_id,floor_id,name,address)
SELECT v.id,f.id,v.name,v.address FROM
 (VALUES ('s-a','floor-c-a','A窗口',NULL),('s-b','floor-c-a','B窗口',' 教十一 '),
         ('s-c','floor-c-a','C窗口',NULL),('s-d','floor-c-b','D窗口',NULL)) v(id,floor,name,address)
JOIN floors f ON f.external_id=v.floor;
INSERT INTO media_assets(id,provider,bucket,object_key,mime_type,size_bytes,purpose,status)
VALUES ('10000000-0000-4000-8000-000000000001','local','local','manual.webp','image/webp',1,'STALL_COVER','APPROVED'),
       ('10000000-0000-4000-8000-000000000002','local','local','dish.webp','image/webp',1,'DISH_COVER','APPROVED');
UPDATE stalls SET cover_mode='MANUAL',cover_media_id='10000000-0000-4000-8000-000000000001' WHERE external_id='s-a';
UPDATE stalls SET cover_mode='NONE' WHERE external_id='s-c';
INSERT INTO dishes(external_id,stall_id,name,category,price)
SELECT v.id,s.id,v.name,'rice',8.25 FROM
 (VALUES ('d-a','s-a','西红柿盖饭'),('d-b','s-b','番茄盖饭'),('d-c','s-c','优惠100%_'),
         ('d-d','s-d','番茄盖饭'),('d-old','s-a','旧菜'),('d-hot','s-c','热菜')) v(id,stall,name) JOIN stalls s ON s.external_id=v.stall;
UPDATE dishes SET cover_media_id='10000000-0000-4000-8000-000000000002' WHERE external_id IN ('d-b','d-c');
INSERT INTO stall_cover_candidates(stall_id,dish_id,media_id,average_rating,rating_count)
SELECT stall_id,id,cover_media_id,4,3 FROM dishes WHERE external_id IN ('d-b','d-c');
INSERT INTO homepage_layouts(scope_key,draft,published) VALUES
 ('all','{}','{"recommendationMode":"MIXED","dishIds":["d-d","missing","d-b","d-a"],"stallMode":"MANUAL","stallIds":["s-c","s-b"]}'),
 ('c-a','{}','{"recommendationMode":"INHERIT","dishIds":[],"stallMode":"INHERIT","stallIds":[]}'),
 ('c-b','{}','{"recommendationMode":"MANUAL","dishIds":["d-b"],"stallMode":"DEFAULT","stallIds":[]}');
INSERT INTO users(id,nickname) SELECT md5('catalog-prod-user-'||i)::uuid,'合成用户'||i FROM generate_series(1,3) i;
ALTER TABLE ratings DISABLE TRIGGER ratings_track_score_activity;
INSERT INTO ratings(user_id,dish_id,score,created_at,score_changed_at)
SELECT md5('catalog-prod-user-'||v.user_num)::uuid,d.id,v.score,now()-interval '60 days',
 CASE WHEN v.recent THEN now()-interval '1 day' END
FROM (VALUES ('d-a',1,5,false),('d-a',2,5,true),('d-hot',1,3,true),('d-hot',2,3,true),('d-hot',3,3,true),('d-old',1,4,false)) v(dish,user_num,score,recent)
JOIN dishes d ON d.external_id=v.dish;
ALTER TABLE ratings ENABLE TRIGGER ratings_track_score_activity;`)
	app := coreApp(pool)
	if err := app.DetectSchemaLayout(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	get := func(path string) map[string]any { return catalogPerfGet(t, h, path) }
	assertIDs := func(data map[string]any, want ...string) {
		t.Helper()
		if got := catalogPerfIDs(t, data); !reflect.DeepEqual(got, want) {
			t.Fatalf("items = %v, want %v", got, want)
		}
	}
	t.Run("published covers and ordering", func(t *testing.T) {
		var list struct{ Data []map[string]any }
		w := coreRequest(h, "GET", "/api/v1/stalls/feed?canteenId=c-a", "", "")
		if w.Code != 200 {
			t.Fatalf("stall feed: %d %s", w.Code, w.Body)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatal(err)
		}
		want := []string{"s-c", "s-b", "s-a"}
		for i, stall := range list.Data {
			if i >= len(want) || stall["id"] != want[i] || stall["dishIds"] != nil || stall["coverMode"] != nil {
				t.Fatalf("stall %d = %v", i, stall)
			}
		}
		if len(list.Data) != 3 || list.Data[0]["derivedCover"] != nil {
			t.Fatalf("stall feed = %+v", list.Data)
		}
		for i, id := range []string{"10000000-0000-4000-8000-000000000002", "10000000-0000-4000-8000-000000000001"} {
			if cover, ok := list.Data[i+1]["derivedCover"].(map[string]any); !ok || cover["mediaId"] != id {
				t.Fatalf("stall %d cover = %v", i+1, list.Data[i+1]["derivedCover"])
			}
		}
		stall := get("/api/v1/stalls/s-a")
		if len(stall["dishIds"].([]any)) != 2 || stall["derivedCover"] == nil {
			t.Fatalf("missing stall detail fields: %v", stall)
		}
		if w := coreRequest(h, "GET", "/api/v1/stalls?ids=s-b", "", ""); w.Code != 200 {
			t.Fatalf("stall list: %d %s", w.Code, w.Body)
		}
		assertIDs(get("/api/v1/dishes/feed?canteenId=c-a&limit=80"), "d-b", "d-a")
		assertIDs(get("/api/v1/dishes/feed?canteenId=c-b&limit=80&budgetId=all"), "d-d")
		catalogPerfExec(t, pool, `UPDATE media_assets SET deleted_at=now() WHERE purpose='STALL_COVER'; UPDATE dishes SET cover_media_id=NULL WHERE external_id='d-b';`)
		for _, id := range []string{"s-a", "s-b"} {
			if stall := get("/api/v1/stalls/" + id); stall["derivedCover"] != nil {
				t.Fatalf("ineligible cover: %v", stall)
			}
		}
	})
	t.Run("recommendation budgets", func(t *testing.T) {
		for _, budget := range []string{"under-15", "under-20", "under-30"} {
			path := "/api/v1/recommendations/random?budgetId=" + budget
			if w := coreRequest(h, "GET", path, "", ""); w.Code != 200 {
				t.Errorf("%s = %d %s", path, w.Code, w.Body)
			}
		}
	})
	t.Run("home version and inheritance", func(t *testing.T) {
		path := "/api/v1/home/feed?canteenId=c-a"
		home := get(path)
		if home["scope"] != "c-a" || home["unchanged"] != false || home["recommendationMode"] != "MIXED" {
			t.Fatalf("home = %v", home)
		}
		recommendations := home["recommendations"].([]any)
		if len(recommendations) != 5 || recommendations[0].(map[string]any)["id"] != "d-b" || recommendations[1].(map[string]any)["id"] != "d-a" {
			t.Fatalf("recommendations = %v", recommendations)
		}
		version := home["version"].(string)
		if len(version) != 64 {
			t.Fatalf("version = %q", version)
		}
		if check := get(path + "&version=" + version); len(check) != 3 || check["unchanged"] != true || check["version"] != version {
			t.Fatalf("conditional response = %v", check)
		}
		if w := coreRequest(h, "GET", "/api/v1/home/feed?canteenId=missing", "", ""); w.Code != 404 ||
			w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unknown scope = %d, %v, %s", w.Code, w.Header(), w.Body)
		}
	})
	t.Run("recent and all reputation", func(t *testing.T) {
		recent := get("/api/v1/reputation?period=recent&canteenId=c-a")
		assertIDs(recent, "d-hot", "d-a")
		if recent["minimumRatings"] != float64(3) || recent["period"] != "recent" || recent["windowStart"] == nil {
			t.Fatalf("recent = %v", recent)
		}
		items := recent["items"].([]any)
		if ranked, unranked := items[0].(map[string]any), items[1].(map[string]any); ranked["isRanked"] != true ||
			unranked["isRanked"] != false || unranked["ratingCount"] != float64(1) {
			t.Fatalf("recent ratings = %v", items)
		}
		all := get("/api/v1/reputation?limit=1")
		assertIDs(all, "d-a")
		if all["period"] != "all" || all["windowStart"] != nil || all["nextCursor"] != "1" {
			t.Fatalf("all = %v", all)
		}
		assertIDs(get("/api/v1/reputation?cursor=1"), "d-old", "d-hot")
	})
	t.Run("search totals and literal escaping", func(t *testing.T) {
		path := "/api/v1/search?canteenId=c-a&q=" + url.QueryEscape("番茄 盖饭")
		first := get(path + "&limit=1")
		assertIDs(map[string]any{"items": first["dishes"]}, "d-b")
		if first["total"] != float64(2) || first["searchVersion"] != float64(1) ||
			first["dishPage"].(map[string]any)["nextOffset"] != float64(1) {
			t.Fatalf("search first page = %v", first)
		}
		assertIDs(map[string]any{"items": get(path + "&limit=1&offset=1")["dishes"]}, "d-a")
		empty := get(path + "&type=dishes&offset=100")
		if empty["total"] != float64(2) || empty["stallPage"] != nil || len(empty["dishes"].([]any)) != 0 || empty["dishPage"].(map[string]any)["nextOffset"] != nil {
			t.Fatalf("search empty page = %v", empty)
		}
		assertIDs(map[string]any{"items": get("/api/v1/search?q=" + url.QueryEscape("％_"))["dishes"]}, "d-c")
		assertIDs(map[string]any{"items": get("/api/v1/search?q=" + url.QueryEscape("教十一") + "&type=stalls")["stalls"]}, "s-b")
	})
}

func TestProductionCatalogUnicode(t *testing.T) {
	if got := ecmascriptLower("İ ΟΣ"); got != "i\u0307 ος" {
		t.Errorf("duplicate-name normalization = %q", got)
	}
	const raw = "\ufeff \u0085教十一\u0085 \ufeff"
	const want = "\u0085教十一\u0085"
	if got := catalogStallFeed(catalogRow{"address": raw})["address"]; got != want {
		t.Errorf("home stall address = %q, want %q", got, want)
	}
	dish := catalogDishDTO(catalogDishRow{
		production:   true,
		StallAddress: pgtype.Text{String: raw, Valid: true},
		StallName:    pgtype.Text{String: "窗口", Valid: true},
	})
	if dish["stallAddress"] != want || dish["locationText"] != want+" · 窗口" {
		t.Errorf("home dish address and location = %q, %q", dish["stallAddress"], dish["locationText"])
	}
}

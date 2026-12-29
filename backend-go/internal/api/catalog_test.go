package api

import (
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"eatinwust/backend-go/internal/config"
)

func TestCatalogScopesRejectMalformedInput(t *testing.T) {
	for _, raw := range []string{`bad`, `null`, `{}`, `[{"canteenId":"s","floorIds":"s2"}]`, `[{"canteenId":"s","floorIds":null}]`, `[{"canteenId":"s","extra":true}]`, `[{"canteenId":"s","floorIds":[""]}]`, `[{"canteenId":"s"}] {}`} {
		t.Run(raw, func(t *testing.T) {
			if _, err := catalogScopes(url.Values{"scopes": {raw}}); err == nil {
				t.Fatal("malformed scopes must fail instead of removing the filter")
			}
		})
	}
}

func TestCatalogScopesBindEachCanteenWithItsOwnFloors(t *testing.T) {
	q := url.Values{"scopes": {`[{"canteenId":"south","floorIds":["s2","s3"]},{"canteenId":"north"}]`}}
	scopes, err := catalogScopes(q)
	if err != nil {
		t.Fatal(err)
	}
	values := []any{"%noodles%"}
	sql := catalogScopeSQL(scopes, &values)
	if sql != " AND ((c.external_id = $2 AND f.external_id = ANY($3::text[])) OR (c.external_id = $4))" {
		t.Fatalf("wrong scoped SQL: %s", sql)
	}
	if !reflect.DeepEqual(values, []any{"%noodles%", "south", []string{"s2", "s3"}, "north"}) {
		t.Fatalf("wrong bindings: %#v", values)
	}
}

func TestCatalogBudgetSkipsWeightedPortionsAndUsesBoundParameters(t *testing.T) {
	for _, budget := range []string{"under-10", "10-20", "over-20"} {
		args := []any{}
		sql := catalogBudgetSQL(budget, &args)
		if !strings.Contains(sql, "d.unit NOT IN ('50g', '两', '斤')") || !strings.Contains(sql, "$1") || len(args) != 1 {
			t.Fatalf("unsafe budget SQL: %s %#v", sql, args)
		}
	}
}

func TestCatalogMultipleBrowseCategoriesRemainAlternatives(t *testing.T) {
	args := []any{}
	sql := catalogCategorySQL("rice-noodles,snacks", &args)
	if len(args) != 2 || !strings.Contains(sql, " OR ") || !strings.Contains(sql, "d.name !~ '粉条'") {
		t.Fatalf("wrong multi-category filter: %s %#v", sql, args)
	}
	if sql := catalogCategorySQL("unknown", &args); sql != " AND FALSE" {
		t.Fatal("unknown categories must not broaden the result")
	}
	if sql := catalogCategorySQL("rice,all", &args); sql != "" {
		t.Fatal("all must preserve existing unfiltered compatibility")
	}
}

func TestCatalogDishMappingKeepsExternalIDsAndPrivateKeysOut(t *testing.T) {
	row := catalogRow{"id": "dish-one", "canteen_id": "south", "floor_id": "s2", "stall_id": "stall-one", "name": "热干面", "price": "8.00", "stall_address": " 教十一A区201 ", "stall_name": "测试窗口", "cover_media_id": "cover-one", "object_key": "secret/object"}
	dto := catalogDish(row)
	if dto["locationText"] != "教十一A区201 · 测试窗口" || dto["initial"] != "热" || dto["price"] != float64(8) || dto["canteenId"] != "south" {
		t.Fatalf("wrong dish DTO: %#v", dto)
	}
	encoded, _ := json.Marshal(dto)
	if strings.Contains(string(encoded), "object_key") || strings.Contains(string(encoded), "secret/object") {
		t.Fatal("private storage keys escaped into DTO")
	}
	cover := dto["cover"].(map[string]any)
	if cover["mediumUrl"] != "/api/v1/media/cover-one/medium" {
		t.Fatalf("wrong cover: %#v", cover)
	}
	if catalogDish(catalogRow{})["cover"] != nil || catalogDish(catalogRow{})["rating"] != nil {
		t.Fatal("legacy absent fields must be null")
	}
}

func TestCatalogHomeFeedBalancesCanteensAndPrefersRatedDishes(t *testing.T) {
	rows := []catalogRow{
		{"id": "a-unrated", "canteen_id": "a"},
		{"id": "a-rated", "canteen_id": "a", "average_rating": 4.8, "rating_count": 5},
		{"id": "b-unrated", "canteen_id": "b"},
		{"id": "b-rated", "canteen_id": "b", "average_rating": 4.6, "rating_count": 8},
	}
	page := catalogFeedPage(rows, 80, true, true)
	items := page["items"].([]map[string]any)
	ids := []string{}
	for _, item := range items {
		ids = append(ids, item["id"].(string))
	}
	if !reflect.DeepEqual(ids, []string{"a-rated", "b-rated", "a-unrated", "b-unrated"}) {
		t.Fatalf("unbalanced home feed: %#v", ids)
	}
	if _, exists := page["nextCursor"]; exists {
		t.Fatal("campus home feed must preserve omitted cursor contract")
	}
}

func TestCatalogScopedFeedUsesExternalIDCursor(t *testing.T) {
	rows := []catalogRow{{"id": "a"}, {"id": "b"}, {"id": "c"}}
	page := catalogFeedPage(rows, 2, false, false)
	if page["nextCursor"] != "b" || page["hasMore"] != true {
		t.Fatalf("wrong cursor: %#v", page)
	}
}

func TestCatalogValidationRunsBeforeDatabaseQueries(t *testing.T) {
	app := &App{}
	mux := http.NewServeMux()
	app.registerCatalog(mux)
	for _, path := range []string{
		"/api/v1/search?q=x&floorId=f2",
		"/api/v1/recommendations/random?floorId=f2",
		"/api/v1/search?q=x&scopes=bad",
		"/api/v1/search?q=",
		"/api/v1/search?q=" + url.QueryEscape(strings.Repeat("热", 33)),
		"/api/v1/dishes/feed?limit=81",
		"/api/v1/dishes/feed?budgetId=invalid",
		"/api/v1/stalls/feed?primaryCategories=rice,invalid",
		"/api/v1/stalls?primaryCategory=invalid",
		"/api/v1/reputation?cursor=-1",
	} {
		t.Run(path, func(t *testing.T) {
			rr := httptest.NewRecorder()
			mux.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
			if rr.Code != 400 {
				t.Fatalf("expected parameter rejection, got %d: %s", rr.Code, rr.Body.String())
			}
		})
	}
}

func TestAnnouncementDTORewritesLegacyLogoAndHidesControls(t *testing.T) {
	dto := announcementDTO(catalogRow{"slug": "notice", "revision": 2, "title": "标题", "summary": "摘要", "body": "正文", "hero_image_url": "/images/announcements/eat-in-wust-logo-2026.webp", "popup_enabled": true, "show_community_group": true, "published_at": time.Date(2026, 9, 18, 0, 0, 0, 0, time.UTC), "status": "PUBLISHED"})
	if dto["heroImageUrl"] != announcementLogoPath || dto["publishedAt"] != "2026-09-18T00:00:00.000Z" || dto["version"] != float64(2) {
		t.Fatalf("wrong announcement DTO: %#v", dto)
	}
	if _, ok := dto["status"]; ok {
		t.Fatal("publication controls must remain private")
	}
}

func TestAnnouncementServesConfiguredPNG(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "announcements")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	out, err := os.Create(filepath.Join(dir, filepath.Base(announcementLogoPath)))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(out, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	app := &App{Config: config.Config{PublicRoot: root}}
	mux := http.NewServeMux()
	app.registerAnnouncements(mux)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, httptest.NewRequest("GET", announcementLogoPath, nil))
	if rr.Code != 200 || rr.Header().Get("Content-Type") != "image/png" || rr.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || !strings.HasPrefix(rr.Body.String(), "\x89PNG") {
		t.Fatalf("logo unavailable: %d %v", rr.Code, rr.Header())
	}
}

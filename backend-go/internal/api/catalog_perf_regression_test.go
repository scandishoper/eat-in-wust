package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func catalogPerfFixture(t *testing.T) (*pgxpool.Pool, http.Handler) {
	t.Helper()
	pool := integrationDB(t)
	catalogPerfExec(t, pool, `
INSERT INTO canteens(external_id,name,short_name) VALUES('scope-a','甲食堂','甲'),('scope-b','乙食堂','乙');
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 'floor-'||external_id,id,'一楼',1 FROM canteens;
INSERT INTO stalls(external_id,floor_id,name,address) SELECT 'stall-'||f.external_id,f.id,
  CASE WHEN c.external_id='scope-a' THEN '甲窗口' ELSE '乙窗口' END,
  CASE WHEN c.external_id='scope-a' THEN '  教十一A201  ' END
  FROM floors f JOIN canteens c ON c.id=f.canteen_id;
INSERT INTO users(id,nickname) SELECT md5('perf-user-'||i)::uuid,'合成用户'||i FROM generate_series(1,2) i;`)
	mux := http.NewServeMux()
	(&App{DB: pool}).registerCatalog(mux)
	return pool, mux
}

func catalogPerfExec(t *testing.T, pool *pgxpool.Pool, sql string) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql); err != nil {
		t.Fatal(err)
	}
}

func catalogPerfGet(t *testing.T, handler http.Handler, path string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	if w.Code != http.StatusOK {
		t.Fatalf("%s: status %d body %s", path, w.Code, w.Body.String())
	}
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Data
}

func catalogPerfIDs(t *testing.T, data map[string]any) []string {
	t.Helper()
	items, ok := data["items"].([]any)
	if !ok {
		t.Fatalf("items must remain an array, got %#v", data["items"])
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.(map[string]any)["id"].(string))
	}
	return ids
}

func catalogPerfReputationSeed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	catalogPerfExec(t, pool, `
INSERT INTO dishes(external_id,stall_id,name,category,price)
SELECT v.external_id,s.id,v.name,v.category,8.25 FROM (VALUES
 ('r-high','高分菜','米饭','scope-b'),('r-many','面条','米饭','scope-a'),
 ('r-comment','米饭','米饭','scope-a'),('r-bao','包子','小吃','scope-a'),
 ('r-mi','米饭','米饭','scope-a'),('r-re','热干面','面食','scope-a'),
 ('r-unrated','未评分菜','小吃','scope-a')) v(external_id,name,category,canteen_id)
JOIN stalls s ON s.external_id='stall-floor-'||v.canteen_id;
INSERT INTO ratings(user_id,dish_id,score)
SELECT md5('perf-user-1')::uuid,id,CASE WHEN external_id='r-high' THEN 5 ELSE 3.5 END
FROM dishes WHERE external_id<>'r-unrated';
INSERT INTO ratings(user_id,dish_id,score) SELECT md5('perf-user-2')::uuid,id,3.5 FROM dishes WHERE external_id='r-many';
INSERT INTO comments(user_id,dish_id,content,rating_snapshot)
SELECT md5('perf-user-1')::uuid,d.id,'排序回归评论',3.5
FROM dishes d JOIN (VALUES('r-many',1),('r-comment',2),('r-bao',1),('r-mi',1),('r-re',1)) v(id,n)
ON d.external_id=v.id CROSS JOIN LATERAL generate_series(1,v.n) i;
UPDATE comments SET status='PUBLISHED';
INSERT INTO comments(user_id,dish_id,content,rating_snapshot)
SELECT md5('perf-user-1')::uuid,d.id,'不计入公开评论数',3.5 FROM dishes d CROSS JOIN generate_series(1,4) i
WHERE d.external_id='r-re';`)
}

func TestCatalogPerfReputationTieBreakersAndPagination(t *testing.T) {
	pool, handler := catalogPerfFixture(t)
	catalogPerfReputationSeed(t, pool)
	// A 3.5 average has the same Bayesian rank for either one or two ratings.
	// This makes count, published comments and Chinese names decide the ties.
	page := catalogPerfGet(t, handler, "/api/v1/reputation?limit=3&cursor=0")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"r-high", "r-many", "r-comment"}) || page["nextCursor"] != "3" || page["hasMore"] != true {
		t.Fatalf("wrong first reputation page: %#v", page)
	}
	page = catalogPerfGet(t, handler, "/api/v1/reputation?limit=3&cursor=3")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"r-bao", "r-mi", "r-re"}) || page["hasMore"] != false {
		t.Fatalf("Chinese-name tie order or final page changed: %#v", page)
	}
	if _, exists := page["nextCursor"]; exists {
		t.Fatal("final reputation page must omit nextCursor")
	}
	for _, cursor := range []string{"6", "999"} {
		page = catalogPerfGet(t, handler, "/api/v1/reputation?limit=3&cursor="+cursor)
		if got := catalogPerfIDs(t, page); len(got) != 0 || page["hasMore"] != false {
			t.Fatalf("cursor %s must return an empty array: %#v", cursor, page)
		}
		if _, exists := page["nextCursor"]; exists {
			t.Fatalf("cursor %s leaked a next cursor", cursor)
		}
	}
}

func TestCatalogPerfReputationSelectedDTOAndScope(t *testing.T) {
	pool, handler := catalogPerfFixture(t)
	catalogPerfReputationSeed(t, pool)
	catalogPerfExec(t, pool, `
INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,mime_type,size_bytes,purpose,status)
VALUES('60000000-0000-4000-8000-000000000051',md5('perf-user-1')::uuid,'LOCAL','media','private/perf-cover.webp','image/webp',10,'DISH_COVER','APPROVED');
UPDATE dishes SET cover_media_id='60000000-0000-4000-8000-000000000051' WHERE external_id='r-mi';`)
	page := catalogPerfGet(t, handler, "/api/v1/reputation?canteenId=scope-a&category="+url.QueryEscape("米饭")+"&limit=2&cursor=1")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"r-comment", "r-mi"}) || page["hasMore"] != false {
		t.Fatalf("scope/category filtering must precede pagination: %#v", page)
	}
	item := page["items"].([]any)[1].(map[string]any)
	if item["averageRating"] != 3.5 || item["rating"] != 3.5 || item["ratingCount"] != float64(1) || item["commentCount"] != float64(1) || item["rankScore"] != 3.5 {
		t.Fatalf("selected reputation fields changed: %#v", item)
	}
	if item["price"] != 8.25 || item["locationText"] != "教十一A201 · 甲窗口" || item["cover"] == nil {
		t.Fatalf("selected DTO lost catalog data: %#v", item)
	}
	for _, field := range []string{"averageRating", "commentCount", "rankScore"} {
		delete(item, field)
	}
	if detail := catalogPerfGet(t, handler, "/api/v1/dishes/r-mi"); !reflect.DeepEqual(item, detail) {
		t.Fatalf("selected reputation DTO differs from detail: got %#v want %#v", item, detail)
	}
	encoded, _ := json.Marshal(item)
	if strings.Contains(string(encoded), "private/perf-cover") {
		t.Fatal("private storage key leaked into catalog DTO")
	}
	catalogPerfExec(t, pool, `UPDATE media_assets SET deleted_at=NOW() WHERE id='60000000-0000-4000-8000-000000000051'`)
	page = catalogPerfGet(t, handler, "/api/v1/reputation?canteenId=scope-a&category="+url.QueryEscape("米饭")+"&limit=2&cursor=1")
	if page["items"].([]any)[1].(map[string]any)["cover"] != nil {
		t.Fatal("lazy selected mapping exposed a deleted cover")
	}
	page = catalogPerfGet(t, handler, "/api/v1/reputation?canteenId=missing")
	if len(catalogPerfIDs(t, page)) != 0 || page["hasMore"] != false {
		t.Fatalf("missing scope broadened reputation results: %#v", page)
	}
}

func catalogPerfFeedSeed(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	catalogPerfExec(t, pool, `
INSERT INTO dishes(external_id,stall_id,name,category,price)
SELECT v.external_id,s.id,v.name,v.category,v.price FROM (VALUES
 ('a-rated','热干面甲','面食',8.00,'scope-a'),('b-rated','热干面乙','面食',9.00,'scope-a'),
 ('c-unrated','包子',NULL,7.25,'scope-a'),('d-rated','乙方菜','米饭',12.00,'scope-b'),
 ('e-unrated','乙方未评分菜','小吃',8.00,'scope-b')) v(external_id,name,category,price,canteen_id)
JOIN stalls s ON s.external_id='stall-floor-'||v.canteen_id;
INSERT INTO ratings(user_id,dish_id,score) SELECT md5('perf-user-1')::uuid,id,4.5 FROM dishes WHERE external_id IN('a-rated','b-rated','d-rated');`)
}

func TestCatalogPerfFeedHomeAndCampusSelection(t *testing.T) {
	pool, handler := catalogPerfFixture(t)
	catalogPerfFeedSeed(t, pool)
	for _, test := range []struct {
		path string
		ids  []string
		more bool
	}{
		{"/api/v1/dishes/feed?canteenId=scope-a&limit=80", []string{"a-rated", "b-rated", "c-unrated"}, false},
		{"/api/v1/dishes/feed?limit=80", []string{"a-rated", "d-rated", "b-rated", "e-unrated", "c-unrated"}, false},
		{"/api/v1/dishes/feed?limit=3", []string{"a-rated", "d-rated", "b-rated"}, true},
	} {
		page := catalogPerfGet(t, handler, test.path)
		if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, test.ids) || page["hasMore"] != test.more {
			t.Fatalf("%s: got %#v", test.path, page)
		}
		if _, exists := page["nextCursor"]; exists {
			t.Fatalf("home/campus selection must omit cursor: %s", test.path)
		}
	}
}

func TestCatalogPerfFeedFiltersCursorAndUnratedDTO(t *testing.T) {
	pool, handler := catalogPerfFixture(t)
	catalogPerfFeedSeed(t, pool)
	catalogPerfExec(t, pool, `INSERT INTO dishes(external_id,stall_id,name,price,unit)
SELECT v.external_id,s.id,v.name,v.price,v.unit FROM (VALUES
 ('w-weighted','热干面称重',6,'斤'),('x-over','热干面加料',11,'份'),('y-expensive','热干面大碗',25,'份')) v(external_id,name,price,unit)
JOIN stalls s ON s.external_id='stall-floor-scope-a';`)
	page := catalogPerfGet(t, handler, "/api/v1/dishes/feed?canteenId=scope-a&budgetId=under-10&browseCategory=noodles")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"a-rated", "b-rated"}) {
		t.Fatalf("weighted unit/category filtering changed: %#v", page)
	}
	page = catalogPerfGet(t, handler, "/api/v1/dishes/feed?canteenId=scope-a&budgetId=under-10&limit=1&cursor=a-rated")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"b-rated"}) || page["nextCursor"] != "b-rated" || page["hasMore"] != true {
		t.Fatalf("filtered external ID cursor changed: %#v", page)
	}
	page = catalogPerfGet(t, handler, "/api/v1/dishes/feed?canteenId=scope-a&budgetId=under-10&limit=1&cursor=b-rated")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"c-unrated"}) || page["hasMore"] != false {
		t.Fatalf("last filtered page changed: %#v", page)
	}
	item := page["items"].([]any)[0].(map[string]any)
	if item["rating"] != nil || item["cover"] != nil || item["ratingCount"] != float64(0) || item["price"] != 7.25 || item["category"] != "其他" || !reflect.DeepEqual(item["tags"], []any{}) {
		t.Fatalf("unrated/null/empty DTO changed: %#v", item)
	}
	if _, exists := page["nextCursor"]; exists {
		t.Fatal("last filtered page must omit nextCursor")
	}
	page = catalogPerfGet(t, handler, "/api/v1/dishes/feed?canteenId=scope-a&budgetId=over-20&browseCategory=noodles")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"y-expensive"}) {
		t.Fatalf("over-20 budget changed: %#v", page)
	}
}

func TestCatalogPerfHomeFeedUsesEnglishIDCollation(t *testing.T) {
	pool, handler := catalogPerfFixture(t)
	catalogPerfExec(t, pool, `
INSERT INTO dishes(external_id,stall_id,name,price)
SELECT v.external_id,s.id,'同分菜',8 FROM (VALUES('Case-A'),('case-a')) v(external_id)
JOIN stalls s ON s.external_id='stall-floor-scope-a';
INSERT INTO ratings(user_id,dish_id,score) SELECT md5('perf-user-1')::uuid,id,4.5 FROM dishes;`)
	page := catalogPerfGet(t, handler, "/api/v1/dishes/feed?canteenId=scope-a&limit=80")
	// English collation orders the lowercase variant before the uppercase one;
	// a bytewise external-ID comparison would reverse this recommendation tie.
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"case-a", "Case-A"}) {
		t.Fatalf("home recommendation tie collation changed: %#v", page)
	}
}

func TestCatalogPerfCampusFeedKeepsCandidateCeiling(t *testing.T) {
	pool, handler := catalogPerfFixture(t)
	catalogPerfExec(t, pool, `
INSERT INTO dishes(external_id,stall_id,name,price)
SELECT 'a-'||lpad(i::text,4,'0'),s.id,'候选菜'||i,8 FROM stalls s CROSS JOIN generate_series(1,1200) i
WHERE s.external_id='stall-floor-scope-a';
INSERT INTO dishes(external_id,stall_id,name,price) SELECT 'z-last',id,'候选集外菜',8 FROM stalls WHERE external_id='stall-floor-scope-b';`)
	page := catalogPerfGet(t, handler, "/api/v1/dishes/feed?limit=20")
	want := make([]string, 20)
	for i := range want {
		want[i] = fmt.Sprintf("a-%04d", i+1)
	}
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, want) || page["hasMore"] != true {
		t.Fatalf("campus candidate ceiling or selection changed: %#v", page)
	}
	page = catalogPerfGet(t, handler, "/api/v1/dishes/feed?canteenId=scope-b&limit=20")
	if got := catalogPerfIDs(t, page); !reflect.DeepEqual(got, []string{"z-last"}) || page["hasMore"] != false {
		t.Fatalf("global candidate ceiling incorrectly limited scoped feed: %#v", page)
	}
}

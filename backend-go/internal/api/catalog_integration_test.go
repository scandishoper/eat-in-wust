package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestCatalogPostgresCompatibility(t *testing.T) {
	pool := integrationDB(t)
	_, err := pool.Exec(context.Background(), `
INSERT INTO canteens(external_id,name,short_name,sort_order) VALUES ('south','南苑食堂','南苑',1),('north','北苑食堂','北苑',2);
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 's1',id,'一楼',1 FROM canteens WHERE external_id='south';
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 's2',id,'二楼',2 FROM canteens WHERE external_id='south';
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 'n1',id,'一楼',1 FROM canteens WHERE external_id='north';
INSERT INTO stalls(external_id,floor_id,name,primary_category,address) SELECT 'south-noodles',id,'热干面窗口','noodles',NULL FROM floors WHERE external_id='s1';
INSERT INTO stalls(external_id,floor_id,name,primary_category,address) SELECT 'south-rice',id,'热干面盖饭窗口','rice','教十一A区201' FROM floors WHERE external_id='s2';
INSERT INTO stalls(external_id,floor_id,name,primary_category) SELECT 'north-drinks',id,'奶茶窗口','drink' FROM floors WHERE external_id='n1';
INSERT INTO dishes(external_id,stall_id,name,price,category,tags) SELECT 'a-noodles',id,'热干面',8,'粉面',ARRAY['武汉'] FROM stalls WHERE external_id='south-noodles';
INSERT INTO dishes(external_id,stall_id,name,price,category) SELECT 'b-rice',id,'热干面盖饭',15,'米饭' FROM stalls WHERE external_id='south-rice';
INSERT INTO dishes(external_id,stall_id,name,price,category) SELECT 'c-drink',id,'奶茶',7,'饮品' FROM stalls WHERE external_id='north-drinks';
INSERT INTO dishes(external_id,stall_id,name,price,category,unit) SELECT 'd-weight',id,'香锅',6,'自选','斤' FROM stalls WHERE external_id='south-rice';
INSERT INTO users(id,nickname) VALUES ('50000000-0000-4000-8000-000000000001','测试同学');
INSERT INTO ratings(user_id,dish_id,score) SELECT '50000000-0000-4000-8000-000000000001',id,4.5 FROM dishes WHERE external_id='b-rice';
INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,mime_type,size_bytes,purpose,status) VALUES
('60000000-0000-4000-8000-000000000001','50000000-0000-4000-8000-000000000001','local','media','private/path.webp','image/webp',10,'DISH_COVER','APPROVED');
UPDATE dishes SET cover_media_id='60000000-0000-4000-8000-000000000001' WHERE external_id='b-rice';
INSERT INTO stall_cover_candidates(stall_id,dish_id,media_id,average_rating,rating_count)
SELECT stall_id,id,cover_media_id,4.5,1 FROM dishes WHERE external_id='b-rice';`)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{DB: pool}
	mux := http.NewServeMux()
	app.registerCatalog(mux)
	get := func(path string, status int) any {
		t.Helper()
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != status {
			t.Fatalf("%s: status=%d body=%s", path, rr.Code, rr.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body["data"]
	}
	ids := func(data any) []string {
		result := []string{}
		for _, v := range data.([]any) {
			result = append(result, v.(map[string]any)["id"].(string))
		}
		return result
	}

	t.Run("external IDs retain entity relationships", func(t *testing.T) {
		canteens := get("/api/v1/canteens", 200).([]any)
		if got := ids(canteens); !reflect.DeepEqual(got, []string{"south", "north"}) {
			t.Fatal(got)
		}
		if !reflect.DeepEqual(canteens[0].(map[string]any)["floorIds"], []any{"s1", "s2"}) {
			t.Fatal(canteens)
		}
		for _, path := range []string{"/api/v1/canteens/south", "/api/v1/floors/s1", "/api/v1/stalls/south-rice", "/api/v1/dishes/b-rice"} {
			get(path, 200)
		}
		for _, path := range []string{"/api/v1/canteens/missing", "/api/v1/floors/missing", "/api/v1/stalls/missing", "/api/v1/dishes/missing"} {
			get(path, 404)
		}
		if got := ids(get("/api/v1/canteens/south/floors", 200)); !reflect.DeepEqual(got, []string{"s1", "s2"}) {
			t.Fatal(got)
		}
		if got := ids(get("/api/v1/floors?ids=s2,n1&canteenId=south", 200)); !reflect.DeepEqual(got, []string{"s2"}) {
			t.Fatal(got)
		}
		if got := ids(get("/api/v1/stalls/south-noodles/dishes", 200)); !reflect.DeepEqual(got, []string{"a-noodles"}) {
			t.Fatal(got)
		}
	})
	t.Run("multiscope filters are applied before selection", func(t *testing.T) {
		scopes := url.QueryEscape(`[{"canteenId":"south","floorIds":["s2"]},{"canteenId":"north"}]`)
		if got := ids(get("/api/v1/dishes?scopes="+scopes+"&primaryCategories=rice", 200)); !reflect.DeepEqual(got, []string{"b-rice", "d-weight"}) {
			t.Fatal(got)
		}
		if got := ids(get("/api/v1/stalls/feed?scopes="+scopes+"&primaryCategories=rice,drink", 200)); len(got) != 2 {
			t.Fatal(got)
		}
		search := get("/api/v1/search?q="+url.QueryEscape("热干面")+"&canteenId=south&floorId=s2", 200).(map[string]any)
		if !reflect.DeepEqual(ids(search["dishes"]), []string{"b-rice"}) || search["scopeFloorId"] != "s2" || search["filterVersion"] != float64(2) {
			t.Fatal(search)
		}
		if search["stalls"].([]any)[0].(map[string]any)["locationText"] != "教十一A区201" {
			t.Fatal(search)
		}
	})
	t.Run("random never escapes scope budget category or exclusion", func(t *testing.T) {
		for i := 0; i < 8; i++ {
			data := get("/api/v1/recommendations/random?canteenId=south&floorId=s2&budgetId=10-20&browseCategory=rice,noodles&excludeDishId=b-rice", 200).(map[string]any)
			if data["id"] != "b-rice" {
				t.Fatal(data)
			}
		}
		if got := get("/api/v1/recommendations/random?canteenId=south&floorId=s2&budgetId=under-10", 200); got != nil {
			t.Fatal("weighted portion incorrectly included", got)
		}
		if got := get("/api/v1/recommendations/random?browseCategory=unknown", 200); got != nil {
			t.Fatal(got)
		}
	})
	t.Run("scoped cursor and recommendation ranking preserve contracts", func(t *testing.T) {
		page := get("/api/v1/dishes/feed?canteenId=south&limit=1", 200).(map[string]any)
		if got := ids(page["items"]); !reflect.DeepEqual(got, []string{"a-noodles"}) || page["nextCursor"] != "a-noodles" || page["hasMore"] != true {
			t.Fatal(page)
		}
		page = get("/api/v1/dishes/feed?canteenId=south&limit=1&cursor=a-noodles", 200).(map[string]any)
		if got := ids(page["items"]); !reflect.DeepEqual(got, []string{"b-rice"}) {
			t.Fatal(page)
		}
		home := get("/api/v1/dishes/feed?canteenId=south&limit=80", 200).(map[string]any)
		if ids(home["items"])[0] != "b-rice" {
			t.Fatal(home)
		}
		reputation := get("/api/v1/reputation", 200).(map[string]any)
		if !reflect.DeepEqual(ids(reputation["items"]), []string{"b-rice"}) {
			t.Fatal(reputation)
		}
	})
	t.Run("cover DTOs expose approved live media only", func(t *testing.T) {
		dish := get("/api/v1/dishes/b-rice", 200).(map[string]any)
		if dish["cover"].(map[string]any)["mediaId"] != "60000000-0000-4000-8000-000000000001" || dish["rating"] != 4.5 || dish["price"] != float64(15) {
			t.Fatal(dish)
		}
		stall := get("/api/v1/stalls/feed?ids=south-rice&primaryCategory=rice", 200).([]any)[0].(map[string]any)
		if stall["derivedCover"] == nil {
			t.Fatal(stall)
		}
		if _, exists := stall["dishIds"]; exists {
			t.Fatal("lightweight feed leaked dishIds")
		}
		body, _ := json.Marshal(dish)
		if strings.Contains(string(body), "private/path") {
			t.Fatal("private key leaked")
		}
		if _, err := pool.Exec(context.Background(), `UPDATE media_assets SET status='REJECTED' WHERE id='60000000-0000-4000-8000-000000000001'`); err != nil {
			t.Fatal(err)
		}
		if get("/api/v1/dishes/b-rice", 200).(map[string]any)["cover"] != nil {
			t.Fatal("rejected cover exposed")
		}
		if get("/api/v1/stalls/south-rice", 200).(map[string]any)["derivedCover"] != nil {
			t.Fatal("rejected derived cover exposed")
		}
	})
}

func TestAnnouncementsPostgresPublicationBoundaries(t *testing.T) {
	pool := integrationDB(t)
	_, err := pool.Exec(context.Background(), `DELETE FROM announcements;
INSERT INTO announcements(slug,status,title,summary,body,popup_enabled,published_at,starts_at,ends_at) VALUES
('active','PUBLISHED','当前公告','摘要','正文',true,NOW()-INTERVAL '1 hour',NULL,NOW()+INTERVAL '1 hour'),
('expired','PUBLISHED','历史公告','摘要','正文',true,NOW()-INTERVAL '2 hours',NULL,NOW()-INTERVAL '1 hour'),
('future','PUBLISHED','未来公告','摘要','正文',true,NOW()+INTERVAL '1 hour',NULL,NULL),
('scheduled','PUBLISHED','未开始公告','摘要','正文',true,NOW()-INTERVAL '1 hour',NOW()+INTERVAL '1 hour',NULL),
('draft','DRAFT','草稿','摘要','正文',true,NULL,NULL,NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{DB: pool}
	mux := http.NewServeMux()
	app.registerAnnouncements(mux)
	get := func(path string, status int) map[string]any {
		t.Helper()
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
		if rr.Code != status {
			t.Fatalf("%s: %d %s", path, rr.Code, rr.Body.String())
		}
		var data map[string]any
		if err := json.Unmarshal(rr.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	if data := get("/api/v1/announcements/active", 200)["data"].(map[string]any); data["id"] != "active" {
		t.Fatal(data)
	}
	items := get("/api/v1/announcements", 200)["data"].(map[string]any)["items"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["id"] != "active" || items[1].(map[string]any)["id"] != "expired" {
		t.Fatal(items)
	}
	get("/api/v1/announcements/expired", 200)
	for _, slug := range []string{"future", "scheduled", "draft", "missing"} {
		get("/api/v1/announcements/"+slug, 404)
	}
	get("/api/v1/announcements?limit=51", 400)
}

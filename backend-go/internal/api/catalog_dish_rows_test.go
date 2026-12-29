package api

import (
	"context"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestCatalogDishDTOAgreesWithLegacyNullAndEmptyValues(t *testing.T) {
	var price pgtype.Numeric
	if err := price.Scan("8.05"); err != nil {
		t.Fatal(err)
	}
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	for _, test := range []struct {
		name   string
		typed  catalogDishRow
		legacy catalogRow
	}{
		{"null defaults", catalogDishRow{}, catalogRow{}},
		{"empty strings remain empty", catalogDishRow{
			ID: "dish", CanteenID: "canteen", FloorID: "floor", StallID: "stall", Name: "𠮷野饭",
			Category: text(""), Unit: text(""), Price: price, Tags: []string{"米饭", "测试"},
			StallAddress: text(" \t\n"), SortOrder: -2, RatingCount: 3,
			AverageRating: pgtype.Float8{Float64: 4.5, Valid: true}, CoverMediaID: text("cover"),
		}, catalogRow{
			"id": "dish", "canteen_id": "canteen", "floor_id": "floor", "stall_id": "stall", "name": "𠮷野饭",
			"category": "", "unit": "", "price": price, "tags": []any{"米饭", "测试"},
			"stall_address": " \t\n", "sort_order": int32(-2), "rating_count": int32(3), "average_rating": 4.5, "cover_media_id": "cover",
		}},
		{"address overrides location", catalogDishRow{
			Name: "热干面", Price: price, Description: text("当天供应"), CanteenName: text("南苑"), FloorName: text("二楼"), StallName: text("面食窗口"),
			StallAddress: text(" 教十一A区201 "), AverageRating: pgtype.Float8{Float64: 0, Valid: true},
		}, catalogRow{
			"name": "热干面", "price": price, "description": "当天供应", "canteen_name": "南苑", "floor_name": "二楼", "stall_name": "面食窗口",
			"stall_address": " 教十一A区201 ", "average_rating": float64(0),
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			want := catalogDish(test.legacy)
			got := catalogDishDTO(test.typed)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("typed DTO changed the contract:\ngot  %#v\nwant %#v", got, want)
			}
		})
	}
}

func TestCatalogDishRowsPostgresPreservesProjectionAndOwnership(t *testing.T) {
	pool := integrationDB(t)
	_, err := pool.Exec(context.Background(), `
WITH c AS (INSERT INTO canteens(external_id,name) VALUES('typed-canteen','测试食堂') RETURNING id),
f AS (INSERT INTO floors(external_id,canteen_id,name,level) SELECT 'typed-floor',id,'一楼',1 FROM c RETURNING id),
s AS (INSERT INTO stalls(external_id,floor_id,name,primary_category,address) SELECT 'typed-stall',id,'面食窗口','noodles','  ' FROM f RETURNING id)
INSERT INTO dishes(external_id,stall_id,name,category,price,unit,tags,description,sort_order)
SELECT x.external_id,s.id,x.name,x.category,x.price,x.unit,x.tags,x.description,x.sort_order FROM s CROSS JOIN
(VALUES ('typed-a','𠮷野饭',NULL::text,8.05::numeric,'',ARRAY['米饭','测试'],NULL::text,2),
        ('typed-b','热干面','',12.30::numeric,'份',ARRAY['面食',NULL],'当天供应',5))
  x(external_id,name,category,price,unit,tags,description,sort_order);
INSERT INTO users(id,nickname) VALUES('80000000-0000-4000-8000-000000000001','合成用户');
INSERT INTO ratings(user_id,dish_id,score) SELECT '80000000-0000-4000-8000-000000000001',id,4.5 FROM dishes WHERE external_id='typed-b';
INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,mime_type,size_bytes,purpose,status) VALUES
('80000000-0000-4000-8000-000000000002','80000000-0000-4000-8000-000000000001','LOCAL','media','private/typed.webp','image/webp',10,'DISH_COVER','APPROVED');
UPDATE dishes SET cover_media_id='80000000-0000-4000-8000-000000000002' WHERE external_id='typed-b';
INSERT INTO comments(id,user_id,dish_id,content,rating_snapshot)
SELECT '80000000-0000-4000-8000-000000000003','80000000-0000-4000-8000-000000000001',id,'合成评论',4.5 FROM dishes WHERE external_id='typed-b';
UPDATE comments SET status='PUBLISHED' WHERE id='80000000-0000-4000-8000-000000000003';`)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{DB: pool}
	r := httptest.NewRequest("GET", "/api/v1/dishes/feed", nil)
	for _, withComments := range []bool{false, true} {
		sql := catalogDishSelect
		if withComments {
			sql = strings.Replace(sql, "COALESCE(rating_summary.rating_count, 0)::int AS rating_count", "COALESCE(rating_summary.rating_count, 0)::int AS rating_count, COALESCE(comment_summary.comment_count,0)::int AS comment_count", 1)
			sql += ` LEFT JOIN (SELECT dish_id,COUNT(*) FILTER(WHERE status='PUBLISHED')::int AS comment_count FROM comments GROUP BY dish_id) comment_summary ON comment_summary.dish_id=d.id`
		}
		sql += " ORDER BY d.external_id"
		legacy, err := app.catalogQuery(r, sql)
		if err != nil {
			t.Fatal(err)
		}
		typed, err := app.catalogDishRows(r, sql, withComments)
		if err != nil {
			t.Fatal(err)
		}
		if len(typed) != 2 || len(legacy) != len(typed) {
			t.Fatalf("unexpected rows: typed=%d legacy=%d", len(typed), len(legacy))
		}
		for i := range typed {
			if got, want := catalogDishDTO(typed[i]), catalogDish(legacy[i]); !reflect.DeepEqual(got, want) {
				t.Fatalf("row %d withComments=%v:\ngot  %#v\nwant %#v", i, withComments, got, want)
			}
		}
		if !reflect.DeepEqual(typed[0].Tags, []string{"米饭", "测试"}) || !reflect.DeepEqual(typed[1].Tags, []string{"面食"}) {
			t.Fatalf("array storage reused across candidates: %#v %#v", typed[0].Tags, typed[1].Tags)
		}
		typed[1].Tags[0] = "changed"
		if typed[0].Tags[0] != "米饭" {
			t.Fatal("one candidate changed another candidate's tags")
		}
		if withComments && (typed[0].CommentCount != 0 || typed[1].CommentCount != 1) {
			t.Fatalf("comment column decoded incorrectly: %#v", typed)
		}
	}
	empty, err := app.catalogDishRows(r, catalogDishSelect+" WHERE FALSE", false)
	if err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty candidate list must be non-nil: %#v %v", empty, err)
	}
	if _, err := app.catalogDishRows(r, "SELECT 1", false); err == nil {
		t.Fatal("unexpected projection must fail rather than map the wrong fields")
	}
	if pool.Stat().AcquiredConns() != 0 {
		t.Fatal("failed scan retained a database connection")
	}
}

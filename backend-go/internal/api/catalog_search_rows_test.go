package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestCatalogSearchStallDTOFallbacks(t *testing.T) {
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	for _, tt := range []struct {
		name string
		row  catalogSearchStallRow
		want map[string]any
	}{
		{
			name: "null fields retain public fallbacks",
			row:  catalogSearchStallRow{id: "empty", name: "窗口"},
			want: map[string]any{"id": "empty", "name": "窗口", "description": "", "address": "", "canteenName": "未知食堂", "floorName": "未知楼层", "locationText": "未知食堂 · 未知楼层"},
		},
		{
			name: "empty canteen differs from null but empty floor falls back",
			row:  catalogSearchStallRow{id: "blank", name: "窗口", canteenName: text(""), floorName: text(""), address: text("\t \u00a0")},
			want: map[string]any{"id": "blank", "name": "窗口", "description": "", "address": "", "canteenName": "", "floorName": "未知楼层", "locationText": " · 未知楼层"},
		},
		{
			name: "physical address overrides location without trimming description",
			row:  catalogSearchStallRow{id: "placed", name: "🍜面馆", description: text("  描述  "), address: text("\t 教十一A区201 \u00a0"), canteenName: text("南苑"), floorName: text("二楼")},
			want: map[string]any{"id": "placed", "name": "🍜面馆", "description": "  描述  ", "address": "教十一A区201", "canteenName": "南苑", "floorName": "二楼", "locationText": "教十一A区201"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.row.dto(); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("search DTO mismatch: got=%#v want=%#v", got, tt.want)
			}
		})
	}
}

func TestCatalogSearchStallsPostgresScopeBeforeLimit(t *testing.T) {
	pool := integrationDB(t)
	_, err := pool.Exec(context.Background(), `
INSERT INTO canteens(external_id,name) VALUES ('south','南苑'),('north','北苑');
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 's1',id,'',1 FROM canteens WHERE external_id='south';
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 's2',id,'二楼',2 FROM canteens WHERE external_id='south';
INSERT INTO floors(external_id,canteen_id,name,level) SELECT 'n1',id,'一楼',1 FROM canteens WHERE external_id='north';
INSERT INTO stalls(external_id,floor_id,name)
SELECT 'a-outside-'||lpad(i::text,2,'0'),f.id,'mix_窗口 '||i FROM floors f CROSS JOIN generate_series(1,25) i WHERE f.external_id='n1';
INSERT INTO stalls(external_id,floor_id,name,description,address)
SELECT 'z-inside-'||lpad(i::text,2,'0'),f.id,
       CASE WHEN i%2=0 THEN 'MiXx窗口 ' ELSE 'MiX_窗口 ' END||i,
       CASE WHEN i=1 THEN '  原样描述  ' ELSE NULL END,
       CASE WHEN i=1 THEN ' 教十一A区201 ' ELSE E'\t ' END
FROM floors f CROSS JOIN generate_series(1,25) i WHERE f.external_id='s1';
INSERT INTO stalls(external_id,floor_id,name) SELECT 'b-other-floor',id,'MIX_窗口二楼' FROM floors WHERE external_id='s2';`)
	if err != nil {
		t.Fatal(err)
	}
	app := &App{DB: pool}
	r := httptest.NewRequest("GET", "/api/v1/search", nil)
	scope := " AND c.external_id = $2 AND f.external_id = $3"
	values := []any{"%mix_窗口%", "south", "s1"}
	items, err := app.catalogSearchStalls(r, scope, values...)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 20 {
		t.Fatalf("scope must apply before LIMIT despite 25 earlier outside matches: got=%d", len(items))
	}
	for i, item := range items {
		// Mixed case and both literal '_' / 'x' names match the existing ILIKE
		// wildcard contract, with external-ID order and no unrated-stall filter.
		if want := fmt.Sprintf("z-inside-%02d", i+1); item["id"] != want {
			t.Fatalf("wrong scoped result %d: got=%#v want=%s", i, item, want)
		}
		if len(item) != 7 {
			t.Fatalf("search leaked fields outside its public projection: %#v", item)
		}
	}
	if items[0]["description"] != "  原样描述  " || items[0]["address"] != "教十一A区201" || items[0]["locationText"] != "教十一A区201" {
		t.Fatalf("physical address or description changed: %#v", items[0])
	}
	if items[1]["description"] != "" || items[1]["floorName"] != "未知楼层" || items[1]["locationText"] != "南苑 · 未知楼层" {
		t.Fatalf("blank/null field fallback changed: %#v", items[1])
	}

	// Compare the complete result against the pre-optimization projection and
	// mapper, so removing unused joins does not silently change public fields.
	legacyRows, err := app.catalogQuery(r, app.catalogStallSelect(true)+" WHERE s.name ILIKE $1"+scope+" ORDER BY s.external_id LIMIT 20", values...)
	if err != nil {
		t.Fatal(err)
	}
	legacy := make([]map[string]any, 0, len(legacyRows))
	for _, row := range legacyRows {
		stall := catalogStall(row, false)
		canteen := catalogDefault(row["canteen_name"], "未知食堂")
		floor := catalogOr(catalogString(stall["floorName"]), "未知楼层")
		legacy = append(legacy, map[string]any{"id": stall["id"], "name": stall["name"], "description": stall["description"], "address": stall["address"], "canteenName": canteen, "floorName": floor, "locationText": catalogOr(catalogString(stall["address"]), canteen+" · "+floor)})
	}
	if !reflect.DeepEqual(items, legacy) {
		t.Fatalf("lean search differs from legacy mapping: got=%#v want=%#v", items, legacy)
	}

	empty, err := app.catalogSearchStalls(r, "", "%not-present%")
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(empty)
	if err != nil || string(encoded) != "[]" {
		t.Fatalf("empty search must be []: got=%s err=%v", encoded, err)
	}
}

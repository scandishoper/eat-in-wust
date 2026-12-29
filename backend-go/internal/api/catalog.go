package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type catalogRow map[string]any

// Legacy catalog prices are display-only decimal yuan; transaction amounts remain integer cents.
func catalogNumber(v any) float64 {
	switch n := v.(type) {
	case nil:
		return 0
	case float64:
		return n
	case float32:
		return float64(n)
	case int:
		return float64(n)
	case int16:
		return float64(n)
	case int32:
		return float64(n)
	case int64:
		return float64(n)
	case pgtype.Numeric:
		value, err := n.Float64Value()
		if err == nil && value.Valid && !math.IsNaN(value.Float64) && !math.IsInf(value.Float64, 0) {
			return value.Float64
		}
	default:
		value, err := strconv.ParseFloat(fmt.Sprint(v), 64)
		if err == nil && !math.IsNaN(value) && !math.IsInf(value, 0) {
			return value
		}
	}
	return 0
}

func catalogString(v any) string {
	if v == nil {
		return ""
	}
	if id, ok := v.([16]byte); ok {
		return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	}
	return fmt.Sprint(v)
}

func catalogDefault(v any, fallback string) string {
	if v == nil {
		return fallback
	}
	return catalogString(v)
}

func catalogStrings(v any) []string {
	result := []string{}
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		for _, value := range list {
			if s, ok := value.(string); ok {
				result = append(result, s)
			}
		}
	}
	return result
}

func catalogRating(v any) any {
	if v == nil {
		return nil
	}
	return catalogNumber(v)
}

func catalogInitial(v any) string {
	for _, r := range catalogString(v) {
		return string(r)
	}
	return ""
}

func catalogCover(v any) any {
	id := catalogString(v)
	if id == "" {
		return nil
	}
	base := "/api/v1/media/" + id
	return map[string]any{"mediaId": id, "thumbnailUrl": base + "/thumbnail", "mediumUrl": base + "/medium", "displayUrl": base}
}

func catalogCanteen(row catalogRow) map[string]any {
	return map[string]any{"id": catalogString(row["id"]), "name": catalogString(row["name"]), "shortName": catalogString(row["short_name"]), "location": catalogString(row["location"]), "description": catalogString(row["description"]), "floorIds": catalogStrings(row["floor_ids"])}
}

func (a *App) catalogStallDTO(row catalogRow) map[string]any {
	return catalogStall(row, a.isProd0026())
}

func catalogAddress(value string, production bool) string {
	if production {
		return ecmascriptTrim(value)
	}
	return strings.TrimSpace(value)
}

func catalogFloor(row catalogRow) map[string]any {
	return map[string]any{"id": catalogString(row["id"]), "canteenId": catalogString(row["canteen_id"]), "name": catalogString(row["name"]), "level": catalogNumber(row["level"]), "description": catalogString(row["description"]), "stallIds": catalogStrings(row["stall_ids"])}
}

func catalogStall(row catalogRow, production bool) map[string]any {
	address := catalogAddress(catalogString(row["address"]), production)
	stall := map[string]any{
		"id": catalogString(row["id"]), "canteenId": catalogString(row["canteen_id"]), "floorId": catalogString(row["floor_id"]), "name": catalogString(row["name"]), "initial": catalogInitial(row["name"]),
		"category": catalogDefault(row["primary_category"], "其他"), "primaryCategory": catalogDefault(row["primary_category"], "other"), "description": catalogString(row["description"]), "address": address,
		"openTime": catalogString(row["open_time"]), "rating": catalogRating(row["average_rating"]), "ratingCount": catalogNumber(row["rating_count"]), "reviewCount": 0, "dishIds": catalogStrings(row["dish_ids"]), "floorName": catalogString(row["floor_name"]), "derivedCover": catalogCover(row["derived_cover_media_id"]),
	}
	return stall
}

func catalogOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

const catalogCanteenSelect = `SELECT c.external_id AS id, c.name, c.short_name, c.location, c.description,
COALESCE((SELECT array_agg(f.external_id ORDER BY f.level) FROM floors f WHERE f.canteen_id = c.id), ARRAY[]::text[]) AS floor_ids
FROM canteens c`

const catalogFloorSelect = `SELECT f.external_id AS id, c.external_id AS canteen_id, f.name, f.level, f.description,
COALESCE((SELECT array_agg(s.external_id ORDER BY s.sort_order, s.name) FROM stalls s WHERE s.floor_id = f.id), ARRAY[]::text[]) AS stall_ids
FROM floors f JOIN canteens c ON c.id = f.canteen_id`

func (a *App) catalogStallSelect(includeDishIDs bool) string {
	dishIDs := ""
	if includeDishIDs {
		dishIDs = `COALESCE((SELECT array_agg(d.external_id ORDER BY d.sort_order, d.name) FROM dishes d WHERE d.stall_id = s.id), ARRAY[]::text[]) AS dish_ids,`
	}
	coverJoin, canteenShortName := "", ""
	derivedCover := "candidate_media.id::text"
	if a.isProd0026() {
		coverJoin = `
LEFT JOIN media_assets AS stall_cover ON stall_cover.id=s.cover_media_id AND stall_cover.purpose='STALL_COVER'
AND stall_cover.status='APPROVED' AND stall_cover.deleted_at IS NULL`
		canteenShortName = "c.short_name AS canteen_short_name,"
		derivedCover = "(CASE s.cover_mode WHEN 'MANUAL' THEN stall_cover.id WHEN 'AUTO' THEN candidate_media.id END)::text"
	}
	return `SELECT s.external_id AS id, c.external_id AS canteen_id, c.name AS canteen_name, ` + canteenShortName + ` f.external_id AS floor_id, f.name AS floor_name,
s.name, s.primary_category, s.description, s.address, s.open_time, rating_summary.average_rating, COALESCE(rating_summary.rating_count, 0)::int AS rating_count,
` + dishIDs + derivedCover + ` AS derived_cover_media_id
FROM stalls s JOIN floors f ON f.id = s.floor_id JOIN canteens c ON c.id = f.canteen_id
LEFT JOIN (SELECT d.stall_id, AVG(r.score)::float AS average_rating, COUNT(r.id)::int AS rating_count
FROM dishes d JOIN ratings r ON r.dish_id = d.id GROUP BY d.stall_id) rating_summary ON rating_summary.stall_id = s.id
LEFT JOIN stall_cover_candidates AS candidate ON candidate.stall_id = s.id
LEFT JOIN dishes AS candidate_dish ON candidate_dish.id = candidate.dish_id AND candidate_dish.stall_id = s.id AND candidate_dish.cover_media_id = candidate.media_id
LEFT JOIN media_assets AS candidate_media ON candidate_media.id = candidate.media_id AND candidate_media.id = candidate_dish.cover_media_id
AND candidate_media.purpose = 'DISH_COVER' AND candidate_media.status = 'APPROVED' AND candidate_media.deleted_at IS NULL` + coverJoin
}

const catalogISOTime = "2006-01-02T15:04:05.000Z"

const catalogDishColumns = `SELECT d.external_id AS id, c.external_id AS canteen_id, f.external_id AS floor_id, s.external_id AS stall_id,
d.name, d.category, d.price, d.unit, d.tags, d.description, d.sort_order, cover.id::text AS cover_media_id,
c.short_name AS canteen_name, f.name AS floor_name, s.name AS stall_name, s.address AS stall_address,
rating_summary.average_rating, COALESCE(rating_summary.rating_count, 0)::int AS rating_count`

const catalogDishFrom = `
FROM dishes d JOIN stalls s ON s.id = d.stall_id JOIN floors f ON f.id = s.floor_id JOIN canteens c ON c.id = f.canteen_id
LEFT JOIN media_assets AS cover ON cover.id = d.cover_media_id AND cover.purpose = 'DISH_COVER' AND cover.status = 'APPROVED' AND cover.deleted_at IS NULL
LEFT JOIN (SELECT dish_id, AVG(score)::float AS average_rating, COUNT(*)::int AS rating_count FROM ratings GROUP BY dish_id) rating_summary ON rating_summary.dish_id = d.id`

const catalogDishSelect = catalogDishColumns + catalogDishFrom

type catalogQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func (a *App) catalogQuery(r *http.Request, sql string, args ...any) ([]catalogRow, error) {
	return queryCatalogRows(r.Context(), a.DB, sql, args...)
}

func queryCatalogRows(ctx context.Context, db catalogQuerier, sql string, args ...any) ([]catalogRow, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []catalogRow{}
	for rows.Next() {
		values, err := rows.Values()
		if err != nil {
			return nil, err
		}
		row := catalogRow{}
		for i, field := range rows.FieldDescriptions() {
			row[field.Name] = values[i]
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func catalogMaps(rows []catalogRow, mapper func(catalogRow) map[string]any) []map[string]any {
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, mapper(row))
	}
	return items
}

func catalogFail(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, 500, "INTERNAL_SERVER_ERROR", "Internal server error")
}

func catalogBad(w http.ResponseWriter, r *http.Request, message string) {
	writeError(w, r, 400, "BAD_REQUEST", message)
}

func catalogValidID(id string) bool { return id != "" && len(utf16.Encode([]rune(id))) <= 160 }

func catalogCSV(value string, limit int) []string {
	result, seen := []string{}, map[string]bool{}
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" && !seen[item] {
			result = append(result, item)
			seen[item] = true
			if len(result) == limit {
				break
			}
		}
	}
	return result
}

type catalogScope struct {
	CanteenID string   `json:"canteenId"`
	FloorIDs  []string `json:"floorIds"`
}

func catalogScopes(q url.Values) ([]catalogScope, error) {
	return parseCatalogScopes(q, false)
}

func parseCatalogScopes(q url.Values, production bool) ([]catalogScope, error) {
	if !q.Has("scopes") {
		return nil, nil
	}
	raw := q.Get("scopes")
	if len(utf16.Encode([]rune(raw))) > 32000 || !strings.HasPrefix(strings.TrimSpace(raw), "[") {
		return nil, fmt.Errorf("Invalid filter scopes")
	}
	var scopes []catalogScope
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&scopes); err != nil || len(scopes) > 100 || !json.Valid([]byte(raw)) {
		return nil, fmt.Errorf("Invalid filter scopes")
	}
	// The legacy schema accepts omitted floorIds, but rejects explicit null.
	var objects []map[string]json.RawMessage
	_ = json.Unmarshal([]byte(raw), &objects)
	trim := strings.TrimSpace
	if production {
		trim = func(s string) string { return strings.TrimFunc(s, catalogSearchTrimSpace) }
	}
	for i := range scopes {
		if production {
			for key := range objects[i] {
				if key != "canteenId" && key != "floorIds" {
					return nil, fmt.Errorf("Invalid filter scopes")
				}
			}
		}
		scopes[i].CanteenID = trim(scopes[i].CanteenID)
		if !catalogValidID(scopes[i].CanteenID) || len(scopes[i].FloorIDs) > 100 || string(objects[i]["floorIds"]) == "null" {
			return nil, fmt.Errorf("Invalid filter scopes")
		}
		for j := range scopes[i].FloorIDs {
			scopes[i].FloorIDs[j] = trim(scopes[i].FloorIDs[j])
			if !catalogValidID(scopes[i].FloorIDs[j]) {
				return nil, fmt.Errorf("Invalid filter scopes")
			}
		}
	}
	return scopes, nil
}

func catalogArg(values *[]any, value any) string {
	*values = append(*values, value)
	return "$" + strconv.Itoa(len(*values))
}

func catalogScopeSQL(scopes []catalogScope, values *[]any) string {
	clauses := []string{}
	for _, scope := range scopes {
		clause := "c.external_id = " + catalogArg(values, scope.CanteenID)
		if len(scope.FloorIDs) > 0 {
			clause += " AND f.external_id = ANY(" + catalogArg(values, scope.FloorIDs) + "::text[])"
		}
		clauses = append(clauses, "("+clause+")")
	}
	if len(clauses) == 0 {
		return ""
	}
	return " AND (" + strings.Join(clauses, " OR ") + ")"
}

func catalogCategorySQL(category string, values *[]any) string {
	text := "(d.name || ' ' || array_to_string(d.tags, ' '))"
	patterns := map[string][]string{
		"rice":         {"%盖饭%", "%拌饭%", "%炒饭%", "%饭/面%", "%饭/粉%", "%饭（%", "%饭套餐%", "%自选套餐%", "%选菜套餐%", "%套餐饭%"},
		"noodles":      {"%面%", "%意面%"},
		"rice-noodles": {"%米线%", "%米粉%", "%肠粉%", "%苕粉%", "%土豆粉%", "%炒粉%", "%粉丝%", "%粉/面%", "%粉（%", "%粉%"},
		"snacks":       {"%小吃%", "%包%", "%饺%", "%馄饨%", "%烧麦%", "%馒头%", "%蛋挞%", "%面包%", "%贝果%", "%欧包%", "%蛋糕%", "%串%", "%卤%", "%豆腐脑%", "%豆花%", "%冰粉%", "%豆皮%", "%饼%"},
		"drinks":       {"%饮品%", "%果茶%", "%纯茶%", "%奶茶%", "%奶绿%", "%轻乳茶%", "%水果茶%", "%手摇酸奶%", "%豆浆%", "%牛奶%", "%酸梅汤%", "%果汁%", "%咖啡%", "%米酒%", "%绿豆汤%", "%绿豆沙%", "%椰汁%", "%可乐%", "%奶昔%"},
	}
	categories := catalogCSV(category, math.MaxInt)
	if len(categories) == 0 {
		return ""
	}
	for _, c := range categories {
		if c == "all" {
			return ""
		}
	}
	clauses := []string{}
	for _, c := range categories {
		p, ok := patterns[c]
		if !ok {
			continue
		}
		match := text + " ILIKE ANY(" + catalogArg(values, p) + ")"
		switch c {
		case "rice":
			match = "(" + match + " OR d.name LIKE '%饭')"
		case "noodles":
			match = "(d.name !~ '(面包|米面包|欧包)' AND " + match + ")"
		case "rice-noodles":
			match = "(d.name !~ '粉条' AND " + match + ")"
		}
		clauses = append(clauses, match)
	}
	if len(clauses) == 0 {
		return " AND FALSE"
	}
	return " AND (" + strings.Join(clauses, " OR ") + ")"
}

func catalogBudgetSQL(budget string, values *[]any) string {
	if budget == "" || budget == "all" {
		return ""
	}
	amount := 20
	switch budget {
	case "under-10":
		amount = 10
	case "under-15":
		amount = 15
	case "under-30":
		amount = 30
	}
	parameter := catalogArg(values, amount)
	prefix := " AND d.unit NOT IN ('50g', '两', '斤') AND "
	if strings.HasPrefix(budget, "under-") {
		return prefix + "d.price <= " + parameter
	}
	if budget == "10-20" {
		return prefix + "d.price > 10 AND d.price <= " + parameter
	}
	return prefix + "d.price > " + parameter
}

func (a *App) catalogValidBudget(value string) bool {
	if a.isProd0026() && (value == "under-15" || value == "under-20" || value == "under-30") {
		return true
	}
	return value == "all" || value == "under-10" || value == "10-20" || value == "over-20"
}

func catalogValidPrimary(value string) bool {
	return value == "rice" || value == "noodles" || value == "snack" || value == "dessert" || value == "drink" || value == "other"
}

func (a *App) registerCatalog(mux *http.ServeMux) {
	if a.isProd0026() {
		mux.HandleFunc("GET /api/v1/home/feed", a.homeFeed)
	}
	mux.HandleFunc("GET /api/v1/canteens", func(w http.ResponseWriter, r *http.Request) {
		a.catalogList(w, r, catalogCanteenSelect+" ORDER BY c.sort_order, c.name", catalogCanteen)
	})
	mux.HandleFunc("GET /api/v1/canteens/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.catalogDetail(w, r, catalogCanteenSelect+" WHERE c.external_id = $1", catalogCanteen, "食堂不存在")
	})
	mux.HandleFunc("GET /api/v1/canteens/{id}/floors", func(w http.ResponseWriter, r *http.Request) {
		if !catalogValidID(r.PathValue("id")) {
			catalogBad(w, r, "Invalid id")
			return
		}
		a.catalogList(w, r, catalogFloorSelect+" WHERE c.external_id = $1 ORDER BY f.level", catalogFloor, r.PathValue("id"))
	})
	mux.HandleFunc("GET /api/v1/floors/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.catalogDetail(w, r, catalogFloorSelect+" WHERE f.external_id = $1", catalogFloor, "楼层不存在")
	})
	mux.HandleFunc("GET /api/v1/floors", func(w http.ResponseWriter, r *http.Request) {
		values := []any{}
		where := " WHERE TRUE"
		q := r.URL.Query()
		if ids := catalogCSV(q.Get("ids"), 100); len(ids) > 0 {
			where += " AND f.external_id = ANY(" + catalogArg(&values, ids) + ")"
		}
		if c := q.Get("canteenId"); c != "" {
			where += " AND c.external_id = " + catalogArg(&values, c)
		}
		a.catalogList(w, r, catalogFloorSelect+where+" ORDER BY f.level", catalogFloor, values...)
	})
	for _, path := range []string{"stalls", "stalls/feed", "dishes"} {
		path := path
		mux.HandleFunc("GET /api/v1/"+path, func(w http.ResponseWriter, r *http.Request) {
			a.catalogFilteredList(w, r, path)
		})
	}
	mux.HandleFunc("GET /api/v1/stalls/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.catalogDetail(w, r, a.catalogStallSelect(true)+" WHERE s.external_id = $1", a.catalogStallDTO, "窗口不存在")
	})
	mux.HandleFunc("GET /api/v1/stalls/{id}/dishes", func(w http.ResponseWriter, r *http.Request) {
		if !catalogValidID(r.PathValue("id")) {
			catalogBad(w, r, "Invalid id")
			return
		}
		values := []any{r.PathValue("id")}
		a.catalogDishList(w, r, catalogDishSelect+" WHERE s.external_id = $1"+" ORDER BY d.name", values...)
	})
	mux.HandleFunc("GET /api/v1/dishes/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.catalogDishDetail(w, r, catalogDishSelect+" WHERE d.external_id = $1", "菜品不存在")
	})
	mux.HandleFunc("GET /api/v1/dishes/feed", a.catalogFeed)
	mux.HandleFunc("GET /api/v1/recommendations/random", a.catalogRandom)
	mux.HandleFunc("GET /api/v1/reputation", a.catalogReputation)
	mux.HandleFunc("GET /api/v1/search", a.catalogSearch)
}

func (a *App) catalogList(w http.ResponseWriter, r *http.Request, sql string, mapper func(catalogRow) map[string]any, values ...any) {
	rows, err := a.catalogQuery(r, sql, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	writeData(w, catalogMaps(rows, mapper))
}

func (a *App) catalogDetail(w http.ResponseWriter, r *http.Request, sql string, mapper func(catalogRow) map[string]any, missing string) {
	if !catalogValidID(r.PathValue("id")) {
		catalogBad(w, r, "Invalid id")
		return
	}
	rows, err := a.catalogQuery(r, sql, r.PathValue("id"))
	if err != nil {
		catalogFail(w, r)
		return
	}
	if len(rows) == 0 {
		writeError(w, r, 404, "NOT_FOUND", missing)
		return
	}
	writeData(w, mapper(rows[0]))
}

func (a *App) catalogFilteredList(w http.ResponseWriter, r *http.Request, kind string) {
	q := r.URL.Query()
	production := a.isProd0026() && kind != "dishes"
	if production {
		for _, key := range []string{"scopes", "ids", "canteenId", "floorId", "stallId", "primaryCategory", "primaryCategories"} {
			if len(q[key]) > 1 {
				catalogBad(w, r, "Invalid stall query")
				return
			}
		}
	}
	scopes, err := parseCatalogScopes(q, production)
	if err != nil {
		catalogBad(w, r, err.Error())
		return
	}
	if q.Has("primaryCategory") && !catalogValidPrimary(q.Get("primaryCategory")) {
		catalogBad(w, r, "Invalid primaryCategory")
		return
	}
	if q.Has("primaryCategories") {
		if len(utf16.Encode([]rune(q.Get("primaryCategories")))) > 256 {
			catalogBad(w, r, "Invalid primaryCategories")
			return
		}
		for _, category := range strings.Split(q.Get("primaryCategories"), ",") {
			if !catalogValidPrimary(category) {
				catalogBad(w, r, "Invalid primaryCategories")
				return
			}
		}
	}
	values := []any{}
	where := " WHERE TRUE"
	if kind != "stalls/feed" {
		if ids := catalogCSV(q.Get("ids"), 100); len(ids) > 0 {
			alias := "s"
			if kind == "dishes" {
				alias = "d"
			}
			where += " AND " + alias + ".external_id = ANY(" + catalogArg(&values, ids) + ")"
		}
	}
	if c := q.Get("canteenId"); c != "" {
		where += " AND c.external_id = " + catalogArg(&values, c)
	}
	where += catalogScopeSQL(scopes, &values)
	if c := q.Get("primaryCategories"); c != "" {
		where += " AND s.primary_category = ANY(" + catalogArg(&values, strings.Split(c, ",")) + "::stall_primary_category[])"
	}
	if f := q.Get("floorId"); f != "" {
		where += " AND f.external_id = " + catalogArg(&values, f)
	}
	if kind == "dishes" {
		if s := q.Get("stallId"); s != "" {
			where += " AND s.external_id = " + catalogArg(&values, s)
		}
		a.catalogDishList(w, r, catalogDishSelect+where+" ORDER BY d.name", values...)
		return
	}
	if c := q.Get("primaryCategory"); c != "" {
		where += " AND s.primary_category = " + catalogArg(&values, c)
	}
	mapper := a.catalogStallDTO
	if kind == "stalls/feed" {
		mapper = catalogStallFeed
		if production {
			a.publishedStallFeed(w, r, where, values)
			return
		}
	}
	a.catalogList(w, r, a.catalogStallSelect(kind != "stalls/feed")+where+" ORDER BY s.name", mapper, values...)
}

func (a *App) catalogFeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, err := queryInt(r, "limit", 20, 1, 80)
	validLimit := err == nil
	budget := q.Get("budgetId")
	validBudget := a.catalogValidBudget(budget)
	if a.isProd0026() {
		limit, validLimit = catalogProductionInt(q, "limit", 20, 1, 80)
		for _, key := range []string{"canteenId", "cursor", "browseCategory", "budgetId"} {
			if len(q[key]) > 1 {
				catalogBad(w, r, "Invalid feed query")
				return
			}
		}
	}
	if !validLimit || (q.Has("budgetId") && !validBudget) {
		catalogBad(w, r, "Invalid feed query")
		return
	}
	values := []any{}
	where := " WHERE TRUE"
	canteen, cursor := q.Get("canteenId"), q.Get("cursor")
	if canteen != "" {
		where += " AND c.external_id = " + catalogArg(&values, canteen)
	}
	if cursor != "" && canteen != "" {
		where += " AND d.external_id > " + catalogArg(&values, cursor)
	}
	where += catalogCategorySQL(q.Get("browseCategory"), &values) + catalogBudgetSQL(budget, &values)
	home := cursor == "" && q.Get("browseCategory") == "" && (budget == "" || budget == "all") && limit == 80
	if home && a.isProd0026() && a.publishedDishFeed(w, r, canteen) {
		return
	}
	sql := catalogDishSelect + where + " ORDER BY d.external_id"
	if canteen == "" {
		sql += " LIMIT 1200"
	} else if !home {
		sql += " LIMIT " + catalogArg(&values, limit+1)
	}
	rows, err := a.catalogDishRows(r, sql, false, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	writeData(w, catalogDishFeedPage(rows, limit, home, canteen == "", a.isProd0026()))
}

func catalogLocationQuery(q url.Values) (string, string, error) {
	c, f := strings.TrimSpace(q.Get("canteenId")), strings.TrimSpace(q.Get("floorId"))
	if q.Has("canteenId") && !catalogValidID(c) || q.Has("floorId") && !catalogValidID(f) || f != "" && c == "" {
		return "", "", fmt.Errorf("Invalid location scope; floorId requires canteenId")
	}
	return c, f, nil
}

func (a *App) catalogRandom(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	canteen, floor, err := catalogLocationQuery(q)
	if err != nil {
		catalogBad(w, r, err.Error())
		return
	}
	scopes, err := catalogScopes(q)
	if err != nil || q.Has("budgetId") && !a.catalogValidBudget(q.Get("budgetId")) {
		catalogBad(w, r, "Invalid recommendation query")
		return
	}
	values := []any{}
	where := " WHERE TRUE"
	if canteen != "" {
		where += " AND c.external_id = " + catalogArg(&values, canteen)
	}
	if floor != "" {
		where += " AND f.external_id = " + catalogArg(&values, floor)
	}
	where += catalogScopeSQL(scopes, &values) + catalogCategorySQL(q.Get("browseCategory"), &values) + catalogBudgetSQL(q.Get("budgetId"), &values)
	rows, err := a.catalogDishRows(r, catalogDishSelect+where+" ORDER BY d.external_id", false, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	eligible := make([]catalogDishRow, 0, len(rows))
	for _, row := range rows {
		if row.ID != q.Get("excludeDishId") {
			eligible = append(eligible, row)
		}
	}
	if len(eligible) > 0 {
		writeData(w, catalogDishDTO(eligible[rand.IntN(len(eligible))]))
		return
	}
	if len(rows) > 0 {
		writeData(w, catalogDishDTO(rows[0]))
		return
	}
	writeData(w, nil)
}

func (a *App) catalogReputation(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	production := a.isProd0026()
	period, minimumRatings := "all", int32(1)
	if production && q.Has("period") {
		period = q.Get("period")
		if period != "all" && period != "recent" {
			catalogBad(w, r, "Invalid period")
			return
		}
	}
	limit, err := queryInt(r, "limit", 20, 1, 80)
	validLimit := err == nil
	cursor, err := queryInt(r, "cursor", 0, 0, math.MaxInt)
	validCursor := err == nil
	if production {
		limit, validLimit = catalogProductionInt(q, "limit", 20, 1, 80)
		cursor, validCursor = catalogProductionInt(q, "cursor", 0, 0, 1<<53-1)
		for _, key := range []string{"period", "canteenId", "category"} {
			if len(q[key]) > 1 {
				catalogBad(w, r, "Invalid reputation query")
				return
			}
		}
	}
	if !validLimit {
		catalogBad(w, r, "Invalid limit")
		return
	}
	if !validCursor {
		catalogBad(w, r, "Invalid cursor")
		return
	}
	values := []any{}
	generatedAt := time.Now().UTC().Truncate(time.Millisecond)
	var windowStart any
	if period == "recent" {
		minimumRatings = 3
		start := generatedAt.Add(-30 * 24 * time.Hour)
		windowStart = start.Format(catalogISOTime)
		values = append(values, start, generatedAt)
	}
	where := " WHERE rating_summary.rating_count > 0"
	if c := q.Get("canteenId"); c != "" {
		where += " AND c.external_id = " + catalogArg(&values, c)
	}
	if c := q.Get("category"); c != "" && c != "all" {
		where += " AND d.category = " + catalogArg(&values, c)
	}
	// Reuse the catalog projection to keep cover visibility and legacy display DTO identical.
	sql := strings.Replace(catalogDishSelect, "COALESCE(rating_summary.rating_count, 0)::int AS rating_count", "COALESCE(rating_summary.rating_count, 0)::int AS rating_count, COALESCE(comment_summary.comment_count,0)::int AS comment_count", 1)
	if period == "recent" {
		sql = strings.Replace(sql, "FROM ratings GROUP BY dish_id", "FROM ratings WHERE COALESCE(score_changed_at, created_at) BETWEEN $1 AND $2 GROUP BY dish_id", 1)
	}
	sql += ` LEFT JOIN (SELECT dish_id, COUNT(*) FILTER (WHERE status='PUBLISHED')::int AS comment_count FROM comments GROUP BY dish_id) comment_summary ON comment_summary.dish_id=d.id`
	rows, err := a.catalogDishRows(r, sql+where+" ORDER BY rating_summary.average_rating DESC, rating_summary.rating_count DESC, d.name", true, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	compareName := collate.New(language.SimplifiedChinese).CompareString
	var compareID func(string, string) int
	if production {
		cmpName, closeName := catalogProductionCollator(language.SimplifiedChinese)
		defer closeName()
		compareName = cmpName
		cmpID, closeID := catalogProductionCollator(language.AmericanEnglish)
		defer closeID()
		compareID = cmpID
	}
	// ANCHOR(go-catalog-reputation-page): Rank the same complete candidate set
	// with the same tie order. Sort indices instead of copying large row structs,
	// and construct full DTOs only for this page.
	ranked := make([]int, len(rows))
	for i := range ranked {
		ranked[i] = i
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		a, b := &rows[ranked[i]], &rows[ranked[j]]
		ar, br := a.RatingCount >= minimumRatings, b.RatingCount >= minimumRatings
		if ar != br {
			return ar
		}
		as, bs := catalogDishReputationScore(a), catalogDishReputationScore(b)
		if as != bs {
			return as > bs
		}
		if a.RatingCount != b.RatingCount {
			return a.RatingCount > b.RatingCount
		}
		if period == "all" && a.CommentCount != b.CommentCount {
			return a.CommentCount > b.CommentCount
		}
		if cmp := compareName(a.Name, b.Name); cmp != 0 {
			return cmp < 0
		}
		return production && compareID(a.ID, b.ID) < 0
	})
	start := min(cursor, len(rows))
	end := start + min(limit, len(rows)-start)
	items := make([]map[string]any, 0, end-start)
	for _, index := range ranked[start:end] {
		row := rows[index]
		item := catalogDishDTO(row)
		item["averageRating"] = row.AverageRating.Float64
		item["ratingCount"] = float64(row.RatingCount)
		item["commentCount"] = float64(row.CommentCount)
		item["rankScore"] = catalogDishReputationScore(&row)
		if production {
			item["isRanked"] = row.RatingCount >= minimumRatings
		}
		items = append(items, item)
	}
	result := map[string]any{"items": items, "hasMore": end < len(rows)}
	if production {
		result["period"], result["generatedAt"], result["windowStart"], result["minimumRatings"] = period, generatedAt.Format(catalogISOTime), windowStart, minimumRatings
	}
	if end < len(rows) {
		result["nextCursor"] = strconv.Itoa(end)
	}
	writeData(w, result)
}

func (a *App) catalogSearch(w http.ResponseWriter, r *http.Request) {
	if a.isProd0026() {
		a.catalogProductionSearch(w, r)
		return
	}
	q := r.URL.Query()
	keyword := strings.TrimSpace(q.Get("q"))
	canteen, floor, err := catalogLocationQuery(q)
	if err != nil || keyword == "" || len(utf16.Encode([]rune(keyword))) > 32 {
		catalogBad(w, r, "Invalid search query")
		return
	}
	scopes, err := catalogScopes(q)
	if err != nil {
		catalogBad(w, r, err.Error())
		return
	}
	values := []any{"%" + keyword + "%"}
	where := ""
	if canteen != "" {
		where += " AND c.external_id = " + catalogArg(&values, canteen)
	}
	if floor != "" {
		where += " AND f.external_id = " + catalogArg(&values, floor)
	}
	where += catalogScopeSQL(scopes, &values)
	// Both queries apply the full scope before LIMIT, preventing fallback to another canteen.
	dishRows, err := a.catalogDishRows(r, catalogDishSelect+" WHERE d.name ILIKE $1"+where+" ORDER BY d.external_id LIMIT 20", false, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	stalls, err := a.catalogSearchStalls(r, where, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	dishes := []map[string]any{}
	for _, row := range dishRows {
		dish := catalogDishDTO(row)
		result := map[string]any{}
		for _, key := range []string{"id", "name", "initial", "price", "unit", "stallName", "stallAddress", "floorName", "locationText", "cover", "rating", "ratingCount"} {
			result[key] = dish[key]
		}
		dishes = append(dishes, result)
	}
	result := map[string]any{"dishes": dishes, "stalls": stalls, "total": len(dishes) + len(stalls), "filterVersion": 2}
	if canteen != "" {
		result["scopeCanteenId"] = canteen
	}
	if floor != "" {
		result["scopeFloorId"] = floor
	}
	writeData(w, result)
}

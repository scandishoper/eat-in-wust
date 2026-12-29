package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/language"
)

type homepageLayout struct {
	RecommendationMode string   `json:"recommendationMode"`
	DishIDs            []string `json:"dishIds"`
	StallMode          string   `json:"stallMode"`
	StallIDs           []string `json:"stallIds"`
}

func publishedHomepage(ctx context.Context, db catalogQuerier, canteenID string) (homepageLayout, error) {
	scopes := []string{"all"}
	if canteenID != "" && canteenID != "all" {
		scopes = append(scopes, canteenID)
	}
	rows, err := db.Query(ctx, "SELECT scope_key,published FROM homepage_layouts WHERE scope_key=ANY($1::text[]) AND published IS NOT NULL", scopes)
	if err != nil {
		return homepageLayout{}, err
	}
	defer rows.Close()
	global := homepageLayout{RecommendationMode: "AUTO", StallMode: "DEFAULT"}
	var local *homepageLayout
	for rows.Next() {
		var scope string
		var layout homepageLayout
		if err := rows.Scan(&scope, &layout); err != nil {
			return homepageLayout{}, err
		}
		if scope == "all" {
			global = layout
		} else {
			local = &layout
		}
	}
	if local != nil {
		if local.RecommendationMode != "INHERIT" {
			global.RecommendationMode, global.DishIDs = local.RecommendationMode, local.DishIDs
		}
		if local.StallMode != "INHERIT" {
			global.StallMode, global.StallIDs = local.StallMode, local.StallIDs
		}
	}
	return global, rows.Err()
}

func catalogStallFeed(row catalogRow) map[string]any {
	stall := catalogStall(row, true)
	delete(stall, "dishIds")
	return stall
}

func orderHomepageStalls(rows []catalogRow, layout homepageLayout) {
	if layout.StallMode != "MANUAL" || len(layout.StallIDs) == 0 {
		return
	}
	rank := make(map[string]int, len(layout.StallIDs))
	for i, id := range layout.StallIDs {
		rank[id] = len(layout.StallIDs) - i
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return rank[catalogString(rows[i]["id"])] > rank[catalogString(rows[j]["id"])]
	})
}

func (a *App) publishedStallFeed(w http.ResponseWriter, r *http.Request, where string, values []any) {
	rows, err := a.catalogQuery(r, a.catalogStallSelect(false)+where+" ORDER BY s.name,s.external_id", values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	layout, err := publishedHomepage(r.Context(), a.DB, r.URL.Query().Get("canteenId"))
	if err != nil {
		catalogFail(w, r)
		return
	}
	orderHomepageStalls(rows, layout)
	writeData(w, catalogMaps(rows, catalogStallFeed))
}

func (a *App) publishedDishFeed(w http.ResponseWriter, r *http.Request, canteenID string) bool {
	layout, err := publishedHomepage(r.Context(), a.DB, canteenID)
	if err != nil {
		catalogFail(w, r)
		return true
	}
	if (layout.RecommendationMode != "MANUAL" && layout.RecommendationMode != "MIXED") || len(layout.DishIDs) == 0 {
		return false
	}
	var scope any
	if r.URL.Query().Has("canteenId") {
		scope = canteenID
	}
	rows, err := a.catalogDishRows(r, catalogDishSelect+` WHERE d.external_id=ANY($1::text[])
		AND ($2::text IS NULL OR c.external_id=$2) ORDER BY array_position($1::text[],d.external_id) LIMIT 5`, false, layout.DishIDs, scope)
	if err != nil {
		catalogFail(w, r)
		return true
	}
	if len(rows) == 0 {
		return false
	}
	writeData(w, map[string]any{"items": catalogDishDTOs(rows), "hasMore": false})
	return true
}

func homepageJitter(day, scope, id string) float64 {
	// JS hashes UTF-16 code units, including both halves of a surrogate pair.
	var hash uint32 = 2166136261
	for _, unit := range utf16.Encode([]rune(day + ":" + scope + ":" + id)) {
		hash = (hash ^ uint32(unit)) * 16777619
	}
	return float64(hash%1000) / 10000
}

func homepageRecommendations(rows []catalogDishRow, layout homepageLayout, scope, day string) (string, []catalogDishRow) {
	valid := make(map[string]catalogDishRow, len(rows))
	for _, row := range rows {
		if row.ID != "" && row.Name != "" {
			valid[row.ID] = row
		}
	}
	chosen := make([]catalogDishRow, 0, min(80, len(rows)))
	used := make(map[string]bool, len(layout.DishIDs))
	for _, id := range layout.DishIDs {
		if row, ok := valid[id]; ok {
			chosen = append(chosen, row)
			used[id] = true
		}
	}
	mode := "AUTO"
	if len(chosen) > 0 {
		switch layout.RecommendationMode {
		case "MANUAL":
			return "MANUAL", chosen
		case "MIXED":
			mode = "MIXED"
		default:
			chosen = chosen[:0]
			clear(used)
		}
	}
	type candidate struct {
		row   catalogDishRow
		score float64
	}
	ranked := make([]candidate, 0, len(valid)-len(used))
	for _, row := range rows {
		if _, ok := valid[row.ID]; !ok || used[row.ID] {
			continue
		}
		count, rating := float64(row.RatingCount), row.AverageRating.Float64
		score := homepageJitter(day, scope, row.ID)
		if rating != 0 && count > 0 {
			score += (rating*count+4.2*5)/(count+5) + math.Min(.32, math.Log1p(count)*.06)
		}
		ranked = append(ranked, candidate{row, score})
	}
	compare, closeCollator := catalogProductionCollator(language.AmericanEnglish)
	defer closeCollator()
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return compare(ranked[i].row.ID, ranked[j].row.ID) < 0
	})
	for len(ranked) > 0 && len(chosen) < 80 {
		stalls, categories := map[string]bool{}, map[string]bool{}
		for _, row := range chosen[len(chosen)/5*5:] {
			stalls[row.StallID] = true
			categories[catalogDishDefault(row.Category, "其他")] = true
		}
		best := -1
		for i, item := range ranked {
			if stalls[item.row.StallID] {
				continue
			}
			if best == -1 {
				best = i
			}
			if !categories[catalogDishDefault(item.row.Category, "其他")] {
				best = i
				break
			}
		}
		if best == -1 {
			best = 0
		}
		chosen = append(chosen, ranked[best].row)
		ranked = append(ranked[:best], ranked[best+1:]...)
	}
	return mode, chosen
}

func (a *App) homeFeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	canteenID, clientVersion := q.Get("canteenId"), q.Get("version")
	if len(q["canteenId"]) > 1 || len(q["version"]) > 1 ||
		(q.Has("canteenId") && !catalogValidID(canteenID)) || len(utf16.Encode([]rune(clientVersion))) > 64 {
		catalogBad(w, r, "Invalid home feed query")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	tx, err := a.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		catalogFail(w, r)
		return
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout='10s'"); err != nil {
		catalogFail(w, r)
		return
	}
	where, values := "", []any{}
	if canteenID != "" {
		var found int
		err = tx.QueryRow(ctx, "SELECT 1 FROM canteens WHERE external_id=$1", canteenID).Scan(&found)
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.Commit(ctx); err != nil {
				catalogFail(w, r)
				return
			}
			writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]string{"code": "SCOPE_NOT_FOUND", "message": "食堂不存在"}})
			return
		}
		if err != nil {
			catalogFail(w, r)
			return
		}
		where, values = " WHERE c.external_id=$1", []any{canteenID}
	}
	layout, err := publishedHomepage(ctx, tx, canteenID)
	if err != nil {
		catalogFail(w, r)
		return
	}
	dishes, err := a.queryCatalogDishRows(ctx, tx, catalogDishSelect+where, false, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	stalls, err := queryCatalogRows(ctx, tx, a.catalogStallSelect(false)+where+" ORDER BY s.name,s.external_id", values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	orderHomepageStalls(stalls, layout)
	scope := catalogOr(canteenID, "all")
	day := time.Now().UTC().Add(8 * time.Hour).Format(time.DateOnly)
	mode, selected := homepageRecommendations(dishes, layout, scope, day)
	content := map[string]any{"schemaVersion": 1, "scope": scope, "recommendationMode": mode,
		"recommendations": catalogDishDTOs(selected), "stalls": catalogMaps(stalls, catalogStallFeed)}
	version := homepageVersion(content)
	if err := tx.Commit(ctx); err != nil {
		catalogFail(w, r)
		return
	}
	if clientVersion == version {
		writeData(w, map[string]any{"schemaVersion": 1, "version": version, "unchanged": true})
		return
	}
	content["version"], content["unchanged"] = version, false
	writeData(w, content)
}

var homepageKeys = []string{"schemaVersion", "scope", "recommendationMode", "recommendations", "stalls"}
var homepageDishKeys = []string{"id", "canteenId", "floorId", "stallId", "name", "initial", "category", "price", "unit", "tags", "description", "sortOrder", "canteenName", "floorName", "stallName", "stallAddress", "locationText", "rating", "ratingCount", "reviewCount", "cover"}
var homepageStallKeys = []string{"id", "canteenId", "floorId", "name", "initial", "category", "primaryCategory", "description", "address", "openTime", "rating", "ratingCount", "reviewCount", "floorName", "derivedCover"}
var homepageCoverKeys = []string{"mediaId", "thumbnailUrl", "mediumUrl", "displayUrl"}

func homepageVersion(content map[string]any) string {
	var jsonText strings.Builder
	writeHomepageObject(&jsonText, content, homepageKeys)
	sum := sha256.Sum256([]byte(jsonText.String()))
	return hex.EncodeToString(sum[:])
}

// JSON.stringify preserves the insertion order of object members and emits
// literal Unicode (including U+2028/U+2029). Both matter for version parity.
func writeHomepageObject(out *strings.Builder, object map[string]any, keys []string) {
	out.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			out.WriteByte(',')
		}
		writeHomepageString(out, key)
		out.WriteByte(':')
		switch v := object[key].(type) {
		case map[string]any:
			writeHomepageObject(out, v, homepageCoverKeys)
		case []map[string]any:
			itemKeys := homepageDishKeys
			if key == "stalls" {
				itemKeys = homepageStallKeys
			}
			out.WriteByte('[')
			for i, item := range v {
				if i > 0 {
					out.WriteByte(',')
				}
				writeHomepageObject(out, item, itemKeys)
			}
			out.WriteByte(']')
		case string:
			writeHomepageString(out, v)
		case []string:
			out.WriteByte('[')
			for i, item := range v {
				if i > 0 {
					out.WriteByte(',')
				}
				writeHomepageString(out, item)
			}
			out.WriteByte(']')
		default:
			data, _ := json.Marshal(v)
			out.Write(data)
		}
	}
	out.WriteByte('}')
}

func writeHomepageString(out *strings.Builder, value string) {
	out.WriteByte('"')
	for _, c := range value {
		switch c {
		case '"', '\\':
			out.WriteByte('\\')
			out.WriteRune(c)
		case '\b':
			out.WriteString(`\b`)
		case '\f':
			out.WriteString(`\f`)
		case '\n':
			out.WriteString(`\n`)
		case '\r':
			out.WriteString(`\r`)
		case '\t':
			out.WriteString(`\t`)
		default:
			if c < 0x20 {
				const hexDigits = "0123456789abcdef"
				out.WriteString(`\u00`)
				out.WriteByte(hexDigits[c>>4])
				out.WriteByte(hexDigits[c&15])
			} else {
				out.WriteRune(c)
			}
		}
	}
	out.WriteByte('"')
}

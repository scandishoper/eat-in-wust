package api

import (
	"math"
	"sort"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The original generic mapping and feed selection remain test-only oracles.
// Production dish reads use typed rows and construct DTOs after selection.
func catalogDish(row catalogRow) map[string]any {
	canteen, floor, stall := catalogString(row["canteen_name"]), catalogString(row["floor_name"]), catalogString(row["stall_name"])
	address := strings.TrimSpace(catalogString(row["stall_address"]))
	location := catalogOr(canteen, "食堂待补充") + " · " + catalogOr(floor, "楼层待补充") + " · " + catalogOr(stall, "窗口待补充")
	if address != "" {
		location = address + " · " + catalogOr(stall, "窗口待补充")
	}
	return map[string]any{
		"id": catalogString(row["id"]), "canteenId": catalogString(row["canteen_id"]), "floorId": catalogString(row["floor_id"]), "stallId": catalogString(row["stall_id"]),
		"name": catalogString(row["name"]), "initial": catalogInitial(row["name"]), "category": catalogDefault(row["category"], "其他"), "price": catalogNumber(row["price"]), "unit": catalogDefault(row["unit"], "份"), "tags": catalogStrings(row["tags"]),
		"description": catalogString(row["description"]), "sortOrder": catalogNumber(row["sort_order"]), "canteenName": canteen, "floorName": floor, "stallName": stall, "stallAddress": address, "locationText": location,
		"rating": catalogRating(row["average_rating"]), "ratingCount": catalogNumber(row["rating_count"]), "reviewCount": 0, "cover": catalogCover(row["cover_media_id"]),
	}
}

func catalogRecommendationScore(row catalogRow) float64 {
	count, rating := math.Max(0, catalogNumber(row["rating_count"])), catalogNumber(row["average_rating"])
	if row["average_rating"] == nil || rating <= 0 || count <= 0 {
		return 0
	}
	return (math.Min(5, rating)*count+4.2*5)/(count+5) + math.Min(.32, math.Log1p(count)*.06)
}

func catalogRank(rows []catalogRow) {
	c := collate.New(language.English)
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		ar, br := a["average_rating"] != nil && catalogNumber(a["rating_count"]) > 0, b["average_rating"] != nil && catalogNumber(b["rating_count"]) > 0
		if ar != br {
			return ar
		}
		as, bs := catalogRecommendationScore(a), catalogRecommendationScore(b)
		if as != bs {
			return as > bs
		}
		return c.CompareString(catalogString(a["id"]), catalogString(b["id"])) < 0
	})
}

func catalogFeedPage(rows []catalogRow, limit int, home, campus bool) map[string]any {
	if campus {
		groups, order := map[string][]catalogRow{}, []string{}
		for _, row := range rows {
			key := catalogString(row["canteen_id"])
			if _, exists := groups[key]; !exists {
				order = append(order, key)
			}
			groups[key] = append(groups[key], row)
		}
		per := max(1, int(math.Ceil(float64(limit)/float64(max(len(order), 1)))))
		more := false
		for _, key := range order {
			if home {
				catalogRank(groups[key])
			}
			if len(groups[key]) > per {
				more = true
				groups[key] = groups[key][:per]
			}
		}
		selected := []catalogRow{}
		for index := 0; len(selected) < limit; index++ {
			added := false
			for _, key := range order {
				if index < len(groups[key]) && len(selected) < limit {
					selected = append(selected, groups[key][index])
					added = true
				}
			}
			if !added {
				break
			}
		}
		return map[string]any{"items": catalogMaps(selected, catalogDish), "hasMore": more}
	}
	if home {
		catalogRank(rows)
	}
	more := len(rows) > limit
	selected := rows[:min(limit, len(rows))]
	result := map[string]any{"items": catalogMaps(selected, catalogDish), "hasMore": more}
	if !home && more && len(selected) > 0 {
		result["nextCursor"] = catalogString(selected[len(selected)-1]["id"])
	}
	return result
}

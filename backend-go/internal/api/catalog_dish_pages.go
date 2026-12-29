package api

import (
	"math"
	"net/http"
	"sort"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

func catalogDishDTOs(rows []catalogDishRow) []map[string]any {
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, catalogDishDTO(row))
	}
	return items
}

func (a *App) catalogDishList(w http.ResponseWriter, r *http.Request, sql string, values ...any) {
	rows, err := a.catalogDishRows(r, sql, false, values...)
	if err != nil {
		catalogFail(w, r)
		return
	}
	writeData(w, catalogDishDTOs(rows))
}

func (a *App) catalogDishDetail(w http.ResponseWriter, r *http.Request, sql, missing string) {
	if !catalogValidID(r.PathValue("id")) {
		catalogBad(w, r, "Invalid id")
		return
	}
	rows, err := a.catalogDishRows(r, sql, false, r.PathValue("id"))
	if err != nil {
		catalogFail(w, r)
		return
	}
	if len(rows) == 0 {
		writeError(w, r, 404, "NOT_FOUND", missing)
		return
	}
	writeData(w, catalogDishDTO(rows[0]))
}

func catalogDishRecommendationScore(row *catalogDishRow) float64 {
	count, rating := math.Max(0, float64(row.RatingCount)), row.AverageRating.Float64
	if !row.AverageRating.Valid || rating <= 0 || count <= 0 {
		return 0
	}
	return (math.Min(5, rating)*count+4.2*5)/(count+5) + math.Min(.32, math.Log1p(count)*.06)
}

func catalogProductionCollator(tag language.Tag) (func(string, string) int, func()) {
	if cmp, close := catalogNativeCollator(tag.String()); cmp != nil {
		return cmp, close
	}
	return collate.New(tag).CompareString, func() {}
}

func catalogRankDishes(rows []catalogDishRow, compare func(string, string) int) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := &rows[i], &rows[j]
		ar, br := a.AverageRating.Valid && a.RatingCount > 0, b.AverageRating.Valid && b.RatingCount > 0
		if ar != br {
			return ar
		}
		as, bs := catalogDishRecommendationScore(a), catalogDishRecommendationScore(b)
		if as != bs {
			return as > bs
		}
		return compare(a.ID, b.ID) < 0
	})
}

// ANCHOR(go-catalog-feed-selection): Keep the original candidate limit,
// canteen interleaving, ranking and cursor rules; only map the selected page.
func catalogDishFeedPage(rows []catalogDishRow, limit int, home, campus, production bool) map[string]any {
	var compare func(string, string) int
	if home {
		if production {
			cmp, close := catalogProductionCollator(language.AmericanEnglish)
			defer close()
			compare = cmp
		} else {
			compare = collate.New(language.English).CompareString
		}
	}
	if campus {
		groups, order := map[string][]catalogDishRow{}, []string{}
		for _, row := range rows {
			key := row.CanteenID
			if _, exists := groups[key]; !exists {
				order = append(order, key)
			}
			groups[key] = append(groups[key], row)
		}
		per := max(1, int(math.Ceil(float64(limit)/float64(max(len(order), 1)))))
		more := false
		for _, key := range order {
			if home {
				catalogRankDishes(groups[key], compare)
			}
			if len(groups[key]) > per {
				more = true
				groups[key] = groups[key][:per]
			}
		}
		selected := make([]catalogDishRow, 0, min(limit, len(rows)))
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
		return map[string]any{"items": catalogDishDTOs(selected), "hasMore": more}
	}
	if home {
		catalogRankDishes(rows, compare)
	}
	more := len(rows) > limit
	selected := rows[:min(limit, len(rows))]
	result := map[string]any{"items": catalogDishDTOs(selected), "hasMore": more}
	if !home && more && len(selected) > 0 {
		result["nextCursor"] = selected[len(selected)-1].ID
	}
	return result
}

func catalogDishReputationScore(row *catalogDishRow) float64 {
	rating, count := row.AverageRating.Float64, float64(row.RatingCount)
	return (rating*count + 17.5) / (count + 5)
}

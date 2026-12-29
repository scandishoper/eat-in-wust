package api

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5/pgtype"
)

// catalogDishRow retains nullable database fields until a selected dish becomes
// a public DTO. It avoids allocating a field-name map for every candidate.
type catalogDishRow struct {
	production                                      bool
	ID, CanteenID, FloorID, StallID, Name           string
	Category, Unit, Description, CoverMediaID       pgtype.Text
	CanteenName, FloorName, StallName, StallAddress pgtype.Text
	Price                                           pgtype.Numeric
	Tags                                            []string
	SortOrder, RatingCount, CommentCount            int32
	AverageRating                                   pgtype.Float8
}

// catalogDishRows scans the catalogDishSelect projection in its declared order.
// Reputation adds comment_count as its final column; its rating/cover semantics
// stay in the shared SQL rather than being reconstructed in the scanner.
func (a *App) catalogDishRows(r *http.Request, sql string, withComments bool, args ...any) ([]catalogDishRow, error) {
	return a.queryCatalogDishRows(r.Context(), a.DB, sql, withComments, args...)
}

func (a *App) queryCatalogDishRows(ctx context.Context, db catalogQuerier, sql string, withComments bool, args ...any) ([]catalogDishRow, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var row catalogDishRow
	var tags []pgtype.Text
	destinations := []any{&row.ID, &row.CanteenID, &row.FloorID, &row.StallID, &row.Name,
		&row.Category, &row.Price, &row.Unit, &tags, &row.Description, &row.SortOrder, &row.CoverMediaID,
		&row.CanteenName, &row.FloorName, &row.StallName, &row.StallAddress, &row.AverageRating, &row.RatingCount}
	if withComments {
		destinations = append(destinations, &row.CommentCount)
	}
	result := make([]catalogDishRow, 0)
	for rows.Next() {
		row = catalogDishRow{production: a.isProd0026()}
		tags = nil
		if err := rows.Scan(destinations...); err != nil {
			return nil, err
		}
		// Legacy text[] can contain NULL elements even though the column itself
		// is NOT NULL. Preserve catalogStrings' filtering and give each row its
		// own tag slice instead of retaining a decoder's array destination.
		row.Tags = make([]string, 0, len(tags))
		for _, tag := range tags {
			if tag.Valid {
				row.Tags = append(row.Tags, tag.String)
			}
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func catalogDishText(value pgtype.Text) string {
	if !value.Valid {
		return ""
	}
	return value.String
}

func catalogDishDefault(value pgtype.Text, fallback string) string {
	if !value.Valid {
		return fallback
	}
	return value.String
}

// catalogDishDTO preserves the legacy catalogDish wire format, including null
// ratings and category/unit defaults that apply to NULL but not empty strings.
func catalogDishDTO(row catalogDishRow) map[string]any {
	canteen, floor, stall := catalogDishText(row.CanteenName), catalogDishText(row.FloorName), catalogDishText(row.StallName)
	address := catalogAddress(catalogDishText(row.StallAddress), row.production)
	location := catalogOr(canteen, "食堂待补充") + " · " + catalogOr(floor, "楼层待补充") + " · " + catalogOr(stall, "窗口待补充")
	if address != "" {
		location = address + " · " + catalogOr(stall, "窗口待补充")
	}
	initial := ""
	for _, r := range row.Name {
		initial = string(r)
		break
	}
	tags := row.Tags
	if tags == nil {
		tags = []string{}
	}
	var rating any
	if row.AverageRating.Valid {
		rating = row.AverageRating.Float64
	}
	dish := map[string]any{
		"id": row.ID, "canteenId": row.CanteenID, "floorId": row.FloorID, "stallId": row.StallID,
		"name": row.Name, "initial": initial, "category": catalogDishDefault(row.Category, "其他"),
		"price": catalogNumber(row.Price), "unit": catalogDishDefault(row.Unit, "份"), "tags": tags,
		"description": catalogDishText(row.Description), "sortOrder": float64(row.SortOrder),
		"canteenName": canteen, "floorName": floor, "stallName": stall, "stallAddress": address, "locationText": location,
		"rating": rating, "ratingCount": float64(row.RatingCount), "reviewCount": 0,
		"cover": catalogCover(catalogDishText(row.CoverMediaID)),
	}
	return dish
}

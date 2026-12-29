package api

import (
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
)

type catalogSearchStallRow struct {
	id, name                                     string
	description, address, canteenName, floorName pgtype.Text
}

func (row catalogSearchStallRow) dto() map[string]any {
	canteen := row.canteenName.String
	if !row.canteenName.Valid {
		canteen = "未知食堂"
	}
	floor := catalogOr(row.floorName.String, "未知楼层")
	address := strings.TrimSpace(row.address.String)
	result := map[string]any{
		"id": row.id, "name": row.name, "description": row.description.String,
		"address": address, "canteenName": canteen, "floorName": floor,
		"locationText": catalogOr(address, canteen+" · "+floor),
	}
	return result
}

// catalogSearchStalls keeps the existing scoped search ordering while selecting
// only public search fields. Ratings, dish IDs and covers are not used by this
// DTO, so their aggregates and joins must not run for every window search.
func (a *App) catalogSearchStalls(r *http.Request, scopeSQL string, values ...any) ([]map[string]any, error) {
	// scopeSQL is assembled by the catalog scope helpers; all request values
	// remain bound parameters, and the full scope is applied before LIMIT.
	columns := "SELECT s.external_id AS id, s.name, s.description, s.address, c.name AS canteen_name, f.name AS floor_name"
	rows, err := a.DB.Query(r.Context(), columns+`
FROM stalls s JOIN floors f ON f.id = s.floor_id JOIN canteens c ON c.id = f.canteen_id
WHERE s.name ILIKE $1`+scopeSQL+" ORDER BY s.external_id LIMIT 20", values...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]map[string]any, 0, 20)
	for rows.Next() {
		var row catalogSearchStallRow
		fields := []any{&row.id, &row.name, &row.description, &row.address, &row.canteenName, &row.floorName}
		if err = rows.Scan(fields...); err != nil {
			return nil, err
		}
		result = append(result, row.dto())
	}
	return result, rows.Err()
}

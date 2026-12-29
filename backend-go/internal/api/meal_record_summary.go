package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (a *App) mealOverview(w http.ResponseWriter, r *http.Request, ownerID string) error {
	month, start, end, err := mealMonthQuery(r)
	if err != nil {
		return err
	}
	var total int
	err = a.DB.QueryRow(r.Context(), `SELECT count(*)::int FROM meal_records WHERE user_id=$1 AND deleted_at IS NULL AND eaten_at >= $2 AND eaten_at < $3`, ownerID, start, end).Scan(&total)
	if err != nil {
		return err
	}
	writeData(w, map[string]any{"month": month, "total": total})
	return nil
}

func (a *App) mealRecentDishes(w http.ResponseWriter, r *http.Request, ownerID string) error {
	rows, err := a.DB.Query(r.Context(), `SELECT dish_id,snapshot FROM (
		SELECT DISTINCT ON (m.dish_id) d.external_id AS dish_id,m.snapshot,m.eaten_at,m.id
		FROM meal_records m JOIN dishes d ON d.id=m.dish_id
		WHERE m.user_id=$1 AND m.deleted_at IS NULL ORDER BY m.dish_id,m.eaten_at DESC,m.id DESC
		) recent ORDER BY eaten_at DESC,id DESC LIMIT 12`, ownerID)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := make([]map[string]any, 0, 12)
	for rows.Next() {
		var dishID string
		var snapshot map[string]any
		if err := rows.Scan(&dishID, &snapshot); err != nil {
			return err
		}
		item := map[string]any{"dishId": dishID, "locationText": mealLocation(snapshot)}
		if name, exists := snapshot["dishName"]; exists {
			item["dishName"] = name
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	writeData(w, items)
	return nil
}

func (a *App) mealRecentFoods(w http.ResponseWriter, r *http.Request, ownerID string) error {
	ctx := r.Context()
	rows, err := mealRows(ctx, a.DB, mealSelect+` WHERE m.user_id=$1 AND m.deleted_at IS NULL ORDER BY m.eaten_at DESC,m.id DESC LIMIT 100`, ownerID)
	if err != nil {
		return err
	}
	seen := make(map[string]bool)
	data := make([]map[string]any, 0, 12)
	ids := make([]string, 0, 12)
	for _, row := range rows {
		name := mealSnapshotText(row.snapshot, "dishName")
		if strings.TrimSpace(name) == "" {
			continue
		}
		shop, location := mealSnapshotText(row.snapshot, "stallName"), mealSnapshotText(row.snapshot, "customLocation")
		encoded, _ := json.Marshal([]any{row.dish, row.stall, name, row.snapshot["stallName"], row.snapshot["customLocation"]})
		key := string(encoded)
		if seen[key] {
			continue
		}
		seen[key] = true
		ids = append(ids, row.id)
		data = append(data, map[string]any{"recordId": row.id, "dishId": row.dishExternal, "stallId": row.snapshot["stallId"],
			"dishName": name, "shopName": shop, "customLocation": location, "sourceKind": row.kind, "locationText": mealLocation(row.snapshot)})
		if len(data) == 12 {
			break
		}
	}
	if len(ids) != 0 {
		photos, err := listMealPhotoLinks(ctx, a.DB, ids)
		if err != nil {
			return err
		}
		for i, id := range ids {
			if linked := photos[id]; len(linked) != 0 {
				data[i]["photo"] = linked[0]
			}
		}
	}
	writeData(w, data)
	return nil
}

const mealIdentitySQL = `CASE WHEN dish_id IS NOT NULL THEN 'dish:'||dish_id::text
	WHEN NULLIF(btrim(snapshot->>'dishName'),'') IS NULL THEN NULL ELSE
	jsonb_build_array(source_kind,stall_id,lower(btrim(snapshot->>'dishName')),lower(btrim(COALESCE(snapshot->>'stallName',''))),lower(btrim(COALESCE(snapshot->>'customLocation',''))))::text END`

type mealSummaryNamedCount struct {
	Name  *string `json:"name"`
	Count int     `json:"count"`
}
type mealSummaryNote struct {
	ID   string `json:"id"`
	Note string `json:"note"`
}

func (a *App) mealSummary(w http.ResponseWriter, r *http.Request, ownerID string) error {
	month, start, end, err := mealMonthQuery(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	args := []any{ownerID, start, end}
	data := struct {
		Month          string                  `json:"month"`
		Total          int                     `json:"total"`
		Good           int                     `json:"good"`
		Normal         int                     `json:"normal"`
		Bad            int                     `json:"bad"`
		DistinctDishes int                     `json:"distinctDishes"`
		Canteens       []mealSummaryNamedCount `json:"canteens"`
		Frequent       []mealSummaryNamedCount `json:"frequent"`
		Notes          []mealSummaryNote       `json:"notes"`
		Photos         []mealPhoto             `json:"photos"`
		Highlights     []map[string]any        `json:"highlights"`
	}{Month: month}
	const scope = ` WHERE user_id=$1 AND deleted_at IS NULL AND eaten_at >= $2 AND eaten_at < $3`
	err = a.DB.QueryRow(ctx, `SELECT count(*)::int,count(*) FILTER (WHERE verdict='GOOD')::int,
		count(*) FILTER (WHERE verdict='NORMAL')::int,count(*) FILTER (WHERE verdict='BAD')::int,
		count(DISTINCT (`+mealIdentitySQL+`))::int FROM meal_records`+scope, args...).
		Scan(&data.Total, &data.Good, &data.Normal, &data.Bad, &data.DistinctDishes)
	if err != nil {
		return err
	}
	for _, count := range []struct {
		query string
		items *[]mealSummaryNamedCount
	}{
		{`SELECT snapshot->>'canteenName' AS name,count(*)::int AS count FROM meal_records` + scope +
			` AND source_kind<>'CUSTOM' AND NULLIF(snapshot->>'canteenName','') IS NOT NULL GROUP BY name ORDER BY count DESC,name`, &data.Canteens},
		{`SELECT snapshot->>'dishName' AS name,count(*)::int AS count FROM meal_records` + scope +
			` AND (` + mealIdentitySQL + `) IS NOT NULL GROUP BY (` + mealIdentitySQL + `),name ORDER BY count DESC,name LIMIT 3`, &data.Frequent},
	} {
		rows, err := a.DB.Query(ctx, count.query, args...)
		if err != nil {
			return err
		}
		*count.items, err = pgx.CollectRows(rows, pgx.RowToStructByPos[mealSummaryNamedCount])
		if err != nil {
			return err
		}
	}
	rows, err := a.DB.Query(ctx, `SELECT id::text,note FROM meal_records`+scope+
		` AND note IS NOT NULL AND btrim(note)<>'' ORDER BY eaten_at DESC,id DESC LIMIT 5`, args...)
	if err != nil {
		return err
	}
	data.Notes, err = pgx.CollectRows(rows, pgx.RowToStructByPos[mealSummaryNote])
	if err != nil {
		return err
	}
	rows, err = a.DB.Query(ctx, `WITH ranked AS (SELECT l.meal_record_id,l.media_id,l.sort_order,m.eaten_at,
		row_number() OVER (PARTITION BY (m.eaten_at AT TIME ZONE 'Asia/Shanghai')::date ORDER BY l.sort_order,m.eaten_at DESC,l.media_id) AS day_rank
		FROM meal_record_media l JOIN meal_records m ON m.id=l.meal_record_id JOIN media_assets a ON a.id=l.media_id
		WHERE m.user_id=$1 AND m.deleted_at IS NULL AND m.eaten_at >= $2 AND m.eaten_at < $3 AND a.purpose='MEAL_RECORD' AND a.status='UPLOADED' AND a.deleted_at IS NULL)
		SELECT meal_record_id::text,media_id::text FROM ranked ORDER BY sort_order,day_rank,eaten_at DESC,media_id DESC LIMIT 9`, args...)
	if err != nil {
		return err
	}
	data.Photos = []mealPhoto{}
	for rows.Next() {
		var recordID, mediaID string
		if err := rows.Scan(&recordID, &mediaID); err != nil {
			rows.Close()
			return err
		}
		data.Photos = append(data.Photos, mapMealPhoto(recordID, mediaID))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	highlights, err := mealRows(ctx, a.DB, `WITH candidates AS (
		SELECT m.id,m.eaten_at,EXISTS(SELECT 1 FROM meal_record_media l JOIN media_assets a ON a.id=l.media_id
			WHERE l.meal_record_id=m.id AND a.purpose='MEAL_RECORD' AND a.status='UPLOADED' AND a.deleted_at IS NULL) AS has_photo
		FROM meal_records m WHERE m.user_id=$1 AND m.deleted_at IS NULL AND m.eaten_at >= $2 AND m.eaten_at < $3),
		ranked AS (SELECT *,row_number() OVER(PARTITION BY (eaten_at AT TIME ZONE 'Asia/Shanghai')::date
			ORDER BY has_photo DESC,eaten_at DESC,id DESC) AS day_rank FROM candidates),
		chosen AS (SELECT * FROM ranked ORDER BY day_rank,has_photo DESC,eaten_at DESC,id DESC LIMIT 6)
		`+mealSelect+` JOIN chosen ON chosen.id=m.id ORDER BY m.eaten_at DESC,m.id DESC`, args...)
	if err != nil {
		return err
	}
	data.Highlights, err = mealsWithPhotos(ctx, a.DB, highlights)
	if err != nil {
		return err
	}
	writeData(w, data)
	return nil
}

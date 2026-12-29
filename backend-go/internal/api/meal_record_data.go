package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const mealSelect = `SELECT m.id::text,m.dish_id::text,m.stall_id::text,d.external_id,m.source_kind,m.snapshot,m.eaten_at,m.meal_period,
	m.verdict,m.note,m.linked_comment_id::text,c.status::text,m.created_at,m.updated_at
	FROM meal_records m LEFT JOIN dishes d ON d.id=m.dish_id LEFT JOIN comments c ON c.id=m.linked_comment_id`

type mealRow struct {
	id, kind                       string
	dish, stall, dishExternal      *string
	period, verdict, note          *string
	linkedCommentID, commentStatus *string
	snapshot                       map[string]any
	eatenAt, createdAt, updatedAt  time.Time
}

func mealRows(ctx context.Context, db discussionQuerier, query string, args ...any) ([]mealRow, error) {
	rows, err := db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (mealRow, error) {
		var item mealRow
		err := row.Scan(&item.id, &item.dish, &item.stall, &item.dishExternal, &item.kind, &item.snapshot,
			&item.eatenAt, &item.period, &item.verdict, &item.note, &item.linkedCommentID, &item.commentStatus, &item.createdAt, &item.updatedAt)
		return item, err
	})
}

func mealSnapshotText(snapshot map[string]any, key string) string {
	value, _ := snapshot[key].(string)
	return value
}

func mealLocation(snapshot map[string]any) string {
	stall, canteen := mealSnapshotText(snapshot, "stallName"), mealSnapshotText(snapshot, "canteenName")
	if _, custom := snapshot["customLocation"]; custom {
		return mealJoinLocation(mealSnapshotText(snapshot, "customLocation"), stall)
	}
	if snapshot["canteenId"] == "canteen-donglanan" {
		return canteen + " · " + stall
	}
	if address := mealSnapshotText(snapshot, "stallAddress"); address != "" {
		return address + " · " + stall
	}
	return mealJoinLocation(canteen, mealSnapshotText(snapshot, "floorName"), stall)
}

func mealJoinLocation(parts ...string) string {
	selected := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			selected = append(selected, part)
		}
	}
	return strings.Join(selected, " · ")
}

type mealPhoto struct {
	ID           string `json:"id"`
	MealRecordID string `json:"mealRecordId"`
	ThumbnailURL string `json:"thumbnailUrl"`
	MediumURL    string `json:"mediumUrl"`
	DisplayURL   string `json:"displayUrl"`
}

func mapMealPhoto(recordID, mediaID string) mealPhoto {
	base := mealRecordsPath + "/media/" + mediaID
	return mealPhoto{mediaID, recordID, base + "/thumbnail", base + "/medium", base + "/display"}
}

func mealsWithPhotos(ctx context.Context, db discussionQuerier, records []mealRow) ([]map[string]any, error) {
	items := make([]map[string]any, 0, len(records))
	if len(records) == 0 {
		return items, nil
	}
	ids := make([]string, 0, len(records))
	for _, record := range records {
		ids = append(ids, record.id)
	}
	photos, err := listMealPhotoLinks(ctx, db, ids)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		item := map[string]any{"id": record.id, "dishId": record.dishExternal, "sourceKind": record.kind}
		for key, value := range record.snapshot {
			item[key] = value
		}
		item["locationText"] = mealLocation(record.snapshot)
		item["eatenAt"] = mealISOTime(record.eatenAt)
		item["mealPeriod"], item["verdict"] = record.period, record.verdict
		item["note"] = ""
		if record.note != nil {
			item["note"] = *record.note
		}
		item["linkedCommentId"], item["commentStatus"] = record.linkedCommentID, record.commentStatus
		item["createdAt"], item["updatedAt"] = mealISOTime(record.createdAt), mealISOTime(record.updatedAt)
		item["photos"] = photos[record.id]
		if photos[record.id] == nil {
			item["photos"] = []mealPhoto{}
		}
		items = append(items, item)
	}
	return items, nil
}

func listMealPhotoLinks(ctx context.Context, db discussionQuerier, ids []string) (map[string][]mealPhoto, error) {
	rows, err := db.Query(ctx, `SELECT l.meal_record_id::text,l.media_id::text FROM meal_record_media l JOIN media_assets a ON a.id=l.media_id
		WHERE l.meal_record_id=ANY($1::uuid[]) AND a.purpose='MEAL_RECORD' AND a.status='UPLOADED' AND a.deleted_at IS NULL
		ORDER BY l.meal_record_id,l.sort_order`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	photos := make(map[string][]mealPhoto)
	for rows.Next() {
		var id, mediaID string
		if err := rows.Scan(&id, &mediaID); err != nil {
			return nil, err
		}
		photos[id] = append(photos[id], mapMealPhoto(id, mediaID))
	}
	return photos, rows.Err()
}

func loadMeal(ctx context.Context, db discussionQuerier, id, ownerID string) (map[string]any, error) {
	rows, err := mealRows(ctx, db, mealSelect+" WHERE m.id=$1 AND m.user_id=$2 AND m.deleted_at IS NULL", id, ownerID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errMealNotFound
	}
	items, err := mealsWithPhotos(ctx, db, rows)
	if err != nil {
		return nil, err
	}
	return items[0], nil
}

func mealISOTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000Z")
}

type mealCursor struct {
	Time string `json:"time"`
	ID   string `json:"id"`
}

func encodeMealCursor(value time.Time, id string) string {
	data, _ := json.Marshal(mealCursor{Time: value.UTC().Format("2006-01-02T15:04:05.000000Z"), ID: id})
	return base64.RawURLEncoding.EncodeToString(data)
}

func parseMealCursor(value string) (*time.Time, *string, error) {
	if value == "" {
		return nil, nil, nil
	}
	invalid := &mealOperationError{"INVALID_CURSOR", 400}
	data, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(value, "="))
	var cursor mealCursor
	if err != nil || json.Unmarshal(data, &cursor) != nil || !validUUID(cursor.ID) {
		return nil, nil, invalid
	}
	at, err := parseMealTime(cursor.Time)
	if err != nil {
		return nil, nil, invalid
	}
	return &at, &cursor.ID, nil
}

var mealMonthPattern = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)
var mealShanghai = time.FixedZone("Asia/Shanghai", 8*60*60)

func mealMonthBounds(month string, now time.Time) (string, time.Time, time.Time, error) {
	if month == "" {
		month = now.In(mealShanghai).Format("2006-01")
	}
	if !mealMonthPattern.MatchString(month) || month < "2000-01" || month > "2100-12" {
		return "", time.Time{}, time.Time{}, errInvalidMeal
	}
	year, _ := strconv.Atoi(month[:4])
	number, _ := strconv.Atoi(month[5:])
	start := time.Date(year, time.Month(number), 1, 0, 0, 0, 0, mealShanghai)
	return month, start, start.AddDate(0, 1, 0), nil
}

func mealMonthQuery(r *http.Request) (string, time.Time, time.Time, error) {
	query := r.URL.Query()
	values, specified := query["month"]
	if specified && (len(values) != 1 || values[0] == "") {
		return "", time.Time{}, time.Time{}, errInvalidMeal
	}
	return mealMonthBounds(query.Get("month"), time.Now())
}

func mealPageQuery(r *http.Request) ([]any, int, error) {
	_, start, end, err := mealMonthQuery(r)
	if err != nil {
		return nil, 0, err
	}
	query := r.URL.Query()
	limit := 20
	if values, exists := query["limit"]; exists {
		if len(values) != 1 {
			return nil, 0, errInvalidMeal
		}
		// Zod coerces the query string to a number before checking integrality.
		value := strings.TrimSpace(values[0])
		number, err := strconv.ParseFloat(value, 64)
		if len(value) >= 2 && value[0] == '0' && strings.ContainsRune("xXbBoO", rune(value[1])) {
			var integer uint64
			integer, err = strconv.ParseUint(value, 0, 64)
			number = float64(integer)
		}
		if err != nil || number != math.Trunc(number) || number < 1 || number > 50 || strings.Contains(value, "_") {
			return nil, 0, errInvalidMeal
		}
		limit = int(number)
	}
	cursor := query.Get("cursor")
	if len(query["cursor"]) > 1 || len(cursor) > 512 {
		return nil, 0, errInvalidMeal
	}
	at, id, err := parseMealCursor(cursor)
	return []any{start, end, at, id, limit + 1}, limit, err
}

func (a *App) mealGet(w http.ResponseWriter, r *http.Request, ownerID string) error {
	item, err := loadMeal(r.Context(), a.DB, r.PathValue("id"), ownerID)
	if err != nil {
		return err
	}
	writeData(w, item)
	return nil
}

func (a *App) mealList(w http.ResponseWriter, r *http.Request, ownerID string) error {
	args, limit, err := mealPageQuery(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	rows, err := mealRows(ctx, a.DB, mealSelect+` WHERE m.user_id=$1 AND m.deleted_at IS NULL AND m.eaten_at >= $2 AND m.eaten_at < $3
		AND ($4::timestamptz IS NULL OR (m.eaten_at,m.id)<($4::timestamptz,$5::uuid)) ORDER BY m.eaten_at DESC,m.id DESC LIMIT $6`, append([]any{ownerID}, args...)...)
	if err != nil {
		return err
	}
	var next any
	if len(rows) > limit {
		rows = rows[:limit]
		next = encodeMealCursor(rows[limit-1].eatenAt, rows[limit-1].id)
	}
	items, err := mealsWithPhotos(ctx, a.DB, rows)
	if err != nil {
		return err
	}
	writeData(w, map[string]any{"items": items, "nextCursor": next})
	return nil
}

func (a *App) mealPhotos(w http.ResponseWriter, r *http.Request, ownerID string) error {
	args, limit, err := mealPageQuery(r)
	if err != nil {
		return err
	}
	rows, err := a.DB.Query(r.Context(), `SELECT l.meal_record_id::text,l.media_id::text,m.eaten_at
		FROM meal_record_media l JOIN meal_records m ON m.id=l.meal_record_id JOIN media_assets a ON a.id=l.media_id
		WHERE m.user_id=$1 AND m.deleted_at IS NULL AND m.eaten_at >= $2 AND m.eaten_at < $3 AND a.purpose='MEAL_RECORD'
		AND a.status='UPLOADED' AND a.deleted_at IS NULL
		AND ($4::timestamptz IS NULL OR (m.eaten_at,l.media_id)<($4::timestamptz,$5::uuid)) ORDER BY m.eaten_at DESC,l.media_id DESC LIMIT $6`, append([]any{ownerID}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	items := make([]mealPhoto, 0, limit)
	var next any
	var lastTime time.Time
	for rows.Next() {
		if len(items) == limit {
			next = encodeMealCursor(lastTime, items[limit-1].ID)
			break
		}
		var recordID, mediaID string
		if err := rows.Scan(&recordID, &mediaID, &lastTime); err != nil {
			return err
		}
		items = append(items, mapMealPhoto(recordID, mediaID))
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	writeData(w, map[string]any{"items": items, "nextCursor": next})
	return nil
}

func (a *App) mealMedia(w http.ResponseWriter, r *http.Request, ownerID string) error {
	variant := r.PathValue("variant")
	if variant != "display" && variant != "medium" && variant != "thumbnail" {
		return errInvalidMeal
	}
	notFound := &mealOperationError{"MEAL_MEDIA_NOT_FOUND", 404}
	var key *string
	err := a.DB.QueryRow(r.Context(), `SELECT CASE $3::text WHEN 'thumbnail' THEN a.thumbnail_object_key WHEN 'medium' THEN v.object_key ELSE a.object_key END
		FROM media_assets a LEFT JOIN media_asset_variants v ON v.media_id=a.id AND v.variant='medium'
		WHERE a.id=$1 AND a.owner_user_id=$2 AND a.purpose='MEAL_RECORD' AND a.status='UPLOADED' AND a.deleted_at IS NULL
		AND EXISTS(SELECT 1 FROM meal_record_media l JOIN meal_records m ON m.id=l.meal_record_id
		WHERE l.media_id=a.id AND m.user_id=$2 AND m.deleted_at IS NULL)`, r.PathValue("id"), ownerID, variant).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound
	}
	if err != nil {
		return err
	}
	if key == nil || *key == "" {
		return notFound
	}
	data, err := mediaRead(a.Config.MediaStorageRoot, *key)
	if err != nil {
		return notFound
	}
	w.Header().Set("Content-Type", "image/webp")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

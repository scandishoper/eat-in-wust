package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const mealRecordsPath = "/api/v1/me/meal-records"

type mealOperationError struct {
	code   string
	status int
}

func (e *mealOperationError) Error() string { return e.code }

var errInvalidMeal = &mealOperationError{"INVALID_MEAL", http.StatusBadRequest}
var errMealNotFound = &mealOperationError{"MEAL_NOT_FOUND", http.StatusNotFound}

type mealEndpoint func(http.ResponseWriter, *http.Request, string) error

func (a *App) registerMealRecords(mux *http.ServeMux) {
	for pattern, endpoint := range map[string]mealEndpoint{
		"GET " + mealRecordsPath + "/capabilities":         a.mealCapabilities,
		"POST " + mealRecordsPath + "/from-comment":        a.mealFromComment,
		"POST " + mealRecordsPath:                          a.mealCreate,
		"GET " + mealRecordsPath:                           a.mealList,
		"GET " + mealRecordsPath + "/overview":             a.mealOverview,
		"GET " + mealRecordsPath + "/recent-dishes":        a.mealRecentDishes,
		"GET " + mealRecordsPath + "/recent-foods":         a.mealRecentFoods,
		"GET " + mealRecordsPath + "/summary":              a.mealSummary,
		"GET " + mealRecordsPath + "/photos":               a.mealPhotos,
		"GET " + mealRecordsPath + "/media/{id}/{variant}": a.mealMedia,
		"GET " + mealRecordsPath + "/{id}":                 a.mealGet,
		"PUT " + mealRecordsPath + "/{id}":                 a.mealUpdate,
		"PUT " + mealRecordsPath + "/{id}/source":          a.mealUpdateSource,
		"DELETE " + mealRecordsPath + "/{id}":              a.mealDelete,
	} {
		mux.HandleFunc(pattern, a.mealOwner(endpoint))
	}
}

func (a *App) mealOwner(endpoint mealEndpoint) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, err := a.sessionUser(r)
		if err == nil {
			switch {
			case user == nil:
				writeError(w, r, 401, "AUTH_REQUIRED", "请先登录")
				return
			case user.Status != "ACTIVE":
				writeError(w, r, 403, "USER_FORBIDDEN", "当前账号不可操作饭迹")
				return
			default:
				w.Header().Set("Cache-Control", "private, no-store")
				id := r.PathValue("id")
				if id != "" && !validUUID(id) {
					err = errInvalidMeal
				} else {
					err = endpoint(w, r, user.ID)
				}
			}
		}
		if err != nil {
			var mealErr *mealOperationError
			switch {
			case errors.Is(err, errInvalidMeal):
				writeError(w, r, 400, "INVALID_MEAL", "饭迹填写内容无效")
			case errors.As(err, &mealErr):
				status := mealErr.status
				if status == 0 {
					status = http.StatusConflict
				}
				writeError(w, r, status, mealErr.code, "饭迹或图片不可用，请刷新后重试")
			default:
				id, _ := r.Context().Value(requestIDKey{}).(string)
				a.Logger.Error("meal operation failed", "requestId", id)
				writeError(w, r, 500, "MEAL_OPERATION_FAILED", "饭迹暂时无法保存，请重试")
			}
		}
	}
}

func (a *App) mealCapabilities(w http.ResponseWriter, _ *http.Request, _ string) error {
	open := a.Config.MealOpenWritesEnabled
	writeData(w, map[string]bool{"openRecords": open, "commentImport": open, "catalogLeads": open, "photoFirst": open})
	return nil
}

func (a *App) requireMealOpen() error {
	if !a.Config.MealOpenWritesEnabled {
		return &mealOperationError{"MEAL_OPEN_DISABLED", 503}
	}
	return nil
}

func decodeMealBody(w http.ResponseWriter, r *http.Request, target any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return errInvalidMeal
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || decodeJSON(data, target) != nil {
		return errInvalidMeal
	}
	return nil
}

// Null is accepted for nullable fields, while omission keeps the current
// value when updating an existing meal.
type mealNullableText struct {
	present bool
	value   *string
}

func (f *mealNullableText) UnmarshalJSON(raw []byte) error {
	f.present = true
	return json.Unmarshal(raw, &f.value)
}

func (f mealNullableText) or(previous *string) *string {
	if f.present {
		return f.value
	}
	return previous
}

type mealMediaIDs []string

func (ids *mealMediaIDs) UnmarshalJSON(raw []byte) error {
	var items []discussionOptionalText
	if err := json.Unmarshal(raw, &items); err != nil || items == nil || len(items) > 3 {
		return errInvalidMeal
	}
	*ids = make(mealMediaIDs, 0, len(items))
	for _, item := range items {
		if !validUUID(item.Value) {
			return errInvalidMeal
		}
		*ids = append(*ids, strings.ToLower(item.Value))
	}
	return nil
}

var mealDateTimePattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}(?::[0-9]{2}(?:\.[0-9]+)?)?(?:Z|[+-][0-9]{2}:?[0-9]{2})$`)

type mealTimestamp struct {
	present bool
	time.Time
}

func (t *mealTimestamp) UnmarshalJSON(raw []byte) error {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	parsed, err := parseMealTime(value)
	t.Time = parsed
	t.present = err == nil
	return err
}

func parseMealTime(value string) (time.Time, error) {
	if !mealDateTimePattern.MatchString(value) {
		return time.Time{}, errInvalidMeal
	}
	if value[len(value)-1] != 'Z' && value[len(value)-3] != ':' {
		value = value[:len(value)-2] + ":" + value[len(value)-2:]
	}
	if value[16] != ':' {
		value = value[:16] + ":00" + value[16:]
	}
	return time.Parse(time.RFC3339Nano, value)
}

type mealFields struct {
	EatenAt    mealTimestamp    `json:"eatenAt"`
	MealPeriod mealNullableText `json:"mealPeriod"`
	Verdict    mealNullableText `json:"verdict"`
	Note       mealNullableText `json:"note"`
	MediaIDs   mealMediaIDs     `json:"mediaIds"`
}

func (f *mealFields) validate() error {
	if !mealEnum(f.MealPeriod.value, "BREAKFAST", "LUNCH", "DINNER", "SNACK") || !mealEnum(f.Verdict.value, "GOOD", "NORMAL", "BAD") {
		return errInvalidMeal
	}
	if f.Note.value != nil {
		value := strings.TrimSpace(*f.Note.value)
		if utf8.RuneCountInString(value) > 500 {
			return errInvalidMeal
		}
		f.Note.value = nil
		if value != "" {
			f.Note.value = &value
		}
	}
	return nil
}

func mealEnum(value *string, choices ...string) bool {
	if value == nil {
		return true
	}
	for _, choice := range choices {
		if *value == choice {
			return true
		}
	}
	return false
}

type mealSourceInput struct {
	DishID       discussionOptionalText `json:"dishId"`
	StallID      discussionOptionalText `json:"stallId"`
	FoodName     discussionOptionalText `json:"foodName"`
	ShopName     discussionOptionalText `json:"shopName"`
	LocationText discussionOptionalText `json:"locationText"`
}

func (source *mealSourceInput) UnmarshalJSON(raw []byte) error {
	type plainSource mealSourceInput
	return decodeJSON(raw, (*plainSource)(source))
}

func (source *mealSourceInput) validate() error {
	if err := source.normalize(); err != nil {
		return err
	}
	return source.validateCombinations()
}

func (source *mealSourceInput) normalize() error {
	for _, field := range []discussionOptionalText{source.DishID, source.StallID} {
		if field.Present && (field.Value == "" || len(utf16.Encode([]rune(field.Value))) > 160) {
			return errInvalidMeal
		}
	}
	source.FoodName.Value = strings.TrimSpace(source.FoodName.Value)
	source.ShopName.Value = strings.TrimSpace(source.ShopName.Value)
	source.LocationText.Value = strings.TrimSpace(source.LocationText.Value)
	if utf8.RuneCountInString(source.FoodName.Value) > 80 ||
		utf8.RuneCountInString(source.ShopName.Value) > 80 ||
		utf8.RuneCountInString(source.LocationText.Value) > 120 {
		return errInvalidMeal
	}
	return nil
}

func (source mealSourceInput) validateCombinations() error {
	if source.DishID.Value != "" && (source.StallID.Value != "" || source.FoodName.Value != "" ||
		source.ShopName.Value != "" || source.LocationText.Value != "") ||
		source.StallID.Value != "" && (source.ShopName.Value != "" || source.LocationText.Value != "") {
		return errInvalidMeal
	}
	return nil
}

type mealSource struct {
	dishID, stallID *string
	kind            string
	snapshot        map[string]any
}

func resolveMealSource(ctx context.Context, tx pgx.Tx, input mealSourceInput) (mealSource, error) {
	dish, stall := input.DishID.Value, input.StallID.Value
	base := mealSource{kind: "CUSTOM", snapshot: map[string]any{
		"dishName": input.FoodName.Value, "price": nil, "unit": "", "canteenId": "", "canteenName": "",
		"floorName": "", "stallId": nil, "stallName": input.ShopName.Value, "customLocation": input.LocationText.Value, "stallAddress": "",
	}}
	if dish == "" && stall == "" {
		return base, nil
	}
	query := `SELECT NULL::text,s.id::text,$2::text,NULL::float8,'',s.external_id,s.name,COALESCE(s.address,''),c.external_id,c.name,f.name
		FROM stalls s JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id WHERE s.external_id=$1`
	args := []any{stall, input.FoodName.Value}
	base.kind = "STALL"
	missing := "STALL_NOT_FOUND"
	if dish != "" {
		base.kind, missing = "DISH", "DISH_NOT_FOUND"
		query = `SELECT d.id::text,s.id::text,d.name,d.price::float8,COALESCE(d.unit,''),s.external_id,s.name,COALESCE(s.address,''),c.external_id,c.name,f.name
			FROM dishes d JOIN stalls s ON s.id=d.stall_id JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id WHERE d.external_id=$1`
		args = []any{dish}
	}
	var name, unit, stallID, stallName, address, canteenID, canteen, floor string
	var price *float64
	err := tx.QueryRow(ctx, query, args...).Scan(&base.dishID, &base.stallID, &name, &price, &unit, &stallID, &stallName, &address, &canteenID, &canteen, &floor)
	if errors.Is(err, pgx.ErrNoRows) {
		err = &mealOperationError{missing, 404}
	}
	base.snapshot = map[string]any{
		"dishName": name, "price": price, "unit": unit, "canteenId": canteenID, "canteenName": canteen,
		"floorName": floor, "stallId": stallID, "stallName": stallName, "stallAddress": address,
	}
	return base, err
}

func requireMealContent(ctx context.Context, tx pgx.Tx, id string) error {
	var found int
	err := tx.QueryRow(ctx, `SELECT 1 FROM meal_records m WHERE m.id=$1 AND
		(m.dish_id IS NOT NULL OR NULLIF(btrim(m.snapshot->>'dishName'),'') IS NOT NULL OR NULLIF(btrim(m.note),'') IS NOT NULL OR EXISTS
		(SELECT 1 FROM meal_record_media l JOIN media_assets a ON a.id=l.media_id WHERE l.meal_record_id=m.id
		AND a.owner_user_id=m.user_id AND a.purpose='MEAL_RECORD' AND a.status='UPLOADED' AND a.deleted_at IS NULL))`, id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return &mealOperationError{"MEAL_CONTENT_REQUIRED", 400}
	}
	return err
}

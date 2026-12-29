package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

const catalogLeadPath = "/api/v1/me/catalog-lead-requests"

const catalogLeadProjection = `jsonb_build_object('id',r.id,'type',l.type,'name',l.name,
 'locationText',l.location_text,'foodName',coalesce(r.food_name,''),'stallName',coalesce(s.name,''),
 'stallId',s.external_id,'status',CASE WHEN r.withdrawn_at IS NOT NULL THEN 'WITHDRAWN' ELSE l.status::text END,
 'reviewNote',coalesce(l.review_note,''),'publishedStallId',ps.external_id,'publishedDishId',pd.external_id,
 'createdAt',to_char(r.created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'))`

const catalogLeadFrom = `
 FROM catalog_lead_requests r JOIN catalog_leads l ON l.id=r.lead_id
 LEFT JOIN stalls s ON s.id=l.stall_id LEFT JOIN stalls ps ON ps.id=l.published_stall_id
 LEFT JOIN dishes pd ON pd.id=l.published_dish_id`

func leadIdentity(kind, name, location string, stallID *string) string {
	normalize := func(s string) string {
		return cases.Lower(language.Und).String(strings.Join(strings.FieldsFunc(norm.NFKC.String(s), leadWhitespace), " "))
	}
	return hashJSJSON([]any{kind, normalize(name), normalize(location), stallID})
}

func leadWhitespace(r rune) bool {
	return strings.ContainsRune("\t\n\v\f\r \u00a0\u1680\u2028\u2029\u202f\u205f\u3000\ufeff", r) || r >= '\u2000' && r <= '\u200a'
}

func (a *App) registerCatalogLeads(mux *http.ServeMux) {
	for _, pattern := range []string{"GET " + catalogLeadPath, "POST " + catalogLeadPath, "DELETE " + catalogLeadPath + "/{id}"} {
		mux.HandleFunc(pattern, a.catalogLeads)
	}
}

func leadFailure(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func (a *App) catalogLeads(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	var body struct {
		Type       string `json:"type"`
		Name       string `json:"name"`
		Location   string `json:"locationText"`
		FoodName   string `json:"foodName"`
		StallID    string `json:"stallId"`
		RequestKey string `json:"requestKey"`
	}
	invalid := func() { leadFailure(w, 400, "INVALID_LEAD", "请填写名称及位置") }
	id := r.PathValue("id")
	offset := 0
	switch r.Method {
	case http.MethodGet:
		if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
			n, err := strconv.ParseFloat(raw, 64)
			if err != nil || !(n >= 0 && n <= 10000) || n != float64(int(n)) {
				invalid()
				return
			}
			offset = int(n)
		}
	case http.MethodDelete:
		if !validUUID(id) {
			invalid()
			return
		}
	case http.MethodPost:
		var raw json.RawMessage
		if err := decodeMealBody(w, r, &raw); err != nil || decodeJSON(raw, &body) != nil {
			invalid()
			return
		}
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		trim := func(value *string, max int) bool {
			*value = strings.TrimFunc(*value, leadWhitespace)
			return *value != "" && utf8.RuneCountInString(*value) <= max
		}
		if !validUUID(body.RequestKey) || !trim(&body.Name, 80) {
			invalid()
			return
		}
		switch body.Type {
		case "STALL":
			if fields["stallId"] != nil || !trim(&body.Location, 120) || (fields["foodName"] != nil && !trim(&body.FoodName, 80)) {
				invalid()
				return
			}
		case "DISH":
			if fields["locationText"] != nil || fields["foodName"] != nil || !trim(&body.StallID, 160) {
				invalid()
				return
			}
		default:
			invalid()
			return
		}
	}
	fail := func() { leadFailure(w, 500, "LEAD_FAILED", "建议暂未保存，请重试") }
	user, err := a.sessionUser(r)
	if err != nil {
		fail()
		return
	}
	if user == nil {
		leadFailure(w, 401, "AUTH_REQUIRED", "请先登录")
		return
	}
	if user.Status != "ACTIVE" {
		leadFailure(w, 403, "USER_FORBIDDEN", "当前账号不可操作")
		return
	}
	ctx := r.Context()
	var data any
	switch r.Method {
	case http.MethodGet:
		var items []json.RawMessage
		err = a.DB.QueryRow(ctx, `SELECT coalesce(jsonb_agg(item ORDER BY created_at DESC,id DESC),'[]') FROM (`+
			"SELECT r.created_at,r.id,"+catalogLeadProjection+catalogLeadFrom+
			` WHERE r.user_id=$1 ORDER BY r.created_at DESC,r.id DESC LIMIT 21 OFFSET $2) AS page(created_at,id,item)`, user.ID, offset).Scan(&items)
		var next any
		if len(items) > 20 {
			items = items[:20]
			next = offset + 20
		}
		data = map[string]any{"items": items, "nextOffset": next}
	case http.MethodDelete:
		var result pgx.Rows
		result, err = a.DB.Query(ctx, `UPDATE catalog_lead_requests SET withdrawn_at=coalesce(withdrawn_at,now()) WHERE id=$1 AND user_id=$2 RETURNING id`, id, user.ID)
		if err == nil {
			found := result.Next()
			result.Close()
			err = result.Err()
			if !found && err == nil {
				leadFailure(w, 404, "NOT_FOUND", "建议不存在")
				return
			}
		}
		data = map[string]bool{"withdrawn": true}
	case http.MethodPost:
		if !a.Config.MealOpenWritesEnabled {
			leadFailure(w, 503, "MEAL_OPEN_DISABLED", "暂时无法提交建议")
			return
		}
		var row json.RawMessage
		err = pgx.BeginFunc(ctx, a.DB, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "catalog-lead:"+user.ID); err != nil {
				return err
			}
			err := tx.QueryRow(ctx, `SELECT id::text FROM catalog_lead_requests WHERE user_id=$1 AND request_key=$2`, user.ID, body.RequestKey).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				var daily int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM catalog_lead_requests WHERE user_id=$1 AND created_at >= (date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai')`, user.ID).Scan(&daily); err != nil {
					return err
				}
				if daily >= 5 {
					return errLeadLimit
				}
				var stallID *string
				location := body.Location
				if body.Type == "DISH" {
					var internalID string
					err := tx.QueryRow(ctx, `SELECT s.id::text,concat_ws(' · ',coalesce(nullif(s.address,''),nullif(c.name,'')),CASE WHEN coalesce(s.address,'')='' THEN nullif(f.name,'') END,nullif(s.name,''))
      FROM stalls s JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id WHERE s.external_id=$1`, body.StallID).Scan(&internalID, &location)
					if errors.Is(err, pgx.ErrNoRows) {
						return errLeadStall
					}
					if err != nil {
						return err
					}
					stallID = &internalID
				}
				identity := leadIdentity(body.Type, body.Name, body.Location, stallID)
				var leadID string
				if err := tx.QueryRow(ctx, `INSERT INTO catalog_leads(identity_key,type,name,location_text,stall_id) VALUES($1,$2,$3,$4,$5)
     ON CONFLICT(identity_key) DO UPDATE SET identity_key=EXCLUDED.identity_key RETURNING id::text`, identity, body.Type, body.Name, location, stallID).Scan(&leadID); err != nil {
					return err
				}
				err = tx.QueryRow(ctx, `SELECT id::text FROM catalog_lead_requests WHERE user_id=$1 AND lead_id=$2 AND withdrawn_at IS NULL LIMIT 1`, user.ID, leadID).Scan(&id)
				if errors.Is(err, pgx.ErrNoRows) {
					err = tx.QueryRow(ctx, `INSERT INTO catalog_lead_requests(user_id,lead_id,request_key,food_name) VALUES($1,$2,$3,nullif($4,'')) RETURNING id::text`, user.ID, leadID, body.RequestKey, body.FoodName).Scan(&id)
				}
			}
			if err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT "+catalogLeadProjection+catalogLeadFrom+` WHERE r.id=$1 AND r.user_id=$2`, id, user.ID).Scan(&row)
		})
		switch {
		case errors.Is(err, errLeadLimit):
			leadFailure(w, 429, "LEAD_DAILY_LIMIT", "今天提交得有点多，请明天再试")
			return
		case errors.Is(err, errLeadStall):
			leadFailure(w, 404, "STALL_NOT_FOUND", "窗口不存在")
			return
		}
		data = row
	}
	if err != nil {
		fail()
		return
	}
	writeJSON(w, 200, map[string]any{"data": data})
}

var errLeadLimit = errors.New("catalog lead daily limit")
var errLeadStall = errors.New("catalog lead stall missing")

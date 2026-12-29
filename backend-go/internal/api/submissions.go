package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type submissionBody struct {
	Type            string   `json:"type"`
	FloorID         string   `json:"floorId"`
	StallID         string   `json:"stallId"`
	Name            string   `json:"name"`
	PrimaryCategory string   `json:"primaryCategory"`
	OpenTime        string   `json:"openTime"`
	Description     string   `json:"description"`
	Category        string   `json:"category"`
	PriceText       string   `json:"priceText"`
	Unit            string   `json:"unit"`
	MediaIDs        []string `json:"mediaIds"`
}

func validateSubmission(b *submissionBody, keys map[string]json.RawMessage) bool {
	trim := []*string{&b.FloorID, &b.StallID, &b.Name, &b.OpenTime, &b.Description, &b.Category, &b.PriceText, &b.Unit}
	for _, s := range trim {
		*s = strings.TrimSpace(*s)
	}
	for _, field := range []struct {
		value string
		max   int
	}{{b.Name, 60}, {b.Description, 500}, {b.OpenTime, 120}, {b.Category, 40}, {b.PriceText, 80}, {b.Unit, 20}, {b.FloorID, 160}, {b.StallID, 160}} {
		if utf8.RuneCountInString(field.value) > field.max {
			return false
		}
	}
	if b.Name == "" || len(b.MediaIDs) < 1 || len(b.MediaIDs) > 3 {
		return false
	}
	for _, id := range b.MediaIDs {
		if !validUUID(id) {
			return false
		}
	}
	allowed := map[string]bool{"type": true, "name": true, "description": true, "mediaIds": true}
	if b.Type == "STALL" {
		if b.FloorID == "" || !map[string]bool{"rice": true, "noodles": true, "snack": true, "dessert": true, "drink": true, "other": true}[b.PrimaryCategory] {
			return false
		}
		allowed["floorId"] = true
		allowed["primaryCategory"] = true
		allowed["openTime"] = true
	} else if b.Type == "DISH" {
		if b.StallID == "" || b.PriceText == "" {
			return false
		}
		for _, key := range []string{"stallId", "category", "priceText", "unit"} {
			allowed[key] = true
		}
	} else {
		return false
	}
	for k, v := range keys {
		if !allowed[k] || string(v) == "null" {
			return false
		}
	}
	return true
}
func optionalSubmissionText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (a *App) registerSubmissions(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/catalog-submissions", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		var raw map[string]json.RawMessage
		if !decodeBusinessBody(w, r, &raw, "INVALID_CATALOG_SUBMISSION", "请完整填写投稿信息并上传 1 至 3 张照片") {
			return
		}
		encoded, err := json.Marshal(raw)
		if err != nil {
			panic(err)
		}
		var b submissionBody
		if json.Unmarshal(encoded, &b) != nil || !validateSubmission(&b, raw) {
			writeError(w, r, 400, "INVALID_CATALOG_SUBMISSION", "请完整填写投稿信息并上传 1 至 3 张照片")
			return
		}
		seen := map[string]bool{}
		for _, id := range b.MediaIDs {
			key := strings.ToLower(id)
			if seen[key] {
				writeError(w, r, 400, "DUPLICATE_MEDIA", "请勿重复选择同一张照片")
				return
			}
			seen[key] = true
		}
		tx, err := a.DB.Begin(r.Context())
		if err != nil {
			panic(err)
		}
		defer tx.Rollback(r.Context())
		// ANCHOR(go-submission-locks): Serialize a user's quota and the normalized location/name.
		// Different contributors cannot publish two pending copies of the same item concurrently.
		if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, u.ID); err != nil {
			panic(err)
		}
		var daily int
		err = tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM catalog_submissions WHERE user_id=$1 AND created_at>=date_trunc('day',NOW())`, u.ID).Scan(&daily)
		if err != nil {
			panic(err)
		}
		if daily >= 5 {
			writeError(w, r, 429, "SUBMISSION_DAILY_LIMIT", "今天提交得有点多，请明天再试")
			return
		}
		var canteenID, floorID string
		var stallID *string
		if b.Type == "STALL" {
			err = tx.QueryRow(r.Context(), `SELECT id::text,canteen_id::text FROM floors WHERE external_id=$1`, b.FloorID).Scan(&floorID, &canteenID)
			if errors.Is(err, pgx.ErrNoRows) {
				writeError(w, r, 404, "FLOOR_NOT_FOUND", "所选楼层不存在")
				return
			}
		} else {
			err = tx.QueryRow(r.Context(), `SELECT s.id::text,s.floor_id::text,f.canteen_id::text FROM stalls s JOIN floors f ON f.id=s.floor_id WHERE s.external_id=$1`, b.StallID).Scan(&stallID, &floorID, &canteenID)
			if errors.Is(err, pgx.ErrNoRows) {
				writeError(w, r, 404, "STALL_NOT_FOUND", "所选窗口不存在")
				return
			}
		}
		if err != nil {
			panic(err)
		}
		location := floorID
		if stallID != nil {
			location = *stallID
		}
		if _, err = tx.Exec(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, b.Type+":"+location+":"+strings.ToLower(b.Name)); err != nil {
			panic(err)
		}
		var exists bool
		if b.Type == "STALL" {
			err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM stalls WHERE floor_id=$1 AND LOWER(BTRIM(name))=LOWER(BTRIM($2)))`, floorID, b.Name).Scan(&exists)
		} else {
			err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM dishes WHERE stall_id=$1 AND LOWER(BTRIM(name))=LOWER(BTRIM($2)))`, stallID, b.Name).Scan(&exists)
		}
		if err != nil {
			panic(err)
		}
		if exists {
			writeError(w, r, 409, "CATALOG_ITEM_EXISTS", "目录中已经有同名内容了")
			return
		}
		err = tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM catalog_submissions WHERE status='PENDING_REVIEW' AND type=$1 AND LOWER(BTRIM(name))=LOWER(BTRIM($2)) AND (($1='STALL' AND floor_id=$3) OR ($1='DISH' AND stall_id=$4)))`, b.Type, b.Name, floorID, stallID).Scan(&exists)
		if err != nil {
			panic(err)
		}
		if exists {
			writeError(w, r, 409, "SUBMISSION_ALREADY_PENDING", "这项内容已经有人提交，正在等待审核")
			return
		}
		media, err := tx.Query(r.Context(), `SELECT id::text FROM media_assets m WHERE id=ANY($1::uuid[]) AND owner_user_id=$2 AND purpose='CATALOG_SUBMISSION' AND status='PENDING_REVIEW' AND deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM catalog_submission_media l WHERE l.media_id=m.id) ORDER BY id FOR UPDATE`, b.MediaIDs, u.ID)
		if err != nil {
			panic(err)
		}
		count := 0
		for media.Next() {
			count++
		}
		err = media.Err()
		media.Close()
		if err != nil {
			panic(err)
		}
		if count != len(b.MediaIDs) {
			writeError(w, r, 409, "MEDIA_NOT_ATTACHABLE", "投稿照片无效，请重新选择并上传")
			return
		}
		var primary, category, price, unit, openTime any
		if b.Type == "STALL" {
			primary = b.PrimaryCategory
			openTime = optionalSubmissionText(b.OpenTime)
		} else {
			category = optionalSubmissionText(b.Category)
			price = b.PriceText
			unit = optionalSubmissionText(b.Unit)
		}
		var id, status string
		var created time.Time
		err = tx.QueryRow(r.Context(), `INSERT INTO catalog_submissions(user_id,type,canteen_id,floor_id,stall_id,name,primary_category,category,price_text,unit,description,open_time) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id::text,status,created_at`, u.ID, b.Type, canteenID, floorID, stallID, b.Name, primary, category, price, unit, optionalSubmissionText(b.Description), openTime).Scan(&id, &status, &created)
		if err != nil {
			panic(err)
		}
		for i, mediaID := range b.MediaIDs {
			_, err = tx.Exec(r.Context(), `INSERT INTO catalog_submission_media(submission_id,media_id,sort_order) VALUES($1,$2,$3)`, id, mediaID, i)
			if err != nil {
				var pe *pgconn.PgError
				if errors.As(err, &pe) && pe.Code == "23505" {
					writeError(w, r, 409, "MEDIA_NOT_ATTACHABLE", "投稿照片已使用")
					return
				}
				panic(err)
			}
		}
		if err = tx.Commit(r.Context()); err != nil {
			panic(err)
		}
		writeJSON(w, 201, map[string]any{"data": map[string]any{"id": id, "type": b.Type, "status": status, "createdAt": created.UTC().Format("2006-01-02T15:04:05.000Z")}})
	})
	mux.HandleFunc("GET /api/v1/me/catalog-submissions", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		limit, err := queryInt(r, "limit", 20, 1, 50)
		if err != nil {
			writeError(w, r, 400, "INVALID_QUERY", "查询参数无效")
			return
		}
		rows, err := a.DB.Query(r.Context(), `SELECT json_build_object('id',cs.id,'type',cs.type,'status',cs.status,'name',cs.name,'priceText',cs.price_text,'reviewNote',cs.review_note,'canteenId',c.external_id,'canteenName',c.name,'floorId',f.external_id,'floorName',f.name,'stallId',s.external_id,'stallName',s.name,'mediaCount',COUNT(l.id)::int,'createdAt',to_char(cs.created_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),'reviewedAt',to_char(cs.reviewed_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')) FROM catalog_submissions cs JOIN canteens c ON c.id=cs.canteen_id JOIN floors f ON f.id=cs.floor_id LEFT JOIN stalls s ON s.id=cs.stall_id LEFT JOIN catalog_submission_media l ON l.submission_id=cs.id WHERE cs.user_id=$1 GROUP BY cs.id,c.external_id,c.name,f.external_id,f.name,s.external_id,s.name ORDER BY cs.created_at DESC,cs.id DESC LIMIT $2`, u.ID, limit)
		if err != nil {
			panic(err)
		}
		writeData(w, map[string]any{"items": collectJSON(rows)})
	})
}

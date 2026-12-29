package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const reviewBase = "/api/v1/admin/review"

type reviewSpec struct {
	table, pending, subject, job, media string
	catalog                             bool
}

var reviewKinds = map[string]reviewSpec{
	"comments":        {table: "comments", pending: "PENDING_REVIEW", subject: "comment_id", job: "comment_moderation_jobs", media: "comment_media"},
	"replies":         {table: "comment_replies", pending: "PENDING_REVIEW", subject: "reply_id", job: "reply_moderation_jobs"},
	"comment-reports": {table: "comment_reports", pending: "PENDING", subject: "comment_id"},
	"reply-reports":   {table: "reply_reports", pending: "PENDING", subject: "reply_id"},
	"submissions":     {table: "catalog_submissions", pending: "PENDING_REVIEW", subject: "submission_id", media: "catalog_submission_media", catalog: true},
	"leads":           {table: "catalog_leads", pending: "PENDING", catalog: true},
}

type reviewStaff struct {
	actor      string
	Catalog    bool `json:"catalog"`
	Moderation bool `json:"moderation"`
}

func (a *App) reviewStaff(r *http.Request) reviewStaff {
	id, role, admin := directusAssertion(r.Header.Get("X-Directus-Backoffice-Assertion"), a.Config.DirectusBackofficeSharedSecret, time.Now())
	data := a.directusUser(r, "id,role.*")
	bearerID, _ := data["id"].(string)
	if id != "" && bearerID != "" && id != bearerID {
		return reviewStaff{}
	}
	staff := reviewStaff{actor: id}
	if id != "" {
		staff.Catalog = directusRoleAllowed(admin, role, "Content Editor")
		staff.Moderation = directusRoleAllowed(admin, role, "Moderator")
	}
	if bearerID != "" {
		staff.actor = bearerID
		staff.Catalog = staff.Catalog || directusDataAllowed(data, "Content Editor")
		staff.Moderation = staff.Moderation || directusDataAllowed(data, "Moderator")
	}
	if !staff.Catalog && !staff.Moderation {
		return reviewStaff{}
	}
	return staff
}

func (s reviewStaff) allows(spec reviewSpec) bool {
	if spec.catalog {
		return s.Catalog
	}
	return s.Moderation
}

type reviewHandler func(http.ResponseWriter, *http.Request, reviewStaff) (any, error)

func (a *App) registerOperationsReview(mux *http.ServeMux) {
	route := func(method, suffix string, handler reviewHandler) {
		mux.HandleFunc(method+" "+reviewBase+suffix, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "private, no-store")
			staff := a.reviewStaff(r)
			if staff.actor == "" {
				writeJSON(w, 403, map[string]any{"error": map[string]string{"message": "需要管理后台工作人员权限"}})
				return
			}
			var err error
			kind := r.PathValue("kind")
			spec, known := reviewKinds[kind]
			switch {
			case kind != "" && !known:
				err = catalogFailure(400, "Invalid kind")
			case known && !staff.allows(spec):
				err = catalogFailure(403, "当前角色无权处理此队列")
			case strings.Contains(suffix, "{id}") && !validUUID(r.PathValue("id")):
				err = catalogFailure(400, "Invalid id")
			default:
				r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
				var result any
				result, err = handler(w, r, staff)
				if err == nil {
					if result != nil {
						writeJSON(w, 200, result)
					}
					return
				}
			}
			var failure catalogErrorResponse
			if errors.As(err, &failure) {
				writeError(w, r, failure.status, "BAD_REQUEST", failure.message)
				return
			}
			panic(err)
		})
	}
	route("GET", "/capabilities", func(_ http.ResponseWriter, _ *http.Request, s reviewStaff) (any, error) { return catalogData(s), nil })
	route("GET", "/summary", a.reviewSummary)
	route("GET", "/{kind}", a.reviewQueue)
	route("GET", "/{kind}/{id}", a.reviewDetail)
	route("GET", "/{kind}/{id}/media/{mediaId}", a.reviewMedia)
	route("GET", "/{kind}/{id}/matches", a.reviewMatches)
	route("POST", "/{kind}/{id}/decision", a.reviewDecision)
}

func (a *App) reviewSummary(_ http.ResponseWriter, r *http.Request, staff reviewStaff) (any, error) {
	counts := map[string]int{}
	for kind, spec := range reviewKinds {
		if staff.allows(spec) {
			var n int
			if err := a.DB.QueryRow(r.Context(), "SELECT count(*)::int FROM "+spec.table+" WHERE status::text=$1", spec.pending).Scan(&n); err != nil {
				return nil, err
			}
			counts[kind] = n
		}
	}
	return catalogData(counts), nil
}

var reviewFields = strings.Fields("id status created_at updated_at name type content rating_snapshot reason description price_text unit category primary_category open_time review_note location_text supporter_count canteen_name floor_name floor_external_id stall_name stall_external_id dish_name dish_external_id published_name published_external_id author_label")

// Keep the source field order when hashing nested context. Node hashes JSON.stringify.
type reviewField struct {
	name  string
	value any
}

type reviewObject []reviewField

func (o reviewObject) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	b.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := json.Marshal(f.name)
		b.Write(key)
		b.WriteByte(':')
		if err := encoder.Encode(f.value); err != nil {
			return nil, err
		}
		b.Truncate(b.Len() - 1)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func reviewSelect(row map[string]any, fields []string) reviewObject {
	obj := make(reviewObject, 0, len(fields))
	for _, name := range fields {
		obj = append(obj, reviewField{name, row[name]})
	}
	return obj
}

func reviewSource(kind string) string {
	spec := reviewKinds[kind]
	var joins, columns string
	switch kind {
	case "submissions":
		joins = "LEFT JOIN stalls s ON s.id=r.stall_id LEFT JOIN floors f ON f.id=r.floor_id LEFT JOIN canteens c ON c.id=r.canteen_id"
	case "leads":
		joins = "LEFT JOIN stalls s ON s.id=r.stall_id LEFT JOIN floors f ON f.id=s.floor_id LEFT JOIN canteens c ON c.id=f.canteen_id"
	default:
		parent := "root"
		switch kind {
		case "comments":
			parent = "r"
		case "reply-reports":
			joins = "JOIN comment_replies target ON target.id=r.reply_id JOIN comments root ON root.id=target.comment_id"
		default:
			joins = "JOIN comments root ON root.id=r.comment_id"
		}
		joins += " LEFT JOIN dishes d ON d.id=COALESCE(" + parent + ".dish_id," + parent + ".related_dish_id) LEFT JOIN stalls s ON s.id=COALESCE(d.stall_id," + parent + ".related_stall_id) LEFT JOIN floors f ON f.id=s.floor_id LEFT JOIN canteens c ON c.id=f.canteen_id"
		columns = ",COALESCE(d.name," + parent + ".food_name,CASE WHEN " + parent + ".community_kind='QUESTION' THEN '吃饭提问' ELSE '饮食分享' END) AS dish_name,d.external_id AS dish_external_id"
		if spec.job != "" {
			joins += " LEFT JOIN users u ON u.id=r.user_id"
			columns += ",COALESCE(NULLIF(u.nickname,''),'匿名同学') AS author_label"
		}
		if kind == "comments" {
			columns += ",r.rating_snapshot::text AS review_rating"
		}
	}
	if spec.catalog {
		joins += " LEFT JOIN stalls ps ON ps.id=r.published_stall_id LEFT JOIN dishes pd ON pd.id=r.published_dish_id"
		columns = ",COALESCE(ps.name,pd.name) AS published_name,COALESCE(ps.external_id,pd.external_id) AS published_external_id"
	}
	return "SELECT r.*,md5(row_to_json(r)::text) AS row_version,c.name AS canteen_name,f.name AS floor_name,f.external_id AS floor_external_id,s.name AS stall_name,s.external_id AS stall_external_id" + columns + " FROM " + spec.table + " r " + joins
}

func reviewRow(row map[string]any) reviewObject {
	row["rating_snapshot"] = row["review_rating"]
	return reviewSelect(row, reviewFields)
}

func (a *App) reviewQueue(_ http.ResponseWriter, r *http.Request, _ reviewStaff) (any, error) {
	kind := r.PathValue("kind")
	spec := reviewKinds[kind]
	q := r.URL.Query()
	search := strings.TrimSpace(q.Get("q"))
	page, err := queryInt(r, "page", 1, 1, 10000)
	status := reviewDefault(q, "status", "pending")
	switch status {
	case "pending":
		status = spec.pending
	case "all", "PENDING_REVIEW", "PUBLISHED", "REJECTED", "APPROVED", "DUPLICATE", "PENDING", "REVIEWING", "INCLUDED", "DEFERRED", "RESOLVED", "DISMISSED":
	default:
		return nil, catalogFailure(400, "Invalid status")
	}
	if err != nil || !opsText(search, 0, 100) {
		return nil, catalogFailure(400, "Invalid query")
	}
	name := "dish_name"
	if spec.catalog {
		name = "name"
	}
	from := " FROM (" + reviewSource(kind) + ") items WHERE ($1='all' OR status::text=$1) AND ($2='' OR concat_ws(' '," + name + ",stall_name,canteen_name) ILIKE '%'||$2||'%')"
	var total int
	if err := a.DB.QueryRow(r.Context(), "SELECT count(*)::int"+from, status, search).Scan(&total); err != nil {
		return nil, err
	}
	rows, err := catalogRows(r.Context(), a.DB, "SELECT *"+from+" ORDER BY created_at,id LIMIT 25 OFFSET $3", status, search, (page-1)*25)
	if err != nil {
		return nil, err
	}
	data := make([]reviewObject, 0, len(rows))
	for _, row := range rows {
		data = append(data, reviewRow(row))
	}
	return map[string]any{"data": data, "total": total, "page": page}, nil
}

func reviewDefault(q map[string][]string, key, fallback string) string {
	if values := q[key]; len(values) > 0 {
		return values[0]
	}
	return fallback
}

func reviewEvidence(ctx context.Context, db catalogQuerier, fields, from string, args ...any) ([]reviewObject, error) {
	rows, err := db.Query(ctx, "SELECT "+fields+" "+from, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (reviewObject, error) {
		values, err := row.Values()
		if err != nil {
			return nil, err
		}
		object := make(reviewObject, len(values))
		for i, field := range row.FieldDescriptions() {
			object[i] = reviewField{field.Name, normalizeCatalogValue(values[i])}
		}
		return object, nil
	})
}

func loadReviewDetail(ctx context.Context, db catalogQuerier, kind, id string) (map[string]any, reviewObject, string, error) {
	spec := reviewKinds[kind]
	rows, err := catalogRows(ctx, db, reviewSource(kind)+" WHERE r.id=$1", id)
	if err != nil {
		return nil, nil, "", err
	}
	if len(rows) == 0 {
		return nil, nil, "", catalogFailure(404, "条目不存在或已不可访问")
	}
	row := rows[0]
	var job, related any
	if spec.job != "" {
		jobs, err := reviewEvidence(ctx, db, "status,decision,risk_level,reason,manual_review_reason,failure_code,updated_at::text", "FROM "+spec.job+" WHERE "+spec.subject+"=$1", id)
		if err != nil {
			return nil, nil, "", err
		}
		if len(jobs) > 0 {
			job = jobs[0]
		}
	}
	switch kind {
	case "replies":
		rows, err := reviewEvidence(ctx, db, "c.status,c.deleted_at,CASE WHEN c.deleted_at IS NULL THEN c.content ELSE '' END AS content,c.updated_at::text,CASE WHEN t.status='PUBLISHED' AND t.deleted_at IS NULL THEN t.content END AS target_content", "FROM comments c LEFT JOIN comment_replies t ON t.id=$2 WHERE c.id=$1", row["comment_id"], row["reply_to_reply_id"])
		if err != nil {
			return nil, nil, "", err
		}
		if len(rows) > 0 {
			related = rows[0]
		}
	case "comment-reports", "reply-reports":
		_, data, _, err := loadReviewDetail(ctx, db, reviewReportTarget(kind), catalogString(row[spec.subject]))
		if err != nil {
			return nil, nil, "", err
		}
		related = data
	}
	media := []reviewObject{}
	if spec.media != "" {
		media, err = reviewEvidence(ctx, db, "m.id,m.purpose,m.status,m.deleted_at,m.updated_at::text", "FROM "+spec.media+" l JOIN media_assets m ON m.id=l.media_id WHERE l."+spec.subject+"=$1 ORDER BY l.sort_order,m.id", id)
		if err != nil {
			return nil, nil, "", err
		}
	}
	if row["deleted_at"] != nil {
		row["content"] = ""
	}
	version := catalogHash([]any{row["row_version"], job, related, media})
	data := append(reviewRow(row), reviewField{"job", job}, reviewField{"context", related}, reviewField{"media", media}, reviewField{"version", version})
	return row, data, version, nil
}

func (a *App) reviewDetail(_ http.ResponseWriter, r *http.Request, _ reviewStaff) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	_, data, _, err := loadReviewDetail(r.Context(), a.DB, kind, id)
	if err != nil {
		return nil, err
	}
	activity, err := catalogRows(r.Context(), a.DB, `SELECT a.action,a.created_at,a.before_data->>'status' AS from_status,a.after_data->>'status' AS status,
 a.after_data->>'note' AS note,COALESCE(NULLIF(concat_ws(' ',u.first_name,u.last_name),''),'工作人员') AS actor
 FROM catalog_operations a LEFT JOIN directus_users u ON u.id::text=a.actor_id WHERE a.entity_type=$1 AND a.entity_id=$2 ORDER BY a.created_at DESC,a.id DESC LIMIT 20`, "review:"+kind, id)
	if err != nil {
		return nil, err
	}
	return catalogData(append(data, reviewField{"activity", activity})), nil
}

func (a *App) reviewMedia(w http.ResponseWriter, r *http.Request, _ reviewStaff) (any, error) {
	kind, id, mediaID := r.PathValue("kind"), r.PathValue("id"), r.PathValue("mediaId")
	spec := reviewKinds[kind]
	variant := reviewDefault(r.URL.Query(), "variant", "thumbnail")
	if spec.media == "" || !validUUID(mediaID) || (variant != "thumbnail" && variant != "display") {
		return nil, catalogFailure(400, "Invalid media query")
	}
	purpose := "COMMENT"
	if spec.catalog {
		purpose = "CATALOG_SUBMISSION"
	}
	var key, mime string
	var thumbnail *string
	err := a.DB.QueryRow(r.Context(), "SELECT m.object_key,m.thumbnail_object_key,m.mime_type FROM "+spec.media+" l JOIN media_assets m ON m.id=l.media_id WHERE l."+spec.subject+"=$1 AND m.id=$2 AND m.purpose=$3 AND m.deleted_at IS NULL AND m.status IN ('PENDING_REVIEW','APPROVED','REJECTED')", id, mediaID, purpose).Scan(&key, &thumbnail, &mime)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, catalogFailure(404, "图片不可用")
	}
	if err != nil {
		return nil, err
	}
	if variant == "thumbnail" && thumbnail != nil && *thumbnail != "" {
		key, mime = *thumbnail, "image/webp"
	}
	bytes, err := mediaRead(a.Config.MediaStorageRoot, key)
	if err != nil {
		return nil, catalogFailure(404, "图片文件不可用")
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Write(bytes)
	return nil, nil
}

func (a *App) reviewMatches(_ http.ResponseWriter, r *http.Request, _ reviewStaff) (any, error) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	search, floor := strings.TrimSpace(r.URL.Query().Get("q")), r.URL.Query().Get("floor")
	if !reviewKinds[kind].catalog || !opsText(search, 0, 100) || !opsText(floor, 0, 160) {
		return nil, catalogFailure(400, "Invalid matches query")
	}
	ctx := r.Context()
	row, _, _, err := loadReviewDetail(ctx, a.DB, kind, id)
	if err != nil {
		return nil, err
	}
	sql := `SELECT s.external_id AS id,s.name,c.name AS canteen_name,f.name AS floor_name FROM stalls s JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id WHERE ($1::uuid IS NULL OR f.id=$1) AND ($3='' OR f.external_id=$3) AND s.name ILIKE '%'||$2||'%' ORDER BY s.name,s.id LIMIT 30`
	args := []any{row["floor_id"], search, floor}
	if row["type"] == "DISH" {
		sql = `SELECT d.external_id AS id,d.name,d.price::float,d.unit,s.name AS stall_name FROM dishes d JOIN stalls s ON s.id=d.stall_id WHERE d.stall_id=$1 AND d.name ILIKE '%'||$2||'%' ORDER BY d.name,d.id LIMIT 30`
		args = []any{row["stall_id"], search}
	}
	rows, err := catalogRows(ctx, a.DB, sql, args...)
	return catalogData(rows), err
}

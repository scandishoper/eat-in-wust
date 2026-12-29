package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The row fingerprint detects edits through Directus even when it leaves
// updated_at unchanged. Keep it in PostgreSQL to retain sub-millisecond precision.
const adminAnnouncementSelect = `SELECT a.*,md5(to_jsonb(a)::text)||':'||a.xmin::text AS stamp,
 CASE WHEN status='DRAFT' THEN 'draft' WHEN status='ARCHIVED' THEN 'archived'
 WHEN published_at>now() OR starts_at>now() THEN 'scheduled' ELSE 'live' END AS state,
 (status='PUBLISHED' AND published_at<=now() AND (starts_at IS NULL OR starts_at<=now())
 AND popup_enabled AND (ends_at IS NULL OR ends_at>now())) AS popup_active FROM announcements a`

type publishingFields struct {
	Title              string  `json:"title"`
	Summary            string  `json:"summary"`
	Body               string  `json:"body"`
	PopupEnabled       bool    `json:"popupEnabled"`
	ShowCommunityGroup bool    `json:"showCommunityGroup"`
	StartsAt           *string `json:"startsAt"`
	EndsAt             *string `json:"endsAt"`
	Image              string  `json:"image"`
}

func (f *publishingFields) UnmarshalJSON(data []byte) error {
	type fields publishingFields
	if err := decodeJSON(data, (*fields)(f)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	for _, key := range []string{"title", "summary", "body", "popupEnabled", "showCommunityGroup", "startsAt", "endsAt", "image"} {
		raw, present := keys[key]
		if !present || (key != "startsAt" && key != "endsAt" && string(raw) == "null") {
			return errors.New("missing announcement field")
		}
	}
	return nil
}

type publishingCommand struct {
	RequestKey  string            `json:"requestKey"`
	Version     *string           `json:"version,omitempty"`
	Action      string            `json:"action"`
	RemindAgain *bool             `json:"remindAgain"`
	Fields      *publishingFields `json:"fields,omitempty"`
}

func (b *publishingCommand) UnmarshalJSON(data []byte) error {
	type command publishingCommand
	if err := decodeJSON(data, (*command)(b)); err != nil {
		return err
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return err
	}
	for _, key := range []string{"version", "remindAgain", "fields"} {
		if string(keys[key]) == "null" {
			return errors.New("unexpected null announcement command field")
		}
	}
	return nil
}

var announcementVersionPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var announcementSchedulePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})$`)

func parsePublishingSchedule(value *string) (*time.Time, error) {
	if value == nil {
		return nil, nil
	}
	s := *value
	if !announcementSchedulePattern.MatchString(s) {
		return nil, catalogFailure(400, "Invalid request body")
	}
	if s[len(s)-1] != 'Z' && s[len(s)-3] != ':' {
		s = s[:len(s)-2] + ":" + s[len(s)-2:]
	}
	layout := time.RFC3339
	if len(s) > 16 && s[16] != ':' {
		layout = "2006-01-02T15:04Z07:00"
	}
	t, err := time.Parse(layout, s)
	if err != nil {
		return nil, catalogFailure(400, "Invalid request body")
	}
	return &t, nil
}

func adminAnnouncementDTO(row map[string]any) map[string]any {
	stamp := sha256.Sum256([]byte(catalogString(row["stamp"])))
	delete(row, "stamp")
	row["version"] = hex.EncodeToString(stamp[:])
	return row
}

func (a *App) registerOperationsPublishing(mux *http.ServeMux) {
	const base = "/api/v1/admin/publishing"
	mux.HandleFunc("GET "+base+"/announcements", a.catalogPublishingRoute(a.listAdminAnnouncements))
	mux.HandleFunc("GET "+base+"/announcements/{id}", a.catalogPublishingRoute(a.getAdminAnnouncement))
	mux.HandleFunc("POST "+base+"/announcements", a.catalogPublishingRoute(a.executePublishingCommand))
	mux.HandleFunc("POST "+base+"/announcements/{id}/command", a.catalogPublishingRoute(a.executePublishingCommand))
	mux.HandleFunc("GET "+base+"/insights", a.catalogPublishingRoute(a.publishingInsights))
}

func (a *App) catalogSnapshot(ctx context.Context, read func(pgx.Tx) (any, error)) (any, error) {
	tx, err := a.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='15s'"); err != nil {
		return nil, err
	}
	result, err := read(tx)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit(ctx)
}

func (a *App) listAdminAnnouncements(r *http.Request, _ string) (any, error) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	page, err := queryInt(r, "page", 1, 1, 10000)
	states := r.URL.Query()["state"]
	state := "all"
	if len(states) == 1 {
		state = states[0]
	}
	if len(utf16.Encode([]rune(q))) > 100 || err != nil || len(r.URL.Query()["q"]) > 1 || len(states) > 1 {
		return nil, catalogFailure(400, "Invalid query")
	}
	switch state {
	case "all", "draft", "live", "scheduled", "archived":
	default:
		return nil, catalogFailure(400, "Invalid query")
	}
	ctx := r.Context()
	return a.catalogSnapshot(ctx, func(tx pgx.Tx) (any, error) {
		const from = ` FROM (` + adminAnnouncementSelect + `) items
 WHERE ($1='' OR title ILIKE '%'||$1||'%' OR summary ILIKE '%'||$1||'%') AND ($2='all' OR state=$2)`
		rows, err := catalogRows(ctx, tx, "SELECT *"+from+" ORDER BY updated_at DESC,id DESC LIMIT 25 OFFSET $3", q, state, (page-1)*25)
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			adminAnnouncementDTO(row)
			delete(row, "body")
		}
		var total int
		err = tx.QueryRow(ctx, "SELECT count(*)::int"+from, q, state).Scan(&total)
		return map[string]any{"data": rows, "total": total, "page": page}, err
	})
}

func (a *App) getAdminAnnouncement(r *http.Request, _ string) (any, error) {
	id := r.PathValue("id")
	if !validUUID(id) {
		return nil, catalogFailure(400, "Invalid id")
	}
	ctx := r.Context()
	return a.catalogSnapshot(ctx, func(tx pgx.Tx) (any, error) {
		row, err := getPublishingAnnouncement(ctx, tx, id, false)
		if err != nil {
			return nil, err
		}
		activity, err := catalogRows(ctx, tx, `SELECT action,created_at,after_data->'result' AS result FROM catalog_operations
 WHERE entity_type='announcements' AND entity_id=$1 ORDER BY created_at DESC,id DESC LIMIT 10`, id)
		if err != nil {
			return nil, err
		}
		row["activity"] = activity
		return map[string]any{"data": row}, nil
	})
}

func getPublishingAnnouncement(ctx context.Context, tx pgx.Tx, id string, lock bool) (map[string]any, error) {
	query := adminAnnouncementSelect + " WHERE a.id=$1"
	if lock {
		query += " FOR UPDATE"
	}
	rows, err := catalogRows(ctx, tx, query, id)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, catalogFailure(404, "公告不存在")
	}
	return adminAnnouncementDTO(rows[0]), nil
}

func catalogCommandReplay(ctx context.Context, tx pgx.Tx, actor, key, hash, conflictMessage string) (map[string]any, error) {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "ops:"+actor+":"+key); err != nil {
		return nil, err
	}
	var previousHash *string
	var result map[string]any
	err := tx.QueryRow(ctx, `SELECT request_hash,after_data->'result' FROM catalog_operations WHERE actor_id=$1 AND request_key=$2`, actor, key).Scan(&previousHash, &result)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if previousHash == nil || *previousHash != hash {
		return nil, catalogFailure(409, conflictMessage)
	}
	if result == nil {
		result = make(map[string]any, 1)
	}
	result["replayed"] = true
	return result, nil
}

func publishingAudit(row map[string]any) any {
	if row == nil {
		return json.RawMessage("null")
	}
	audit := make(map[string]any, 11)
	for _, key := range []string{"title", "summary", "body", "hero_image_url", "revision", "status", "popup_enabled", "show_community_group", "starts_at", "ends_at", "published_at"} {
		audit[key] = row[key]
	}
	return audit
}

func (a *App) executePublishingCommand(r *http.Request, actor string) (any, error) {
	id := r.PathValue("id")
	if id != "" && !validUUID(id) {
		return nil, catalogFailure(400, "Invalid id")
	}
	var b publishingCommand
	if err := catalogBody(r, &b); err != nil {
		return nil, err
	}
	if !validUUID(b.RequestKey) || (b.Version != nil && !announcementVersionPattern.MatchString(*b.Version)) {
		return nil, catalogFailure(400, "Invalid request body")
	}
	switch b.Action {
	case "save", "publish", "archive", "restore":
	default:
		return nil, catalogFailure(400, "Invalid request body")
	}
	if b.RemindAgain == nil {
		b.RemindAgain = new(bool)
	}
	var startsAt, endsAt *time.Time
	if f := b.Fields; f != nil {
		f.Title = strings.TrimSpace(f.Title)
		f.Summary = strings.TrimSpace(f.Summary)
		f.Body = strings.TrimSpace(f.Body)
		if f.Title == "" || utf8.RuneCountInString(f.Title) > 80 || utf8.RuneCountInString(f.Summary) > 200 || f.Body == "" || utf8.RuneCountInString(f.Body) > 10000 {
			return nil, catalogFailure(400, "Invalid request body")
		}
		switch f.Image {
		case "keep", "none", "logo":
		default:
			return nil, catalogFailure(400, "Invalid request body")
		}
		var err error
		if startsAt, err = parsePublishingSchedule(f.StartsAt); err != nil {
			return nil, err
		}
		if endsAt, err = parsePublishingSchedule(f.EndsAt); err != nil {
			return nil, err
		}
	}
	var commandID any
	if id != "" {
		commandID = id
	}
	hash := catalogHash([]any{commandID, b})
	ctx := r.Context()
	return catalogTx(ctx, a.DB, actor, b.RequestKey, hash, func(tx pgx.Tx) (any, error) {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout='15s'"); err != nil {
			return nil, err
		}
		replay, err := catalogCommandReplay(ctx, tx, actor, b.RequestKey, hash, "请勿将同一请求用于不同操作")
		if err != nil {
			return nil, err
		}
		if replay != nil {
			return map[string]any{"data": replay}, nil
		}
		var old map[string]any
		if id != "" {
			old, err = getPublishingAnnouncement(ctx, tx, id, true)
			if err != nil {
				return nil, err
			}
		}
		if err := validatePublishingTransition(b, old, startsAt, endsAt); err != nil {
			return nil, err
		}
		entityID, err := writePublishingAnnouncement(ctx, tx, id, b, old, startsAt, endsAt)
		if err != nil {
			return nil, err
		}
		after, err := getPublishingAnnouncement(ctx, tx, entityID, false)
		if err != nil {
			return nil, err
		}
		result := map[string]any{"id": entityID, "status": after["status"], "state": after["state"], "revision": after["revision"], "version": after["version"]}
		_, err = tx.Exec(ctx, `INSERT INTO catalog_operations(actor_id,entity_type,entity_id,action,before_data,after_data,request_key,request_hash)
 VALUES($1,'announcements',$2,$3,$4,$5,$6,$7)`, actor, entityID, b.Action, publishingAudit(old), map[string]any{"content": publishingAudit(after), "result": result}, b.RequestKey, hash)
		return map[string]any{"data": result}, err
	})
}

func validatePublishingTransition(b publishingCommand, old map[string]any, startsAt, endsAt *time.Time) error {
	if old != nil && (b.Version == nil || old["version"] != *b.Version) {
		return catalogFailure(409, "公告已被其他人修改，请重新打开核对；未覆盖线上内容")
	}
	if old == nil && (b.Action != "save" || b.Version != nil) {
		return catalogFailure(400, "请先保存草稿，再预览发布")
	}
	if *b.RemindAgain && (b.Action != "publish" || old["published_at"] == nil) {
		return catalogFailure(400, "再次提醒只适用于已发布过的公告")
	}
	switch b.Action {
	case "save":
		if old != nil && old["status"] != "DRAFT" {
			return catalogFailure(409, "线上公告需确认更新；已归档公告请先恢复草稿")
		}
	case "publish":
		if old["status"] == "ARCHIVED" {
			return catalogFailure(409, "请先恢复草稿，再发布")
		}
	case "archive":
		if old["status"] != "PUBLISHED" {
			return catalogFailure(409, "只有已发布或定时公告可以归档")
		}
	case "restore":
		if old["status"] != "ARCHIVED" {
			return catalogFailure(409, "只有归档公告可以恢复草稿")
		}
	}
	if b.Action == "archive" || b.Action == "restore" {
		if b.Fields != nil {
			return catalogFailure(400, "状态操作不能同时覆盖正文")
		}
		return nil
	}
	f := b.Fields
	if f == nil {
		return catalogFailure(400, "缺少公告内容")
	}
	if startsAt != nil && endsAt != nil && endsAt.UnixMilli() <= startsAt.UnixMilli() {
		return catalogFailure(400, "弹窗结束时间须晚于开始时间")
	}
	if b.Action == "publish" && f.PopupEnabled && endsAt != nil && endsAt.UnixMilli() <= time.Now().UnixMilli() {
		return catalogFailure(400, "弹窗结束时间已过，请调整或关闭启动弹窗")
	}
	if *b.RemindAgain && !f.PopupEnabled {
		return catalogFailure(400, "再次提醒需要开启启动弹窗")
	}
	if *b.RemindAgain && catalogNumber(old["revision"]) >= 2147483647 {
		return catalogFailure(400, "版本号已达到上限")
	}
	return nil
}

func writePublishingAnnouncement(ctx context.Context, tx pgx.Tx, id string, b publishingCommand, old map[string]any, startsAt, endsAt *time.Time) (string, error) {
	f := b.Fields
	if f == nil {
		status := "DRAFT"
		if b.Action == "archive" {
			status = "ARCHIVED"
		}
		_, err := tx.Exec(ctx, "UPDATE announcements SET status=$2,updated_at=now() WHERE id=$1", id, status)
		return id, err
	}
	var image any
	switch f.Image {
	case "logo":
		image = announcementLogoPath
	case "keep":
		image = old["hero_image_url"]
	}
	if old == nil {
		err := tx.QueryRow(ctx, `WITH new_id AS (SELECT gen_random_uuid() AS id)
 INSERT INTO announcements(id,slug,title,summary,body,hero_image_url,popup_enabled,show_community_group,starts_at,ends_at)
 SELECT id,'notice-'||id::text,$1,$2,$3,$4,$5,$6,$7,$8 FROM new_id RETURNING id::text`,
			f.Title, f.Summary, f.Body, image, f.PopupEnabled, f.ShowCommunityGroup, startsAt, endsAt).Scan(&id)
		return id, err
	}
	status := "DRAFT"
	if b.Action == "publish" {
		status = "PUBLISHED"
	}
	increment := 0
	if *b.RemindAgain {
		increment = 1
	}
	_, err := tx.Exec(ctx, `UPDATE announcements SET title=$2,summary=$3,body=$4,hero_image_url=$5,popup_enabled=$6,show_community_group=$7,
 starts_at=$8,ends_at=$9,status=$10::announcement_status,revision=revision+$11,
 published_at=CASE WHEN $10::announcement_status='PUBLISHED' THEN COALESCE(published_at,now()) ELSE published_at END,updated_at=now() WHERE id=$1`,
		id, f.Title, f.Summary, f.Body, image, f.PopupEnabled, f.ShowCommunityGroup, startsAt, endsAt, status, increment)
	return id, err
}

func (a *App) publishingInsights(r *http.Request, _ string) (any, error) {
	days, err := queryInt(r, "days", 7, 7, 30)
	if err != nil || (days != 7 && days != 30) {
		return nil, catalogFailure(400, "Invalid days")
	}
	ctx := r.Context()
	return a.catalogSnapshot(ctx, func(tx pgx.Tx) (any, error) {
		var asOf, since time.Time
		var today string
		err := tx.QueryRow(ctx, `SELECT now(),to_char(now() AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD'),
 (((now() AT TIME ZONE 'Asia/Shanghai')::date-($1::int-1))::timestamp AT TIME ZONE 'Asia/Shanghai')`, days).Scan(&asOf, &today, &since)
		if err != nil {
			return nil, err
		}
		asOf = asOf.Truncate(time.Millisecond)
		daily, err := catalogRows(ctx, tx, `WITH dates AS (
 SELECT to_char(d,'YYYY-MM-DD') AS day FROM generate_series($1::text::date-($2::int-1),$1::text::date,interval '1 day') d
 ), rating_daily AS (SELECT to_char(created_at AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD') AS day,count(*)::int AS n
 FROM ratings WHERE created_at >= $3 AND created_at <= $4 GROUP BY 1),
 comment_daily AS (SELECT to_char(c.created_at AT TIME ZONE 'Asia/Shanghai','YYYY-MM-DD') AS day,count(*)::int AS n
 FROM comments c WHERE `+discussionPublicRoot+` AND c.created_at >= $3 AND c.created_at <= $4 GROUP BY 1)
 SELECT dates.day,COALESCE(r.n,0)::int AS ratings,COALESCE(c.n,0)::int AS comments FROM dates
 LEFT JOIN rating_daily r USING(day) LEFT JOIN comment_daily c USING(day) ORDER BY day`, today, days, since, asOf)
		if err != nil {
			return nil, err
		}
		coverage, err := catalogRows(ctx, tx, `SELECT c.external_id AS id,c.name,count(DISTINCT s.id)::int AS stalls,count(d.id)::int AS dishes,
 count(m.id)::int AS covered_dishes,count(d.id) FILTER(WHERE EXISTS(SELECT 1 FROM ratings r WHERE r.dish_id=d.id))::int AS rated_dishes,
 (SELECT count(*)::int FROM stalls es JOIN floors ef ON ef.id=es.floor_id WHERE ef.canteen_id=c.id
 AND NOT EXISTS(SELECT 1 FROM dishes ed WHERE ed.stall_id=es.id)) AS empty_menus
 FROM canteens c LEFT JOIN floors f ON f.canteen_id=c.id LEFT JOIN stalls s ON s.floor_id=f.id LEFT JOIN dishes d ON d.stall_id=s.id
 LEFT JOIN media_assets m ON m.id=d.cover_media_id AND m.purpose='DISH_COVER' AND m.status='APPROVED' AND m.deleted_at IS NULL
 GROUP BY c.id ORDER BY c.sort_order,c.name,c.id`)
		if err != nil {
			return nil, err
		}
		stalls, err := catalogRows(ctx, tx, `WITH r AS (SELECT d.stall_id,count(*)::int AS n FROM ratings r JOIN dishes d ON d.id=r.dish_id WHERE r.created_at >= $1 AND r.created_at <= $2 GROUP BY d.stall_id),
 p AS (SELECT d.stall_id,count(*)::int AS n FROM comments c JOIN dishes d ON d.id=c.dish_id WHERE `+discussionPublicRoot+` AND c.created_at >= $1 AND c.created_at <= $2 GROUP BY d.stall_id)
 SELECT s.external_id AS id,s.name,c.name AS canteen_name,f.name AS floor_name,COALESCE(r.n,0)::int AS ratings,COALESCE(p.n,0)::int AS comments
 FROM stalls s JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id LEFT JOIN r ON r.stall_id=s.id LEFT JOIN p ON p.stall_id=s.id
 WHERE COALESCE(r.n,0)+COALESCE(p.n,0)>0 ORDER BY COALESCE(r.n,0)+COALESCE(p.n,0) DESC,s.name,s.id LIMIT 10`, since, asOf)
		if err != nil {
			return nil, err
		}
		var ratings, comments int
		for _, day := range daily {
			ratings += int(catalogNumber(day["ratings"]))
			comments += int(catalogNumber(day["comments"]))
		}
		const timestamp = "2006-01-02T15:04:05.000Z"
		return map[string]any{"data": map[string]any{
			"asOf": asOf.UTC().Format(timestamp), "since": since.UTC().Format(timestamp), "days": days, "timeZone": "Asia/Shanghai",
			"daily": daily, "coverage": coverage, "stalls": stalls, "totals": map[string]int{"ratings": ratings, "comments": comments},
		}}, nil
	})
}

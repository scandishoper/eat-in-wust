package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

type commentPosition struct {
	CreatedAt string `json:"createdAt"`
	ID        string `json:"id"`
}

func commentReadCursor(raw string) (*commentPosition, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 512 {
		return nil, errors.New("cursor too long")
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	var position commentPosition
	if err = json.Unmarshal(b, &position); err != nil {
		return nil, err
	}
	if !validUUID(position.ID) {
		return nil, errors.New("invalid cursor id")
	}
	if _, err = time.Parse(time.RFC3339Nano, position.CreatedAt); err != nil {
		return nil, err
	}
	return &position, nil
}

func commentEncodeCursor(row map[string]any, field string) string {
	// Accept old millisecond cursors and emit full precision for stable keyset paging.
	b, _ := json.Marshal(commentPosition{CreatedAt: discussionTime(row[field]).UTC().Format(time.RFC3339Nano), ID: discussionString(row["id"])})
	return base64.RawURLEncoding.EncodeToString(b)
}

func commentMap(row map[string]any) map[string]any {
	author := strings.TrimSpace(discussionString(row["nickname"]))
	if author == "" {
		author = "微信用户"
	}
	avatar := ""
	if id := discussionString(row["avatar_media_id"]); id != "" {
		avatar = "/api/v1/media/" + id + "/thumbnail"
	}
	images := row["images"]
	if images == nil {
		images = []string{}
	}
	display := row["image_display_urls"]
	if display == nil {
		display = []string{}
	}
	preview := row["reply_preview"]
	if preview == nil {
		preview = []map[string]any{}
	}
	isMine, _ := row["is_mine"].(bool)
	result := map[string]any{"id": row["id"], "dishId": row["dish_external_id"], "stallId": row["stall_external_id"],
		"content": row["content"], "images": images, "imageDisplayUrls": display,
		"ratingSnapshot": discussionNumber(row["rating_snapshot"]), "status": discussionStatus(row["status"]),
		"authorLabel": author, "authorAvatarFileId": avatar, "createdAt": discussionMillis(row["created_at"]),
		"updatedAt": discussionMillis(row["updated_at"]), "isMine": isMine,
		"replyCount": discussionNumber(row["reply_count"]), "replyPreview": preview}
	if profileID, exists := row["public_profile_id"]; exists {
		kind := discussionString(row["community_kind"])
		if kind == "" {
			kind = "REVIEW"
		}
		result["kind"] = kind
		result["authorProfileId"] = discussionString(profileID)
		result["dishId"] = discussionString(row["dish_external_id"])
		result["stallId"] = discussionString(row["stall_external_id"])
		result["likeCount"] = discussionNumber(row["like_count"])
		result["likedByMe"] = row["liked_by_me"] == true
		if isMine && row["read_count"] != nil {
			result["readCount"] = discussionNumber(row["read_count"])
		}
	}
	if value, ok := row["author_experience"]; ok {
		n := discussionNumber(value)
		if n < 0 {
			n = 0
		}
		result["authorExperience"] = int64(n)
	}
	return result
}

func commentMapFeed(row map[string]any) map[string]any {
	result := commentMap(row)
	address := strings.TrimSpace(discussionString(row["stall_address"]))
	stall := discussionString(row["stall_name"])
	canteen := discussionString(row["canteen_name"])
	floor := discussionString(row["floor_name"])
	result["dishName"] = discussionString(row["dish_name"])
	result["dishPrice"] = discussionNumber(row["dish_price"])
	unit := discussionString(row["dish_unit"])
	_, production := row["public_profile_id"]
	if row["dish_unit"] == nil || !production && unit == "" {
		unit = "份"
	}
	result["dishUnit"] = unit
	if id := discussionString(row["cover_media_id"]); id != "" {
		result["dishImage"] = "/api/v1/media/" + id + "/thumbnail"
	}
	result["stallName"] = stall
	result["canteenId"] = discussionString(row["canteen_external_id"])
	result["canteenName"] = canteen
	result["floorName"] = floor
	result["stallAddress"] = address
	if production && stall == "" {
		result["locationText"] = ""
		return result
	}
	if stall == "" {
		stall = "窗口待补充"
	}
	if canteen == "" {
		canteen = "食堂待补充"
	}
	if floor == "" {
		floor = "楼层待补充"
	}
	if address != "" {
		result["locationText"] = address + " · " + stall
	} else {
		result["locationText"] = canteen + " · " + floor + " · " + stall
	}
	return result
}

func (a *App) registerComments(mux *http.ServeMux) {
	register := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if a.isProd0026() {
				w.Header().Set("Cache-Control", "private, no-store")
			}
			handler(w, r)
		})
	}
	register("GET /api/v1/comments/feed", func(w http.ResponseWriter, r *http.Request) { a.commentRead(w, r, "feed") })
	register("GET /api/v1/dishes/{id}/comments", func(w http.ResponseWriter, r *http.Request) { a.commentRead(w, r, "dish") })
	register("GET /api/v1/stalls/{id}/comments", func(w http.ResponseWriter, r *http.Request) { a.commentRead(w, r, "stall") })
	register("GET /api/v1/me/comments", func(w http.ResponseWriter, r *http.Request) { a.commentRead(w, r, "mine") })
	register("POST /api/v1/dishes/{id}/comments", a.commentCreate)
	register("DELETE /api/v1/comments/{id}", a.commentDelete)
	register("POST /api/v1/comments/{id}/reports", a.commentReport)
}

func (a *App) commentRead(w http.ResponseWriter, r *http.Request, scope string) {
	defaultLimit, maxLimit := 50, 100
	if scope == "feed" {
		defaultLimit, maxLimit = 20, 50
	}
	limit, ok := a.discussionPage(w, r, defaultLimit, maxLimit)
	if !ok {
		return
	}
	position, err := commentReadCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, r, 400, "INVALID_CURSOR", "评论分页参数无效")
		return
	}
	var user *User
	if scope == "mine" {
		if a.isProd0026() {
			user, ok = a.prodCommentUser(w, r)
		} else {
			user, ok = a.requireConfiguredUser(w, r)
		}
		if !ok {
			return
		}
	} else {
		user, err = a.sessionUser(r)
		if err != nil {
			discussionError(w, r, err)
			return
		}
	}
	args := []any{}
	add := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	where := discussionPublicRoot
	field := "created_at"
	if scope == "mine" {
		where = "c.user_id=" + add(user.ID) + " AND c.status<>'DELETED'"
		field = "updated_at"
	}
	trimID := strings.TrimSpace
	if a.isProd0026() {
		trimID = ecmascriptTrim
	}
	if scope == "dish" || scope == "stall" {
		id := trimID(r.PathValue("id"))
		if id == "" || utf16Len(id) > 160 {
			writeError(w, r, 400, "BAD_REQUEST", "无效的 ID")
			return
		}
		table, code, message := "dishes", "DISH_NOT_FOUND", "菜品不存在"
		alias := "d"
		if scope == "stall" {
			table, code, message, alias = "stalls", "STALL_NOT_FOUND", "窗口不存在", "s"
		}
		var exists bool
		if err := a.DB.QueryRow(r.Context(), "SELECT EXISTS (SELECT 1 FROM "+table+" WHERE external_id=$1)", id).Scan(&exists); err != nil {
			discussionError(w, r, err)
			return
		}
		if !exists {
			writeError(w, r, 404, code, message)
			return
		}
		where += " AND " + alias + ".external_id=" + add(id)
	}
	if scope == "feed" {
		if id := r.URL.Query().Get("canteenId"); id != "" || a.isProd0026() && r.URL.Query().Has("canteenId") {
			id = trimID(id)
			if id == "" || utf16Len(id) > 160 {
				writeError(w, r, 400, "BAD_REQUEST", "无效的食堂范围")
				return
			}
			where += " AND canteen.external_id=" + add(id)
		}
		if raw, exists := r.URL.Query()["canteenIds"]; exists {
			if len(raw) != 1 || utf16Len(raw[0]) > 16000 {
				writeError(w, r, 400, "BAD_REQUEST", "无效的食堂范围")
				return
			}
			ids := []string{}
			for _, id := range strings.Split(raw[0], ",") {
				if id == "" {
					continue
				}
				id = trimID(id)
				if id == "" || utf16Len(id) > 160 {
					writeError(w, r, 400, "BAD_REQUEST", "无效的食堂范围")
					return
				}
				ids = append(ids, id)
			}
			if len(ids) > 100 {
				writeError(w, r, 400, "BAD_REQUEST", "无效的食堂范围")
				return
			}
			if len(ids) > 0 {
				where += " AND canteen.external_id=ANY(" + add(ids) + "::text[])"
			}
		}
	}
	isMine := "FALSE"
	if user != nil {
		isMine = "c.user_id=" + add(user.ID) + "::uuid"
	}
	if position != nil {
		where += " AND (c." + field + ",c.id)<(" + add(position.CreatedAt) + "::timestamptz," + add(position.ID) + "::uuid)"
	}
	columns := `c.id,c.content,c.rating_snapshot,c.status,c.created_at,c.updated_at,d.external_id AS dish_external_id,
 s.external_id AS stall_external_id,u.nickname,u.experience AS author_experience,` + isMine + ` AS is_mine`
	joins := ` JOIN users u ON u.id=c.user_id JOIN dishes d ON d.id=c.dish_id JOIN stalls s ON s.id=d.stall_id`
	if !a.isProd0026() || scope != "mine" {
		columns += ",avatar.id AS avatar_media_id"
		joins += ` LEFT JOIN media_assets avatar ON avatar.id=u.avatar_media_id AND avatar.purpose='AVATAR'
 AND avatar.status='APPROVED' AND avatar.deleted_at IS NULL`
	}
	if a.isProd0026() {
		columns += ",c.community_kind"
		where += " AND c.community_kind='REVIEW'"
		if scope == "mine" {
			columns += ",NULL AS public_profile_id,(SELECT count(*)::int FROM comment_reads cr WHERE cr.comment_id=c.id) AS read_count"
		} else {
			columns += ",u.public_profile_id"
		}
	}
	if scope == "feed" {
		columns += `,d.name AS dish_name,d.price AS dish_price,d.unit AS dish_unit,cover.id AS cover_media_id,
 s.name AS stall_name,s.address AS stall_address,canteen.external_id AS canteen_external_id,canteen.short_name AS canteen_name,floor.name AS floor_name`
		joins += ` JOIN floors floor ON floor.id=s.floor_id JOIN canteens canteen ON canteen.id=floor.canteen_id
 LEFT JOIN media_assets cover ON cover.id=d.cover_media_id AND cover.purpose='DISH_COVER' AND cover.status='APPROVED' AND cover.deleted_at IS NULL`
	}
	rows, err := discussionRows(r.Context(), a.DB, "SELECT "+columns+" FROM comments c"+joins+" WHERE "+where+" ORDER BY c."+field+" DESC,c.id DESC LIMIT "+add(limit+1), args...)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	viewer := ""
	if user != nil {
		viewer = user.ID
	}
	if err = a.discussionAttach(r.Context(), rows, viewer); err != nil {
		discussionError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if scope == "feed" {
			items = append(items, commentMapFeed(row))
		} else {
			items = append(items, commentMap(row))
		}
	}
	result := map[string]any{"items": items}
	if hasMore {
		result["nextCursor"] = commentEncodeCursor(rows[len(rows)-1], field)
	}
	if scope == "feed" {
		result["hasMore"] = hasMore
	}
	writeData(w, result)
}

func (a *App) commentCreate(w http.ResponseWriter, r *http.Request) {
	if a.isProd0026() {
		a.commentCreate0026(w, r)
		return
	}
	var body struct {
		Content  *string            `json:"content"`
		MediaIDs discussionMediaIDs `json:"mediaIds"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Content == nil || len(body.MediaIDs) > 3 {
		writeError(w, r, 400, "BAD_REQUEST", "评论内容格式无效")
		return
	}
	content := strings.TrimSpace(*body.Content)
	if utf8.RuneCountInString(content) > 500 || (content == "" && len(body.MediaIDs) == 0) {
		writeError(w, r, 400, "INVALID_COMMENT", "评论至少需要文字或一张图片，且文字不能超过 500 个字符")
		return
	}
	seen := map[string]bool{}
	for _, id := range body.MediaIDs {
		if !validUUID(id) {
			writeError(w, r, 400, "BAD_REQUEST", "评论图片格式无效")
			return
		}
		if seen[id] {
			writeError(w, r, 400, "DUPLICATE_MEDIA", "图片不能重复添加")
			return
		}
		seen[id] = true
	}
	user, ok := a.requireConfiguredUser(w, r)
	if !ok {
		return
	}
	dishExternal := strings.TrimSpace(r.PathValue("id"))
	if dishExternal == "" || utf16Len(dishExternal) > 160 {
		writeError(w, r, 400, "BAD_REQUEST", "无效的菜品 ID")
		return
	}
	dishes, err := discussionRows(r.Context(), a.DB, `SELECT d.id,d.external_id,s.external_id AS stall_external_id FROM dishes d JOIN stalls s ON s.id=d.stall_id WHERE d.external_id=$1`, dishExternal)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(dishes) == 0 {
		writeError(w, r, 404, "DISH_NOT_FOUND", "菜品不存在")
		return
	}
	dish := dishes[0]
	ratings, err := discussionRows(r.Context(), a.DB, `SELECT r.score,u.experience FROM ratings r JOIN users u ON u.id=r.user_id WHERE r.user_id=$1 AND r.dish_id=$2`, user.ID, dish["id"])
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(ratings) == 0 {
		writeError(w, r, 409, "RATING_REQUIRED", "请先完成评分，再发表评价")
		return
	}
	tx, err := a.DB.Begin(r.Context())
	if err != nil {
		discussionError(w, r, err)
		return
	}
	defer tx.Rollback(r.Context())
	if len(body.MediaIDs) > 0 {
		// Serialize attachment validation with competing comment creations.
		media, err := discussionRows(r.Context(), tx, `SELECT id FROM media_assets WHERE id=ANY($1::uuid[]) AND owner_user_id=$2
 AND purpose='COMMENT' AND status='PENDING_REVIEW' AND deleted_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM comment_media WHERE media_id=media_assets.id) ORDER BY id FOR UPDATE`, body.MediaIDs, user.ID)
		if err != nil {
			discussionError(w, r, err)
			return
		}
		if len(media) != len(body.MediaIDs) {
			writeError(w, r, 409, "MEDIA_NOT_ATTACHABLE", "图片尚未完成上传或不可使用")
			return
		}
	}
	var id, status string
	var created, updated time.Time
	err = tx.QueryRow(r.Context(), `INSERT INTO comments(user_id,dish_id,content,rating_snapshot) VALUES($1,$2,$3,$4)
 RETURNING id::text,status::text,created_at,updated_at`, user.ID, dish["id"], content, ratings[0]["score"]).Scan(&id, &status, &created, &updated)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	for index, mediaID := range body.MediaIDs {
		_, err = tx.Exec(r.Context(), `INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,$3)`, id, mediaID, index)
		if err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				writeError(w, r, 409, "MEDIA_NOT_ATTACHABLE", "图片尚未完成上传或不可使用")
				return
			}
			discussionError(w, r, err)
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO comment_moderation_jobs(comment_id) VALUES($1)`, id); err != nil {
		discussionError(w, r, err)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		discussionError(w, r, err)
		return
	}
	row := map[string]any{"id": id, "status": status, "created_at": created, "updated_at": updated, "content": content, "rating_snapshot": ratings[0]["score"],
		"dish_external_id": dishExternal, "stall_external_id": dish["stall_external_id"], "nickname": user.Nickname, "author_experience": ratings[0]["experience"], "is_mine": true}
	writeJSON(w, 201, map[string]any{"data": commentMap(row)})
}

func (a *App) commentDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	user, ok := a.requireConfiguredUser(w, r)
	if !ok {
		return
	}
	tag, err := a.DB.Exec(r.Context(), `UPDATE comments SET status='DELETED' WHERE id=$1 AND user_id=$2 AND status<>'DELETED'`, id, user.ID)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, r, 404, "COMMENT_NOT_FOUND", "评论不存在或不可操作")
		return
	}
	writeData(w, map[string]bool{"deleted": true})
}

func (a *App) commentReport(w http.ResponseWriter, r *http.Request) {
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason      string                 `json:"reason"`
		Description discussionOptionalText `json:"description"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if !discussionReportReason(body.Reason) {
		writeError(w, r, 400, "BAD_REQUEST", "举报内容格式无效")
		return
	}
	var description any
	if body.Description.Present {
		s := strings.TrimSpace(body.Description.Value)
		if utf8.RuneCountInString(s) > 300 {
			writeError(w, r, 400, "INVALID_REPORT", "补充说明不能超过 300 个字符")
			return
		}
		if s != "" {
			description = s
		}
	}
	user, ok := a.requireConfiguredUser(w, r)
	if !ok {
		return
	}
	rows, err := discussionRows(r.Context(), a.DB, `SELECT id,user_id FROM comments WHERE id=$1 AND status='PUBLISHED' AND deleted_at IS NULL`, id)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(rows) == 0 {
		writeError(w, r, 404, "COMMENT_NOT_REPORTABLE", "这条评论当前无法举报")
		return
	}
	if discussionString(rows[0]["user_id"]) == user.ID {
		writeError(w, r, 403, "CANNOT_REPORT_OWN_COMMENT", "不能举报自己的评论")
		return
	}
	tag, err := a.DB.Exec(r.Context(), `
		WITH locked AS MATERIALIZED (SELECT pg_advisory_xact_lock(hashtextextended($2::uuid::text,0)))
		INSERT INTO comment_reports(comment_id,reporter_user_id,reason,description)
		SELECT $1::uuid,$2::uuid,$3,$4 FROM locked ON CONFLICT DO NOTHING`, id, user.ID, body.Reason, description)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	created := tag.RowsAffected() > 0
	writeData(w, map[string]bool{"created": created, "alreadyReported": !created})
}

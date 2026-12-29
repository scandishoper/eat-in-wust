package api

import (
	"net/http"
	"strings"
	"unicode/utf8"
)

const legacyDiscussionLocation = "JOIN dishes d ON d.id=c.dish_id JOIN stalls s ON s.id=d.stall_id"
const productionDiscussionLocation = `LEFT JOIN dishes d ON d.id=COALESCE(c.dish_id,c.related_dish_id)
 LEFT JOIN stalls s ON s.id=COALESCE(d.stall_id,c.related_stall_id)`

func (a *App) registerReplies(mux *http.ServeMux) {
	register := func(pattern string, handler http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if a.isProd0026() {
				w.Header().Set("Cache-Control", "private, no-store")
			}
			handler(w, r)
		})
	}
	register("GET /api/v1/comments/{id}/replies", a.replyThread)
	register("POST /api/v1/comments/{id}/replies", a.replyCreate)
	register("DELETE /api/v1/replies/{id}", a.replyDelete)
	register("POST /api/v1/replies/{id}/reports", a.replyReport)
	register("GET /api/v1/me/reply-notifications/unread", a.replyUnread)
	register("GET /api/v1/me/reply-notifications", a.replyNotifications)
	register("PUT /api/v1/me/reply-notifications/{id}/read", a.replyReadNotification)
	register("PUT /api/v1/me/reply-notifications/read-all", a.replyReadAll)
}

// Reading notifications remains available to existing non-ACTIVE sessions.
func (a *App) replyReadUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	user, err := a.sessionUser(r)
	if err != nil {
		discussionError(w, r, err)
		return nil, false
	}
	if user == nil {
		writeError(w, r, 401, "AUTH_REQUIRED", "请先登录")
		return nil, false
	}
	return user, true
}

func (a *App) replyPage(w http.ResponseWriter, r *http.Request) (int, bool) {
	if a.isProd0026() {
		return productionReplyPage(w, r)
	}
	return a.discussionPage(w, r, 20, 50)
}

func (a *App) replyThread(w http.ResponseWriter, r *http.Request) {
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	limit, ok := a.replyPage(w, r)
	if !ok {
		return
	}
	position, err := discussionReadCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, r, 400, "INVALID_CURSOR", "分页参数无效")
		return
	}
	ownPosition, err := discussionReadCursor(r.URL.Query().Get("ownCursor"))
	if err != nil {
		writeError(w, r, 400, "INVALID_CURSOR", "分页参数无效")
		return
	}
	focus := r.URL.Query().Get("focusId")
	if focus != "" && !validUUID(focus) {
		writeError(w, r, 400, "BAD_REQUEST", "无效的回复 ID")
		return
	}
	user, err := a.sessionUser(r)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	userID := ""
	var userArg any
	if user != nil {
		userID = user.ID
		userArg = user.ID
	}
	dishName, profile := "d.name", ""
	joins := legacyDiscussionLocation
	if a.isProd0026() {
		dishName, profile = "COALESCE(d.name,c.food_name)", "u.public_profile_id,"
		joins = productionDiscussionLocation
	}
	roots, err := discussionRows(r.Context(), a.DB, `SELECT c.*,d.external_id AS dish_external_id,`+dishName+` AS dish_name,
 s.external_id AS stall_external_id,s.name AS stall_name,u.nickname,`+profile+`avatar.id AS avatar_media_id,
 (c.user_id=$2::uuid) AS is_mine
 FROM comments c JOIN users u ON u.id=c.user_id `+joins+`
 LEFT JOIN media_assets avatar ON avatar.id=u.avatar_media_id AND avatar.purpose='AVATAR' AND avatar.status='APPROVED' AND avatar.deleted_at IS NULL
 WHERE c.id=$1 AND `+discussionPublicRoot, id, userArg)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(roots) == 0 {
		writeError(w, r, 404, "COMMENT_UNAVAILABLE", "原评论已不可见")
		return
	}
	result := map[string]any{}
	items := []map[string]any{}
	if a.isProd0026() && r.URL.Query().Get("grouped") == "1" {
		groups, next := a.readReplyGroups(r.Context(), id, userID, position, limit)
		result["groups"] = groups
		if next != "" {
			result["nextCursor"] = next
		}
		for _, group := range groups {
			if group.Root != nil {
				items = append(items, group.Root)
			}
			items = append(items, group.Items...)
		}
	} else {
		when, cursorID := discussionCursorArgs(position)
		rows, err := discussionRows(r.Context(), a.DB, a.discussionReplyQuery()+` WHERE r.comment_id=$1 AND `+discussionPublicRoot+`
 AND r.status='PUBLISHED' AND r.deleted_at IS NULL
 AND ($2::timestamptz IS NULL OR (r.created_at,r.id)>($2::timestamptz,$3::uuid))
 ORDER BY r.created_at ASC,r.id ASC LIMIT $4`, id, when, cursorID, limit+1)
		if err != nil {
			discussionError(w, r, err)
			return
		}
		if len(rows) > limit {
			result["nextCursor"] = discussionEncodeCursor(rows[limit-1])
			rows = rows[:limit]
		}
		if a.isProd0026() {
			if err := attachDiscussionLikes(r.Context(), a.DB, rows, replyLikeTarget, userID); err != nil {
				panic(err)
			}
		}
		for _, row := range rows {
			items = append(items, discussionMapReply(row, userID))
		}
	}
	result["items"] = items
	ownItems := []map[string]any{}
	if user != nil {
		ownTime, ownID := discussionCursorArgs(ownPosition)
		own, err := discussionRows(r.Context(), a.DB, a.discussionReplyQuery()+` WHERE r.comment_id=$1 AND r.user_id=$2
 AND r.status IN ('PENDING_REVIEW','REJECTED') AND `+discussionPublicRoot+`
 AND ($3::timestamptz IS NULL OR (r.created_at,r.id)<($3::timestamptz,$4::uuid))
 ORDER BY r.created_at DESC,r.id DESC LIMIT 21`, id, user.ID, ownTime, ownID)
		if err != nil {
			discussionError(w, r, err)
			return
		}
		if len(own) > 20 {
			result["ownNextCursor"] = discussionEncodeCursor(own[19])
			own = own[:20]
		}
		for _, row := range own {
			ownItems = append(ownItems, discussionMapReply(row, userID))
		}
	}
	result["ownReplies"] = ownItems
	if focus != "" {
		focused, err := discussionRows(r.Context(), a.DB, a.discussionReplyQuery()+` WHERE r.comment_id=$1 AND r.id=$2
 AND r.status='PUBLISHED' AND r.deleted_at IS NULL AND `+discussionPublicRoot, id, focus)
		if err != nil {
			discussionError(w, r, err)
			return
		}
		if len(focused) > 0 {
			if a.isProd0026() {
				if err := attachDiscussionLikes(r.Context(), a.DB, focused, replyLikeTarget, userID); err != nil {
					panic(err)
				}
			}
			result["focusedReply"] = discussionMapReply(focused[0], userID)
		}
	}
	if err = a.discussionAttach(r.Context(), roots, userID); err != nil {
		discussionError(w, r, err)
		return
	}
	result["comment"] = commentMapFeed(roots[0])
	writeData(w, result)
}

func (a *App) replyCreate(w http.ResponseWriter, r *http.Request) {
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	var body struct {
		Content    *string                `json:"content"`
		ReplyTo    discussionOptionalText `json:"replyToReplyId"`
		RequestKey string                 `json:"requestKey"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Content == nil || !validUUID(body.RequestKey) || (body.ReplyTo.Present && !validUUID(body.ReplyTo.Value)) {
		writeError(w, r, 400, "BAD_REQUEST", "回复参数无效")
		return
	}
	content := strings.TrimSpace(*body.Content)
	if n := utf8.RuneCountInString(content); n < 1 || n > 500 {
		writeError(w, r, 400, "BAD_REQUEST", "回复需要 1 至 500 个字符")
		return
	}
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	tx, err := a.DB.Begin(r.Context())
	if err != nil {
		discussionError(w, r, err)
		return
	}
	defer tx.Rollback(r.Context())
	// ANCHOR(go-reply-idempotency): A per-user lock serializes both replay and rate checks.
	active, err := discussionRows(r.Context(), tx, `SELECT id FROM users WHERE id=$1 AND status='ACTIVE' FOR UPDATE`, user.ID)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(active) == 0 {
		writeError(w, r, 403, "USER_FORBIDDEN", "当前账号不能参与讨论")
		return
	}
	prior, err := discussionRows(r.Context(), tx, `SELECT * FROM comment_replies WHERE user_id=$1 AND request_key=$2`, user.ID, body.RequestKey)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	var target any
	if body.ReplyTo.Present {
		target = body.ReplyTo.Value
	}
	if len(prior) > 0 {
		row := prior[0]
		if discussionString(row["comment_id"]) != id || discussionString(row["content"]) != content || discussionString(row["reply_to_reply_id"]) != discussionString(target) {
			writeError(w, r, 409, "REQUEST_KEY_CONFLICT", "请重新提交这条回复")
			return
		}
		writeData(w, map[string]any{"id": row["id"], "status": discussionStatus(row["status"]), "replayed": true})
		return
	}
	original, err := discussionRows(r.Context(), tx, `SELECT c.id FROM comments c WHERE c.id=$1 AND `+discussionPublicRoot+` FOR SHARE OF c`, id)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(original) == 0 {
		writeError(w, r, 404, "COMMENT_UNAVAILABLE", "原评论已不可见")
		return
	}
	if body.ReplyTo.Present {
		targets, err := discussionRows(r.Context(), tx, `SELECT id FROM comment_replies WHERE id=$1 AND comment_id=$2 AND status='PUBLISHED' AND deleted_at IS NULL FOR SHARE`, body.ReplyTo.Value, id)
		if err != nil {
			discussionError(w, r, err)
			return
		}
		if len(targets) == 0 {
			writeError(w, r, 409, "REPLY_TARGET_UNAVAILABLE", "被回复的内容已不可见，请重新选择")
			return
		}
	}
	rate, err := discussionRows(r.Context(), tx, `SELECT count(*)::int AS count,bool_or(created_at>NOW()-INTERVAL '10 seconds') AS too_recent
 FROM comment_replies WHERE user_id=$1 AND created_at>NOW()-INTERVAL '1 hour'`, user.ID)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if discussionNumber(rate[0]["count"]) >= 30 || rate[0]["too_recent"] == true {
		writeError(w, r, 429, "REPLY_RATE_LIMIT", "回复太频繁，请稍后再试")
		return
	}
	var replyID string
	err = tx.QueryRow(r.Context(), `INSERT INTO comment_replies(comment_id,user_id,reply_to_reply_id,request_key,content)
 VALUES($1,$2,$3,$4,$5) RETURNING id::text`, id, user.ID, target, body.RequestKey, content).Scan(&replyID)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO reply_moderation_jobs(reply_id) VALUES($1)`, replyID); err != nil {
		discussionError(w, r, err)
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		discussionError(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]any{"data": map[string]any{"id": replyID, "status": "pending", "replayed": false}})
}

func (a *App) replyDelete(w http.ResponseWriter, r *http.Request) {
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	tag, err := a.DB.Exec(r.Context(), `UPDATE comment_replies SET status='DELETED' WHERE id=$1 AND user_id=$2 AND status<>'DELETED'`, id, user.ID)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, r, 404, "REPLY_NOT_FOUND", "回复不存在或不可操作")
		return
	}
	writeData(w, map[string]bool{"deleted": true})
}

func (a *App) replyReport(w http.ResponseWriter, r *http.Request) {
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
			writeError(w, r, 400, "BAD_REQUEST", "补充说明不能超过 300 个字符")
			return
		}
		description = s
	}
	user, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	rows, err := discussionRows(r.Context(), a.DB, a.discussionReplyQuery()+` WHERE r.id=$1 AND r.status='PUBLISHED' AND r.deleted_at IS NULL AND `+discussionPublicRoot, id)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(rows) == 0 {
		writeError(w, r, 404, "REPLY_UNAVAILABLE", "这条回复当前无法举报")
		return
	}
	if discussionString(rows[0]["user_id"]) == user.ID {
		writeError(w, r, 403, "CANNOT_REPORT_OWN_REPLY", "不能举报自己的回复")
		return
	}
	tag, err := a.DB.Exec(r.Context(), `INSERT INTO reply_reports(reply_id,reporter_user_id,reason,description) VALUES($1,$2,$3,$4)
 ON CONFLICT(reply_id,reporter_user_id) DO NOTHING`, id, user.ID, body.Reason, description)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	created := tag.RowsAffected() > 0
	writeData(w, map[string]bool{"created": created, "alreadyReported": !created})
}

func (a *App) replyUnread(w http.ResponseWriter, r *http.Request) {
	user, err := a.sessionUser(r)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if user == nil {
		writeData(w, map[string]int{"count": 0})
		return
	}
	var count int
	err = a.DB.QueryRow(r.Context(), `SELECT count(*)::int FROM reply_notifications n JOIN comment_replies r ON r.id=n.reply_id
 JOIN comments c ON c.id=r.comment_id WHERE n.recipient_user_id=$1 AND n.read_at IS NULL
 AND r.status='PUBLISHED' AND r.deleted_at IS NULL AND `+discussionPublicRoot, user.ID).Scan(&count)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	writeData(w, map[string]int{"count": count})
}

func (a *App) replyNotifications(w http.ResponseWriter, r *http.Request) {
	limit, ok := a.replyPage(w, r)
	if !ok {
		return
	}
	user, ok := a.replyReadUser(w, r)
	if !ok {
		return
	}
	position, err := discussionReadCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, r, 400, "INVALID_CURSOR", "分页参数无效")
		return
	}
	when, cursorID := discussionCursorArgs(position)
	joins := legacyDiscussionLocation
	if a.isProd0026() {
		joins = productionDiscussionLocation
	}
	rows, err := discussionRows(r.Context(), a.DB, `SELECT n.*,r.content,u.nickname,r.comment_id,d.name AS dish_name,s.name AS stall_name
 FROM reply_notifications n JOIN comment_replies r ON r.id=n.reply_id JOIN comments c ON c.id=r.comment_id
 JOIN users u ON u.id=r.user_id `+joins+`
 WHERE n.recipient_user_id=$1 AND r.status='PUBLISHED' AND r.deleted_at IS NULL AND `+discussionPublicRoot+`
 AND ($2::timestamptz IS NULL OR (n.created_at,n.id)<($2::timestamptz,$3::uuid))
 ORDER BY n.created_at DESC,n.id DESC LIMIT $4`, user.ID, when, cursorID, limit+1)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	result := map[string]any{}
	if len(rows) > limit {
		result["nextCursor"] = discussionEncodeCursor(rows[limit-1])
		rows = rows[:limit]
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		author := discussionString(row["nickname"])
		if author == "" {
			author = "微信用户"
		}
		items = append(items, map[string]any{"id": row["id"], "replyId": row["reply_id"], "commentId": row["comment_id"], "content": row["content"],
			"authorLabel": author, "dishName": row["dish_name"], "stallName": row["stall_name"], "unread": row["read_at"] == nil, "createdAt": discussionMillis(row["created_at"])})
	}
	result["items"] = items
	writeData(w, result)
}

func (a *App) replyReadNotification(w http.ResponseWriter, r *http.Request) {
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	user, ok := a.replyReadUser(w, r)
	if !ok {
		return
	}
	tag, err := a.DB.Exec(r.Context(), `UPDATE reply_notifications SET read_at=COALESCE(read_at,NOW()) WHERE id=$1 AND recipient_user_id=$2`, id, user.ID)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, r, 404, "NOTIFICATION_NOT_FOUND", "通知不存在")
		return
	}
	writeData(w, map[string]bool{"read": true})
}

func (a *App) replyReadAll(w http.ResponseWriter, r *http.Request) {
	user, ok := a.replyReadUser(w, r)
	if !ok {
		return
	}
	if _, err := a.DB.Exec(r.Context(), `UPDATE reply_notifications SET read_at=NOW() WHERE recipient_user_id=$1 AND read_at IS NULL`, user.ID); err != nil {
		discussionError(w, r, err)
		return
	}
	writeData(w, map[string]bool{"read": true})
}

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

type discussionLikeTarget struct {
	table, column, visibleSQL string
}

var commentLikeTarget = discussionLikeTarget{"comment_likes", "comment_id",
	`SELECT c.id::text FROM comments c WHERE c.id=$1 AND ` + discussionPublicRoot + ` FOR SHARE OF c`}
var replyLikeTarget = discussionLikeTarget{"reply_likes", "reply_id",
	`SELECT r.id::text FROM comment_replies r JOIN comments c ON c.id=r.comment_id
	WHERE r.id=$1 AND r.status='PUBLISHED' AND r.deleted_at IS NULL AND ` + discussionPublicRoot + ` FOR SHARE OF c,r`}

func attachDiscussionLikes(ctx context.Context, db discussionQuerier, rows []map[string]any, target discussionLikeTarget, userID string) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, discussionString(row["id"]))
	}
	counts, err := discussionRows(ctx, db, `SELECT `+target.column+` AS target_id,count(*)::int AS like_count,
	bool_or(user_id=NULLIF($2,'')::uuid) AS liked_by_me FROM `+target.table+`
	WHERE `+target.column+`=ANY($1::uuid[]) GROUP BY `+target.column, ids, userID)
	if err != nil {
		return err
	}
	byID := make(map[string]map[string]any, len(counts))
	for _, count := range counts {
		byID[discussionString(count["target_id"])] = count
	}
	for _, row := range rows {
		count := byID[discussionString(row["id"])]
		row["like_count"] = discussionNumber(count["like_count"])
		row["liked_by_me"] = count["liked_by_me"] == true
	}
	return nil
}

func (a *App) registerEngagement(mux *http.ServeMux) {
	for _, method := range []string{"PUT", "DELETE"} {
		mux.HandleFunc(method+" /api/v1/comments/{id}/like", a.discussionLike(commentLikeTarget))
		mux.HandleFunc(method+" /api/v1/replies/{id}/like", a.discussionLike(replyLikeTarget))
	}
	mux.HandleFunc("POST /api/v1/comments/reads", a.discussionReadReceipts)
	mux.HandleFunc("GET /api/v1/comments/{id}/reply-groups/{groupId}", a.replyBranch)
}

func (a *App) engagementUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	user, err := a.sessionUser(r)
	if err != nil {
		panic(err)
	}
	if user == nil {
		writeEngagementError(w, 401, "AUTH_REQUIRED", "请先登录")
		return nil, false
	}
	if user.Status != "ACTIVE" {
		writeEngagementError(w, 403, "USER_FORBIDDEN", "当前账号不能参与讨论")
		return nil, false
	}
	return user, true
}

func writeEngagementError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

func lockDiscussionActor(ctx context.Context, tx pgx.Tx, userID string) bool {
	var id string
	err := tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 AND status='ACTIVE' FOR UPDATE", userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		panic(err)
	}
	return true
}

func (a *App) discussionLike(target discussionLikeTarget) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		id, ok := discussionID(w, r)
		if !ok {
			return
		}
		user, ok := a.engagementUser(w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		tx, err := a.DB.Begin(ctx)
		if err != nil {
			panic(err)
		}
		defer tx.Rollback(ctx)
		if !lockDiscussionActor(ctx, tx, user.ID) {
			writeEngagementError(w, 403, "USER_FORBIDDEN", "当前账号不能参与讨论")
			return
		}
		var lockedID string
		err = tx.QueryRow(ctx, target.visibleSQL, id).Scan(&lockedID)
		if errors.Is(err, pgx.ErrNoRows) {
			writeEngagementError(w, 404, "CONTENT_UNAVAILABLE", "这条内容已不可见")
			return
		}
		if err != nil {
			panic(err)
		}
		liked := r.Method == http.MethodPut
		if liked {
			_, err = tx.Exec(ctx, "INSERT INTO "+target.table+"("+target.column+",user_id) VALUES($1,$2) ON CONFLICT DO NOTHING", id, user.ID)
		} else {
			_, err = tx.Exec(ctx, "DELETE FROM "+target.table+" WHERE "+target.column+"=$1 AND user_id=$2", id, user.ID)
		}
		if err != nil {
			panic(err)
		}
		var count int
		if err = tx.QueryRow(ctx, "SELECT count(*)::int FROM "+target.table+" WHERE "+target.column+"=$1", id).Scan(&count); err != nil {
			panic(err)
		}
		if err = tx.Commit(ctx); err != nil {
			panic(err)
		}
		writeData(w, map[string]any{"likeCount": count, "likedByMe": liked})
	}
}

func (a *App) discussionReadReceipts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	var body struct {
		CommentIDs []string `json:"commentIds"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if len(body.CommentIDs) < 1 || len(body.CommentIDs) > 30 {
		writeError(w, r, 400, "BAD_REQUEST", "评论 ID 数量无效")
		return
	}
	for _, id := range body.CommentIDs {
		if !validUUID(id) {
			writeError(w, r, 400, "BAD_REQUEST", "无效的 ID")
			return
		}
	}
	user, ok := a.engagementUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		panic(err)
	}
	defer tx.Rollback(ctx)
	if !lockDiscussionActor(ctx, tx, user.ID) {
		writeEngagementError(w, 403, "USER_FORBIDDEN", "当前账号不可操作")
		return
	}
	_, err = tx.Exec(ctx, `INSERT INTO comment_reads(comment_id,viewer_id)
	SELECT c.id,$2 FROM comments c WHERE c.id=ANY($1::uuid[]) AND c.user_id<>$2 AND `+discussionPublicRoot+`
	AND NOT EXISTS (SELECT 1 FROM comment_reads seen WHERE seen.comment_id=c.id AND seen.viewer_id=$2
	AND seen.read_day=(now() AT TIME ZONE 'Asia/Shanghai')::date)
	ORDER BY c.id LIMIT (SELECT greatest(0,1000-count(*)) FROM comment_reads
	WHERE viewer_id=$2 AND read_day=(now() AT TIME ZONE 'Asia/Shanghai')::date)
	ON CONFLICT DO NOTHING`, body.CommentIDs, user.ID)
	if err != nil {
		panic(err)
	}
	if err = tx.Commit(ctx); err != nil {
		panic(err)
	}
	writeData(w, map[string]bool{"accepted": true})
}

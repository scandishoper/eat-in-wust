package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type prodCommentBody struct {
	Content          discussionOptionalText `json:"content"`
	MediaIDs         discussionMediaIDs     `json:"mediaIds"`
	RequestKey       discussionOptionalText `json:"requestKey"`
	PublishToProfile json.RawMessage        `json:"publishToProfile"`
	MealRecordID     discussionOptionalText `json:"mealRecordId"`
	MealMediaIDs     discussionMediaIDs     `json:"mealMediaIds"`
}

func (a *App) commentCreate0026(w http.ResponseWriter, r *http.Request) {
	communityCache(w)
	var body prodCommentBody
	if !decodeBody(w, r, &body) {
		return
	}
	if !body.Content.Present || !validCommentMedia(body.MediaIDs) || !validCommentMedia(body.MealMediaIDs) ||
		len(body.PublishToProfile) > 0 && string(body.PublishToProfile) != "true" && string(body.PublishToProfile) != "false" ||
		body.RequestKey.Present && !validUUID(body.RequestKey.Value) ||
		body.MealRecordID.Present && !validUUID(body.MealRecordID.Value) {
		writeError(w, r, 400, "BAD_REQUEST", "评论内容格式无效")
		return
	}
	body.Content.Value = strings.TrimFunc(body.Content.Value, catalogSearchTrimSpace)
	if utf8.RuneCountInString(body.Content.Value) > 500 {
		writeError(w, r, 400, "INVALID_COMMENT", "评论内容不能超过 500 个字符")
		return
	}
	if len(body.MealMediaIDs) > 0 && !body.MealRecordID.Present || len(body.MealMediaIDs)+len(body.MediaIDs) > 3 {
		writeError(w, r, 400, "INVALID_MEAL_MEDIA", "饭图来源或数量无效")
		return
	}
	if body.Content.Value == "" && len(body.MealMediaIDs)+len(body.MediaIDs) == 0 {
		writeError(w, r, 400, "INVALID_COMMENT", "评论至少需要文字或一张图片")
		return
	}
	externalID := strings.TrimFunc(r.PathValue("id"), catalogSearchTrimSpace)
	if externalID == "" || utf16Len(externalID) > 160 {
		writeError(w, r, 400, "BAD_REQUEST", "无效的菜品 ID")
		return
	}
	user, ok := a.prodCommentUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	dishes, err := discussionRows(ctx, a.DB, `SELECT d.id,d.external_id,s.external_id AS stall_external_id
 FROM dishes d JOIN stalls s ON s.id=d.stall_id WHERE d.external_id=$1`, externalID)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(dishes) == 0 {
		writeError(w, r, 404, "DISH_NOT_FOUND", "菜品不存在")
		return
	}
	dish := dishes[0]
	rating, err := commentRating(ctx, a.DB, user.ID, dish["id"])
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if !uniqueMealMedia(body.MediaIDs) {
		writeError(w, r, 400, "DUPLICATE_MEDIA", "图片不能重复添加")
		return
	}
	row, replay, err := a.persistComment0026(ctx, user.ID, dish["id"], rating, body)
	if err != nil {
		writeDiscussionFailure(w, r, err)
		return
	}
	row["dish_external_id"] = dish["external_id"]
	row["stall_external_id"] = dish["stall_external_id"]
	row["nickname"] = user.Nickname
	row["is_mine"] = true
	// The production create response does not attach public profile or media metadata.
	row["public_profile_id"] = nil
	if rating != nil {
		row["author_experience"] = rating["experience"]
	}
	status := http.StatusCreated
	if replay {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"data": commentMap(row)})
}

func (a *App) prodCommentUser(w http.ResponseWriter, r *http.Request) (*User, bool) {
	if !a.authConfigured() {
		writeError(w, r, 503, "AUTH_NOT_CONFIGURED", "微信登录暂未配置")
		return nil, false
	}
	if bearerToken(r) == "" {
		writeError(w, r, 401, "AUTH_REQUIRED", "请先登录后再操作评论")
		return nil, false
	}
	user, err := a.sessionUser(r)
	if err != nil {
		discussionError(w, r, err)
		return nil, false
	}
	if user == nil {
		writeError(w, r, 401, "AUTH_REQUIRED", "登录状态已失效")
		return nil, false
	}
	if user.Status != "ACTIVE" {
		writeError(w, r, 403, "USER_FORBIDDEN", "当前账号暂时不能发表评论或举报")
		return nil, false
	}
	return user, true
}

func commentConflict(code string) error {
	message := "饭迹或图片不可使用，请刷新后重试"
	if code == "RATING_REQUIRED" {
		message = "请先完成评分，再发表评价"
	}
	return &discussionWriteProblem{409, code, message}
}

func (a *App) persistComment0026(ctx context.Context, owner string, dishID any, rating map[string]any, body prodCommentBody) (map[string]any, bool, error) {
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	var createdKeys []string
	commitAttempted := false
	defer a.finishCommentTx(ctx, tx, &createdKeys, &commitAttempted)
	requestKey, mealID := body.RequestKey.Value, body.MealRecordID.Value
	if requestKey != "" {
		_, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "comment:"+owner+":"+requestKey)
		if err != nil {
			return nil, false, err
		}
	}
	// Profile creation and meal linking lock the owner before taking meal or media locks.
	var active string
	err = tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 AND status='ACTIVE' FOR NO KEY UPDATE", owner).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, &discussionWriteProblem{403, "USER_FORBIDDEN", "当前账号暂时不能发表评论或举报"}
	}
	if err != nil {
		return nil, false, err
	}
	row, err := existingComment0026(ctx, tx, owner, dishID, requestKey, mealID)
	if err != nil {
		return nil, false, err
	}
	replay := row != nil
	if !replay {
		row, err = a.insertComment0026(ctx, tx, owner, dishID, rating, body, &createdKeys)
		if err != nil {
			return nil, false, err
		}
	}
	if requestKey != "" {
		result, err := tx.Exec(ctx, `INSERT INTO comment_create_requests(user_id,request_key,comment_id)
 VALUES($1,$2,$3) ON CONFLICT(user_id,request_key) DO NOTHING`, owner, requestKey, row["id"])
		if err != nil {
			return nil, false, err
		}
		if result.RowsAffected() == 0 {
			if err := tx.Rollback(context.WithoutCancel(ctx)); err != nil {
				return nil, false, err
			}
			row, err := commentByRequestKey(ctx, a.DB, owner, dishID, requestKey)
			if err == nil && row == nil {
				err = errors.New("conflicting comment request mapping is missing")
			}
			return row, true, err
		}
	}
	return row, replay, commitCommentTx(ctx, tx, &commitAttempted)
}

const commentCreatedColumns = "id,content,rating_snapshot,status,created_at,updated_at"

func existingComment0026(ctx context.Context, tx pgx.Tx, owner string, dishID any, requestKey, mealID string) (map[string]any, error) {
	if requestKey != "" {
		row, err := commentByRequestKey(ctx, tx, owner, dishID, requestKey)
		if row != nil || err != nil {
			return row, err
		}
	}
	if mealID == "" {
		return nil, nil
	}
	meal, err := commentMeal(ctx, tx, mealID, owner)
	if err != nil {
		return nil, err
	}
	if meal == nil || meal["dish_id"] != dishID {
		return nil, commentConflict("MEAL_NOT_ATTACHABLE")
	}
	if meal["linked_comment_id"] == nil {
		return nil, nil
	}
	rows, err := discussionRows(ctx, tx, "SELECT "+commentCreatedColumns+
		" FROM comments WHERE id=$1 AND user_id=$2 AND dish_id=$3 AND community_kind='REVIEW'", meal["linked_comment_id"], owner, dishID)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, commentConflict("MEAL_NOT_ATTACHABLE")
	}
	return rows[0], nil
}

func (a *App) insertComment0026(ctx context.Context, tx pgx.Tx, owner string, dishID any, rating map[string]any, body prodCommentBody, createdKeys *[]string) (map[string]any, error) {
	if rating == nil || discussionNumber(rating["score"]) == 0 {
		return nil, commentConflict("RATING_REQUIRED")
	}
	ok, err := commentAttachableMedia(ctx, tx, owner, body.MediaIDs)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, commentConflict("MEDIA_NOT_ATTACHABLE")
	}
	mealID := body.MealRecordID.Value
	copied, err := a.copyMealCommentPhotos(ctx, tx, mealID, owner, body.MealMediaIDs, createdKeys)
	if err != nil {
		var problem *mealOperationError
		if errors.As(err, &problem) {
			return nil, commentConflict(problem.code)
		}
		return nil, err
	}
	publish := string(body.PublishToProfile) == "true"
	var id, content, status string
	var score float64
	var createdAt, updatedAt time.Time
	err = tx.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,content,rating_snapshot,profile_visible)
 VALUES($1,$2,$3,$4,$5) RETURNING id::text,content,rating_snapshot::float8,status::text,created_at,updated_at`,
		owner, dishID, body.Content.Value, rating["score"], publish).Scan(&id, &content, &score, &status, &createdAt, &updatedAt)
	if err != nil {
		return nil, err
	}
	if err = insertCommentRelations(ctx, tx, id, mealID, append(body.MediaIDs, copied...)); err != nil {
		if commentUniqueFailure(err) {
			return nil, commentConflict("MEDIA_NOT_ATTACHABLE")
		}
		return nil, err
	}
	if publish {
		if err = openCommunityProfile(ctx, tx, owner); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"id": id, "content": content, "rating_snapshot": score, "status": status,
		"created_at": createdAt, "updated_at": updatedAt,
	}, nil
}

func commentByRequestKey(ctx context.Context, db discussionQuerier, owner string, dishID any, requestKey string) (map[string]any, error) {
	rows, err := discussionRows(ctx, db, `SELECT c.* FROM comment_create_requests r
 JOIN comments c ON c.id=r.comment_id WHERE r.user_id=$1 AND r.request_key=$2`, owner, requestKey)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		if rows[0]["dish_id"] != dishID {
			return nil, commentConflict("REQUEST_KEY_CONFLICT")
		}
		return rows[0], nil
	}
	return nil, nil
}

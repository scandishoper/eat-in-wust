package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type communityPostBody struct {
	Kind             string                 `json:"kind"`
	Content          discussionOptionalText `json:"content"`
	FoodName         discussionOptionalText `json:"foodName"`
	DishID           discussionOptionalText `json:"dishId"`
	StallID          discussionOptionalText `json:"stallId"`
	MediaIDs         discussionMediaIDs     `json:"mediaIds"`
	MealRecordID     discussionOptionalText `json:"mealRecordId"`
	MealMediaIDs     discussionMediaIDs     `json:"mealMediaIds"`
	RequestKey       string                 `json:"requestKey"`
	PublishToProfile bool                   `json:"publishToProfile"`
}

func validCommentMedia(ids []string) bool {
	if len(ids) > 3 {
		return false
	}
	for _, id := range ids {
		if !validUUID(id) {
			return false
		}
	}
	return true
}

func (b *communityPostBody) normalize() bool {
	b.Content.Value = strings.TrimFunc(b.Content.Value, catalogSearchTrimSpace)
	b.FoodName.Value = strings.TrimFunc(b.FoodName.Value, catalogSearchTrimSpace)
	b.DishID.Value = strings.TrimFunc(b.DishID.Value, catalogSearchTrimSpace)
	b.StallID.Value = strings.TrimFunc(b.StallID.Value, catalogSearchTrimSpace)
	n := len(b.MediaIDs) + len(b.MealMediaIDs)
	return communityKind(b.Kind) && b.Content.Present && utf8.RuneCountInString(b.Content.Value) <= 500 &&
		utf8.RuneCountInString(b.FoodName.Value) <= 100 &&
		(!b.DishID.Present || b.DishID.Value != "" && utf16Len(b.DishID.Value) <= 160) &&
		(!b.StallID.Present || b.StallID.Value != "" && utf16Len(b.StallID.Value) <= 160) &&
		(!b.MealRecordID.Present || validUUID(b.MealRecordID.Value)) &&
		(b.Kind != "REVIEW" || b.DishID.Present) &&
		(b.Kind != "QUESTION" || b.Content.Value != "" && !b.MealRecordID.Present) &&
		(n > 0 || b.Content.Value != "") && (len(b.MealMediaIDs) == 0 || b.MealRecordID.Present) &&
		n <= 3 && validCommentMedia(b.MediaIDs) && validCommentMedia(b.MealMediaIDs) &&
		uniqueMealMedia(append(append([]string{}, b.MediaIDs...), b.MealMediaIDs...)) &&
		validUUID(b.RequestKey) && b.PublishToProfile
}

// The declaration order is the production schema order used by JSON.stringify.
func (b communityPostBody) requestHash() string {
	optional := func(v discussionOptionalText) *string {
		if v.Present {
			return &v.Value
		}
		return nil
	}
	canonical := struct {
		Kind             string   `json:"kind"`
		Content          string   `json:"content"`
		FoodName         *string  `json:"foodName,omitempty"`
		DishID           *string  `json:"dishId,omitempty"`
		StallID          *string  `json:"stallId,omitempty"`
		MediaIDs         []string `json:"mediaIds"`
		MealRecordID     *string  `json:"mealRecordId,omitempty"`
		MealMediaIDs     []string `json:"mealMediaIds"`
		RequestKey       string   `json:"requestKey"`
		PublishToProfile bool     `json:"publishToProfile"`
	}{b.Kind, b.Content.Value, optional(b.FoodName), optional(b.DishID), optional(b.StallID),
		append([]string{}, b.MediaIDs...), optional(b.MealRecordID), append([]string{}, b.MealMediaIDs...), b.RequestKey, b.PublishToProfile}
	return hashJSJSON(canonical)
}

func hashJSJSON(value any) string {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		panic(err)
	}
	// Go escapes the Unicode line/paragraph separators even with HTML escaping disabled.
	serialized := bytes.TrimSuffix(encoded.Bytes(), []byte("\n"))
	var output bytes.Buffer
	for len(serialized) > 0 {
		switch {
		case bytes.HasPrefix(serialized, []byte(`\u2028`)):
			output.WriteRune('\u2028')
			serialized = serialized[6:]
		case bytes.HasPrefix(serialized, []byte(`\u2029`)):
			output.WriteRune('\u2029')
			serialized = serialized[6:]
		default:
			n := 1
			if serialized[0] == '\\' {
				n = 2
			}
			output.Write(serialized[:n])
			serialized = serialized[n:]
		}
	}
	hash := sha256.Sum256(output.Bytes())
	return hex.EncodeToString(hash[:])
}

type discussionWriteProblem struct {
	status  int
	code    string
	message string
}

func (p *discussionWriteProblem) Error() string { return p.message }

func communityWriteProblem(status int, message string) error {
	return &discussionWriteProblem{status, "BAD_REQUEST", message}
}

func writeDiscussionFailure(w http.ResponseWriter, r *http.Request, err error) {
	var p *discussionWriteProblem
	if errors.As(err, &p) {
		writeError(w, r, p.status, p.code, p.message)
		return
	}
	discussionError(w, r, err)
}

func (a *App) createCommunityPost(w http.ResponseWriter, r *http.Request) {
	communityCache(w)
	var body communityPostBody
	if !decodeBody(w, r, &body) {
		return
	}
	if !body.normalize() {
		communityProblem(w, r, 400, "发布内容格式无效")
		return
	}
	owner, ok := a.communityUser(w, r, true)
	if !ok {
		return
	}
	id, replay, err := a.persistCommunityPost(r.Context(), owner, body)
	if err != nil {
		writeDiscussionFailure(w, r, err)
		return
	}
	var status string
	if err = a.DB.QueryRow(r.Context(), "SELECT status::text FROM comments WHERE id=$1", id).Scan(&status); err != nil {
		discussionError(w, r, err)
		return
	}
	code := http.StatusCreated
	if replay {
		code = http.StatusOK
	}
	writeJSON(w, code, map[string]any{"data": map[string]any{"id": id, "status": status, "replayed": replay}})
}

func (a *App) persistCommunityPost(ctx context.Context, owner string, body communityPostBody) (string, bool, error) {
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	var createdKeys []string
	commitAttempted := false
	defer a.finishCommentTx(ctx, tx, &createdKeys, &commitAttempted)
	var active string
	// Serialize writers without blocking foreign-key checks by media uploads.
	err = tx.QueryRow(ctx, "SELECT id::text FROM users WHERE id=$1 AND status='ACTIVE' FOR NO KEY UPDATE", owner).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, communityWriteProblem(403, "当前账号不能操作")
	}
	if err != nil {
		return "", false, err
	}
	requestHash := body.requestHash()
	var priorHash, id string
	err = tx.QueryRow(ctx, "SELECT request_hash,comment_id::text FROM community_create_requests WHERE user_id=$1 AND request_key=$2", owner, body.RequestKey).Scan(&priorHash, &id)
	if err == nil {
		if priorHash != requestHash {
			return "", false, communityWriteProblem(409, "请求已使用，请重新提交")
		}
		return id, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, err
	}
	var count int
	var recent bool
	err = tx.QueryRow(ctx, `SELECT count(*)::int,COALESCE(bool_or(created_at>now()-interval '10 seconds'),false)
 FROM comments WHERE user_id=$1 AND created_at>now()-interval '1 hour'`, owner).Scan(&count, &recent)
	if err != nil {
		return "", false, err
	}
	if count >= 30 || recent {
		return "", false, communityWriteProblem(429, "发布太频繁，请稍后再试")
	}
	dish, stall, err := communitySource(ctx, tx, body)
	if err != nil {
		return "", false, err
	}
	mealID := body.MealRecordID.Value
	if mealID != "" {
		meal, err := commentMeal(ctx, tx, mealID, owner)
		if err != nil {
			return "", false, err
		}
		if meal == nil || meal["linked_comment_id"] != nil || meal["dish_id"] != dish || stall != nil && meal["stall_id"] != stall {
			return "", false, communityWriteProblem(409, "饭迹已分享或与所选菜品不符")
		}
	}
	var ratedDish, relatedDish, relatedStall, score any
	if body.Kind == "REVIEW" {
		ratings, err := commentRating(ctx, tx, owner, dish)
		if err != nil {
			return "", false, err
		}
		if ratings == nil || discussionNumber(ratings["score"]) == 0 {
			return "", false, communityWriteProblem(409, "请先给这道菜评分，再发布评价")
		}
		ratedDish, score = dish, ratings["score"]
	} else {
		relatedDish, relatedStall = dish, stall
	}
	ok, err := commentAttachableMedia(ctx, tx, owner, body.MediaIDs)
	if err != nil {
		return "", false, err
	}
	if !ok {
		return "", false, communityWriteProblem(409, "图片不可使用，请重新选择")
	}
	copied, err := a.copyMealCommentPhotos(ctx, tx, mealID, owner, body.MealMediaIDs, &createdKeys)
	if err != nil {
		var mealErr *mealOperationError
		if errors.As(err, &mealErr) {
			status := mealErr.status
			if status == 0 {
				status = 409
			}
			if status >= 500 {
				return "", false, err
			}
			return "", false, communityWriteProblem(status, "私人图片暂不可用，请重试")
		}
		return "", false, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,rating_snapshot,content,community_kind,related_dish_id,related_stall_id,food_name,profile_visible)
 VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),true) RETURNING id::text`, owner, ratedDish, score, body.Content.Value, body.Kind,
		relatedDish, relatedStall, body.FoodName.Value).Scan(&id)
	if err != nil {
		return "", false, err
	}
	if err = insertCommentRelations(ctx, tx, id, mealID, append(body.MediaIDs, copied...)); err != nil {
		if commentUniqueFailure(err) {
			return "", false, communityWriteProblem(409, "图片不可使用，请重新选择")
		}
		return "", false, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO community_create_requests(user_id,request_key,request_hash,comment_id) VALUES($1,$2,$3,$4)", owner, body.RequestKey, requestHash, id); err != nil {
		return "", false, err
	}
	if err = openCommunityProfile(ctx, tx, owner); err != nil {
		return "", false, err
	}
	return id, false, commitCommentTx(ctx, tx, &commitAttempted)
}

func communitySource(ctx context.Context, tx pgx.Tx, body communityPostBody) (dish, stall any, err error) {
	var dishStall any
	if body.DishID.Present {
		row, err := discussionRows(ctx, tx, "SELECT id,stall_id FROM dishes WHERE external_id=$1", body.DishID.Value)
		if err != nil {
			return nil, nil, err
		}
		if len(row) > 0 {
			dish, dishStall = row[0]["id"], row[0]["stall_id"]
		}
	}
	if body.StallID.Present {
		row, err := discussionRows(ctx, tx, "SELECT id FROM stalls WHERE external_id=$1", body.StallID.Value)
		if err != nil {
			return nil, nil, err
		}
		if len(row) > 0 {
			stall = row[0]["id"]
		}
	}
	if body.DishID.Present && dish == nil || body.StallID.Present && stall == nil || dish != nil && stall != nil && dishStall != stall {
		return nil, nil, communityWriteProblem(400, "菜品或窗口不匹配")
	}
	return dish, stall, nil
}

func commentRating(ctx context.Context, db discussionQuerier, owner string, dish any) (map[string]any, error) {
	rows, err := discussionRows(ctx, db, "SELECT r.score,u.experience FROM ratings r JOIN users u ON u.id=r.user_id WHERE r.user_id=$1 AND r.dish_id=$2", owner, dish)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func commentMeal(ctx context.Context, tx pgx.Tx, id, owner string) (map[string]any, error) {
	rows, err := discussionRows(ctx, tx, "SELECT dish_id,stall_id,linked_comment_id FROM meal_records WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL FOR UPDATE", id, owner)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

func commentAttachableMedia(ctx context.Context, tx pgx.Tx, owner string, ids []string) (bool, error) {
	if len(ids) == 0 {
		return true, nil
	}
	locked, err := discussionRows(ctx, tx, `SELECT id FROM media_assets WHERE id=ANY($1::uuid[]) AND owner_user_id=$2
 AND purpose='COMMENT' AND status='PENDING_REVIEW' AND deleted_at IS NULL ORDER BY id FOR UPDATE`, ids, owner)
	if err != nil || len(locked) != len(ids) {
		return false, err
	}
	var used bool
	err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM comment_media WHERE media_id=ANY($1::uuid[]))", ids).Scan(&used)
	return !used, err
}

func insertCommentRelations(ctx context.Context, tx pgx.Tx, id, mealID string, mediaIDs []string) error {
	for order, mediaID := range mediaIDs {
		if _, err := tx.Exec(ctx, "INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,$3)", id, mediaID, order); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "INSERT INTO comment_moderation_jobs(comment_id) VALUES($1)", id); err != nil {
		return err
	}
	if mealID != "" {
		_, err := tx.Exec(ctx, "UPDATE meal_records SET linked_comment_id=$1,updated_at=now() WHERE id=$2", id, mealID)
		return err
	}
	return nil
}

func openCommunityProfile(ctx context.Context, tx pgx.Tx, owner string) error {
	_, err := tx.Exec(ctx, "UPDATE users SET profile_opened_at=COALESCE(profile_opened_at,now()) WHERE id=$1", owner)
	return err
}

func commentUniqueFailure(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func (a *App) finishCommentTx(ctx context.Context, tx pgx.Tx, createdKeys *[]string, commitAttempted *bool) {
	_ = tx.Rollback(context.WithoutCancel(ctx))
	// A failed commit can have succeeded on the server. Keep files in that case.
	if !*commitAttempted {
		a.cleanupMealMedia(*createdKeys)
	}
}

func commitCommentTx(ctx context.Context, tx pgx.Tx, commitAttempted *bool) error {
	*commitAttempted = true
	err := tx.Commit(ctx)
	var serverError *pgconn.PgError
	if errors.Is(err, pgx.ErrTxCommitRollback) || errors.As(err, &serverError) && serverError.SeverityUnlocalized == "ERROR" {
		*commitAttempted = false
	}
	return err
}

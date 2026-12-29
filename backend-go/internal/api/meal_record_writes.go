package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

type createMealBody struct {
	DishID       discussionOptionalText `json:"dishId"`
	StallID      discussionOptionalText `json:"stallId"`
	FoodName     discussionOptionalText `json:"foodName"`
	ShopName     discussionOptionalText `json:"shopName"`
	LocationText discussionOptionalText `json:"locationText"`
	RequestKey   string                 `json:"requestKey"`
	EatenAt      mealTimestamp          `json:"eatenAt"`
	MealPeriod   mealNullableText       `json:"mealPeriod"`
	Verdict      mealNullableText       `json:"verdict"`
	Note         mealNullableText       `json:"note"`
	MediaIDs     mealMediaIDs           `json:"mediaIds"`
}

func (a *App) mealCreate(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var body createMealBody
	if err := decodeMealBody(w, r, &body); err != nil {
		return err
	}
	sourceInput := mealSourceInput{body.DishID, body.StallID, body.FoodName, body.ShopName, body.LocationText}
	fields := mealFields{body.EatenAt, body.MealPeriod, body.Verdict, body.Note, body.MediaIDs}
	if !validUUID(body.RequestKey) || fields.validate() != nil || sourceInput.normalize() != nil {
		return errInvalidMeal
	}
	if body.DishID.Value == "" {
		if err := a.requireMealOpen(); err != nil {
			return err
		}
	}
	ctx := r.Context()
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	id, err := mealByRequest(ctx, tx, ownerID, body.RequestKey)
	if errors.Is(err, pgx.ErrNoRows) {
		if err := sourceInput.validateCombinations(); err != nil {
			return err
		}
		source, err := resolveMealSource(ctx, tx, sourceInput)
		if err != nil {
			return err
		}
		eatenAt := fields.EatenAt.Time
		if !fields.EatenAt.present {
			eatenAt = time.Now()
		}
		err = tx.QueryRow(ctx, `INSERT INTO meal_records(user_id,dish_id,eaten_at,meal_period,verdict,note,snapshot,request_key,source_kind,stall_id)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (user_id,request_key) DO NOTHING RETURNING id::text`,
			ownerID, source.dishID, eatenAt, fields.MealPeriod.value, fields.Verdict.value, fields.Note.value, source.snapshot,
			body.RequestKey, source.kind, source.stallID).Scan(&id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			id, err = mealByRequest(ctx, tx, ownerID, body.RequestKey)
		case err == nil:
			err = replaceMealPhotos(ctx, tx, id, ownerID, fields.MediaIDs)
			if err == nil {
				err = requireMealContent(ctx, tx, id)
			}
		}
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	return finishMealWrite(w, ctx, tx, id, ownerID, http.StatusCreated)
}

func mealByRequest(ctx context.Context, tx pgx.Tx, ownerID, requestKey string) (string, error) {
	var id string
	var deleted bool
	err := tx.QueryRow(ctx, `SELECT id::text,deleted_at IS NOT NULL FROM meal_records WHERE user_id=$1 AND request_key=$2 FOR UPDATE`,
		ownerID, requestKey).Scan(&id, &deleted)
	if deleted {
		return "", &mealOperationError{"MEAL_DELETED", 0}
	}
	return id, err
}

func finishMealWrite(w http.ResponseWriter, ctx context.Context, tx pgx.Tx, id, ownerID string, status int) error {
	item, err := loadMeal(ctx, tx, id, ownerID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	writeJSON(w, status, map[string]any{"data": item})
	return nil
}

func (a *App) mealFromComment(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var body struct {
		CommentID  string           `json:"commentId"`
		EatenAt    mealTimestamp    `json:"eatenAt"`
		Verdict    mealNullableText `json:"verdict"`
		RequestKey string           `json:"requestKey"`
	}
	if err := decodeMealBody(w, r, &body); err != nil {
		return err
	}
	if !validUUID(body.CommentID) || !validUUID(body.RequestKey) || !body.EatenAt.present ||
		!mealEnum(body.Verdict.value, "GOOD", "NORMAL", "BAD") {
		return errInvalidMeal
	}
	if err := a.requireMealOpen(); err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	var createdKeys []string
	commitAttempted := false
	defer func() {
		_ = tx.Rollback(context.Background())
		if !commitAttempted {
			a.cleanupMealMedia(createdKeys)
		}
	}()
	var dish, content string
	err = tx.QueryRow(ctx, `SELECT d.external_id,COALESCE(c.content,'') FROM comments c JOIN dishes d ON d.id=c.dish_id
		WHERE c.id=$1 AND c.user_id=$2 AND c.deleted_at IS NULL AND c.status IN ('PENDING_REVIEW','PUBLISHED') FOR UPDATE OF c`,
		body.CommentID, ownerID).Scan(&dish, &content)
	if errors.Is(err, pgx.ErrNoRows) {
		return &mealOperationError{"COMMENT_NOT_AVAILABLE", 404}
	}
	if err != nil {
		return err
	}
	var id string
	var deleted bool
	err = tx.QueryRow(ctx, `SELECT id::text,deleted_at IS NOT NULL FROM meal_records WHERE linked_comment_id=$1 AND user_id=$2 FOR UPDATE`,
		body.CommentID, ownerID).Scan(&id, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		source, err := resolveMealSource(ctx, tx, mealSourceInput{DishID: discussionOptionalText{Value: dish}})
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO meal_records(user_id,dish_id,stall_id,source_kind,eaten_at,verdict,note,snapshot,request_key,linked_comment_id)
			VALUES($1,$2,$3,'DISH',$4,$5,NULLIF($6,''),$7,$8,$9) RETURNING id::text`,
			ownerID, source.dishID, source.stallID, body.EatenAt.Time, body.Verdict.value, content, source.snapshot,
			body.RequestKey, body.CommentID).Scan(&id)
		if err != nil {
			return err
		}
		copies, err := a.copyCommentMealPhotos(ctx, tx, body.CommentID, ownerID, &createdKeys)
		if err != nil {
			return err
		}
		if err := replaceMealPhotos(ctx, tx, id, ownerID, copies); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if deleted {
		return &mealOperationError{"MEAL_DELETED", 0}
	}
	item, err := loadMeal(ctx, tx, id, ownerID)
	if err != nil {
		return err
	}
	commitAttempted = true
	if err := tx.Commit(ctx); err != nil {
		if errors.Is(err, pgx.ErrTxCommitRollback) {
			a.cleanupMealMedia(createdKeys)
		}
		return err
	}
	writeData(w, item)
	return nil
}

type updateMealBody struct {
	EatenAt    mealTimestamp    `json:"eatenAt"`
	MealPeriod mealNullableText `json:"mealPeriod"`
	Verdict    mealNullableText `json:"verdict"`
	Note       mealNullableText `json:"note"`
	MediaIDs   mealMediaIDs     `json:"mediaIds"`
	Source     jsonMealSource   `json:"source"`
}

type jsonMealSource struct {
	present bool
	value   mealSourceInput
}

func (s *jsonMealSource) UnmarshalJSON(raw []byte) error {
	s.present = true
	return decodeJSON(raw, &s.value)
}

func (a *App) mealUpdate(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var body updateMealBody
	if err := decodeMealBody(w, r, &body); err != nil {
		return err
	}
	fields := mealFields{body.EatenAt, body.MealPeriod, body.Verdict, body.Note, body.MediaIDs}
	if fields.validate() != nil || (body.Source.present && body.Source.value.validate() != nil) {
		return errInvalidMeal
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	var eatenAt time.Time
	var period, verdict, note, linkedComment *string
	err = tx.QueryRow(ctx, `SELECT eaten_at,meal_period,verdict,note,linked_comment_id::text
		FROM meal_records WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, ownerID).
		Scan(&eatenAt, &period, &verdict, &note, &linkedComment)
	if errors.Is(err, pgx.ErrNoRows) {
		return errMealNotFound
	}
	if err != nil {
		return err
	}
	if body.Source.present {
		if err := a.requireMealOpen(); err != nil {
			return err
		}
		if err := changeMealSource(ctx, tx, id, ownerID, linkedComment, body.Source.value); err != nil {
			return err
		}
	}
	if body.EatenAt.present {
		eatenAt = body.EatenAt.Time
	}
	_, err = tx.Exec(ctx, `UPDATE meal_records SET eaten_at=$3,meal_period=$4,verdict=$5,note=$6,updated_at=NOW()
		WHERE id=$1 AND user_id=$2`, id, ownerID, eatenAt, fields.MealPeriod.or(period), fields.Verdict.or(verdict), fields.Note.or(note))
	if err != nil {
		return err
	}
	if body.MediaIDs != nil {
		if err := replaceMealPhotos(ctx, tx, id, ownerID, body.MediaIDs); err != nil {
			return err
		}
	}
	if err := requireMealContent(ctx, tx, id); err != nil {
		return err
	}
	return finishMealWrite(w, ctx, tx, id, ownerID, http.StatusOK)
}

func (a *App) mealUpdateSource(w http.ResponseWriter, r *http.Request, ownerID string) error {
	var source mealSourceInput
	if err := decodeMealBody(w, r, &source); err != nil {
		return err
	}
	if err := source.validate(); err != nil {
		return err
	}
	if err := a.requireMealOpen(); err != nil {
		return err
	}
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	var linkedComment *string
	err = tx.QueryRow(ctx, `SELECT linked_comment_id::text FROM meal_records WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL FOR UPDATE`,
		id, ownerID).Scan(&linkedComment)
	if errors.Is(err, pgx.ErrNoRows) {
		return errMealNotFound
	}
	if err != nil {
		return err
	}
	if err := changeMealSource(ctx, tx, id, ownerID, linkedComment, source); err != nil {
		return err
	}
	if err := requireMealContent(ctx, tx, id); err != nil {
		return err
	}
	return finishMealWrite(w, ctx, tx, id, ownerID, http.StatusOK)
}

func changeMealSource(ctx context.Context, tx pgx.Tx, id, ownerID string, linkedComment *string, input mealSourceInput) error {
	if linkedComment != nil {
		return &mealOperationError{"LINKED_MEAL_SOURCE_LOCKED", 0}
	}
	source, err := resolveMealSource(ctx, tx, input)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE meal_records SET dish_id=$3,stall_id=$4,source_kind=$5,snapshot=$6,updated_at=NOW()
		WHERE id=$1 AND user_id=$2`, id, ownerID, source.dishID, source.stallID, source.kind, source.snapshot)
	return err
}

func (a *App) mealDelete(w http.ResponseWriter, r *http.Request, ownerID string) error {
	ctx, id := r.Context(), r.PathValue("id")
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	result, err := tx.Exec(ctx, `UPDATE meal_records SET deleted_at=COALESCE(deleted_at,NOW()),updated_at=NOW()
		WHERE id=$1 AND user_id=$2`, id, ownerID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return errMealNotFound
	}
	if err := replaceMealPhotos(ctx, tx, id, ownerID, nil); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	writeData(w, map[string]bool{"deleted": true})
	return nil
}

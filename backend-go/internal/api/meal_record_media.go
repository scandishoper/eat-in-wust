package api

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

func replaceMealPhotos(ctx context.Context, tx pgx.Tx, recordID, ownerID string, ids []string) error {
	if !uniqueMealMedia(ids) || len(ids) > 3 {
		return &mealOperationError{"INVALID_MEAL_MEDIA", 400}
	}
	// Lock both the old and new assets in a common order, including when
	// another meal is detaching one of the requested assets.
	if _, err := tx.Exec(ctx, `SELECT id FROM media_assets WHERE owner_user_id=$3 AND
		(id=ANY($1::uuid[]) OR id IN (SELECT media_id FROM meal_record_media WHERE meal_record_id=$2))
		ORDER BY id FOR UPDATE`, ids, recordID, ownerID); err != nil {
		return err
	}
	if len(ids) != 0 {
		// Check bindings in a fresh statement after acquiring the same asset
		// locks that protect availability. A waiting attachment must see the winner.
		found := 0
		err := tx.QueryRow(ctx, `SELECT count(*) FROM media_assets a WHERE a.id=ANY($1::uuid[]) AND a.owner_user_id=$2
			AND a.purpose='MEAL_RECORD' AND a.status='UPLOADED' AND a.deleted_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM meal_record_media l WHERE l.media_id=a.id AND l.meal_record_id<>$3)`,
			ids, ownerID, recordID).Scan(&found)
		if err != nil {
			return err
		}
		if found != len(ids) {
			return &mealOperationError{"MEAL_MEDIA_NOT_ATTACHABLE", 0}
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE media_assets SET updated_at=now()
		WHERE id IN (SELECT media_id FROM meal_record_media WHERE meal_record_id=$1)`, recordID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM meal_record_media WHERE meal_record_id=$1", recordID); err != nil {
		return err
	}
	for order, id := range ids {
		if _, err := tx.Exec(ctx, "INSERT INTO meal_record_media(meal_record_id,media_id,sort_order) VALUES($1,$2,$3)", recordID, id, order); err != nil {
			return err
		}
	}
	return nil
}

func uniqueMealMedia(ids []string) bool {
	for i, id := range ids {
		for _, previous := range ids[:i] {
			if id == previous {
				return false
			}
		}
	}
	return true
}

type mealMediaSource struct {
	id, owner, key, purpose, status    string
	thumbnail                          *string
	deleted                            bool
	size                               int
	width, height                      *int
	thumbSize, thumbWidth, thumbHeight *int
}

const mealMediaSourceSelect = `SELECT a.id::text,COALESCE(a.owner_user_id::text,''),a.object_key,a.purpose::text,a.status::text,
	a.thumbnail_object_key,a.deleted_at IS NOT NULL,a.size_bytes,a.width,a.height,a.thumbnail_size_bytes,a.thumbnail_width,a.thumbnail_height`

func queryMealMediaSources(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]mealMediaSource, error) {
	rows, err := tx.Query(ctx, mealMediaSourceSelect+query, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (mealMediaSource, error) {
		var source mealMediaSource
		err := row.Scan(&source.id, &source.owner, &source.key, &source.purpose, &source.status,
			&source.thumbnail, &source.deleted, &source.size, &source.width, &source.height,
			&source.thumbSize, &source.thumbWidth, &source.thumbHeight)
		return source, err
	})
}

// copyMealCommentPhotos requires the caller to hold the owner meal row lock.
func (a *App) copyMealCommentPhotos(ctx context.Context, tx pgx.Tx, mealID, ownerID string, ids []string, createdKeys *[]string) ([]string, error) {
	if len(ids) == 0 {
		return []string{}, nil
	}
	canonicalIDs := make([]string, len(ids))
	for i, id := range ids {
		canonicalIDs[i] = strings.ToLower(id)
	}
	ids = canonicalIDs
	if !uniqueMealMedia(ids) {
		return nil, &mealOperationError{"MEAL_MEDIA_NOT_ATTACHABLE", 0}
	}
	sources, err := queryMealMediaSources(ctx, tx, ` FROM meal_record_media l JOIN media_assets a ON a.id=l.media_id
		WHERE l.meal_record_id=$1 AND a.id=ANY($2::uuid[]) AND a.owner_user_id=$3 AND a.purpose='MEAL_RECORD'
		AND a.status='UPLOADED' AND a.deleted_at IS NULL FOR SHARE OF a`, mealID, ids, ownerID)
	if err != nil {
		return nil, err
	}
	if len(sources) != len(ids) {
		return nil, &mealOperationError{"MEAL_MEDIA_NOT_ATTACHABLE", 0}
	}
	byID := make(map[string]mealMediaSource, len(sources))
	for _, source := range sources {
		byID[source.id] = source
	}
	for i, id := range ids {
		sources[i] = byID[id]
	}
	return a.copyMealMedia(ctx, tx, sources, ownerID, "COMMENT", "PENDING_REVIEW", "comments/meal-promotions", createdKeys)
}

func (a *App) copyCommentMealPhotos(ctx context.Context, tx pgx.Tx, commentID, ownerID string, createdKeys *[]string) ([]string, error) {
	sources, err := queryMealMediaSources(ctx, tx, ` FROM comment_media l JOIN media_assets a ON a.id=l.media_id
		WHERE l.comment_id=$1 ORDER BY l.sort_order FOR SHARE OF a`, commentID)
	if err != nil {
		return nil, err
	}
	if len(sources) > 3 {
		return nil, &mealOperationError{"COMMENT_MEDIA_NOT_AVAILABLE", 0}
	}
	for _, source := range sources {
		if source.owner != ownerID || source.purpose != "COMMENT" || source.deleted ||
			(source.status != "PENDING_REVIEW" && source.status != "APPROVED") {
			return nil, &mealOperationError{"COMMENT_MEDIA_NOT_AVAILABLE", 0}
		}
	}
	return a.copyMealMedia(ctx, tx, sources, ownerID, "MEAL_RECORD", "UPLOADED", "meals/comment-copies", createdKeys)
}

func (a *App) copyMealMedia(ctx context.Context, tx pgx.Tx, sources []mealMediaSource, ownerID, purpose, status, directory string, createdKeys *[]string) ([]string, error) {
	ids := make([]string, 0, len(sources))
	if len(sources) == 0 {
		return ids, nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(782347982)"); err != nil {
		return nil, err
	}
	var used int64
	err := tx.QueryRow(ctx, `SELECT (SELECT COALESCE(SUM(size_bytes+COALESCE(thumbnail_size_bytes,0)),0)
		FROM media_assets WHERE deleted_at IS NULL AND status<>'ABANDONED') +
		(SELECT COALESCE(SUM(v.size_bytes),0) FROM media_asset_variants v JOIN media_assets a ON a.id=v.media_id
		WHERE a.deleted_at IS NULL AND a.status<>'ABANDONED')`).Scan(&used)
	if err != nil {
		return nil, err
	}
	for _, source := range sources {
		var originalMedium string
		var mediumSize, mediumWidth, mediumHeight int
		err := tx.QueryRow(ctx, `SELECT object_key,size_bytes,width,height FROM media_asset_variants
			WHERE media_id=$1 AND variant='medium'`, source.id).Scan(&originalMedium, &mediumSize, &mediumWidth, &mediumHeight)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (source.thumbnail == nil || *source.thumbnail == "")) {
			return nil, &mealOperationError{"MEAL_MEDIA_NOT_READY", 0}
		}
		if err != nil {
			return nil, err
		}
		used += int64(source.size) + int64(mediumSize)
		if source.thumbSize != nil {
			used += int64(*source.thumbSize)
		}
		if used > a.Config.MediaStorageMaxBytes {
			return nil, &mealOperationError{"MEDIA_QUOTA_EXCEEDED", 507}
		}
		id := mediaNewID()
		key := directory + "/" + id + ".webp"
		medium, thumbnail := mediaVariantKeys(key)
		for _, object := range []struct{ target, original string }{{key, source.key}, {thumbnail, *source.thumbnail}, {medium, originalMedium}} {
			data, err := mediaRead(a.Config.MediaStorageRoot, object.original)
			if err != nil {
				return nil, err
			}
			if err := mediaPut(a.Config.MediaStorageRoot, object.target, data); err != nil {
				return nil, err
			}
			*createdKeys = append(*createdKeys, object.target)
		}
		_, err = tx.Exec(ctx, `INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,thumbnail_object_key,mime_type,
				size_bytes,width,height,thumbnail_width,thumbnail_height,thumbnail_size_bytes,purpose,status)
			VALUES($1,$2,'LOCAL','local',$3,$4,'image/webp',$5,$6,$7,$8,$9,$10,$11,$12)`,
			id, ownerID, key, thumbnail, source.size, source.width, source.height, source.thumbWidth, source.thumbHeight, source.thumbSize, purpose, status)
		if err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO media_asset_variants(media_id,variant,object_key,mime_type,size_bytes,width,height)
			VALUES($1,'medium',$2,'image/webp',$3,$4,$5)`, id, medium, mediumSize, mediumWidth, mediumHeight)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (a *App) cleanupMealMedia(keys []string) {
	for _, key := range keys {
		mediaRemove(a.Config.MediaStorageRoot, key)
	}
}

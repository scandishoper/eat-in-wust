package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Check all live references both when listing and after locking an asset.
const mediaGCEligible = `
  FROM media_assets AS m
  LEFT JOIN media_asset_variants AS medium
    ON medium.media_id = m.id AND medium.variant = 'medium'
  WHERE m.deleted_at IS NULL
    AND (
      (m.status = 'PENDING_REVIEW' AND m.created_at < NOW() - INTERVAL '48 hours')
      OR (m.purpose = 'MEAL_RECORD' AND m.status = 'UPLOADED' AND m.updated_at < NOW() - INTERVAL '14 days')
      OR (m.status IN ('APPROVED', 'REJECTED', 'ABANDONED') AND
        CASE WHEN m.purpose IN ('STALL_COVER', 'DISH_COVER') THEN GREATEST(m.created_at, m.updated_at) ELSE m.created_at END < NOW() - INTERVAL '14 days')
    )
    AND NOT EXISTS (SELECT 1 FROM users AS u WHERE u.avatar_media_id = m.id)
    AND NOT EXISTS (SELECT 1 FROM dishes AS d WHERE d.cover_media_id = m.id)
    AND NOT EXISTS (SELECT 1 FROM stalls AS s WHERE s.cover_media_id = m.id)
    AND NOT EXISTS (SELECT 1 FROM meal_record_media AS meal_link WHERE meal_link.media_id = m.id)
    AND NOT EXISTS (
      SELECT 1
      FROM comment_media AS link
      JOIN comments AS comment ON comment.id = link.comment_id
      WHERE link.media_id = m.id
        AND comment.deleted_at IS NULL
        AND comment.status IN ('PENDING_REVIEW', 'PUBLISHED')
    )
    AND NOT EXISTS (
      SELECT 1
      FROM catalog_submission_media AS submission_media
      JOIN catalog_submissions AS submission ON submission.id = submission_media.submission_id
      WHERE submission_media.media_id = m.id
        AND submission.status IN ('PENDING_REVIEW', 'APPROVED')
    )
`

type mediaGCCandidate struct {
	ID        string `json:"id"`
	Purpose   string `json:"purpose"`
	Status    string `json:"status"`
	AgeHours  int64  `json:"ageHours"`
	SizeBytes int64  `json:"sizeBytes"`
}

func CollectMedia(ctx context.Context, pool *pgxpool.Pool, storageRoot string, apply bool, output io.Writer) error {
	candidates, err := listMediaGCCandidates(ctx, pool)
	if err != nil {
		return err
	}
	affected := 0
	if apply && len(candidates) > 0 {
		root, err := os.OpenRoot(storageRoot)
		if err != nil {
			return err
		}
		defer root.Close()
		for _, candidate := range candidates {
			removed, err := collectMediaCandidate(ctx, pool, root, candidate.ID)
			if err != nil {
				return fmt.Errorf("collect media %s: %w", candidate.ID, err)
			}
			if removed {
				affected++
			}
		}
	}
	return json.NewEncoder(output).Encode(struct {
		DryRun     bool               `json:"dryRun"`
		Candidates []mediaGCCandidate `json:"candidates"`
		Affected   int                `json:"affected"`
	}{!apply, candidates, affected})
}

func listMediaGCCandidates(ctx context.Context, pool *pgxpool.Pool) ([]mediaGCCandidate, error) {
	rows, err := pool.Query(ctx, `SELECT m.id::text,m.purpose,m.status,
		floor(extract(epoch FROM now()-m.created_at)/3600)::bigint,m.size_bytes`+
		mediaGCEligible+` ORDER BY m.created_at LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := make([]mediaGCCandidate, 0)
	for rows.Next() {
		var c mediaGCCandidate
		if err := rows.Scan(&c.ID, &c.Purpose, &c.Status, &c.AgeHours, &c.SizeBytes); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}

func collectMediaCandidate(ctx context.Context, pool *pgxpool.Pool, root *os.Root, id string) (bool, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))

	// Acquire the row lock in a separate statement so the recheck sees
	// references committed by a binder just before the lock was acquired.
	var lockedID string
	err = tx.QueryRow(ctx, "SELECT id::text FROM media_assets WHERE id=$1 FOR UPDATE SKIP LOCKED", id).Scan(&lockedID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var display string
	var thumbnail, medium *string
	err = tx.QueryRow(ctx, "SELECT m.object_key,m.thumbnail_object_key,medium.object_key"+
		mediaGCEligible+" AND m.id=$1", id).Scan(&display, &thumbnail, &medium)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	if _, err := tx.Exec(ctx, "UPDATE media_assets SET deleted_at=now(),status='ABANDONED',updated_at=now() WHERE id=$1", id); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}

	// A failed or ambiguous commit must leave the files intact. Once the
	// claim commits, an unlink failure cannot make the asset attachable again.
	for _, key := range []*string{&display, thumbnail, medium} {
		if key == nil || *key == "" {
			continue
		}
		path := filepath.Clean(*key)
		if !filepath.IsLocal(path) || path == "." || strings.Contains(*key, "\\") {
			return false, errors.New("invalid media key")
		}
		info, err := root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if info.IsDir() {
			return false, errors.New("media key points to a directory")
		}
		if err := root.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return true, nil
}

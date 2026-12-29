package maintenance

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const stallCoverLock = "eat-in-wust:stall-cover-candidates:v1"

func RefreshStallCoverCandidates(ctx context.Context, pool *pgxpool.Pool, output io.Writer) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin stall cover refresh: %w", err)
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", stallCoverLock); err != nil {
		return fmt.Errorf("lock stall cover refresh: %w", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM stall_cover_candidates"); err != nil {
		return fmt.Errorf("clear stall cover snapshot: %w", err)
	}
	result, err := tx.Exec(ctx, stallCoverRefreshSQL)
	if err != nil {
		return fmt.Errorf("rebuild stall cover snapshot: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit stall cover snapshot: %w", err)
	}
	return json.NewEncoder(output).Encode(struct {
		OK             bool   `json:"ok"`
		CandidateCount int64  `json:"candidateCount"`
		ComputedAt     string `json:"computedAt"`
	}{true, result.RowsAffected(), time.Now().UTC().Format("2006-01-02T15:04:05.000Z")})
}

const stallCoverRefreshSQL = `
      WITH scored AS (
        SELECT
          s.id AS stall_id,
          d.id AS dish_id,
          d.cover_media_id AS media_id,
          AVG(r.score)::numeric(3, 2) AS average_rating,
          COUNT(r.id)::int AS rating_count,
          d.sort_order,
          d.name AS dish_name
        FROM stalls AS s
        JOIN dishes AS d ON d.stall_id = s.id
        JOIN media_assets AS media
          ON media.id = d.cover_media_id
         AND media.purpose = 'DISH_COVER'
         AND media.status = 'APPROVED'
         AND media.deleted_at IS NULL
        JOIN ratings AS r ON r.dish_id = d.id
        GROUP BY s.id, d.id, d.cover_media_id, d.sort_order, d.name
      ), ranked AS (
        SELECT
          scored.*,
          ROW_NUMBER() OVER (
            PARTITION BY scored.stall_id
            ORDER BY scored.average_rating DESC,
                     scored.rating_count DESC,
                     scored.sort_order ASC,
                     scored.dish_name ASC,
                     scored.dish_id ASC
          ) AS rank_number
        FROM scored
      )
      INSERT INTO stall_cover_candidates (
        stall_id, dish_id, media_id, average_rating, rating_count, computed_at
      )
      SELECT stall_id, dish_id, media_id, average_rating, rating_count, NOW()
      FROM ranked
      WHERE rank_number = 1
      RETURNING stall_id
`

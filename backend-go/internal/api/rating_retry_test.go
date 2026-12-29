package api

import (
	"context"
	"testing"
	"time"
)

func TestRatingIdenticalScorePreservesTimestamps(t *testing.T) {
	for _, layout := range []SchemaLayout{SchemaLayout0019, SchemaLayout0026} {
		t.Run(string(layout), func(t *testing.T) {
			ctx := context.Background()
			pool := integrationDB(t)
			changedAt := "NULL::timestamptz"
			if layout == SchemaLayout0026 {
				applyIntegrationMigrations(t, pool, true)
				changedAt = "score_changed_at"
			}
			f := mediaSeed(t, pool)
			h := coreApp(pool).Handler()
			put := func(body string) {
				t.Helper()
				w := coreRequest(h, "PUT", "/api/v1/dishes/media-dish/rating", f.Token, body)
				if w.Code != 200 {
					t.Fatalf("rating %d: %s", w.Code, w.Body.String())
				}
			}
			read := func() (time.Time, *time.Time, string) {
				t.Helper()
				var updated time.Time
				var changed *time.Time
				var version string
				err := pool.QueryRow(ctx, "SELECT updated_at,"+changedAt+",xmin::text FROM ratings WHERE user_id=$1 AND dish_id=$2", f.User, f.Dish).
					Scan(&updated, &changed, &version)
				if err != nil {
					t.Fatal(err)
				}
				return updated, changed, version
			}
			put(`{"score":4.5}`)
			beforeUpdated, beforeChanged, beforeVersion := read()
			put(`{"score":4.5}`)
			updated, changed, version := read()
			if !updated.Equal(beforeUpdated) || version != beforeVersion ||
				(layout == SchemaLayout0026 && (changed == nil || beforeChanged == nil || !changed.Equal(*beforeChanged))) {
				t.Fatal("identical rating rewrote the row or its timestamps")
			}
			put(`{"score":5}`)
			updated, changed, version = read()
			if !updated.After(beforeUpdated) || version == beforeVersion ||
				(layout == SchemaLayout0026 && (changed == nil || !changed.After(*beforeChanged))) {
				t.Fatal("different rating did not update the row and its timestamps")
			}
		})
	}
}

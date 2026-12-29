package api

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type ratingDish struct{ ID, ExternalID, StallID string }

func (a *App) ratingDish(w http.ResponseWriter, r *http.Request) (ratingDish, bool) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || utf8.RuneCountInString(id) > 160 {
		writeError(w, r, 400, "BAD_REQUEST", "Invalid ID")
		return ratingDish{}, false
	}
	var d ratingDish
	err := a.DB.QueryRow(r.Context(), `SELECT d.id::text,d.external_id,s.external_id FROM dishes d JOIN stalls s ON s.id=d.stall_id WHERE d.external_id=$1`, id).Scan(&d.ID, &d.ExternalID, &d.StallID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, 404, "DISH_NOT_FOUND", "菜品不存在")
		return d, false
	}
	if err != nil {
		panic(err)
	}
	return d, true
}
func (a *App) ratingState(ctx context.Context, d ratingDish, userID *string) json.RawMessage {
	var data []byte
	err := a.DB.QueryRow(ctx, `SELECT json_build_object('dishId',$3::text,'averageScore',AVG(score)::float,'ratingCount',COUNT(*)::int,
	'currentUserRating',CASE WHEN COUNT(*) FILTER (WHERE user_id=$2)>0 THEN json_build_object(
	'dishId',$3::text,'stallId',$4::text,'score',MAX(score) FILTER (WHERE user_id=$2)::float,
	'createdAt',floor(extract(epoch from MAX(created_at) FILTER (WHERE user_id=$2))*1000)::bigint,
	'updatedAt',floor(extract(epoch from MAX(updated_at) FILTER (WHERE user_id=$2))*1000)::bigint) ELSE NULL END)
	FROM ratings WHERE dish_id=$1`, d.ID, userID, d.ExternalID, d.StallID).Scan(&data)
	if err != nil {
		panic(err)
	}
	return json.RawMessage(data)
}

func (a *App) registerRatings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v1/dishes/{id}/rating", func(w http.ResponseWriter, r *http.Request) {
		d, ok := a.ratingDish(w, r)
		if !ok {
			return
		}
		u, err := a.sessionUser(r)
		if err != nil {
			panic(err)
		}
		var id *string
		if u != nil {
			id = &u.ID
		}
		writeData(w, a.ratingState(r.Context(), d, id))
	})
	mux.HandleFunc("PUT /api/v1/dishes/{id}/rating", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Score *float64 `json:"score"`
		}
		if !decodeBusinessBody(w, r, &body, "INVALID_SCORE", "评分需要在 1 到 5 分之间，步长为 0.5 分") {
			return
		}
		if body.Score == nil || !validScore(*body.Score) {
			writeError(w, r, 400, "INVALID_SCORE", "评分需要在 1 到 5 分之间，步长为 0.5 分")
			return
		}
		u, ok := a.requireConfiguredUser(w, r)
		if !ok {
			return
		}
		d, ok := a.ratingDish(w, r)
		if !ok {
			return
		}
		tx, err := a.DB.Begin(r.Context())
		if err != nil {
			panic(err)
		}
		defer tx.Rollback(r.Context())
		// ANCHOR(go-rating-experience): Only an inserted rating earns experience, within the same transaction.
		var ratingID string
		err = tx.QueryRow(r.Context(), `INSERT INTO ratings(user_id,dish_id,score) VALUES($1,$2,$3) ON CONFLICT(user_id,dish_id) DO NOTHING RETURNING id::text`, u.ID, d.ID, *body.Score).Scan(&ratingID)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(r.Context(), `UPDATE ratings SET score=$3,updated_at=NOW() WHERE user_id=$1 AND dish_id=$2 AND score IS DISTINCT FROM $3::numeric`, u.ID, d.ID, *body.Score)
		} else if err == nil {
			_, err = tx.Exec(r.Context(), `SELECT award_user_experience($1,'RATING_CREATED',$2)`, u.ID, ratingID)
		}
		if err != nil {
			panic(err)
		}
		if err = tx.Commit(r.Context()); err != nil {
			panic(err)
		}
		writeData(w, a.ratingState(r.Context(), d, &u.ID))
	})
	mux.HandleFunc("DELETE /api/v1/dishes/{id}/rating", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireConfiguredUser(w, r)
		if !ok {
			return
		}
		d, ok := a.ratingDish(w, r)
		if !ok {
			return
		}
		result, err := a.DB.Exec(r.Context(), `DELETE FROM ratings WHERE user_id=$1 AND dish_id=$2`, u.ID, d.ID)
		if err != nil {
			panic(err)
		}
		writeData(w, map[string]any{"removed": result.RowsAffected() > 0})
	})
	mux.HandleFunc("GET /api/v1/me/ratings", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireConfiguredUser(w, r)
		if !ok {
			return
		}
		limit, err := queryInt(r, "limit", 100, 1, 100)
		if err != nil {
			writeError(w, r, 400, "BAD_REQUEST", "Invalid limit")
			return
		}
		rows, err := a.DB.Query(r.Context(), `SELECT json_build_object('dishId',d.external_id,'stallId',s.external_id,'score',r.score::float,
		'createdAt',floor(extract(epoch from r.created_at)*1000)::bigint,'updatedAt',floor(extract(epoch from r.updated_at)*1000)::bigint)
		FROM ratings r JOIN dishes d ON d.id=r.dish_id JOIN stalls s ON s.id=d.stall_id WHERE r.user_id=$1 ORDER BY r.updated_at DESC LIMIT $2`, u.ID, limit)
		if err != nil {
			panic(err)
		}
		writeData(w, map[string]any{"items": collectJSON(rows)})
	})
	mux.HandleFunc("GET /api/v1/me/experience", func(w http.ResponseWriter, r *http.Request) {
		u, ok := a.requireConfiguredUser(w, r)
		if !ok {
			return
		}
		var experience, reviewCount int64
		err := a.DB.QueryRow(r.Context(), `SELECT u.experience,COUNT(c.id) FILTER(WHERE c.status='PUBLISHED')::int FROM users u LEFT JOIN comments c ON c.user_id=u.id AND c.deleted_at IS NULL WHERE u.id=$1 GROUP BY u.id`, u.ID).Scan(&experience, &reviewCount)
		if err != nil {
			panic(err)
		}
		writeData(w, map[string]any{"experience": experience, "reviewCount": reviewCount})
	})
	mux.HandleFunc("GET /api/v1/stalls/{id}/rating-summary", func(w http.ResponseWriter, r *http.Request) {
		var stallID string
		err := a.DB.QueryRow(r.Context(), `SELECT id::text FROM stalls WHERE external_id=$1`, r.PathValue("id")).Scan(&stallID)
		if errors.Is(err, pgx.ErrNoRows) {
			writeError(w, r, 404, "STALL_NOT_FOUND", "窗口不存在")
			return
		}
		if err != nil {
			panic(err)
		}
		rows, err := a.DB.Query(r.Context(), `SELECT r.score::float,COUNT(*) FROM ratings r JOIN dishes d ON d.id=r.dish_id WHERE d.stall_id=$1 GROUP BY r.score`, stallID)
		if err != nil {
			panic(err)
		}
		defer rows.Close()
		counts := map[float64]int{}
		total := 0
		sum := 0.0
		for rows.Next() {
			var score float64
			var count int
			if err := rows.Scan(&score, &count); err != nil {
				panic(err)
			}
			counts[score] = count
			total += count
			sum += score * float64(count)
		}
		if err := rows.Err(); err != nil {
			panic(err)
		}
		breakdown := []map[string]any{}
		for rating := 5.0; rating >= 1; rating -= 0.5 {
			percent := 0
			if total > 0 {
				percent = int(math.Floor(float64(counts[rating])*100/float64(total) + 0.5))
			}
			breakdown = append(breakdown, map[string]any{"rating": rating, "count": counts[rating], "percentage": percent})
		}
		var avg any
		if total > 0 {
			avg = sum / float64(total)
		}
		writeData(w, map[string]any{"stallId": r.PathValue("id"), "averageScore": avg, "ratingCount": total, "ratingBreakdown": breakdown})
	})
	mux.HandleFunc("GET /api/v1/stalls/{id}/dish-rating-summaries", func(w http.ResponseWriter, r *http.Request) {
		var exists bool
		err := a.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM stalls WHERE external_id=$1)`, r.PathValue("id")).Scan(&exists)
		if err != nil {
			panic(err)
		}
		if !exists {
			writeError(w, r, 404, "STALL_NOT_FOUND", "窗口不存在")
			return
		}
		rows, err := a.DB.Query(r.Context(), `SELECT json_build_object('dishId',d.external_id,'averageScore',AVG(r.score)::float,'ratingCount',COUNT(r.id)::int) FROM dishes d JOIN ratings r ON r.dish_id=d.id JOIN stalls s ON s.id=d.stall_id WHERE s.external_id=$1 GROUP BY d.id ORDER BY d.external_id`, r.PathValue("id"))
		if err != nil {
			panic(err)
		}
		writeData(w, collectJSON(rows))
	})
}
func validScore(score float64) bool {
	return !math.IsNaN(score) && score >= 1 && score <= 5 && score*2 == math.Trunc(score*2)
}
func collectJSON(rows pgx.Rows) []json.RawMessage {
	defer rows.Close()
	items := []json.RawMessage{}
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			panic(err)
		}
		items = append(items, json.RawMessage(data))
	}
	if err := rows.Err(); err != nil {
		panic(err)
	}
	return items
}

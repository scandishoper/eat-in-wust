package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func moderationInsertComment(t *testing.T, pool *pgxpool.Pool, f mediaFixture) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `INSERT INTO comments(user_id,dish_id,content,rating_snapshot) VALUES($1,$2,'好吃，正常评价',4.5) RETURNING id::text`, f.User, f.Dish).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), `INSERT INTO comment_moderation_jobs(comment_id) VALUES($1)`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestModerationPostgresDecisionsAndProviderFailures(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	for _, test := range []struct {
		name, contentStatus, jobStatus string
		response                       map[string]any
		httpStatus                     int
	}{
		{"pass", "PUBLISHED", "COMPLETED", moderationTestPass(), 200},
		{"reject", "REJECTED", "COMPLETED", map[string]any{"decision": "REJECT", "risk_level": 2, "primary_category": "A10_SPAM", "secondary_categories": []string{}, "confidence": 0.99, "reason": "广告", "matched_content": []string{}, "requires_human_attention": false}, 200},
		{"review", "PENDING_REVIEW", "MANUAL_REVIEW", map[string]any{"decision": "REVIEW", "risk_level": 1, "primary_category": "NONE", "secondary_categories": []string{}, "confidence": 0.5, "reason": "待审", "matched_content": []string{}, "requires_human_attention": true}, 200},
		{"invalid", "PENDING_REVIEW", "MANUAL_REVIEW", map[string]any{"decision": "PASS"}, 200},
		{"service-error", "PENDING_REVIEW", "MANUAL_REVIEW", nil, 503},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := moderationInsertComment(t, pool, f)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/moderate" {
					t.Error("wrong moderation path")
				}
				var payload moderationPayload
				if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.Comment == "" || payload.Post == nil || payload.Images == nil || payload.Recent == nil {
					t.Error("invalid moderation request")
				}
				w.WriteHeader(test.httpStatus)
				json.NewEncoder(w).Encode(test.response)
			}))
			defer server.Close()
			a.Config.AIModerationURL = server.URL
			a.Client = server.Client()
			processed, err := a.moderationProcessOne(context.Background(), false)
			if err != nil || !processed {
				t.Fatal("worker iteration failed", err)
			}
			var status, jobStatus string
			err = pool.QueryRow(context.Background(), `SELECT c.status::text,j.status FROM comments c JOIN comment_moderation_jobs j ON j.comment_id=c.id WHERE c.id=$1`, id).Scan(&status, &jobStatus)
			if err != nil || status != test.contentStatus || jobStatus != test.jobStatus {
				t.Fatalf("unexpected moderation state %s %s %v", status, jobStatus, err)
			}
		})
	}
}

func TestModerationPostgresStaleLeaseCannotPublish(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	id := moderationInsertComment(t, pool, f)
	job, err := a.moderationClaim(context.Background(), false)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(context.Background(), `UPDATE comment_moderation_jobs SET lease_token=$1 WHERE id=$2`, mediaNewID(), job.ID); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(moderationTestPass())
	result, err := moderationParse(data)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.moderationApply(context.Background(), job, result); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = pool.QueryRow(context.Background(), `SELECT status::text FROM comments WHERE id=$1`, id).Scan(&status); err != nil || status != "PENDING_REVIEW" {
		t.Fatal("stale worker published content", status, err)
	}
}

func TestModerationPostgresReplyPublishesOneNotification(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	ctx := context.Background()
	root := moderationInsertComment(t, pool, f)
	if _, err := pool.Exec(ctx, `UPDATE comments SET status='PUBLISHED' WHERE id=$1`, root); err != nil {
		t.Fatal(err)
	}
	var author, reply string
	if err := pool.QueryRow(ctx, `INSERT INTO users(nickname) VALUES('回复同学') RETURNING id::text`).Scan(&author); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO comment_replies(comment_id,user_id,request_key,content) VALUES($1,$2,$3,'同意，确实好吃') RETURNING id::text`, root, author, mediaNewID()).Scan(&reply); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reply_moderation_jobs(reply_id) VALUES($1)`, reply); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var p moderationPayload
		if json.NewDecoder(r.Body).Decode(&p) != nil || p.Parent == nil || p.Post == nil || len(p.Images) != 0 {
			t.Error("reply moderation lost discussion context")
		}
		json.NewEncoder(w).Encode(moderationTestPass())
	}))
	defer server.Close()
	a.Client = server.Client()
	a.Config.AIModerationURL = server.URL
	processed, err := a.moderationProcessOne(ctx, true)
	if err != nil || !processed {
		t.Fatal(err)
	}
	processed, err = a.moderationProcessOne(ctx, true)
	if err != nil || processed {
		t.Fatal("completed reply claimed twice", err)
	}
	var count int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM reply_notifications WHERE reply_id=$1 AND recipient_user_id=$2`, reply, f.User).Scan(&count); err != nil || count != 1 || calls.Load() != 1 {
		t.Fatal("reply notification not exactly once", count, calls.Load(), err)
	}
}

func TestModerationPostgresShutdownReleasesClaimedLease(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	id := moderationInsertComment(t, pool, f)
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()
	a.Config.AIModerationURL = server.URL
	a.Client = server.Client()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := a.moderationProcessOne(ctx, false); done <- err }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not call provider")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown did not release worker")
	}
	var status string
	var lease *string
	if err := pool.QueryRow(context.Background(), `SELECT status,lease_token::text FROM comment_moderation_jobs WHERE comment_id=$1`, id).Scan(&status, &lease); err != nil || status != "PENDING" || lease != nil {
		t.Fatal("shutdown left a processing lease", status, lease, err)
	}
}

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func moderationBoundaryDecision(t *testing.T, decision string) moderationResult {
	t.Helper()
	payload := moderationTestPass()
	payload["decision"] = decision
	if decision == "REJECT" {
		payload["primary_category"] = "A10_SPAM"
	}
	data, _ := json.Marshal(payload)
	result, err := moderationParse(data)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestModerationBoundaryConcurrentWorkersClaimOnlyOnce(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	id := moderationInsertComment(t, pool, f)
	start := make(chan struct{})
	type claim struct {
		job *moderationJob
		err error
	}
	results := make(chan claim, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			job, err := a.moderationClaim(context.Background(), false)
			results <- claim{job, err}
		}()
	}
	close(start)
	claims := 0
	for i := 0; i < 2; i++ {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.job != nil {
			claims++
			if result.job.ContentID != id {
				t.Fatal("claimed wrong content")
			}
		}
	}
	if claims != 1 {
		t.Fatalf("same job claimed %d times", claims)
	}
	var attempts int
	if err := pool.QueryRow(context.Background(), `SELECT attempt_count FROM comment_moderation_jobs WHERE comment_id=$1`, id).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatal("concurrent claim incremented attempt count twice", attempts, err)
	}
}

func TestModerationBoundaryExpiredLeaseIsReclaimedAndOnlyNewOwnerApplies(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	ctx := context.Background()
	id := moderationInsertComment(t, pool, f)
	old, err := a.moderationClaim(ctx, false)
	if err != nil || old == nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE comment_moderation_jobs SET started_at=NOW()-INTERVAL '131 seconds' WHERE id=$1`, old.ID); err != nil {
		t.Fatal(err)
	}
	current, err := a.moderationClaim(ctx, false)
	if err != nil || current == nil || current.ID != old.ID || current.Lease == old.Lease {
		t.Fatal("stale job was not re-leased", err)
	}
	if err = a.moderationApply(ctx, old, moderationBoundaryDecision(t, "REJECT")); err != nil {
		t.Fatal(err)
	}
	var status string
	if err = pool.QueryRow(ctx, `SELECT status::text FROM comments WHERE id=$1`, id).Scan(&status); err != nil || status != "PENDING_REVIEW" {
		t.Fatal("old lease modified content before current decision", status, err)
	}
	if err = a.moderationApply(ctx, current, moderationBoundaryDecision(t, "PASS")); err != nil {
		t.Fatal(err)
	}
	if err = a.moderationApply(ctx, old, moderationBoundaryDecision(t, "REJECT")); err != nil {
		t.Fatal(err)
	}
	var attempts int
	var decision string
	err = pool.QueryRow(ctx, `SELECT c.status::text,j.attempt_count,j.decision FROM comments c JOIN comment_moderation_jobs j ON j.comment_id=c.id WHERE c.id=$1`, id).Scan(&status, &attempts, &decision)
	if err != nil || status != "PUBLISHED" || attempts != 2 || decision != "PASS" {
		t.Fatal("stale decision overwrote new lease", status, attempts, decision, err)
	}
}

func TestModerationBoundaryHumanContentDecisionWinsWhileWorkerRuns(t *testing.T) {
	for _, human := range []string{"PUBLISHED", "REJECTED", "DELETED"} {
		t.Run(human, func(t *testing.T) {
			pool := integrationDB(t)
			f := mediaSeed(t, pool)
			a := mediaTestApp(t, pool)
			ctx := context.Background()
			id := moderationInsertComment(t, pool, f)
			job, err := a.moderationClaim(ctx, false)
			if err != nil || job == nil {
				t.Fatal(err)
			}
			if _, err = pool.Exec(ctx, `UPDATE comments SET status=$2 WHERE id=$1`, id, human); err != nil {
				t.Fatal(err)
			}
			ai := "PASS"
			if human == "PUBLISHED" {
				ai = "REJECT"
			}
			if err = a.moderationApply(ctx, job, moderationBoundaryDecision(t, ai)); err != nil {
				t.Fatal(err)
			}
			var contentStatus, jobStatus string
			var reason *string
			err = pool.QueryRow(ctx, `SELECT c.status::text,j.status,j.manual_review_reason FROM comments c JOIN comment_moderation_jobs j ON j.comment_id=c.id WHERE c.id=$1`, id).Scan(&contentStatus, &jobStatus, &reason)
			if err != nil || contentStatus != human || jobStatus != "CANCELLED" || reason == nil || *reason != "COMMENT_ALREADY_MODERATED" {
				t.Fatal("AI overwrote human decision", contentStatus, jobStatus, reason, err)
			}
		})
	}
}

func TestModerationBoundaryManualQueueDecisionWinsWithoutChangingContent(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	ctx := context.Background()
	id := moderationInsertComment(t, pool, f)
	job, err := a.moderationClaim(ctx, false)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE comment_moderation_jobs SET status='MANUAL_REVIEW',lease_token=NULL,manual_review_reason='HUMAN_REVIEW_REQUESTED' WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err = a.moderationApply(ctx, job, moderationBoundaryDecision(t, "PASS")); err != nil {
		t.Fatal(err)
	}
	var status, jobStatus string
	err = pool.QueryRow(ctx, `SELECT c.status::text,j.status FROM comments c JOIN comment_moderation_jobs j ON j.comment_id=c.id WHERE c.id=$1`, id).Scan(&status, &jobStatus)
	if err != nil || status != "PENDING_REVIEW" || jobStatus != "MANUAL_REVIEW" {
		t.Fatal("AI overwrote explicit manual queue decision", status, jobStatus, err)
	}
}

func moderationBoundaryInsertReply(t *testing.T, pool *pgxpool.Pool, f mediaFixture) (root, reply string) {
	t.Helper()
	ctx := context.Background()
	root = moderationInsertComment(t, pool, f)
	if _, err := pool.Exec(ctx, `UPDATE comments SET status='PUBLISHED' WHERE id=$1`, root); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO comment_replies(comment_id,user_id,request_key,content)VALUES($1,$2,$3,'回复待审核')RETURNING id::text`, root, f.User, mediaNewID()).Scan(&reply); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reply_moderation_jobs(reply_id)VALUES($1)`, reply); err != nil {
		t.Fatal(err)
	}
	return root, reply
}

func TestModerationBoundaryReplyCannotPublishAfterRootDisappears(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	ctx := context.Background()
	root, reply := moderationBoundaryInsertReply(t, pool, f)
	job, err := a.moderationClaim(ctx, true)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `UPDATE comments SET status='DELETED' WHERE id=$1`, root); err != nil {
		t.Fatal(err)
	}
	if err = a.moderationApply(ctx, job, moderationBoundaryDecision(t, "PASS")); err != nil {
		t.Fatal(err)
	}
	var replyStatus, jobStatus string
	var reason *string
	err = pool.QueryRow(ctx, `SELECT r.status::text,j.status,j.manual_review_reason FROM comment_replies r JOIN reply_moderation_jobs j ON j.reply_id=r.id WHERE r.id=$1`, reply).Scan(&replyStatus, &jobStatus, &reason)
	if err != nil || replyStatus != "PENDING_REVIEW" || jobStatus != "CANCELLED" || reason == nil || *reason != "ROOT_NOT_PUBLIC" {
		t.Fatal("reply was published after root removal", replyStatus, jobStatus, reason, err)
	}
}

func TestModerationBoundaryLateProviderResponseCannotOverwriteReclaimedJob(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	ctx := context.Background()
	id := moderationInsertComment(t, pool, f)
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	var calls atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input moderationPayload
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		if calls.Add(1) == 1 {
			close(firstStarted)
			select {
			case <-releaseFirst:
			case <-r.Context().Done():
				return
			}
			reject := moderationTestPass()
			reject["decision"] = "REJECT"
			reject["primary_category"] = "A10_SPAM"
			json.NewEncoder(w).Encode(reject)
			return
		}
		json.NewEncoder(w).Encode(moderationTestPass())
	}))
	defer provider.Close()
	defer close(releaseFirst)
	a.Client = provider.Client()
	a.Config.AIModerationURL = provider.URL
	workerCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	type outcome struct {
		processed bool
		err       error
	}
	first := make(chan outcome, 1)
	go func() { processed, err := a.moderationProcessOne(workerCtx, false); first <- outcome{processed, err} }()
	select {
	case <-firstStarted:
	case <-workerCtx.Done():
		t.Fatal("first worker never reached provider")
	}
	if _, err := pool.Exec(ctx, `UPDATE comment_moderation_jobs SET started_at=NOW()-INTERVAL '131 seconds' WHERE comment_id=$1`, id); err != nil {
		t.Fatal(err)
	}
	processed, err := a.moderationProcessOne(workerCtx, false)
	if err != nil || !processed {
		t.Fatal("new worker could not reclaim stale provider request", err)
	}
	// The deferred release also covers a failing assertion without leaving the
	// httptest handler blocked. Only one release is sent; the channel stays open.
	releaseFirst <- struct{}{}
	select {
	case result := <-first:
		if result.err != nil || !result.processed {
			t.Fatal("old provider response failed", result.err)
		}
	case <-workerCtx.Done():
		t.Fatal("old worker did not finish")
	}
	var contentStatus, decision string
	var attempts int
	err = pool.QueryRow(ctx, `SELECT c.status::text,j.decision,j.attempt_count FROM comments c JOIN comment_moderation_jobs j ON j.comment_id=c.id WHERE c.id=$1`, id).Scan(&contentStatus, &decision, &attempts)
	if err != nil || contentStatus != "PUBLISHED" || decision != "PASS" || attempts != 2 || calls.Load() != 2 {
		t.Fatal("late provider result overwrote new lease", contentStatus, decision, attempts, calls.Load(), err)
	}
}

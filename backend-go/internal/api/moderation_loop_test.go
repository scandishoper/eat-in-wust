package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestModerationLoopProcessesBothQueuesAndJoinsOnShutdown(t *testing.T) {
	pool := integrationDB(t)
	fixture := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	ctx := context.Background()
	comment := moderationInsertComment(t, pool, fixture)
	var root, author, reply string
	if err := pool.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,content,rating_snapshot) VALUES($1,$2,'原评论',4.5) RETURNING id::text`, fixture.User, fixture.Dish).Scan(&root); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE comments SET status='PUBLISHED' WHERE id=$1`, root); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users(nickname) VALUES('回复同学') RETURNING id::text`).Scan(&author); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO comment_replies(comment_id,user_id,content,request_key) VALUES($1,$2,'正常回复',$3) RETURNING id::text`, root, author, mediaNewID()).Scan(&reply); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO reply_moderation_jobs(reply_id) VALUES($1)`, reply); err != nil {
		t.Fatal(err)
	}
	var requests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		json.NewEncoder(w).Encode(moderationTestPass())
	}))
	defer provider.Close()
	app.Client = provider.Client()
	app.Config.AIModerationURL = provider.URL
	workerCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); app.RunModeration(workerCtx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("moderation worker did not join after cancellation")
		}
	}()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var published int
		if err := pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM comments WHERE id=$1 AND status='PUBLISHED')+(SELECT COUNT(*) FROM comment_replies WHERE id=$2 AND status='PUBLISHED')`, comment, reply).Scan(&published); err != nil {
			t.Fatal(err)
		}
		if published == 2 {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("both worker queues did not publish")
		case <-tick.C:
		}
	}
	if requests.Load() != 2 {
		t.Fatalf("unexpected provider call count: %d", requests.Load())
	}
	var notifications int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM reply_notifications WHERE reply_id=$1 AND recipient_user_id=$2`, reply, fixture.User).Scan(&notifications); err != nil {
		t.Fatal(err)
	}
	if notifications != 1 {
		t.Fatal("worker loop failed to publish exactly one recipient notification")
	}
}

func TestUnconfiguredModerationLoopExitsWithoutDatabaseOrProvider(t *testing.T) {
	done := make(chan struct{})
	go func() { defer close(done); (&App{}).RunModeration(context.Background()) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("unconfigured moderation worker did not exit")
	}
}

package api

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestProductionStallCoverRefresh(t *testing.T) {
	ctx := context.Background()
	pool := integrationProductionDB(t)
	f := mediaSeed(t, pool)
	const seed = `
		WITH covers AS (
			INSERT INTO media_assets(provider,bucket,object_key,mime_type,size_bytes,purpose,status)
			VALUES ('LOCAL','local','first.webp','image/webp',1,'DISH_COVER','APPROVED'),
			       ('LOCAL','local','second.webp','image/webp',1,'DISH_COVER','APPROVED')
			RETURNING id, object_key
		), second AS (
			INSERT INTO dishes(external_id,stall_id,name,price,cover_media_id)
			SELECT 'second-dish',$1,'另一道菜',8,id FROM covers WHERE object_key='second.webp'
			RETURNING id
		), first AS (
			UPDATE dishes SET cover_media_id=(SELECT id FROM covers WHERE object_key='first.webp')
			WHERE id=$2 RETURNING id
		), voters AS (
			INSERT INTO users(nickname) SELECT 'cover-voter' FROM generate_series(1,102) RETURNING id
		), numbered AS (
			SELECT id, row_number() OVER (ORDER BY id) AS n FROM voters
		)
		INSERT INTO ratings(user_id,dish_id,score)
		SELECT numbered.id, first.id, CASE WHEN n=1 THEN 5 ELSE 4.5 END FROM numbered CROSS JOIN first WHERE n<=101
		UNION ALL
		SELECT numbered.id, second.id, 4.5 FROM numbered CROSS JOIN second
	`
	if _, err := pool.Exec(ctx, seed, f.Stall, f.Dish); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "api")
	build := exec.Command("go", "build", "-o", binary, "./cmd/api")
	build.Dir = "../.."
	if log, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build refresh command: %v\n%s", err, log)
	}
	refresh := func() (stdout, stderr []byte, err error) {
		t.Helper()
		cmd := exec.Command(binary, "refresh-stall-cover-candidates")
		cmd.Env = append(os.Environ(),
			"TEST_DATABASE_URL="+pool.Config().ConnString(),
			"TEST_SESSION_SECRET="+strings.Repeat("s", 32),
			"TEST_MEDIA_IMAGE_BACKEND=vips",
			"NODE_ENV=test",
		)
		var errors bytes.Buffer
		cmd.Stderr = &errors
		stdout, err = cmd.Output()
		return stdout, errors.Bytes(), err
	}
	stdout, stderr, err := refresh()
	const expected = `^\{"ok":true,"candidateCount":1,"computedAt":"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}\.[0-9]{3}Z"\}\n$`
	if err != nil || !regexp.MustCompile(expected).Match(stdout) {
		t.Fatalf("refresh output: stdout=%q, stderr=%q, error=%v", stdout, stderr, err)
	}
	read := func() string {
		t.Helper()
		var snapshot string
		err := pool.QueryRow(ctx, `SELECT d.external_id || ':' || c.average_rating::text || ':' || c.rating_count::text
			FROM stall_cover_candidates c JOIN dishes d ON d.id=c.dish_id WHERE c.stall_id=$1`, f.Stall).Scan(&snapshot)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	before := read()
	if before != "second-dish:4.50:102" {
		t.Fatalf("ranked on raw rather than rounded average: %s", before)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE stall_cover_candidates ADD CONSTRAINT test_refresh_failure CHECK (false) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err = refresh()
	if err == nil || len(stdout) != 0 || !bytes.Contains(stderr, []byte("rebuild stall cover snapshot")) {
		t.Fatalf("failed refresh output: stdout=%q, stderr=%q, error=%v", stdout, stderr, err)
	}
	if after := read(); after != before {
		t.Fatalf("failed refresh committed snapshot change: %q to %q", before, after)
	}
}

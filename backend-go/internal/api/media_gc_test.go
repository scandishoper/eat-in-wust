package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"eatinwust/backend-go/internal/maintenance"
)

func TestProductionMediaGC(t *testing.T) {
	ctx := context.Background()
	pool := integrationProductionDB(t)
	fixture := mediaSeed(t, pool)
	root := t.TempDir()
	gcID, stallCoverID, mealPhotoID, freshID := mediaNewID(), mediaNewID(), mediaNewID(), mediaNewID()
	if _, err := pool.Exec(ctx, `
		INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,thumbnail_object_key,mime_type,size_bytes,purpose,status,created_at,updated_at)
		VALUES
		($2,$1,'local','media','expired/display.webp','expired/thumb.webp','image/webp',4,'COMMENT','PENDING_REVIEW',now()-interval '49 hours',now()),
		($3,$1,'local','media','stall.webp',NULL,'image/webp',4,'STALL_COVER','APPROVED',now()-interval '15 days',now()-interval '15 days'),
		($4,$1,'local','media','meal.webp',NULL,'image/webp',4,'MEAL_RECORD','UPLOADED',now()-interval '15 days',now()-interval '15 days'),
		($5,$1,'local','media','fresh.webp',NULL,'image/webp',4,'DISH_COVER','APPROVED',now()-interval '15 days',now());
	`, fixture.User, gcID, stallCoverID, mealPhotoID, freshID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO media_asset_variants(media_id,variant,object_key,mime_type,size_bytes,width,height)
		VALUES($1,'medium','expired/medium.webp','image/webp',4,1,1)`, gcID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE stalls SET cover_mode='MANUAL',cover_media_id=$1 WHERE id=$2`, stallCoverID, fixture.Stall); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `WITH meal AS (
		INSERT INTO meal_records(user_id,dish_id,eaten_at,snapshot,request_key)
		VALUES($1,$2,now(),'{}',gen_random_uuid()) RETURNING id
	)
	INSERT INTO meal_record_media(meal_record_id,media_id,sort_order) SELECT id,$3,0 FROM meal`, fixture.User, fixture.Dish, mealPhotoID); err != nil {
		t.Fatal(err)
	}
	expired := []string{"expired/display.webp", "expired/thumb.webp", "expired/medium.webp"}
	protected := []string{"stall.webp", "meal.webp", "fresh.webp"}
	for _, key := range append(expired, protected...) {
		if err := mediaPut(root, key, []byte("data")); err != nil {
			t.Fatal(err)
		}
	}

	for _, apply := range []bool{false, true} {
		var output bytes.Buffer
		if err := maintenance.CollectMedia(ctx, pool, root, apply, &output); err != nil {
			t.Fatal(err)
		}
		var result struct {
			DryRun     bool
			Affected   int
			Candidates []map[string]any
		}
		wantAffected := 0
		if apply {
			wantAffected = 1
		}
		if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.DryRun != !apply || result.Affected != wantAffected ||
			!reflect.DeepEqual(result.Candidates, []map[string]any{{
				"id": gcID, "purpose": "COMMENT", "status": "PENDING_REVIEW", "ageHours": float64(49), "sizeBytes": float64(4),
			}}) {
			t.Fatalf("apply=%t: %s (%v)", apply, output.Bytes(), err)
		}

		for _, key := range expired {
			_, err := mediaRead(root, key)
			if apply && !errors.Is(err, os.ErrNotExist) || !apply && err != nil {
				t.Fatalf("apply=%t: expired file %s: %v", apply, key, err)
			}
		}
		var deleted bool
		var status string
		if err := pool.QueryRow(ctx, "SELECT status,deleted_at IS NOT NULL FROM media_assets WHERE id=$1", gcID).Scan(&status, &deleted); err != nil ||
			deleted != apply || apply && status != "ABANDONED" || !apply && status != "PENDING_REVIEW" {
			t.Fatalf("apply=%t: asset status=%q deleted=%t error=%v", apply, status, deleted, err)
		}
	}
	for _, key := range protected {
		if _, err := mediaRead(root, key); err != nil {
			t.Fatalf("protected file %s: %v", key, err)
		}
	}
}

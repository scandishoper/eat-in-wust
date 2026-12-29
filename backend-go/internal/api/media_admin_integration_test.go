package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type mediaAdminSource struct {
	ID, Comment, DisplayKey, MediumKey, ThumbnailKey string
	Variants                                         mediaVariants
}

func mediaAdminSeedSource(t *testing.T, a *App, f mediaFixture, created string) mediaAdminSource {
	t.Helper()
	ctx := context.Background()
	v, err := mediaProcess(mediaTestPNG(t, 96, 64))
	if err != nil {
		t.Fatal(err)
	}
	id, err := a.mediaPersist(ctx, "COMMENT", "PENDING_REVIEW", f.User, "comments", v, nil)
	if err != nil {
		t.Fatal(err)
	}
	source := mediaAdminSource{ID: id, Variants: v}
	if err = a.DB.QueryRow(ctx, `INSERT INTO comments(user_id,dish_id,content,rating_snapshot,created_at)VALUES($1,$2,'可以作为封面的测试评价',4.5,$3)RETURNING id::text`, f.User, f.Dish, created).Scan(&source.Comment); err != nil {
		t.Fatal(err)
	}
	if _, err = a.DB.Exec(ctx, `INSERT INTO comment_media(comment_id,media_id,sort_order)VALUES($1,$2,0)`, source.Comment, id); err != nil {
		t.Fatal(err)
	}
	if _, err = a.DB.Exec(ctx, `UPDATE comments SET status='PUBLISHED' WHERE id=$1`, source.Comment); err != nil {
		t.Fatal(err)
	}
	if err = a.DB.QueryRow(ctx, `SELECT m.object_key,m.thumbnail_object_key,v.object_key FROM media_assets m JOIN media_asset_variants v ON v.media_id=m.id AND v.variant='medium' WHERE m.id=$1`, id).Scan(&source.DisplayKey, &source.ThumbnailKey, &source.MediumKey); err != nil {
		t.Fatal(err)
	}
	return source
}

func mediaAdminCall(t *testing.T, a *App, mux http.Handler, method, path string, body []byte, authorized bool) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader(body))
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if authorized {
		r.Header.Set("X-Directus-Backoffice-Assertion", mediaTestAssertion(a.Config.DirectusBackofficeSharedSecret, map[string]any{"version": 1, "userId": "test-editor", "roleName": "Content Editor", "issuedAt": time.Now().Unix()}))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func mediaAdminObjects(t *testing.T, root string) []string {
	t.Helper()
	out := []string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mediaAdminCount(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM media_assets`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func mediaAdminPromotedID(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	if response.Code != 200 {
		t.Fatalf("promotion failed: %d %s", response.Code, response.Body.String())
	}
	var result struct {
		Data struct {
			Cover struct {
				MediaID string `json:"mediaId"`
			} `json:"cover"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !validUUID(result.Data.Cover.MediaID) {
		t.Fatal("promotion omitted stable media UUID")
	}
	return result.Data.Cover.MediaID
}

func TestMediaAdminIntegrationReviewPaginationPreviewAndIndependentCover(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	mux := http.NewServeMux()
	a.registerMedia(mux)
	sources := []mediaAdminSource{
		mediaAdminSeedSource(t, a, f, "2026-11-13T12:00:00.123456Z"),
		mediaAdminSeedSource(t, a, f, "2026-11-13T12:00:00.123455Z"),
		mediaAdminSeedSource(t, a, f, "2026-11-13T12:00:00.123454Z"),
	}
	seen := []string{}
	cursor := ""
	for page := 0; page < 3; page++ {
		path := "/api/v1/admin/dishes/media-dish/review-media?limit=1"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		w := mediaAdminCall(t, a, mux, "GET", path, nil, true)
		if w.Code != 200 {
			t.Fatalf("review media list failed: %d %s", w.Code, w.Body.String())
		}
		var response struct {
			Data struct {
				Items []struct {
					MediaID   string  `json:"mediaId"`
					CommentID string  `json:"commentId"`
					Rating    float64 `json:"ratingSnapshot"`
					Author    string  `json:"authorLabel"`
				} `json:"items"`
				Next *string `json:"nextCursor"`
			} `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.Data.Items) != 1 {
			t.Fatal("wrong review media page size", w.Body.String())
		}
		item := response.Data.Items[0]
		if item.MediaID != sources[page].ID || item.CommentID != sources[page].Comment || item.Rating != 4.5 || item.Author != "图片测试同学" {
			t.Fatal("review media DTO or microsecond ordering incorrect", w.Body.String())
		}
		seen = append(seen, item.MediaID)
		if strings.Contains(w.Body.String(), "object_key") || strings.Contains(w.Body.String(), f.User) {
			t.Fatal("review media list leaked storage or user identifiers")
		}
		if page < 2 {
			if response.Data.Next == nil {
				t.Fatal("review media page omitted next cursor")
			}
			cursor = *response.Data.Next
			decoded, err := mediaDecodeReviewCursor(cursor)
			if err != nil || decoded == nil {
				t.Fatal("invalid returned cursor", err)
			}
		} else if response.Data.Next != nil {
			t.Fatal("last page returned redundant cursor")
		}
	}
	if len(seen) != 3 || seen[0] == seen[1] || seen[1] == seen[2] {
		t.Fatal("review media pagination duplicated candidates")
	}
	source := sources[0]
	for _, variant := range []struct {
		query string
		bytes []byte
	}{{"", source.Variants.Thumbnail.Bytes}, {"?variant=thumbnail", source.Variants.Thumbnail.Bytes}, {"?variant=display", source.Variants.Display.Bytes}} {
		w := mediaAdminCall(t, a, mux, "GET", "/api/v1/admin/dishes/media-dish/review-media/"+source.ID+"/preview"+variant.query, nil, true)
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), variant.bytes) || w.Header().Get("Cache-Control") != "private, no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Content-Type") != "image/webp" {
			t.Fatalf("preview wrong bytes/headers: %d %s", w.Code, w.Header())
		}
	}
	w := mediaAdminCall(t, a, mux, "POST", "/api/v1/admin/dishes/media-dish/cover/from-comment-media", []byte(fmt.Sprintf(`{"mediaId":%q}`, source.ID)), true)
	cover := mediaAdminPromotedID(t, w)
	if cover == source.ID || !strings.Contains(w.Body.String(), source.Comment) || !strings.Contains(w.Body.String(), source.ID) {
		t.Fatal("promotion lost source provenance or reused source identity")
	}
	var purpose, status, display, thumbnail, medium string
	var owner *string
	var attached string
	err := pool.QueryRow(context.Background(), `SELECT m.purpose::text,m.status::text,m.owner_user_id::text,m.object_key,m.thumbnail_object_key,v.object_key,d.cover_media_id::text FROM media_assets m JOIN media_asset_variants v ON v.media_id=m.id AND v.variant='medium' JOIN dishes d ON d.cover_media_id=m.id WHERE m.id=$1`, cover).Scan(&purpose, &status, &owner, &display, &thumbnail, &medium, &attached)
	if err != nil || purpose != "DISH_COVER" || status != "APPROVED" || owner != nil || attached != cover {
		t.Fatal("promoted cover not persisted and attached atomically", purpose, status, owner, attached, err)
	}
	if display == source.DisplayKey || thumbnail == source.ThumbnailKey || medium == source.MediumKey {
		t.Fatal("promoted cover reused comment storage objects")
	}
	public := map[string][]byte{}
	for _, variant := range []struct{ suffix, key string }{{"", display}, {"/medium", medium}, {"/thumbnail", thumbnail}} {
		stored, err := mediaRead(a.Config.MediaStorageRoot, variant.key)
		if err != nil || mediaMime(stored) != "image/webp" {
			t.Fatal("promoted variant missing on disk", variant.key, err)
		}
		w := mediaRequest(t, mux, "GET", "/api/v1/media/"+cover+variant.suffix, "", nil)
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), stored) {
			t.Fatal("public cover variant differs from stored object", variant.suffix, w.Code)
		}
		public[variant.suffix] = append([]byte{}, stored...)
	}
	// Removing a source review must not invalidate a separately approved cover.
	if _, err = pool.Exec(context.Background(), `UPDATE comments SET status='DELETED' WHERE id=$1`, source.Comment); err != nil {
		t.Fatal(err)
	}
	for suffix, expected := range public {
		w := mediaRequest(t, mux, "GET", "/api/v1/media/"+cover+suffix, "", nil)
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), expected) {
			t.Fatal("source deletion changed independent cover bytes", suffix, w.Code)
		}
	}
	if w := mediaRequest(t, mux, "GET", "/api/v1/media/"+source.ID, "", nil); w.Code != 404 {
		t.Fatal("deleted review source remains public")
	}
	objectsBefore := mediaAdminObjects(t, a.Config.MediaStorageRoot)
	countBefore := mediaAdminCount(t, pool)
	w = mediaAdminCall(t, a, mux, "DELETE", "/api/v1/admin/dishes/media-dish/cover", nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"cover":null`) {
		t.Fatal("cover detach failed", w.Code, w.Body.String())
	}
	var detached *string
	if err = pool.QueryRow(context.Background(), `SELECT cover_media_id::text FROM dishes WHERE id=$1`, f.Dish).Scan(&detached); err != nil || detached != nil {
		t.Fatal("cover deletion did not detach DB reference", detached, err)
	}
	if mediaAdminCount(t, pool) != countBefore || !reflect.DeepEqual(objectsBefore, mediaAdminObjects(t, a.Config.MediaStorageRoot)) {
		t.Fatal("cover deletion prematurely destroyed media instead of leaving lifecycle GC responsible")
	}
	for suffix := range public {
		if w := mediaRequest(t, mux, "GET", "/api/v1/media/"+cover+suffix, "", nil); w.Code != 404 {
			t.Fatal("detached cover is still public", suffix, w.Code)
		}
	}
}

func TestMediaAdminIntegrationRejectedReviewDoesNotInvalidateIndependentCover(t *testing.T) {
	pool := integrationDB(t)
	f := mediaSeed(t, pool)
	a := mediaTestApp(t, pool)
	mux := http.NewServeMux()
	a.registerMedia(mux)
	source := mediaAdminSeedSource(t, a, f, "2026-11-13T12:00:00Z")
	cover := mediaAdminPromotedID(t, mediaAdminCall(t, a, mux, "POST", "/api/v1/admin/dishes/media-dish/cover/from-comment-media", []byte(fmt.Sprintf(`{"mediaId":%q}`, source.ID)), true))
	if _, err := pool.Exec(context.Background(), `UPDATE comments SET status='REJECTED' WHERE id=$1`, source.Comment); err != nil {
		t.Fatal(err)
	}
	var sourceStatus, coverStatus string
	if err := pool.QueryRow(context.Background(), `SELECT s.status::text,c.status::text FROM media_assets s CROSS JOIN media_assets c WHERE s.id=$1 AND c.id=$2`, source.ID, cover).Scan(&sourceStatus, &coverStatus); err != nil || sourceStatus != "REJECTED" || coverStatus != "APPROVED" {
		t.Fatal("source review rejection cascaded to independent cover", sourceStatus, coverStatus, err)
	}
	for _, suffix := range []string{"", "/medium", "/thumbnail"} {
		w := mediaRequest(t, mux, "GET", "/api/v1/media/"+cover+suffix, "", nil)
		if w.Code != 200 || mediaMime(w.Body.Bytes()) != "image/webp" {
			t.Fatal("approved promoted cover disappeared after source rejection", suffix, w.Code)
		}
	}
	if w := mediaAdminCall(t, a, mux, "GET", "/api/v1/admin/dishes/media-dish/review-media/"+source.ID+"/preview", nil, true); w.Code != 404 {
		t.Fatal("rejected source preview is still available")
	}
}

func TestMediaAdminIntegrationRejectedOperationsDoNotWriteOrLeaveObjects(t *testing.T) {
	for _, name := range []string{"no-permission", "cross-dish", "missing-display", "invalid-variant", "missing-thumbnail"} {
		t.Run(name, func(t *testing.T) {
			pool := integrationDB(t)
			f := mediaSeed(t, pool)
			a := mediaTestApp(t, pool)
			mux := http.NewServeMux()
			a.registerMedia(mux)
			source := mediaAdminSeedSource(t, a, f, "2026-11-13T12:00:00Z")
			ctx := context.Background()
			if _, err := pool.Exec(ctx, `INSERT INTO dishes(external_id,stall_id,name,price)VALUES('other-dish',$1,'另一道菜',9)`, f.Stall); err != nil {
				t.Fatal(err)
			}
			if name == "missing-display" {
				mediaRemove(a.Config.MediaStorageRoot, source.DisplayKey)
			}
			if name == "missing-thumbnail" {
				mediaRemove(a.Config.MediaStorageRoot, source.ThumbnailKey)
			}
			objectsBefore := mediaAdminObjects(t, a.Config.MediaStorageRoot)
			countBefore := mediaAdminCount(t, pool)
			var response *httptest.ResponseRecorder
			switch name {
			case "no-permission":
				for _, op := range []struct {
					method, path string
					body         []byte
				}{{"GET", "/api/v1/admin/dishes/media-dish/review-media", nil}, {"GET", "/api/v1/admin/dishes/media-dish/review-media/" + source.ID + "/preview", nil}, {"POST", "/api/v1/admin/dishes/media-dish/cover/from-comment-media", []byte(fmt.Sprintf(`{"mediaId":%q}`, source.ID))}} {
					response = mediaAdminCall(t, a, mux, op.method, op.path, op.body, false)
					if response.Code != 403 {
						t.Fatal("ordinary unauthenticated request reached management operation", op.path, response.Code)
					}
				}
			case "cross-dish":
				response = mediaAdminCall(t, a, mux, "POST", "/api/v1/admin/dishes/other-dish/cover/from-comment-media", []byte(fmt.Sprintf(`{"mediaId":%q}`, source.ID)), true)
				if response.Code != 409 || !strings.Contains(response.Body.String(), "REVIEW_MEDIA_NOT_ATTACHABLE") {
					t.Fatal("cross-dish source attached", response.Code, response.Body.String())
				}
				response = mediaAdminCall(t, a, mux, "GET", "/api/v1/admin/dishes/other-dish/review-media/"+source.ID+"/preview", nil, true)
				if response.Code != 404 {
					t.Fatal("cross-dish source preview leaked", response.Code)
				}
			case "missing-display":
				response = mediaAdminCall(t, a, mux, "POST", "/api/v1/admin/dishes/media-dish/cover/from-comment-media", []byte(fmt.Sprintf(`{"mediaId":%q}`, source.ID)), true)
				if response.Code != 409 || !strings.Contains(response.Body.String(), "REVIEW_MEDIA_NOT_AVAILABLE") {
					t.Fatal("missing display promoted", response.Code, response.Body.String())
				}
			case "invalid-variant":
				response = mediaAdminCall(t, a, mux, "GET", "/api/v1/admin/dishes/media-dish/review-media/"+source.ID+"/preview?variant=medium", nil, true)
				if response.Code != 400 || !strings.Contains(response.Body.String(), "INVALID_REVIEW_MEDIA_VARIANT") {
					t.Fatal("invalid preview variant accepted", response.Code, response.Body.String())
				}
			case "missing-thumbnail":
				response = mediaAdminCall(t, a, mux, "GET", "/api/v1/admin/dishes/media-dish/review-media/"+source.ID+"/preview", nil, true)
				if response.Code != 404 {
					t.Fatal("missing thumbnail preview incorrectly succeeded", response.Code)
				}
			}
			if mediaAdminCount(t, pool) != countBefore || !reflect.DeepEqual(objectsBefore, mediaAdminObjects(t, a.Config.MediaStorageRoot)) {
				t.Fatal("rejected management operation mutated media rows or storage")
			}
			var attached int
			if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM dishes WHERE cover_media_id IS NOT NULL`).Scan(&attached); err != nil || attached != 0 {
				t.Fatal("rejected operation changed a dish cover", attached, err)
			}
		})
	}
}

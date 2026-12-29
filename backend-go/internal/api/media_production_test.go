package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMediaETagMatches(t *testing.T) {
	const tag = `"abcdef"`
	for _, tc := range []struct {
		header string
		match  bool
	}{
		{tag, true}, {"W/" + tag, true}, {`"other", W/"abcdef" , "third"`, true},
		{"*", true}, {"w/" + tag, false}, {"W/W/" + tag, false},
		{"abcdef", false}, {"W/ " + tag, false}, {"", false},
	} {
		if got := mediaETagMatches(tc.header, tag); got != tc.match {
			t.Errorf("If-None-Match %q: got %t, want %t", tc.header, got, tc.match)
		}
	}
}

func TestProductionMediaUploadsAndConditionalReads(t *testing.T) {
	ctx := context.Background()
	pool := integrationProductionDB(t)
	f := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	if err := app.DetectSchemaLayout(ctx); err != nil {
		t.Fatal(err)
	}
	h := app.Handler()
	assertion := mediaTestAssertion(app.Config.DirectusBackofficeSharedSecret, map[string]any{
		"version": 1, "userId": "editor", "roleName": "Content Editor", "issuedAt": time.Now().Unix(),
	})
	image := mediaTestPNG(t, 30, 40)
	upload := func(purpose, token, proof string, want int) string {
		t.Helper()
		var form bytes.Buffer
		writer := multipart.NewWriter(&form)
		if err := writer.WriteField("purpose", purpose); err != nil {
			t.Fatal(err)
		}
		part, err := writer.CreateFormFile("file", "food.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(image); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/v1/media/uploads", &form)
		r.Header.Set("Content-Type", writer.FormDataContentType())
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set("X-Directus-Backoffice-Assertion", proof)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s upload: %d %s", purpose, w.Code, w.Body.String())
		}
		if want != 201 {
			return ""
		}
		var response struct{ Data struct{ ID string } }
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || !validUUID(response.Data.ID) {
			t.Fatalf("invalid upload response: %s (%v)", w.Body.String(), err)
		}
		return response.Data.ID
	}
	upload("MEAL_RECORD", "", "", 401)
	upload("STALL_COVER", f.Token, "", 403)
	meal := upload("MEAL_RECORD", f.Token, "", 201)
	cover := upload("STALL_COVER", "", assertion, 201)
	for _, tc := range []struct {
		id, purpose, status, directory, owner string
	}{
		{meal, "MEAL_RECORD", "UPLOADED", "meal-records/", f.User},
		{cover, "STALL_COVER", "APPROVED", "stall-covers/", ""},
	} {
		var owner, key, purpose, status string
		err := pool.QueryRow(ctx, "SELECT COALESCE(owner_user_id::text,''),object_key,purpose::text,status::text FROM media_assets WHERE id=$1", tc.id).
			Scan(&owner, &key, &purpose, &status)
		if err != nil || owner != tc.owner || purpose != tc.purpose || status != tc.status || !strings.HasPrefix(key, tc.directory) {
			t.Fatalf("unexpected upload row: %q %q %q %q (%v)", owner, key, purpose, status, err)
		}
	}
	get := func(id, variant, validator string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", "/api/v1/media/"+id+variant, nil)
		r.Header.Set("If-None-Match", validator)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		cache := "private, no-cache"
		if want == 404 {
			cache = "private, no-store"
		}
		if w.Code != want || w.Header().Get("Cache-Control") != cache || (want == 304 && w.Body.Len() != 0) {
			t.Fatalf("GET %s %q with %q: %d, cache %q, body length %d", id, variant, validator, w.Code, w.Header().Get("Cache-Control"), w.Body.Len())
		}
		return w
	}
	get(meal, "", "*", 404)
	get(cover, "", "*", 404)
	if _, err := pool.Exec(ctx, "UPDATE stalls SET cover_mode='MANUAL',cover_media_id=$1 WHERE id=$2", cover, f.Stall); err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"", "/thumbnail", "/medium"} {
		w := get(cover, variant, "", 200)
		tag := w.Header().Get("ETag")
		if tag != fmt.Sprintf(`"%x"`, sha256.Sum256(w.Body.Bytes())) || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal("invalid public media validators")
		}
		for _, validator := range []string{tag, "W/" + tag, `"other", W/` + tag, "*"} {
			get(cover, variant, validator, 304)
		}
	}
	var mediumKey string
	if err := pool.QueryRow(ctx, "SELECT object_key FROM media_asset_variants WHERE media_id=$1 AND variant='medium'", cover).Scan(&mediumKey); err != nil {
		t.Fatal(err)
	}
	mediaRemove(app.Config.MediaStorageRoot, mediumKey)
	get(cover, "/medium", "*", 404)
	if _, err := pool.Exec(ctx, "DELETE FROM media_asset_variants WHERE media_id=$1 AND variant='medium'", cover); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE media_assets SET mime_type='image/png' WHERE id=$1", cover); err != nil {
		t.Fatal(err)
	}
	display := get(cover, "", "", 200)
	fallback := get(cover, "/medium", "", 200)
	tag := display.Header().Get("ETag")
	if fallback.Header().Get("ETag") != tag || fallback.Header().Get("Content-Type") != "image/png" ||
		get(cover, "/thumbnail", "", 200).Header().Get("Content-Type") != "image/webp" {
		t.Fatal("variant selection picked the wrong bytes or MIME type")
	}
	if _, err := pool.Exec(ctx, "UPDATE stalls SET cover_mode='NONE',cover_media_id=NULL WHERE id=$1", f.Stall); err != nil {
		t.Fatal(err)
	}
	if w := get(cover, "", tag, 404); w.Header().Get("ETag") != "" {
		t.Fatal("revoked asset retained its validator")
	}
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func reviewTestRequest(t *testing.T, h http.Handler, method, path, assertion string, body map[string]any, status int) *httptest.ResponseRecorder {
	t.Helper()
	var input []byte
	if body != nil {
		var err error
		input, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, reviewBase+path, bytes.NewReader(input))
	req.Header.Set("X-Directus-Backoffice-Assertion", assertion)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != status || (status != 404 && w.Header().Get("Cache-Control") != "private, no-store") {
		t.Fatalf("%s %s: status %d, headers %v, body %s; want %d", method, path, w.Code, w.Header(), w.Body, status)
	}
	return w
}

func reviewTestJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestOperationsReview0026Boundary(t *testing.T) {
	app := coreApp(nil)
	legacy := app.Handler()
	app.schemaLayout = SchemaLayout0026
	app.Config.DirectusBackofficeSharedSecret = "review-test-secret"
	h := app.Handler()
	const id = "/10000000-0000-4000-8000-000000000001"
	for _, route := range []struct{ method, path string }{
		{"GET", "/capabilities"}, {"GET", "/summary"}, {"GET", "/comments"}, {"GET", "/comments" + id},
		{"GET", "/comments" + id + "/media" + id}, {"GET", "/submissions" + id + "/matches"}, {"POST", "/comments" + id + "/decision"},
	} {
		reviewTestRequest(t, legacy, route.method, route.path, "", nil, 404)
		reviewTestRequest(t, h, route.method, route.path, "", nil, 403)
	}
	for _, tc := range []struct {
		role, denied        string
		catalog, moderation bool
	}{
		{"Moderator", "submissions", false, true},
		{"Content Editor", "comments", true, false},
		{"Administrator", "", true, true},
	} {
		t.Run(tc.role, func(t *testing.T) {
			proof := operationsTestAssertion(app, tc.role)
			got := reviewTestJSON(t, reviewTestRequest(t, h, "GET", "/capabilities", proof, nil, 200))["data"]
			if !reflect.DeepEqual(got, map[string]any{"catalog": tc.catalog, "moderation": tc.moderation}) {
				t.Fatalf("capabilities = %v", got)
			}
			if tc.denied != "" {
				reviewTestRequest(t, h, "GET", "/"+tc.denied, proof, nil, 403)
			}
		})
	}
	proof := operationsTestAssertion(app, "Administrator")
	reviewTestRequest(t, h, "GET", "/comments/no-uuid", proof, nil, 400)
	reviewTestRequest(t, h, "GET", "/unknown", proof, nil, 400)
	reviewTestRequest(t, h, "GET", "/comments"+id+"/media"+id+"?variant=medium", proof, nil, 400)
	reviewTestRequest(t, h, "GET", "/comments"+id+"/matches", proof, nil, 400)
	reviewTestRequest(t, h, "GET", "/comments?page=10001", proof, nil, 400)
	body := map[string]any{"requestKey": operationsTestActor, "version": strings.Repeat("0", 64), "action": "publish", "note": "Reviewed"}
	for key, value := range map[string]any{"extra": false, "targetId": nil, "entry": map[string]any{"name": "incomplete"}} {
		body[key] = value
		reviewTestRequest(t, h, "POST", "/comments"+id+"/decision", proof, body, 400)
		delete(body, key)
	}

	app.Client = &http.Client{Transport: reviewTestTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Query().Get("fields") != "id,role.*" || r.Header.Get("Authorization") != "Bearer moderator" {
			t.Fatalf("Directus request = %s %v", r.URL, r.Header)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":{"id":"` + operationsTestActor + `","role":{"name":"Moderator"}}}`))}, nil
	})}
	req := httptest.NewRequest("GET", reviewBase+"/capabilities", nil)
	req.Header.Set("Authorization", "Bearer moderator")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != 200 || !reflect.DeepEqual(reviewTestJSON(t, w)["data"], map[string]any{"catalog": false, "moderation": true}) {
		t.Fatalf("bearer capabilities = %d %s", w.Code, w.Body)
	}
	for _, role := range []string{"Content Editor", "Administrator", "Guest"} {
		req := httptest.NewRequest("GET", reviewBase+"/capabilities", nil)
		req.Header.Set("Authorization", "Bearer moderator")
		req.Header.Set("X-Directus-Backoffice-Assertion", mediaTestAssertion(app.Config.DirectusBackofficeSharedSecret, map[string]any{
			"version": 1, "userId": "10000000-0000-4000-8000-000000000099", "roleName": role, "issuedAt": time.Now().Unix(),
		}))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Errorf("conflicting %s assertion: %d %s", role, w.Code, w.Body)
		}
	}
}

type reviewTestTransport func(*http.Request) (*http.Response, error)

func (transport reviewTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return transport(r)
}

func TestOperationsReview0026Workflow(t *testing.T) {
	pool := integrationProductionDB(t)
	fixture := mediaSeed(t, pool)
	ctx := context.Background()
	app := mediaTestApp(t, pool)
	if err := app.DetectSchemaLayout(ctx); err != nil {
		t.Fatal(err)
	}
	mod := operationsTestAssertion(app, "Moderator")
	editor := operationsTestAssertion(app, "Content Editor")
	admin := operationsTestAssertion(app, "Administrator")
	h := app.Handler()
	call := func(method, path, proof string, body map[string]any, status int) map[string]any {
		t.Helper()
		return reviewTestJSON(t, reviewTestRequest(t, h, method, path, proof, body, status))
	}
	object := func(result map[string]any) map[string]any { return result["data"].(map[string]any) }
	const comment = "10000000-0000-4000-8000-000000000001"
	const photo = "10000000-0000-4000-8000-000000000002"
	const lead = "10000000-0000-4000-8000-000000000003"
	catalogPerfExec(t, pool, `CREATE TABLE directus_users (id uuid PRIMARY KEY, first_name text, last_name text);
 INSERT INTO directus_users VALUES ('`+operationsTestActor+`','Review','Staff');`)
	if _, err := pool.Exec(ctx, `INSERT INTO comments(id,user_id,dish_id,rating_snapshot,content,created_at) VALUES
 ($1,$2,$3,4.5,'Oldest',now()-interval '2 days'),(gen_random_uuid(),$2,$3,4,'Newer',now()-interval '1 day')`, comment, fixture.User, fixture.Dish); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO comment_moderation_jobs(comment_id) VALUES($1)", comment); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,thumbnail_object_key,mime_type,size_bytes,purpose,status)
 VALUES($1,$2,'local','media','review.jpg','review-thumb.webp','image/jpeg',4,'COMMENT','PENDING_REVIEW')`, photo, fixture.User); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,0)", comment, photo); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO catalog_leads(id,identity_key,type,name,location_text,stall_id) VALUES($1,'test-dish','DISH','Review Dish','Canteen',$2)", lead, fixture.Stall); err != nil {
		t.Fatal(err)
	}
	for key, data := range map[string]string{"review.jpg": "full", "review-thumb.webp": "thumb"} {
		if err := mediaPut(app.Config.MediaStorageRoot, key, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		proof string
		count int
	}{
		{mod, 4}, {editor, 2}, {admin, 6},
	} {
		summary := object(call("GET", "/summary", tc.proof, nil, 200))
		if len(summary) != tc.count {
			t.Fatalf("summary = %v", summary)
		}
		if tc.proof != editor && summary["comments"] != float64(2) {
			t.Fatalf("summary = %v", summary)
		}
		if tc.proof != mod && summary["leads"] != float64(1) {
			t.Fatalf("summary = %v", summary)
		}
	}
	call("GET", "/summary", "", nil, 403)
	call("GET", "/leads", mod, nil, 403)
	call("GET", "/comments", editor, nil, 403)
	list := call("GET", "/comments?q=media", mod, nil, 200)
	if list["total"] != float64(0) {
		t.Fatalf("filtered queue = %v", list)
	}
	list = call("GET", "/comments", mod, nil, 200)
	rows := list["data"].([]any)
	first := rows[0].(map[string]any)
	if list["total"] != float64(2) || list["page"] != float64(1) || len(rows) != 2 || first["id"] != comment || first["rating_snapshot"] != "4.5" {
		t.Fatalf("queue = %v", list)
	}
	if len(first) != len(reviewFields) {
		t.Fatalf("queue row = %v", first)
	}
	for _, key := range reviewFields {
		if _, ok := first[key]; !ok {
			t.Fatalf("missing review field %s", key)
		}
	}
	if first["name"] != nil || first["review_note"] != nil {
		t.Fatalf("nullable queue fields = %v", first)
	}

	path := "/comments/" + comment
	detail := object(call("GET", path, mod, nil, 200))
	if len(detail["media"].([]any)) != 1 || detail["job"] == nil || detail["context"] != nil || len(detail["activity"].([]any)) != 0 {
		t.Fatalf("detail = %v", detail)
	}
	mediaPath := path + "/media/" + photo
	for _, tc := range []struct{ query, typ, data string }{{"", "image/webp", "thumb"}, {"?variant=display", "image/jpeg", "full"}} {
		preview := reviewTestRequest(t, h, "GET", mediaPath+tc.query, mod, nil, 200)
		if preview.Body.String() != tc.data || preview.Header().Get("Content-Type") != tc.typ || preview.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("preview = %v %s", preview.Header(), preview.Body)
		}
	}
	reviewTestRequest(t, h, "GET", path+"/media/"+lead, mod, nil, 404)

	leadPath := "/leads/" + lead
	matches := call("GET", leadPath+"/matches", editor, nil, 200)["data"].([]any)
	if len(matches) != 1 || matches[0].(map[string]any)["id"] != "media-dish" {
		t.Fatalf("matches = %v", matches)
	}

	decision := map[string]any{"requestKey": mediaNewID(), "version": detail["version"], "action": "publish", "note": "Reviewed"}
	if _, err := pool.Exec(ctx, "UPDATE comment_moderation_jobs SET reason='new evidence',updated_at=now() WHERE comment_id=$1", comment); err != nil {
		t.Fatal(err)
	}
	call("POST", path+"/decision", mod, decision, 409)
	detail = object(call("GET", path, mod, nil, 200))
	decision["version"] = detail["version"]
	result := object(call("POST", path+"/decision", mod, decision, 200))
	if result["status"] != "PUBLISHED" || result["targetId"] != nil || result["note"] != "Reviewed" {
		t.Fatalf("decision = %v", result)
	}
	if replay := object(call("POST", path+"/decision", mod, decision, 200)); replay["replayed"] != true || replay["id"] != comment {
		t.Fatalf("replay = %v", replay)
	}
	var actor string
	if err := pool.QueryRow(ctx, "SELECT actor_id FROM catalog_operations WHERE request_key=$1 AND entity_id=$2", decision["requestKey"], comment).Scan(&actor); err != nil || actor != operationsTestActor {
		t.Fatalf("decision actor = %q, error = %v", actor, err)
	}
	decision["note"] = "Changed request"
	call("POST", path+"/decision", mod, decision, 409)
	var status, jobStatus, mediaStatus string
	if err := pool.QueryRow(ctx, `SELECT c.status,j.status,m.status FROM comments c JOIN comment_moderation_jobs j ON j.comment_id=c.id
 JOIN comment_media l ON l.comment_id=c.id JOIN media_assets m ON m.id=l.media_id WHERE c.id=$1`, comment).Scan(&status, &jobStatus, &mediaStatus); err != nil {
		t.Fatal(err)
	}
	if status != "PUBLISHED" || jobStatus != "CANCELLED" || mediaStatus != "APPROVED" {
		t.Fatalf("committed states = %s %s %s", status, jobStatus, mediaStatus)
	}
	activity := object(call("GET", path, admin, nil, 200))["activity"].([]any)
	if len(activity) != 1 || activity[0].(map[string]any)["actor"] != "Review Staff" {
		t.Fatalf("activity = %v", activity)
	}

	detail = object(call("GET", leadPath, editor, nil, 200))
	decision = map[string]any{"requestKey": mediaNewID(), "version": detail["version"], "action": "include-new", "note": "Catalog checked",
		"entry": map[string]any{"name": "New dish", "category": "Main", "price": 12.50}}
	result = object(call("POST", leadPath+"/decision", editor, decision, 200))
	target, ok := result["targetId"].(string)
	if result["status"] != "INCLUDED" || !ok || !strings.HasPrefix(target, "dish-") {
		t.Fatalf("include-new = %v", result)
	}
	if replay := object(call("POST", leadPath+"/decision", editor, decision, 200)); replay["replayed"] != true || replay["targetId"] != target {
		t.Fatalf("catalog replay = %v", replay)
	}
	var auditActor string
	var triggerKey *string
	if err := pool.QueryRow(ctx, `SELECT a.actor_id,a.request_key FROM catalog_operations a JOIN dishes d ON d.id=a.entity_id
 WHERE d.external_id=$1 AND a.entity_type='dishes' AND a.action='INSERT'`, target).Scan(&auditActor, &triggerKey); err != nil {
		t.Fatal(err)
	}
	if auditActor != operationsTestActor || triggerKey != nil {
		t.Fatalf("catalog insert audit = %s %v", auditActor, triggerKey)
	}
}

func TestOperationsReview0026NodeHashes(t *testing.T) {
	// Expected values come from Node JSON.stringify and createHash.
	const stamp = "2026-12-02 01:00:01.123456+08"
	job := reviewObject{
		{"status", "MANUAL_REVIEW"}, {"decision", nil}, {"risk_level", nil},
		{"reason", "<新证据>&\u2028"}, {"manual_review_reason", nil},
		{"failure_code", nil}, {"updated_at", stamp},
	}
	media := []reviewObject{{
		{"id", "10000000-0000-4000-8000-000000000002"}, {"purpose", "COMMENT"},
		{"status", "PENDING_REVIEW"}, {"deleted_at", nil}, {"updated_at", stamp},
	}}
	const versionHash = "aa64fed8b23ac091ec5ecac33785997429d96045f1cdc02aaf6b3cd4191b5c87"
	if got := catalogHash([]any{"row-md5", job, nil, media}); got != versionHash {
		t.Fatalf("version hash = %s, want %s", got, versionHash)
	}

	input := `{"note":" Reviewed ","action":"include-new","version":"` + strings.Repeat("0", 64) + `",
		"requestKey":"` + operationsTestActor + `","entry":{"name":"New dish","category":"Main","price":12.50}}`
	req := httptest.NewRequest("POST", reviewBase, strings.NewReader(input))
	req.Header.Set("Content-Type", "application/json")
	body, err := parseReviewDecision(req)
	if err != nil {
		t.Fatal(err)
	}
	const requestHash = "259b400b82d8c9aff7b946e7c99b64ba0494af96fa68e23a59952cde4dcb9ba0"
	if got := catalogHash([]any{"leads", "10000000-0000-4000-8000-000000000003", body}); got != requestHash {
		t.Fatalf("request hash = %s, want %s", got, requestHash)
	}
}

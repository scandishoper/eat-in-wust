package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestProductionCatalogLeadLifecycle(t *testing.T) {
	pool := integrationProductionDB(t)
	seed := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	app.schemaLayout = SchemaLayout0026
	app.Config.MealOpenWritesEnabled = true
	handler := app.Handler()
	call := func(method, suffix, body string, status int) string {
		t.Helper()
		var payload []byte
		if body != "" {
			payload = []byte(body)
		}
		result := mediaRequest(t, handler, method, catalogLeadPath+suffix, seed.Token, payload)
		if result.Code != status || result.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s: status %d, headers %v, body %s", method, suffix, result.Code, result.Header(), result.Body)
		}
		return result.Body.String()
	}
	body := func(i int) string {
		return fmt.Sprintf(`{"type":"STALL","name":"窗口 %d","locationText":"食堂","requestKey":"647ff6c0-d556-4bb4-90e6-%012d"}`, i, i)
	}
	created := call("POST", "", body(0), 200)
	var result struct{ Data struct{ ID string } }
	if err := json.Unmarshal([]byte(created), &result); err != nil || !validUUID(result.Data.ID) {
		t.Fatalf("expected lead request UUID, got %s (%v)", created, err)
	}
	reused := strings.Replace(body(0), "000000000000", "000000000099", 1)
	if got := call("POST", "", reused, 200); got != created {
		t.Fatalf("duplicate support returned %s", got)
	}
	for i := 1; i < 5; i++ {
		call("POST", "", body(i), 200)
	}
	if got := call("POST", "", body(5), 429); !strings.Contains(got, "LEAD_DAILY_LIMIT") {
		t.Fatal(got)
	}
	if got := call("POST", "", body(0), 200); got != created {
		t.Fatalf("request replay returned %s", got)
	}
	call("DELETE", "/"+result.Data.ID, "", 200)
	call("DELETE", "/"+result.Data.ID, "", 200)
	if got := call("GET", "?offset=0", "", 200); !strings.Contains(got, `"WITHDRAWN"`) {
		t.Fatal(got)
	}
}

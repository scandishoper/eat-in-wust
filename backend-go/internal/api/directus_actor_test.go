package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDirectusActorRoleSeparation(t *testing.T) {
	app := &App{}
	app.Config.DirectusBackofficeSharedSecret = "test-secret"
	for _, test := range []struct {
		role                string
		catalog, moderation bool
	}{
		{"Moderator", false, true},
		{"Content Editor", true, false},
		{"Administrator", true, true},
		{"", false, false},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		if test.role != "" {
			proof := mediaTestAssertion(app.Config.DirectusBackofficeSharedSecret, map[string]any{"version": 1, "userId": "verified", "roleName": test.role, "issuedAt": time.Now().Unix()})
			r.Header.Set("X-Directus-Backoffice-Assertion", proof)
		}
		for role, allowed := range map[string]bool{"Content Editor": test.catalog, "Moderator": test.moderation} {
			want := ""
			if allowed {
				want = "verified"
			}
			if got := app.resolveDirectusActor(r, role); got != want {
				t.Errorf("%q resolving %q: got %q, want %q", test.role, role, got, want)
			}
		}
	}
}

func TestDirectusAssertionExactClaimNamesAndNumericVersion(t *testing.T) {
	now := time.Now()
	const secret = "assertion-test"
	claims := map[string]any{
		"version": json.Number("1.0"), "userId": "moderator",
		"roleName": "Moderator", "issuedAt": now.Unix(),
	}
	resolve := func() string {
		return directusAssertedActor(mediaTestAssertion(secret, claims), secret, "Moderator", now)
	}
	if got := resolve(); got != "moderator" {
		t.Fatalf("numeric version 1.0 resolved to %q", got)
	}
	for key, alternate := range map[string]string{
		"version": "Version", "userId": "UserId", "roleName": "RoleName", "issuedAt": "IssuedAt",
	} {
		claims[alternate] = claims[key]
		delete(claims, key)
		if got := resolve(); got != "" {
			t.Errorf("alternate claim %q resolved to %q", alternate, got)
		}
		claims[key] = claims[alternate]
		delete(claims, alternate)
	}
	claims["roleName"] = "Guest"
	claims["AdminAccess"] = true
	if got := resolve(); got != "" {
		t.Errorf("alternate admin claim resolved to %q", got)
	}
}

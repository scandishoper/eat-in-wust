package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func directusRoleAllowed(admin bool, name, role string) bool {
	return admin || name == "Administrator" || name == role
}

func directusDataAllowed(data map[string]any, required string) bool {
	role, _ := data["role"].(map[string]any)
	admin, _ := role["admin_access"].(bool)
	name, _ := role["name"].(string)
	return directusRoleAllowed(admin, name, required)
}

func (a *App) resolveDirectusActor(r *http.Request, role string) string {
	if actor := directusAssertedActor(r.Header.Get("X-Directus-Backoffice-Assertion"), a.Config.DirectusBackofficeSharedSecret, role, time.Now()); actor != "" {
		return actor
	}
	data := a.directusUser(r, "id,role.*")
	if !directusDataAllowed(data, role) {
		return ""
	}
	actor, _ := data["id"].(string)
	return actor
}

func setCatalogAudit(ctx context.Context, tx pgx.Tx, actor, requestKey, requestHash string) error {
	_, err := tx.Exec(ctx, `SELECT set_config('app.catalog_actor',$1,true),
 set_config('app.catalog_request_key',$2,true), set_config('app.catalog_request_hash',$3,true)`, actor, requestKey, requestHash)
	return err
}

func directusAssertedActor(value, secret, role string, now time.Time) string {
	id, name, admin := directusAssertion(value, secret, now)
	if directusRoleAllowed(admin, name, role) {
		return id
	}
	return ""
}

func directusAssertion(value, secret string, now time.Time) (id, role string, admin bool) {
	parts := strings.Split(value, ".")
	if len(parts) != 2 || secret == "" {
		return "", "", false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return "", "", false
	}
	data, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", "", false
	}
	var claims map[string]any
	if json.Unmarshal(data, &claims) != nil || claims["version"] != float64(1) {
		return "", "", false
	}
	issuedAt, ok := claims["issuedAt"].(float64)
	age := float64(now.Unix()) - issuedAt
	if !ok || age < -120 || age > 120 {
		return "", "", false
	}
	id, _ = claims["userId"].(string)
	role, _ = claims["roleName"].(string)
	admin, _ = claims["adminAccess"].(bool)
	return id, role, admin
}

func (a *App) directusUser(r *http.Request, fields string) map[string]any {
	auth := r.Header.Get("Authorization")
	parts := strings.Fields(auth)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return nil
	}
	base := a.Config.DirectusInternalURL
	if base == "" {
		base = "http://directus:8055"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(base, "/")+"/users/me?fields="+fields, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", "application/json")
	client := a.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil
	}
	encoded, err := io.ReadAll(io.LimitReader(res.Body, 65537))
	if err != nil || len(encoded) > 65536 {
		return nil
	}
	// Authorization follows the upstream's exact property names and complete
	// JSON document; Go's case-insensitive struct decoder is too permissive here.
	var result map[string]any
	if json.Unmarshal(encoded, &result) != nil {
		return nil
	}
	data, _ := result["data"].(map[string]any)
	return data
}

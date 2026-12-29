package api

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

// Explicit 0026 registrations. ServeMux also answers HEAD for GET handlers.
const production0026Inventory = `
DELETE /api/v1/admin/dishes/{id}/cover
DELETE /api/v1/comments/{id}
DELETE /api/v1/comments/{id}/like
DELETE /api/v1/dishes/{id}/rating
DELETE /api/v1/me/catalog-lead-requests/{id}
DELETE /api/v1/me/meal-records/{id}
DELETE /api/v1/replies/{id}
DELETE /api/v1/replies/{id}/like
GET /api/v1/admin/dishes/{id}/review-media
GET /api/v1/admin/dishes/{id}/review-media/{mediaId}/preview
GET /api/v1/admin/homepage/catalog
GET /api/v1/admin/homepage/scopes
GET /api/v1/admin/homepage/{scope}
GET /api/v1/admin/operations/dishes/{id}/activity
GET /api/v1/admin/operations/locations
GET /api/v1/admin/operations/overview
GET /api/v1/admin/operations/stalls
GET /api/v1/admin/operations/stalls/{id}
GET /api/v1/admin/operations/stalls/{id}/activity
GET /api/v1/admin/operations/stalls/{id}/dishes
GET /api/v1/admin/publishing/announcements
GET /api/v1/admin/publishing/announcements/{id}
GET /api/v1/admin/publishing/insights
GET /api/v1/admin/review/capabilities
GET /api/v1/admin/review/summary
GET /api/v1/admin/review/{kind}
GET /api/v1/admin/review/{kind}/{id}
GET /api/v1/admin/review/{kind}/{id}/matches
GET /api/v1/admin/review/{kind}/{id}/media/{mediaId}
GET /api/v1/announcements
GET /api/v1/announcements/active
GET /api/v1/announcements/{id}
GET /api/v1/canteens
GET /api/v1/canteens/{id}
GET /api/v1/canteens/{id}/floors
GET /api/v1/comments/feed
GET /api/v1/comments/{id}/replies
GET /api/v1/comments/{id}/reply-groups/{groupId}
GET /api/v1/community/posts
GET /api/v1/community/posts/{id}
GET /api/v1/community/profiles/{id}
GET /api/v1/community/profiles/{id}/posts
GET /api/v1/dishes
GET /api/v1/dishes/feed
GET /api/v1/dishes/{id}
GET /api/v1/dishes/{id}/comments
GET /api/v1/dishes/{id}/rating
GET /api/v1/floors
GET /api/v1/floors/{id}
GET /api/v1/home/feed
GET /api/v1/me
GET /api/v1/me/catalog-lead-requests
GET /api/v1/me/catalog-submissions
GET /api/v1/me/comments
GET /api/v1/me/community/posts
GET /api/v1/me/community/profile
GET /api/v1/me/experience
GET /api/v1/me/meal-records
GET /api/v1/me/meal-records/capabilities
GET /api/v1/me/meal-records/media/{id}/{variant}
GET /api/v1/me/meal-records/overview
GET /api/v1/me/meal-records/photos
GET /api/v1/me/meal-records/recent-dishes
GET /api/v1/me/meal-records/recent-foods
GET /api/v1/me/meal-records/summary
GET /api/v1/me/meal-records/{id}
GET /api/v1/me/profile
GET /api/v1/me/ratings
GET /api/v1/me/reply-notifications
GET /api/v1/me/reply-notifications/unread
GET /api/v1/media/{id}
GET /api/v1/media/{id}/medium
GET /api/v1/media/{id}/thumbnail
GET /api/v1/recommendations/random
GET /api/v1/reputation
GET /api/v1/search
GET /api/v1/stalls
GET /api/v1/stalls/feed
GET /api/v1/stalls/{id}
GET /api/v1/stalls/{id}/comments
GET /api/v1/stalls/{id}/dish-rating-summaries
GET /api/v1/stalls/{id}/dishes
GET /api/v1/stalls/{id}/rating-summary
GET /assets/announcements/eat-in-wust-logo-2026.png
GET /health
GET /health/db
POST /api/v1/admin/dishes/{id}/cover/from-comment-media
POST /api/v1/admin/homepage/{scope}/command
POST /api/v1/admin/operations/dishes/{id}/cover/copy
POST /api/v1/admin/operations/stalls
POST /api/v1/admin/operations/stalls/{id}/cover/copy
POST /api/v1/admin/operations/stalls/{id}/dishes
POST /api/v1/admin/publishing/announcements
POST /api/v1/admin/publishing/announcements/{id}/command
POST /api/v1/admin/review/{kind}/{id}/decision
POST /api/v1/auth/logout
POST /api/v1/auth/wechat
POST /api/v1/catalog-submissions
POST /api/v1/comments/reads
POST /api/v1/comments/{id}/replies
POST /api/v1/comments/{id}/reports
POST /api/v1/community/posts
POST /api/v1/dishes/{id}/comments
POST /api/v1/me/catalog-lead-requests
POST /api/v1/me/meal-records
POST /api/v1/me/meal-records/from-comment
POST /api/v1/media/uploads
POST /api/v1/replies/{id}/reports
PUT /api/v1/admin/dishes/{id}/cover
PUT /api/v1/admin/operations/dishes/{id}
PUT /api/v1/admin/operations/dishes/{id}/cover
PUT /api/v1/admin/operations/stalls/{id}
PUT /api/v1/admin/operations/stalls/{id}/cover
PUT /api/v1/comments/{id}/like
PUT /api/v1/dishes/{id}/rating
PUT /api/v1/me/avatar
PUT /api/v1/me/community/profile
PUT /api/v1/me/meal-records/{id}
PUT /api/v1/me/meal-records/{id}/source
PUT /api/v1/me/profile
PUT /api/v1/me/reply-notifications/read-all
PUT /api/v1/me/reply-notifications/{id}/read
PUT /api/v1/replies/{id}/like
`

const disabledProduction0026Inventory = `
POST /api/v1/auth/password/register
POST /api/v1/auth/password/login
GET /api/v1/dish-tags
GET /api/v1/stalls/{id}/pickup-slots
GET /api/v1/preorders/current
GET /api/v1/preorders
POST /api/v1/preorders
GET /api/v1/preorders/{id}
POST /api/v1/preorders/{id}/cancel
GET /api/v1/merchant/stalls/{stallId}
PATCH /api/v1/merchant/stalls/{stallId}
GET /api/v1/merchant/stalls/{stallId}/meal-settings
PATCH /api/v1/merchant/stalls/{stallId}/meal-settings/{mealSession}
GET /api/v1/merchant/stalls/{stallId}/media/{id}
PUT /api/v1/merchant/stalls/{stallId}/cover
GET /api/v1/merchant/stalls/{stallId}/pickup-slots
POST /api/v1/merchant/stalls/{stallId}/pickup-slots
PATCH /api/v1/merchant/stalls/{stallId}/pickup-slots/{slotId}
DELETE /api/v1/merchant/stalls/{stallId}/pickup-slots/{slotId}
GET /api/v1/merchant/stalls/{stallId}/preorders
GET /api/v1/merchant/stalls/{stallId}/preorders/lookup
GET /api/v1/merchant/stalls/{stallId}/preorders/{id}
GET /api/v1/merchant/stalls/{stallId}/stats
POST /api/v1/merchant/stalls/{stallId}/preorders/{id}/accept
POST /api/v1/merchant/stalls/{stallId}/preorders/{id}/start-preparing
POST /api/v1/merchant/stalls/{stallId}/preorders/{id}/ready
POST /api/v1/merchant/stalls/{stallId}/preorders/{id}/settle
POST /api/v1/merchant/stalls/{stallId}/preorders/{id}/reject
POST /api/v1/merchant/stalls/{stallId}/preorders/{id}/no-show
DELETE /api/v1/merchant/stalls/{stallId}/preorders/{id}/no-show
GET /api/v1/merchant/stalls/{stallId}/users/{userId}/stats
GET /api/v1/merchant/stalls/{stallId}/preorders/{id}/payments
POST /api/v1/merchant/stalls/{stallId}/preorders/{id}/payments
GET /api/v1/merchant/stalls/{stallId}/reviews
POST /api/v1/merchant/stalls/{stallId}/reviews/{id}/reply
POST /api/v1/merchant/stalls/{stallId}/reviews/{id}/appeal
GET /api/v1/merchant/stalls/{stallId}/analytics
GET /api/v1/merchant/stalls/{stallId}/dishes
POST /api/v1/merchant/stalls/{stallId}/dishes
PATCH /api/v1/merchant/stalls/{stallId}/dishes/{dishId}
DELETE /api/v1/merchant/stalls/{stallId}/dishes/{dishId}
POST /api/v1/merchant/stalls/{stallId}/dishes/reorder
PATCH /api/v1/merchant/stalls/{stallId}/dishes/{dishId}/supply
PATCH /api/v1/merchant/stalls/{stallId}/dishes/{dishId}/options
GET /api/v1/merchant/stalls/{stallId}/categories
POST /api/v1/merchant/stalls/{stallId}/categories
PATCH /api/v1/merchant/stalls/{stallId}/categories/{id}
DELETE /api/v1/merchant/stalls/{stallId}/categories/{id}
POST /api/v1/merchant/stalls/{stallId}/categories/reorder
GET /api/v1/merchant/stalls/{stallId}/session-closing
POST /api/v1/merchant/stalls/{stallId}/session-closing/close
POST /api/v1/merchant/stalls/{stallId}/session-closing/reopen
POST /api/v1/merchant/stalls/{stallId}/session-closing/losses/{id}/revoke
`

func TestProduction0026RouteInventory(t *testing.T) {
	app := coreApp(nil)
	app.schemaLayout = SchemaLayout0026
	mux := app.routes()

	param := regexp.MustCompile(`\{[^/{}]+\}`)
	canonical := func(pattern string) string { return param.ReplaceAllString(pattern, "{}") }
	seen := map[string]bool{}
	for _, route := range strings.Split(strings.TrimSpace(production0026Inventory), "\n") {
		if seen[route] {
			t.Fatalf("duplicate production route %s", route)
		}
		seen[route] = true
		t.Run(route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			req := httptest.NewRequest(method, param.ReplaceAllString(path, "example"), nil)
			_, pattern := mux.Handler(req)
			if canonical(pattern) != canonical(route) {
				t.Errorf("production route matched %q, want %q", pattern, route)
			}
		})
	}
	if len(seen) != 123 {
		t.Fatalf("production route count = %d, want 123", len(seen))
	}
	for _, route := range strings.Split(strings.TrimSpace(disabledProduction0026Inventory), "\n") {
		t.Run("disabled "+route, func(t *testing.T) {
			method, path, _ := strings.Cut(route, " ")
			req := httptest.NewRequest(method, param.ReplaceAllString(path, "example"), nil)
			_, pattern := mux.Handler(req)
			if pattern != "/" && pattern != "" {
				t.Errorf("disabled route matched %q", pattern)
			}
		})
	}
}

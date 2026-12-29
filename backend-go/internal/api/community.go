package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

const communitySelect = `SELECT c.*, d.external_id AS dish_external_id,
 COALESCE(d.name,c.food_name) AS dish_name,d.price AS dish_price,d.unit AS dish_unit,
 cover.id AS cover_media_id,s.external_id AS stall_external_id,s.name AS stall_name,s.address AS stall_address,
 f.name AS floor_name,ct.external_id AS canteen_external_id,ct.short_name AS canteen_name,
 u.nickname,u.public_profile_id,u.experience AS author_experience,avatar.id AS avatar_media_id
 FROM comments c JOIN users u ON u.id=c.user_id
 LEFT JOIN dishes d ON d.id=COALESCE(c.dish_id,c.related_dish_id)
 LEFT JOIN media_assets cover ON cover.id=d.cover_media_id AND cover.status='APPROVED' AND cover.deleted_at IS NULL
 LEFT JOIN stalls s ON s.id=COALESCE(d.stall_id,c.related_stall_id)
 LEFT JOIN floors f ON f.id=s.floor_id LEFT JOIN canteens ct ON ct.id=f.canteen_id
 LEFT JOIN media_assets avatar ON avatar.id=u.avatar_media_id AND avatar.purpose='AVATAR'
 AND avatar.status='APPROVED' AND avatar.deleted_at IS NULL`

func communityCache(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "private, no-store")
}

func communityProblem(w http.ResponseWriter, r *http.Request, status int, message string) {
	writeError(w, r, status, "BAD_REQUEST", message)
}

func (a *App) communityUser(w http.ResponseWriter, r *http.Request, required bool) (string, bool) {
	user, err := a.sessionUser(r)
	if err != nil {
		discussionError(w, r, err)
		return "", false
	}
	if user == nil {
		if required {
			communityProblem(w, r, 401, "请先登录")
			return "", false
		}
		return "", true
	}
	if required && user.Status != "ACTIVE" {
		communityProblem(w, r, 403, "当前账号不能操作")
		return "", false
	}
	return user.ID, true
}

func mapCommunityPost(row map[string]any, viewer string) map[string]any {
	row["is_mine"] = viewer != "" && row["user_id"] == viewer
	result := commentMapFeed(row)
	stallID := discussionString(row["stall_external_id"])
	result["dishId"] = discussionString(row["dish_external_id"])
	result["stallId"] = stallID
	result["foodName"] = discussionString(row["food_name"])
	if unit, ok := row["dish_unit"].(string); ok {
		result["dishUnit"] = unit
	}
	location := []string{}
	if stallID != "" {
		address := discussionString(row["stall_address"])
		if address != "" {
			location = append(location, address)
		} else {
			if canteen := discussionString(row["canteen_name"]); canteen != "" {
				location = append(location, canteen)
			}
			if floor := discussionString(row["floor_name"]); floor != "" && row["canteen_external_id"] != "canteen-donglanan" {
				location = append(location, floor)
			}
		}
		if name := discussionString(row["stall_name"]); name != "" {
			location = append(location, name)
		}
	}
	result["locationText"] = strings.Join(location, " · ")
	return result
}

func (a *App) communityPosts(w http.ResponseWriter, r *http.Request) {
	a.listCommunityPosts(w, r, "public")
}

func (a *App) ownCommunityPosts(w http.ResponseWriter, r *http.Request) {
	a.listCommunityPosts(w, r, "own")
}

func (a *App) communityProfilePosts(w http.ResponseWriter, r *http.Request) {
	a.listCommunityPosts(w, r, "profile")
}

func (a *App) listCommunityPosts(w http.ResponseWriter, r *http.Request, mode string) {
	communityCache(w)
	var profileID string
	if mode == "profile" {
		var ok bool
		profileID, ok = discussionID(w, r)
		if !ok {
			return
		}
	}
	query := r.URL.Query()
	for _, name := range []string{"kind", "cursor", "dishId", "stallId"} {
		if len(query[name]) > 1 {
			communityProblem(w, r, 400, "分页参数无效")
			return
		}
	}
	kind := "all"
	if query.Has("kind") {
		kind = query.Get("kind")
		if kind != "all" && !communityKind(kind) {
			communityProblem(w, r, 400, "发布类型无效")
			return
		}
	}
	var dishID, stallID any
	if query.Has("dishId") {
		dishID = query.Get("dishId")
	}
	if query.Has("stallId") {
		stallID = query.Get("stallId")
	}
	limit, validLimit := catalogProductionInt(query, "limit", 20, 1, 30)
	if !validLimit || utf16Len(query.Get("dishId")) > 160 || utf16Len(query.Get("stallId")) > 160 {
		communityProblem(w, r, 400, "分页参数无效")
		return
	}
	position, err := discussionReadCursor(query.Get("cursor"))
	if err != nil {
		communityProblem(w, r, 400, "分页参数无效")
		return
	}
	viewer, ok := a.communityUser(w, r, mode == "own")
	if !ok {
		return
	}
	cursorTime, cursorID := discussionCursorArgs(position)
	args := []any{cursorTime, cursorID, kind, dishID, stallID, limit + 1}
	where := discussionPublicRoot
	switch mode {
	case "own":
		where = "c.user_id=$7 AND c.deleted_at IS NULL AND c.status<>'DELETED'"
		args = append(args, viewer)
	case "profile":
		where += " AND u.public_profile_id=$7 AND u.status='ACTIVE' AND u.profile_opened_at IS NOT NULL AND (c.profile_visible OR u.profile_include_history)"
		args = append(args, profileID)
	}
	rows, err := discussionRows(r.Context(), a.DB, communitySelect+" WHERE "+where+`
 AND ($1::timestamptz IS NULL OR (c.created_at,c.id)<($1::timestamptz,$2::uuid))
 AND ($3='all' OR c.community_kind=$3) AND ($4::text IS NULL OR d.external_id=$4)
 AND ($5::text IS NULL OR s.external_id=$5) ORDER BY c.created_at DESC,c.id DESC LIMIT $6`, args...)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	data := map[string]any{}
	if len(rows) > limit {
		rows = rows[:limit]
		data["nextCursor"] = discussionEncodeCursor(rows[limit-1])
	}
	if err = a.discussionAttach(r.Context(), rows, viewer); err != nil {
		discussionError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, mapCommunityPost(row, viewer))
	}
	data["items"] = items
	writeData(w, data)
}

func (a *App) communityPost(w http.ResponseWriter, r *http.Request) {
	communityCache(w)
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	viewer, ok := a.communityUser(w, r, false)
	if !ok {
		return
	}
	rows, err := discussionRows(r.Context(), a.DB, communitySelect+" WHERE c.id=$1 AND (("+discussionPublicRoot+") OR (c.user_id=NULLIF($2,'')::uuid AND c.deleted_at IS NULL))", id, viewer)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	if len(rows) == 0 {
		communityProblem(w, r, 404, "内容已不可见")
		return
	}
	if err = a.discussionAttach(r.Context(), rows, viewer); err != nil {
		discussionError(w, r, err)
		return
	}
	writeData(w, mapCommunityPost(rows[0], viewer))
}

func (a *App) communityProfile(w http.ResponseWriter, r *http.Request) {
	communityCache(w)
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	var profileID, name, avatarID string
	var opened bool
	err := a.DB.QueryRow(r.Context(), `SELECT u.public_profile_id::text,COALESCE(NULLIF(u.nickname,''),'微信用户'),
 COALESCE(a.id::text,''),u.profile_opened_at IS NOT NULL
 FROM users u LEFT JOIN media_assets a ON a.id=u.avatar_media_id AND a.purpose='AVATAR' AND a.status='APPROVED' AND a.deleted_at IS NULL
 WHERE u.public_profile_id=$1 AND u.status='ACTIVE'`, id).Scan(&profileID, &name, &avatarID, &opened)
	if errors.Is(err, pgx.ErrNoRows) {
		communityProblem(w, r, 404, "主页暂不可见")
		return
	}
	if err != nil {
		discussionError(w, r, err)
		return
	}
	avatar := ""
	if avatarID != "" {
		avatar = "/api/v1/media/" + avatarID + "/thumbnail"
	}
	writeData(w, map[string]any{"id": profileID, "displayName": name, "avatarUrl": avatar, "opened": opened})
}

func (a *App) ownCommunityProfile(w http.ResponseWriter, r *http.Request) {
	communityCache(w)
	owner, ok := a.communityUser(w, r, true)
	if !ok {
		return
	}
	var id string
	var opened, history bool
	err := a.DB.QueryRow(r.Context(), `SELECT public_profile_id::text,profile_opened_at IS NOT NULL,profile_include_history FROM users WHERE id=$1`, owner).Scan(&id, &opened, &history)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	writeData(w, map[string]any{"id": id, "opened": opened, "includeHistory": history})
}

func (a *App) updateCommunityProfile(w http.ResponseWriter, r *http.Request) {
	communityCache(w)
	var body struct {
		Opened         *bool `json:"opened"`
		IncludeHistory *bool `json:"includeHistory"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	if body.Opened == nil || body.IncludeHistory == nil {
		communityProblem(w, r, 400, "主页设置无效")
		return
	}
	owner, ok := a.communityUser(w, r, true)
	if !ok {
		return
	}
	_, err := a.DB.Exec(r.Context(), `UPDATE users SET profile_opened_at=CASE WHEN $2 THEN COALESCE(profile_opened_at,now()) ELSE NULL END,profile_include_history=$3 WHERE id=$1`, owner, *body.Opened, *body.IncludeHistory)
	if err != nil {
		discussionError(w, r, err)
		return
	}
	writeData(w, map[string]bool{"updated": true})
}

func communityKind(kind string) bool {
	return kind == "REVIEW" || kind == "MEAL" || kind == "QUESTION"
}

func utf16Len(s string) int {
	n := utf8.RuneCountInString(s)
	for _, r := range s {
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

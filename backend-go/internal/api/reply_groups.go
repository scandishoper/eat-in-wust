package api

import (
	"context"
	"net/http"
	"strings"
)

const visibleDiscussionReply = "r.status='PUBLISHED' AND r.deleted_at IS NULL"

const replyGroupVisible = `(` + visibleDiscussionReply + ` OR EXISTS (
	SELECT 1 FROM comment_replies child WHERE child.branch_root_id=r.id AND child.id<>r.id
	AND child.status='PUBLISHED' AND child.deleted_at IS NULL))`

var replyGroupHeader = strings.Replace(discussionReplySelect0026, "SELECT r.*,", `SELECT r.*,
	(SELECT count(*)::int FROM comment_replies child WHERE child.branch_root_id=r.id AND child.id<>r.id
	AND child.status='PUBLISHED' AND child.deleted_at IS NULL) AS child_count,`, 1)

type replyGroup struct {
	ID         string           `json:"id"`
	Root       map[string]any   `json:"root"`
	Items      []map[string]any `json:"items"`
	ReplyCount int              `json:"replyCount"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

func replyGroupDTO(root map[string]any, children []map[string]any, limit int, userID string) replyGroup {
	result := replyGroup{ID: discussionString(root["id"]), ReplyCount: int(discussionNumber(root["child_count"]))}
	if root["status"] == "PUBLISHED" && root["deleted_at"] == nil {
		result.Root = discussionMapReply(root, userID)
	}
	if len(children) > limit {
		result.NextCursor = discussionEncodeCursor(children[limit-1])
		children = children[:limit]
	}
	result.Items = make([]map[string]any, 0, len(children))
	for _, child := range children {
		result.Items = append(result.Items, discussionMapReply(child, userID))
	}
	return result
}

func (a *App) readReplyGroups(ctx context.Context, id, viewer string, position *discussionCursor, limit int) ([]replyGroup, string) {
	when, cursorID := discussionCursorArgs(position)
	roots, err := discussionRows(ctx, a.DB, replyGroupHeader+` WHERE r.comment_id=$1 AND r.reply_to_reply_id IS NULL
	AND `+discussionPublicRoot+` AND `+replyGroupVisible+`
	AND ($2::timestamptz IS NULL OR (r.created_at,r.id)>($2::timestamptz,$3::uuid))
	ORDER BY r.created_at,r.id LIMIT $4`, id, when, cursorID, limit+1)
	if err != nil {
		panic(err)
	}
	groups := make([]replyGroup, 0, len(roots))
	if len(roots) == 0 {
		return groups, ""
	}
	next := ""
	if len(roots) > limit {
		next = discussionEncodeCursor(roots[limit-1])
		roots = roots[:limit]
	}
	ids := make([]string, 0, len(roots))
	for _, root := range roots {
		ids = append(ids, discussionString(root["id"]))
	}
	children, err := discussionRows(ctx, a.DB, `SELECT preview.* FROM unnest($1::uuid[]) AS branch(id)
	CROSS JOIN LATERAL (`+discussionReplySelect0026+` WHERE r.branch_root_id=branch.id AND r.id<>branch.id
	AND `+visibleDiscussionReply+` AND `+discussionPublicRoot+` ORDER BY r.created_at,r.id LIMIT 3) preview
	ORDER BY preview.created_at,preview.id`, ids)
	if err != nil {
		panic(err)
	}
	if err = attachDiscussionLikes(ctx, a.DB, append(roots, children...), replyLikeTarget, viewer); err != nil {
		panic(err)
	}
	byRoot := make(map[string][]map[string]any, len(roots))
	for _, child := range children {
		key := discussionString(child["branch_root_id"])
		byRoot[key] = append(byRoot[key], child)
	}
	for _, root := range roots {
		groups = append(groups, replyGroupDTO(root, byRoot[discussionString(root["id"])], 2, viewer))
	}
	return groups, next
}

func (a *App) replyBranch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := discussionID(w, r)
	if !ok {
		return
	}
	groupID := r.PathValue("groupId")
	if !validUUID(groupID) {
		writeError(w, r, 400, "BAD_REQUEST", "无效的 ID")
		return
	}
	limit, ok := productionReplyPage(w, r)
	if !ok {
		return
	}
	position, err := discussionReadCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeEngagementError(w, 400, "INVALID_CURSOR", "分页参数无效")
		return
	}
	user, err := a.sessionUser(r)
	if err != nil {
		panic(err)
	}
	viewer := ""
	if user != nil {
		viewer = user.ID
	}
	ctx := r.Context()
	roots, err := discussionRows(ctx, a.DB, replyGroupHeader+` WHERE r.id=$1 AND r.comment_id=$2
	AND r.reply_to_reply_id IS NULL AND `+discussionPublicRoot+` AND `+replyGroupVisible, groupID, id)
	if err != nil {
		panic(err)
	}
	if len(roots) == 0 {
		writeEngagementError(w, 404, "REPLY_GROUP_UNAVAILABLE", "这段讨论已不可见")
		return
	}
	when, cursorID := discussionCursorArgs(position)
	children, err := discussionRows(ctx, a.DB, discussionReplySelect0026+` WHERE r.branch_root_id=$1
	AND r.comment_id=$2 AND r.id<>$1 AND `+visibleDiscussionReply+` AND `+discussionPublicRoot+`
	AND ($3::timestamptz IS NULL OR (r.created_at,r.id)>($3::timestamptz,$4::uuid))
	ORDER BY r.created_at,r.id LIMIT $5`, groupID, id, when, cursorID, limit+1)
	if err != nil {
		panic(err)
	}
	if err = attachDiscussionLikes(ctx, a.DB, append(roots, children...), replyLikeTarget, viewer); err != nil {
		panic(err)
	}
	writeData(w, replyGroupDTO(roots[0], children, limit, viewer))
}

func productionReplyPage(w http.ResponseWriter, r *http.Request) (int, bool) {
	query := r.URL.Query()
	limit, valid := catalogProductionInt(query, "limit", 20, 1, 50)
	for _, key := range []string{"cursor", "ownCursor", "grouped", "focusId"} {
		if values, present := query[key]; present && (len(values) != 1 || len(values[0]) > 512 ||
			key == "grouped" && values[0] != "1" || key == "focusId" && !validUUID(values[0])) {
			writeError(w, r, 400, "BAD_REQUEST", "分页参数无效")
			return 0, false
		}
	}
	if !valid {
		writeError(w, r, 400, "BAD_REQUEST", "分页参数无效")
		return 0, false
	}
	return limit, true
}

package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// All discussion reads share the original comment/media moderation boundary.
const discussionPublicRoot = `c.status='PUBLISHED' AND c.deleted_at IS NULL
 AND NOT EXISTS (SELECT 1 FROM comment_media cm JOIN media_assets m ON m.id=cm.media_id
 WHERE cm.comment_id=c.id AND (m.status<>'APPROVED' OR m.deleted_at IS NOT NULL))`

const discussionReplySelect = `SELECT r.*, u.nickname, avatar.id AS avatar_media_id,
 recipient.nickname AS target_nickname,
 (r.reply_to_reply_id IS NOT NULL AND (target.status<>'PUBLISHED' OR target.deleted_at IS NOT NULL)) AS target_unavailable
 FROM comment_replies r JOIN comments c ON c.id=r.comment_id JOIN users u ON u.id=r.user_id
 LEFT JOIN comment_replies target ON target.id=r.reply_to_reply_id
 JOIN users recipient ON recipient.id=COALESCE(target.user_id,c.user_id)
 LEFT JOIN media_assets avatar ON avatar.id=u.avatar_media_id AND avatar.purpose='AVATAR'
 AND avatar.status='APPROVED' AND avatar.deleted_at IS NULL`

var discussionReplySelect0026 = strings.Replace(discussionReplySelect, "SELECT r.*,",
	"SELECT r.*, c.user_id AS root_user_id, u.public_profile_id,", 1)

func (a *App) discussionReplyQuery() string {
	if a.isProd0026() {
		return discussionReplySelect0026
	}
	return discussionReplySelect
}

type discussionQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

// Optional JSON strings may be absent, but explicit null is not a valid string.
type discussionOptionalText struct {
	Present bool
	Value   string
}

func (value *discussionOptionalText) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		return errors.New("expected string")
	}
	if err := json.Unmarshal(raw, &value.Value); err != nil {
		return err
	}
	value.Present = true
	return nil
}

type discussionMediaIDs []string

func (value *discussionMediaIDs) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		return errors.New("expected media array")
	}
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil {
		return err
	}
	*value = ids
	return nil
}

// JSON conversion preserves PostgreSQL UUID and microsecond timestamp values.
func discussionRows(ctx context.Context, db discussionQuerier, sql string, args ...any) ([]map[string]any, error) {
	rows, err := db.Query(ctx, `SELECT to_jsonb(discussion_row) FROM (`+sql+`) discussion_row`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]map[string]any, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var row map[string]any
		if err := json.Unmarshal(raw, &row); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func discussionString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func discussionNumber(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

func discussionTime(v any) time.Time {
	if t, ok := v.(time.Time); ok {
		return t
	}
	t, _ := time.Parse(time.RFC3339Nano, discussionString(v))
	return t
}

func discussionMillis(v any) int64 {
	t := discussionTime(v)
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func discussionStatus(v any) string {
	switch v {
	case "PUBLISHED":
		return "approved"
	case "REJECTED":
		return "rejected"
	case "DELETED":
		return "deleted"
	default:
		return "pending"
	}
}

func discussionMapReply(row map[string]any, userID string) map[string]any {
	unavailable, _ := row["target_unavailable"].(bool)
	label := discussionString(row["target_nickname"])
	if label == "" {
		label = "微信用户"
	}
	if unavailable {
		label = "已不可见的回复"
	}
	author := discussionString(row["nickname"])
	if author == "" {
		author = "微信用户"
	}
	avatar := ""
	if id := discussionString(row["avatar_media_id"]); id != "" {
		avatar = "/api/v1/media/" + id + "/thumbnail"
	}
	result := map[string]any{
		"id": row["id"], "commentId": row["comment_id"], "content": row["content"],
		"status": discussionStatus(row["status"]), "authorLabel": author,
		"authorAvatarFileId": avatar, "replyToLabel": label, "targetUnavailable": unavailable,
		"isMine":    userID != "" && discussionString(row["user_id"]) == userID,
		"createdAt": discussionMillis(row["created_at"]), "updatedAt": discussionMillis(row["updated_at"]),
	}
	if id := row["reply_to_reply_id"]; id != nil {
		result["replyToReplyId"] = id
	}
	if profileID, exists := row["public_profile_id"]; exists {
		result["authorProfileId"] = discussionString(profileID)
		result["isRootAuthor"] = row["root_user_id"] != nil && row["root_user_id"] == row["user_id"]
		result["likeCount"] = discussionNumber(row["like_count"])
		result["likedByMe"] = row["liked_by_me"] == true
		if branchID := row["branch_root_id"]; branchID != nil {
			result["branchRootId"] = branchID
		}
	}
	return result
}

func discussionError(w http.ResponseWriter, r *http.Request, err error) {
	// The shared recovery logs only an error category and request ID.
	panic(err)
}

type discussionCursor struct {
	Time string `json:"time"`
	ID   string `json:"id"`
}

// Reply cursors keep all PostgreSQL microseconds; millisecond truncation loses rows.
func discussionReadCursor(raw string) (*discussionCursor, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 512 {
		return nil, errors.New("invalid cursor")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	var value discussionCursor
	d := json.NewDecoder(strings.NewReader(string(decoded)))
	d.DisallowUnknownFields()
	if err := d.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if !errors.Is(d.Decode(&trailing), io.EOF) {
		return nil, errors.New("invalid cursor suffix")
	}
	if !validUUID(value.ID) {
		return nil, errors.New("invalid cursor id")
	}
	if _, err := time.Parse(time.RFC3339Nano, value.Time); err != nil {
		return nil, err
	}
	return &value, nil
}

func discussionEncodeCursor(row map[string]any) string {
	t := discussionTime(row["created_at"]).UTC().Format("2006-01-02T15:04:05.000000Z")
	b, _ := json.Marshal(discussionCursor{Time: t, ID: discussionString(row["id"])})
	return base64.RawURLEncoding.EncodeToString(b)
}

func discussionCursorArgs(c *discussionCursor) (any, any) {
	if c == nil {
		return nil, nil
	}
	return c.Time, c.ID
}

func (a *App) discussionPage(w http.ResponseWriter, r *http.Request, defaultLimit, maxLimit int) (int, bool) {
	var limit int
	var valid bool
	if a.isProd0026() {
		limit, valid = catalogProductionInt(r.URL.Query(), "limit", defaultLimit, 1, maxLimit)
	} else {
		var err error
		limit, err = queryInt(r, "limit", defaultLimit, 1, maxLimit)
		valid = err == nil
	}
	if !valid {
		writeError(w, r, 400, "BAD_REQUEST", "分页参数无效")
		return 0, false
	}
	if cursors, present := r.URL.Query()["cursor"]; present && (len(cursors) != 1 || utf8.RuneCountInString(cursors[0]) < 1 || utf8.RuneCountInString(cursors[0]) > 512) {
		writeError(w, r, 400, "BAD_REQUEST", "分页参数无效")
		return 0, false
	}
	return limit, true
}

func discussionID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if !validUUID(id) {
		writeError(w, r, 400, "BAD_REQUEST", "无效的 ID")
		return "", false
	}
	return id, true
}

func discussionReportReason(reason string) bool {
	return reason == "spam" || reason == "misleading" || reason == "inappropriate" || reason == "other"
}

// Batch both media and reply previews so a page does not create N+1 reads.
func (a *App) discussionAttach(ctx context.Context, rows []map[string]any, viewer ...string) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]string, 0, len(rows))
	byID := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		id := discussionString(row["id"])
		ids = append(ids, id)
		byID[id] = row
		row["images"] = []string{}
		row["image_display_urls"] = []string{}
		row["reply_count"] = 0
		row["reply_preview"] = []map[string]any{}
	}
	images, err := discussionRows(ctx, a.DB, `SELECT cm.comment_id, ma.id FROM comment_media cm JOIN media_assets ma ON ma.id=cm.media_id
 WHERE cm.comment_id=ANY($1::uuid[]) AND ma.status='APPROVED' AND ma.deleted_at IS NULL ORDER BY cm.comment_id,cm.sort_order`, ids)
	if err != nil {
		return err
	}
	for _, image := range images {
		row := byID[discussionString(image["comment_id"])]
		id := discussionString(image["id"])
		row["images"] = append(row["images"].([]string), "/api/v1/media/"+id+"/thumbnail")
		row["image_display_urls"] = append(row["image_display_urls"].([]string), "/api/v1/media/"+id)
	}
	if a.isProd0026() {
		userID := ""
		if len(viewer) > 0 {
			userID = viewer[0]
		}
		if err := attachDiscussionLikes(ctx, a.DB, rows, commentLikeTarget, userID); err != nil {
			return err
		}
	}
	previews, err := discussionRows(ctx, a.DB, `WITH ranked AS (`+a.discussionReplyQuery()+`
 WHERE r.comment_id=ANY($1::uuid[]) AND r.status='PUBLISHED' AND r.deleted_at IS NULL AND `+discussionPublicRoot+`
 ), previews AS (SELECT *,count(*) OVER(PARTITION BY comment_id) AS reply_count,
 row_number() OVER(PARTITION BY comment_id ORDER BY created_at ASC,id ASC) AS position FROM ranked)
 SELECT * FROM previews WHERE position<=2 ORDER BY comment_id,created_at,id`, ids)
	if err != nil {
		return err
	}
	for _, preview := range previews {
		row := byID[discussionString(preview["comment_id"])]
		row["reply_count"] = preview["reply_count"]
		row["reply_preview"] = append(row["reply_preview"].([]map[string]any), discussionMapReply(preview, ""))
	}
	return nil
}

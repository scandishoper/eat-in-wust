package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type mediaReviewCursor struct {
	CreatedAt string `json:"createdAt"`
	MediaID   string `json:"mediaId"`
}

func mediaDecodeReviewCursor(raw string) (*mediaReviewCursor, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 512 {
		return nil, errors.New("invalid cursor")
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	var c mediaReviewCursor
	if err = json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if !validUUID(c.MediaID) {
		return nil, errors.New("invalid cursor")
	}
	if _, err = time.Parse(time.RFC3339Nano, c.CreatedAt); err != nil {
		return nil, err
	}
	return &c, nil
}

func mediaValidDish(w http.ResponseWriter, r *http.Request) bool {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || len([]rune(id)) > 160 {
		writeError(w, r, 400, "BAD_REQUEST", "菜品 ID 无效")
		return false
	}
	return true
}

func (a *App) mediaReviewList(w http.ResponseWriter, r *http.Request) {
	if !mediaValidDish(w, r) || !a.mediaRequireManager(w, r) {
		return
	}
	limit, err := queryInt(r, "limit", 36, 1, 60)
	if err != nil {
		writeError(w, r, 400, "INVALID_REVIEW_MEDIA_QUERY", "评价图片查询参数无效")
		return
	}
	cursor, err := mediaDecodeReviewCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, r, 400, "INVALID_REVIEW_MEDIA_CURSOR", "评价图片分页游标无效")
		return
	}
	var before, id any
	if cursor != nil {
		before = cursor.CreatedAt
		id = cursor.MediaID
	}
	rows, err := a.DB.Query(r.Context(), `WITH candidates AS (SELECT DISTINCT ON(m.id) m.id AS media_id,c.id AS comment_id,c.created_at,c.rating_snapshot,COALESCE(NULLIF(BTRIM(u.nickname),''),'微信用户') AS author_label FROM dishes d JOIN comments c ON c.dish_id=d.id AND c.status='PUBLISHED' AND c.deleted_at IS NULL JOIN comment_media l ON l.comment_id=c.id JOIN media_assets m ON m.id=l.media_id AND m.purpose='COMMENT' AND m.status='APPROVED' AND m.deleted_at IS NULL LEFT JOIN users u ON u.id=c.user_id WHERE d.external_id=$1 AND ($2::timestamptz IS NULL OR (c.created_at,m.id)<($2::timestamptz,$3::uuid)) ORDER BY m.id,c.created_at DESC,c.id DESC) SELECT media_id::text,comment_id::text,created_at,rating_snapshot::float8,author_label FROM candidates ORDER BY created_at DESC,media_id DESC LIMIT $4`, r.PathValue("id"), before, id, limit+1)
	if err != nil {
		panic(err)
	}
	defer rows.Close()
	items := []map[string]any{}
	var last mediaReviewCursor
	for rows.Next() {
		var mediaID, commentID, label string
		var created time.Time
		var score float64
		if err = rows.Scan(&mediaID, &commentID, &created, &score, &label); err != nil {
			panic(err)
		}
		items = append(items, map[string]any{"mediaId": mediaID, "commentId": commentID, "createdAt": created.UTC().Format("2006-01-02T15:04:05.000Z"), "ratingSnapshot": score, "authorLabel": label})
		if len(items) <= limit {
			last = mediaReviewCursor{created.UTC().Format(time.RFC3339Nano), mediaID}
		}
	}
	if err = rows.Err(); err != nil {
		panic(err)
	}
	var next any
	if len(items) > limit {
		items = items[:limit]
		b, _ := json.Marshal(last)
		next = base64.RawURLEncoding.EncodeToString(b)
	}
	writeData(w, map[string]any{"items": items, "nextCursor": next})
}

func (a *App) mediaReviewPreview(w http.ResponseWriter, r *http.Request) {
	if !mediaValidDish(w, r) || !a.mediaRequireManager(w, r) {
		return
	}
	id := r.PathValue("mediaId")
	if !validUUID(id) {
		writeError(w, r, 400, "BAD_REQUEST", "媒体 ID 无效")
		return
	}
	variant := r.URL.Query().Get("variant")
	if variant == "" {
		variant = "thumbnail"
	}
	if variant != "thumbnail" && variant != "display" {
		writeError(w, r, 400, "INVALID_REVIEW_MEDIA_VARIANT", "评价图片预览类型无效")
		return
	}
	var key, mime string
	var thumb *string
	err := a.DB.QueryRow(r.Context(), `SELECT m.object_key,m.thumbnail_object_key,m.mime_type FROM dishes d JOIN comments c ON c.dish_id=d.id AND c.status='PUBLISHED' AND c.deleted_at IS NULL JOIN comment_media l ON l.comment_id=c.id JOIN media_assets m ON m.id=l.media_id AND m.purpose='COMMENT' AND m.status='APPROVED' AND m.deleted_at IS NULL WHERE d.external_id=$1 AND m.id=$2 LIMIT 1`, r.PathValue("id"), id).Scan(&key, &thumb, &mime)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, 404, "REVIEW_MEDIA_NOT_FOUND", "评价图片不可用")
		return
	}
	if err != nil {
		panic(err)
	}
	if variant == "thumbnail" && thumb != nil {
		key = *thumb
		mime = "image/webp"
	}
	a.mediaServe(w, r, key, mime, "REVIEW_MEDIA_NOT_FOUND")
}

func (a *App) mediaSetCover(w http.ResponseWriter, r *http.Request) {
	if !mediaValidDish(w, r) || !a.mediaRequireManager(w, r) {
		return
	}
	id, ok := mediaBodyID(w, r)
	if !ok {
		return
	}
	tx, err := a.DB.Begin(r.Context())
	if err != nil {
		panic(err)
	}
	defer tx.Rollback(r.Context())
	var dish string
	err = tx.QueryRow(r.Context(), `SELECT id::text FROM dishes WHERE external_id=$1 FOR UPDATE`, r.PathValue("id")).Scan(&dish)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, 404, "DISH_NOT_FOUND", "菜品不存在")
		return
	}
	if err != nil {
		panic(err)
	}
	var eligible string
	err = tx.QueryRow(r.Context(), `SELECT id::text FROM media_assets WHERE id=$1 AND purpose='DISH_COVER' AND status='APPROVED' AND deleted_at IS NULL FOR SHARE`, id).Scan(&eligible)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, 409, "MEDIA_NOT_ATTACHABLE", "封面图片不可用")
		return
	}
	if err != nil {
		panic(err)
	}
	if _, err = tx.Exec(r.Context(), `UPDATE dishes SET cover_media_id=$1,updated_at=NOW() WHERE id=$2`, id, dish); err != nil {
		panic(err)
	}
	if err = tx.Commit(r.Context()); err != nil {
		panic(err)
	}
	writeData(w, map[string]any{"dishId": r.PathValue("id"), "cover": mediaCoverURLs(id)})
}

func (a *App) mediaDeleteCover(w http.ResponseWriter, r *http.Request) {
	if !mediaValidDish(w, r) || !a.mediaRequireManager(w, r) {
		return
	}
	tag, err := a.DB.Exec(r.Context(), `UPDATE dishes SET cover_media_id=NULL,updated_at=NOW() WHERE external_id=$1`, r.PathValue("id"))
	if err != nil {
		panic(err)
	}
	if tag.RowsAffected() == 0 {
		writeError(w, r, 404, "DISH_NOT_FOUND", "菜品不存在")
		return
	}
	writeData(w, map[string]any{"dishId": r.PathValue("id"), "cover": nil})
}

var errMediaNotAttachable = errors.New("review media not attachable")

func (a *App) mediaPromoteCover(w http.ResponseWriter, r *http.Request) {
	if !mediaValidDish(w, r) || !a.mediaRequireManager(w, r) {
		return
	}
	select {
	case mediaImageSlots <- struct{}{}:
		defer func() { <-mediaImageSlots }()
	default:
		writeError(w, r, 429, "MEDIA_BUSY", "图片处理中，请稍后重试")
		return
	}
	sourceID, ok := mediaBodyID(w, r)
	if !ok {
		return
	}
	var key, commentID string
	err := a.DB.QueryRow(r.Context(), `SELECT m.object_key,c.id::text FROM dishes d JOIN comments c ON c.dish_id=d.id AND c.status='PUBLISHED' AND c.deleted_at IS NULL JOIN comment_media l ON l.comment_id=c.id AND l.media_id=$2 JOIN media_assets m ON m.id=l.media_id AND m.purpose='COMMENT' AND m.status='APPROVED' AND m.deleted_at IS NULL WHERE d.external_id=$1 LIMIT 1`, r.PathValue("id"), sourceID).Scan(&key, &commentID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, 409, "REVIEW_MEDIA_NOT_ATTACHABLE", "该评价图片不能作为此菜品封面")
		return
	}
	if err != nil {
		panic(err)
	}
	input, err := mediaRead(a.Config.MediaStorageRoot, key)
	if err != nil {
		writeError(w, r, 409, "REVIEW_MEDIA_NOT_AVAILABLE", "评价图片文件不可用")
		return
	}
	// A promoted cover gets independent objects so removal or later rejection of
	// its source review cannot remove an editor-approved catalogue image.
	var v mediaVariants
	cfg, _, err := image.DecodeConfig(bytes.NewReader(input))
	if err != nil || int64(cfg.Width)*int64(cfg.Height) > 25_000_000 {
		writeError(w, r, 409, "REVIEW_MEDIA_NOT_AVAILABLE", "评价图片无法处理")
		return
	}
	img, _, err := image.Decode(bytes.NewReader(input))
	if err != nil {
		writeError(w, r, 409, "REVIEW_MEDIA_NOT_AVAILABLE", "评价图片无法处理")
		return
	}
	v.Display = mediaImage{input, cfg.Width, cfg.Height}
	v.Medium, err = mediaEncode(img, 800, 80)
	if err != nil {
		panic(err)
	}
	v.Thumbnail, err = mediaEncode(img, 320, 76)
	if err != nil {
		panic(err)
	}
	// Historical comment media can predate WebP uploads. Preserve already-WebP
	// display bytes; transcode other formats before storing a WebP MIME type.
	if mediaMime(input) != "image/webp" {
		v, err = a.processMediaImage(input)
		if err != nil {
			writeError(w, r, 409, "REVIEW_MEDIA_NOT_AVAILABLE", "评价图片无法处理")
			return
		}
	}
	id, err := a.mediaPersist(r.Context(), "DISH_COVER", "APPROVED", nil, "dish-covers", v, func(tx pgx.Tx, id string) error {
		var dish string
		if e := tx.QueryRow(r.Context(), `SELECT id::text FROM dishes WHERE external_id=$1 FOR UPDATE`, r.PathValue("id")).Scan(&dish); e != nil {
			return e
		}
		var eligible string
		if e := tx.QueryRow(r.Context(), `SELECT m.id::text FROM comments c JOIN comment_media l ON l.comment_id=c.id AND l.media_id=$2 JOIN media_assets m ON m.id=l.media_id WHERE c.dish_id=$1 AND c.status='PUBLISHED' AND c.deleted_at IS NULL AND m.purpose='COMMENT' AND m.status='APPROVED' AND m.deleted_at IS NULL FOR SHARE`, dish, sourceID).Scan(&eligible); errors.Is(e, pgx.ErrNoRows) {
			return errMediaNotAttachable
		} else if e != nil {
			return e
		}
		_, e := tx.Exec(r.Context(), `UPDATE dishes SET cover_media_id=$1,updated_at=NOW() WHERE id=$2`, id, dish)
		return e
	})
	if errors.Is(err, errMediaQuota) {
		writeError(w, r, 507, "MEDIA_QUOTA_EXCEEDED", "媒体存储空间不足")
		return
	}
	if errors.Is(err, errMediaNotAttachable) {
		writeError(w, r, 409, "REVIEW_MEDIA_NOT_ATTACHABLE", "该评价图片不能作为此菜品封面")
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, 404, "DISH_NOT_FOUND", "菜品不存在")
		return
	}
	if err != nil {
		panic(err)
	}
	writeData(w, map[string]any{"dishId": r.PathValue("id"), "sourceCommentId": commentID, "sourceMediaId": sourceID, "cover": mediaCoverURLs(id)})
}

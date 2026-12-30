package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

func (a *App) registerMedia(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/v1/media/uploads", a.mediaUpload)
	for _, variant := range []string{"display", "medium", "thumbnail"} {
		v := variant
		path := "GET /api/v1/media/{id}"
		if v != "display" {
			path += "/" + v
		}
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { a.mediaPublic(w, r, v) })
	}
	mux.HandleFunc("GET /api/v1/me/profile", a.mediaGetProfile)
	mux.HandleFunc("PUT /api/v1/me/profile", a.mediaPutProfile)
	mux.HandleFunc("PUT /api/v1/me/avatar", a.mediaPutAvatar)
	mux.HandleFunc("GET /api/v1/admin/dishes/{id}/review-media", a.mediaReviewList)
	mux.HandleFunc("GET /api/v1/admin/dishes/{id}/review-media/{mediaId}/preview", a.mediaReviewPreview)
	mux.HandleFunc("PUT /api/v1/admin/dishes/{id}/cover", a.mediaSetCover)
	mux.HandleFunc("DELETE /api/v1/admin/dishes/{id}/cover", a.mediaDeleteCover)
	mux.HandleFunc("POST /api/v1/admin/dishes/{id}/cover/from-comment-media", a.mediaPromoteCover)
}

func mediaNewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func mediaCoverURLs(id string) map[string]any {
	return map[string]any{"mediaId": id, "thumbnailUrl": "/api/v1/media/" + id + "/thumbnail", "mediumUrl": "/api/v1/media/" + id + "/medium", "displayUrl": "/api/v1/media/" + id}
}

func mediaStoragePath(root, key string) (string, error) {
	if key == "" || filepath.IsAbs(key) || strings.Contains(key, "\\") {
		return "", errors.New("invalid media key")
	}
	clean := filepath.Clean(key)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("invalid media key")
	}
	// os.OpenRoot below additionally rejects symlink escapes, unlike a lexical
	// prefix test which only protects against literal '..' traversal.
	return clean, nil
}

func mediaRead(root, key string) ([]byte, error) {
	path, err := mediaStoragePath(root, key)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	file, err := dir.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, mediaMaxUpload+1))
}

func mediaPut(root, key string, data []byte) error {
	path, err := mediaStoragePath(root, key)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0750); err != nil {
		return err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = dir.MkdirAll(filepath.Dir(path), 0750); err != nil {
		return err
	}
	f, err := dir.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0640)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	closeErr := f.Close()
	if err != nil {
		_ = dir.Remove(path)
		return err
	}
	if closeErr != nil {
		_ = dir.Remove(path)
	}
	return closeErr
}

func mediaRemove(root, key string) {
	path, err := mediaStoragePath(root, key)
	if err != nil {
		return
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer dir.Close()
	_ = dir.Remove(path)
}

func mediaVariantKeys(key string) (string, string) {
	base := strings.TrimSuffix(key, filepath.Ext(key))
	return base + ".medium.webp", base + ".thumbnail.webp"
}

// ANCHOR(go-directus-authorization): Directus remains the authority for editing
// covers. The signed assertion is accepted only within the existing 120s window.
func mediaVerifyAssertion(value, secret string, now time.Time) bool {
	return directusAssertedActor(value, secret, "Content Editor", now) != ""
}

func (a *App) mediaCanManage(r *http.Request) bool {
	return mediaVerifyAssertion(r.Header.Get("X-Directus-Backoffice-Assertion"), a.Config.DirectusBackofficeSharedSecret, time.Now()) ||
		directusDataAllowed(a.directusUser(r, "role.*"), "Content Editor")
}

func (a *App) mediaRequireManager(w http.ResponseWriter, r *http.Request) bool {
	if a.mediaCanManage(r) {
		return true
	}
	writeError(w, r, 403, "DISH_MANAGEMENT_REQUIRED", "需要菜品管理权限")
	return false
}

func (a *App) mediaUpload(w http.ResponseWriter, r *http.Request) {
	// Bound admission before multipart parsing; queued compressed bodies can
	// otherwise exhaust memory even when image decoding itself is serialized.
	select {
	case mediaImageSlots <- struct{}{}:
		defer func() { <-mediaImageSlots }()
	default:
		writeError(w, r, 429, "MEDIA_BUSY", "图片处理中，请稍后重试")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, mediaMaxUpload+64*1024)
	if err := r.ParseMultipartForm(mediaMaxUpload + 64*1024); err != nil {
		writeError(w, r, 400, "INVALID_IMAGE", "仅支持不超过 5MiB 的 JPEG、PNG 或 WebP 图片")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	fileCount := 0
	for _, files := range r.MultipartForm.File {
		fileCount += len(files)
	}
	if fileCount == 0 {
		writeError(w, r, 400, "MEDIA_REQUIRED", "请选择图片")
		return
	}
	if fileCount != 1 {
		writeError(w, r, 400, "INVALID_IMAGE", "一次只能上传一张图片")
		return
	}
	purposeValues := r.MultipartForm.Value["purpose"]
	if len(purposeValues) != 1 {
		writeError(w, r, 400, "INVALID_PURPOSE", "媒体用途无效")
		return
	}
	purpose := purposeValues[0]
	directories := map[string]string{"COMMENT": "comments", "AVATAR": "avatars", "DISH_COVER": "dish-covers", "CATALOG_SUBMISSION": "catalog-submissions"}
	production := a.schemaLayout == SchemaLayout0026
	if production {
		directories["MEAL_RECORD"] = "meal-records"
		directories["STALL_COVER"] = "stall-covers"
	}
	directory, ok := directories[purpose]
	if !ok {
		writeError(w, r, 400, "INVALID_PURPOSE", "媒体用途无效")
		return
	}
	var owner any
	status := "PENDING_REVIEW"
	if purpose == "DISH_COVER" || purpose == "STALL_COVER" {
		if !a.mediaRequireManager(w, r) {
			return
		}
		status = "APPROVED"
	} else {
		u, ok := a.requireUser(w, r)
		if !ok {
			return
		}
		owner = u.ID
		if purpose == "MEAL_RECORD" {
			status = "UPLOADED"
		}
	}
	var input []byte
	for _, files := range r.MultipartForm.File {
		for _, h := range files {
			f, err := h.Open()
			if err != nil {
				panic(err)
			}
			input, err = io.ReadAll(io.LimitReader(f, mediaMaxUpload+1))
			f.Close()
			if err != nil {
				panic(err)
			}
		}
	}
	variants, err := a.processMediaImage(input)
	if errors.Is(err, errTestImageTooLarge) {
		writeError(w, r, 400, "INVALID_IMAGE", fmt.Sprintf("测试环境限 %d 像素，请缩小图片后重试", a.Config.TestMediaMaxPixels))
		return
	}
	if err != nil {
		writeError(w, r, 400, "INVALID_IMAGE", "图片无法安全处理，请重新选择图片")
		return
	}
	id, err := a.mediaPersist(r.Context(), purpose, status, owner, directory, variants, nil)
	if errors.Is(err, errMediaQuota) {
		writeError(w, r, 507, "MEDIA_QUOTA_EXCEEDED", "媒体存储空间不足")
		return
	}
	if err != nil {
		panic(err)
	}
	writeJSON(w, 201, map[string]any{"data": map[string]any{"id": id, "purpose": purpose, "status": status}})
}

var errMediaQuota = errors.New("media quota exceeded")

// mediaPersist serializes storage accounting and atomically stores both variant
// rows. Files are exclusive-created and compensated on rollback.
func (a *App) mediaPersist(ctx context.Context, purpose, status string, owner any, directory string, v mediaVariants, attach func(pgx.Tx, string) error) (id string, err error) {
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(782347982)"); err != nil {
		return "", err
	}
	var used int64
	err = tx.QueryRow(ctx, `SELECT (SELECT COALESCE(SUM(size_bytes+COALESCE(thumbnail_size_bytes,0)),0) FROM media_assets WHERE status<>'ABANDONED' AND deleted_at IS NULL)+(SELECT COALESCE(SUM(v.size_bytes),0) FROM media_asset_variants v JOIN media_assets m ON m.id=v.media_id WHERE m.status<>'ABANDONED' AND m.deleted_at IS NULL)`).Scan(&used)
	if err != nil {
		return "", err
	}
	additional := int64(len(v.Display.Bytes) + len(v.Medium.Bytes) + len(v.Thumbnail.Bytes))
	if used+additional > a.Config.MediaStorageMaxBytes {
		return "", errMediaQuota
	}
	if err = os.MkdirAll(a.Config.MediaStorageRoot, 0750); err != nil {
		return "", err
	}
	var fs syscall.Statfs_t
	if err = syscall.Statfs(a.Config.MediaStorageRoot, &fs); err != nil {
		return "", err
	}
	if int64(fs.Bavail)*int64(fs.Bsize)-additional < a.Config.MediaStorageMinFreeBytes {
		return "", errMediaQuota
	}
	id = mediaNewID()
	key := fmt.Sprintf("%s/%s/%s.webp", directory, time.Now().UTC().Format("2006/01"), id)
	medium, thumbnail := mediaVariantKeys(key)
	written := []string{}
	commitAttempted := false
	defer func() {
		if err != nil && !commitAttempted {
			for _, k := range written {
				mediaRemove(a.Config.MediaStorageRoot, k)
			}
		}
	}()
	for _, object := range []struct {
		key   string
		bytes []byte
	}{{key, v.Display.Bytes}, {medium, v.Medium.Bytes}, {thumbnail, v.Thumbnail.Bytes}} {
		if err = mediaPut(a.Config.MediaStorageRoot, object.key, object.bytes); err != nil {
			return "", err
		}
		written = append(written, object.key)
	}
	_, err = tx.Exec(ctx, `INSERT INTO media_assets(id,owner_user_id,provider,bucket,object_key,thumbnail_object_key,mime_type,size_bytes,width,height,thumbnail_width,thumbnail_height,thumbnail_size_bytes,purpose,status) VALUES($1,$2,'LOCAL','local',$3,$4,'image/webp',$5,$6,$7,$8,$9,$10,$11,$12)`, id, owner, key, thumbnail, len(v.Display.Bytes), v.Display.Width, v.Display.Height, v.Thumbnail.Width, v.Thumbnail.Height, len(v.Thumbnail.Bytes), purpose, status)
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO media_asset_variants(media_id,variant,object_key,mime_type,size_bytes,width,height) VALUES($1,'medium',$2,'image/webp',$3,$4,$5)`, id, medium, len(v.Medium.Bytes), v.Medium.Width, v.Medium.Height)
	if err != nil {
		return "", err
	}
	if attach != nil {
		if err = attach(tx, id); err != nil {
			return "", err
		}
	}
	// A lost COMMIT acknowledgement does not prove rollback. Keep objects when
	// the commit result is uncertain rather than delete possibly referenced data.
	commitAttempted = true
	err = tx.Commit(ctx)
	return id, err
}

func (a *App) mediaPublic(w http.ResponseWriter, r *http.Request, variant string) {
	id := r.PathValue("id")
	if !validUUID(id) {
		writeError(w, r, 400, "BAD_REQUEST", "媒体 ID 无效")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	var display, mime string
	var thumb, medium *string
	stallCover := ""
	privateFilter := ""
	if a.schemaLayout == SchemaLayout0026 {
		privateFilter = " AND m.purpose <> 'MEAL_RECORD'"
		stallCover = " OR (m.purpose='STALL_COVER' AND EXISTS(SELECT 1 FROM stalls s WHERE s.cover_mode='MANUAL' AND s.cover_media_id=m.id))"
	}
	err := a.DB.QueryRow(r.Context(), `
		SELECT m.object_key,m.thumbnail_object_key,v.object_key,m.mime_type
		FROM media_assets m LEFT JOIN media_asset_variants v ON v.media_id=m.id AND v.variant='medium'
		WHERE m.id=$1 AND m.status='APPROVED' AND m.deleted_at IS NULL`+privateFilter+` AND (
			m.purpose='AVATAR'
			OR (m.purpose='DISH_COVER' AND EXISTS(SELECT 1 FROM dishes d WHERE d.cover_media_id=m.id))
			OR EXISTS(SELECT 1 FROM comment_media l JOIN comments c ON c.id=l.comment_id
				WHERE l.media_id=m.id AND c.status='PUBLISHED' AND c.deleted_at IS NULL)
			`+stallCover+`) LIMIT 1`, id).Scan(&display, &thumb, &medium, &mime)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, 404, "MEDIA_NOT_FOUND", "媒体不可用")
		return
	}
	if err != nil {
		panic(err)
	}
	key := display
	if variant == "thumbnail" && thumb != nil && *thumb != "" {
		key = *thumb
	}
	if variant == "medium" && medium != nil && *medium != "" {
		key = *medium
	}
	if key != display {
		mime = "image/webp"
	}
	data, err := mediaRead(a.Config.MediaStorageRoot, key)
	if err != nil {
		writeError(w, r, 404, "MEDIA_NOT_FOUND", "媒体不可用")
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if a.isProd0026() {
		etag := fmt.Sprintf("\"%x\"", sha256.Sum256(data))
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", etag)
		if mediaETagMatches(strings.Join(r.Header.Values("If-None-Match"), ","), etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", mime)
	w.Write(data)
}

func mediaETagMatches(validators, etag string) bool {
	for validator := range strings.SplitSeq(validators, ",") {
		candidate := strings.TrimPrefix(strings.TrimSpace(validator), "W/")
		if candidate == "*" || candidate == etag {
			return true
		}
	}
	return false
}

func (a *App) mediaServe(w http.ResponseWriter, r *http.Request, key, mime, code string) {
	data, err := mediaRead(a.Config.MediaStorageRoot, key)
	if err != nil {
		writeError(w, r, 404, code, "媒体不可用")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", mime)
	w.Write(data)
}

func (a *App) mediaGetProfile(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var name string
	var updated time.Time
	var media, status *string
	err := a.DB.QueryRow(r.Context(), `SELECT COALESCE(u.nickname,'微信用户'),u.updated_at,m.id::text,m.status::text FROM users u LEFT JOIN media_assets m ON m.id=u.avatar_media_id AND m.deleted_at IS NULL WHERE u.id=$1`, u.ID).Scan(&name, &updated, &media, &status)
	if err != nil {
		panic(err)
	}
	avatar := ""
	if media != nil && status != nil && *status == "APPROVED" {
		avatar = "/api/v1/media/" + *media
	}
	writeData(w, map[string]any{"displayName": name, "avatarFileId": avatar, "updatedAt": updated.UnixMilli()})
}

func (a *App) mediaPutProfile(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DisplayName string `json:"displayName"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	name := strings.TrimSpace(body.DisplayName)
	if n := utf8.RuneCountInString(name); n < 1 || n > 20 {
		writeError(w, r, 400, "BAD_REQUEST", "昵称格式无效")
		return
	}
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	var updated time.Time
	err := a.DB.QueryRow(r.Context(), `UPDATE users SET nickname=$1,updated_at=NOW() WHERE id=$2 RETURNING updated_at`, name, u.ID).Scan(&updated)
	if err != nil {
		panic(err)
	}
	writeData(w, map[string]any{"displayName": name, "avatarFileId": "", "updatedAt": updated.UnixMilli()})
}

func mediaBodyID(w http.ResponseWriter, r *http.Request) (string, bool) {
	var b struct {
		MediaID string `json:"mediaId"`
	}
	if !decodeBody(w, r, &b) {
		return "", false
	}
	if !validUUID(b.MediaID) {
		writeError(w, r, 400, "INVALID_IMAGE", "媒体 ID 无效")
		return "", false
	}
	return b.MediaID, true
}

func (a *App) mediaPutAvatar(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	id, ok := mediaBodyID(w, r)
	if !ok {
		return
	}
	tag, err := a.DB.Exec(r.Context(), `UPDATE users SET avatar_media_id=$1,updated_at=NOW()
 WHERE id=$2 AND EXISTS (SELECT 1 FROM media_assets WHERE id=$1 AND owner_user_id=$2 AND purpose='AVATAR'
 AND status='PENDING_REVIEW' AND deleted_at IS NULL FOR SHARE)`, id, u.ID)
	if err != nil {
		panic(err)
	}
	if tag.RowsAffected() == 0 {
		writeError(w, r, 409, "AVATAR_NOT_ATTACHABLE", "头像尚不可使用")
		return
	}
	writeData(w, map[string]any{"avatarMediaId": id, "avatarUrl": nil, "avatarReviewStatus": "PENDING_REVIEW"})
}

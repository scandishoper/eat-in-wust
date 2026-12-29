package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const announcementLogoPath = "/assets/announcements/eat-in-wust-logo-2026.png"
const announcementSelect = `SELECT slug, revision, title, summary, body, hero_image_url, popup_enabled, show_community_group, published_at FROM announcements`
const announcementPublishedWhere = `status = 'PUBLISHED' AND published_at IS NOT NULL AND published_at <= NOW() AND (starts_at IS NULL OR starts_at <= NOW())`

func announcementDTO(row catalogRow) map[string]any {
	hero := catalogString(row["hero_image_url"])
	if hero == "/images/announcements/eat-in-wust-logo-2026.webp" {
		hero = announcementLogoPath
	}
	published := ""
	if value, ok := row["published_at"].(time.Time); ok {
		published = value.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return map[string]any{
		"id": catalogString(row["slug"]), "version": max(1, catalogNumber(row["revision"])),
		"title": catalogString(row["title"]), "summary": catalogString(row["summary"]), "content": catalogString(row["body"]), "heroImageUrl": hero,
		"popupEnabled": row["popup_enabled"] == true, "showCommunityGroup": row["show_community_group"] == true, "publishedAt": published,
	}
}

func (a *App) registerAnnouncements(mux *http.ServeMux) {
	mux.HandleFunc("GET "+announcementLogoPath, func(w http.ResponseWriter, r *http.Request) {
		// Only this packaged file is public; never expose arbitrary paths in the asset root.
		data, err := os.ReadFile(filepath.Join(a.Config.PublicRoot, "announcements", "eat-in-wust-logo-2026.png"))
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, r, http.StatusNotFound, "ASSET_NOT_FOUND", "未配置公告图片")
			return
		}
		if err != nil {
			catalogFail(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /api/v1/announcements/active", func(w http.ResponseWriter, r *http.Request) {
		rows, err := a.catalogQuery(r, announcementSelect+" WHERE "+announcementPublishedWhere+` AND popup_enabled = TRUE AND (ends_at IS NULL OR ends_at > NOW()) ORDER BY published_at DESC, revision DESC, slug DESC LIMIT 1`)
		if err != nil {
			catalogFail(w, r)
			return
		}
		if len(rows) == 0 {
			writeData(w, nil)
			return
		}
		writeData(w, announcementDTO(rows[0]))
	})
	mux.HandleFunc("GET /api/v1/announcements", func(w http.ResponseWriter, r *http.Request) {
		limit, err := queryInt(r, "limit", 20, 1, 50)
		if err != nil {
			catalogBad(w, r, "Invalid limit")
			return
		}
		rows, err := a.catalogQuery(r, announcementSelect+" WHERE "+announcementPublishedWhere+" ORDER BY published_at DESC, sort_order DESC LIMIT $1", limit)
		if err != nil {
			catalogFail(w, r)
			return
		}
		writeData(w, map[string]any{"items": catalogMaps(rows, announcementDTO)})
	})
	mux.HandleFunc("GET /api/v1/announcements/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !catalogValidID(r.PathValue("id")) {
			catalogBad(w, r, "Invalid id")
			return
		}
		rows, err := a.catalogQuery(r, announcementSelect+" WHERE "+announcementPublishedWhere+" AND slug = $1 LIMIT 1", r.PathValue("id"))
		if err != nil {
			catalogFail(w, r)
			return
		}
		if len(rows) == 0 {
			writeError(w, r, 404, "NOT_FOUND", "公告不存在")
			return
		}
		writeData(w, announcementDTO(rows[0]))
	})
}

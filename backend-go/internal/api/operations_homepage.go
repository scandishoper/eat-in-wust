package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
)

const operationsHomepageBase = "/api/v1/admin/homepage"

func (a *App) registerOperationsHomepage(mux *http.ServeMux) {
	mux.HandleFunc("GET "+operationsHomepageBase+"/scopes", a.catalogPublishingRoute(a.operationsHomepageScopes))
	mux.HandleFunc("GET "+operationsHomepageBase+"/catalog", a.catalogPublishingRoute(a.operationsHomepageCatalog))
	mux.HandleFunc("GET "+operationsHomepageBase+"/{scope}", a.catalogPublishingRoute(a.operationsHomepageDetail))
	mux.HandleFunc("POST "+operationsHomepageBase+"/{scope}/command", a.catalogPublishingRoute(a.operationsHomepageCommand))
}

func homepageDefault(scope string) homepageLayout {
	layout := homepageLayout{RecommendationMode: "INHERIT", DishIDs: []string{}, StallMode: "INHERIT", StallIDs: []string{}}
	if scope == "all" {
		layout.RecommendationMode, layout.StallMode = "AUTO", "DEFAULT"
	}
	return layout
}

func homepageScopeValid(scope string) bool {
	return scope != "" && len(utf16.Encode([]rune(scope))) <= 160
}

func homepageCheckScope(ctx context.Context, tx pgx.Tx, scope string) error {
	if scope == "all" {
		return nil
	}
	var found int
	err := tx.QueryRow(ctx, "SELECT 1 FROM canteens WHERE external_id=$1", scope).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return catalogFailure(404, "食堂不存在")
	}
	return err
}

func (a *App) homepageRead(ctx context.Context, scope string, read func(pgx.Tx) (any, error)) (any, error) {
	if !homepageScopeValid(scope) {
		return nil, catalogFailure(400, "Invalid scope")
	}
	return a.catalogSnapshot(ctx, func(tx pgx.Tx) (any, error) {
		if err := homepageCheckScope(ctx, tx, scope); err != nil {
			return nil, err
		}
		return read(tx)
	})
}

func homepageItems(ctx context.Context, tx pgx.Tx, kind, scope string, ids []string, q string, page int) ([]map[string]any, error) {
	alias, from, extras := "s", "stalls s", ""
	cover, purpose := "CASE WHEN s.cover_mode='MANUAL' THEN s.cover_media_id WHEN s.cover_mode='AUTO' THEN cd.cover_media_id END",
		"CASE WHEN s.cover_mode='MANUAL' THEN 'STALL_COVER' ELSE 'DISH_COVER' END"
	candidates := "LEFT JOIN stall_cover_candidates sc ON sc.stall_id=s.id LEFT JOIN dishes cd ON cd.id=sc.dish_id AND cd.stall_id=s.id AND cd.cover_media_id=sc.media_id"
	if kind == "dishes" {
		alias, from, extras = "d", "dishes d JOIN stalls s ON s.id=d.stall_id", "d.price::text AS price,d.unit,"
		cover, purpose, candidates = "d.cover_media_id", "'DISH_COVER'", ""
	}
	query := `SELECT ` + alias + `.external_id AS id,` + alias + `.name,c.external_id AS canteen_id,c.name AS canteen_name,f.name AS floor_name,
		s.name AS stall_name,s.external_id AS stall_id,` + extras + `m.id AS cover_id FROM ` + from + `
		JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id ` + candidates + `
		LEFT JOIN media_assets m ON m.id=` + cover + ` AND m.purpose::text=` + purpose + ` AND m.status='APPROVED' AND m.deleted_at IS NULL
		WHERE ($1='all' OR c.external_id=$1) AND ($2::text[] IS NULL OR ` + alias + `.external_id=ANY($2::text[]))
		AND ($3='' OR ` + alias + `.name ILIKE '%'||$3||'%' OR ` + alias + `.external_id ILIKE '%'||$3||'%' OR s.name ILIKE '%'||$3||'%')
		ORDER BY ` + alias + `.name,` + alias + `.external_id`
	if page > 0 {
		return catalogRows(ctx, tx, query+" LIMIT 41 OFFSET $4", scope, nil, q, (page-1)*40)
	}
	return catalogRows(ctx, tx, query, scope, ids, q)
}

func (a *App) operationsHomepageScopes(r *http.Request, _ string) (any, error) {
	rows, err := catalogRows(r.Context(), a.DB, "SELECT external_id AS id,name FROM canteens ORDER BY sort_order,name")
	return map[string]any{"data": append([]map[string]any{{"id": "all", "name": "全校默认"}}, rows...)}, err
}

func (a *App) operationsHomepageCatalog(r *http.Request, _ string) (any, error) {
	query := r.URL.Query()
	scope, kind, q := "all", query.Get("kind"), strings.TrimSpace(query.Get("q"))
	if query.Has("scope") {
		scope = query.Get("scope")
	}
	page, err := queryInt(r, "page", 1, 1, 10000)
	if err != nil || (kind != "dishes" && kind != "stalls") || len(utf16.Encode([]rune(q))) > 100 ||
		len(query["q"]) > 1 || len(query["scope"]) > 1 || len(query["kind"]) > 1 {
		return nil, catalogFailure(400, "Invalid catalog query")
	}
	return a.homepageRead(r.Context(), scope, func(tx pgx.Tx) (any, error) {
		rows, err := homepageItems(r.Context(), tx, kind, scope, nil, q, page)
		return map[string]any{"data": rows[:min(40, len(rows))], "hasMore": len(rows) > 40}, err
	})
}

type homepageAdminRow struct {
	ID          string
	Revision    int
	Draft       json.RawMessage
	Published   json.RawMessage
	Previous    json.RawMessage
	PublishedAt *time.Time
}

func homepageAdminLayout(ctx context.Context, tx pgx.Tx, scope string, lock bool) (homepageAdminRow, error) {
	query := "SELECT id::text,revision,draft,published,previous,published_at FROM homepage_layouts WHERE scope_key=$1"
	if lock {
		query += " FOR UPDATE"
	}
	var row homepageAdminRow
	err := tx.QueryRow(ctx, query, scope).Scan(&row.ID, &row.Revision, &row.Draft, &row.Published, &row.Previous, &row.PublishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return row, err
}

func (a *App) operationsHomepageDetail(r *http.Request, _ string) (any, error) {
	ctx, scope := r.Context(), r.PathValue("scope")
	return a.homepageRead(ctx, scope, func(tx pgx.Tx) (any, error) {
		row, err := homepageAdminLayout(ctx, tx, scope, false)
		if err != nil {
			return nil, err
		}
		draft, global := row.Draft, json.RawMessage(nil)
		if draft == nil {
			draft, _ = json.Marshal(homepageDefault(scope))
		}
		err = tx.QueryRow(ctx, "SELECT published FROM homepage_layouts WHERE scope_key='all'").Scan(&global)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if global == nil {
			global, _ = json.Marshal(homepageDefault("all"))
		}
		activity := []map[string]any{}
		if row.ID != "" {
			activity, err = catalogRows(ctx, tx, `SELECT actor_id,action,created_at FROM catalog_operations WHERE entity_type='homepage' AND entity_id=$1 ORDER BY created_at DESC,id DESC LIMIT 10`, row.ID)
			if err != nil {
				return nil, err
			}
		}
		var draftLayout, globalLayout homepageLayout
		if err := json.Unmarshal(draft, &draftLayout); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(global, &globalLayout); err != nil {
			return nil, err
		}
		dishIDs := make([]string, 0, len(draftLayout.DishIDs)+len(globalLayout.DishIDs))
		dishIDs = append(dishIDs, draftLayout.DishIDs...)
		dishIDs = append(dishIDs, globalLayout.DishIDs...)
		dishes, err := homepageItems(ctx, tx, "dishes", "all", dishIDs, "", 0)
		if err != nil {
			return nil, err
		}
		stalls, err := homepageItems(ctx, tx, "stalls", scope, nil, "", 0)
		if err != nil {
			return nil, err
		}
		var publishedAt any
		if row.PublishedAt != nil {
			publishedAt = row.PublishedAt.UTC().Format("2006-01-02T15:04:05.000Z")
		}
		return map[string]any{"data": map[string]any{
			"scope": scope, "version": row.Revision, "draft": draft, "published": row.Published, "global": global,
			"canRestore": row.Previous != nil, "publishedAt": publishedAt, "activity": activity, "dishes": dishes, "stalls": stalls,
		}}, nil
	})
}

type homepageCommand struct {
	Action     string          `json:"action"`
	Version    *int            `json:"version"`
	RequestKey string          `json:"requestKey"`
	Config     json.RawMessage `json:"config,omitempty"`
}

func homepageParseConfig(raw json.RawMessage) (homepageLayout, error) {
	var layout homepageLayout
	invalid := catalogFailure(400, "Invalid homepage configuration")
	if err := decodeJSON(raw, &layout); err != nil {
		return layout, invalid
	}
	switch layout.RecommendationMode {
	case "AUTO", "INHERIT":
		if len(layout.DishIDs) != 0 {
			return layout, invalid
		}
	case "MANUAL", "MIXED":
		if len(layout.DishIDs) == 0 {
			return layout, invalid
		}
	default:
		return layout, invalid
	}
	switch layout.StallMode {
	case "DEFAULT", "INHERIT":
		if len(layout.StallIDs) != 0 {
			return layout, invalid
		}
	case "MANUAL":
	default:
		return layout, invalid
	}
	if !homepageValidSelection(layout.DishIDs, 20) || !homepageValidSelection(layout.StallIDs, 2000) {
		return layout, invalid
	}
	return layout, nil
}

func homepageValidSelection(ids []string, limit int) bool {
	if ids == nil || len(ids) > limit {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !homepageScopeValid(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func homepageValidateSelections(ctx context.Context, tx pgx.Tx, scope string, layout homepageLayout) error {
	if scope == "all" && (layout.RecommendationMode == "INHERIT" || layout.StallMode == "INHERIT") {
		return catalogFailure(400, "全校默认不能继承自身")
	}
	for _, selection := range []struct {
		ids  []string
		from string
	}{
		{layout.DishIDs, "dishes t JOIN stalls s ON s.id=t.stall_id"},
		{layout.StallIDs, "stalls t JOIN stalls s ON s.id=t.id"},
	} {
		if len(selection.ids) == 0 {
			continue
		}
		tag, err := tx.Exec(ctx, "SELECT t.external_id FROM "+selection.from+`
			JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id
			WHERE t.external_id=ANY($1::text[]) AND ($2='all' OR c.external_id=$2) FOR SHARE OF t,s,f,c`, selection.ids, scope)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(selection.ids)) {
			return catalogFailure(400, "所选菜品或窗口已不存在，或不属于当前食堂；请重新核对")
		}
	}
	return nil
}

func (a *App) operationsHomepageCommand(r *http.Request, actor string) (any, error) {
	ctx, scope := r.Context(), r.PathValue("scope")
	var body homepageCommand
	if err := catalogBody(r, &body); err != nil {
		return nil, err
	}
	if !homepageScopeValid(scope) || body.Version == nil || *body.Version < 0 || !validUUID(body.RequestKey) ||
		!slices.Contains([]string{"save", "publish", "restore"}, body.Action) {
		return nil, catalogFailure(400, "Invalid homepage command")
	}
	// Hash the parsed configuration in schema field order, independent of the incoming JSON key order.
	normalized := struct {
		Action     string          `json:"action"`
		Version    int             `json:"version"`
		RequestKey string          `json:"requestKey"`
		Config     *homepageLayout `json:"config,omitempty"`
	}{Action: body.Action, Version: *body.Version, RequestKey: body.RequestKey}
	if body.Config != nil {
		layout, err := homepageParseConfig(body.Config)
		if err != nil {
			return nil, err
		}
		normalized.Config = &layout
	}
	hash := catalogHash([]any{scope, normalized})
	return catalogTx(ctx, a.DB, actor, body.RequestKey, hash, func(tx pgx.Tx) (any, error) {
		if _, err := tx.Exec(ctx, "SET LOCAL statement_timeout='15s'"); err != nil {
			return nil, err
		}
		replay, err := catalogCommandReplay(ctx, tx, actor, body.RequestKey, hash, "同一请求不能用于不同操作")
		if err != nil {
			return nil, err
		}
		if replay != nil {
			return catalogData(replay), nil
		}
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "homepage:"+scope); err != nil {
			return nil, err
		}
		if err := homepageCheckScope(ctx, tx, scope); err != nil {
			return nil, err
		}
		row, err := homepageAdminLayout(ctx, tx, scope, true)
		if err != nil {
			return nil, err
		}
		if row.Revision != *body.Version {
			return nil, catalogFailure(409, "配置已被其他人更新，请重新读取；未覆盖线上内容")
		}
		if (body.Action == "save") != (body.Config != nil) {
			return nil, catalogFailure(400, "保存需提供草稿；发布/恢复只能操作已保存版本")
		}
		if body.Action != "save" && row.ID == "" {
			return nil, catalogFailure(409, "请先保存草稿")
		}
		if body.Action == "restore" && row.Previous == nil {
			return nil, catalogFailure(409, "没有可恢复的上一版")
		}
		return homepageApplyCommand(ctx, tx, actor, scope, body, hash, row, normalized.Config)
	})
}

func homepageApplyCommand(ctx context.Context, tx pgx.Tx, actor, scope string, body homepageCommand, hash string, row homepageAdminRow, config *homepageLayout) (any, error) {
	if body.Action != "save" {
		raw := row.Draft
		if body.Action == "restore" {
			raw = row.Previous
		}
		layout, err := homepageParseConfig(raw)
		if err != nil {
			return nil, err
		}
		config = &layout
	}
	if err := homepageValidateSelections(ctx, tx, scope, *config); err != nil {
		return nil, err
	}
	var before any = json.RawMessage("null")
	if row.ID == "" {
		if err := tx.QueryRow(ctx, "INSERT INTO homepage_layouts(scope_key,draft) VALUES($1,$2) RETURNING id::text", scope, config).Scan(&row.ID); err != nil {
			return nil, err
		}
	} else {
		before = map[string]any{"draft": row.Draft, "published": row.Published, "revision": row.Revision}
	}
	if body.Action == "save" {
		if _, err := tx.Exec(ctx, "UPDATE homepage_layouts SET draft=$2,revision=revision+1,updated_at=now() WHERE id=$1", row.ID, config); err != nil {
			return nil, err
		}
	} else {
		previous := row.Published
		if previous == nil {
			previous, _ = json.Marshal(homepageDefault(scope))
		}
		if _, err := tx.Exec(ctx, `UPDATE homepage_layouts SET previous=$2,published=$3,draft=$3,revision=revision+1,published_at=now(),updated_at=now() WHERE id=$1`, row.ID, previous, config); err != nil {
			return nil, err
		}
	}
	result := map[string]any{"scope": scope, "version": row.Revision + 1, "action": body.Action}
	after := map[string]any{"config": config, "result": result}
	_, err := tx.Exec(ctx, `INSERT INTO catalog_operations(actor_id,entity_type,entity_id,action,before_data,after_data,request_key,request_hash)
		VALUES($1,'homepage',$2,$3,$4,$5,$6,$7)`, actor, row.ID, body.Action, before, after, body.RequestKey, hash)
	return map[string]any{"data": result}, err
}

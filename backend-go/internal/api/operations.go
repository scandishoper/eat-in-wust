package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type catalogErrorResponse struct {
	status  int
	message string
}

func (e catalogErrorResponse) Error() string { return e.message }

func catalogFailure(status int, message string) error {
	return catalogErrorResponse{status, message}
}

func (a *App) catalogRoute(fn func(*http.Request, string) (any, error)) http.HandlerFunc {
	return a.catalogAdminRoute(fn, true)
}

func (a *App) catalogPublishingRoute(fn func(*http.Request, string) (any, error)) http.HandlerFunc {
	return a.catalogAdminRoute(fn, false)
}

func (a *App) catalogAdminRoute(fn func(*http.Request, string) (any, error), denialCode bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor := a.resolveDirectusActor(r, "Content Editor")
		if actor == "" {
			if !denialCode {
				writeJSON(w, 403, map[string]any{"error": map[string]any{"message": "需要管理员或内容编辑权限"}})
				return
			}
			writeJSON(w, 403, map[string]any{"error": map[string]any{"code": "CATALOG_MANAGEMENT_REQUIRED", "message": "需要管理员或内容编辑权限"}})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
		result, err := fn(r, actor)
		if err == nil {
			writeJSON(w, 200, result)
			return
		}
		var failure catalogErrorResponse
		if errors.As(err, &failure) && failure.status < 500 {
			writeError(w, r, failure.status, "BAD_REQUEST", failure.message)
			return
		}
		panic(err)
	}
}

func catalogBody(r *http.Request, target any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return catalogFailure(400, "Expected application/json")
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil || decodeJSON(raw, target) != nil {
		return catalogFailure(400, "Invalid request body")
	}
	return nil
}

func catalogHash(value any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		panic(err)
	}
	// JSON.stringify emits these characters literally. Leave escaped
	// backslashes intact when translating Go's JSON string escapes.
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	var normalized bytes.Buffer
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) {
			switch {
			case bytes.HasPrefix(raw[i:], []byte(`\u2028`)):
				normalized.WriteRune('\u2028')
				i += 5
				continue
			case bytes.HasPrefix(raw[i:], []byte(`\u2029`)):
				normalized.WriteRune('\u2029')
				i += 5
				continue
			default:
				normalized.WriteByte(raw[i])
				i++
			}
		}
		normalized.WriteByte(raw[i])
	}
	sum := sha256.Sum256(normalized.Bytes())
	return hex.EncodeToString(sum[:])
}

func catalogTx(ctx context.Context, db *pgxpool.Pool, actor, key, hash string, fn func(pgx.Tx) (any, error)) (any, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='5s'"); err != nil {
		return nil, err
	}
	if err := setCatalogAudit(ctx, tx, actor, key, hash); err != nil {
		return nil, err
	}
	result, err := fn(tx)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit(ctx)
}

func catalogRows(ctx context.Context, db catalogQuerier, sql string, args ...any) ([]map[string]any, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (map[string]any, error) {
		data, err := pgx.RowToMap(row)
		for k, value := range data {
			data[k] = normalizeCatalogValue(value)
		}
		return data, err
	})
}

func normalizeCatalogValue(value any) any {
	switch v := value.(type) {
	case time.Time:
		return v.UTC().Format("2006-01-02T15:04:05.000Z")
	case [16]byte:
		return catalogString(v)
	default:
		return v
	}
}

func catalogData(data any) map[string]any { return map[string]any{"data": data} }

const opsBase = "/api/v1/admin/operations"
const opsCoverJoin = ` LEFT JOIN stall_cover_candidates sc ON sc.stall_id=s.id
 LEFT JOIN dishes cd ON cd.id=sc.dish_id AND cd.stall_id=s.id AND cd.cover_media_id=sc.media_id
 LEFT JOIN media_assets cm ON cm.id=cd.cover_media_id AND cm.status='APPROVED' AND cm.deleted_at IS NULL AND cm.purpose='DISH_COVER'
 LEFT JOIN media_assets mm ON mm.id=s.cover_media_id AND mm.status='APPROVED' AND mm.deleted_at IS NULL AND mm.purpose='STALL_COVER'`
const opsCoverID = `CASE WHEN s.cover_mode='MANUAL' THEN mm.id WHEN s.cover_mode='AUTO' THEN cm.id END`
const opsStallFrom = ` FROM stalls s JOIN floors f ON f.id=s.floor_id JOIN canteens c ON c.id=f.canteen_id` + opsCoverJoin
const opsStallSelect = `SELECT s.external_id AS id,s.name,s.description,s.address,s.open_time,s.primary_category,s.sort_order,
 s.cover_mode,s.ops_revision,s.updated_at,f.external_id AS floor_id,c.external_id AS canteen_id,
 c.name AS canteen_name,f.name AS floor_name,` + opsCoverID + ` AS cover_id,
 (SELECT count(*)::int FROM dishes d WHERE d.stall_id=s.id) AS dish_count` + opsStallFrom
const opsDishSelect = `SELECT d.external_id AS id,d.name,d.category,d.price::float,d.unit,d.tags,d.description,d.sort_order,
 d.ops_revision,d.updated_at,m.id AS cover_id,s.external_id AS stall_id,s.name AS stall_name
 FROM dishes d JOIN stalls s ON s.id=d.stall_id
 LEFT JOIN media_assets m ON m.id=d.cover_media_id AND m.purpose='DISH_COVER' AND m.status='APPROVED' AND m.deleted_at IS NULL`

func (a *App) registerOperations(mux *http.ServeMux) {
	read := func(path, sql string, single bool) {
		mux.HandleFunc("GET "+opsBase+path, a.catalogRoute(func(r *http.Request, _ string) (any, error) {
			var args []any
			if strings.Contains(path, "{id}") {
				id, err := opsID(r)
				if err != nil {
					return nil, err
				}
				args = append(args, id)
			}
			rows, err := catalogRows(r.Context(), a.DB, sql, args...)
			if err != nil {
				return nil, err
			}
			if single {
				if len(rows) == 0 {
					return nil, catalogFailure(404, "窗口不存在")
				}
				return catalogData(rows[0]), nil
			}
			return catalogData(rows), nil
		}))
	}
	read("/overview", `SELECT
 (SELECT count(*)::int FROM stalls) AS stalls,(SELECT count(*)::int FROM dishes) AS dishes,
 (SELECT count(*)::int FROM stalls s`+opsCoverJoin+` WHERE `+opsCoverID+` IS NULL) AS missing_stall_covers,
 (SELECT count(*)::int FROM dishes d LEFT JOIN media_assets m ON m.id=d.cover_media_id AND m.status='APPROVED' AND m.deleted_at IS NULL WHERE m.id IS NULL) AS missing_dish_covers,
 (SELECT count(*)::int FROM stalls s WHERE NOT EXISTS(SELECT 1 FROM dishes d WHERE d.stall_id=s.id)) AS empty_menus`, true)
	read("/locations", `SELECT f.external_id AS id,f.name,f.level,c.external_id AS canteen_id,c.name AS canteen_name FROM floors f JOIN canteens c ON c.id=f.canteen_id ORDER BY c.sort_order,c.name,f.level`, false)
	read("/stalls/{id}", opsStallSelect+` WHERE s.external_id=$1`, true)
	mux.HandleFunc("GET "+opsBase+"/stalls", a.catalogRoute(a.opsList(false)))
	mux.HandleFunc("GET "+opsBase+"/stalls/{id}/dishes", a.catalogRoute(a.opsList(true)))
	mux.HandleFunc("POST "+opsBase+"/stalls", a.catalogRoute(a.opsWrite("stalls", true)))
	mux.HandleFunc("POST "+opsBase+"/stalls/{id}/dishes", a.catalogRoute(a.opsWrite("dishes", true)))
	for _, table := range []string{"stalls", "dishes"} {
		path := opsBase + "/" + table + "/{id}"
		mux.HandleFunc("PUT "+path, a.catalogRoute(a.opsWrite(table, false)))
		mux.HandleFunc("PUT "+path+"/cover", a.catalogRoute(a.opsCover(table, false)))
		mux.HandleFunc("POST "+path+"/cover/copy", a.catalogRoute(a.opsCover(table, true)))
		read("/"+table+"/{id}/activity", `SELECT a.action,a.created_at,
 COALESCE(NULLIF(concat_ws(' ',u.first_name,u.last_name),''),CASE WHEN a.actor_id IS NULL THEN '其他管理入口' ELSE '内容编辑' END) AS actor,
 a.before_data->>'name' AS old_name,a.after_data->>'name' AS name,
 a.before_data->>'price' AS old_price,a.after_data->>'price' AS price,
 a.before_data->>'cover_media_id' IS DISTINCT FROM a.after_data->>'cover_media_id' AS cover_changed
 FROM catalog_operations a JOIN `+table+` e ON e.id=a.entity_id
 LEFT JOIN directus_users u ON u.id::text=a.actor_id
 WHERE a.entity_type='`+table+`' AND e.external_id=$1 ORDER BY a.created_at DESC,a.id DESC LIMIT 30`, false)
	}
}

func opsText(value string, min, max int) bool {
	n := len(utf16.Encode([]rune(value)))
	return n >= min && n <= max
}

func opsID(r *http.Request) (string, error) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !opsText(id, 1, 160) {
		return "", catalogFailure(400, "Invalid id")
	}
	return id, nil
}

func (a *App) opsList(dishes bool) func(*http.Request, string) (any, error) {
	return func(r *http.Request, _ string) (any, error) {
		query := r.URL.Query()
		q, canteen, floor, category := strings.TrimSpace(query.Get("q")), query.Get("canteen"), query.Get("floor"), query.Get("category")
		state := "all"
		if query.Has("state") {
			state = query.Get("state")
		}
		page, err := queryInt(r, "page", 1, 1, 10000)
		if err != nil || !opsText(q, 0, 100) || !opsText(canteen, 0, 160) || !opsText(floor, 0, 160) ||
			!opsText(category, 0, 30) || (state != "all" && state != "no-cover" && state != "no-menu") {
			return nil, catalogFailure(400, "Invalid query")
		}
		for _, field := range []string{"q", "canteen", "floor", "category", "state"} {
			if len(query[field]) > 1 {
				return nil, catalogFailure(400, "Invalid query")
			}
		}
		where := ` WHERE ($1='' OR s.name ILIKE '%'||$1||'%' OR s.external_id ILIKE '%'||$1||'%' OR EXISTS(SELECT 1 FROM dishes d WHERE d.stall_id=s.id AND d.name ILIKE '%'||$1||'%'))
 AND ($2='' OR c.external_id=$2) AND ($3='' OR f.external_id=$3) AND ($4='' OR s.primary_category::text=$4)
 AND ($5<>'no-cover' OR ` + opsCoverID + ` IS NULL) AND ($5<>'no-menu' OR NOT EXISTS(SELECT 1 FROM dishes d WHERE d.stall_id=s.id))`
		args := []any{q, canteen, floor, category, state}
		selectSQL, countSQL := opsStallSelect+where+` ORDER BY c.sort_order,f.level,s.sort_order,s.name,s.id LIMIT 40 OFFSET $6`, "SELECT count(*)::int"+opsStallFrom+where
		offset := (page - 1) * 40
		if dishes {
			id, err := opsID(r)
			if err != nil {
				return nil, err
			}
			where = ` WHERE s.external_id=$1 AND ($2='' OR d.name ILIKE '%'||$2||'%' OR d.external_id ILIKE '%'||$2||'%') AND ($3<>'no-cover' OR m.id IS NULL)`
			args = []any{id, q, state}
			selectSQL = opsDishSelect + where + ` ORDER BY d.sort_order,d.name,d.id LIMIT 80 OFFSET $4`
			countSQL = "SELECT count(*)::int FROM (" + opsDishSelect + where + ") q"
			offset = (page - 1) * 80
		}
		var total int
		if err := a.DB.QueryRow(r.Context(), countSQL, args...).Scan(&total); err != nil {
			return nil, err
		}
		rows, err := catalogRows(r.Context(), a.DB, selectSQL, append(args, offset)...)
		return map[string]any{"data": rows, "total": total, "page": page}, err
	}
}

type opsStallInput struct {
	Name            string `json:"name"`
	FloorID         string `json:"floorId"`
	PrimaryCategory string `json:"primaryCategory"`
	Description     string `json:"description"`
	Address         string `json:"address"`
	OpenTime        string `json:"openTime"`
	SortOrder       int    `json:"sortOrder"`
}

type opsDishInput struct {
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Price       *float64 `json:"price"`
	Unit        string   `json:"unit"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
	SortOrder   int      `json:"sortOrder"`
}

func opsParseWrite(r *http.Request, table string, create bool) (body any, key string, version int, err error) {
	invalid := catalogFailure(400, "Invalid request body")
	var raw map[string]json.RawMessage
	if err := catalogBody(r, &raw); err != nil {
		return nil, "", 0, err
	}
	if create {
		if json.Unmarshal(raw["requestKey"], &key) != nil || !validUUID(key) {
			return nil, "", 0, invalid
		}
		delete(raw, "requestKey")
	} else {
		if json.Unmarshal(raw["version"], &version) != nil || version <= 0 {
			return nil, "", 0, invalid
		}
		delete(raw, "version")
	}
	body, err = parseOpsEntry(raw, table)
	return body, key, version, err
}

func parseOpsEntry(raw map[string]json.RawMessage, table string) (any, error) {
	invalid := catalogFailure(400, "Invalid request body")
	for _, value := range raw {
		if string(value) == "null" {
			return nil, invalid
		}
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	if table == "stalls" {
		var b opsStallInput
		if decodeJSON(encoded, &b) != nil {
			return nil, invalid
		}
		b.Name, b.FloorID, b.Description = strings.TrimSpace(b.Name), strings.TrimSpace(b.FloorID), strings.TrimSpace(b.Description)
		b.Address, b.OpenTime = strings.TrimSpace(b.Address), strings.TrimSpace(b.OpenTime)
		switch b.PrimaryCategory {
		case "rice", "noodles", "snack", "dessert", "drink", "other":
		default:
			return nil, invalid
		}
		if !opsText(b.Name, 1, 100) || !opsText(b.FloorID, 1, 160) || !opsText(b.Description, 0, 1000) ||
			!opsText(b.Address, 0, 200) || !opsText(b.OpenTime, 0, 200) || b.SortOrder < -10000 || b.SortOrder > 10000 {
			return nil, invalid
		}
		return b, nil
	}
	b := opsDishInput{Unit: "份", Tags: []string{}}
	if decodeJSON(encoded, &b) != nil {
		return nil, invalid
	}
	b.Name, b.Category, b.Unit, b.Description = strings.TrimSpace(b.Name), strings.TrimSpace(b.Category), strings.TrimSpace(b.Unit), strings.TrimSpace(b.Description)
	if !opsText(b.Name, 1, 100) || !opsText(b.Category, 1, 40) || !opsText(b.Unit, 1, 20) ||
		!opsText(b.Description, 0, 1000) || len(b.Tags) > 8 || b.SortOrder < -10000 || b.SortOrder > 10000 ||
		b.Price == nil || *b.Price < 0 || *b.Price > 10000 || math.Abs(*b.Price*100-math.Round(*b.Price*100)) >= 0.00001 {
		return nil, invalid
	}
	if *b.Price == 0 {
		*b.Price = 0
	}
	for i, tag := range b.Tags {
		b.Tags[i] = strings.TrimSpace(tag)
		if !opsText(b.Tags[i], 1, 20) {
			return nil, invalid
		}
	}
	return b, nil
}

func opsRevision(ctx context.Context, tx pgx.Tx, table, externalID string, expected int) (id string, err error) {
	var actual int
	err = tx.QueryRow(ctx, "SELECT id::text,ops_revision FROM "+table+" WHERE external_id=$1 FOR UPDATE", externalID).Scan(&id, &actual)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", catalogFailure(404, "条目不存在")
	}
	if err == nil && actual != expected {
		return "", catalogFailure(409, "内容已被其他操作更新，请重新打开后再保存。你的输入尚未提交。")
	}
	return id, err
}

func opsDuplicate(ctx context.Context, tx pgx.Tx, table, field, parent, name, exclude string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", table+":"+parent+":"+ecmascriptLower(name)); err != nil {
		return err
	}
	var duplicate bool
	err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE "+field+"=$1 AND lower(btrim(name))=lower($2) AND (NULLIF($3,'')::uuid IS NULL OR id<>NULLIF($3,'')::uuid))", parent, name, exclude).Scan(&duplicate)
	if err == nil && duplicate {
		return catalogFailure(409, "该位置已有同名条目，请搜索并编辑已有内容")
	}
	return err
}

func (a *App) opsWrite(table string, create bool) func(*http.Request, string) (any, error) {
	return func(r *http.Request, actor string) (any, error) {
		var externalID string
		if !create || table == "dishes" {
			var err error
			externalID, err = opsID(r)
			if err != nil {
				return nil, err
			}
		}
		body, key, version, err := opsParseWrite(r, table, create)
		if err != nil {
			return nil, err
		}
		var hash string
		if create {
			kind := "stall"
			if table == "dishes" {
				kind = "dish:" + externalID
			}
			hash = catalogHash([]any{kind, body})
		}
		ctx := r.Context()
		return catalogTx(ctx, a.DB, actor, key, hash, func(tx pgx.Tx) (any, error) {
			result := map[string]any{"id": externalID}
			var rowID string
			if create {
				if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "ops:"+actor+":"+key); err != nil {
					return nil, err
				}
				var previousHash, previousID *string
				err := tx.QueryRow(ctx, "SELECT request_hash,after_data->>'external_id' FROM catalog_operations WHERE actor_id=$1 AND request_key=$2", actor, key).Scan(&previousHash, &previousID)
				if err == nil {
					if previousHash == nil || *previousHash != hash {
						return nil, catalogFailure(409, "请求已用于其他内容，请重新打开新增表单")
					}
					return catalogData(map[string]any{"id": previousID, "replayed": true}), nil
				}
				if !errors.Is(err, pgx.ErrNoRows) {
					return nil, err
				}
				prefix := "stall-"
				if table == "dishes" {
					prefix = "dish-"
				}
				result["id"], result["replayed"] = prefix+mediaNewID(), false
			} else {
				var err error
				rowID, err = opsRevision(ctx, tx, table, externalID, version)
				if err != nil {
					return nil, err
				}
			}
			switch b := body.(type) {
			case opsStallInput:
				var floor string
				err := tx.QueryRow(ctx, "SELECT id::text FROM floors WHERE external_id=$1", b.FloorID).Scan(&floor)
				if errors.Is(err, pgx.ErrNoRows) {
					return nil, catalogFailure(400, "请选择有效位置")
				}
				if err != nil {
					return nil, err
				}
				if err := opsDuplicate(ctx, tx, table, "floor_id", floor, b.Name, rowID); err != nil {
					return nil, err
				}
				sql := "UPDATE stalls SET floor_id=$2,name=$3,primary_category=$4,description=$5,address=$6,open_time=$7,sort_order=$8 WHERE id=$1"
				target := any(rowID)
				if create {
					sql = "INSERT INTO stalls(external_id,floor_id,name,primary_category,description,address,open_time,sort_order) VALUES($1,$2,$3,$4,$5,$6,$7,$8)"
					target = result["id"]
				}
				_, err = tx.Exec(ctx, sql, target, floor, b.Name, b.PrimaryCategory, b.Description, b.Address, b.OpenTime, b.SortOrder)
				return catalogData(result), err
			case opsDishInput:
				var stall string
				var err error
				if create {
					err = tx.QueryRow(ctx, "SELECT id::text FROM stalls WHERE external_id=$1 FOR SHARE", externalID).Scan(&stall)
					if errors.Is(err, pgx.ErrNoRows) {
						return nil, catalogFailure(404, "窗口不存在")
					}
				} else {
					err = tx.QueryRow(ctx, "SELECT stall_id::text FROM dishes WHERE id=$1", rowID).Scan(&stall)
				}
				if err != nil {
					return nil, err
				}
				if err := opsDuplicate(ctx, tx, table, "stall_id", stall, b.Name, rowID); err != nil {
					return nil, err
				}
				// The legacy display-price column stores decimal yuan.
				cents := int64(math.Round(*b.Price * 100))
				args := []any{b.Name, b.Category, cents, b.Unit, b.Tags, b.Description, b.SortOrder}
				if create {
					_, err = tx.Exec(ctx, "INSERT INTO dishes(external_id,stall_id,name,category,price,unit,tags,description,sort_order) VALUES($1,$2,$3,$4,$5::bigint::numeric/100,$6,$7,$8,$9)", append([]any{result["id"], stall}, args...)...)
				} else {
					_, err = tx.Exec(ctx, "UPDATE dishes SET name=$2,category=$3,price=$4::bigint::numeric/100,unit=$5,tags=$6,description=$7,sort_order=$8 WHERE id=$1", append([]any{rowID}, args...)...)
				}
				return catalogData(result), err
			default:
				return nil, errors.New("unsupported catalog input")
			}
		})
	}
}

func (a *App) opsCover(table string, copyCover bool) func(*http.Request, string) (any, error) {
	return func(r *http.Request, actor string) (any, error) {
		id, err := opsID(r)
		if err != nil {
			return nil, err
		}
		var body struct {
			Version int             `json:"version"`
			MediaID json.RawMessage `json:"mediaId"`
			Mode    json.RawMessage `json:"mode"`
		}
		if err := catalogBody(r, &body); err != nil {
			return nil, err
		}
		var mediaID *string
		mode := "MANUAL"
		if body.Version <= 0 || json.Unmarshal(body.MediaID, &mediaID) != nil || (mediaID != nil && !validUUID(*mediaID)) ||
			(copyCover && (mediaID == nil || body.Mode != nil)) {
			return nil, catalogFailure(400, "Invalid request body")
		}
		if body.Mode != nil && (string(body.Mode) == "null" || json.Unmarshal(body.Mode, &mode) != nil ||
			(mode != "MANUAL" && mode != "AUTO" && mode != "NONE")) {
			return nil, catalogFailure(400, "Invalid request body")
		}
		if table == "stalls" && ((mode == "MANUAL") != (mediaID != nil)) {
			return nil, catalogFailure(400, "手动封面需要图片；自动或隐藏模式不绑定图片")
		}

		ctx := r.Context()
		purpose, directory := "DISH_COVER", "dish-covers"
		source := `SELECT m.object_key FROM dishes d JOIN comments c ON c.dish_id=d.id
 JOIN comment_media l ON l.comment_id=c.id JOIN media_assets m ON m.id=l.media_id
 WHERE d.external_id=$1 AND m.id=$2 AND m.purpose='COMMENT' AND m.status='APPROVED'
 AND m.deleted_at IS NULL AND c.status='PUBLISHED' AND c.deleted_at IS NULL`
		if table == "stalls" {
			purpose, directory = "STALL_COVER", "stall-covers"
			source = `SELECT m.object_key FROM stalls s JOIN dishes d ON d.stall_id=s.id
 JOIN media_assets m ON m.id=d.cover_media_id WHERE s.external_id=$1 AND m.id=$2
 AND m.purpose='DISH_COVER' AND m.status='APPROVED' AND m.deleted_at IS NULL`
		}
		bind := func(tx pgx.Tx, cover *string) error {
			rowID, err := opsRevision(ctx, tx, table, id, body.Version)
			if err != nil {
				return err
			}
			if copyCover {
				var key string
				err = tx.QueryRow(ctx, source+" FOR SHARE", id, mediaID).Scan(&key)
				if errors.Is(err, pgx.ErrNoRows) {
					return catalogFailure(409, "来源图片已不可见，请重新选择")
				}
			} else if cover != nil {
				var valid string
				err = tx.QueryRow(ctx, "SELECT id::text FROM media_assets WHERE id=$1 AND purpose=$2 AND status='APPROVED' AND deleted_at IS NULL FOR SHARE", cover, purpose).Scan(&valid)
				if errors.Is(err, pgx.ErrNoRows) {
					return catalogFailure(409, "该图片尚不可用作封面")
				}
			}
			if err != nil {
				return err
			}
			if table == "stalls" {
				_, err = tx.Exec(ctx, "UPDATE stalls SET cover_media_id=$2,cover_mode=$3 WHERE id=$1", rowID, cover, mode)
			} else {
				_, err = tx.Exec(ctx, "UPDATE dishes SET cover_media_id=$2 WHERE id=$1", rowID, cover)
			}
			return err
		}
		result := catalogData(map[string]any{"id": id})
		if !copyCover {
			return catalogTx(ctx, a.DB, actor, "", "", func(tx pgx.Tx) (any, error) {
				return result, bind(tx, mediaID)
			})
		}
		var objectKey string
		err = a.DB.QueryRow(ctx, source, id, mediaID).Scan(&objectKey)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, catalogFailure(409, "图片不属于此窗口/菜品，或已不可见")
		}
		if err != nil {
			return nil, err
		}
		select {
		case mediaImageSlots <- struct{}{}:
			defer func() { <-mediaImageSlots }()
		default:
			return nil, catalogFailure(429, "图片处理中，请稍后重试")
		}
		input, err := mediaRead(a.Config.MediaStorageRoot, objectKey)
		if err != nil {
			return nil, err
		}
		variants, err := a.processMediaImage(input)
		if err != nil {
			return nil, catalogFailure(400, "图片无法安全处理，请重新选择图片")
		}
		// A failed bind rolls back the asset and removes the written variants.
		_, err = a.mediaPersist(ctx, purpose, "APPROVED", nil, directory, variants, func(tx pgx.Tx, copiedID string) error {
			if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout='5s'"); err != nil {
				return err
			}
			if err := setCatalogAudit(ctx, tx, actor, "", ""); err != nil {
				return err
			}
			return bind(tx, &copiedID)
		})
		return result, err
	}
}

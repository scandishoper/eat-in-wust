package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
)

type reviewDecisionInput struct {
	RequestKey string  `json:"requestKey"`
	Version    string  `json:"version"`
	Action     string  `json:"action"`
	Note       string  `json:"note"`
	TargetID   *string `json:"targetId,omitempty"`
	Entry      any     `json:"entry,omitempty"`
}

func parseReviewDecision(r *http.Request) (reviewDecisionInput, error) {
	var raw map[string]json.RawMessage
	var body reviewDecisionInput
	invalid := catalogFailure(400, "Invalid request body")
	if err := catalogBody(r, &raw); err != nil {
		return body, err
	}
	for key, value := range raw {
		if string(value) == "null" {
			return body, invalid
		}
		switch key {
		case "requestKey", "version", "action", "note", "targetId", "entry":
		default:
			return body, invalid
		}
	}
	entry := raw["entry"]
	delete(raw, "entry")
	encoded, err := json.Marshal(raw)
	if err != nil {
		return body, err
	}
	if decodeJSON(encoded, &body) != nil {
		return body, invalid
	}
	body.Note = strings.TrimSpace(body.Note)
	if body.TargetID != nil {
		*body.TargetID = strings.TrimSpace(*body.TargetID)
	}
	if !validUUID(body.RequestKey) || !opsText(body.Version, 64, 64) || !opsText(body.Note, 1, 500) || (body.TargetID != nil && !opsText(*body.TargetID, 0, 160)) {
		return body, invalid
	}
	switch body.Action {
	case "publish", "reject", "dismiss", "resolve", "resolve-hide", "include-new", "include-existing", "duplicate", "reviewing", "defer":
	default:
		return body, invalid
	}
	if entry != nil {
		var fields map[string]json.RawMessage
		if json.Unmarshal(entry, &fields) != nil || fields == nil {
			return body, invalid
		}
		body.Entry, err = parseOpsEntry(fields, "stalls")
		if err != nil {
			body.Entry, err = parseOpsEntry(fields, "dishes")
		}
		if err != nil {
			return body, invalid
		}
	}
	return body, nil
}

func reviewReportTarget(kind string) string {
	if kind == "comment-reports" {
		return "comments"
	}
	return "replies"
}

func lockReview(ctx context.Context, tx pgx.Tx, kind, id string) error {
	spec := reviewKinds[kind]
	if kind == "comment-reports" || kind == "reply-reports" {
		var target string
		err := tx.QueryRow(ctx, "SELECT "+spec.subject+"::text FROM "+spec.table+" WHERE id=$1", id).Scan(&target)
		if errors.Is(err, pgx.ErrNoRows) {
			return catalogFailure(404, "举报不存在")
		}
		if err != nil {
			return err
		}
		if err = lockReview(ctx, tx, reviewReportTarget(kind), target); err != nil {
			return err
		}
	}
	if spec.job != "" {
		if _, err := tx.Exec(ctx, "SELECT id FROM "+spec.job+" WHERE "+spec.subject+"=$1 FOR UPDATE", id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "SELECT id FROM "+spec.table+" WHERE id=$1 FOR UPDATE", id); err != nil {
		return err
	}
	if spec.media != "" {
		_, err := tx.Exec(ctx, "SELECT m.id FROM "+spec.media+" l JOIN media_assets m ON m.id=l.media_id WHERE l."+spec.subject+"=$1 ORDER BY m.id FOR UPDATE OF m", id)
		return err
	}
	return nil
}

func (a *App) applyReviewModeration(ctx context.Context, tx pgx.Tx, kind, id, action string, row map[string]any) error {
	spec := reviewKinds[kind]
	current := catalogString(row["status"])
	if row["deleted_at"] != nil || (current != "PENDING_REVIEW" && current != "PUBLISHED") || (action == "publish" && current != "PENDING_REVIEW") {
		return catalogFailure(409, "状态已变化或不允许此操作，请刷新后核对")
	}
	status := "REJECTED"
	if action == "publish" {
		status = "PUBLISHED"
		if kind == "comments" {
			files, err := catalogRows(ctx, tx, `SELECT m.object_key,m.purpose,m.status,m.deleted_at FROM comment_media l JOIN media_assets m ON m.id=l.media_id WHERE l.comment_id=$1`, id)
			if err != nil {
				return err
			}
			for _, file := range files {
				if file["purpose"] != "COMMENT" || file["deleted_at"] != nil || (file["status"] != "PENDING_REVIEW" && file["status"] != "APPROVED") {
					return catalogFailure(409, "存在已拒绝或缺失图片，不能整体发布")
				}
			}
			for _, file := range files {
				if _, err := mediaRead(a.Config.MediaStorageRoot, catalogString(file["object_key"])); err != nil {
					return catalogFailure(409, "有图片文件缺失，不能整体发布")
				}
			}
		} else {
			var root string
			err := tx.QueryRow(ctx, `SELECT c.id::text FROM comments c WHERE c.id=$1 AND c.status='PUBLISHED' AND c.deleted_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM comment_media l JOIN media_assets m ON m.id=l.media_id WHERE l.comment_id=c.id AND (m.status<>'APPROVED' OR m.deleted_at IS NOT NULL)) FOR SHARE OF c`, row["comment_id"]).Scan(&root)
			if errors.Is(err, pgx.ErrNoRows) {
				return catalogFailure(409, "原评价不可见，不能发布回复")
			}
			if err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE "+spec.table+" SET status=$2 WHERE id=$1 AND status=$3", id, status, current); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE "+spec.job+" SET status='CANCELLED',lease_token=NULL,manual_review_reason='HUMAN_REVIEW_COMPLETED',completed_at=now(),updated_at=now() WHERE "+spec.subject+"=$1", id)
	return err
}

func includeReview(ctx context.Context, tx pgx.Tx, kind, actor, requestHash string, row map[string]any, body reviewDecisionInput) (string, error) {
	table, field, prefix := "stalls", "floor_id", "stall-"
	dishes := row["type"] == "DISH"
	if dishes {
		table, field, prefix = "dishes", "stall_id", "dish-"
	}
	parent := catalogString(row[field])
	var target, external string
	if body.Action == "include-existing" {
		if body.TargetID == nil || *body.TargetID == "" {
			return "", catalogFailure(400, "请选择已有目录条目")
		}
		var actual string
		err := tx.QueryRow(ctx, "SELECT id::text,external_id,"+field+"::text FROM "+table+" WHERE external_id=$1 FOR SHARE", *body.TargetID).Scan(&target, &external, &actual)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", catalogFailure(409, "条目与投稿位置不一致")
		}
		if err != nil {
			return "", err
		}
		if (dishes || parent != "") && actual != parent {
			return "", catalogFailure(409, "条目与投稿位置不一致")
		}
	} else {
		var name, sql string
		external = prefix + mediaNewID()
		var args []any
		switch entry := body.Entry.(type) {
		case opsDishInput:
			if !dishes {
				return "", catalogFailure(400, "请核对完整目录资料和单价，不能直接把原始价格文字当作单价")
			}
			var stall string
			err := tx.QueryRow(ctx, "SELECT id::text FROM stalls WHERE id=NULLIF($1,'')::uuid FOR SHARE", parent).Scan(&stall)
			if errors.Is(err, pgx.ErrNoRows) {
				return "", catalogFailure(409, "所属窗口不存在")
			}
			if err != nil {
				return "", err
			}
			name = entry.Name
			sql = "INSERT INTO dishes(external_id,stall_id,name,category,price,unit,tags,description,sort_order) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id::text"
			args = []any{external, parent, name, entry.Category, entry.Price, entry.Unit, entry.Tags, entry.Description, entry.SortOrder}
		case opsStallInput:
			if dishes {
				return "", catalogFailure(400, "请核对完整目录资料和单价，不能直接把原始价格文字当作单价")
			}
			var floor string
			err := tx.QueryRow(ctx, "SELECT id::text FROM floors WHERE external_id=$1 FOR SHARE", entry.FloorID).Scan(&floor)
			if errors.Is(err, pgx.ErrNoRows) {
				return "", catalogFailure(400, "请选择与投稿一致的位置")
			}
			if err != nil {
				return "", err
			}
			if parent != "" && floor != parent {
				return "", catalogFailure(400, "请选择与投稿一致的位置")
			}
			parent, name = floor, entry.Name
			sql = "INSERT INTO stalls(external_id,floor_id,name,primary_category,description,address,open_time,sort_order) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id::text"
			args = []any{external, parent, name, entry.PrimaryCategory, entry.Description, entry.Address, entry.OpenTime, entry.SortOrder}
		default:
			return "", catalogFailure(400, "请核对完整目录资料和单价，不能直接把原始价格文字当作单价")
		}
		if err := opsDuplicate(ctx, tx, table, field, parent, name, ""); err != nil {
			var failure catalogErrorResponse
			if errors.As(err, &failure) {
				return "", catalogFailure(409, "该位置已有同名内容，请查重后关联已有条目")
			}
			return "", err
		}
		// The review record owns the idempotency key. The catalog trigger still records the actor.
		if err := setCatalogAudit(ctx, tx, actor, "", ""); err != nil {
			return "", err
		}
		if err := tx.QueryRow(ctx, sql, args...).Scan(&target); err != nil {
			return "", err
		}
		if err := setCatalogAudit(ctx, tx, actor, body.RequestKey, requestHash); err != nil {
			return "", err
		}
	}
	return updateReviewCatalog(ctx, tx, kind, actor, row, body, target, external, "")
}

func updateReviewCatalog(ctx context.Context, tx pgx.Tx, kind, actor string, row map[string]any, body reviewDecisionInput, target, external, status string) (string, error) {
	sql := "UPDATE " + reviewKinds[kind].table + " SET status=$2,review_note=$3,updated_at=now()"
	args := []any{row["id"], status, body.Note, row["status"]}
	if kind == "submissions" {
		sql += ",reviewed_at=now(),reviewed_by=$5"
		args = append(args, actor)
	}
	if target != "" {
		column := "published_stall_id"
		if row["type"] == "DISH" {
			column = "published_dish_id"
		}
		args[1] = "INCLUDED"
		if kind == "submissions" {
			args[1] = "APPROVED"
		}
		if kind == "submissions" {
			sql += "," + column + "=$6"
		} else {
			sql += "," + column + "=$5"
		}
		args = append(args, target)
	}
	_, err := tx.Exec(ctx, sql+" WHERE id=$1 AND status=$4", args...)
	return external, err
}

func (a *App) applyReviewDecision(ctx context.Context, tx pgx.Tx, kind, id, actor, requestHash string, row map[string]any, body reviewDecisionInput) (any, error) {
	spec := reviewKinds[kind]
	current := catalogString(row["status"])
	switch kind {
	case "comments", "replies":
		if body.Action != "publish" && body.Action != "reject" {
			return nil, catalogFailure(400, "无效审核操作")
		}
		return nil, a.applyReviewModeration(ctx, tx, kind, id, body.Action, row)
	case "comment-reports", "reply-reports":
		if current != "PENDING" || (body.Action != "dismiss" && body.Action != "resolve" && body.Action != "resolve-hide") {
			return nil, catalogFailure(409, "举报已处理或操作无效")
		}
		if body.Action == "resolve-hide" {
			targetKind, targetID := reviewReportTarget(kind), catalogString(row[spec.subject])
			target, _, _, err := loadReviewDetail(ctx, tx, targetKind, targetID)
			if err != nil {
				return nil, err
			}
			if err := a.applyReviewModeration(ctx, tx, targetKind, targetID, "reject", target); err != nil {
				return nil, err
			}
		}
		status := "RESOLVED"
		if body.Action == "dismiss" {
			status = "REJECTED"
		}
		_, err := tx.Exec(ctx, "UPDATE "+spec.table+" SET status=$2,handled_at=now(),handled_by=$3,updated_at=now() WHERE id=$1 AND status='PENDING'", id, status, actor)
		return nil, err
	default:
		if (kind == "submissions" && current != "PENDING_REVIEW") || (kind == "leads" && current == "INCLUDED") {
			return nil, catalogFailure(409, "该资料已处理，请刷新核对")
		}
		if body.Action == "include-new" || body.Action == "include-existing" {
			return includeReview(ctx, tx, kind, actor, requestHash, row, body)
		}
		statuses := map[string]string{"reviewing": "REVIEWING", "defer": "DEFERRED"}
		if kind == "submissions" {
			statuses = map[string]string{"reject": "REJECTED", "duplicate": "DUPLICATE"}
		}
		status := statuses[body.Action]
		if status == "" {
			return nil, catalogFailure(400, "无效收录操作")
		}
		_, err := updateReviewCatalog(ctx, tx, kind, actor, row, body, "", "", status)
		return nil, err
	}
}

func (a *App) reviewDecision(_ http.ResponseWriter, r *http.Request, staff reviewStaff) (any, error) {
	body, err := parseReviewDecision(r)
	if err != nil {
		return nil, err
	}
	ctx := r.Context()
	kind, id := r.PathValue("kind"), r.PathValue("id")
	actor := staff.actor
	hash := catalogHash([]any{kind, id, body})
	return catalogTx(ctx, a.DB, actor, body.RequestKey, hash, func(tx pgx.Tx) (any, error) {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "review:"+actor+":"+body.RequestKey); err != nil {
			return nil, err
		}
		var storedHash *string
		var previous map[string]any
		err := tx.QueryRow(ctx, "SELECT request_hash,after_data FROM catalog_operations WHERE actor_id=$1 AND request_key=$2", actor, body.RequestKey).Scan(&storedHash, &previous)
		if err == nil {
			if storedHash == nil || *storedHash != hash {
				return nil, catalogFailure(409, "该请求编号已用于其他操作，请重新打开")
			}
			previous["replayed"] = true
			return catalogData(previous), nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if err := lockReview(ctx, tx, kind, id); err != nil {
			return nil, err
		}
		row, _, version, err := loadReviewDetail(ctx, tx, kind, id)
		if err != nil {
			return nil, err
		}
		if version != body.Version {
			return nil, catalogFailure(409, "资料、审核结果或图片状态已变化，请重新打开核对")
		}
		target, err := a.applyReviewDecision(ctx, tx, kind, id, actor, hash, row, body)
		if err != nil {
			return nil, err
		}
		var status string
		if err := tx.QueryRow(ctx, "SELECT status FROM "+reviewKinds[kind].table+" WHERE id=$1", id).Scan(&status); err != nil {
			return nil, err
		}
		result := map[string]any{"id": id, "status": status, "targetId": target, "note": body.Note}
		_, err = tx.Exec(ctx, `INSERT INTO catalog_operations(actor_id,entity_type,entity_id,action,before_data,after_data,request_key,request_hash)
 VALUES($1,$2,$3,$4,$5::jsonb,$6::jsonb,$7,$8)`, actor, "review:"+kind, id, body.Action, map[string]any{"status": row["status"]}, result, body.RequestKey, hash)
		return catalogData(result), err
	})
}

package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

type moderationImage struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data_base64"`
}
type moderationPayload struct {
	Comment string            `json:"comment"`
	Parent  *string           `json:"parent_comment"`
	Post    *string           `json:"post_content"`
	Recent  []string          `json:"recent_context"`
	Images  []moderationImage `json:"images"`
}
type moderationResult struct {
	Decision   string   `json:"decision"`
	Risk       *int     `json:"risk_level"`
	Category   string   `json:"primary_category"`
	Secondary  []string `json:"secondary_categories"`
	Confidence *float64 `json:"confidence"`
	Reason     *string  `json:"reason"`
	Matched    []string `json:"matched_content"`
	Human      *bool    `json:"requires_human_attention"`
}
type moderationJob struct {
	ID, ContentID, Lease, Jobs, Content, Link string
	Reply                                     bool
}
type moderationFailure struct{ Code string }

func (e moderationFailure) Error() string { return e.Code }

var moderationCategories = map[string]bool{"NONE": true, "A01_HARASSMENT": true, "A02_VIOLENCE": true, "A03_HATE": true, "A04_SEXUAL": true, "A05_MINOR_SEXUAL": true, "A06_SELF_HARM": true, "A07_ILLEGAL": true, "A08_FRAUD": true, "A09_PRIVACY": true, "A10_SPAM": true, "A11_PROVOCATION": true, "A12_MISINFORMATION": true, "A13_POLITICAL": true, "A14_EXTREMISM": true, "A15_DANGEROUS_BEHAVIOR": true, "A16_CYBER_ABUSE": true}

func moderationParse(data []byte) (moderationResult, error) {
	var out moderationResult
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&out) != nil {
		return out, moderationFailure{"INVALID_RESPONSE"}
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return out, moderationFailure{"INVALID_RESPONSE"}
	}
	invalid := func() (moderationResult, error) { return out, moderationFailure{"INVALID_RESPONSE"} }
	if out.Risk == nil || out.Confidence == nil || out.Human == nil || out.Reason == nil || out.Secondary == nil || out.Matched == nil {
		return invalid()
	}
	if *out.Risk < 0 || *out.Risk > 4 || *out.Confidence < 0 || *out.Confidence > 1 || len([]rune(*out.Reason)) > 100 || !moderationCategories[out.Category] || len(out.Secondary) > 5 || len(out.Matched) > 5 {
		return invalid()
	}
	seen := map[string]bool{}
	for _, v := range out.Secondary {
		if v == "NONE" || !moderationCategories[v] || seen[v] {
			return invalid()
		}
		seen[v] = true
	}
	for _, v := range out.Matched {
		if len([]rune(v)) > 100 {
			return invalid()
		}
	}
	switch out.Decision {
	case "PASS":
		if out.Category != "NONE" || len(out.Secondary) > 0 || len(out.Matched) > 0 {
			return invalid()
		}
	case "RESTRICT", "REJECT":
		if out.Category == "NONE" {
			return invalid()
		}
	case "REVIEW":
		if !*out.Human {
			return invalid()
		}
	default:
		return invalid()
	}
	if *out.Risk == 4 && !*out.Human {
		return invalid()
	}
	return out, nil
}

// RunModeration serves the two independent PostgreSQL queues until cancellation.
// It makes no external calls inside a transaction, releases leases on shutdown,
// and leaves content pending when a provider is absent or returns invalid data.
func (a *App) RunModeration(ctx context.Context) {
	if a.Config.AIModerationURL == "" {
		return
	}
	var wg sync.WaitGroup
	for _, reply := range []bool{false, true} {
		wg.Add(1)
		go func(reply bool) {
			defer wg.Done()
			timer := time.NewTimer(0)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
				processed, err := a.moderationProcessOne(ctx, reply)
				if err != nil && ctx.Err() == nil && a.Logger != nil {
					a.Logger.Warn("moderation iteration failed", "queueReply", reply)
				}
				delay := time.Second
				if processed && err == nil {
					delay = 0
				}
				timer.Reset(delay)
			}
		}(reply)
	}
	wg.Wait()
}

func (a *App) moderationClaim(ctx context.Context, reply bool) (*moderationJob, error) {
	j := &moderationJob{Jobs: "comment_moderation_jobs", Content: "comments", Link: "comment_id", Reply: reply, Lease: mediaNewID()}
	if reply {
		j.Jobs = "reply_moderation_jobs"
		j.Content = "comment_replies"
		j.Link = "reply_id"
	}
	_, err := a.DB.Exec(ctx, fmt.Sprintf(`UPDATE %s j SET status='CANCELLED',lease_token=NULL,completed_at=NOW(),updated_at=NOW(),manual_review_reason='COMMENT_ALREADY_MODERATED' FROM %s c WHERE j.%s=c.id AND j.status IN('PENDING','PROCESSING') AND c.status<>'PENDING_REVIEW'`, j.Jobs, j.Content, j.Link))
	if err != nil {
		return nil, err
	}
	err = a.DB.QueryRow(ctx, fmt.Sprintf(`WITH candidate AS (SELECT j.id FROM %s j JOIN %s c ON c.id=j.%s WHERE c.status='PENDING_REVIEW' AND (j.status='PENDING' OR (j.status='PROCESSING' AND j.started_at<NOW()-INTERVAL '130 seconds')) ORDER BY j.created_at,j.id FOR UPDATE OF j SKIP LOCKED LIMIT 1) UPDATE %s j SET status='PROCESSING',lease_token=$1,attempt_count=j.attempt_count+1,started_at=NOW(),completed_at=NULL,updated_at=NOW(),failure_code=NULL,failure_message=NULL FROM candidate WHERE j.id=candidate.id RETURNING j.id::text,j.%s::text`, j.Jobs, j.Content, j.Link, j.Jobs, j.Link), j.Lease).Scan(&j.ID, &j.ContentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return j, err
}

func (a *App) moderationProcessOne(ctx context.Context, reply bool) (bool, error) {
	j, err := a.moderationClaim(ctx, reply)
	if err != nil || j == nil {
		return false, err
	}
	jobCtx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	payload, pending, err := a.moderationLoad(jobCtx, j)
	if err == nil && !pending {
		return true, a.moderationCancel(ctx, j, "COMMENT_NOT_PENDING")
	}
	var result moderationResult
	if err == nil {
		var data []byte
		data, err = json.Marshal(payload)
		if err == nil {
			var req *http.Request
			req, err = http.NewRequestWithContext(jobCtx, "POST", strings.TrimRight(a.Config.AIModerationURL, "/")+"/moderate", bytes.NewReader(data))
			if err == nil {
				req.Header.Set("Content-Type", "application/json")
				var res *http.Response
				res, err = a.Client.Do(req)
				if err == nil {
					func() {
						defer res.Body.Close()
						if res.StatusCode < 200 || res.StatusCode >= 300 {
							err = moderationFailure{fmt.Sprintf("HTTP_%d", res.StatusCode)}
							return
						}
						var body []byte
						body, err = io.ReadAll(io.LimitReader(res.Body, 64*1024+1))
						if err != nil {
							return
						}
						if len(body) > 64*1024 {
							err = moderationFailure{"INVALID_RESPONSE"}
							return
						}
						result, err = moderationParse(body)
					}()
				}
			}
		}
	}
	if err == nil {
		err = a.moderationApply(ctx, j, result)
		if err == nil {
			return true, nil
		}
	}
	// ANCHOR(go-moderation-lease): Every completion is conditional on the exact
	// lease, so a timed-out worker cannot overwrite a later claimant's decision.
	cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cleanupCancel()
	if ctx.Err() != nil {
		_, releaseErr := a.DB.Exec(cleanupCtx, fmt.Sprintf(`UPDATE %s SET status='PENDING',lease_token=NULL,started_at=NULL,updated_at=NOW(),failure_code=NULL,failure_message=NULL WHERE id=$1 AND lease_token=$2 AND status='PROCESSING'`, j.Jobs), j.ID, j.Lease)
		return true, releaseErr
	}
	code := "SERVICE_UNAVAILABLE"
	var failure moderationFailure
	if errors.As(err, &failure) {
		code = failure.Code
	}
	if errors.Is(jobCtx.Err(), context.DeadlineExceeded) {
		code = "TIMEOUT"
	}
	// Provider text and transport errors may contain secrets or content. Store
	// only the categorized code, retaining detailed decisions solely on success.
	_, manualErr := a.DB.Exec(cleanupCtx, fmt.Sprintf(`UPDATE %s SET status='MANUAL_REVIEW',lease_token=NULL,manual_review_reason=$3,failure_code=$3,failure_message=$3,completed_at=NOW(),updated_at=NOW() WHERE id=$1 AND lease_token=$2 AND status='PROCESSING'`, j.Jobs), j.ID, j.Lease, code)
	return true, manualErr
}

func moderationTruncate(value string, max int) string {
	r := []rune(value)
	if len(r) > max {
		return string(r[:max])
	}
	return value
}

func (a *App) moderationLoad(ctx context.Context, j *moderationJob) (moderationPayload, bool, error) {
	p := moderationPayload{Recent: []string{}, Images: []moderationImage{}}
	var dish, name, stall string
	var description *string
	var err error
	recentKey := ""
	locationJoins := "JOIN dishes d ON d.id=c.dish_id JOIN stalls s ON s.id=d.stall_id"
	dishID := "d.id::text"
	dishName, stallName := "d.name", "s.name"
	kindExpr := "''"
	if a.schemaLayout == SchemaLayout0026 {
		locationJoins = "LEFT JOIN dishes d ON d.id=COALESCE(c.dish_id,c.related_dish_id) LEFT JOIN stalls s ON s.id=COALESCE(d.stall_id,c.related_stall_id)"
		dishID = "COALESCE(d.id,c.id)::text"
		// The production reply prompt interpolates a missing location as null.
		dishName, stallName = "COALESCE(d.name,'null')", "COALESCE(s.name,'null')"
		kindExpr = "c.community_kind"
	}
	if j.Reply {
		var root, rootContent string
		var target, targetStatus *string
		err = a.DB.QueryRow(ctx, `SELECT r.content,r.comment_id::text,c.content,t.content,t.status::text,`+dishID+`,`+dishName+`,`+stallName+` FROM reply_moderation_jobs j JOIN comment_replies r ON r.id=j.reply_id JOIN comments c ON c.id=r.comment_id `+locationJoins+` LEFT JOIN comment_replies t ON t.id=r.reply_to_reply_id WHERE j.id=$1 AND j.lease_token=$2 AND j.status='PROCESSING' AND r.status='PENDING_REVIEW' AND c.status='PUBLISHED' AND c.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM comment_media cm JOIN media_assets m ON m.id=cm.media_id WHERE cm.comment_id=c.id AND(m.status<>'APPROVED' OR m.deleted_at IS NOT NULL))`, j.ID, j.Lease).Scan(&p.Comment, &root, &rootContent, &target, &targetStatus, &dish, &name, &stall)
		p.Parent = &rootContent
		if target != nil && targetStatus != nil && *targetStatus == "PUBLISHED" {
			p.Parent = target
		}
		post := moderationTruncate("菜品："+name+"\n窗口："+stall+"\n原评论："+rootContent, 8000)
		p.Post = &post
		recentKey = root
	} else {
		var kind string
		if a.schemaLayout == SchemaLayout0026 {
			dishName = "COALESCE(NULLIF(COALESCE(d.name,c.food_name),''),'未关联菜品')"
			stallName = "COALESCE(NULLIF(s.name,''),'未关联窗口')"
		}
		err = a.DB.QueryRow(ctx, `SELECT c.content,`+dishID+`,`+dishName+`,d.description,`+stallName+`,`+kindExpr+` FROM comment_moderation_jobs j JOIN comments c ON c.id=j.comment_id `+locationJoins+` WHERE j.id=$1 AND j.lease_token=$2 AND j.status='PROCESSING' AND c.status='PENDING_REVIEW'`, j.ID, j.Lease).Scan(&p.Comment, &dish, &name, &description, &stall, &kind)
		post := "菜品：" + name + "\n窗口：" + stall
		if a.schemaLayout == SchemaLayout0026 {
			label := "菜品评价"
			switch kind {
			case "QUESTION":
				label = "吃饭相关提问"
			case "MEAL":
				label = "饮食分享"
			}
			post = "内容类型：" + label + "\n" + post
		}
		if description != nil && strings.TrimSpace(*description) != "" {
			post += "\n菜品介绍：" + strings.TrimSpace(*description)
		}
		post = moderationTruncate(post, 8000)
		p.Post = &post
		recentKey = dish
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	p.Comment = moderationTruncate(p.Comment, 2000)
	if !j.Reply {
		rows, err := a.DB.Query(ctx, `SELECT m.object_key,m.mime_type,m.size_bytes,m.purpose::text,m.status::text,m.deleted_at FROM comment_media l JOIN media_assets m ON m.id=l.media_id WHERE l.comment_id=$1 ORDER BY l.sort_order LIMIT 4`, j.ContentID)
		if err != nil {
			return p, false, err
		}
		for rows.Next() {
			var key, mime, purpose, status string
			var size int64
			var deleted *time.Time
			if err = rows.Scan(&key, &mime, &size, &purpose, &status, &deleted); err != nil {
				rows.Close()
				return p, false, err
			}
			if len(p.Images) >= 3 || mime != "image/webp" || purpose != "COMMENT" || status != "PENDING_REVIEW" || deleted != nil || size < 1 || size > mediaMaxUpload {
				rows.Close()
				return p, false, moderationFailure{"MEDIA_INVALID"}
			}
			data, readErr := mediaRead(a.Config.MediaStorageRoot, key)
			if readErr != nil {
				rows.Close()
				return p, false, moderationFailure{"MEDIA_UNAVAILABLE"}
			}
			if int64(len(data)) != size {
				rows.Close()
				return p, false, moderationFailure{"MEDIA_INVALID"}
			}
			p.Images = append(p.Images, moderationImage{mime, base64.StdEncoding.EncodeToString(data)})
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return p, false, err
		}
	}
	query := `SELECT content FROM comments WHERE dish_id=$1 AND id<>$2 AND status='PUBLISHED' AND deleted_at IS NULL AND content<>'' ORDER BY created_at DESC,id DESC LIMIT 20`
	if j.Reply {
		query = `SELECT content FROM comment_replies WHERE comment_id=$1 AND id<>$2 AND status='PUBLISHED' AND deleted_at IS NULL ORDER BY created_at DESC,id DESC LIMIT 20`
	}
	rows, err := a.DB.Query(ctx, query, recentKey, j.ContentID)
	if err != nil {
		return p, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var text string
		if err = rows.Scan(&text); err != nil {
			return p, false, err
		}
		p.Recent = append(p.Recent, moderationTruncate(text, 2000))
	}
	return p, true, rows.Err()
}

func (a *App) moderationCancel(ctx context.Context, j *moderationJob, reason string) error {
	_, err := a.DB.Exec(ctx, fmt.Sprintf(`UPDATE %s SET status='CANCELLED',lease_token=NULL,manual_review_reason=$3,completed_at=NOW(),updated_at=NOW() WHERE id=$1 AND lease_token=$2 AND status='PROCESSING'`, j.Jobs), j.ID, j.Lease, reason)
	return err
}

func (a *App) moderationApply(ctx context.Context, j *moderationJob, result moderationResult) error {
	tx, err := a.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, fmt.Sprintf(`SELECT c.status::text FROM %s j JOIN %s c ON c.id=j.%s WHERE j.id=$1 AND j.lease_token=$2 AND j.status='PROCESSING' FOR UPDATE OF j,c`, j.Jobs, j.Content, j.Link), j.ID, j.Lease).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	cancel := func(reason string) error {
		_, e := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET status='CANCELLED',lease_token=NULL,manual_review_reason=$3,completed_at=NOW(),updated_at=NOW() WHERE id=$1 AND lease_token=$2 AND status='PROCESSING'`, j.Jobs), j.ID, j.Lease, reason)
		if e != nil {
			return e
		}
		return tx.Commit(ctx)
	}
	if status != "PENDING_REVIEW" {
		return cancel("COMMENT_ALREADY_MODERATED")
	}
	if j.Reply {
		var root string
		err = tx.QueryRow(ctx, `SELECT c.id::text FROM comments c JOIN comment_replies r ON r.comment_id=c.id WHERE r.id=$1 AND c.status='PUBLISHED' AND c.deleted_at IS NULL AND NOT EXISTS(SELECT 1 FROM comment_media cm JOIN media_assets m ON m.id=cm.media_id WHERE cm.comment_id=c.id AND(m.status<>'APPROVED' OR m.deleted_at IS NOT NULL)) FOR SHARE OF c`, j.ContentID).Scan(&root)
		if errors.Is(err, pgx.ErrNoRows) {
			return cancel("ROOT_NOT_PUBLIC")
		}
		if err != nil {
			return err
		}
	}
	jobStatus := "COMPLETED"
	var manual any
	newStatus := ""
	switch result.Decision {
	case "PASS":
		if *result.Human {
			jobStatus = "MANUAL_REVIEW"
			manual = "AI_REQUIRES_HUMAN_ATTENTION"
		} else {
			newStatus = "PUBLISHED"
		}
	case "REJECT":
		newStatus = "REJECTED"
	case "RESTRICT":
		jobStatus = "MANUAL_REVIEW"
		manual = "AI_RESTRICT"
	case "REVIEW":
		jobStatus = "MANUAL_REVIEW"
		manual = "AI_REVIEW"
	}
	if newStatus != "" {
		tag, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET status=$2 WHERE id=$1 AND status='PENDING_REVIEW'`, j.Content), j.ContentID, newStatus)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("content changed during moderation")
		}
	}
	secondary, _ := json.Marshal(result.Secondary)
	matched, _ := json.Marshal(result.Matched)
	_, err = tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET status=$3,lease_token=NULL,decision=$4,risk_level=$5,primary_category=$6,secondary_categories=$7::jsonb,confidence=$8,reason=$9,matched_content=$10::jsonb,requires_human_attention=$11,manual_review_reason=$12,failure_code=NULL,failure_message=NULL,completed_at=NOW(),updated_at=NOW() WHERE id=$1 AND lease_token=$2 AND status='PROCESSING'`, j.Jobs), j.ID, j.Lease, jobStatus, result.Decision, *result.Risk, result.Category, string(secondary), *result.Confidence, *result.Reason, string(matched), *result.Human, manual)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

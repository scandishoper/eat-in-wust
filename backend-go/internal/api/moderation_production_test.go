package api

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestProductionModerationContexts(t *testing.T) {
	ctx := context.Background()
	pool := integrationProductionDB(t)
	f := mediaSeed(t, pool)
	app := mediaTestApp(t, pool)
	if err := app.DetectSchemaLayout(ctx); err != nil {
		t.Fatal(err)
	}
	description := strings.Repeat("菜", 8000)
	if _, err := pool.Exec(ctx, "UPDATE dishes SET description=$1 WHERE id=$2", " "+description+" ", f.Dish); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind, label, content, post             string
		dish, relatedDish, stall, food, rating any
	}{
		{"REVIEW", "菜品评价", strings.Repeat("🍜", 2001), "菜品：测试菜\n窗口：测试窗口\n菜品介绍：" + description, f.Dish, nil, nil, nil, 4.5},
		{"MEAL", "饮食分享", "午饭", "菜品：自制午饭\n窗口：测试窗口", nil, nil, f.Stall, "自制午饭", nil},
		{"QUESTION", "吃饭相关提问", "哪里有面？", "菜品：未关联菜品\n窗口：未关联窗口", nil, nil, nil, nil, nil},
		{"QUESTION", "吃饭相关提问", "这道菜辣吗？", "菜品：测试菜\n窗口：测试窗口\n菜品介绍：" + description, nil, f.Dish, nil, nil, nil},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var id string
			err := pool.QueryRow(ctx, `INSERT INTO comments(user_id,community_kind,content,dish_id,related_dish_id,related_stall_id,food_name,rating_snapshot)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id::text`, f.User, tc.kind, tc.content, tc.dish, tc.relatedDish, tc.stall, tc.food, tc.rating).Scan(&id)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, "INSERT INTO comment_moderation_jobs(comment_id) VALUES($1)", id); err != nil {
				t.Fatal(err)
			}
			job, err := app.moderationClaim(ctx, false)
			if err != nil || job == nil || job.ContentID != id {
				t.Fatalf("did not claim %s: %v, %v", id, job, err)
			}
			p, ok, err := app.moderationLoad(ctx, job)
			post := []rune("内容类型：" + tc.label + "\n" + tc.post)
			want := string(post[:min(8000, len(post))])
			if err != nil || !ok || utf8.RuneCountInString(p.Comment) != min(2000, utf8.RuneCountInString(tc.content)) ||
				!strings.HasPrefix(tc.content, p.Comment) || p.Post == nil || *p.Post != want || len(p.Images) != 0 {
				t.Fatalf("unexpected %s moderation payload, loaded=%t, error=%v", tc.kind, ok, err)
			}
			if tc.kind == "REVIEW" {
				variants, err := mediaProcess(mediaTestPNG(t, 30, 40))
				if err != nil {
					t.Fatal(err)
				}
				mediaID, err := app.mediaPersist(ctx, "COMMENT", "PENDING_REVIEW", f.User, "comments", variants, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := pool.Exec(ctx, "INSERT INTO comment_media(comment_id,media_id,sort_order) VALUES($1,$2,0)", id, mediaID); err != nil {
					t.Fatal(err)
				}
				p, ok, err := app.moderationLoad(ctx, job)
				wantImage := moderationImage{"image/webp", base64.StdEncoding.EncodeToString(variants.Display.Bytes)}
				if err != nil || !ok || len(p.Images) != 1 || p.Images[0] != wantImage {
					t.Fatalf("moderation did not load the bound COMMENT image: %t, %v", ok, err)
				}
				if _, err := pool.Exec(ctx, "UPDATE media_assets SET size_bytes=size_bytes+1 WHERE id=$1", mediaID); err != nil {
					t.Fatal(err)
				}
				var failure moderationFailure
				if _, _, err := app.moderationLoad(ctx, job); !errors.As(err, &failure) || failure.Code != "MEDIA_INVALID" {
					t.Fatalf("invalid image size was accepted: %v", err)
				}
			}
			if err := app.moderationCancel(ctx, job, "TEST"); err != nil {
				t.Fatal(err)
			}
			if tc.kind != "QUESTION" || tc.relatedDish != nil {
				return
			}
			if _, err := pool.Exec(ctx, "UPDATE comments SET status='PUBLISHED' WHERE id=$1", id); err != nil {
				t.Fatal(err)
			}
			var reply string
			if err := pool.QueryRow(ctx, `INSERT INTO comment_replies(comment_id,user_id,request_key,content)
				VALUES($1,$2,$3,'试试二楼') RETURNING id::text`, id, f.User, mediaNewID()).Scan(&reply); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(ctx, "INSERT INTO reply_moderation_jobs(reply_id) VALUES($1)", reply); err != nil {
				t.Fatal(err)
			}
			job, err = app.moderationClaim(ctx, true)
			if err != nil || job == nil || job.ContentID != reply {
				t.Fatalf("did not claim reply: %v, %v", job, err)
			}
			p, ok, err = app.moderationLoad(ctx, job)
			if err != nil || !ok || p.Comment != "试试二楼" || p.Parent == nil || *p.Parent != tc.content ||
				p.Post == nil || *p.Post != "菜品：null\n窗口：null\n原评论："+tc.content {
				t.Fatalf("unexpected reply moderation payload: %+v, %t, %v", p, ok, err)
			}
		})
	}
}

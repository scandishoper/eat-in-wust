CREATE TYPE "public"."announcement_status" AS ENUM('DRAFT', 'PUBLISHED', 'ARCHIVED');--> statement-breakpoint
CREATE TABLE "announcements" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"slug" text NOT NULL,
	"revision" integer DEFAULT 1 NOT NULL,
	"status" "announcement_status" DEFAULT 'DRAFT' NOT NULL,
	"title" text NOT NULL,
	"summary" text NOT NULL,
	"body" text NOT NULL,
	"hero_image_url" text,
	"popup_enabled" boolean DEFAULT false NOT NULL,
	"show_community_group" boolean DEFAULT false NOT NULL,
	"published_at" timestamp with time zone,
	"starts_at" timestamp with time zone,
	"ends_at" timestamp with time zone,
	"sort_order" integer DEFAULT 0 NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "announcements_revision_positive_check" CHECK ("announcements"."revision" >= 1),
	CONSTRAINT "announcements_schedule_check" CHECK ("announcements"."ends_at" IS NULL OR "announcements"."starts_at" IS NULL OR "announcements"."ends_at" > "announcements"."starts_at"),
	CONSTRAINT "announcements_published_at_check" CHECK ("announcements"."status" <> 'PUBLISHED' OR "announcements"."published_at" IS NOT NULL)
);
--> statement-breakpoint
CREATE UNIQUE INDEX "announcements_slug_unique" ON "announcements" USING btree ("slug");--> statement-breakpoint
CREATE INDEX "announcements_publication_idx" ON "announcements" USING btree ("status","popup_enabled","starts_at","ends_at","published_at" DESC NULLS LAST);--> statement-breakpoint
INSERT INTO "announcements" (
	"slug",
	"revision",
	"status",
	"title",
	"summary",
	"body",
	"hero_image_url",
	"popup_enabled",
	"show_community_group",
	"published_at",
	"starts_at",
	"sort_order"
) VALUES (
	'about-eat-in-wust-new-logo-2026-09',
	1,
	'PUBLISHED',
	'关于吃在武科与全新 Logo',
	'吃在武科是由学生团队独立开发与运营的公益项目，不设置收费功能，也不投放与校园餐饮信息无关的广告。近期小程序将更换全新头像与 Logo。',
	E'感谢你使用吃在武科。\n\n吃在武科是一款校园餐饮信息与评价工具，由学生团队独立开发与运营，非武汉科技大学官方产品。\n\n本项目为公益项目，不设置收费功能，也不投放与校园餐饮信息无关的广告。\n\n为了让品牌形象更加统一，小程序近期将更换为下方展示的全新头像与 Logo。\n\n如果你发现菜品或窗口信息有误，或者对小程序有功能建议，欢迎加入吃在武科用户交流群与我们交流。',
	'/images/announcements/eat-in-wust-logo-2026.webp',
	true,
	true,
	'2026-09-18 00:00:00+08',
	'2026-09-18 00:00:00+08',
	100
)
ON CONFLICT ("slug") DO NOTHING;

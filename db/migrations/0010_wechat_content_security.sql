CREATE TYPE "public"."wechat_security_status" AS ENUM('NOT_REQUIRED', 'PENDING', 'PASS', 'REJECTED', 'ERROR');--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "wechat_security_status" "wechat_security_status" DEFAULT 'NOT_REQUIRED' NOT NULL;--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "wechat_security_trace_id" text;--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "wechat_security_checked_at" timestamp with time zone;--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "wechat_security_label" text;--> statement-breakpoint
CREATE UNIQUE INDEX "media_assets_wechat_security_trace_id_unique" ON "media_assets" USING btree ("wechat_security_trace_id");--> statement-breakpoint
CREATE INDEX "media_assets_wechat_security_status_idx" ON "media_assets" USING btree ("purpose","wechat_security_status","created_at");--> statement-breakpoint
-- Historical user-uploaded media has not passed the new WeChat check. Keep it fail-closed until the explicit backfill is run.
UPDATE "media_assets"
SET "wechat_security_status" = 'ERROR', "wechat_security_checked_at" = NULL
WHERE "purpose" IN ('COMMENT', 'AVATAR')
  AND "deleted_at" IS NULL;

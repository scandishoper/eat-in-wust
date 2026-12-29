CREATE TYPE "public"."media_purpose" AS ENUM('COMMENT', 'AVATAR');--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "purpose" "media_purpose" NOT NULL;--> statement-breakpoint
ALTER TABLE "media_assets" DROP COLUMN "review_status";--> statement-breakpoint
CREATE INDEX "media_assets_owner_purpose_created_at_idx" ON "media_assets" USING btree ("owner_user_id","purpose","created_at" DESC NULLS LAST);--> statement-breakpoint
CREATE INDEX "media_assets_status_created_at_idx" ON "media_assets" USING btree ("status","created_at");

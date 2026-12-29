ALTER TABLE "comment_media" DROP CONSTRAINT "comment_media_primary_key";--> statement-breakpoint
ALTER TABLE "comment_media" ADD COLUMN "id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL;--> statement-breakpoint
ALTER TABLE "comment_media" ADD CONSTRAINT "comment_media_comment_media_unique" UNIQUE("comment_id","media_id");
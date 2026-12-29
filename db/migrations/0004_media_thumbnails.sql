ALTER TABLE "media_assets" ADD COLUMN "thumbnail_object_key" text;--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "thumbnail_width" integer;--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "thumbnail_height" integer;--> statement-breakpoint
ALTER TABLE "media_assets" ADD COLUMN "thumbnail_size_bytes" bigint;--> statement-breakpoint

CREATE OR REPLACE FUNCTION sync_comment_media_review_status()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.status = 'PUBLISHED' THEN
    UPDATE media_assets AS media
      SET status = 'APPROVED', updated_at = NOW()
      FROM comment_media AS link
      WHERE link.comment_id = NEW.id
        AND link.media_id = media.id
        AND media.purpose = 'COMMENT'
        AND media.status = 'PENDING_REVIEW'
        AND media.deleted_at IS NULL;
  ELSIF NEW.status = 'REJECTED' THEN
    UPDATE media_assets AS media
      SET status = 'REJECTED', updated_at = NOW()
      FROM comment_media AS link
      WHERE link.comment_id = NEW.id
        AND link.media_id = media.id
        AND media.purpose = 'COMMENT'
        AND media.status IN ('PENDING_REVIEW', 'APPROVED')
        AND media.deleted_at IS NULL;
  END IF;
  RETURN NEW;
END;
$$;--> statement-breakpoint

CREATE TRIGGER comments_sync_comment_media_review_status
AFTER UPDATE OF status ON "comments"
FOR EACH ROW
WHEN (OLD.status IS DISTINCT FROM NEW.status)
EXECUTE FUNCTION sync_comment_media_review_status();

ALTER TABLE "media_assets" ADD COLUMN "comment_dish_id" uuid;--> statement-breakpoint
ALTER TABLE "media_assets" ADD CONSTRAINT "media_assets_comment_dish_id_dishes_id_fk" FOREIGN KEY ("comment_dish_id") REFERENCES "public"."dishes"("id") ON DELETE set null ON UPDATE cascade;--> statement-breakpoint
UPDATE "media_assets" AS "media"
SET
	"comment_dish_id" = "comment"."dish_id",
	"updated_at" = NOW()
FROM "comment_media" AS "link"
INNER JOIN "comments" AS "comment" ON "comment"."id" = "link"."comment_id"
WHERE "media"."id" = "link"."media_id"
	AND "media"."comment_dish_id" IS DISTINCT FROM "comment"."dish_id";--> statement-breakpoint
CREATE INDEX "media_assets_comment_dish_created_at_idx" ON "media_assets" USING btree ("comment_dish_id","created_at" DESC NULLS LAST);--> statement-breakpoint
ALTER TABLE "comment_media" ADD CONSTRAINT "comment_media_media_unique" UNIQUE("media_id");--> statement-breakpoint
ALTER TABLE "media_assets" ADD CONSTRAINT "media_assets_comment_dish_purpose_check" CHECK ("media_assets"."comment_dish_id" IS NULL OR "media_assets"."purpose" = 'COMMENT');--> statement-breakpoint
CREATE OR REPLACE FUNCTION "sync_comment_media_dish_provenance"()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
	UPDATE "media_assets"
	SET
		"comment_dish_id" = (SELECT "dish_id" FROM "comments" WHERE "id" = NEW."comment_id"),
		"updated_at" = NOW()
	WHERE "id" = NEW."media_id";

	RETURN NEW;
END;
$$;--> statement-breakpoint
CREATE TRIGGER "comment_media_sync_dish_provenance"
AFTER INSERT OR UPDATE OF "comment_id", "media_id" ON "comment_media"
FOR EACH ROW
EXECUTE FUNCTION "sync_comment_media_dish_provenance"();

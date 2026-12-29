CREATE TYPE "public"."catalog_submission_status" AS ENUM('PENDING_REVIEW', 'APPROVED', 'REJECTED', 'DUPLICATE');--> statement-breakpoint
CREATE TYPE "public"."catalog_submission_type" AS ENUM('STALL', 'DISH');--> statement-breakpoint
ALTER TYPE "public"."media_purpose" ADD VALUE 'CATALOG_SUBMISSION';--> statement-breakpoint
CREATE TABLE "catalog_submission_media" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"submission_id" uuid NOT NULL,
	"media_id" uuid NOT NULL,
	"sort_order" integer NOT NULL,
	CONSTRAINT "catalog_submission_media_media_unique" UNIQUE("media_id"),
	CONSTRAINT "catalog_submission_media_submission_sort_unique" UNIQUE("submission_id","sort_order"),
	CONSTRAINT "catalog_submission_media_sort_range_check" CHECK ("catalog_submission_media"."sort_order" BETWEEN 0 AND 2)
);
--> statement-breakpoint
CREATE TABLE "catalog_submissions" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"user_id" uuid NOT NULL,
	"type" "catalog_submission_type" NOT NULL,
	"status" "catalog_submission_status" DEFAULT 'PENDING_REVIEW' NOT NULL,
	"canteen_id" uuid NOT NULL,
	"floor_id" uuid NOT NULL,
	"stall_id" uuid,
	"name" text NOT NULL,
	"primary_category" "stall_primary_category",
	"category" text,
	"price_text" text,
	"unit" text,
	"description" text,
	"open_time" text,
	"published_stall_id" uuid,
	"published_dish_id" uuid,
	"review_note" text,
	"reviewed_at" timestamp with time zone,
	"reviewed_by" uuid,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "catalog_submissions_type_shape_check" CHECK ((
        ("catalog_submissions"."type" = 'STALL' AND "catalog_submissions"."stall_id" IS NULL AND "catalog_submissions"."primary_category" IS NOT NULL AND "catalog_submissions"."price_text" IS NULL)
        OR
        ("catalog_submissions"."type" = 'DISH' AND "catalog_submissions"."stall_id" IS NOT NULL AND "catalog_submissions"."primary_category" IS NULL AND NULLIF(BTRIM("catalog_submissions"."price_text"), '') IS NOT NULL)
      )),
	CONSTRAINT "catalog_submissions_publication_shape_check" CHECK ((
        ("catalog_submissions"."status" = 'APPROVED' AND (
          ("catalog_submissions"."type" = 'STALL' AND "catalog_submissions"."published_stall_id" IS NOT NULL AND "catalog_submissions"."published_dish_id" IS NULL)
          OR
          ("catalog_submissions"."type" = 'DISH' AND "catalog_submissions"."published_dish_id" IS NOT NULL AND "catalog_submissions"."published_stall_id" IS NULL)
        ))
        OR
        ("catalog_submissions"."status" <> 'APPROVED' AND "catalog_submissions"."published_stall_id" IS NULL AND "catalog_submissions"."published_dish_id" IS NULL)
      ))
);
--> statement-breakpoint
ALTER TABLE "catalog_submission_media" ADD CONSTRAINT "catalog_submission_media_submission_id_catalog_submissions_id_fk" FOREIGN KEY ("submission_id") REFERENCES "public"."catalog_submissions"("id") ON DELETE cascade ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "catalog_submission_media" ADD CONSTRAINT "catalog_submission_media_media_id_media_assets_id_fk" FOREIGN KEY ("media_id") REFERENCES "public"."media_assets"("id") ON DELETE restrict ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "catalog_submissions" ADD CONSTRAINT "catalog_submissions_user_id_users_id_fk" FOREIGN KEY ("user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "catalog_submissions" ADD CONSTRAINT "catalog_submissions_canteen_id_canteens_id_fk" FOREIGN KEY ("canteen_id") REFERENCES "public"."canteens"("id") ON DELETE restrict ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "catalog_submissions" ADD CONSTRAINT "catalog_submissions_floor_id_floors_id_fk" FOREIGN KEY ("floor_id") REFERENCES "public"."floors"("id") ON DELETE restrict ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "catalog_submissions" ADD CONSTRAINT "catalog_submissions_stall_id_stalls_id_fk" FOREIGN KEY ("stall_id") REFERENCES "public"."stalls"("id") ON DELETE restrict ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "catalog_submissions" ADD CONSTRAINT "catalog_submissions_published_stall_id_stalls_id_fk" FOREIGN KEY ("published_stall_id") REFERENCES "public"."stalls"("id") ON DELETE set null ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "catalog_submissions" ADD CONSTRAINT "catalog_submissions_published_dish_id_dishes_id_fk" FOREIGN KEY ("published_dish_id") REFERENCES "public"."dishes"("id") ON DELETE set null ON UPDATE cascade;--> statement-breakpoint
CREATE OR REPLACE FUNCTION validate_catalog_submission_publication()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.status <> 'PENDING_REVIEW' AND NEW.reviewed_at IS NULL THEN
    NEW.reviewed_at := NOW();
  END IF;

  IF NEW.status = 'APPROVED' AND NEW.type = 'STALL' AND NOT EXISTS (
    SELECT 1 FROM stalls
    WHERE id = NEW.published_stall_id AND floor_id = NEW.floor_id
  ) THEN
    RAISE EXCEPTION 'Approved stall submission must link a stall on the submitted floor';
  END IF;

  IF NEW.status = 'APPROVED' AND NEW.type = 'DISH' AND NOT EXISTS (
    SELECT 1 FROM dishes
    WHERE id = NEW.published_dish_id AND stall_id = NEW.stall_id
  ) THEN
    RAISE EXCEPTION 'Approved dish submission must link a dish on the submitted stall';
  END IF;

  RETURN NEW;
END;
$$;--> statement-breakpoint
CREATE TRIGGER catalog_submissions_validate_publication
BEFORE INSERT OR UPDATE OF status, published_stall_id, published_dish_id
ON catalog_submissions
FOR EACH ROW
EXECUTE FUNCTION validate_catalog_submission_publication();--> statement-breakpoint
CREATE INDEX "catalog_submissions_status_created_at_idx" ON "catalog_submissions" USING btree ("status","created_at" DESC NULLS LAST);--> statement-breakpoint
CREATE INDEX "catalog_submissions_user_created_at_idx" ON "catalog_submissions" USING btree ("user_id","created_at" DESC NULLS LAST);--> statement-breakpoint
CREATE INDEX "catalog_submissions_canteen_created_at_idx" ON "catalog_submissions" USING btree ("canteen_id","created_at" DESC NULLS LAST);--> statement-breakpoint
CREATE INDEX "catalog_submissions_stall_created_at_idx" ON "catalog_submissions" USING btree ("stall_id","created_at" DESC NULLS LAST);

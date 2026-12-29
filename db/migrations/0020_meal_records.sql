ALTER TYPE "public"."media_purpose" ADD VALUE 'MEAL_RECORD';--> statement-breakpoint
CREATE TABLE "meal_record_media" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"meal_record_id" uuid NOT NULL,
	"media_id" uuid NOT NULL,
	"sort_order" smallint NOT NULL,
	CONSTRAINT "meal_record_media_slot_unique" UNIQUE("meal_record_id","sort_order"),
	CONSTRAINT "meal_record_media_media_unique" UNIQUE("media_id"),
	CONSTRAINT "meal_record_media_sort_check" CHECK ("meal_record_media"."sort_order" BETWEEN 0 AND 2)
);
--> statement-breakpoint
CREATE TABLE "meal_records" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"user_id" uuid NOT NULL,
	"dish_id" uuid NOT NULL,
	"eaten_at" timestamp with time zone NOT NULL,
	"meal_period" text,
	"verdict" text,
	"note" text,
	"snapshot" jsonb NOT NULL,
	"request_key" uuid NOT NULL,
	"linked_comment_id" uuid,
	"deleted_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "meal_records_user_request_unique" UNIQUE("user_id","request_key"),
	CONSTRAINT "meal_records_verdict_check" CHECK ("meal_records"."verdict" IS NULL OR "meal_records"."verdict" IN ('GOOD','NORMAL','BAD')),
	CONSTRAINT "meal_records_period_check" CHECK ("meal_records"."meal_period" IS NULL OR "meal_records"."meal_period" IN ('BREAKFAST','LUNCH','DINNER','SNACK')),
	CONSTRAINT "meal_records_note_check" CHECK ("meal_records"."note" IS NULL OR char_length("meal_records"."note") <= 500)
);
--> statement-breakpoint
ALTER TABLE "meal_record_media" ADD CONSTRAINT "meal_record_media_meal_record_id_meal_records_id_fk" FOREIGN KEY ("meal_record_id") REFERENCES "public"."meal_records"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "meal_record_media" ADD CONSTRAINT "meal_record_media_media_id_media_assets_id_fk" FOREIGN KEY ("media_id") REFERENCES "public"."media_assets"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "meal_records" ADD CONSTRAINT "meal_records_user_id_users_id_fk" FOREIGN KEY ("user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "meal_records" ADD CONSTRAINT "meal_records_dish_id_dishes_id_fk" FOREIGN KEY ("dish_id") REFERENCES "public"."dishes"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "meal_records" ADD CONSTRAINT "meal_records_linked_comment_id_comments_id_fk" FOREIGN KEY ("linked_comment_id") REFERENCES "public"."comments"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "meal_records_user_time_idx" ON "meal_records" USING btree ("user_id","eaten_at" DESC NULLS LAST,"id" DESC NULLS LAST);
--> statement-breakpoint
-- Compare enum as text: PostgreSQL disallows using a newly added enum literal in
-- the same migration transaction. Runtime use happens only after commit.
CREATE FUNCTION validate_meal_record_media() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NOT EXISTS (
    SELECT 1 FROM meal_records m JOIN media_assets a ON a.id=NEW.media_id
    WHERE m.id=NEW.meal_record_id AND m.deleted_at IS NULL
      AND a.owner_user_id=m.user_id AND a.purpose::text='MEAL_RECORD'
      AND a.status::text='UPLOADED' AND a.deleted_at IS NULL
  ) THEN RAISE EXCEPTION 'MEAL_MEDIA_NOT_ATTACHABLE'; END IF;
  RETURN NEW;
END $$;
--> statement-breakpoint
CREATE TRIGGER meal_record_media_guard BEFORE INSERT OR UPDATE ON meal_record_media
FOR EACH ROW EXECUTE FUNCTION validate_meal_record_media();
--> statement-breakpoint
CREATE FUNCTION validate_meal_comment_link() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.linked_comment_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM comments c WHERE c.id=NEW.linked_comment_id
      AND c.user_id=NEW.user_id AND c.dish_id=NEW.dish_id
  ) THEN RAISE EXCEPTION 'MEAL_COMMENT_NOT_ATTACHABLE'; END IF;
  RETURN NEW;
END $$;
--> statement-breakpoint
CREATE TRIGGER meal_comment_link_guard BEFORE INSERT OR UPDATE OF linked_comment_id,user_id,dish_id ON meal_records
FOR EACH ROW EXECUTE FUNCTION validate_meal_comment_link();

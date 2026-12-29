ALTER TYPE "public"."media_purpose" ADD VALUE 'DISH_COVER';--> statement-breakpoint
ALTER TABLE "dishes" ADD COLUMN "cover_media_id" uuid;--> statement-breakpoint
ALTER TABLE "dishes" ADD CONSTRAINT "dishes_cover_media_id_media_assets_id_fk" FOREIGN KEY ("cover_media_id") REFERENCES "public"."media_assets"("id") ON DELETE set null ON UPDATE cascade;--> statement-breakpoint
CREATE INDEX "dishes_cover_media_id_idx" ON "dishes" USING btree ("cover_media_id");
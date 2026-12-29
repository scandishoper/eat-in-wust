CREATE TABLE "media_asset_variants" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"media_id" uuid NOT NULL,
	"variant" text NOT NULL,
	"object_key" text NOT NULL,
	"mime_type" text NOT NULL,
	"size_bytes" bigint NOT NULL,
	"width" integer NOT NULL,
	"height" integer NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "media_asset_variants_media_variant_unique" UNIQUE("media_id","variant"),
	CONSTRAINT "media_asset_variants_variant_check" CHECK ("media_asset_variants"."variant" IN ('medium')),
	CONSTRAINT "media_asset_variants_size_nonnegative_check" CHECK ("media_asset_variants"."size_bytes" >= 0)
);
--> statement-breakpoint
ALTER TABLE "media_asset_variants" ADD CONSTRAINT "media_asset_variants_media_id_media_assets_id_fk" FOREIGN KEY ("media_id") REFERENCES "public"."media_assets"("id") ON DELETE cascade ON UPDATE cascade;--> statement-breakpoint
CREATE UNIQUE INDEX "media_asset_variants_object_key_unique" ON "media_asset_variants" USING btree ("object_key");--> statement-breakpoint
CREATE INDEX "media_asset_variants_media_variant_idx" ON "media_asset_variants" USING btree ("media_id","variant");
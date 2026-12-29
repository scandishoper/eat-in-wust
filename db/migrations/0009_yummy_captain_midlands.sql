CREATE TABLE "stall_cover_candidates" (
	"stall_id" uuid PRIMARY KEY NOT NULL,
	"dish_id" uuid NOT NULL,
	"media_id" uuid NOT NULL,
	"average_rating" numeric(3, 2) NOT NULL,
	"rating_count" integer NOT NULL,
	"computed_at" timestamp with time zone DEFAULT now() NOT NULL
);
--> statement-breakpoint
ALTER TABLE "stall_cover_candidates" ADD CONSTRAINT "stall_cover_candidates_stall_id_stalls_id_fk" FOREIGN KEY ("stall_id") REFERENCES "public"."stalls"("id") ON DELETE cascade ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "stall_cover_candidates" ADD CONSTRAINT "stall_cover_candidates_dish_id_dishes_id_fk" FOREIGN KEY ("dish_id") REFERENCES "public"."dishes"("id") ON DELETE cascade ON UPDATE cascade;--> statement-breakpoint
ALTER TABLE "stall_cover_candidates" ADD CONSTRAINT "stall_cover_candidates_media_id_media_assets_id_fk" FOREIGN KEY ("media_id") REFERENCES "public"."media_assets"("id") ON DELETE cascade ON UPDATE cascade;--> statement-breakpoint
CREATE INDEX "stall_cover_candidates_dish_idx" ON "stall_cover_candidates" USING btree ("dish_id");--> statement-breakpoint
CREATE INDEX "stall_cover_candidates_media_idx" ON "stall_cover_candidates" USING btree ("media_id");
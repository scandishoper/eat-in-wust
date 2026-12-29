ALTER TABLE "comments" DROP CONSTRAINT "comments_rating_snapshot_range_check";--> statement-breakpoint
ALTER TABLE "ratings" DROP CONSTRAINT "ratings_score_range_check";--> statement-breakpoint
ALTER TABLE "comments" ALTER COLUMN "rating_snapshot" SET DATA TYPE numeric;--> statement-breakpoint
ALTER TABLE "ratings" ALTER COLUMN "score" SET DATA TYPE numeric;--> statement-breakpoint
ALTER TABLE "comments" ADD CONSTRAINT "comments_rating_snapshot_range_check" CHECK ("comments"."rating_snapshot" BETWEEN 1 AND 5 AND "comments"."rating_snapshot" * 2 = trunc("comments"."rating_snapshot" * 2));--> statement-breakpoint
ALTER TABLE "ratings" ADD CONSTRAINT "ratings_score_range_check" CHECK ("ratings"."score" BETWEEN 1 AND 5 AND "ratings"."score" * 2 = trunc("ratings"."score" * 2));
CREATE TABLE "comment_moderation_jobs" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"comment_id" uuid NOT NULL,
	"status" text DEFAULT 'PENDING' NOT NULL,
	"lease_token" uuid,
	"attempt_count" integer DEFAULT 0 NOT NULL,
	"decision" text,
	"risk_level" smallint,
	"primary_category" text,
	"secondary_categories" jsonb DEFAULT '[]'::jsonb NOT NULL,
	"confidence" numeric(4, 3),
	"reason" text,
	"matched_content" jsonb DEFAULT '[]'::jsonb NOT NULL,
	"requires_human_attention" boolean,
	"manual_review_reason" text,
	"failure_code" text,
	"failure_message" text,
	"started_at" timestamp with time zone,
	"completed_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "comment_moderation_jobs_comment_unique" UNIQUE("comment_id"),
	CONSTRAINT "comment_moderation_jobs_status_check" CHECK ("comment_moderation_jobs"."status" IN ('PENDING', 'PROCESSING', 'COMPLETED', 'MANUAL_REVIEW', 'CANCELLED')),
	CONSTRAINT "comment_moderation_jobs_decision_check" CHECK ("comment_moderation_jobs"."decision" IS NULL OR "comment_moderation_jobs"."decision" IN ('PASS', 'REVIEW', 'REJECT')),
	CONSTRAINT "comment_moderation_jobs_attempt_count_check" CHECK ("comment_moderation_jobs"."attempt_count" >= 0),
	CONSTRAINT "comment_moderation_jobs_confidence_check" CHECK ("comment_moderation_jobs"."confidence" IS NULL OR ("comment_moderation_jobs"."confidence" >= 0 AND "comment_moderation_jobs"."confidence" <= 1))
);
--> statement-breakpoint
ALTER TABLE "comment_moderation_jobs" ADD CONSTRAINT "comment_moderation_jobs_comment_id_comments_id_fk" FOREIGN KEY ("comment_id") REFERENCES "public"."comments"("id") ON DELETE cascade ON UPDATE cascade;--> statement-breakpoint
CREATE INDEX "comment_moderation_jobs_status_created_at_idx" ON "comment_moderation_jobs" USING btree ("status","created_at");
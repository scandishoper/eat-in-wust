CREATE TABLE "comment_replies" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"comment_id" uuid NOT NULL,
	"user_id" uuid NOT NULL,
	"reply_to_reply_id" uuid,
	"request_key" uuid NOT NULL,
	"content" text NOT NULL,
	"status" "comment_status" DEFAULT 'PENDING_REVIEW' NOT NULL,
	"published_at" timestamp with time zone,
	"deleted_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "comment_replies_user_request_unique" UNIQUE("user_id","request_key"),
	CONSTRAINT "comment_replies_id_comment_unique" UNIQUE("id","comment_id"),
	CONSTRAINT "comment_replies_text_check" CHECK (char_length(btrim("comment_replies"."content")) BETWEEN 1 AND 500),
	CONSTRAINT "comment_replies_not_self_target_check" CHECK ("comment_replies"."reply_to_reply_id" IS NULL OR "comment_replies"."reply_to_reply_id" <> "comment_replies"."id")
);
--> statement-breakpoint
CREATE TABLE "reply_moderation_jobs" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"reply_id" uuid NOT NULL,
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
	CONSTRAINT "reply_moderation_jobs_reply_unique" UNIQUE("reply_id"),
	CONSTRAINT "reply_moderation_jobs_status_check" CHECK ("reply_moderation_jobs"."status" IN ('PENDING','PROCESSING','COMPLETED','MANUAL_REVIEW','CANCELLED')),
	CONSTRAINT "reply_moderation_jobs_decision_check" CHECK ("reply_moderation_jobs"."decision" IS NULL OR "reply_moderation_jobs"."decision" IN ('PASS','RESTRICT','REVIEW','REJECT')),
	CONSTRAINT "reply_moderation_jobs_attempt_check" CHECK ("reply_moderation_jobs"."attempt_count" >= 0),
	CONSTRAINT "reply_moderation_jobs_confidence_check" CHECK ("reply_moderation_jobs"."confidence" IS NULL OR "reply_moderation_jobs"."confidence" BETWEEN 0 AND 1)
);
--> statement-breakpoint
CREATE TABLE "reply_notifications" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"recipient_user_id" uuid NOT NULL,
	"reply_id" uuid NOT NULL,
	"read_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "reply_notifications_recipient_reply_unique" UNIQUE("recipient_user_id","reply_id")
);
--> statement-breakpoint
CREATE TABLE "reply_reports" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"reply_id" uuid NOT NULL,
	"reporter_user_id" uuid NOT NULL,
	"reason" text NOT NULL,
	"description" text,
	"status" "comment_report_status" DEFAULT 'PENDING' NOT NULL,
	"handled_at" timestamp with time zone,
	"handled_by" uuid,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "reply_reports_reply_reporter_unique" UNIQUE("reply_id","reporter_user_id")
);
--> statement-breakpoint
ALTER TABLE "comment_replies" ADD CONSTRAINT "comment_replies_comment_id_comments_id_fk" FOREIGN KEY ("comment_id") REFERENCES "public"."comments"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "comment_replies" ADD CONSTRAINT "comment_replies_user_id_users_id_fk" FOREIGN KEY ("user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "comment_replies" ADD CONSTRAINT "comment_replies_reply_to_reply_id_comment_replies_id_fk" FOREIGN KEY ("reply_to_reply_id") REFERENCES "public"."comment_replies"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "reply_moderation_jobs" ADD CONSTRAINT "reply_moderation_jobs_reply_id_comment_replies_id_fk" FOREIGN KEY ("reply_id") REFERENCES "public"."comment_replies"("id") ON DELETE cascade ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "reply_notifications" ADD CONSTRAINT "reply_notifications_recipient_user_id_users_id_fk" FOREIGN KEY ("recipient_user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "reply_notifications" ADD CONSTRAINT "reply_notifications_reply_id_comment_replies_id_fk" FOREIGN KEY ("reply_id") REFERENCES "public"."comment_replies"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "reply_reports" ADD CONSTRAINT "reply_reports_reply_id_comment_replies_id_fk" FOREIGN KEY ("reply_id") REFERENCES "public"."comment_replies"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "reply_reports" ADD CONSTRAINT "reply_reports_reporter_user_id_users_id_fk" FOREIGN KEY ("reporter_user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "comment_replies_thread_status_time_idx" ON "comment_replies" USING btree ("comment_id","status","created_at","id");--> statement-breakpoint
CREATE INDEX "comment_replies_user_time_idx" ON "comment_replies" USING btree ("user_id","created_at");--> statement-breakpoint
CREATE INDEX "reply_moderation_jobs_status_time_idx" ON "reply_moderation_jobs" USING btree ("status","created_at");--> statement-breakpoint
CREATE INDEX "reply_notifications_recipient_time_idx" ON "reply_notifications" USING btree ("recipient_user_id","created_at" DESC NULLS LAST,"id" DESC NULLS LAST);--> statement-breakpoint
CREATE INDEX "reply_notifications_unread_idx" ON "reply_notifications" USING btree ("recipient_user_id") WHERE "reply_notifications"."read_at" IS NULL;--> statement-breakpoint
CREATE INDEX "reply_reports_status_time_idx" ON "reply_reports" USING btree ("status","created_at");
--> statement-breakpoint
CREATE TRIGGER replies_moderation_state_trigger
BEFORE INSERT OR UPDATE ON comment_replies
FOR EACH ROW EXECUTE FUNCTION enforce_comment_moderation_state();
--> statement-breakpoint
CREATE FUNCTION enforce_reply_thread() RETURNS trigger AS $$
BEGIN
  IF TG_OP='UPDATE' AND (NEW.comment_id, NEW.user_id, NEW.reply_to_reply_id, NEW.request_key, NEW.content)
    IS DISTINCT FROM (OLD.comment_id, OLD.user_id, OLD.reply_to_reply_id, OLD.request_key, OLD.content) THEN
    RAISE EXCEPTION 'reply identity, target and content are immutable';
  END IF;
  IF TG_OP='INSERT' OR (NEW.status='PUBLISHED' AND OLD.status<>'PUBLISHED') THEN
    PERFORM c.id FROM comments c WHERE c.id=NEW.comment_id AND c.status='PUBLISHED' AND c.deleted_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM comment_media cm JOIN media_assets m ON m.id=cm.media_id
        WHERE cm.comment_id=c.id AND (m.status<>'APPROVED' OR m.deleted_at IS NOT NULL)) FOR SHARE OF c;
    IF NOT FOUND THEN RAISE EXCEPTION 'root comment is not public'; END IF;
  END IF;
  IF TG_OP='INSERT' AND NEW.reply_to_reply_id IS NOT NULL THEN
    PERFORM id FROM comment_replies WHERE id=NEW.reply_to_reply_id AND comment_id=NEW.comment_id
      AND status='PUBLISHED' AND deleted_at IS NULL FOR SHARE;
    IF NOT FOUND THEN RAISE EXCEPTION 'reply target is not public in this thread'; END IF;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
--> statement-breakpoint
CREATE TRIGGER replies_thread_trigger BEFORE INSERT OR UPDATE ON comment_replies
FOR EACH ROW EXECUTE FUNCTION enforce_reply_thread();
--> statement-breakpoint
CREATE FUNCTION notify_published_reply() RETURNS trigger AS $$
DECLARE recipient uuid;
BEGIN
  IF NEW.status='PUBLISHED' AND OLD.status<>'PUBLISHED' THEN
    IF NEW.reply_to_reply_id IS NULL THEN
      SELECT user_id INTO recipient FROM comments WHERE id=NEW.comment_id;
    ELSE
      SELECT user_id INTO recipient FROM comment_replies WHERE id=NEW.reply_to_reply_id AND status='PUBLISHED' AND deleted_at IS NULL;
    END IF;
    IF recipient IS NOT NULL AND recipient<>NEW.user_id THEN
      INSERT INTO reply_notifications (recipient_user_id,reply_id) VALUES (recipient,NEW.id)
      ON CONFLICT (recipient_user_id,reply_id) DO NOTHING;
    END IF;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
--> statement-breakpoint
CREATE TRIGGER replies_notification_trigger AFTER UPDATE OF status ON comment_replies
FOR EACH ROW EXECUTE FUNCTION notify_published_reply();

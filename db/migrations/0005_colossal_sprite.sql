CREATE TYPE "public"."experience_event_type" AS ENUM('RATING_CREATED', 'COMMENT_PUBLISHED', 'COMMENT_QUALITY_BONUS');--> statement-breakpoint
CREATE TABLE "experience_events" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"user_id" uuid NOT NULL,
	"event_type" "experience_event_type" NOT NULL,
	"source_id" uuid NOT NULL,
	"unique_key" text NOT NULL,
	"requested_delta" smallint NOT NULL,
	"awarded_delta" smallint NOT NULL,
	"counts_toward_daily_cap" boolean NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "experience_events_requested_delta_nonnegative_check" CHECK ("experience_events"."requested_delta" >= 0),
	CONSTRAINT "experience_events_awarded_delta_nonnegative_check" CHECK ("experience_events"."awarded_delta" >= 0)
);
--> statement-breakpoint
ALTER TABLE "users" ADD COLUMN "experience" integer DEFAULT 0 NOT NULL;--> statement-breakpoint
ALTER TABLE "experience_events" ADD CONSTRAINT "experience_events_user_id_users_id_fk" FOREIGN KEY ("user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE cascade;--> statement-breakpoint
CREATE UNIQUE INDEX "experience_events_unique_key_unique" ON "experience_events" USING btree ("unique_key");--> statement-breakpoint
CREATE INDEX "experience_events_user_created_at_idx" ON "experience_events" USING btree ("user_id","created_at" DESC NULLS LAST);--> statement-breakpoint

-- Experience rules are enforced in PostgreSQL so Fastify retries and Directus moderation
-- cannot let a client forge or duplicate rewards. The per-user row lock serializes daily-cap checks.
CREATE OR REPLACE FUNCTION award_user_experience(
  p_user_id uuid,
  p_event_type experience_event_type,
  p_source_id uuid
)
RETURNS integer
LANGUAGE plpgsql
AS $$
DECLARE
  v_unique_key text;
  v_requested_delta integer;
  v_awarded_delta integer;
  v_daily_awarded integer;
BEGIN
  CASE p_event_type
    WHEN 'RATING_CREATED' THEN v_requested_delta := 2;
    WHEN 'COMMENT_PUBLISHED' THEN v_requested_delta := 8;
    WHEN 'COMMENT_QUALITY_BONUS' THEN v_requested_delta := 2;
    ELSE RAISE EXCEPTION 'unsupported experience event type: %', p_event_type;
  END CASE;

  v_unique_key := lower(p_event_type::text) || ':' || p_user_id::text || ':' || p_source_id::text;

  -- Serialize all awards for this user before calculating the China-local calendar-day cap.
  PERFORM 1 FROM users WHERE id = p_user_id FOR UPDATE;
  IF NOT FOUND THEN RAISE EXCEPTION 'experience user % does not exist', p_user_id; END IF;

  IF EXISTS (SELECT 1 FROM experience_events WHERE unique_key = v_unique_key) THEN
    RETURN 0;
  END IF;

  SELECT COALESCE(SUM(awarded_delta), 0)::int
    INTO v_daily_awarded
    FROM experience_events
    WHERE user_id = p_user_id
      AND counts_toward_daily_cap = true
      AND (created_at AT TIME ZONE 'Asia/Shanghai')::date = (NOW() AT TIME ZONE 'Asia/Shanghai')::date;

  v_awarded_delta := LEAST(v_requested_delta, GREATEST(0, 30 - v_daily_awarded));

  INSERT INTO experience_events (
    user_id, event_type, source_id, unique_key, requested_delta, awarded_delta, counts_toward_daily_cap
  ) VALUES (
    p_user_id, p_event_type, p_source_id, v_unique_key, v_requested_delta, v_awarded_delta, true
  );

  IF v_awarded_delta > 0 THEN
    UPDATE users SET experience = experience + v_awarded_delta, updated_at = NOW() WHERE id = p_user_id;
  END IF;
  RETURN v_awarded_delta;
END;
$$;--> statement-breakpoint

-- Directus moderates by updating comments.status directly, so publish-time rewards must live
-- in the database rather than in a Fastify-only route. PUBLISHED can only be reached once.
CREATE OR REPLACE FUNCTION award_published_comment_experience()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
  IF NEW.status = 'PUBLISHED' AND OLD.status <> 'PUBLISHED' THEN
    PERFORM award_user_experience(NEW.user_id, 'COMMENT_PUBLISHED', NEW.id);
    IF char_length(NEW.content) >= 40 THEN
      PERFORM award_user_experience(NEW.user_id, 'COMMENT_QUALITY_BONUS', NEW.id);
    END IF;
  END IF;
  RETURN NEW;
END;
$$;--> statement-breakpoint

CREATE TRIGGER comments_award_published_experience
AFTER UPDATE OF status ON comments
FOR EACH ROW
WHEN (OLD.status IS DISTINCT FROM NEW.status)
EXECUTE FUNCTION award_published_comment_experience();

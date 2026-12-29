ALTER TABLE "ratings" ADD COLUMN "score_changed_at" timestamp with time zone;--> statement-breakpoint
CREATE INDEX "ratings_activity_dish_idx" ON "ratings" USING btree (COALESCE("score_changed_at", "created_at"),"dish_id");--> statement-breakpoint
-- Do not backfill with NOW() or updated_at: old identical-score retries changed
-- updated_at. Legacy rows use created_at as a conservative activity lower bound.
CREATE FUNCTION track_rating_score_activity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    NEW.score_changed_at := statement_timestamp();
  ELSIF NEW.score IS DISTINCT FROM OLD.score THEN
    NEW.score_changed_at := statement_timestamp();
  ELSE
    NEW.score_changed_at := OLD.score_changed_at;
  END IF;
  RETURN NEW;
END;
$$;--> statement-breakpoint
CREATE TRIGGER ratings_track_score_activity
  BEFORE INSERT OR UPDATE ON ratings
  FOR EACH ROW EXECUTE FUNCTION track_rating_score_activity();

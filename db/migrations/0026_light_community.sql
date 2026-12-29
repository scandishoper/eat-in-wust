-- Extend the existing moderated discussion root; REVIEW keeps its original shape.
ALTER TABLE comments ADD COLUMN community_kind text NOT NULL DEFAULT 'REVIEW';
ALTER TABLE comments ADD COLUMN related_dish_id uuid REFERENCES dishes(id) ON DELETE RESTRICT;
ALTER TABLE comments ADD COLUMN related_stall_id uuid REFERENCES stalls(id) ON DELETE RESTRICT;
ALTER TABLE comments ADD COLUMN food_name text;
ALTER TABLE comments ADD COLUMN profile_visible boolean NOT NULL DEFAULT false;
ALTER TABLE comments ALTER COLUMN dish_id DROP NOT NULL;
ALTER TABLE comments ALTER COLUMN rating_snapshot DROP NOT NULL;
ALTER TABLE comments ADD CONSTRAINT comments_community_shape CHECK (
  (community_kind='REVIEW' AND dish_id IS NOT NULL AND rating_snapshot IS NOT NULL
    AND related_dish_id IS NULL AND related_stall_id IS NULL)
  OR (community_kind IN ('MEAL','QUESTION') AND dish_id IS NULL AND rating_snapshot IS NULL)
);
ALTER TABLE comments ADD CONSTRAINT comments_community_text CHECK (
  community_kind='REVIEW' OR (char_length(content)<=500 AND
    (community_kind<>'QUESTION' OR char_length(btrim(content))>0))
);
ALTER TABLE comments ADD CONSTRAINT comments_food_name_length CHECK (food_name IS NULL OR char_length(food_name)<=100);
--> statement-breakpoint
ALTER TABLE users ADD COLUMN public_profile_id uuid NOT NULL DEFAULT gen_random_uuid();
ALTER TABLE users ADD COLUMN profile_opened_at timestamptz;
ALTER TABLE users ADD COLUMN profile_include_history boolean NOT NULL DEFAULT false;
CREATE UNIQUE INDEX users_public_profile_id_unique ON users(public_profile_id);
CREATE INDEX comments_community_kind_time_idx ON comments(community_kind,created_at DESC,id DESC);
CREATE INDEX comments_author_public_time_idx ON comments(user_id,created_at DESC,id DESC) WHERE status='PUBLISHED' AND deleted_at IS NULL;
CREATE TABLE community_create_requests (
  user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  request_key uuid NOT NULL,
  request_hash text NOT NULL,
  comment_id uuid NOT NULL REFERENCES comments(id) ON DELETE RESTRICT,
  PRIMARY KEY(user_id,request_key)
);
--> statement-breakpoint
-- A private meal may link one independently moderated public share. No private data is copied implicitly.
CREATE OR REPLACE FUNCTION validate_meal_comment_link() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.linked_comment_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM comments c WHERE c.id=NEW.linked_comment_id AND c.user_id=NEW.user_id
      AND ((c.community_kind='REVIEW' AND c.dish_id=NEW.dish_id)
        OR (c.community_kind='MEAL' AND c.related_dish_id IS NOT DISTINCT FROM NEW.dish_id
          AND (c.related_stall_id IS NULL OR c.related_stall_id=NEW.stall_id)))
  ) THEN RAISE EXCEPTION 'MEAL_COMMENT_NOT_ATTACHABLE'; END IF;
  RETURN NEW;
END $$;
--> statement-breakpoint
-- New post types do not create rating/experience rewards.
CREATE OR REPLACE FUNCTION award_published_comment_experience() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.community_kind='REVIEW' AND NEW.status='PUBLISHED' AND OLD.status<>'PUBLISHED' THEN
    PERFORM award_user_experience(NEW.user_id,'COMMENT_PUBLISHED',NEW.id);
    IF char_length(NEW.content)>=40 THEN
      PERFORM award_user_experience(NEW.user_id,'COMMENT_QUALITY_BONUS',NEW.id);
    END IF;
  END IF;
  RETURN NEW;
END $$;
--> statement-breakpoint
CREATE FUNCTION protect_community_provenance() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF (NEW.community_kind,NEW.related_dish_id,NEW.related_stall_id,NEW.food_name,NEW.profile_visible)
    IS DISTINCT FROM (OLD.community_kind,OLD.related_dish_id,OLD.related_stall_id,OLD.food_name,OLD.profile_visible)
  THEN RAISE EXCEPTION 'COMMUNITY_PROVENANCE_IMMUTABLE'; END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER comments_community_provenance BEFORE UPDATE ON comments
FOR EACH ROW EXECUTE FUNCTION protect_community_provenance();

-- Additive: preserve the real reply target, persist only its display conversation.
ALTER TABLE comment_replies ADD COLUMN branch_root_id uuid;
--> statement-breakpoint
-- The migration runs in one transaction under the ALTER TABLE lock. Preserve historic
-- updated_at while adding derived metadata; restore the state trigger before any new writes.
ALTER TABLE comment_replies DISABLE TRIGGER replies_moderation_state_trigger;
--> statement-breakpoint
WITH RECURSIVE tree AS (
  SELECT id, comment_id, id AS branch_root_id FROM comment_replies WHERE reply_to_reply_id IS NULL
  UNION ALL
  SELECT r.id, r.comment_id, t.branch_root_id FROM comment_replies r
    JOIN tree t ON r.reply_to_reply_id=t.id AND r.comment_id=t.comment_id
) UPDATE comment_replies r SET branch_root_id=t.branch_root_id FROM tree t WHERE r.id=t.id;
--> statement-breakpoint
ALTER TABLE comment_replies ENABLE TRIGGER replies_moderation_state_trigger;
--> statement-breakpoint
-- Fails closed on malformed historic trees rather than silently reparenting them.
ALTER TABLE comment_replies ALTER COLUMN branch_root_id SET NOT NULL;
--> statement-breakpoint
ALTER TABLE comment_replies ADD CONSTRAINT comment_replies_branch_thread_fk
  FOREIGN KEY (branch_root_id,comment_id) REFERENCES comment_replies(id,comment_id) ON DELETE RESTRICT;
--> statement-breakpoint
CREATE INDEX comment_replies_branch_public_time_idx ON comment_replies(branch_root_id,created_at,id)
  WHERE status='PUBLISHED' AND deleted_at IS NULL;
--> statement-breakpoint
CREATE INDEX comment_replies_roots_time_idx ON comment_replies(comment_id,created_at,id)
  WHERE reply_to_reply_id IS NULL;
--> statement-breakpoint
CREATE FUNCTION assign_reply_branch() RETURNS trigger AS $$
BEGIN
  IF TG_OP='UPDATE' THEN
    IF NEW.branch_root_id IS DISTINCT FROM OLD.branch_root_id THEN
      RAISE EXCEPTION 'reply branch is immutable';
    END IF;
  ELSIF NEW.reply_to_reply_id IS NULL THEN
    NEW.branch_root_id := NEW.id;
  ELSE
    SELECT branch_root_id INTO NEW.branch_root_id FROM comment_replies
      WHERE id=NEW.reply_to_reply_id AND comment_id=NEW.comment_id;
    IF NEW.branch_root_id IS NULL THEN RAISE EXCEPTION 'reply target is not public in this thread'; END IF;
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
--> statement-breakpoint
CREATE TRIGGER replies_branch_trigger BEFORE INSERT OR UPDATE ON comment_replies
  FOR EACH ROW EXECUTE FUNCTION assign_reply_branch();
--> statement-breakpoint
CREATE TABLE comment_likes (
  comment_id uuid NOT NULL CONSTRAINT comment_likes_comment_id_comments_id_fk REFERENCES comments(id) ON DELETE CASCADE,
  user_id uuid NOT NULL CONSTRAINT comment_likes_user_id_users_id_fk REFERENCES users(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT comment_likes_comment_id_user_id_pk PRIMARY KEY(comment_id,user_id)
);
--> statement-breakpoint
CREATE TABLE reply_likes (
  reply_id uuid NOT NULL CONSTRAINT reply_likes_reply_id_comment_replies_id_fk REFERENCES comment_replies(id) ON DELETE CASCADE,
  user_id uuid NOT NULL CONSTRAINT reply_likes_user_id_users_id_fk REFERENCES users(id) ON DELETE CASCADE,
  created_at timestamptz NOT NULL DEFAULT now(),
  CONSTRAINT reply_likes_reply_id_user_id_pk PRIMARY KEY(reply_id,user_id)
);
--> statement-breakpoint
-- Only authenticated readers; no IP, fingerprint, content, or session tokens.
CREATE TABLE comment_reads (
  comment_id uuid NOT NULL CONSTRAINT comment_reads_comment_id_comments_id_fk REFERENCES comments(id) ON DELETE CASCADE,
  viewer_id uuid NOT NULL CONSTRAINT comment_reads_viewer_id_users_id_fk REFERENCES users(id) ON DELETE CASCADE,
  read_day date NOT NULL DEFAULT (now() AT TIME ZONE 'Asia/Shanghai')::date,
  CONSTRAINT comment_reads_comment_id_viewer_id_read_day_pk PRIMARY KEY(comment_id,viewer_id,read_day)
);
--> statement-breakpoint
CREATE INDEX comment_reads_viewer_day_idx ON comment_reads(viewer_id,read_day);

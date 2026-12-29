CREATE OR REPLACE FUNCTION enforce_comment_moderation_state()
RETURNS TRIGGER AS $$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.status <> 'PENDING_REVIEW' THEN
      RAISE EXCEPTION 'new comments must start in PENDING_REVIEW';
    END IF;
    RETURN NEW;
  END IF;

  IF OLD.status = 'DELETED' AND NEW.status <> 'DELETED' THEN
    RAISE EXCEPTION 'deleted comments cannot be restored';
  END IF;

  IF OLD.status = 'PUBLISHED' AND NEW.status NOT IN ('PUBLISHED', 'REJECTED', 'DELETED') THEN
    RAISE EXCEPTION 'published comments may only remain published, be rejected, or be deleted';
  END IF;

  IF OLD.status = 'REJECTED' AND NEW.status NOT IN ('REJECTED', 'DELETED') THEN
    RAISE EXCEPTION 'rejected comments may only remain rejected or be deleted';
  END IF;

  IF NEW.status = 'PUBLISHED' AND OLD.status <> 'PUBLISHED' AND NEW.published_at IS NULL THEN
    NEW.published_at = NOW();
  END IF;

  IF NEW.status = 'DELETED' AND OLD.status <> 'DELETED' AND NEW.deleted_at IS NULL THEN
    NEW.deleted_at = NOW();
  END IF;

  NEW.updated_at = NOW();
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;
--> statement-breakpoint
CREATE TRIGGER comments_moderation_state_trigger
BEFORE INSERT OR UPDATE ON comments
FOR EACH ROW EXECUTE FUNCTION enforce_comment_moderation_state();

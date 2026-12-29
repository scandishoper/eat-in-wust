ALTER TYPE "public"."media_purpose" ADD VALUE 'STALL_COVER';--> statement-breakpoint
ALTER TABLE "dishes" ADD COLUMN "ops_revision" integer DEFAULT 1 NOT NULL;--> statement-breakpoint
ALTER TABLE "stalls" ADD COLUMN "cover_mode" text DEFAULT 'AUTO' NOT NULL;--> statement-breakpoint
ALTER TABLE "stalls" ADD COLUMN "cover_media_id" uuid;--> statement-breakpoint
ALTER TABLE "stalls" ADD COLUMN "ops_revision" integer DEFAULT 1 NOT NULL;--> statement-breakpoint
ALTER TABLE "stalls" ADD CONSTRAINT "stalls_cover_media_id_media_assets_id_fk" FOREIGN KEY ("cover_media_id") REFERENCES "public"."media_assets"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
-- Operational audit is SQL-managed, not a Directus-editable business collection.
CREATE TABLE catalog_operations (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  actor_id text, entity_type text NOT NULL, entity_id uuid NOT NULL,
  action text NOT NULL, before_data jsonb, after_data jsonb,
  request_key text, request_hash text,
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(actor_id, request_key)
);--> statement-breakpoint
CREATE INDEX catalog_operations_entity_idx ON catalog_operations(entity_type, entity_id, created_at DESC);--> statement-breakpoint
ALTER TABLE stalls ADD CONSTRAINT stalls_cover_mode_check CHECK (
 (cover_mode IN ('AUTO','NONE') AND cover_media_id IS NULL)
 OR (cover_mode = 'MANUAL' AND cover_media_id IS NOT NULL)
);--> statement-breakpoint
CREATE FUNCTION catalog_before_write() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP = 'UPDATE' THEN
   NEW.ops_revision := OLD.ops_revision + 1;
   NEW.updated_at := now();
   IF NEW.external_id <> OLD.external_id THEN RAISE EXCEPTION 'Catalog external id is immutable'; END IF;
   IF OLD.cover_media_id IS DISTINCT FROM NEW.cover_media_id AND OLD.cover_media_id IS NOT NULL THEN
     UPDATE media_assets SET updated_at = now() WHERE id = OLD.cover_media_id;
   END IF;
 END IF;
 IF TG_TABLE_NAME = 'stalls' AND NEW.cover_media_id IS NOT NULL THEN
   PERFORM 1 FROM media_assets WHERE id = NEW.cover_media_id
     AND purpose::text = 'STALL_COVER' AND status = 'APPROVED' AND deleted_at IS NULL FOR SHARE;
   IF NOT FOUND THEN RAISE EXCEPTION 'Invalid stall cover'; END IF;
 END IF;
 RETURN NEW;
END $$;--> statement-breakpoint
CREATE FUNCTION catalog_after_write() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO catalog_operations(actor_id,entity_type,entity_id,action,before_data,after_data,request_key,request_hash)
 VALUES (NULLIF(current_setting('app.catalog_actor',true),''), TG_TABLE_NAME,NEW.id,TG_OP,
 CASE WHEN TG_OP='UPDATE' THEN to_jsonb(OLD) ELSE NULL END,to_jsonb(NEW),
 NULLIF(current_setting('app.catalog_request_key',true),''),NULLIF(current_setting('app.catalog_request_hash',true),''));
 RETURN NEW;
END $$;--> statement-breakpoint
CREATE TRIGGER stalls_catalog_before BEFORE INSERT OR UPDATE ON stalls FOR EACH ROW EXECUTE FUNCTION catalog_before_write();--> statement-breakpoint
CREATE TRIGGER dishes_catalog_before BEFORE INSERT OR UPDATE ON dishes FOR EACH ROW EXECUTE FUNCTION catalog_before_write();--> statement-breakpoint
CREATE TRIGGER stalls_catalog_after AFTER INSERT OR UPDATE ON stalls FOR EACH ROW EXECUTE FUNCTION catalog_after_write();--> statement-breakpoint
CREATE TRIGGER dishes_catalog_after AFTER INSERT OR UPDATE ON dishes FOR EACH ROW EXECUTE FUNCTION catalog_after_write();

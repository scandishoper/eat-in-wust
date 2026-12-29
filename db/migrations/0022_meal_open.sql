CREATE TABLE "catalog_lead_requests" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"user_id" uuid NOT NULL,
	"lead_id" uuid NOT NULL,
	"request_key" uuid NOT NULL,
	"food_name" text,
	"withdrawn_at" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "catalog_lead_requests_key_unique" UNIQUE("user_id","request_key")
);
--> statement-breakpoint
CREATE TABLE "catalog_leads" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"identity_key" text NOT NULL,
	"type" text NOT NULL,
	"name" text NOT NULL,
	"location_text" text NOT NULL,
	"stall_id" uuid,
	"status" text DEFAULT 'PENDING' NOT NULL,
	"supporter_count" integer DEFAULT 0 NOT NULL,
	"last_requested_at" timestamp with time zone,
	"published_stall_id" uuid,
	"published_dish_id" uuid,
	"review_note" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "catalog_leads_identity_key_unique" UNIQUE("identity_key"),
	CONSTRAINT "catalog_leads_type_check" CHECK (("catalog_leads"."type"='STALL' AND "catalog_leads"."stall_id" IS NULL) OR ("catalog_leads"."type"='DISH' AND "catalog_leads"."stall_id" IS NOT NULL)),
	CONSTRAINT "catalog_leads_status_check" CHECK ("catalog_leads"."status" IN ('PENDING','REVIEWING','INCLUDED','DEFERRED')),
	CONSTRAINT "catalog_leads_publication_check" CHECK (("catalog_leads"."status"='INCLUDED' AND (("catalog_leads"."type"='STALL' AND "catalog_leads"."published_stall_id" IS NOT NULL AND "catalog_leads"."published_dish_id" IS NULL) OR ("catalog_leads"."type"='DISH' AND "catalog_leads"."published_dish_id" IS NOT NULL AND "catalog_leads"."published_stall_id" IS NULL))) OR ("catalog_leads"."status"<>'INCLUDED' AND "catalog_leads"."published_stall_id" IS NULL AND "catalog_leads"."published_dish_id" IS NULL))
);
--> statement-breakpoint
CREATE TABLE "comment_create_requests" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid() NOT NULL,
	"user_id" uuid NOT NULL,
	"request_key" uuid NOT NULL,
	"comment_id" uuid NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	CONSTRAINT "comment_create_requests_user_key_unique" UNIQUE("user_id","request_key")
);
--> statement-breakpoint
ALTER TABLE "meal_records" ALTER COLUMN "dish_id" DROP NOT NULL;--> statement-breakpoint
ALTER TABLE "meal_records" ADD COLUMN "source_kind" text DEFAULT 'DISH' NOT NULL;--> statement-breakpoint
ALTER TABLE "meal_records" ADD COLUMN "stall_id" uuid;--> statement-breakpoint
ALTER TABLE "catalog_lead_requests" ADD CONSTRAINT "catalog_lead_requests_user_id_users_id_fk" FOREIGN KEY ("user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "catalog_lead_requests" ADD CONSTRAINT "catalog_lead_requests_lead_id_catalog_leads_id_fk" FOREIGN KEY ("lead_id") REFERENCES "public"."catalog_leads"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "catalog_leads" ADD CONSTRAINT "catalog_leads_stall_id_stalls_id_fk" FOREIGN KEY ("stall_id") REFERENCES "public"."stalls"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "catalog_leads" ADD CONSTRAINT "catalog_leads_published_stall_id_stalls_id_fk" FOREIGN KEY ("published_stall_id") REFERENCES "public"."stalls"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "catalog_leads" ADD CONSTRAINT "catalog_leads_published_dish_id_dishes_id_fk" FOREIGN KEY ("published_dish_id") REFERENCES "public"."dishes"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "comment_create_requests" ADD CONSTRAINT "comment_create_requests_user_id_users_id_fk" FOREIGN KEY ("user_id") REFERENCES "public"."users"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "comment_create_requests" ADD CONSTRAINT "comment_create_requests_comment_id_comments_id_fk" FOREIGN KEY ("comment_id") REFERENCES "public"."comments"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
CREATE INDEX "catalog_lead_requests_user_idx" ON "catalog_lead_requests" USING btree ("user_id","created_at" DESC NULLS LAST);--> statement-breakpoint
CREATE INDEX "catalog_lead_requests_lead_idx" ON "catalog_lead_requests" USING btree ("lead_id");--> statement-breakpoint
CREATE INDEX "catalog_leads_status_idx" ON "catalog_leads" USING btree ("status","supporter_count" DESC NULLS LAST);--> statement-breakpoint
ALTER TABLE "meal_records" ADD CONSTRAINT "meal_records_stall_id_stalls_id_fk" FOREIGN KEY ("stall_id") REFERENCES "public"."stalls"("id") ON DELETE restrict ON UPDATE no action;--> statement-breakpoint
ALTER TABLE "meal_records" ADD CONSTRAINT "meal_records_comment_unique" UNIQUE("linked_comment_id");--> statement-breakpoint
ALTER TABLE "meal_records" ADD CONSTRAINT "meal_records_source_check" CHECK (("meal_records"."source_kind"='DISH' AND "meal_records"."dish_id" IS NOT NULL) OR ("meal_records"."source_kind"='STALL' AND "meal_records"."dish_id" IS NULL AND "meal_records"."stall_id" IS NOT NULL) OR ("meal_records"."source_kind"='CUSTOM' AND "meal_records"."dish_id" IS NULL AND "meal_records"."stall_id" IS NULL));
--> statement-breakpoint
-- No business rows are rewritten. Existing DISH rows keep their original snapshots.
CREATE FUNCTION validate_open_meal_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.source_kind='DISH' AND NEW.stall_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM dishes WHERE id=NEW.dish_id AND stall_id=NEW.stall_id) THEN
    RAISE EXCEPTION 'MEAL_STALL_MISMATCH';
  END IF;
  IF TG_OP='UPDATE' AND OLD.linked_comment_id IS NOT NULL AND (NEW.linked_comment_id IS DISTINCT FROM OLD.linked_comment_id OR NEW.dish_id IS DISTINCT FROM OLD.dish_id) THEN
    RAISE EXCEPTION 'LINKED_MEAL_SOURCE_LOCKED';
  END IF;
  RETURN NEW;
END $$;
--> statement-breakpoint
CREATE TRIGGER open_meal_source_guard BEFORE INSERT OR UPDATE ON meal_records FOR EACH ROW EXECUTE FUNCTION validate_open_meal_source();
--> statement-breakpoint
CREATE FUNCTION validate_catalog_lead() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.type='DISH' AND NEW.published_dish_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM dishes WHERE id=NEW.published_dish_id AND stall_id=NEW.stall_id) THEN
    RAISE EXCEPTION 'LEAD_DISH_STALL_MISMATCH';
  END IF;
  IF char_length(btrim(NEW.name)) NOT BETWEEN 1 AND 80 OR char_length(btrim(NEW.location_text)) NOT BETWEEN 1 AND 120 THEN RAISE EXCEPTION 'INVALID_LEAD_TEXT'; END IF;
  NEW.updated_at=now();RETURN NEW;
END $$;
--> statement-breakpoint
CREATE TRIGGER catalog_lead_guard BEFORE INSERT OR UPDATE ON catalog_leads FOR EACH ROW EXECUTE FUNCTION validate_catalog_lead();
--> statement-breakpoint
CREATE FUNCTION validate_catalog_lead_request() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE oldlead catalog_leads; newlead catalog_leads;
BEGIN
  IF TG_OP='UPDATE' THEN
    IF NEW.user_id<>OLD.user_id OR NEW.request_key<>OLD.request_key OR NEW.food_name IS DISTINCT FROM OLD.food_name OR NEW.created_at<>OLD.created_at THEN RAISE EXCEPTION 'LEAD_REQUEST_IMMUTABLE'; END IF;
    IF NEW.lead_id<>OLD.lead_id THEN
      SELECT * INTO oldlead FROM catalog_leads WHERE id=OLD.lead_id;
      SELECT * INTO newlead FROM catalog_leads WHERE id=NEW.lead_id;
      IF oldlead.type<>newlead.type OR oldlead.stall_id IS DISTINCT FROM newlead.stall_id THEN RAISE EXCEPTION 'LEAD_MERGE_TYPE_MISMATCH'; END IF;
    END IF;
    IF OLD.withdrawn_at IS NOT NULL AND NEW.withdrawn_at IS DISTINCT FROM OLD.withdrawn_at THEN RAISE EXCEPTION 'LEAD_WITHDRAWAL_IMMUTABLE'; END IF;
  END IF;
  RETURN NEW;
END $$;
--> statement-breakpoint
CREATE TRIGGER catalog_lead_request_guard BEFORE INSERT OR UPDATE ON catalog_lead_requests FOR EACH ROW EXECUTE FUNCTION validate_catalog_lead_request();
--> statement-breakpoint
CREATE FUNCTION refresh_catalog_lead_counts() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE targets uuid[]; target uuid;
BEGIN
  IF TG_OP='INSERT' THEN targets=ARRAY[NEW.lead_id];
  ELSIF TG_OP='DELETE' THEN targets=ARRAY[OLD.lead_id];
  ELSE targets=ARRAY[OLD.lead_id,NEW.lead_id]; END IF;
  -- Ordered locks, then a fresh READ COMMITTED query: concurrent supporters cannot lose counts.
  PERFORM id FROM catalog_leads WHERE id=ANY(targets) ORDER BY id FOR UPDATE;
  FOR target IN SELECT DISTINCT unnest(targets) LOOP
    UPDATE catalog_leads SET supporter_count=(SELECT count(DISTINCT user_id) FROM catalog_lead_requests WHERE lead_id=target AND withdrawn_at IS NULL),
      last_requested_at=(SELECT max(created_at) FROM catalog_lead_requests WHERE lead_id=target AND withdrawn_at IS NULL) WHERE id=target;
  END LOOP;
  RETURN NULL;
END $$;
--> statement-breakpoint
CREATE TRIGGER catalog_lead_counts AFTER INSERT OR UPDATE OR DELETE ON catalog_lead_requests FOR EACH ROW EXECUTE FUNCTION refresh_catalog_lead_counts();

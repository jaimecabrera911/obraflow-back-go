CREATE TABLE IF NOT EXISTS "crm_deal_surveys" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"deal_id" uuid NOT NULL,
	"visit_date" date,
	"notes" text,
	"updated_by" uuid,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE IF NOT EXISTS "crm_deal_survey_photos" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"deal_id" uuid NOT NULL,
	"area" text NOT NULL,
	"caption" text,
	"content_type" text NOT NULL,
	"file_size" integer NOT NULL,
	"image_data" bytea NOT NULL,
	"created_by" uuid,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS "crm_deal_surveys_deal_unique" ON "crm_deal_surveys" ("deal_id");
CREATE INDEX IF NOT EXISTS "crm_deal_surveys_tenant_idx" ON "crm_deal_surveys" ("tenant_id");
CREATE INDEX IF NOT EXISTS "crm_deal_survey_photos_tenant_deal_idx" ON "crm_deal_survey_photos" ("tenant_id", "deal_id", "created_at");
DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'crm_deal_surveys_tenant_id_tenants_id_fkey') THEN
		ALTER TABLE "crm_deal_surveys" ADD CONSTRAINT "crm_deal_surveys_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'crm_deal_surveys_deal_id_crm_deals_id_fkey') THEN
		ALTER TABLE "crm_deal_surveys" ADD CONSTRAINT "crm_deal_surveys_deal_id_crm_deals_id_fkey" FOREIGN KEY ("deal_id") REFERENCES "crm_deals"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'crm_deal_surveys_updated_by_users_id_fkey') THEN
		ALTER TABLE "crm_deal_surveys" ADD CONSTRAINT "crm_deal_surveys_updated_by_users_id_fkey" FOREIGN KEY ("updated_by") REFERENCES "users"("id") ON DELETE SET NULL;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'crm_deal_survey_photos_tenant_id_tenants_id_fkey') THEN
		ALTER TABLE "crm_deal_survey_photos" ADD CONSTRAINT "crm_deal_survey_photos_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'crm_deal_survey_photos_deal_id_crm_deals_id_fkey') THEN
		ALTER TABLE "crm_deal_survey_photos" ADD CONSTRAINT "crm_deal_survey_photos_deal_id_crm_deals_id_fkey" FOREIGN KEY ("deal_id") REFERENCES "crm_deals"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'crm_deal_survey_photos_created_by_users_id_fkey') THEN
		ALTER TABLE "crm_deal_survey_photos" ADD CONSTRAINT "crm_deal_survey_photos_created_by_users_id_fkey" FOREIGN KEY ("created_by") REFERENCES "users"("id") ON DELETE SET NULL;
	END IF;
END $$;

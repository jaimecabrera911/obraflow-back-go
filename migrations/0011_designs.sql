CREATE TABLE IF NOT EXISTS "design_projects" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"deal_id" uuid,
	"lead_ref" text,
	"project_name" text NOT NULL,
	"client_name" text NOT NULL,
	"client_phone" text DEFAULT '' NOT NULL,
	"client_address" text DEFAULT '' NOT NULL,
	"active_version_id" text NOT NULL,
	"versions" jsonb DEFAULT '[]'::jsonb NOT NULL,
	"created_by" uuid,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE INDEX IF NOT EXISTS "design_projects_tenant_idx" ON "design_projects" ("tenant_id", "updated_at" DESC);
CREATE INDEX IF NOT EXISTS "design_projects_deal_idx" ON "design_projects" ("tenant_id", "deal_id");
DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'design_projects_tenant_id_tenants_id_fkey') THEN
		ALTER TABLE "design_projects" ADD CONSTRAINT "design_projects_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'design_projects_deal_id_crm_deals_id_fkey') THEN
		ALTER TABLE "design_projects" ADD CONSTRAINT "design_projects_deal_id_crm_deals_id_fkey" FOREIGN KEY ("deal_id") REFERENCES "crm_deals"("id") ON DELETE SET NULL;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'design_projects_created_by_users_id_fkey') THEN
		ALTER TABLE "design_projects" ADD CONSTRAINT "design_projects_created_by_users_id_fkey" FOREIGN KEY ("created_by") REFERENCES "users"("id") ON DELETE SET NULL;
	END IF;
END $$;

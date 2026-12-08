CREATE TABLE IF NOT EXISTS "budgets" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"deal_id" uuid,
	"lead_ref" text,
	"client_name" text NOT NULL,
	"title" text NOT NULL,
	"version" integer DEFAULT 1 NOT NULL,
	"status" text DEFAULT 'draft' NOT NULL,
	"tax_scheme" text DEFAULT 'aiu' NOT NULL,
	"admin_percentage" double precision DEFAULT 10 NOT NULL,
	"contingency_percentage" double precision DEFAULT 5 NOT NULL,
	"utility_percentage" double precision DEFAULT 5 NOT NULL,
	"vat_percentage" double precision DEFAULT 19 NOT NULL,
	"seller_commission_percentage" double precision DEFAULT 3 NOT NULL,
	"seller_name" text,
	"chapters" jsonb DEFAULT '[]'::jsonb NOT NULL,
	"signature" jsonb,
	"created_by" uuid,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE INDEX IF NOT EXISTS "budgets_tenant_idx" ON "budgets" ("tenant_id", "updated_at" DESC);
CREATE INDEX IF NOT EXISTS "budgets_deal_idx" ON "budgets" ("tenant_id", "deal_id");
DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'budgets_tenant_id_tenants_id_fkey') THEN
		ALTER TABLE "budgets" ADD CONSTRAINT "budgets_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'budgets_deal_id_crm_deals_id_fkey') THEN
		ALTER TABLE "budgets" ADD CONSTRAINT "budgets_deal_id_crm_deals_id_fkey" FOREIGN KEY ("deal_id") REFERENCES "crm_deals"("id") ON DELETE SET NULL;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'budgets_created_by_users_id_fkey') THEN
		ALTER TABLE "budgets" ADD CONSTRAINT "budgets_created_by_users_id_fkey" FOREIGN KEY ("created_by") REFERENCES "users"("id") ON DELETE SET NULL;
	END IF;
END $$;

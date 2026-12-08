CREATE TABLE "crm_deals" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"client_id" uuid NOT NULL,
	"branch_id" uuid NOT NULL,
	"assigned_user_id" uuid,
	"title" text NOT NULL,
	"stage" text DEFAULT 'prospecting' NOT NULL,
	"currency" text DEFAULT 'USD' NOT NULL,
	"estimated_value" bigint DEFAULT 0 NOT NULL,
	"expected_close_date" timestamp with time zone,
	"lost_reason" text,
	"notes" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE INDEX "crm_deals_tenant_idx" ON "crm_deals" ("tenant_id");CREATE INDEX "crm_deals_client_idx" ON "crm_deals" ("client_id");CREATE INDEX "crm_deals_branch_stage_idx" ON "crm_deals" ("branch_id","stage");ALTER TABLE "crm_deals" ADD CONSTRAINT "crm_deals_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;ALTER TABLE "crm_deals" ADD CONSTRAINT "crm_deals_client_id_crm_clients_id_fkey" FOREIGN KEY ("client_id") REFERENCES "crm_clients"("id") ON DELETE RESTRICT;ALTER TABLE "crm_deals" ADD CONSTRAINT "crm_deals_branch_id_branches_id_fkey" FOREIGN KEY ("branch_id") REFERENCES "branches"("id") ON DELETE RESTRICT;ALTER TABLE "crm_deals" ADD CONSTRAINT "crm_deals_assigned_user_id_users_id_fkey" FOREIGN KEY ("assigned_user_id") REFERENCES "users"("id") ON DELETE SET NULL;

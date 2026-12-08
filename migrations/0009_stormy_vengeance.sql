CREATE TABLE "project_budget_items" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"project_id" uuid NOT NULL,
	"source_quote_item_id" uuid,
	"position" integer NOT NULL,
	"category" text NOT NULL,
	"description" text NOT NULL,
	"unit" text NOT NULL,
	"quantity" bigint NOT NULL,
	"unit_price" bigint NOT NULL,
	"total_price" bigint NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE "projects" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"branch_id" uuid NOT NULL,
	"client_id" uuid NOT NULL,
	"deal_id" uuid,
	"code" text NOT NULL,
	"name" text NOT NULL,
	"status" text DEFAULT 'planning' NOT NULL,
	"currency" text DEFAULT 'USD' NOT NULL,
	"initial_budget" bigint DEFAULT 0 NOT NULL,
	"start_date" timestamp with time zone,
	"estimated_end_date" timestamp with time zone,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
ALTER TABLE "crm_deals" ADD COLUMN "project_id" uuid;CREATE INDEX "project_budget_items_project_idx" ON "project_budget_items" ("project_id");CREATE UNIQUE INDEX "projects_tenant_code_unique" ON "projects" ("tenant_id","code");CREATE UNIQUE INDEX "projects_deal_unique" ON "projects" ("deal_id");CREATE INDEX "projects_tenant_idx" ON "projects" ("tenant_id");CREATE INDEX "projects_branch_idx" ON "projects" ("branch_id");CREATE INDEX "projects_client_idx" ON "projects" ("client_id");ALTER TABLE "crm_deals" ADD CONSTRAINT "crm_deals_project_id_projects_id_fkey" FOREIGN KEY ("project_id") REFERENCES "projects"("id") ON DELETE SET NULL;ALTER TABLE "project_budget_items" ADD CONSTRAINT "project_budget_items_project_id_projects_id_fkey" FOREIGN KEY ("project_id") REFERENCES "projects"("id") ON DELETE CASCADE;ALTER TABLE "project_budget_items" ADD CONSTRAINT "project_budget_items_gI6F7Zf7p6ka_fkey" FOREIGN KEY ("source_quote_item_id") REFERENCES "crm_quote_items"("id") ON DELETE SET NULL;ALTER TABLE "projects" ADD CONSTRAINT "projects_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;ALTER TABLE "projects" ADD CONSTRAINT "projects_branch_id_branches_id_fkey" FOREIGN KEY ("branch_id") REFERENCES "branches"("id") ON DELETE RESTRICT;ALTER TABLE "projects" ADD CONSTRAINT "projects_client_id_crm_clients_id_fkey" FOREIGN KEY ("client_id") REFERENCES "crm_clients"("id") ON DELETE RESTRICT;ALTER TABLE "projects" ADD CONSTRAINT "projects_deal_id_crm_deals_id_fkey" FOREIGN KEY ("deal_id") REFERENCES "crm_deals"("id") ON DELETE SET NULL;

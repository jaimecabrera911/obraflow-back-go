ALTER TABLE "projects" ALTER COLUMN "branch_id" DROP NOT NULL;
ALTER TABLE "projects" ALTER COLUMN "client_id" DROP NOT NULL;
ALTER TABLE "projects" ADD COLUMN IF NOT EXISTS "address" text DEFAULT '' NOT NULL;
ALTER TABLE "projects" ADD COLUMN IF NOT EXISTS "client_name" text DEFAULT '' NOT NULL;
ALTER TABLE "projects" ADD COLUMN IF NOT EXISTS "budget_id" uuid;

DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'projects_budget_id_budgets_id_fkey') THEN
		ALTER TABLE "projects" ADD CONSTRAINT "projects_budget_id_budgets_id_fkey" FOREIGN KEY ("budget_id") REFERENCES "budgets"("id") ON DELETE SET NULL;
	END IF;
END $$;

CREATE TABLE IF NOT EXISTS "project_costing_chapters" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL REFERENCES "tenants"("id") ON DELETE CASCADE,
	"project_id" uuid NOT NULL REFERENCES "projects"("id") ON DELETE CASCADE,
	"order_index" integer DEFAULT 0 NOT NULL,
	"name" text NOT NULL,
	"base_cost" double precision DEFAULT 0 NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX IF NOT EXISTS "project_costing_chapters_project_idx" ON "project_costing_chapters" ("tenant_id", "project_id", "order_index");

CREATE TABLE IF NOT EXISTS "project_expenses" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL REFERENCES "tenants"("id") ON DELETE CASCADE,
	"project_id" uuid NOT NULL REFERENCES "projects"("id") ON DELETE CASCADE,
	"chapter_id" uuid REFERENCES "project_costing_chapters"("id") ON DELETE SET NULL,
	"concept" text NOT NULL,
	"category" text NOT NULL,
	"registered_by" text NOT NULL,
	"amount" double precision NOT NULL,
	"receipt_url" text NOT NULL,
	"vendor" text DEFAULT '' NOT NULL,
	"expense_date" text NOT NULL,
	"notes" text,
	"created_by" uuid REFERENCES "users"("id") ON DELETE SET NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX IF NOT EXISTS "project_expenses_project_idx" ON "project_expenses" ("tenant_id", "project_id", "created_at" DESC);

CREATE TABLE IF NOT EXISTS "project_change_orders" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL REFERENCES "tenants"("id") ON DELETE CASCADE,
	"project_id" uuid NOT NULL REFERENCES "projects"("id") ON DELETE CASCADE,
	"chapter_id" uuid REFERENCES "project_costing_chapters"("id") ON DELETE SET NULL,
	"title" text NOT NULL,
	"description" text DEFAULT '' NOT NULL,
	"cost_amount" double precision DEFAULT 0 NOT NULL,
	"sale_amount" double precision DEFAULT 0 NOT NULL,
	"status" text DEFAULT 'pending_signature' NOT NULL,
	"requested_by" text NOT NULL,
	"approved_at" timestamp with time zone,
	"client_signature" text,
	"created_by" uuid REFERENCES "users"("id") ON DELETE SET NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX IF NOT EXISTS "project_change_orders_project_idx" ON "project_change_orders" ("tenant_id", "project_id", "created_at" DESC);

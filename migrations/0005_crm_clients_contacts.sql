CREATE TABLE "crm_clients" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"branch_id" uuid NOT NULL,
	"name" text NOT NULL,
	"tax_id" text,
	"email" citext,
	"phone" text,
	"address" text,
	"city" text,
	"notes" text,
	"status" text DEFAULT 'active' NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE TABLE "crm_contacts" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"client_id" uuid NOT NULL,
	"name" text NOT NULL,
	"job_title" text,
	"email" citext,
	"phone" text,
	"is_primary" boolean DEFAULT false NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE UNIQUE INDEX "crm_clients_tenant_tax_id_unique" ON "crm_clients" ("tenant_id","tax_id") WHERE "status" = 'active' AND "tax_id" IS NOT NULL;CREATE INDEX "crm_clients_tenant_idx" ON "crm_clients" ("tenant_id");CREATE INDEX "crm_clients_branch_idx" ON "crm_clients" ("branch_id");CREATE INDEX "crm_contacts_client_idx" ON "crm_contacts" ("client_id");CREATE UNIQUE INDEX "crm_contacts_client_primary_unique" ON "crm_contacts" ("client_id") WHERE "is_primary" = true;ALTER TABLE "crm_clients" ADD CONSTRAINT "crm_clients_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;ALTER TABLE "crm_clients" ADD CONSTRAINT "crm_clients_branch_id_branches_id_fkey" FOREIGN KEY ("branch_id") REFERENCES "branches"("id") ON DELETE RESTRICT;ALTER TABLE "crm_contacts" ADD CONSTRAINT "crm_contacts_client_id_crm_clients_id_fkey" FOREIGN KEY ("client_id") REFERENCES "crm_clients"("id") ON DELETE CASCADE;

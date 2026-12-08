CREATE TABLE "branches" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"name" text NOT NULL,
	"code" citext NOT NULL,
	"is_default" boolean DEFAULT false NOT NULL,
	"status" text DEFAULT 'active' NOT NULL,
	"address" text,
	"city" text,
	"phone" text,
	"email" citext,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE UNIQUE INDEX "branches_tenant_code_unique" ON "branches" ("tenant_id","code");CREATE UNIQUE INDEX "branches_tenant_default_unique" ON "branches" ("tenant_id") WHERE "is_default" = true;CREATE INDEX "branches_tenant_idx" ON "branches" ("tenant_id");ALTER TABLE "branches" ADD CONSTRAINT "branches_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;

CREATE TABLE IF NOT EXISTS "project_expense_receipts" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL REFERENCES "tenants"("id") ON DELETE CASCADE,
	"project_id" uuid NOT NULL REFERENCES "projects"("id") ON DELETE CASCADE,
	"content_type" text NOT NULL,
	"file_size" integer NOT NULL,
	"image_data" bytea NOT NULL,
	"created_by" uuid REFERENCES "users"("id") ON DELETE SET NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX IF NOT EXISTS "project_expense_receipts_tenant_project_idx" ON "project_expense_receipts" ("tenant_id", "project_id");

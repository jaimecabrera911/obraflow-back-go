CREATE TABLE IF NOT EXISTS "project_daily_logs" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL REFERENCES "tenants"("id") ON DELETE CASCADE,
	"project_id" uuid NOT NULL REFERENCES "projects"("id") ON DELETE CASCADE,
	"log_date" date NOT NULL,
	"weather" text NOT NULL,
	"officials_count" integer NOT NULL DEFAULT 0,
	"helpers_count" integer NOT NULL DEFAULT 0,
	"downtime_hours" double precision NOT NULL DEFAULT 0,
	"downtime_reason" text NOT NULL DEFAULT '',
	"notes" text NOT NULL DEFAULT '',
	"visible_to_client" boolean NOT NULL DEFAULT false,
	"author_name" text NOT NULL DEFAULT '',
	"author_role" text NOT NULL DEFAULT '',
	"created_by" uuid REFERENCES "users"("id") ON DELETE SET NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX IF NOT EXISTS "project_daily_logs_tenant_project_date_idx"
	ON "project_daily_logs" ("tenant_id", "project_id", "log_date" DESC);

CREATE INDEX IF NOT EXISTS "project_daily_logs_public_idx"
	ON "project_daily_logs" ("project_id", "visible_to_client");

CREATE TABLE IF NOT EXISTS "project_daily_log_photos" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL REFERENCES "tenants"("id") ON DELETE CASCADE,
	"project_id" uuid NOT NULL REFERENCES "projects"("id") ON DELETE CASCADE,
	"log_id" uuid NOT NULL REFERENCES "project_daily_logs"("id") ON DELETE CASCADE,
	"caption" text NOT NULL DEFAULT '',
	"content_type" text NOT NULL,
	"file_size" integer NOT NULL,
	"image_data" bytea NOT NULL,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);

CREATE INDEX IF NOT EXISTS "project_daily_log_photos_tenant_project_log_idx"
	ON "project_daily_log_photos" ("tenant_id", "project_id", "log_id");

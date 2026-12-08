CREATE TABLE IF NOT EXISTS "design_photos" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"design_id" uuid NOT NULL,
	"content_type" text NOT NULL,
	"file_size" integer NOT NULL,
	"image_data" bytea NOT NULL,
	"created_by" uuid,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE INDEX IF NOT EXISTS "design_photos_tenant_design_idx" ON "design_photos" ("tenant_id", "design_id");
DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'design_photos_tenant_id_tenants_id_fkey') THEN
		ALTER TABLE "design_photos" ADD CONSTRAINT "design_photos_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'design_photos_design_id_design_projects_id_fkey') THEN
		ALTER TABLE "design_photos" ADD CONSTRAINT "design_photos_design_id_design_projects_id_fkey" FOREIGN KEY ("design_id") REFERENCES "design_projects"("id") ON DELETE CASCADE;
	END IF;
	IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'design_photos_created_by_users_id_fkey') THEN
		ALTER TABLE "design_photos" ADD CONSTRAINT "design_photos_created_by_users_id_fkey" FOREIGN KEY ("created_by") REFERENCES "users"("id") ON DELETE SET NULL;
	END IF;
END $$;

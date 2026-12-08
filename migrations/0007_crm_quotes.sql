CREATE TABLE "crm_quote_items" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"quote_id" uuid NOT NULL,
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
CREATE TABLE "crm_quotes" (
	"id" uuid PRIMARY KEY DEFAULT gen_random_uuid(),
	"tenant_id" uuid NOT NULL,
	"deal_id" uuid NOT NULL,
	"code" text NOT NULL,
	"status" text DEFAULT 'draft' NOT NULL,
	"currency" text DEFAULT 'USD' NOT NULL,
	"tax_rate" integer DEFAULT 0 NOT NULL,
	"subtotal" bigint DEFAULT 0 NOT NULL,
	"tax_amount" bigint DEFAULT 0 NOT NULL,
	"total" bigint DEFAULT 0 NOT NULL,
	"valid_until" timestamp with time zone,
	"notes" text,
	"created_at" timestamp with time zone DEFAULT now() NOT NULL,
	"updated_at" timestamp with time zone DEFAULT now() NOT NULL
);
CREATE INDEX "crm_quote_items_quote_idx" ON "crm_quote_items" ("quote_id");CREATE UNIQUE INDEX "crm_quotes_tenant_code_unique" ON "crm_quotes" ("tenant_id","code");CREATE INDEX "crm_quotes_deal_idx" ON "crm_quotes" ("deal_id");ALTER TABLE "crm_quote_items" ADD CONSTRAINT "crm_quote_items_quote_id_crm_quotes_id_fkey" FOREIGN KEY ("quote_id") REFERENCES "crm_quotes"("id") ON DELETE CASCADE;ALTER TABLE "crm_quotes" ADD CONSTRAINT "crm_quotes_tenant_id_tenants_id_fkey" FOREIGN KEY ("tenant_id") REFERENCES "tenants"("id") ON DELETE CASCADE;ALTER TABLE "crm_quotes" ADD CONSTRAINT "crm_quotes_deal_id_crm_deals_id_fkey" FOREIGN KEY ("deal_id") REFERENCES "crm_deals"("id") ON DELETE RESTRICT;

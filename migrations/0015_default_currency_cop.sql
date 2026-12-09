-- Alinea la moneda por defecto con la del mercado objetivo (COP).
-- Los registros existentes en USD se conservan intactos; solo cambian los defaults
-- de columna y el DEFAULT aplicado a las columnas de las nuevas tablas.

ALTER TABLE "crm_deals" ALTER COLUMN "currency" SET DEFAULT 'COP';
ALTER TABLE "crm_quotes" ALTER COLUMN "currency" SET DEFAULT 'COP';
ALTER TABLE "projects" ALTER COLUMN "currency" SET DEFAULT 'COP';

-- DEVELOPMENT/TEST ONLY. Production recovery must use a fix-forward migration.
-- Once any actual shipping cost has been stored, dropping these columns loses
-- information and cannot reconstruct the old profit semantics safely.
DROP TRIGGER IF EXISTS campaign_sales_derive_shipping_cost_trg ON campaign_sales;
DROP FUNCTION IF EXISTS public.campaign_sales_derive_shipping_cost();

-- Estimated rows are the only reversible case: restore the exact pre-000053
-- stored profit before dropping the estimate and its provenance. Actual costs
-- are deliberately not added back because this down migration is unsafe once
-- they exist; not_applicable rows have no shipping to restore.
UPDATE campaign_sales
SET net_profit_cents = net_profit_cents + shipping_cost_cents
WHERE shipping_cost_source = 'estimated';

ALTER TABLE campaign_sales
    DROP COLUMN shipping_cost_source,
    DROP COLUMN shipping_cost_cents;

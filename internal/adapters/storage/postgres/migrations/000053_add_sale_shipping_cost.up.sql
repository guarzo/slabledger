-- Persist the shipping cost included in each sale's net profit. The empty
-- source default is a rollback-window input sentinel only: the compatibility
-- trigger below replaces it before INSERT constraints are checked.
ALTER TABLE campaign_sales
    ADD COLUMN shipping_cost_cents  BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN shipping_cost_source TEXT NOT NULL DEFAULT '';

-- Legacy sale profits were stored before shipping was represented separately.
-- Classify from the raw stored channel: only these four exact values require no
-- shipping; every other value receives the estimate. The high-value surcharge
-- starts strictly above 20,000 cents.
UPDATE campaign_sales
SET shipping_cost_cents = CASE
        WHEN sale_channel IN ('inperson', 'local', 'gamestop', 'cardshow') THEN 0
        ELSE 600 + CASE WHEN sale_price_cents > 20000 THEN 1000 ELSE 0 END
    END,
    shipping_cost_source = CASE
        WHEN sale_channel IN ('inperson', 'local', 'gamestop', 'cardshow')
            THEN 'not_applicable'
        ELSE 'estimated'
    END;

-- Preserve the historical profit calculation exactly. Purchase buy cost and
-- other mutable inputs may have changed since a sale was recorded, so do not
-- recompute profit from joined data; subtract only the newly derived shipping.
UPDATE campaign_sales
SET net_profit_cents = net_profit_cents - shipping_cost_cents;

ALTER TABLE campaign_sales
    ADD CONSTRAINT campaign_sales_shipping_cost_nonnegative
        CHECK (shipping_cost_cents >= 0),
    ADD CONSTRAINT campaign_sales_shipping_cost_source_valid
        CHECK (shipping_cost_source IN ('actual', 'estimated', 'not_applicable'));

-- Rollback-window compatibility for an old application image. Old-shaped
-- INSERTs omit both shipping columns, leaving shipping_cost_source at its empty
-- default. Derive the same rule as inventory.ResolveShippingCost and subtract
-- the derived cost exactly once. New-shaped INSERTs provide a non-empty source;
-- their cost and already-adjusted profit remain untouched.
CREATE OR REPLACE FUNCTION public.campaign_sales_derive_shipping_cost() RETURNS trigger AS $$
BEGIN
    IF NEW.shipping_cost_source IS NULL OR NEW.shipping_cost_source = '' THEN
        IF NEW.sale_channel IN ('inperson', 'local', 'gamestop', 'cardshow') THEN
            NEW.shipping_cost_cents := 0;
            NEW.shipping_cost_source := 'not_applicable';
        ELSE
            NEW.shipping_cost_cents := 600
                + CASE WHEN NEW.sale_price_cents > 20000 THEN 1000 ELSE 0 END;
            NEW.shipping_cost_source := 'estimated';
        END IF;
        NEW.net_profit_cents := NEW.net_profit_cents - NEW.shipping_cost_cents;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER campaign_sales_derive_shipping_cost_trg
    BEFORE INSERT ON campaign_sales
    FOR EACH ROW EXECUTE FUNCTION public.campaign_sales_derive_shipping_cost();

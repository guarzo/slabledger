package postgres

import (
	"context"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/stretchr/testify/require"
)

// TestMigration000053ShippingCosts exercises the shipping-cost migration from
// its v52 fixture through backfill, rollback-window INSERT compatibility, and a
// development-only down/up round trip for estimate-only rows.
func TestMigration000053ShippingCosts(t *testing.T) {
	db := requireTestDB(t)
	ctx := context.Background()

	t.Cleanup(func() { resetSchemaAndMigrate(t, db) })

	_, err := db.ExecContext(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`)
	require.NoError(t, err)

	driver, err := migratepgx.WithInstance(db.DB, &migratepgx.Config{})
	require.NoError(t, err)
	src, err := iofs.New(MigrationsFS, "migrations")
	require.NoError(t, err)
	m, err := migrate.NewWithInstance("iofs", src, "pgx5", driver)
	require.NoError(t, err)

	require.NoError(t, m.Migrate(52))
	seedMigration000053Fixture(t, ctx, db)

	// The stored sale profit was calculated while this purchase cost 1,000.
	// Changing the purchase later proves the migration subtracts shipping from
	// the frozen profit instead of recomputing profit from mutable purchase data.
	_, err = db.ExecContext(ctx, `UPDATE campaign_purchases SET buy_cost_cents = 8000 WHERE id = 'p-mutable'`)
	require.NoError(t, err)

	require.NoError(t, m.Steps(1))

	backfillCases := []struct {
		id         string
		wantCost   int64
		wantSource string
		wantProfit int64
	}{
		{id: "s-exact", wantCost: 600, wantSource: "estimated", wantProfit: 18400},
		{id: "s-above", wantCost: 1600, wantSource: "estimated", wantProfit: 17401},
		{id: "s-inperson", wantCost: 0, wantSource: "not_applicable", wantProfit: 9000},
		{id: "s-local", wantCost: 0, wantSource: "not_applicable", wantProfit: 9000},
		{id: "s-gamestop", wantCost: 0, wantSource: "not_applicable", wantProfit: 9000},
		{id: "s-cardshow", wantCost: 0, wantSource: "not_applicable", wantProfit: 9000},
		{id: "s-other", wantCost: 600, wantSource: "estimated", wantProfit: 8400},
		{id: "s-mutable", wantCost: 600, wantSource: "estimated", wantProfit: 8400},
	}
	for _, tc := range backfillCases {
		t.Run("backfill "+tc.id, func(t *testing.T) {
			requireSaleShipping(t, ctx, db, tc.id, tc.wantCost, tc.wantSource, tc.wantProfit)
		})
	}

	insertMigration000053Purchases(t, ctx, db)

	// Old image shape: omitting both new columns must estimate shipping and
	// subtract it from the old image's unadjusted profit exactly once.
	_, err = db.ExecContext(ctx, `
		INSERT INTO campaign_sales
			(id, purchase_id, sale_channel, sale_price_cents, sale_date, net_profit_cents)
		VALUES ('s-old-shape', 'p-old-shape', 'ebay', 10000, '2026-02-01', 9000)`)
	require.NoError(t, err)
	requireSaleShipping(t, ctx, db, "s-old-shape", 600, "estimated", 8400)

	_, err = db.ExecContext(ctx, `
		INSERT INTO campaign_sales
			(id, purchase_id, sale_channel, sale_price_cents, sale_date, net_profit_cents)
		VALUES
			('s-old-no-shipping', 'p-old-no-shipping', 'cardshow', 10000, '2026-02-01', 9000),
			('s-old-high-value', 'p-old-high-value', 'ebay', 20001, '2026-02-01', 19001)`)
	require.NoError(t, err)
	requireSaleShipping(t, ctx, db, "s-old-no-shipping", 0, "not_applicable", 9000)
	requireSaleShipping(t, ctx, db, "s-old-high-value", 1600, "estimated", 17401)

	// New image shape: an explicit source means the cost and already-adjusted
	// profit are authoritative; the compatibility trigger must not subtract again.
	_, err = db.ExecContext(ctx, `
		INSERT INTO campaign_sales
			(id, purchase_id, sale_channel, sale_price_cents, sale_date, net_profit_cents,
			 shipping_cost_cents, shipping_cost_source)
		VALUES ('s-new-shape', 'p-new-shape', 'ebay', 25000, '2026-02-01', 23400,
			1600, 'estimated')`)
	require.NoError(t, err)
	requireSaleShipping(t, ctx, db, "s-new-shape", 1600, "estimated", 23400)

	// Zero is a valid measured cost, not the sentinel for a missing actual.
	_, err = db.ExecContext(ctx, `
		INSERT INTO campaign_sales
			(id, purchase_id, sale_channel, sale_price_cents, sale_date, net_profit_cents,
			 shipping_cost_cents, shipping_cost_source)
		VALUES ('s-actual-zero', 'p-actual-zero', 'ebay', 10000, '2026-02-01', 9000,
			0, 'actual')`)
	require.NoError(t, err)
	requireSaleShipping(t, ctx, db, "s-actual-zero", 0, "actual", 9000)

	nullCases := []struct {
		name       string
		columnName string
		query      string
	}{
		{
			name:       "NULL source is not repaired",
			columnName: "shipping_cost_source",
			query: `INSERT INTO campaign_sales
				(id, purchase_id, sale_channel, sale_price_cents, sale_date,
				 shipping_cost_cents, shipping_cost_source, net_profit_cents)
				VALUES ('s-null-source', 'p-null-source', 'ebay', 10000, '2026-02-01', 0, NULL, 9000)`,
		},
		{
			name:       "NULL cost fails",
			columnName: "shipping_cost_cents",
			query: `INSERT INTO campaign_sales
				(id, purchase_id, sale_channel, sale_price_cents, sale_date,
				 shipping_cost_cents, shipping_cost_source, net_profit_cents)
				VALUES ('s-null-cost', 'p-null-cost', 'ebay', 10000, '2026-02-01', NULL, 'actual', 9000)`,
		},
		{
			name:       "NULL profit fails",
			columnName: "net_profit_cents",
			query: `INSERT INTO campaign_sales
				(id, purchase_id, sale_channel, sale_price_cents, sale_date,
				 shipping_cost_cents, shipping_cost_source, net_profit_cents)
				VALUES ('s-null-profit', 'p-null-profit', 'ebay', 10000, '2026-02-01', 0, 'actual', NULL)`,
		},
	}
	for _, tc := range nullCases {
		t.Run(tc.name, func(t *testing.T) {
			_, insertErr := db.ExecContext(ctx, tc.query)
			require.Error(t, insertErr)
			require.ErrorContains(t, insertErr, `null value in column "`+tc.columnName+`"`)
			require.ErrorContains(t, insertErr, "violates not-null constraint")
		})
	}

	_, err = db.ExecContext(ctx, `
		INSERT INTO campaign_sales
			(id, purchase_id, sale_channel, sale_price_cents, sale_date,
			 shipping_cost_cents, shipping_cost_source)
		VALUES ('s-negative', 'p-negative', 'ebay', 10000, '2026-02-01', -1, 'actual')`)
	require.Error(t, err, "negative shipping costs must be rejected")

	_, err = db.ExecContext(ctx, `
		INSERT INTO campaign_sales
			(id, purchase_id, sale_channel, sale_price_cents, sale_date,
			 shipping_cost_cents, shipping_cost_source)
		VALUES ('s-invalid-source', 'p-invalid-source', 'ebay', 10000, '2026-02-01', 0, 'invented')`)
	require.Error(t, err, "unknown shipping sources must be rejected")

	// The down migration is only safe for development/test estimate-only data.
	// Remove the actual-cost row before proving estimated rows round-trip exactly.
	_, err = db.ExecContext(ctx, `DELETE FROM campaign_sales WHERE id = 's-actual-zero'`)
	require.NoError(t, err)

	estimateRoundTrip := []struct {
		id         string
		downProfit int64
		upCost     int64
		upProfit   int64
	}{
		{id: "s-exact", downProfit: 19000, upCost: 600, upProfit: 18400},
		{id: "s-above", downProfit: 19001, upCost: 1600, upProfit: 17401},
		{id: "s-other", downProfit: 9000, upCost: 600, upProfit: 8400},
		{id: "s-mutable", downProfit: 9000, upCost: 600, upProfit: 8400},
		{id: "s-old-shape", downProfit: 9000, upCost: 600, upProfit: 8400},
		{id: "s-new-shape", downProfit: 25000, upCost: 1600, upProfit: 23400},
	}

	require.NoError(t, m.Steps(-1))
	for _, tc := range estimateRoundTrip {
		requireSaleProfit(t, ctx, db, tc.id, tc.downProfit)
	}

	require.NoError(t, m.Steps(1))
	for _, tc := range estimateRoundTrip {
		requireSaleShipping(t, ctx, db, tc.id, tc.upCost, "estimated", tc.upProfit)
	}
	for _, id := range []string{"s-inperson", "s-local", "s-gamestop", "s-cardshow"} {
		requireSaleShipping(t, ctx, db, id, 0, "not_applicable", 9000)
	}
}

func seedMigration000053Fixture(t *testing.T, ctx context.Context, db *DB) {
	t.Helper()
	_, err := db.ExecContext(ctx, `
		INSERT INTO campaigns (id, name) VALUES ('camp-shipping', 'Shipping migration');

		INSERT INTO campaign_purchases
			(id, campaign_id, card_name, cert_number, buy_cost_cents, purchase_date)
		SELECT id, 'camp-shipping', id, id, buy_cost, '2026-01-01'
		FROM (VALUES
			('p-exact', 1000::bigint),
			('p-above', 1000::bigint),
			('p-inperson', 1000::bigint),
			('p-local', 1000::bigint),
			('p-gamestop', 1000::bigint),
			('p-cardshow', 1000::bigint),
			('p-other', 1000::bigint),
			('p-mutable', 1000::bigint)
		) AS fixture(id, buy_cost);

		INSERT INTO campaign_sales
			(id, purchase_id, sale_channel, sale_price_cents, sale_date, net_profit_cents)
		VALUES
			('s-exact', 'p-exact', 'ebay', 20000, '2026-01-15', 19000),
			('s-above', 'p-above', 'ebay', 20001, '2026-01-15', 19001),
			('s-inperson', 'p-inperson', 'inperson', 10000, '2026-01-15', 9000),
			('s-local', 'p-local', 'local', 10000, '2026-01-15', 9000),
			('s-gamestop', 'p-gamestop', 'gamestop', 10000, '2026-01-15', 9000),
			('s-cardshow', 'p-cardshow', 'cardshow', 10000, '2026-01-15', 9000),
			('s-other', 'p-other', 'other-raw-channel', 10000, '2026-01-15', 9000),
			('s-mutable', 'p-mutable', 'ebay', 10000, '2026-01-15', 9000)`)
	require.NoError(t, err)
}

func insertMigration000053Purchases(t *testing.T, ctx context.Context, db *DB) {
	t.Helper()
	_, err := db.ExecContext(ctx, `
		INSERT INTO campaign_purchases
			(id, campaign_id, card_name, cert_number, purchase_date)
		SELECT id, 'camp-shipping', id, id, '2026-02-01'
		FROM (VALUES
			('p-old-shape'),
			('p-old-no-shipping'),
			('p-old-high-value'),
			('p-new-shape'),
			('p-actual-zero'),
			('p-null-source'),
			('p-null-cost'),
			('p-null-profit'),
			('p-negative'),
			('p-invalid-source')
		) AS fixture(id)`)
	require.NoError(t, err)
}

func requireSaleShipping(
	t *testing.T,
	ctx context.Context,
	db *DB,
	id string,
	wantCost int64,
	wantSource string,
	wantProfit int64,
) {
	t.Helper()
	var cost, profit int64
	var source string
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT shipping_cost_cents, shipping_cost_source, net_profit_cents
		FROM campaign_sales WHERE id = $1`, id).Scan(&cost, &source, &profit))
	require.Equal(t, wantCost, cost, "sale %s shipping cost", id)
	require.Equal(t, wantSource, source, "sale %s shipping source", id)
	require.Equal(t, wantProfit, profit, "sale %s net profit", id)
}

func requireSaleProfit(t *testing.T, ctx context.Context, db *DB, id string, wantProfit int64) {
	t.Helper()
	var profit int64
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT net_profit_cents FROM campaign_sales WHERE id = $1`, id).Scan(&profit))
	require.Equal(t, wantProfit, profit, "sale %s net profit", id)
}

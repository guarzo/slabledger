package postgres

import (
	"testing"
	"time"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/domain/portfolio"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
	"github.com/stretchr/testify/require"
)

func TestShippingPNL(t *testing.T) {
	db := setupTestDB(t)
	ctx := t.Context()
	logger := mocks.NewMockLogger()
	analytics := NewAnalyticsStore(db.DB, logger)
	purchases := NewPurchaseStore(db.DB, logger)
	sales := NewSaleStore(db.DB, logger)
	const campaign = "shipping-pnl"
	for _, c := range []struct{ id, phase string }{
		{campaign, "active"}, {"paused", "pending"}, {"archived", "closed"}, {inventory.ExternalCampaignID, "active"},
	} {
		_, err := db.ExecContext(ctx, `INSERT INTO campaigns (id, name, phase, created_at, updated_at) VALUES ($1, $1, $2, NOW(), NOW())`, c.id, c.phase)
		require.NoError(t, err)
	}
	for _, row := range []struct {
		campaign                     string
		date                         string
		channel                      inventory.SaleChannel
		price, fee, shipping, profit int
		source                       inventory.ShippingCostSource
	}{
		{campaign, "2026-08-01", inventory.SaleChannelEbay, 7000, 300, 600, 1100, inventory.ShippingCostEstimated},
		{campaign, "2026-07-31", inventory.SaleChannelLocal, 5500, 0, 0, 500, inventory.ShippingCostNotApplicable},
		{campaign: campaign}, // unsold inventory retains its cost basis
		{"paused", "2026-08-02", inventory.SaleChannelEbay, 6000, 100, 600, 300, inventory.ShippingCostEstimated},
		{campaign: "paused"},
		{"archived", "2026-08-02", inventory.SaleChannelLocal, 5250, 0, 0, 250, inventory.ShippingCostNotApplicable},
		{inventory.ExternalCampaignID, "2026-08-02", inventory.SaleChannelEbay, 9000, 100, 800, 3100, inventory.ShippingCostActual},
	} {
		p := makeTestPurchase()
		p.CampaignID = row.campaign
		p.BuyCostCents = 5000
		require.NoError(t, purchases.CreatePurchase(ctx, p))
		if row.date != "" {
			s := makeTestSale(p.ID)
			s.SaleDate, s.SaleChannel = row.date, row.channel
			s.SalePriceCents, s.SaleFeeCents, s.NetProfitCents = row.price, row.fee, row.profit
			s.ShippingCostCents, s.ShippingCostSource = row.shipping, row.source
			require.NoError(t, sales.CreateSale(ctx, s))
		}
	}
	t.Run("campaign totals", func(t *testing.T) {
		pnl, err := analytics.GetCampaignPNL(ctx, campaign)
		require.NoError(t, err)
		require.Equal(t, 600, pnl.TotalShippingCents)
		require.Equal(t, 12500, pnl.TotalRevenueCents)
		require.Equal(t, 300, pnl.TotalFeesCents)
		require.Equal(t, 1600, pnl.NetProfitCents)
		require.Equal(t, 1600.0/15000, pnl.ROI)
	})
	for _, tc := range []struct {
		name                            string
		load                            func() ([]inventory.ChannelPNL, error)
		shipping, revenue, fees, profit int
	}{
		{"campaign channels", func() ([]inventory.ChannelPNL, error) { return analytics.GetPNLByChannel(ctx, campaign) }, 600, 7000, 300, 1100},
		{"global channels", func() ([]inventory.ChannelPNL, error) { return analytics.GetGlobalPNLByChannel(ctx) }, 1200, 13000, 400, 1400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			channels, err := tc.load()
			require.NoError(t, err)
			require.Len(t, channels, 2)
			// Ordered by profit; the external eBay sale must not enter either rollup.
			ebay := channels[0]
			require.Equal(t, inventory.SaleChannelEbay, ebay.Channel)
			require.Equal(t, tc.shipping, ebay.ShippingCents)
			require.Equal(t, tc.revenue, ebay.RevenueCents)
			require.Equal(t, tc.fees, ebay.FeesCents)
			require.Equal(t, tc.profit, ebay.NetProfitCents)
			require.Zero(t, channels[1].ShippingCents)
		})
	}
	t.Run("live and snapshot health", func(t *testing.T) {
		svc := portfolio.NewService(NewCampaignStore(db.DB, logger), analytics, NewFinanceStore(db.DB, logger), logger)
		live, err := svc.GetPortfolioHealth(ctx)
		require.NoError(t, err)
		snapshot, err := svc.GetSnapshot(ctx)
		require.NoError(t, err)
		for _, tc := range []struct {
			name        string
			health      *inventory.PortfolioHealth
			realizedROI float64
		}{
			// Realized ROI retains its own date and campaign scope: pending
			// sales count for live ROI, but not for snapshot ROI.
			{"live", live, 1400.0 / 10000}, {"snapshot", snapshot.Health, 1100.0 / 5000},
		} {
			t.Run(tc.name, func(t *testing.T) {
				h := tc.health
				// Active: 11600 recovered, 3400 at risk. Paused: 5300 recovered,
				// 4700 at risk. Neither closed nor external inventory counts.
				require.Equal(t, 16900, h.TotalRecovered)
				require.Equal(t, 8100, h.TotalAtRisk)
				require.Equal(t, -8100.0/25000, h.OverallROI)
				byID := map[string]inventory.CampaignHealth{}
				for _, c := range h.Campaigns {
					byID[c.CampaignID] = c
				}
				require.Len(t, byID, 2)
				require.Equal(t, 3400, byID[campaign].CapitalAtRisk)
				require.Equal(t, 4700, byID["paused"].CapitalAtRisk)
				require.Equal(t, 1600.0/15000, byID[campaign].ROI)
				require.Equal(t, tc.realizedROI, h.RealizedROI)
			})
		}
	})
}

func TestWeeklyShippingIncludesRecentSaleOfOlderPurchase(t *testing.T) {
	db := setupTestDB(t)
	ctx, logger := t.Context(), mocks.NewMockLogger()
	analytics := NewAnalyticsStore(db.DB, logger)
	purchases := NewPurchaseStore(db.DB, logger)
	svc := portfolio.NewService(NewCampaignStore(db.DB, logger), analytics, NewFinanceStore(db.DB, logger), logger)
	_, err := db.ExecContext(ctx, `INSERT INTO campaigns (id, name, phase, created_at, updated_at) VALUES ('camp-1', 'Test', 'active', NOW(), NOW())`)
	require.NoError(t, err)
	now := time.Now()
	today, old := now.Format(time.DateOnly), now.AddDate(0, -6, 0).Format(time.DateOnly)
	sold, unsold, stale := makeTestPurchase(), makeTestPurchase(), makeTestPurchase()
	sold.PurchaseDate, unsold.PurchaseDate, stale.PurchaseDate = old, today, old
	for _, p := range []*inventory.Purchase{sold, unsold, stale} {
		require.NoError(t, purchases.CreatePurchase(ctx, p))
	}
	sale := makeTestSale(sold.ID)
	sale.SaleDate, sale.SaleChannel = today, inventory.SaleChannelEbay
	sale.ShippingCostSource, sale.ShippingCostCents = inventory.ShippingCostEstimated, 600
	sale.NetProfitCents = 400 // 6000 sale - 5000 purchase - 600 shipping
	require.NoError(t, NewSaleStore(db.DB, logger).CreateSale(ctx, sale))

	review, err := svc.GetWeeklyReviewSummary(ctx)
	require.NoError(t, err)
	history, err := svc.GetWeeklyHistory(ctx, 1)
	require.NoError(t, err)
	require.Len(t, history, 1)
	snapshot, err := svc.GetSnapshot(ctx)
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		week *inventory.WeeklyReviewSummary
	}{
		{"review", review}, {"history", &history[0]}, {"snapshot", snapshot.WeeklyReview},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, 1, tc.week.PurchasesThisWeek)
			require.Equal(t, 1, tc.week.SalesThisWeek)
			require.Equal(t, 400, tc.week.ProfitThisWeekCents)
			require.Len(t, tc.week.ByChannel, 1)
			require.Equal(t, 600, tc.week.ByChannel[0].ShippingCents)
		})
	}
	// The inclusive cutoff admits both kinds of activity, not all history.
	rows, err := analytics.GetAllPurchasesWithSales(ctx, inventory.WithSinceDate(today))
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, unsold.ID, rows[0].Purchase.ID)
	require.Equal(t, sold.ID, rows[1].Purchase.ID)
}

func TestGrossTimingMetrics_CapitalTimelineAnd30dRecovery(t *testing.T) {
	db := setupTestDB(t)
	ctx := t.Context()
	logger := mocks.NewMockLogger()
	analytics := NewAnalyticsStore(db.DB, logger)
	financeStore := NewFinanceStore(db.DB, logger)
	purchases := NewPurchaseStore(db.DB, logger)
	sales := NewSaleStore(db.DB, logger)
	svc := portfolio.NewService(NewCampaignStore(db.DB, logger), analytics, financeStore, logger)

	_, err := db.ExecContext(ctx, `TRUNCATE TABLE invoices`)
	require.NoError(t, err)

	// Zero / no-data baseline before any purchases or sales exist.
	emptyTimeline, err := svc.GetCapitalTimeline(ctx)
	require.NoError(t, err)
	require.Empty(t, emptyTimeline.DataPoints)
	require.Empty(t, emptyTimeline.InvoiceDates)

	emptyRaw, err := financeStore.GetCapitalRawData(ctx)
	require.NoError(t, err)
	require.Zero(t, emptyRaw.OutstandingCents)
	require.Zero(t, emptyRaw.RecoveryRate30dCents)
	require.Zero(t, emptyRaw.RecoveryRate30dPriorCents)
	emptySummary := inventory.ComputeCapitalSummary(emptyRaw)
	require.Equal(t, inventory.WeeksToCoverNoData, emptySummary.WeeksToCover)
	require.Equal(t, inventory.TrendStable, emptySummary.RecoveryTrend)
	require.Equal(t, inventory.AlertOK, emptySummary.AlertLevel)

	for _, id := range []string{"gross-camp", inventory.ExternalCampaignID} {
		_, err := db.ExecContext(ctx, `INSERT INTO campaigns (id, name, phase, created_at, updated_at) VALUES ($1, $1, 'active', NOW(), NOW())`, id)
		require.NoError(t, err)
	}

	var recentDate, priorDate, purchaseDate string
	err = db.QueryRowContext(ctx, `SELECT
		TO_CHAR(CURRENT_DATE - INTERVAL '20 days', 'YYYY-MM-DD'),
		TO_CHAR(CURRENT_DATE - INTERVAL '40 days', 'YYYY-MM-DD'),
		TO_CHAR(CURRENT_DATE - INTERVAL '5 days', 'YYYY-MM-DD')`).Scan(&purchaseDate, &priorDate, &recentDate)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `INSERT INTO invoices (id, invoice_date, paid_cents, status) VALUES ('inv-gross', $1, 2000, 'partial')`, purchaseDate)
	require.NoError(t, err)

	// Recent shipped sale (within 30d), prior-window shipped sale (31-60d), and external shipped sale.
	seedSale := func(campaignID, pDate, sDate string, buyCost, salePrice, fee, shipping int) {
		p := makeTestPurchase()
		p.CampaignID = campaignID
		p.PurchaseDate = pDate
		p.InvoiceDate = pDate
		p.BuyCostCents = buyCost
		p.PSASourcingFeeCents = 0
		require.NoError(t, purchases.CreatePurchase(ctx, p))

		s := makeTestSale(p.ID)
		s.SaleDate = sDate
		s.SaleChannel = inventory.SaleChannelEbay
		s.SalePriceCents = salePrice
		s.SaleFeeCents = fee
		s.ShippingCostCents = shipping
		s.ShippingCostSource = inventory.ShippingCostEstimated
		s.NetProfitCents = inventory.CalculateNetProfit(salePrice, buyCost, 0, fee, shipping)
		require.NoError(t, sales.CreateSale(ctx, s))
	}

	seedSale("gross-camp", priorDate, priorDate, 6000, 10000, 1000, 600)
	seedSale("gross-camp", purchaseDate, recentDate, 5000, 12000, 1200, 600)
	seedSale(inventory.ExternalCampaignID, purchaseDate, recentDate, 0, 9000, 900, 600)

	// Capital timeline must sum gross sale_price_cents (excluding external campaign),
	// never subtracting sale fees or outbound shipping.
	timeline, err := svc.GetCapitalTimeline(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{purchaseDate}, timeline.InvoiceDates)
	require.Equal(t, []inventory.DailyCapitalPoint{
		{
			Date:                    priorDate,
			CumulativeSpendCents:    6000,
			CumulativeRecoveryCents: 10000, // gross 10000, not net 8400
			OutstandingCents:        -4000,
		},
		{
			Date:                    purchaseDate,
			CumulativeSpendCents:    11000,
			CumulativeRecoveryCents: 10000,
			OutstandingCents:        1000,
		},
		{
			Date:                    recentDate,
			CumulativeSpendCents:    11000,
			CumulativeRecoveryCents: 22000, // 10000 + gross 12000 (external 9000 excluded; fees/shipping not subtracted)
			OutstandingCents:        -11000,
		},
	}, timeline.DataPoints)

	// 30-day and prior 30-day recovery velocity sum gross sale_price_cents across campaign_sales.
	raw, err := financeStore.GetCapitalRawData(ctx)
	require.NoError(t, err)
	require.Equal(t, 9000, raw.OutstandingCents)           // (6000 + 5000) - 2000 paid
	require.Equal(t, 21000, raw.RecoveryRate30dCents)      // gross 12000 + 9000, not net of fees/shipping
	require.Equal(t, 10000, raw.RecoveryRate30dPriorCents) // gross 10000, not net 8400
	summary := inventory.ComputeCapitalSummary(raw)
	require.InDelta(t, float64(9000)/(float64(21000)/inventory.WeeksPerMonth), summary.WeeksToCover, 0.0001)
	require.Equal(t, inventory.TrendImproving, summary.RecoveryTrend)
}

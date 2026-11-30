package postgres

import (
	"testing"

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

package portfolio

import (
	"testing"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/stretchr/testify/require"
)

func TestWeeklyChannelPNLIncludesOnlyThisWeeksShipping(t *testing.T) {
	rows := []inventory.PurchaseWithSale{
		{Sale: &inventory.Sale{SaleDate: "2026-08-03", SaleChannel: inventory.SaleChannelEbay, SalePriceCents: 5000, SaleFeeCents: 500, ShippingCostCents: 600, NetProfitCents: 900}},
		{Sale: &inventory.Sale{SaleDate: "2026-08-09", SaleChannel: inventory.SaleChannelEbay, SalePriceCents: 3000, SaleFeeCents: 300, ShippingCostCents: 400, NetProfitCents: -200}},
		{Sale: &inventory.Sale{SaleDate: "2026-08-04", SaleChannel: inventory.SaleChannelLocal, SalePriceCents: 4000, NetProfitCents: 1000}},
		{Sale: &inventory.Sale{SaleDate: "2026-08-02", SaleChannel: inventory.SaleChannelEbay, SalePriceCents: 7000, ShippingCostCents: 600, NetProfitCents: 2200}},
	}
	summary := computeWeekSummary(rows, "2026-08-03", "2026-08-09", "2026-07-27", "2026-08-02")
	require.ElementsMatch(t, []inventory.ChannelPNL{
		{Channel: inventory.SaleChannelEbay, SaleCount: 2, RevenueCents: 8000, FeesCents: 800, ShippingCents: 1000, NetProfitCents: 700},
		{Channel: inventory.SaleChannelLocal, SaleCount: 1, RevenueCents: 4000, NetProfitCents: 1000},
	}, summary.ByChannel)
	require.Equal(t, 1700, summary.ProfitThisWeekCents)
	require.Equal(t, 2200, summary.ProfitLastWeekCents)
}

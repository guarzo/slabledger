package inventory

import (
	"testing"

	"github.com/guarzo/slabledger/internal/domain/constants"
)

func TestEffectiveChannelFeePct(t *testing.T) {
	c := &Campaign{EbayFeePct: 0.10}
	tests := []struct {
		channel SaleChannel
		want    float64
	}{
		{SaleChannelEbay, 0.10},
		{SaleChannelTCGPlayer, 0.10},
		{SaleChannelWebsite, DefaultWebsiteFeePct},
		{SaleChannelInPerson, 0},
	}
	for _, tt := range tests {
		if got := EffectiveChannelFeePct(tt.channel, c); got != tt.want {
			t.Errorf("EffectiveChannelFeePct(%s)=%v want %v", tt.channel, got, tt.want)
		}
	}
}

func TestEffectiveFeePct(t *testing.T) {
	tests := []struct {
		name     string
		campaign *Campaign
		want     float64
	}{
		{
			name:     "returns campaign fee when set",
			campaign: &Campaign{EbayFeePct: 0.10},
			want:     0.10,
		},
		{
			name:     "returns default when campaign fee is zero",
			campaign: &Campaign{EbayFeePct: 0},
			want:     constants.DefaultMarketplaceFeePct,
		},
		{
			name:     "returns campaign fee when set to non-standard value",
			campaign: &Campaign{EbayFeePct: 0.08},
			want:     0.08,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := EffectiveFeePct(tt.campaign)
			if got != tt.want {
				t.Errorf("EffectiveFeePct() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCalculateSaleFee(t *testing.T) {
	campaign := &Campaign{EbayFeePct: 0.1235}

	tests := []struct {
		name           string
		channel        SaleChannel
		salePriceCents int
		wantFee        int
	}{
		{"ebay 100 dollars", SaleChannelEbay, 10000, 1235},
		{"legacy tcgplayer maps to ebay", SaleChannelTCGPlayer, 10000, 1235},
		{"website 3pct", SaleChannelWebsite, 10000, 300},
		{"inperson no fee", SaleChannelInPerson, 10000, 0},
		{"legacy local maps to inperson", SaleChannelLocal, 10000, 0},
		{"legacy gamestop maps to inperson", SaleChannelGameStop, 10000, 0},
		{"legacy other maps to inperson", SaleChannelOther, 10000, 0},
		{"legacy cardshow maps to inperson", SaleChannelCardShow, 10000, 0},
		{"legacy doubleholo maps to inperson", SaleChannelDoubleHolo, 10000, 0},
		{"ebay 500 dollars", SaleChannelEbay, 50000, 6175},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CalculateSaleFee(tt.channel, tt.salePriceCents, campaign)
			if got != tt.wantFee {
				t.Errorf("CalculateSaleFee(%s, %d) = %d, want %d", tt.channel, tt.salePriceCents, got, tt.wantFee)
			}
		})
	}
}

func TestCalculateSaleFee_DefaultEbayPct(t *testing.T) {
	campaign := &Campaign{EbayFeePct: 0}
	got := CalculateSaleFee(SaleChannelEbay, 10000, campaign)
	if got != 1235 {
		t.Errorf("CalculateSaleFee with default fee = %d, want 1235", got)
	}
}

func TestCalculateNetProfit(t *testing.T) {
	net := CalculateNetProfit(75000, 50000, 300, 9263, 1600)
	want := 75000 - 50000 - 300 - 9263 - 1600
	if net != want {
		t.Errorf("CalculateNetProfit = %d, want %d", net, want)
	}
}

func TestNormalizeChannel(t *testing.T) {
	tests := []struct {
		input SaleChannel
		want  SaleChannel
	}{
		{SaleChannelEbay, SaleChannelEbay},
		{SaleChannelTCGPlayer, SaleChannelEbay},
		{SaleChannelWebsite, SaleChannelWebsite},
		{SaleChannelInPerson, SaleChannelInPerson},
		{SaleChannelLocal, SaleChannelInPerson},
		{SaleChannelGameStop, SaleChannelInPerson},
		{SaleChannelCardShow, SaleChannelInPerson},
		{SaleChannelOther, SaleChannelInPerson},
		{SaleChannelDoubleHolo, SaleChannelInPerson},
		{SaleChannel("unknown"), SaleChannelInPerson},
	}

	for _, tt := range tests {
		t.Run(string(tt.input), func(t *testing.T) {
			got := NormalizeChannel(tt.input)
			if got != tt.want {
				t.Errorf("NormalizeChannel(%s) = %s, want %s", tt.input, got, tt.want)
			}
		})
	}
}

func TestResolveShippingCost(t *testing.T) {
	intPtr := func(v int) *int { return &v }

	tests := []struct {
		name           string
		channel        SaleChannel
		salePriceCents int
		actual         *int
		wantCost       int
		wantSource     ShippingCostSource
	}{
		{
			name:           "eBay 20,000 cents -> 600 estimated",
			channel:        SaleChannelEbay,
			salePriceCents: 20000,
			actual:         nil,
			wantCost:       600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "eBay 20,001 cents -> 1600 estimated",
			channel:        SaleChannelEbay,
			salePriceCents: 20001,
			actual:         nil,
			wantCost:       1600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "eBay actual 425 -> 425 actual",
			channel:        SaleChannelEbay,
			salePriceCents: 20000,
			actual:         intPtr(425),
			wantCost:       425,
			wantSource:     ShippingCostActual,
		},
		{
			name:           "eBay actual zero -> zero actual",
			channel:        SaleChannelEbay,
			salePriceCents: 20000,
			actual:         intPtr(0),
			wantCost:       0,
			wantSource:     ShippingCostActual,
		},
		{
			name:           "eBay negative actual falls back to estimate",
			channel:        SaleChannelEbay,
			salePriceCents: 20000,
			actual:         intPtr(-50),
			wantCost:       600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "TCGPlayer missing actual -> estimated",
			channel:        SaleChannelTCGPlayer,
			salePriceCents: 15000,
			actual:         nil,
			wantCost:       600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "Website missing actual -> estimated",
			channel:        SaleChannelWebsite,
			salePriceCents: 25000,
			actual:         nil,
			wantCost:       1600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "DoubleHolo missing actual -> estimated",
			channel:        SaleChannelDoubleHolo,
			salePriceCents: 10000,
			actual:         nil,
			wantCost:       600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "Other missing actual -> estimated",
			channel:        SaleChannelOther,
			salePriceCents: 20000,
			actual:         nil,
			wantCost:       600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "Other sale price > 20,000 -> 1600 estimated",
			channel:        SaleChannelOther,
			salePriceCents: 20001,
			actual:         nil,
			wantCost:       1600,
			wantSource:     ShippingCostEstimated,
		},
		{
			name:           "InPerson no-shipping -> zero not applicable even with actual",
			channel:        SaleChannelInPerson,
			salePriceCents: 20000,
			actual:         intPtr(500),
			wantCost:       0,
			wantSource:     ShippingCostNotApplicable,
		},
		{
			name:           "Local no-shipping -> zero not applicable even with actual",
			channel:        SaleChannelLocal,
			salePriceCents: 20000,
			actual:         intPtr(500),
			wantCost:       0,
			wantSource:     ShippingCostNotApplicable,
		},
		{
			name:           "GameStop no-shipping -> zero not applicable even with actual",
			channel:        SaleChannelGameStop,
			salePriceCents: 20000,
			actual:         intPtr(500),
			wantCost:       0,
			wantSource:     ShippingCostNotApplicable,
		},
		{
			name:           "CardShow no-shipping -> zero not applicable even with actual",
			channel:        SaleChannelCardShow,
			salePriceCents: 20000,
			actual:         intPtr(500),
			wantCost:       0,
			wantSource:     ShippingCostNotApplicable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotCost, gotSource := ResolveShippingCost(tt.channel, tt.salePriceCents, tt.actual)
			if gotCost != tt.wantCost || gotSource != tt.wantSource {
				t.Errorf("ResolveShippingCost(%s, %d, %v) = (%d, %s), want (%d, %s)",
					tt.channel, tt.salePriceCents, tt.actual, gotCost, gotSource, tt.wantCost, tt.wantSource)
			}
		})
	}
}

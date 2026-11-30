package inventory

// ShippingCostSource describes the origin of a sale's shipping cost calculation.
type ShippingCostSource string

const (
	ShippingCostActual        ShippingCostSource = "actual"
	ShippingCostEstimated     ShippingCostSource = "estimated"
	ShippingCostNotApplicable ShippingCostSource = "not_applicable"
)

const (
	// DefaultShippingCostCents is the base estimated shipping cost ($6.00).
	DefaultShippingCostCents = 600
	// HighValueShippingThresholdCents is the sale price threshold above which signature/insurance is added ($200.00).
	HighValueShippingThresholdCents = 20000
	// HighValueShippingExtraCents is the additional shipping estimate for high-value sales ($10.00).
	HighValueShippingExtraCents = 1000
)

// ResolveShippingCost calculates the shipping cost and reports the source of the cost.
// For channels with no shipping (in-person, local, gamestop, cardshow), it returns 0 and ShippingCostNotApplicable.
// When actual is non-nil and >= 0, it returns *actual and ShippingCostActual.
// Otherwise, it returns an estimate (600 cents, plus 1000 cents if salePriceCents > 20000) and ShippingCostEstimated.
// Negative actuals are treated as invalid and fall back to the estimate.
func ResolveShippingCost(channel SaleChannel, salePriceCents int, actual *int) (int, ShippingCostSource) {
	switch channel {
	case SaleChannelInPerson, SaleChannelLocal, SaleChannelGameStop, SaleChannelCardShow:
		return 0, ShippingCostNotApplicable
	}

	if actual != nil && *actual >= 0 {
		return *actual, ShippingCostActual
	}

	cost := DefaultShippingCostCents
	if salePriceCents > HighValueShippingThresholdCents {
		cost += HighValueShippingExtraCents
	}
	return cost, ShippingCostEstimated
}

package dhlisting

import (
	"testing"

	"github.com/guarzo/slabledger/internal/domain/inventory"
)

// TestListingPayloadIntakeIdentityUnchanged pins the listing request identity.
// It is recomputed and compared against open attempts before a replay, so it
// must keep the shape it had when psa_import still sent card fields.
func TestListingPayloadIntakeIdentityUnchanged(t *testing.T) {
	p := &inventory.Purchase{CertNumber: "181839015", BuyCostCents: 1000, CardName: "LUGIA", SetName: "30C", CardNumber: "149", CardYear: "2026", DHPushStatus: inventory.DHPushStatusPending}
	want := `{"InventoryID":0,"Intake":{"CertNumber":"181839015","CostBasisCents":1000,"CardName":"LUGIA","SetName":"30C","CardNumber":"149","Year":"2026","Language":""},"Patch":{"Status":"listed","ListingPriceCents":0,"CertImageURLFront":"","CertImageURLBack":""},"Channels":["ebay","shopify"],"AlreadyInSync":false}`
	if got := listingPayload(p); got != want {
		t.Fatalf("listingPayload = %s\nwant %s", got, want)
	}
}

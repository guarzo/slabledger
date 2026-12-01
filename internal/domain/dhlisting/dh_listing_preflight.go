package dhlisting

import (
	"context"
	"fmt"

	"github.com/guarzo/slabledger/internal/domain/inventory"
)

type dhInventoryRecreateConfirmationKey struct{}

func WithDHInventoryRecreateConfirmation(ctx context.Context) context.Context {
	return context.WithValue(ctx, dhInventoryRecreateConfirmationKey{}, true)
}

func isDHInventoryRecreateConfirmed(ctx context.Context) bool {
	confirmed, _ := ctx.Value(dhInventoryRecreateConfirmationKey{}).(bool)
	return confirmed
}

func isExplicitListing(ctx context.Context, purchaseID string) bool {
	explicit, ok := ctx.Value(explicitListingKey{}).(explicitListing)
	return ok && explicit.purchaseID == purchaseID
}

// reconcileExplicitInventoryTarget verifies the stored DH inventory ID before
// an operator listing click. A missing target is reset so the existing inline
// intake path can re-push and list it in the same coordinated execution.
func (s *dhListingService) reconcileExplicitInventoryTarget(ctx context.Context, p *inventory.Purchase) error {
	if !isExplicitListing(ctx, p.ID) || s.inventoryLookup == nil || p.DHInventoryID == 0 {
		return nil
	}
	observed, err := s.inventoryLookup.LookupInventoryByCert(ctx, p.CertNumber)
	if err != nil {
		return inventory.NewDHNonMutationError(
			"dh_inventory_lookup_failed",
			"Could not verify this card on DH before listing; try again.",
			err,
		)
	}
	if isDHInventoryRecreateConfirmed(ctx) {
		if !observed.Found || observed.InventoryID != p.DHInventoryID || inventory.NormalizeDHStatus(observed.Status) != inventory.DHStatusInStock || observed.MarketOrderID != 0 || observed.ChannelCount != 0 {
			return inventory.NewDHNonMutationError(
				"dh_inventory_recreate_precondition_failed",
				"DH changed this item after the listing failure; nothing was re-created. Reload and try again.",
				nil,
			)
		}
		if s.deleter == nil || s.resetter == nil || s.psaImporter == nil {
			return inventory.NewDHNonMutationError(
				"dh_inventory_recreate_unavailable",
				"Automatic DH inventory re-creation is not configured.",
				nil,
			)
		}
		if err := s.deleter.DeleteInventory(ctx, p.DHInventoryID); err != nil {
			return err
		}
		if err := s.resetter.ResetDHFieldsForRepush(ctx, p.ID); err != nil {
			return err
		}
		p.DHInventoryID = 0
		p.DHStatus = ""
		p.DHListingPriceCents = 0
		p.DHChannelsJSON = ""
		p.DHPushStatus = inventory.DHPushStatusPending
		return nil
	}
	if observed.Found && observed.Status == inventory.DHStatusSold {
		return inventory.NewDHNonMutationError(
			"dh_inventory_sold",
			"DH shows this card as sold. You have it: return it to stock on DH and list?",
			nil,
		)
	}
	if observed.Found && observed.InventoryID == p.DHInventoryID {
		// The authoritative DH status participates in the no-op decision below.
		// Otherwise a stale local "listed" value can suppress the required PATCH
		// even though DH reports the item is back in_stock.
		observedStatus := inventory.NormalizeDHStatus(observed.Status)
		if string(p.DHStatus) != observedStatus {
			// Cached price/channels prove only the last local listing, not that
			// DH's current listing matches this request. Force the explicit PATCH
			// when preflight disagrees with local state.
			p.DHChannelsJSON = ""
		}
		p.DHStatus = observedStatus
		return nil
	}
	if s.resetter == nil || s.psaImporter == nil {
		return inventory.NewDHNonMutationError(
			"dh_inventory_repush_unavailable",
			"DH no longer has the stored inventory item, but automatic re-push is not configured.",
			fmt.Errorf("inventory %d is missing; resetter/importer unavailable", p.DHInventoryID),
		)
	}
	if err := s.resetter.ResetDHFieldsForRepush(ctx, p.ID); err != nil {
		return err
	}
	p.DHInventoryID = 0
	p.DHStatus = ""
	p.DHListingPriceCents = 0
	p.DHChannelsJSON = ""
	p.DHPushStatus = inventory.DHPushStatusPending
	return nil
}

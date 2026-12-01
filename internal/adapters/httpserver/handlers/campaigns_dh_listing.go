package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/guarzo/slabledger/internal/domain/dhlisting"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/domain/observability"
)

// HandleListPurchaseOnDH handles POST /api/purchases/{purchaseId}/list-on-dh.
// Manually transitions a purchase from in_stock to listed on DH. The purchase
// must be received and already pushed to DH inventory.
func (h *CampaignsHandler) HandleListPurchaseOnDH(w http.ResponseWriter, r *http.Request) {
	purchaseID, ok := pathID(w, r, "purchaseId", "Purchase ID")
	if !ok {
		return
	}

	if h.dhListingSvc == nil {
		writeError(w, http.StatusServiceUnavailable, "DH listing service not configured")
		return
	}

	p, err := h.service.GetPurchase(r.Context(), purchaseID)
	if err != nil {
		if inventory.IsPurchaseNotFound(err) {
			writeError(w, http.StatusNotFound, "Purchase not found")
			return
		}
		h.logger.Error(r.Context(), "failed to get purchase for DH listing",
			observability.Err(err), observability.String("purchaseId", purchaseID))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	if p.ReceivedAt == nil {
		writeError(w, http.StatusConflict, "Purchase has not been received yet")
		return
	}
	if p.DHStatus == inventory.DHStatusListed {
		writeError(w, http.StatusConflict, "Purchase already listed on DH")
		return
	}
	// A local sold marker is allowed through so explicit-list preflight can
	// distinguish an in-hand stale DH sale from ordinary invalid local state.
	// It remains non-mutating until the user confirms the sold recovery.
	if p.DHInventoryID != 0 && p.DHStatus != inventory.DHStatusInStock && p.DHStatus != inventory.DHStatusSold {
		writeError(w, http.StatusConflict, "Purchase is not in_stock on DH")
		return
	}
	if p.DHInventoryID == 0 && p.DHPushStatus != inventory.DHPushStatusPending {
		// Not yet pushed and not eligible for inline push (held / unmatched /
		// dismissed / empty). Reject with a reason the user can act on.
		switch p.DHPushStatus {
		case inventory.DHPushStatusHeld:
			writeError(w, http.StatusConflict, "DH push is held for review — approve it first")
		case inventory.DHPushStatusUnmatched:
			writeError(w, http.StatusConflict, "Cert could not be matched to a DH card")
		case inventory.DHPushStatusDismissed:
			writeError(w, http.StatusConflict, "DH push was dismissed for this purchase")
		default:
			writeError(w, http.StatusConflict, "Purchase not yet pushed to DH inventory")
		}
		return
	}
	// DH now honors our listing_price_cents as-is, so we require a human-
	// committed price before listing. ResolveListingPriceCents picks the
	// most recent commit by timestamp — reviewed vs override, whichever
	// was set later — so the "Set Price" dialog (writes override) and the
	// price-review flow (writes reviewed) both reach DH without one
	// masking the other. CL is excluded so a stale catalog value doesn't
	// silently become the listing_price_cents.
	if dhlisting.ResolveListingPriceCents(p) == 0 {
		writeError(w, http.StatusConflict, "Review the price before listing on DH")
		return
	}

	var operationID string
	if r.URL.Query().Get("confirmDHSold") == "true" && !inventory.DHDependenciesPresent(h.confirmedReturns) {
		writeError(w, http.StatusServiceUnavailable, "DH sold-inventory recovery is unavailable")
		return
	}
	if inventory.DHDependenciesPresent(h.confirmedReturns) {
		state, e := h.confirmedReturns.GetReturnState(r.Context(), purchaseID)
		if e != nil {
			writeConfirmedReturnError(w, e)
			return
		}
		if state == nil {
			writeError(w, http.StatusServiceUnavailable, "Returned listing state unavailable")
			return
		}
		if r.URL.Query().Get("confirmDHRecreate") == "true" {
			attempt := state.PrecedingAttempt
			if attempt == nil || !attempt.Retryable || !attempt.RecreateAllowed || attempt.Kind != "list" || attempt.Phase != "intake_patch_sync" {
				writeConfirmedReturnError(w, inventory.NewReturnConflict("dh_inventory_recreate_precondition_failed", "The earlier DH listing failure is no longer replayable; reload and try again."))
				return
			}
			r = r.WithContext(dhlisting.WithDHInventoryRecreateConfirmation(r.Context()))
		}
		if attempt := state.PrecedingAttempt; attempt != nil {
			retryableList := attempt.Retryable && attempt.Kind == "list" && attempt.Phase == "intake_patch_sync"
			recreating := r.URL.Query().Get("confirmDHRecreate") == "true"
			stale := inventory.IsStaleDHMutationAttempt(attempt, time.Now())
			switch {
			case retryableList && recreating:
				// Persisted 5xx eligibility was checked above; the store reuses the
				// exact attempt instead of attempting another unkeyed PATCH first.
			case retryableList && stale:
				// A retryable old listing boundary is already an operator-approved
				// explicit request. Let this click replace it, without a second popup.
				r = r.WithContext(inventory.WithStaleDHListingAttemptConfirmation(r.Context()))
			case !stale:
				writeConfirmedReturnError(w, inventory.NewReturnConflict("dh_mutation_in_flight", "A DH update for this card is still in progress. Try again in a few minutes."))
				return
			case r.URL.Query().Get("confirmStaleAttempt") != "true":
				writeConfirmedReturnError(w, inventory.NewReturnConflict("stale_dh_attempt_confirmation_required", "An earlier DH attempt on this card never finished. Clear it and list now?"))
				return
			default:
				r = r.WithContext(inventory.WithStaleDHListingAttemptConfirmation(r.Context()))
			}
		}
		if r.URL.Query().Get("confirmDHSold") == "true" {
			if requireUser(w, r) == nil {
				return
			}
			state, e = h.confirmedReturns.ConfirmReturn(r.Context(), purchaseID, inventory.ConfirmReturnRequest{
				ReturnConfirmed: true,
				ExpectedSaleID:  state.ExpectedSaleID,
				ExpectedTarget: &inventory.ReturnTargetIdentity{
					DHInventoryID: p.DHInventoryID, CertNumber: p.CertNumber, Grader: p.Grader,
				},
				RepushIfReturnRejected: true,
			})
			if e != nil {
				writeConfirmedReturnError(w, e)
				return
			}
			if state == nil || state.Purchase == nil {
				writeError(w, http.StatusServiceUnavailable, "Sold inventory recovery state unavailable")
				return
			}
			p = state.Purchase
		}
		if state.AwaitingListing {
			if requireUser(w, r) == nil {
				return
			}
			if state.Operation == nil {
				writeError(w, 503, "Returned listing state unavailable")
				return
			}
			operationID = state.Operation.ID
		}
	}
	var result dhlisting.DHListingResult
	if explicit, ok := h.dhListingSvc.(dhlisting.ExplicitListingService); ok {
		result = explicit.ListPurchaseExplicit(r.Context(), purchaseID, p.CertNumber, operationID)
	} else if operationID != "" {
		writeError(w, 503, "Explicit returned listing coordination unavailable")
		return
	} else {
		result = h.dhListingSvc.ListPurchases(r.Context(), []string{p.CertNumber})
	}
	if result.Paused {
		// The global "Pause DH Listings" toggle is on (or its config couldn't be
		// loaded and we failed closed). The item was deliberately not listed —
		// report it as a 409 so the operator sees the pause, not a DH failure.
		h.logger.Info(r.Context(), "dh listing: skipped — listings are paused",
			observability.String("purchaseId", purchaseID))
		writeError(w, http.StatusConflict, "DH listings are paused — turn off the pause toggle in admin to list")
		return
	}
	if result.Error != nil {
		if errors.Is(result.Error, inventory.ErrReturnConflict) {
			writeDHListingMutationError(w, result.Error)
			return
		}
		var nonMutation *inventory.DHNonMutationError
		if errors.As(result.Error, &nonMutation) {
			writeDHListingMutationError(w, result.Error)
			return
		}
		if writeDHInventoryRecreateConfirmation(w, result.Error) {
			return
		}
		if errors.Is(result.Error, dhlisting.ErrPSAKeysExhausted) {
			h.logger.Warn(r.Context(), "dh listing: PSA keys exhausted — deferring",
				observability.Err(result.Error), observability.String("purchaseId", purchaseID))
			writeError(w, http.StatusBadGateway,
				"DH listing deferred — PSA authentication temporarily unavailable, please try again in a few minutes")
			return
		}
		h.logger.Error(r.Context(), "dh listing failed",
			observability.Err(result.Error), observability.String("purchaseId", purchaseID))
		writeError(w, http.StatusInternalServerError, "DH listing failed")
		return
	}
	if result.Listed == 0 {
		// Prefer the upstream reason captured per-cert by the service.
		if certErr, ok := result.FailedCerts[p.CertNumber]; ok && certErr != nil {
			if errors.Is(certErr, inventory.ErrReturnConflict) {
				writeDHListingMutationError(w, certErr)
				return
			}
			var nonMutation *inventory.DHNonMutationError
			if errors.As(certErr, &nonMutation) {
				writeDHListingMutationError(w, certErr)
				return
			}
			if writeDHInventoryRecreateConfirmation(w, certErr) {
				return
			}
			h.logger.Warn(r.Context(), "dh listing: per-cert failure",
				observability.Err(certErr), observability.String("purchaseId", purchaseID))
			status, msg := dhErrorStatus(certErr)
			writeError(w, status, msg)
			return
		}
		// No per-cert error captured. Re-read the purchase to give a specific
		// reason based on push status.
		updated, readErr := h.service.GetPurchase(r.Context(), purchaseID)
		if readErr != nil {
			writeError(w, http.StatusBadGateway, "DH listing failed with no recorded upstream error")
			return
		}
		if updated.DHStatus == inventory.DHStatusListed {
			writeJSON(w, http.StatusOK, result)
			return
		}
		if updated.DHInventoryID == 0 {
			// The inline push didn't land an inventory ID. If the service moved
			// the purchase into an actionable push state (unmatched / held /
			// dismissed), return the same specific 409 the upstream precondition
			// uses instead of a misleading "will retry" message. Otherwise the
			// failure was transient (cert resolve / push API error / persist
			// failure) and the scheduler will retry it.
			switch updated.DHPushStatus {
			case inventory.DHPushStatusUnmatched:
				writeError(w, http.StatusConflict, "Cert could not be matched to a DH card")
			case inventory.DHPushStatusHeld:
				writeError(w, http.StatusConflict, "DH push is held for review — approve it first")
			case inventory.DHPushStatusDismissed:
				writeError(w, http.StatusConflict, "DH push was dismissed for this purchase")
			default:
				writeError(w, http.StatusBadGateway, "DH listing failed with no recorded upstream error")
			}
			return
		}
		writeError(w, http.StatusBadGateway, "DH listing failed with no recorded upstream error")
		return
	}

	writeJSON(w, http.StatusOK, result)
}

func writeDHListingMutationError(w http.ResponseWriter, err error) {
	var nonMutation *inventory.DHNonMutationError
	if !errors.As(err, &nonMutation) {
		writeConfirmedReturnError(w, err)
		return
	}
	status := http.StatusConflict
	if nonMutation.Code == "dh_inventory_lookup_failed" {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, map[string]string{"error": boundedReturnText(nonMutation.Message, 1024), "code": boundedReturnText(nonMutation.Code, 128)})
}

// triggerDHListingByPurchaseID looks up the cert for a purchase and triggers
// background DH listing. Used by price-commit handlers (reviewed price, price
// override) so that committing a price for an already-pushed in_stock item
// flips it to listed without requiring a second manual click — the price
// commit IS the human review the listing service was waiting on.
//
// The downstream listing service short-circuits ineligible purchases
// (no inventory ID, no committed price, already listed, etc.), so this is
// safe to call after any price commit regardless of DH state.
//
// The purchase lookup uses a detached context derived from h.baseCtx so a
// client disconnect after the price commit succeeds doesn't skip the
// auto-list. Mirrors the pattern in triggerDHListing.
func (h *CampaignsHandler) triggerDHListingByPurchaseID(purchaseID string) {
	if h.dhListingSvc == nil || purchaseID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(h.baseCtx, 30*time.Second)
	defer cancel()
	p, err := h.service.GetPurchase(ctx, purchaseID)
	if err != nil {
		h.logger.Warn(ctx, "auto-list: failed to load purchase for DH listing trigger",
			observability.Err(err), observability.String("purchaseId", purchaseID))
		return
	}
	if p.CertNumber == "" {
		return
	}
	h.triggerDHListing([]string{p.CertNumber})
}

// triggerDHListing runs in the background so it doesn't delay the HTTP response.
func (h *CampaignsHandler) triggerDHListing(certNumbers []string) {
	if h.dhListingSvc == nil || len(certNumbers) == 0 {
		return
	}

	h.bgWG.Add(1)
	go func() {
		defer h.bgWG.Done()
		defer func() {
			if r := recover(); r != nil {
				h.logger.Error(h.baseCtx, "panic in triggerDHListing",
					observability.String("panic", fmt.Sprintf("%v", r)))
			}
		}()
		ctx, cancel := context.WithTimeout(h.baseCtx, 5*time.Minute)
		defer cancel()

		result := h.dhListingSvc.ListPurchases(ctx, certNumbers)
		h.logger.Info(ctx, "dh listing goroutine completed",
			observability.Int("listed", result.Listed),
			observability.Int("synced", result.Synced),
			observability.Int("total", result.Total))
	}()
}

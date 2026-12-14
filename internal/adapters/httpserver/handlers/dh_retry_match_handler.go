package handlers

import (
	"fmt"
	"net/http"

	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
	"github.com/guarzo/slabledger/internal/adapters/clients/psaquota"
	"github.com/guarzo/slabledger/internal/domain/dhlisting"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/domain/observability"
	"github.com/guarzo/slabledger/internal/domain/pricing"
)

type retryMatchRequest struct {
	PurchaseID string `json:"purchaseId"`
}

type retryMatchResponse struct {
	Status        string `json:"status"`
	DHCardID      int    `json:"dhCardId"`
	DHInventoryID int    `json:"dhInventoryId"`
}

// HandleRetryMatch re-runs the full DH match pipeline for a single unmatched
// purchase via PSA import with overrides. DH validates the resolved match
// against our overrides and corrects wrong-variant matches automatically.
func (h *DHHandler) HandleRetryMatch(w http.ResponseWriter, r *http.Request) {
	if h.coordinateLink(w, r, "retry_match", h.HandleRetryMatch) {
		return
	}
	if requireUser(w, r) == nil {
		return
	}
	ctx := r.Context()

	var req retryMatchRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.PurchaseID == "" {
		writeError(w, http.StatusBadRequest, "purchaseId is required")
		return
	}

	purchase, err := h.purchaseLister.GetPurchase(ctx, req.PurchaseID)
	if err != nil {
		if inventory.IsPurchaseNotFound(err) {
			writeError(w, http.StatusNotFound, "purchase not found")
			return
		}
		h.logger.Error(ctx, "retry match: get purchase", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "failed to look up purchase")
		return
	}

	if purchase.DHPushStatus != inventory.DHPushStatusUnmatched {
		writeError(w, http.StatusBadRequest, "purchase is not in unmatched status")
		return
	}

	if h.psaImporter == nil {
		writeError(w, http.StatusUnprocessableEntity, "PSA import not available")
		return
	}

	lang := dhlisting.InferDHLanguage(purchase.SetName, purchase.CardName)
	listingPrice := dhlisting.ResolveListingPriceCents(purchase)
	item := dh.PSAImportItem{
		CertNumber:     purchase.CertNumber,
		CostBasisCents: purchase.BuyCostCents,
		Status:         "in_stock",
		Overrides: &dh.PSAImportOverrides{
			Name:       purchase.CardName,
			SetName:    purchase.SetName,
			CardNumber: purchase.CardNumber,
			Language:   lang,
		},
	}
	if listingPrice > 0 {
		item.ListingPriceCents = &listingPrice
	}

	importResp, importErr := h.psaImporter.PSAImport(psaquota.WithCaller(ctx, "dh_retry_match"), []dh.PSAImportItem{item})
	if importErr != nil {
		h.logger.Error(ctx, "retry match: PSA import", observability.Err(importErr))
		status, msg := dhErrorStatus(importErr)
		writeError(w, status, msg)
		return
	}

	if h.mutationRequired && (importResp == nil || !importResp.Success || len(importResp.Results) != 1 || importResp.Results[0].CertNumber != purchase.CertNumber || importResp.Results[0].DHInventoryID <= 0 || importResp.Results[0].DHCardID <= 0) {
		writeError(w, 502, "DH PSA import receipt target invalid")
		return
	}
	if len(importResp.Results) == 0 {
		writeError(w, http.StatusUnprocessableEntity, "no results from DH")
		return
	}

	result := importResp.Results[0]
	switch result.Resolution {
	case dh.PSAImportStatusMatched, dh.PSAImportStatusUnmatchedCreated:
		if h.dhFieldsUpdater != nil {
			if err := h.dhFieldsUpdater.UpdatePurchaseDHFields(ctx, purchase.ID, inventory.DHFieldsUpdate{
				CardID:      result.DHCardID,
				InventoryID: result.DHInventoryID,
				CertStatus:  dh.CertStatusMatched,
				DHStatus:    inventory.DHStatusInStock,
			}); err != nil {
				h.logger.Error(ctx, "retry match: persist DH fields after PSA import", observability.Err(err))
				writeError(w, http.StatusInternalServerError, "failed to persist DH fields")
				return
			}
		}
		if h.pushStatusUpdater != nil {
			if err := h.pushStatusUpdater.UpdatePurchaseDHPushStatus(ctx, purchase.ID, inventory.DHPushStatusMatched); err != nil {
				h.logger.Error(ctx, "retry match: update push status after PSA import", observability.Err(err))
				writeError(w, http.StatusInternalServerError, "failed to update push status")
				return
			}
		}
		if h.cardIDSaver != nil && result.DHCardID != 0 {
			if err := h.cardIDSaver.SaveExternalID(ctx, purchase.CardName, purchase.SetName, purchase.CardNumber, pricing.SourceDH, fmt.Sprintf("%d", result.DHCardID)); err != nil {
				if h.failCoordinatedWrite(w, ctx, purchase.ID, err) {
					return
				}
				h.logger.Warn(ctx, "retry match: save external card ID after PSA import", observability.Err(err),
					observability.String("cardName", purchase.CardName), observability.String("setName", purchase.SetName))
			}
		}
		if h.candidatesSaver != nil {
			if err := h.candidatesSaver.UpdatePurchaseDHCandidates(ctx, purchase.ID, ""); err != nil {
				if h.failCoordinatedWrite(w, ctx, purchase.ID, err) {
					return
				}
				h.logger.Warn(ctx, "retry match: clear candidates after PSA import", observability.Err(err),
					observability.String("purchaseID", purchase.ID))
			}
		}
		writeJSON(w, http.StatusOK, retryMatchResponse{
			Status:        "ok",
			DHCardID:      result.DHCardID,
			DHInventoryID: result.DHInventoryID,
		})
	default:
		msg := fmt.Sprintf("DH could not create listing: %s", result.Resolution)
		if result.Error != "" {
			msg += ": " + result.Error
		}
		h.logger.Warn(ctx, "retry match: psa_import non-success",
			observability.String("purchaseID", purchase.ID),
			observability.String("resolution", result.Resolution),
			observability.String("dhError", result.Error))
		writeError(w, http.StatusUnprocessableEntity, msg)
	}
}

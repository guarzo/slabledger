package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
	"github.com/guarzo/slabledger/internal/domain/dhlisting"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/domain/observability"
	"github.com/guarzo/slabledger/internal/domain/pricing"
	"strings"
	"time"
)

func WithDHPushMutationCoordinator(c *inventory.DHMutationCoordinator, scope inventory.PurchaseMutationScope, g inventory.DHMutationGuards, p inventory.DHSalePurchaseReader) DHPushOption {
	return func(s *DHPushScheduler) {
		s.mutationRequired = true
		s.coordinator = c
		s.scope = scope
		s.guards = g
		s.purchaseReader = p
	}
}
func (s *DHPushScheduler) processCoordinatedPurchase(ctx context.Context, cached inventory.Purchase, cfg inventory.DHPushConfig) processResult {
	result, reason := s.evaluateCoordinatedPurchase(ctx, cached, cfg)
	s.noteSkip(ctx, cached, result, reason)
	return result
}

// noteSkip logs every skip with its reason and records a skipped DH event when
// a purchase's skip reason changes, so a fenced row is visible without one
// event per cycle.
func (s *DHPushScheduler) noteSkip(ctx context.Context, p inventory.Purchase, result processResult, reason string) {
	if result != processSkipped {
		delete(s.lastSkip, p.ID)
		return
	}
	if reason == "" {
		reason = "skipped without a recorded reason"
	}
	s.logger.Info(ctx, "dh push: skipped",
		observability.String("purchaseID", p.ID),
		observability.String("cert", p.CertNumber),
		observability.String("reason", reason))
	if s.lastSkip[p.ID] == reason {
		return
	}
	if !s.recordSkipEvent(ctx, p, reason) {
		return // retry the event on the next cycle
	}
	if s.lastSkip == nil {
		s.lastSkip = map[string]string{}
	}
	s.lastSkip[p.ID] = reason
}

func (s *DHPushScheduler) evaluateCoordinatedPurchase(ctx context.Context, cached inventory.Purchase, cfg inventory.DHPushConfig) (processResult, string) {
	if !inventory.DHDependenciesPresent(s.coordinator, s.scope, s.guards, s.purchaseReader, s.psaImporter, s.fieldsUpdater, s.statusUpdater, s.cardIDSaver, s.configLoader) {
		return processSkipped, "coordination_unavailable: push dependencies missing"
	}
	outcome := processSkipped
	push, relist := false, false
	var cert, reason string
	err := s.scope.WithPurchaseMutation(ctx, cached.ID, func(c context.Context) error {
		p, e := s.purchaseReader.GetPurchase(c, cached.ID)
		if e != nil {
			return e
		}
		// Only route an open PSA import to preparation; do not make preflight
		// writes while it is uncertain. Preparation and ownership enforce guards.
		reader, ok := s.guards.(returnStateReader)
		if !ok {
			return inventory.NewReturnConflict("coordination_unavailable", "push state reader required")
		}
		state, e := reader.GetReturnState(c, p.ID)
		if e != nil {
			return e
		}
		if a := state.PrecedingAttempt; a != nil && ((a.Kind == "push" && a.Phase == "psa_import") || inventory.SupersedableIntakeListing(a, p, time.Now())) {
			push = true
			return nil
		}
		if e := s.guards.AssertMutationAllowed(c, p.ID); e != nil {
			return e
		}
		freshConfig, e := s.configLoader.GetDHPushConfig(c)
		if e != nil {
			return e
		}
		if freshConfig == nil {
			return inventory.NewReturnConflict("coordination_unavailable", "push config required")
		}
		cfg = *freshConfig
		if state.Sale != nil {
			reason = "purchase has a current sale"
			return nil
		}
		cert = p.CertNumber
		if p.DHInventoryID != 0 {
			if p.DHUnlistedDetectedAt != nil && s.relister != nil && cert != "" && dhlisting.ResolveListingPriceCents(p) > 0 {
				relist = !cfg.ListingsPaused
				return nil
			}
			if e := s.statusUpdater.UpdatePurchaseDHPushStatus(c, p.ID, "matched"); e != nil {
				return e
			}
			outcome = processMatched
			return nil
		}
		if e := inventory.AssertPSAIntakeIdentity(p); e != nil {
			return e
		}
		if p.CertNumber == "" {
			if s.markUnmatched(c, *p, "purchase has no cert number") {
				outcome = processUnmatched
			} else {
				reason = "failed to mark unmatched"
			}
			return nil
		}
		if hold := dhlisting.EvaluateHoldTriggers(p, cfg); hold != "" {
			if outcome = s.setHeld(c, *p, hold); outcome == processSkipped {
				reason = "failed to hold: " + hold
			}
			return nil
		}
		if !p.IsReceivedOrShipped() {
			reason = "awaiting receipt"
			return nil
		}
		if p.DHPushStatus != inventory.DHPushStatusPending {
			reason = "push status is " + string(p.DHPushStatus)
			return nil
		}
		push = true
		return nil
	})
	if err != nil {
		return processSkipped, err.Error()
	}
	if relist {
		result := s.relister.ListPurchases(ctx, []string{cert})
		if result.Listed > 0 || (result.Total > 0 && result.Synced == result.Total) {
			return processMatched, ""
		}
		if result.Error != nil {
			return processSkipped, "re-list failed: " + result.Error.Error()
		}
		return processSkipped, "re-list did not transition row"
	}
	if !push {
		return outcome, reason
	}
	if s.psaKeysExhausted {
		return processSkipped, psaKeysSpentReason
	}
	result, reason := s.pushPSACoordinated(ctx, cached.ID, cfg)
	if strings.HasPrefix(reason, partnerCardRejectedReason) {
		reason += s.countPartnerCardError(ctx, cached)
	}
	return result, reason
}

const partnerCardRejectedReason = "psa_import rejected: psa-import:" + dh.PSAImportStatusPartnerCardError

// countPartnerCardError applies the legacy path's partner_card_error threshold
// to the coordinated path. DH looks the cert up on PSA before it rejects the
// card, so every retry spends PSA quota and repeats the same answer until the
// card data or DH's catalog changes. After the threshold the cert is dismissed;
// the operator restores it from Skipped on DH Listing, which resets the count.
func (s *DHPushScheduler) countPartnerCardError(ctx context.Context, p inventory.Purchase) string {
	if s.attemptInc == nil {
		return ""
	}
	attempts, err := s.attemptInc.IncrementDHPushAttempts(ctx, p.ID)
	if err != nil {
		s.logger.Warn(ctx, "dh push: failed to increment dh_push_attempts", observability.String("purchaseID", p.ID), observability.Err(err))
		return ""
	}
	if attempts < partnerCardErrorDismissThreshold {
		return fmt.Sprintf(" (attempt %d of %d before dismissal)", attempts, partnerCardErrorDismissThreshold)
	}
	if err := s.statusUpdater.UpdatePurchaseDHPushStatus(ctx, p.ID, inventory.DHPushStatusDismissed); err != nil {
		s.logger.Warn(ctx, "dh push: failed to dismiss after partner_card_error threshold", observability.String("purchaseID", p.ID), observability.Err(err))
		return ""
	}
	s.logger.Info(ctx, "dh push: auto-dismissed after partner_card_error threshold",
		observability.String("purchaseID", p.ID), observability.String("cert", p.CertNumber), observability.Int("attempts", attempts))
	return fmt.Sprintf(" (auto-dismissed after %d attempts)", attempts)
}
func pushPayload(p *inventory.Purchase) string {
	b, _ := json.Marshal(buildPSAImportItem(*p))
	return string(b)
}
func (s *DHPushScheduler) pushPSACoordinated(ctx context.Context, id string, cfg inventory.DHPushConfig) (processResult, string) {
	outcome := processSkipped
	var settlement *inventory.DHMutationSettlement
	var dhError string
	err := s.coordinator.Run(ctx, id, func(c context.Context) (inventory.DHMutationRequest, error) {
		p, e := s.purchaseReader.GetPurchase(c, id)
		if e != nil {
			return inventory.DHMutationRequest{}, e
		}
		if e := inventory.AssertPSAIntakeIdentity(p); e != nil {
			return inventory.DHMutationRequest{}, e
		}
		reader, ok := s.guards.(returnStateReader)
		if !ok {
			return inventory.DHMutationRequest{}, inventory.NewReturnConflict("coordination_unavailable", "push state reader required")
		}
		state, e := reader.GetReturnState(c, p.ID)
		if e != nil {
			return inventory.DHMutationRequest{}, e
		}
		if state.Sale != nil {
			return inventory.DHMutationRequest{}, inventory.NewReturnConflict("push_precondition_failed", "purchase has a current sale")
		}
		freshConfig, e := s.configLoader.GetDHPushConfig(c)
		if e != nil {
			return inventory.DHMutationRequest{}, e
		}
		if freshConfig == nil {
			return inventory.DHMutationRequest{}, inventory.NewReturnConflict("coordination_unavailable", "push config required")
		}
		cfg = *freshConfig
		if p.DHInventoryID != 0 || p.DHPushStatus != "pending" || !p.IsReceivedOrShipped() || dhlisting.EvaluateHoldTriggers(p, cfg) != "" {
			return inventory.DHMutationRequest{}, inventory.NewReturnConflict("push_precondition_failed", "purchase no longer eligible for push")
		}
		payload := pushPayload(p)
		if a := state.PrecedingAttempt; a != nil && a.Kind == "push" && a.Phase == "psa_import" {
			// Replay the captured request, not newly edited cost or overrides.
			payload = a.PayloadIdentity
		}
		return inventory.DHMutationRequest{Kind: "push", Phase: "psa_import", PayloadIdentity: payload}, nil
	}, func(c context.Context, a *inventory.DHMutationAttempt) (*inventory.DHMutationSettlement, error) {
		p, e := s.purchaseReader.GetPurchase(c, id)
		if e != nil {
			return nil, e
		}
		var item dh.PSAImportItem
		if e := json.Unmarshal([]byte(a.PayloadIdentity), &item); e != nil || item.CertNumber != p.CertNumber || item.Status != dh.InventoryStatusInStock || item.ListingPriceCents != nil || item.ShippingPriceCents != nil {
			return nil, inventory.NewReturnConflict("identity_conflict", "prepared PSA import invalid")
		}
		if e := s.guards.AssertMutationAllowed(c, id); e != nil {
			return nil, e
		}
		reader, ok := s.guards.(returnStateReader)
		if !ok {
			return nil, inventory.NewReturnConflict("coordination_unavailable", "push state reader required")
		}
		state, e := reader.GetReturnState(c, p.ID)
		if e != nil {
			return nil, e
		}
		if state.Sale != nil {
			if a.Replaying {
				return nil, inventory.NewReturnConflict("push_precondition_failed", "purchase has a current sale")
			}
			settlement = &inventory.DHMutationSettlement{Outcome: "rejected", Receipt: "not-dispatched:current-sale"}
			return settlement, nil
		}
		freshConfig, e := s.configLoader.GetDHPushConfig(c)
		if e != nil {
			return nil, e
		}
		if freshConfig == nil || p.DHInventoryID != 0 || p.DHPushStatus != "pending" || !p.IsReceivedOrShipped() || dhlisting.EvaluateHoldTriggers(p, *freshConfig) != "" {
			if a.Replaying {
				return nil, inventory.NewReturnConflict("push_precondition_failed", "purchase no longer eligible for push")
			}
			settlement = &inventory.DHMutationSettlement{Outcome: "rejected", Receipt: "not-dispatched:push-ineligible"}
			return settlement, nil
		}
		var r dh.PSAImportResult
		// psa_import is idempotent by cert, so a PSA rate-limit rejection is
		// retried on the next key inside this one attempt.
		for try := 1; ; try++ {
			resp, e := s.psaImporter.PSAImport(c, []dh.PSAImportItem{item})
			if e != nil {
				return nil, e
			}
			if resp != nil && !resp.Success && resp.Error != "" {
				settlement = &inventory.DHMutationSettlement{Outcome: "rejected", Receipt: "psa-import:batch_rejected"}
				dhError = resp.Error
				return settlement, nil
			}
			if resp == nil || !resp.Success || len(resp.Results) != 1 {
				return nil, fmt.Errorf("PSA import did not return one target")
			}
			r = resp.Results[0]
			if r.CertNumber != p.CertNumber {
				return nil, inventory.NewReturnConflict("identity_conflict", "PSA import receipt cert invalid")
			}
			// DH sends "Daily PSA API limit reached" without the rate_limited flag.
			if !r.RateLimited && !dh.IsPSARateLimitMessage(r.Error) {
				break
			}
			if rotator, ok := s.psaImporter.(dh.PSAKeyRotator); ok && try < psaImportMaxAttempts && rotator.RotatePSAKey() {
				s.logger.Info(c, "dh push: psa_import rate-limited, rotating PSA key",
					observability.String("purchaseID", id),
					observability.String("cert", p.CertNumber),
					observability.String("psaError", r.Error))
				continue
			}
			// Every key is spent: stop calling PSA for the rest of this cycle.
			s.psaKeysExhausted = true
			s.logger.Warn(c, "dh push: psa_import rate-limited, no PSA keys left to rotate",
				observability.String("purchaseID", id),
				observability.String("cert", p.CertNumber),
				observability.String("psaError", r.Error))
			settlement = &inventory.DHMutationSettlement{Outcome: "rejected", Receipt: "psa-import:rate_limit_exhausted"}
			dhError = r.Error
			return settlement, nil
		}
		switch r.Resolution {
		case dh.PSAImportStatusMatched, dh.PSAImportStatusUnmatchedCreated, dh.PSAImportStatusOverrideCorrected, dh.PSAImportStatusAlreadyListed:
		default:
			category := "unknown_resolution"
			if r.Resolution == dh.PSAImportStatusPSAError || r.Resolution == dh.PSAImportStatusPartnerCardError {
				category = r.Resolution
			}
			settlement = &inventory.DHMutationSettlement{Outcome: "rejected", Receipt: "psa-import:" + category}
			dhError = r.Error
			return settlement, nil
		}
		if r.DHInventoryID <= 0 || r.DHCardID <= 0 {
			return nil, inventory.NewReturnConflict("identity_conflict", "PSA import receipt target invalid")
		}
		if e := s.fieldsUpdater.UpdatePurchaseDHFields(c, id, inventory.DHFieldsUpdate{CardID: r.DHCardID, InventoryID: r.DHInventoryID, CertStatus: dh.CertStatusMatched, DHStatus: inventory.DHStatusForPush(r.Status)}); e != nil {
			return nil, e
		}
		if e := s.statusUpdater.UpdatePurchaseDHPushStatus(c, id, "matched"); e != nil {
			return nil, e
		}
		// A request captured before these overrides were dropped still carries
		// the card key it was sent with.
		o := item.Overrides
		captured := o != nil && o.Name != "" && o.SetName != "" && o.CardNumber != ""
		name, set, number := p.CardName, p.SetName, p.CardNumber
		if captured {
			name, set, number = o.Name, o.SetName, o.CardNumber
		}
		// A replay may predate enrichment. Never publish an incomplete captured
		// key into the shared mapping cache or fill it from unverified new metadata.
		if !a.Replaying || captured {
			if e := s.cardIDSaver.SaveExternalID(c, name, set, number, pricing.SourceDH, fmt.Sprint(r.DHCardID)); e != nil {
				return nil, e
			}
		}
		outcome = processMatchedComplete
		return &inventory.DHMutationSettlement{Outcome: "succeeded", Receipt: fmt.Sprintf("psa-import:%s:%d", r.Resolution, r.DHInventoryID)}, nil
	})
	if err != nil {
		s.logger.Warn(ctx, "DH push remains fenced", observability.String("purchaseID", id), observability.Err(err))
		return processSkipped, err.Error()
	}
	if outcome == processSkipped && settlement != nil {
		if dhError != "" {
			return outcome, "psa_import rejected: " + settlement.Receipt + ": " + dhError
		}
		return outcome, "psa_import rejected: " + settlement.Receipt
	}
	return outcome, ""
}

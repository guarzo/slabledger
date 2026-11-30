package psaportal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/guarzo/slabledger/internal/domain/observability"
	"github.com/guarzo/slabledger/internal/domain/psacampaign"
)

// errAmbiguousPortalName is returned when more than one portal campaign carries
// the name a create row wants. Name is the only handle we have before the
// campaign exists, so an ambiguous one means we cannot tell "already created"
// from "about to duplicate" — and duplicating a live buy-box campaign spends
// real money. Refuse and let a human disambiguate.
var errAmbiguousPortalName = errors.New("multiple portal campaigns share this name")

// portalCampaignIDByName reports the portal campaign id whose name matches, "" if
// none does. Matching is case-insensitive and trimmed because the portal echoes
// back what a human typed. The error cases are deliberately fatal to the row:
// this is a safety check, and a check that cannot run has not passed.
func portalCampaignIDByName(ctx context.Context, c *Client, name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("create row has an empty campaign name")
	}
	campaigns, err := c.fetchCampaignNames(ctx)
	if err != nil {
		return "", err
	}
	var found string
	for _, pc := range campaigns {
		if !strings.EqualFold(strings.TrimSpace(pc.Name), trimmed) {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("%w: %q", errAmbiguousPortalName, trimmed)
		}
		found = pc.CampaignRequestID
	}
	return found, nil
}

// transientPushError reports whether a portal push failed on an edge/transport
// condition that a later run with a fresh browser session routinely clears.
// Two families qualify:
//
//   - HTTP status codes carrying a "status <code>" suffix (all portal client
//     errors add one — push.go, create.go, buildhash.go): Cloudflare
//     block/challenge (403), rate limiting (429), portal outage (503).
//     Observed 2026-07-18: one run's every GET drew an instant 403 while runs
//     minutes later were clean. App-level rejections (400/422/500/…) stay
//     terminal.
//   - A 200 SvelteKit response without a data node, which proves the
//     pre-write campaign read did not establish authenticated portal state.
//   - Chromium network signatures on a browser fetch (surfaced as
//     "browser fetch error: …", session.go): a dropped residential-proxy tunnel
//     or reset connection. Observed 2026-07-31: an approved Vintage Core push
//     hit ERR_TUNNEL_CONNECTION_FAILED on the edit-form GET and was terminally
//     failed, when the very next run's fetch would have succeeded. Only specific
//     connection/proxy signatures qualify — the generic net::ERR_FAILED is
//     ambiguous and stays terminal.
func transientPushError(err error) bool {
	if errors.Is(err, ErrNoDataEnvelope) {
		return true
	}
	// Staleness and unrenderable-field refusals are terminal by construction:
	// retrying re-reads the same live record and refuses again, and the error
	// text quotes operator-controlled values (campaign and subject names) that
	// could otherwise contain a transient signature by accident.
	if errors.Is(err, psacampaign.ErrFieldStale) || errors.Is(err, psacampaign.ErrNoRenderer) {
		return false
	}
	msg := err.Error()
	for _, s := range transientPushSignatures {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// transientPushSignatures are substrings that mark a push failure as retryable.
// HTTP-status suffixes and Chromium transport-error codes that a fresh session
// routinely clears; kept together so both families are visible in one place.
var transientPushSignatures = []string{
	"status 403",
	"status 429",
	"status 503",
	"ERR_TUNNEL_CONNECTION_FAILED",
	"ERR_PROXY_CONNECTION_FAILED",
	"ERR_CONNECTION_RESET",
	"ERR_CONNECTION_CLOSED",
	"ERR_CONNECTION_TIMED_OUT",
	"ERR_TIMED_OUT",
	"ERR_NETWORK_CHANGED",
	"ERR_EMPTY_RESPONSE",
}

// pushOutcome returns the queue status a failed push should land in: back to
// approved for transient transport errors (retried by the next hourly drain;
// creates are safe to retry via the linker idempotency guard), failed
// otherwise.
func pushOutcome(err error) psacampaign.PushStatus {
	if transientPushError(err) {
		return psacampaign.PushApproved
	}
	return psacampaign.PushFailed
}

// DrainPushQueue pushes all approved rows in q to the PSA portal via c,
// marking each row pushed or failed based on the outcome. It returns the
// count of successful and failed pushes.
//
// signer authenticates each row's approval before any portal call. It is
// required: a nil signer fails every row, because "approved" as a bare column
// value is exactly the claim this check exists to stop trusting.
func DrainPushQueue(ctx context.Context, c *Client, q psacampaign.PushQueueStore, linker psacampaign.CampaignLinker, signer psacampaign.ApprovalSigner, logger observability.Logger) (pushed, failed int) {
	rows, err := q.ListByStatus(ctx, psacampaign.PushApproved)
	if err != nil {
		logger.Error(ctx, "psaportal: list approved push rows failed", observability.Err(err))
		return 0, 0
	}

	for _, row := range rows {
		claimed, err := q.Claim(ctx, row.ID)
		if err != nil {
			logger.Error(ctx, "psaportal: claim push row failed",
				observability.String("row_id", row.ID), observability.Err(err))
			continue
		}
		if !claimed {
			logger.Info(ctx, "psaportal: push row already claimed, skipping",
				observability.String("row_id", row.ID))
			continue
		}

		// Authenticate the approval before anything reaches the portal. This
		// deliberately does not go through pushOutcome: a row that fails here
		// was forged, altered or has expired, and re-queuing it for the next
		// hourly drain would just replay the same rejection forever.
		if err := psacampaign.VerifyApproval(row, signer, time.Now()); err != nil {
			if markErr := q.MarkResult(ctx, row.ID, psacampaign.PushFailed, "", err.Error()); markErr != nil {
				logger.Error(ctx, "psaportal: mark unverified push row failed",
					observability.String("row_id", row.ID), observability.Err(markErr))
			}
			logger.Error(ctx, "psaportal: approval verification failed, refusing to push",
				observability.String("row_id", row.ID),
				observability.String("internal_campaign_id", row.InternalCampaignID),
				observability.String("psa_campaign_id", row.PSACampaignID),
				observability.String("approved_by", row.ApprovedBy),
				observability.String("signature_key_id", row.SignatureKeyID),
				observability.Err(err))
			failed++
			continue
		}

		if row.Operation == psacampaign.OpCreate {
			created, stop := drainCreate(ctx, c, q, linker, row, logger)
			if created {
				pushed++
			} else {
				failed++
			}
			if stop {
				logger.Error(ctx, "psaportal: stopping drain after campaign create session failure")
				break
			}
			continue
		}

		if err := c.PushCampaign(ctx, row.PSACampaignID, row.Diff.Changes); err != nil {
			outcome := pushOutcome(err)
			if markErr := q.MarkResult(ctx, row.ID, outcome, "", err.Error()); markErr != nil {
				logger.Error(ctx, "psaportal: mark push failed result failed",
					observability.String("row_id", row.ID), observability.Err(markErr))
			}
			logger.Error(ctx, "psaportal: push campaign failed",
				observability.String("row_id", row.ID),
				observability.String("psa_campaign_id", row.PSACampaignID),
				observability.String("outcome", string(outcome)),
				observability.Err(err))
			failed++
			if errors.Is(err, ErrNoDataEnvelope) {
				logger.Error(ctx, "psaportal: stopping drain after campaign edit session failure")
				break
			}
			continue
		}

		if markErr := q.MarkResult(ctx, row.ID, psacampaign.PushPushed, "", ""); markErr != nil {
			logger.Error(ctx, "psaportal: mark push pushed result failed",
				observability.String("row_id", row.ID), observability.Err(markErr))
		}
		pushed++
	}

	logger.Info(ctx, "psaportal: push queue drained",
		observability.Int("pushed", pushed), observability.Int("failed", failed))
	return pushed, failed
}

// drainCreate executes one approved create row: creates the portal campaign,
// links the new id back onto the internal campaign, and records the outcome.
// It returns whether the create succeeded and whether the session failed badly
// enough that later queue rows must remain unclaimed.
func drainCreate(ctx context.Context, c *Client, q psacampaign.PushQueueStore, linker psacampaign.CampaignLinker, row psacampaign.PushRow, logger observability.Logger) (created, stop bool) {
	if row.Diff.Create == nil {
		if err := q.MarkResult(ctx, row.ID, psacampaign.PushFailed, "", "create row missing formData"); err != nil {
			logger.Error(ctx, "psaportal: mark create-missing-formData failed", observability.String("row_id", row.ID), observability.Err(err))
		}
		return false, false
	}

	// Idempotency guard: if a prior attempt on this row already created and
	// linked a portal campaign (but failed to record its result), the internal
	// campaign carries the portal id. Re-recording the existing id avoids
	// creating a duplicate portal campaign on retry.
	if linker != nil && row.InternalCampaignID != "" {
		existingID, err := linker.LinkedPSACampaignID(ctx, row.InternalCampaignID)
		if err != nil {
			logger.Error(ctx, "psaportal: idempotency lookup failed, aborting create to avoid duplicate",
				observability.String("row_id", row.ID),
				observability.String("internal_campaign_id", row.InternalCampaignID),
				observability.Err(err))
			if markErr := q.MarkResult(ctx, row.ID, psacampaign.PushFailed, "", "idempotency lookup failed: "+err.Error()); markErr != nil {
				logger.Error(ctx, "psaportal: mark create idempotency-failed result failed", observability.String("row_id", row.ID), observability.Err(markErr))
			}
			return false, false
		}
		if existingID != "" {
			logger.Info(ctx, "psaportal: create row already linked, recording existing id without re-creating",
				observability.String("row_id", row.ID),
				observability.String("internal_campaign_id", row.InternalCampaignID),
				observability.String("psa_campaign_id", existingID))
			resultJSON, _ := json.Marshal(map[string]string{"campaignRequestId": existingID})
			if err := q.MarkResult(ctx, row.ID, psacampaign.PushPushed, string(resultJSON), ""); err != nil {
				logger.Error(ctx, "psaportal: mark create pushed (idempotent) result failed", observability.String("row_id", row.ID), observability.Err(err))
			}
			return true, false
		}
	}

	// Portal-rooted replay guard. The check above trusts the database, which is
	// exactly the surface SLA-44 assumes is hostile: a writer that clears the
	// link and replays an already-drained approved row would slip past it. The
	// portal's own campaign list is the one source that writer cannot edit, so
	// consult it before creating anything.
	if existingID, err := portalCampaignIDByName(ctx, c, row.Diff.Create.CampaignName); err != nil {
		logger.Error(ctx, "psaportal: portal existence check failed, refusing create",
			observability.String("row_id", row.ID),
			observability.String("campaign_name", row.Diff.Create.CampaignName),
			observability.Err(err))
		if markErr := q.MarkResult(ctx, row.ID, pushOutcome(err), "", "portal existence check failed: "+err.Error()); markErr != nil {
			logger.Error(ctx, "psaportal: mark create portal-check-failed result failed", observability.String("row_id", row.ID), observability.Err(markErr))
		}
		return false, errors.Is(err, ErrNoDataEnvelope)
	} else if existingID != "" {
		logger.Info(ctx, "psaportal: campaign already exists on the portal, recording it without re-creating",
			observability.String("row_id", row.ID),
			observability.String("campaign_name", row.Diff.Create.CampaignName),
			observability.String("psa_campaign_id", existingID))
		if linker != nil && row.InternalCampaignID != "" {
			if err := linker.LinkPSACampaign(ctx, row.InternalCampaignID, existingID); err != nil {
				logger.Error(ctx, "psaportal: link pre-existing campaign failed",
					observability.String("row_id", row.ID),
					observability.String("psa_campaign_id", existingID),
					observability.Err(err))
			}
		}
		resultJSON, _ := json.Marshal(map[string]string{"campaignRequestId": existingID})
		if err := q.MarkResult(ctx, row.ID, psacampaign.PushPushed, string(resultJSON), ""); err != nil {
			logger.Error(ctx, "psaportal: mark create pushed (portal-existing) result failed", observability.String("row_id", row.ID), observability.Err(err))
		}
		return true, false
	}

	newID, err := c.CreateCampaign(ctx, *row.Diff.Create)
	if err != nil {
		outcome := pushOutcome(err)
		if markErr := q.MarkResult(ctx, row.ID, outcome, "", err.Error()); markErr != nil {
			logger.Error(ctx, "psaportal: mark create failed result failed", observability.String("row_id", row.ID), observability.Err(markErr))
		}
		logger.Error(ctx, "psaportal: create campaign failed",
			observability.String("row_id", row.ID),
			observability.String("outcome", string(outcome)),
			observability.Err(err))
		return false, false
	}

	if linker != nil && row.InternalCampaignID != "" {
		if err := linker.LinkPSACampaign(ctx, row.InternalCampaignID, newID); err != nil {
			// The portal campaign exists; surface but don't fail the row — the
			// operator can link manually via psa-link.
			logger.Error(ctx, "psaportal: link created campaign failed",
				observability.String("row_id", row.ID),
				observability.String("internal_campaign_id", row.InternalCampaignID),
				observability.String("psa_campaign_id", newID),
				observability.Err(err))
		}
	} else if linker != nil {
		// A create row should always carry an internal campaign id; missing one
		// means an upstream bug and leaves the new portal campaign unlinked.
		logger.Error(ctx, "psaportal: create row missing internal_campaign_id, cannot link",
			observability.String("row_id", row.ID),
			observability.String("psa_campaign_id", newID))
	}

	resultJSON, _ := json.Marshal(map[string]string{"campaignRequestId": newID})
	if err := q.MarkResult(ctx, row.ID, psacampaign.PushPushed, string(resultJSON), ""); err != nil {
		logger.Error(ctx, "psaportal: mark create pushed result failed", observability.String("row_id", row.ID), observability.Err(err))
	}
	logger.Info(ctx, "psaportal: portal campaign created",
		observability.String("row_id", row.ID),
		observability.String("psa_campaign_id", newID))
	return true, false
}

package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/guarzo/slabledger/internal/adapters/httpserver/middleware"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/domain/observability"
	"github.com/guarzo/slabledger/internal/domain/psacampaign"
)

// HandleListPSACampaigns handles GET /api/psa-campaigns, returning the most
// recent PSA portal campaign snapshot.
func (h *CampaignsHandler) HandleListPSACampaigns(w http.ResponseWriter, r *http.Request) {
	if h.psaSnapshots == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA campaign sync not enabled")
		return
	}
	campaigns, fetchedAt, err := h.psaSnapshots.GetSnapshot(r.Context())
	if err != nil {
		h.logger.Error(r.Context(), "failed to get PSA campaign snapshot", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"campaigns": campaigns,
		"fetchedAt": fetchedAt,
	})
}

// buildResolver reads the persisted PSA portal catalog and builds a pure
// Resolver for one translation call. The main server has no portal session —
// see psacampaign.NewCatalogResolver's doc — so it can only translate against
// whatever the harvester most recently wrote.
func (h *CampaignsHandler) buildResolver(ctx context.Context) (psacampaign.Resolver, error) {
	specLists, specFetchedAt, err := h.psaCatalog.SpecLists(ctx)
	if err != nil {
		return nil, fmt.Errorf("read spec-list catalog: %w", err)
	}
	subjects, subjFetchedAt, err := h.psaCatalog.Subjects(ctx, psacampaign.PokemonCategoryID)
	if err != nil {
		return nil, fmt.Errorf("read subject catalog: %w", err)
	}
	// Staleness is judged against whichever half of the catalog is older, so
	// a harvester that stopped updating subjects (say) fails closed even if
	// spec lists happen to still be fresh.
	fetchedAt := specFetchedAt
	if subjFetchedAt.Before(fetchedAt) {
		fetchedAt = subjFetchedAt
	}
	return psacampaign.NewCatalogResolver(specLists, subjects, fetchedAt, time.Now())
}

// HandleGetPSASubjects handles GET /api/psa/subjects, returning the persisted
// subject catalog for the frontend's subject-name typeahead. Served entirely
// from CatalogStore — the main server never calls the portal.
func (h *CampaignsHandler) HandleGetPSASubjects(w http.ResponseWriter, r *http.Request) {
	if h.psaCatalog == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA campaign sync not enabled")
		return
	}
	subjects, fetchedAt, err := h.psaCatalog.Subjects(r.Context(), psacampaign.PokemonCategoryID)
	if err != nil {
		h.logger.Error(r.Context(), "failed to get PSA subject catalog", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"subjects":  subjects,
		"fetchedAt": fetchedAt,
	})
}

// psaLinkRequest is the body for HandlePSALink.
type psaLinkRequest struct {
	PSACampaignRequestID string `json:"psaCampaignRequestId"`
}

// HandlePSALink handles POST /api/campaigns/{id}/psa-link, linking an
// internal campaign to a PSA portal campaign by request ID.
func (h *CampaignsHandler) HandlePSALink(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "id", "Campaign ID")
	if !ok {
		return
	}
	var req psaLinkRequest
	if !decodeBody(w, r, &req) {
		return
	}

	c, err := h.service.GetCampaign(r.Context(), id)
	if err != nil {
		if inventory.IsCampaignNotFound(err) {
			writeError(w, http.StatusNotFound, "Campaign not found")
			return
		}
		h.logger.Error(r.Context(), "failed to get campaign", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	c.PSACampaignRequestID = req.PSACampaignRequestID
	if err := h.service.UpdateCampaign(r.Context(), c); err != nil {
		if inventory.IsCampaignNotFound(err) {
			writeError(w, http.StatusNotFound, "Campaign not found")
			return
		}
		if inventory.IsValidationError(err) {
			writeError(w, http.StatusBadRequest, "invalid campaign data")
			return
		}
		h.logger.Error(r.Context(), "failed to update campaign", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	c.SetKind()
	writeJSON(w, http.StatusOK, c)
}

// psaProposeResponse is the response for HandlePSAPropose.
type psaProposeResponse struct {
	PushID string                   `json:"pushId,omitempty"`
	Diff   psacampaign.ProposedDiff `json:"diff"`
	// PayloadDigest identifies the exact payload being proposed. The client
	// echoes it back on publish so approval is bound to what was reviewed.
	PayloadDigest string `json:"payloadDigest,omitempty"`
}

// HandlePSAPropose handles POST /api/campaigns/{id}/psa-propose, computing the
// diff between the internal campaign and its linked PSA portal campaign and
// enqueueing it for human approval.
func (h *CampaignsHandler) HandlePSAPropose(w http.ResponseWriter, r *http.Request) {
	if h.psaSnapshots == nil || h.psaQueue == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA campaign sync not enabled")
		return
	}
	id, ok := pathID(w, r, "id", "Campaign ID")
	if !ok {
		return
	}

	c, err := h.service.GetCampaign(r.Context(), id)
	if err != nil {
		if inventory.IsCampaignNotFound(err) {
			writeError(w, http.StatusNotFound, "Campaign not found")
			return
		}
		h.logger.Error(r.Context(), "failed to get campaign", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	if c.PSACampaignRequestID == "" {
		writeError(w, http.StatusBadRequest, "campaign is not linked to a PSA portal campaign")
		return
	}

	campaigns, _, err := h.psaSnapshots.GetSnapshot(r.Context())
	if err != nil {
		h.logger.Error(r.Context(), "failed to get PSA campaign snapshot", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	var portal *psacampaign.PortalCampaign
	for i := range campaigns {
		if campaigns[i].CampaignRequestID == c.PSACampaignRequestID {
			portal = &campaigns[i]
			break
		}
	}
	if portal == nil {
		writeError(w, http.StatusNotFound, "linked PSA campaign not found in snapshot")
		return
	}

	if h.psaCatalog == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA catalog not enabled — run the harvester")
		return
	}
	resolver, err := h.buildResolver(r.Context())
	if err != nil {
		if errors.Is(err, psacampaign.ErrCatalogStale) {
			writeError(w, http.StatusServiceUnavailable, "PSA catalog is stale — run the harvester (cmd/psa-harvest) to refresh spec lists and subjects")
			return
		}
		h.logger.Error(r.Context(), "failed to build PSA catalog resolver", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	diff, err := psacampaign.TranslateToDiff(*c, *portal, resolver)
	if err != nil {
		// ErrUnknownSubject/ErrUnknownSpecList mean an operator-entered
		// name (or campaign language) hasn't been reconciled with the portal
		// catalog yet. ErrLegacySubjectsUnreconciled means migration 000024's
		// legacy backfill hasn't been reconciled by a baseline pull yet. All
		// three are expected, actionable 400s naming the offender and the fix,
		// not server faults. Anything else is unanticipated and stays a 500.
		if errors.Is(err, psacampaign.ErrUnknownSubject) ||
			errors.Is(err, psacampaign.ErrUnknownSpecList) ||
			errors.Is(err, psacampaign.ErrLegacySubjectsUnreconciled) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		h.logger.Error(r.Context(), "failed to translate campaign diff", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	if len(diff.Changes) == 0 {
		writeJSON(w, http.StatusOK, psaProposeResponse{Diff: diff})
		return
	}

	requestedBy := "analysis"
	if user, authOK := middleware.GetUserFromContext(r.Context()); authOK && user != nil && user.Username != "" {
		requestedBy = user.Username
	}

	row := psacampaign.PushRow{
		ID:                 uuid.New().String(),
		PSACampaignID:      c.PSACampaignRequestID,
		InternalCampaignID: c.ID,
		RequestedBy:        requestedBy,
		Diff:               diff,
		Status:             psacampaign.PushPending,
	}
	if err := h.psaQueue.Enqueue(r.Context(), row); err != nil {
		h.logger.Error(r.Context(), "failed to enqueue PSA push", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	digest, err := psacampaign.PayloadDigest(diff)
	if err != nil {
		h.logger.Error(r.Context(), "failed to digest proposed diff", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	writeJSON(w, http.StatusOK, psaProposeResponse{PushID: row.ID, Diff: diff, PayloadDigest: digest})
}

// psaPublishRequest is the body for HandlePSAPublish.
type psaPublishRequest struct {
	PushID string `json:"pushId"`
	// PayloadDigest is the digest the approver was shown, echoed back from the
	// propose response. When present it must still match the queued diff, so a
	// payload swapped between propose and publish cannot be approved by someone
	// who never saw it.
	PayloadDigest string `json:"payloadDigest,omitempty"`
}

// HandlePSAPublish handles POST /api/campaigns/{id}/psa-publish, approving a
// pending push-queue row. It never contacts psacard.com directly — the
// actual portal push happens out-of-band once approved.
func (h *CampaignsHandler) HandlePSAPublish(w http.ResponseWriter, r *http.Request) {
	if h.psaQueue == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA campaign sync not enabled")
		return
	}
	if h.psaSigner == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA push approval signing is not configured")
		return
	}
	var req psaPublishRequest
	if !decodeBody(w, r, &req) {
		return
	}

	user, authOK := middleware.GetUserFromContext(r.Context())
	if !authOK || user == nil || user.Username == "" {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	approvedBy := user.Username

	row, err := h.psaQueue.Get(r.Context(), req.PushID)
	if err != nil {
		if errors.Is(err, psacampaign.ErrPushNotFound) {
			writeError(w, http.StatusNotFound, "push row not found")
			return
		}
		h.logger.Error(r.Context(), "failed to read PSA push row", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	approval, err := psacampaign.SignApproval(row, approvedBy, time.Now(), h.psaSigner)
	if err != nil {
		h.logger.Error(r.Context(), "failed to sign PSA push approval", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	// Bind the approval to what the approver actually reviewed. A mismatch means
	// the queued payload changed underneath them.
	if req.PayloadDigest != "" && req.PayloadDigest != approval.PayloadDigest {
		writeError(w, http.StatusConflict, "the queued changes have changed since they were reviewed; re-open the proposal")
		return
	}

	if err := h.psaQueue.Approve(r.Context(), req.PushID, approval); err != nil {
		if errors.Is(err, psacampaign.ErrPushNotPending) {
			writeError(w, http.StatusConflict, "push row is not pending")
			return
		}
		h.logger.Error(r.Context(), "failed to approve PSA push", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	h.triggerPSAHarvest()
	writeJSON(w, http.StatusOK, map[string]string{"pushId": req.PushID, "status": string(psacampaign.PushApproved)})
}

// psaProposeCreateResponse is the response for HandlePSAProposeCreate.
type psaProposeCreateResponse struct {
	PushID   string                       `json:"pushId"`
	FormData psacampaign.CampaignFormData `json:"formData"`
	// PayloadDigest identifies the exact payload being proposed. The client
	// echoes it back on publish so approval is bound to what was reviewed.
	PayloadDigest string `json:"payloadDigest,omitempty"`
}

// HandlePSAProposeCreate handles POST /api/campaigns/{id}/psa-propose-create,
// building the full portal formData for an UNLINKED internal campaign and
// enqueueing a create for human approval. The portal campaign is created
// paused; approval goes through the existing psa-publish endpoint.
func (h *CampaignsHandler) HandlePSAProposeCreate(w http.ResponseWriter, r *http.Request) {
	if h.psaQueue == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA campaign sync not enabled")
		return
	}
	id, ok := pathID(w, r, "id", "Campaign ID")
	if !ok {
		return
	}

	c, err := h.service.GetCampaign(r.Context(), id)
	if err != nil {
		if inventory.IsCampaignNotFound(err) {
			writeError(w, http.StatusNotFound, "Campaign not found")
			return
		}
		h.logger.Error(r.Context(), "failed to get campaign", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	if c.PSACampaignRequestID != "" {
		writeError(w, http.StatusBadRequest, "campaign is already linked to a PSA portal campaign")
		return
	}

	// Dedupe guard: reject if a create for this campaign already exists. Pending/
	// approved/pushing rows mean a double-submit; a pushed-but-unlinked row means
	// the portal campaign was already created but its link-back failed — the
	// operator should link it manually (psa-link) rather than create a duplicate.
	existing, err := h.existingCreateStatus(r.Context(), c.ID)
	if err != nil {
		h.logger.Error(r.Context(), "failed to check for existing PSA create", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	switch existing {
	case psacampaign.PushPushed:
		writeError(w, http.StatusConflict, "a PSA campaign was already created for this campaign but is not linked — link it manually instead of creating another")
		return
	case psacampaign.PushPending, psacampaign.PushApproved, psacampaign.PushPushing:
		writeError(w, http.StatusConflict, "a PSA create is already queued for this campaign")
		return
	}

	if h.psaCatalog == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA catalog not enabled — run the harvester")
		return
	}
	resolver, err := h.buildResolver(r.Context())
	if err != nil {
		if errors.Is(err, psacampaign.ErrCatalogStale) {
			writeError(w, http.StatusServiceUnavailable, "PSA catalog is stale — run the harvester (cmd/psa-harvest) to refresh spec lists and subjects")
			return
		}
		h.logger.Error(r.Context(), "failed to build PSA catalog resolver", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	fd, err := psacampaign.TranslateToCreate(*c, resolver)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	requestedBy := "analysis"
	if user, authOK := middleware.GetUserFromContext(r.Context()); authOK && user != nil && user.Username != "" {
		requestedBy = user.Username
	}

	row := psacampaign.PushRow{
		ID:                 uuid.New().String(),
		Operation:          psacampaign.OpCreate,
		InternalCampaignID: c.ID,
		RequestedBy:        requestedBy,
		Diff:               psacampaign.ProposedDiff{Create: &fd},
		Status:             psacampaign.PushPending,
	}
	if err := h.psaQueue.Enqueue(r.Context(), row); err != nil {
		// Closes the TOCTOU gap in existingCreateStatus above: the partial unique
		// index rejects a concurrent second *unresolved* create that raced past
		// the in-memory check. (The pushed-but-unlinked case is handled by the
		// existingCreateStatus switch, not the index.)
		if errors.Is(err, psacampaign.ErrDuplicateCreate) {
			writeError(w, http.StatusConflict, "a PSA create is already queued for this campaign")
			return
		}
		h.logger.Error(r.Context(), "failed to enqueue PSA create", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	digest, err := psacampaign.PayloadDigest(row.Diff)
	if err != nil {
		h.logger.Error(r.Context(), "failed to digest proposed create", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}

	writeJSON(w, http.StatusOK, psaProposeCreateResponse{PushID: row.ID, FormData: fd, PayloadDigest: digest})
}

// existingCreateStatus returns the status of an existing OpCreate push row for
// internalCampaignID, or "" if none exists. It checks unresolved rows (pending,
// approved, pushing) plus pushed rows — a pushed-but-unlinked create means the
// portal campaign exists and a re-create would duplicate it.
func (h *CampaignsHandler) existingCreateStatus(ctx context.Context, internalCampaignID string) (psacampaign.PushStatus, error) {
	for _, status := range []psacampaign.PushStatus{psacampaign.PushPending, psacampaign.PushApproved, psacampaign.PushPushing, psacampaign.PushPushed} {
		rows, err := h.psaQueue.ListByStatus(ctx, status)
		if err != nil {
			return "", err
		}
		for _, row := range rows {
			if row.Operation == psacampaign.OpCreate && row.InternalCampaignID == internalCampaignID {
				return status, nil
			}
		}
	}
	return "", nil
}

// psaPushRowResponse is one row of HandleListPSAPushes. For creates the full
// proposed formData is echoed (so the modal can render the preview without
// re-proposing); for updates the field diff is echoed.
type psaPushRowResponse struct {
	CampaignID  string                        `json:"campaignId"`
	PushID      string                        `json:"pushId"`
	Operation   psacampaign.Operation         `json:"operation"`
	Status      psacampaign.PushStatus        `json:"status"`
	Error       string                        `json:"error,omitempty"`
	FormData    *psacampaign.CampaignFormData `json:"formData,omitempty"`
	Diff        *psacampaign.ProposedDiff     `json:"diff,omitempty"`
	RequestedBy string                        `json:"requestedBy,omitempty"`
	ApprovedBy  string                        `json:"approvedBy,omitempty"`
	UpdatedAt   time.Time                     `json:"updatedAt"`
	// PayloadDigest lets the approve modal bind its publish call to the payload
	// it rendered from this row.
	PayloadDigest string `json:"payloadDigest,omitempty"`
}

// HandleListPSAPushes handles GET /api/psa-pushes, returning the most recent
// push-queue row per internal campaign (any status). Latest-row-wins is
// computed in SQL; the frontend maps resolved (pushed) rows to "no indicator".
func (h *CampaignsHandler) HandleListPSAPushes(w http.ResponseWriter, r *http.Request) {
	if h.psaQueue == nil {
		writeError(w, http.StatusServiceUnavailable, "PSA campaign sync not enabled")
		return
	}
	rows, err := h.psaQueue.LatestPerCampaign(r.Context())
	if err != nil {
		h.logger.Error(r.Context(), "failed to list PSA pushes", observability.Err(err))
		writeError(w, http.StatusInternalServerError, "Internal server error")
		return
	}
	pushes := make([]psaPushRowResponse, 0, len(rows))
	for _, row := range rows {
		resp := psaPushRowResponse{
			CampaignID:  row.InternalCampaignID,
			PushID:      row.ID,
			Operation:   row.Operation,
			Status:      row.Status,
			Error:       row.Error,
			RequestedBy: row.RequestedBy,
			ApprovedBy:  row.ApprovedBy,
			UpdatedAt:   row.UpdatedAt,
		}
		if row.Operation == psacampaign.OpCreate {
			resp.FormData = row.Diff.Create
		} else if len(row.Diff.Changes) > 0 {
			resp.Diff = &psacampaign.ProposedDiff{Changes: row.Diff.Changes}
		}
		// Digest the row as stored so the approve modal can echo it back on
		// publish. A digest failure here is not worth failing the whole list
		// over — publish simply falls back to its unbound path for that row.
		if digest, err := psacampaign.PayloadDigest(row.Diff); err == nil {
			resp.PayloadDigest = digest
		}
		pushes = append(pushes, resp)
	}
	writeJSON(w, http.StatusOK, map[string]any{"pushes": pushes})
}

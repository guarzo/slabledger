package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guarzo/slabledger/internal/adapters/clients/httpx"
	"github.com/guarzo/slabledger/internal/adapters/httpserver/middleware"
	"github.com/guarzo/slabledger/internal/domain/auth"
	"github.com/guarzo/slabledger/internal/domain/dhlisting"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

func newTestHandlerWithDHListing(svc *mocks.MockInventoryService, dhSvc dhlisting.Service) *CampaignsHandler {
	return NewCampaignsHandler(svc, nil, nil, nil, mocks.NewMockLogger(), nil,
		WithFinanceService(&mocks.MockFinanceService{}),
		WithExportService(&mocks.MockExportService{}),
		WithDHListingService(dhSvc))
}

func TestHandleListPurchaseOnDHAttemptGate(t *testing.T) {
	const purchaseID = "p-attempt"
	received := "2026-04-16T00:00:00Z"
	purchase := &inventory.Purchase{
		ID: purchaseID, CertNumber: "CERT-ATTEMPT", ReceivedAt: &received,
		DHInventoryID: 42, DHStatus: inventory.DHStatusInStock, ReviewedPriceCents: 50000,
	}

	tests := []struct {
		name          string
		startedAt     time.Time
		confirm       bool
		retryable     bool
		wantStatus    int
		wantCode      string
		wantListCalls int
		wantConfirmed bool
	}{
		{
			name: "fresh attempt blocks", startedAt: time.Now().Add(-time.Minute),
			wantStatus: http.StatusConflict, wantCode: "dh_mutation_in_flight",
		},
		{
			name: "stale retryable list replaces permission in this click", startedAt: time.Now().Add(-10 * time.Minute), retryable: true,
			wantStatus: http.StatusOK, wantListCalls: 1, wantConfirmed: true,
		},
		{
			name: "stale attempt asks for confirmation", startedAt: time.Now().Add(-10 * time.Minute),
			wantStatus: http.StatusConflict, wantCode: "stale_dh_attempt_confirmation_required",
		},
		{
			name: "confirmed stale attempt continues", startedAt: time.Now().Add(-10 * time.Minute), confirm: true,
			wantStatus: http.StatusOK, wantListCalls: 1, wantConfirmed: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listCalls := 0
			listing := &mocks.MockDHListingService{ListPurchasesFn: func(ctx context.Context, _ []string) dhlisting.DHListingResult {
				listCalls++
				if inventory.StaleDHListingAttemptConfirmed(ctx) != tt.wantConfirmed {
					t.Errorf("stale confirmation = %v, want %v", inventory.StaleDHListingAttemptConfirmed(ctx), tt.wantConfirmed)
				}
				return dhlisting.DHListingResult{Listed: 1, Total: 1}
			}}
			state := &mocks.ConfirmedReturnServiceMock{GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
				return &inventory.ConfirmedReturnState{
					Purchase: purchase,
					PrecedingAttempt: &inventory.DHMutationAttempt{
						ID: "attempt-1", Kind: "list", Phase: "intake_patch_sync", StartedAt: tt.startedAt, Retryable: tt.retryable,
					},
				}, nil
			}}
			h := NewCampaignsHandler(
				&mocks.MockInventoryService{GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { return purchase, nil }},
				nil, nil, nil, mocks.NewMockLogger(), nil,
				WithConfirmedReturnService(state), WithDHListingService(listing),
			)
			path := "/api/purchases/" + purchaseID + "/list-on-dh"
			if tt.confirm {
				path += "?confirmStaleAttempt=true"
			}
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.SetPathValue("purchaseId", purchaseID)
			rec := httptest.NewRecorder()

			h.HandleListPurchaseOnDH(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantCode != "" {
				var body struct {
					Code string `json:"code"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if body.Code != tt.wantCode {
					t.Errorf("code = %q, want %q", body.Code, tt.wantCode)
				}
			}
			if listCalls != tt.wantListCalls {
				t.Errorf("list calls = %d, want %d", listCalls, tt.wantListCalls)
			}
		})
	}
}

func TestHandleListPurchaseOnDHRejectsRecreateWithoutPersistedServerFailure(t *testing.T) {
	const purchaseID = "p-recreate-unqualified"
	received := "2026-04-16T00:00:00Z"
	purchase := &inventory.Purchase{
		ID: purchaseID, CertNumber: "69007166", ReceivedAt: &received,
		DHInventoryID: 647476, DHStatus: inventory.DHStatusInStock, ReviewedPriceCents: 32100,
	}
	listCalls := 0
	listing := &mocks.MockDHListingService{ListPurchasesFn: func(context.Context, []string) dhlisting.DHListingResult {
		listCalls++
		return dhlisting.DHListingResult{Listed: 1, Total: 1}
	}}
	returns := &mocks.ConfirmedReturnServiceMock{GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
		return &inventory.ConfirmedReturnState{
			Purchase: purchase,
			PrecedingAttempt: &inventory.DHMutationAttempt{
				Kind: "list", Phase: "intake_patch_sync", Retryable: true,
			},
		}, nil
	}}
	h := NewCampaignsHandler(
		&mocks.MockInventoryService{GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { return purchase, nil }},
		nil, nil, nil, mocks.NewMockLogger(), nil,
		WithConfirmedReturnService(returns), WithDHListingService(listing),
	)
	req := httptest.NewRequest(http.MethodPost, "/api/purchases/"+purchaseID+"/list-on-dh?confirmDHRecreate=true", nil)
	req.SetPathValue("purchaseId", purchaseID)
	rec := httptest.NewRecorder()

	h.HandleListPurchaseOnDH(rec, req)

	if rec.Code != http.StatusConflict || listCalls != 0 || !strings.Contains(rec.Body.String(), `"code":"dh_inventory_recreate_precondition_failed"`) {
		t.Fatalf("status/body/list calls = %d/%s/%d", rec.Code, rec.Body.String(), listCalls)
	}
}

func TestHandleListPurchaseOnDHPromptsToRecreateAfterDHServerFailure(t *testing.T) {
	const purchaseID = "p-recreate"
	received := "2026-04-16T00:00:00Z"
	purchase := &inventory.Purchase{
		ID: purchaseID, CertNumber: "69007166", ReceivedAt: &received,
		DHInventoryID: 647476, DHStatus: inventory.DHStatusInStock, ReviewedPriceCents: 32100,
	}
	listing := &mocks.MockDHListingService{ListPurchasesFn: func(context.Context, []string) dhlisting.DHListingResult {
		return dhlisting.DHListingResult{FailedCerts: map[string]error{
			purchase.CertNumber: &inventory.DHListingPatchRetryError{
				Cause:            &httpx.UpstreamError{Provider: "dh", StatusCode: http.StatusInternalServerError, Message: "provider failed"},
				RecreateEligible: true,
			},
		}}
	}}
	returns := &mocks.ConfirmedReturnServiceMock{GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
		return &inventory.ConfirmedReturnState{Purchase: purchase}, nil
	}}
	h := NewCampaignsHandler(
		&mocks.MockInventoryService{GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { return purchase, nil }},
		nil, nil, nil, mocks.NewMockLogger(), nil,
		WithConfirmedReturnService(returns), WithDHListingService(listing),
	)
	req := httptest.NewRequest(http.MethodPost, "/api/purchases/"+purchaseID+"/list-on-dh", nil)
	req.SetPathValue("purchaseId", purchaseID)
	rec := httptest.NewRecorder()

	h.HandleListPurchaseOnDH(rec, req)

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"dh_inventory_recreate_confirmation_required"`) {
		t.Fatalf("status/body = %d/%s", rec.Code, rec.Body.String())
	}
}

func TestHandleListPurchaseOnDHReportsReplayConflictBeforeRecreatePrompt(t *testing.T) {
	const purchaseID = "p-recreate-conflict"
	received := "2026-04-16T00:00:00Z"
	purchase := &inventory.Purchase{
		ID: purchaseID, CertNumber: "69007166", ReceivedAt: &received,
		DHInventoryID: 647476, DHStatus: inventory.DHStatusInStock, ReviewedPriceCents: 32100,
	}
	listing := &mocks.MockDHListingService{ListPurchasesFn: func(context.Context, []string) dhlisting.DHListingResult {
		return dhlisting.DHListingResult{FailedCerts: map[string]error{
			purchase.CertNumber: &inventory.DHListingPatchRetryError{
				Cause:            inventory.NewReturnConflict("identity_conflict", "prepared listing request changed"),
				RecreateEligible: true,
			},
		}}
	}}
	returns := &mocks.ConfirmedReturnServiceMock{GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
		return &inventory.ConfirmedReturnState{Purchase: purchase}, nil
	}}
	h := NewCampaignsHandler(
		&mocks.MockInventoryService{GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { return purchase, nil }},
		nil, nil, nil, mocks.NewMockLogger(), nil,
		WithConfirmedReturnService(returns), WithDHListingService(listing),
	)
	req := httptest.NewRequest(http.MethodPost, "/api/purchases/"+purchaseID+"/list-on-dh", nil)
	req.SetPathValue("purchaseId", purchaseID)
	rec := httptest.NewRecorder()

	h.HandleListPurchaseOnDH(rec, req)

	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), `"code":"identity_conflict"`) || strings.Contains(rec.Body.String(), "re-create") {
		t.Fatalf("status/body = %d/%s", rec.Code, rec.Body.String())
	}
}

func TestHandleListPurchaseOnDHRecoversSoldInventoryBeforeListing(t *testing.T) {
	const purchaseID = "p-sold-in-hand"
	received := "2026-04-16T00:00:00Z"
	purchase := &inventory.Purchase{
		ID: purchaseID, CertNumber: "162266257", Grader: "PSA", ReceivedAt: &received,
		DHInventoryID: 467301, DHStatus: inventory.DHStatusSold, ReviewedPriceCents: 50000,
	}
	serverSaleID := "server-sale"
	returnCalls := 0
	listCalls := 0
	returns := &mocks.ConfirmedReturnServiceMock{
		ConfirmReturnFn: func(_ context.Context, id string, req inventory.ConfirmReturnRequest) (*inventory.ConfirmedReturnState, error) {
			returnCalls++
			if id != purchaseID || !req.ReturnConfirmed || !req.RepushIfReturnRejected {
				t.Fatalf("return request = id %q, %+v", id, req)
			}
			if req.ExpectedSaleID == nil || *req.ExpectedSaleID != serverSaleID {
				t.Fatalf("return sale CAS = %v, want %q", req.ExpectedSaleID, serverSaleID)
			}
			if req.ExpectedTarget == nil || req.ExpectedTarget.DHInventoryID != purchase.DHInventoryID {
				t.Fatalf("return target = %+v", req.ExpectedTarget)
			}
			purchase.DHStatus = inventory.DHStatusInStock
			return &inventory.ConfirmedReturnState{Purchase: purchase}, nil
		},
		GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
			return &inventory.ConfirmedReturnState{Purchase: purchase, ExpectedSaleID: &serverSaleID}, nil
		},
	}
	listing := &mocks.MockDHListingService{ListPurchasesFn: func(context.Context, []string) dhlisting.DHListingResult {
		listCalls++
		if purchase.DHStatus != inventory.DHStatusInStock {
			t.Fatalf("listed before sold recovery completed: %s", purchase.DHStatus)
		}
		return dhlisting.DHListingResult{Listed: 1, Synced: 1, Total: 1}
	}}
	h := NewCampaignsHandler(
		&mocks.MockInventoryService{GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { return purchase, nil }},
		nil, nil, nil, mocks.NewMockLogger(), nil,
		WithConfirmedReturnService(returns), WithDHListingService(listing),
	)
	req := httptest.NewRequest(http.MethodPost, "/api/purchases/"+purchaseID+"/list-on-dh?confirmDHSold=true", nil)
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserContextKey, &auth.User{Username: "owner"}))
	req.SetPathValue("purchaseId", purchaseID)
	rec := httptest.NewRecorder()

	h.HandleListPurchaseOnDH(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if returnCalls != 1 || listCalls != 1 {
		t.Fatalf("return/list calls = %d/%d, want 1/1", returnCalls, listCalls)
	}
}

func TestHandleListPurchaseOnDH(t *testing.T) {
	const purchaseID = "p1"
	receivedAtStr := "2026-04-16T00:00:00Z"
	receivedAt := &receivedAtStr

	readyPurchase := func() *inventory.Purchase {
		return &inventory.Purchase{
			ID:                 purchaseID,
			CertNumber:         "CERT123",
			ReceivedAt:         receivedAt,
			DHInventoryID:      42,
			DHStatus:           inventory.DHStatusInStock,
			ReviewedPriceCents: 50000, // required: DH now honors listing_price_cents as-is
		}
	}

	tests := []struct {
		name           string
		getPurchase    func(ctx context.Context, id string) (*inventory.Purchase, error)
		listFn         func(ctx context.Context, certs []string) dhlisting.DHListingResult
		dhSvc          dhlisting.Service // if nil, a default mock with listFn is used; if explicitly nil-interface, handler runs without dhListingSvc
		omitDHSvc      bool
		wantStatus     int
		wantErrSubstr  string
		wantListedFrom []string // if set, verifies the cert numbers passed to ListPurchases
	}{
		{
			name:        "success lists purchase",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) { return readyPurchase(), nil },
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 1, Synced: 1, Total: 1}
			},
			wantStatus:     http.StatusOK,
			wantListedFrom: []string{"CERT123"},
		},
		{
			name: "purchase not found → 404",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				return nil, inventory.ErrPurchaseNotFound
			},
			wantStatus:    http.StatusNotFound,
			wantErrSubstr: "not found",
		},
		{
			name:          "inventory service error → 500",
			getPurchase:   func(ctx context.Context, id string) (*inventory.Purchase, error) { return nil, errors.New("db error") },
			wantStatus:    http.StatusInternalServerError,
			wantErrSubstr: "Internal",
		},
		{
			name: "not received → 409",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				p := readyPurchase()
				p.ReceivedAt = nil
				return p, nil
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "received",
		},
		{
			name: "not yet pushed to DH and not pending → 409",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				p := readyPurchase()
				p.DHInventoryID = 0
				return p, nil
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "not yet pushed",
		},
		{
			name: "pending DH push is forwarded to service for inline push + list",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				p := readyPurchase()
				p.DHInventoryID = 0
				p.DHPushStatus = inventory.DHPushStatusPending
				return p, nil
			},
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 1, Synced: 1, Total: 1}
			},
			wantStatus:     http.StatusOK,
			wantListedFrom: []string{"CERT123"},
		},
		{
			name: "held DH push → 409 with held-specific message",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				p := readyPurchase()
				p.DHInventoryID = 0
				p.DHPushStatus = inventory.DHPushStatusHeld
				return p, nil
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "held for review",
		},
		{
			name: "already listed → 409",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				p := readyPurchase()
				p.DHStatus = inventory.DHStatusListed
				return p, nil
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "already listed",
		},
		{
			name: "no reviewed price → 409",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				p := readyPurchase()
				p.ReviewedPriceCents = 0
				return p, nil
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "Review the price",
		},
		{
			// Price Override dialog writes OverridePriceCents, not ReviewedPriceCents.
			// The handler must honor it the same way the listing service does via
			// dhlisting.ResolveListingPriceCents. Mirrors what
			// UpdatePurchasePriceOverride writes in production: price, source, and
			// an RFC3339 override_set_at.
			name: "override-only price allows listing",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) {
				p := readyPurchase()
				p.ReviewedPriceCents = 0
				p.OverridePriceCents = 12500
				p.OverrideSource = inventory.OverrideSourceManual
				p.OverrideSetAt = "2026-04-21T12:00:00Z"
				return p, nil
			},
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 1, Synced: 1, Total: 1}
			},
			wantStatus:     http.StatusOK,
			wantListedFrom: []string{"CERT123"},
		},
		{
			name:          "dh listing service not configured → 503",
			omitDHSvc:     true,
			wantStatus:    http.StatusServiceUnavailable,
			wantErrSubstr: "not configured",
		},
		{
			// DH channel sync returns 422 — handler surfaces it as 422 with the upstream message.
			name:        "DH channel sync returns 422 — handler surfaces it as 422",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) { return readyPurchase(), nil },
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{
					Listed: 0, Skipped: 1, Total: 1,
					FailedCerts: map[string]error{
						"CERT123": &httpx.UpstreamError{
							Provider:   "dh",
							Op:         "POST /v1/enterprise/inventory/42/sync",
							StatusCode: 422,
							Body:       `{"error":"No active channel configured for: shopify"}`,
							Message:    "No active channel configured for: shopify",
						},
					},
				}
			},
			wantStatus:    http.StatusUnprocessableEntity,
			wantErrSubstr: "No active channel configured for: shopify",
		},
		{
			name:        "5xx upstream error in FailedCerts → 502 via dhErrorStatus",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) { return readyPurchase(), nil },
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{
					Listed: 0, Total: 1,
					FailedCerts: map[string]error{
						"CERT123": &httpx.UpstreamError{
							Provider:   "dh",
							Op:         "POST /v1/foo",
							StatusCode: 500,
							Message:    "boom",
						},
					},
				}
			},
			wantStatus:    http.StatusBadGateway,
			wantErrSubstr: "status 500",
		},
		{
			// Exercises the fallback re-read path: no FailedCerts entry, but
			// the post-list re-read shows DHInventoryID still 0, so the
			// handler returns the "no recorded upstream error" defensive
			// fallback rather than a stale "will retry" string.
			name: "listing returns zero listed with no FailedCerts + cleared inventory ID → 502 no-recorded-error",
			getPurchase: func() func(ctx context.Context, id string) (*inventory.Purchase, error) {
				call := 0
				return func(ctx context.Context, id string) (*inventory.Purchase, error) {
					call++
					if call == 1 {
						return readyPurchase(), nil // initial validation passes
					}
					p := readyPurchase()
					p.DHInventoryID = 0 // re-read shows ID was cleared
					return p, nil
				}
			}(),
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 0, Total: 1} // no FailedCerts
			},
			wantStatus:    http.StatusBadGateway,
			wantErrSubstr: "no recorded upstream error",
		},
		{
			name: "inline push left purchase unmatched → 409 with unmatched message",
			getPurchase: func() func(ctx context.Context, id string) (*inventory.Purchase, error) {
				call := 0
				return func(ctx context.Context, id string) (*inventory.Purchase, error) {
					call++
					if call == 1 {
						p := readyPurchase()
						p.DHInventoryID = 0
						p.DHPushStatus = inventory.DHPushStatusPending // precondition: allowed through
						return p, nil
					}
					p := readyPurchase()
					p.DHInventoryID = 0
					p.DHPushStatus = inventory.DHPushStatusUnmatched // service marked it unmatched
					return p, nil
				}
			}(),
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 0, Skipped: 1, Total: 1}
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "could not be matched",
		},
		{
			name: "inline push ended in held state → 409 with held-specific message",
			getPurchase: func() func(ctx context.Context, id string) (*inventory.Purchase, error) {
				call := 0
				return func(ctx context.Context, id string) (*inventory.Purchase, error) {
					call++
					if call == 1 {
						p := readyPurchase()
						p.DHInventoryID = 0
						p.DHPushStatus = inventory.DHPushStatusPending
						return p, nil
					}
					p := readyPurchase()
					p.DHInventoryID = 0
					p.DHPushStatus = inventory.DHPushStatusHeld
					return p, nil
				}
			}(),
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 0, Skipped: 1, Total: 1}
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "held for review",
		},
		{
			name: "inline push was dismissed → 409 with dismissed message",
			getPurchase: func() func(ctx context.Context, id string) (*inventory.Purchase, error) {
				call := 0
				return func(ctx context.Context, id string) (*inventory.Purchase, error) {
					call++
					if call == 1 {
						p := readyPurchase()
						p.DHInventoryID = 0
						p.DHPushStatus = inventory.DHPushStatusPending
						return p, nil
					}
					p := readyPurchase()
					p.DHInventoryID = 0
					p.DHPushStatus = inventory.DHPushStatusDismissed
					return p, nil
				}
			}(),
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 0, Skipped: 1, Total: 1}
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "dismissed",
		},
		{
			name:        "DH reports item sold → 409 with plain sale message",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) { return readyPurchase(), nil },
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Listed: 0, Total: 1, FailedCerts: map[string]error{
					"CERT123": inventory.NewDHNonMutationError("dh_inventory_sold", "DH reports this card as sold. It was not listed again; record the sale in SlabLedger.", nil),
				}}
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "reports this card as sold",
		},
		{
			name:        "listings paused → 409 with pause-specific message",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) { return readyPurchase(), nil },
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{Skipped: 1, Total: 1, Paused: true}
			},
			wantStatus:    http.StatusConflict,
			wantErrSubstr: "DH listings are paused",
		},
		{
			name:        "PSA keys exhausted → 502 with toast-friendly message",
			getPurchase: func(ctx context.Context, id string) (*inventory.Purchase, error) { return readyPurchase(), nil },
			listFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
				return dhlisting.DHListingResult{
					Error: fmt.Errorf("%w: underlying 401", dhlisting.ErrPSAKeysExhausted),
				}
			},
			wantStatus:    http.StatusBadGateway,
			wantErrSubstr: "PSA authentication temporarily unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &mocks.MockInventoryService{GetPurchaseFn: tt.getPurchase}

			var capturedCerts []string
			var dhSvc dhlisting.Service
			if !tt.omitDHSvc {
				dhSvc = &mocks.MockDHListingService{
					ListPurchasesFn: func(ctx context.Context, certs []string) dhlisting.DHListingResult {
						capturedCerts = certs
						if tt.listFn != nil {
							return tt.listFn(ctx, certs)
						}
						return dhlisting.DHListingResult{}
					},
				}
			}

			h := newTestHandlerWithDHListing(svc, dhSvc)

			req := httptest.NewRequest(http.MethodPost, "/api/purchases/"+purchaseID+"/list-on-dh", nil)
			req.SetPathValue("purchaseId", purchaseID)
			rec := httptest.NewRecorder()

			h.HandleListPurchaseOnDH(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantErrSubstr != "" {
				msg := decodeErrorResponse(t, rec)
				if !strings.Contains(msg, tt.wantErrSubstr) {
					t.Errorf("error body = %q, want substring %q", msg, tt.wantErrSubstr)
				}
			}
			if tt.wantListedFrom != nil {
				if !slices.Equal(capturedCerts, tt.wantListedFrom) {
					t.Errorf("ListPurchases called with %v, want %v", capturedCerts, tt.wantListedFrom)
				}
			}
		})
	}
}

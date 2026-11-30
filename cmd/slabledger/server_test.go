package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/guarzo/slabledger/internal/adapters/httpserver/handlers"
	"github.com/guarzo/slabledger/internal/adapters/httpserver/middleware"
	"github.com/guarzo/slabledger/internal/domain/auth"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/domain/observability"
	"github.com/guarzo/slabledger/internal/domain/psacampaign"
	"github.com/guarzo/slabledger/internal/platform/config"
	"github.com/guarzo/slabledger/internal/platform/crypto"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// noDiffCampaignAndPortal returns a linked internal campaign and its matching
// portal campaign whose scalar fields agree exactly, so TranslateToDiff
// produces zero changes — isolating the test from anything but the catalog
// wiring under test.
func noDiffCampaignAndPortal() (*inventory.Campaign, psacampaign.PortalCampaign) {
	c := &inventory.Campaign{
		ID:                   "c1",
		PSACampaignRequestID: "portal-1",
		BuyTermsCLPct:        0.75,
		DailySpendCapCents:   400000,
		GradeRange:           "9-10",
		YearRange:            "2020-2024",
		PriceRange:           "100-3000",
		CLConfidence:         "3-4",
	}
	portal := psacampaign.PortalCampaign{
		CampaignRequestID: "portal-1",
		BuyPercentClv:     75,
		DailyBudgetCents:  400000,
		BuyBox: psacampaign.CampaignBuyBox{
			GradeMin: "9", GradeMax: "10", YearMin: 2020, YearMax: 2024,
			PriceMinCents: 10000, PriceMaxCents: 300000, ClvConfidenceMin: 3,
		},
	}
	return c, portal
}

// TestCampaignsHandlerOptions_WiresPSACatalogStore exercises
// campaignsHandlerOptions end-to-end through an actual handler call, rather
// than inspecting the returned option slice, so the assertion survives
// refactors of CampaignsHandlerOption's internal shape. Deleting the
// PSACatalogStore branch in campaignsHandlerOptions (or the whole append in
// startWebServer, pre-extraction) leaves h.psaCatalog nil in the running
// binary — invisible to every test that builds the handler directly with
// WithPSACatalogStore in hand, which is exactly what Task 9's tests do. This
// test goes through campaignsHandlerOptions itself to close that gap.
func TestCampaignsHandlerOptions_WiresPSAHarvestTrigger(t *testing.T) {
	cfg := config.Default()
	signer, err := crypto.NewHMACSigner(strings.Repeat("k", 32), "test-key")
	if err != nil {
		t.Fatal(err)
	}
	triggered := make(chan struct{}, 1)
	trigger := &mocks.PSAHarvestTriggerMock{TriggerFn: func(context.Context) error {
		triggered <- struct{}{}
		return nil
	}}
	queue := &mocks.PushQueueStoreMock{
		GetFn: func(context.Context, string) (psacampaign.PushRow, error) {
			return psacampaign.PushRow{ID: "push-1", Operation: psacampaign.OpUpdate, Diff: psacampaign.ProposedDiff{Changes: []psacampaign.FieldChange{{Field: "budget", Old: "1", New: "2"}}}}, nil
		},
	}
	deps := ServerDependencies{PSAHarvestTrigger: trigger, PSAPushQueue: queue, PSAApprovalSigner: signer}
	h := handlers.NewCampaignsHandler(nil, nil, nil, nil, observability.NewNoopLogger(), context.Background(), campaignsHandlerOptions(deps)...)
	req := httptest.NewRequest(http.MethodPost, "/api/campaigns/c1/psa-publish", strings.NewReader(`{"pushId":"push-1"}`))
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserContextKey, &auth.User{Username: "alice"}))
	rec := httptest.NewRecorder()
	h.HandlePSAPublish(rec, req)
	h.WaitBackground()
	if rec.Code != http.StatusOK {
		t.Fatalf("publish status = %d, body %s", rec.Code, rec.Body.String())
	}
	select {
	case <-triggered:
	default:
		t.Fatal("campaignsHandlerOptions did not wire the harvest trigger")
	}

	cfg.PSAPortal.HarvestTriggerToken = "FlyV1 scoped-token"
	built := buildPSAHarvestTrigger(t.Context(), &cfg, observability.NewNoopLogger())
	if built == nil {
		t.Fatal("configured token produced nil trigger")
	}
	cfg.PSAPortal.HarvestTriggerToken = ""
	if got := buildPSAHarvestTrigger(t.Context(), &cfg, observability.NewNoopLogger()); got != nil {
		t.Fatal("empty token produced a trigger")
	}
}

func TestCampaignsHandlerOptions_WiresPSACatalogStore(t *testing.T) {
	c, portal := noDiffCampaignAndPortal()
	now := time.Now()

	deps := ServerDependencies{
		CampaignsService: &mocks.MockInventoryService{
			GetCampaignFn: func(ctx context.Context, id string) (*inventory.Campaign, error) {
				return c, nil
			},
		},
		PSASnapshotStore: &mocks.SnapshotStoreMock{
			GetSnapshotFn: func(ctx context.Context) ([]psacampaign.PortalCampaign, time.Time, error) {
				return []psacampaign.PortalCampaign{portal}, now, nil
			},
		},
		PSAPushQueue: &mocks.PushQueueStoreMock{},
		PSACatalogStore: &mocks.CatalogStoreMock{
			SpecListsFn: func(ctx context.Context) ([]psacampaign.SpecListRef, time.Time, error) {
				return nil, now, nil
			},
			SubjectsFn: func(ctx context.Context, categoryID int) ([]psacampaign.SubjectRef, time.Time, error) {
				return nil, now, nil
			},
		},
	}

	h := handlers.NewCampaignsHandler(
		deps.CampaignsService, nil, nil, nil,
		observability.NewNoopLogger(), context.Background(),
		campaignsHandlerOptions(deps)...,
	)

	req := httptest.NewRequest(http.MethodPost, "/api/campaigns/c1/psa-propose", strings.NewReader(`{}`))
	req.SetPathValue("id", "c1")
	rec := httptest.NewRecorder()
	h.HandlePSAPropose(rec, req)

	// A nil h.psaCatalog (the PSACatalogStore branch missing from
	// campaignsHandlerOptions) short-circuits to this exact 503 before ever
	// reaching TranslateToDiff — so its absence here is the discriminator.
	if rec.Code == http.StatusServiceUnavailable && strings.Contains(rec.Body.String(), "PSA catalog not enabled") {
		t.Fatalf("psaCatalog was not wired: got %d %s", rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 (catalog wired, zero diff), got %d: %s", rec.Code, rec.Body.String())
	}
}

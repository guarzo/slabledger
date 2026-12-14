package scheduler

import (
	"context"
	"strings"
	"testing"

	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// newQuotaTestScheduler builds a coordinated push scheduler over one received,
// pending card whose psa_import always returns result.
func newQuotaTestScheduler(t *testing.T, result dh.PSAImportResult, keysAvailable bool) (*DHPushScheduler, *mocks.DHPSAImportRotatorMock, *mocks.MockDHPushStatusUpdater, *mocks.MockEventRecorder, *int) {
	t.Helper()
	received := "2026-12-13 03:42:00Z"
	card := inventory.Purchase{ID: "p1", CampaignID: "c1", CertNumber: "181839015", Grader: "PSA", CardName: "Lugia", SetName: "30C", CardNumber: "149", BuyCostCents: 1000, DHPushStatus: inventory.DHPushStatusPending, ReceivedAt: &received}
	scope := &mocks.PurchaseMutationScopeMock{WithPurchaseMutationFn: func(c context.Context, _ string, fn func(context.Context) error) error { return fn(c) }}
	guards := &mocks.DHMutationGuardsMock{GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
		cp := card
		return &inventory.ConfirmedReturnState{Purchase: &cp}, nil
	}}
	prepared := 0
	repo := &mocks.ConfirmedReturnRepositoryMock{PrepareDHMutationFn: func(_ context.Context, id string, r inventory.DHMutationRequest) (*inventory.DHMutationAttempt, error) {
		prepared++
		return &inventory.DHMutationAttempt{ID: "a", CapturedPurchaseID: id, Kind: r.Kind, Phase: r.Phase, PayloadIdentity: r.PayloadIdentity}, nil
	}}
	importer := &mocks.DHPSAImportRotatorMock{PSAKeysAvailableFn: func(context.Context) bool { return keysAvailable }}
	importer.PSAImportFn = func(_ context.Context, items []dh.PSAImportItem) (*dh.PSAImportResponse, error) {
		r := result
		r.CertNumber = items[0].CertNumber
		return &dh.PSAImportResponse{Success: true, Results: []dh.PSAImportResult{r}}, nil
	}
	reader := &mocks.PurchaseRepositoryMock{
		GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { cp := card; return &cp, nil },
		GetPurchasesByDHPushStatusFn: func(context.Context, string, int) ([]inventory.Purchase, error) {
			return []inventory.Purchase{card}, nil
		},
	}
	attempts := 0
	store := &mocks.InMemoryCampaignStore{IncrementDHPushAttemptsFn: func(context.Context, string) (int, error) { attempts++; return attempts, nil }}
	status := &mocks.MockDHPushStatusUpdater{}
	events := &mocks.MockEventRecorder{}
	s := NewDHPushScheduler(reader, status, importer, &mocks.MockDHFieldsUpdater{}, &mocks.DHCardIDSaverMock{}, mocks.NewMockLogger(), DHPushConfig{},
		WithDHPushMutationCoordinator(inventory.NewDHMutationCoordinator(scope, repo), scope, guards, reader),
		WithDHPushConfigLoader(store), WithDHPushAttemptIncrementer(store), WithDHPushEventRecorder(events))
	return s, importer, status, events, &prepared
}

// With every PSA key spent for the day, no cycle sends a psa_import or opens
// an attempt — not just the rest of the cycle that found the limit.
func TestDHPushSendsNothingWhileEveryPSAKeyIsSpent(t *testing.T) {
	s, importer, _, events, prepared := newQuotaTestScheduler(t, dh.PSAImportResult{Resolution: dh.PSAImportStatusMatched, DHInventoryID: 1, DHCardID: 1}, false)
	for range 3 {
		s.push(context.Background())
	}
	if importer.Calls != 0 || *prepared != 0 {
		t.Fatalf("psa_import calls = %d, attempts = %d; want 0, 0", importer.Calls, *prepared)
	}
	if len(events.Events) != 1 || !strings.Contains(events.Events[0].Notes, "until UTC rollover") {
		t.Fatalf("events = %+v, want one skip naming UTC rollover", events.Events)
	}
}

// DH looks the cert up on PSA before rejecting a card it cannot import, so a
// partner_card_error repeated every cycle spends quota forever. The coordinated
// push stops after the same threshold the legacy path uses and dismisses it.
func TestDHPushDismissesRepeatedPartnerCardError(t *testing.T) {
	reject := dh.PSAImportResult{Resolution: dh.PSAImportStatusPartnerCardError, Error: "Your overrides for set_name do not match the card we found for this cert"}
	s, importer, status, events, _ := newQuotaTestScheduler(t, reject, true)
	for range partnerCardErrorDismissThreshold {
		s.push(context.Background())
	}
	if importer.Calls != partnerCardErrorDismissThreshold {
		t.Fatalf("psa_import calls = %d, want %d", importer.Calls, partnerCardErrorDismissThreshold)
	}
	if len(status.Calls) != 1 || status.Calls[0].Status != inventory.DHPushStatusDismissed {
		t.Fatalf("status calls = %+v, want one dismissal", status.Calls)
	}
	first, last := events.Events[0].Notes, events.Events[len(events.Events)-1].Notes
	if !strings.Contains(first, "partner_card_error") || !strings.Contains(first, "attempt 1 of 5") || !strings.Contains(last, "auto-dismissed after 5 attempts") {
		t.Fatalf("event notes first %q last %q", first, last)
	}
}

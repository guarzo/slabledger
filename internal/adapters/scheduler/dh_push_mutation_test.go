package scheduler

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
	"github.com/guarzo/slabledger/internal/domain/dhevents"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

func TestDHPushMissingRequiredCoordination(t *testing.T) {
	importer := &mocks.DHPSAImportClientMock{}
	s := NewDHPushScheduler(nil, &mocks.MockDHPushStatusUpdater{}, importer, &mocks.MockDHFieldsUpdater{}, &mocks.DHCardIDSaverMock{}, mocks.NewMockLogger(), DHPushConfig{}, WithDHPushMutationCoordinator(nil, nil, nil, nil))
	s.processPurchase(context.Background(), inventory.Purchase{ID: "p1", CertNumber: "cert", BuyCostCents: 1000, DHPushStatus: "pending"}, inventory.DefaultDHPushConfig())
	if importer.Calls != 0 {
		t.Fatalf("unsafe PSA import calls=%d", importer.Calls)
	}
}

// A received card fenced by an open attempt must either reach psa_import (a
// stale auto-list intake) or leave a logged reason and one skipped event.
func TestDHPushCoordinatedSkipsAreVisible(t *testing.T) {
	received := "2026-12-13 03:42:00Z"
	tests := []struct {
		name        string
		attempt     *inventory.DHMutationAttempt
		receivedAt  *string
		assertErr   error
		wantResult  processResult
		wantImports int
		wantReason  string
		// recordFailsOnce fails the first event write; the next cycle retries it.
		recordFailsOnce bool
		wantEvents      int
	}{
		{
			name:        "stale auto-list intake is superseded by psa_import",
			attempt:     &inventory.DHMutationAttempt{ID: "a1", CapturedPurchaseID: "p1", CertNumber: "181583132", Grader: "PSA", Kind: "list", Phase: "intake_patch_sync", StartedAt: time.Now().Add(-10 * time.Minute)},
			receivedAt:  &received,
			assertErr:   inventory.NewReturnConflict("preceding_dh_mutation_uncertain", "preceding DH attempt a1 (list/intake_patch_sync) is unresolved"),
			wantResult:  processMatchedComplete,
			wantImports: 1,
		},
		{
			name:       "recent auto-list intake stays fenced with a reason",
			attempt:    &inventory.DHMutationAttempt{ID: "a1", CapturedPurchaseID: "p1", CertNumber: "181583132", Grader: "PSA", Kind: "list", Phase: "intake_patch_sync", StartedAt: time.Now()},
			receivedAt: &received,
			assertErr:  inventory.NewReturnConflict("preceding_dh_mutation_uncertain", "preceding DH attempt a1 (list/intake_patch_sync) is unresolved"),
			wantResult: processSkipped,
			wantReason: "preceding_dh_mutation_uncertain",
			wantEvents: 1,
		},
		{
			name:       "unreceived card waits with a reason",
			wantResult: processSkipped,
			wantReason: "awaiting receipt",
			wantEvents: 1,
		},
		{
			name:            "failed event write is retried next cycle",
			wantResult:      processSkipped,
			wantReason:      "awaiting receipt",
			recordFailsOnce: true,
			wantEvents:      2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			p := inventory.Purchase{ID: "p1", CampaignID: "c1", CertNumber: "181583132", Grader: "PSA", CardName: "Gengar", SetName: "Set", CardNumber: "50", BuyCostCents: 1000, DHPushStatus: inventory.DHPushStatusPending, ReceivedAt: tt.receivedAt}
			// Production abandons the superseded attempt at preparation, so
			// the guard stops rejecting once a new attempt is prepared.
			prepared := false
			scope := &mocks.PurchaseMutationScopeMock{WithPurchaseMutationFn: func(c context.Context, _ string, fn func(context.Context) error) error { return fn(c) }}
			guards := &mocks.DHMutationGuardsMock{
				AssertMutationAllowedFn: func(context.Context, string) error {
					if prepared {
						return nil
					}
					return tt.assertErr
				},
				GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
					cp := p
					return &inventory.ConfirmedReturnState{Purchase: &cp, PrecedingAttempt: tt.attempt}, nil
				},
			}
			repo := &mocks.ConfirmedReturnRepositoryMock{PrepareDHMutationFn: func(_ context.Context, id string, r inventory.DHMutationRequest) (*inventory.DHMutationAttempt, error) {
				prepared = true
				return &inventory.DHMutationAttempt{ID: "a2", CapturedPurchaseID: id, Kind: r.Kind, Phase: r.Phase, PayloadIdentity: r.PayloadIdentity}, nil
			}}
			importer := &mocks.DHPSAImportClientMock{PSAImportFn: func(_ context.Context, items []dh.PSAImportItem) (*dh.PSAImportResponse, error) {
				return &dh.PSAImportResponse{Success: true, Results: []dh.PSAImportResult{{CertNumber: items[0].CertNumber, Resolution: dh.PSAImportStatusAlreadyListed, DHInventoryID: 77, DHCardID: 54851}}}, nil
			}}
			reader := &mocks.PurchaseRepositoryMock{GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { cp := p; return &cp, nil }}
			events := &mocks.MockEventRecorder{}
			if tt.recordFailsOnce {
				events.RecordFn = func(context.Context, dhevents.Event) error {
					if len(events.Events) == 1 {
						return errors.New("event store down")
					}
					return nil
				}
			}
			s := NewDHPushScheduler(nil, &mocks.MockDHPushStatusUpdater{}, importer, &mocks.MockDHFieldsUpdater{}, &mocks.DHCardIDSaverMock{}, mocks.NewMockLogger(), DHPushConfig{},
				WithDHPushMutationCoordinator(inventory.NewDHMutationCoordinator(scope, repo), scope, guards, reader),
				WithDHPushConfigLoader(&mocks.InMemoryCampaignStore{}),
				WithDHPushEventRecorder(events))

			for range 2 {
				prepared = false
				if got := s.processPurchase(ctx, p, inventory.DefaultDHPushConfig()); got != tt.wantResult {
					t.Fatalf("result = %v, want %v", got, tt.wantResult)
				}
			}
			if importer.Calls != tt.wantImports*2 {
				t.Fatalf("psa_import calls = %d, want %d", importer.Calls, tt.wantImports*2)
			}
			if tt.wantReason == "" {
				if len(events.Events) != 0 {
					t.Fatalf("unexpected events: %+v", events.Events)
				}
				return
			}
			// Two cycles with the same reason record one event, not one per
			// cycle, unless the first write failed.
			if len(events.Events) != tt.wantEvents {
				t.Fatalf("events = %d, want %d: %+v", len(events.Events), tt.wantEvents, events.Events)
			}
			e := events.Events[0]
			if e.Type != dhevents.TypeSkipped || e.Source != dhevents.SourceDHPush || e.CertNumber != p.CertNumber || !strings.Contains(e.Notes, tt.wantReason) {
				t.Fatalf("event = %+v, want skipped dh_push event with reason %q", e, tt.wantReason)
			}
		})
	}
}

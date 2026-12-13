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

// DH sends "Daily PSA API limit reached" without the rate_limited flag. The
// coordinated push must rotate to the next PSA key and retry the cert inside
// one attempt, and once every key is spent stop importing for that cycle.
func TestDHPushCoordinatedRotatesPSAKeys(t *testing.T) {
	limit := dh.PSAImportResult{Resolution: dh.PSAImportStatusPSAError, Error: "Daily PSA API limit reached"}
	tests := []struct {
		name string
		// limited is how many leading psa_import calls hit the PSA limit.
		limited      int
		keysLeft     int
		wantMatched  int
		wantImports  int
		wantRotates  int
		wantReceipts []string
		wantReasons  []string
	}{
		{
			name:         "rotates past limited keys and matches both cards",
			limited:      2,
			keysLeft:     8,
			wantMatched:  2,
			wantImports:  4, // card 1: limit, limit, ok; card 2: ok
			wantRotates:  2,
			wantReceipts: []string{"psa-import:matched:77", "psa-import:matched:77"},
		},
		{
			name:         "all keys spent stops imports for the rest of the cycle",
			limited:      100,
			keysLeft:     2,
			wantImports:  3, // card 1 tries all three keys; card 2 is never sent
			wantRotates:  3,
			wantReceipts: []string{"psa-import:rate_limit_exhausted"},
			wantReasons:  []string{"rate_limit_exhausted: Daily PSA API limit reached", "rate_limit_exhausted: every PSA key hit its limit"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			received := "2026-12-13 03:42:00Z"
			cards := map[string]inventory.Purchase{}
			for _, id := range []string{"p1", "p2"} {
				cards[id] = inventory.Purchase{ID: id, CampaignID: "c1", CertNumber: "cert-" + id, Grader: "PSA", CardName: "Gengar", SetName: "Set", CardNumber: "50", BuyCostCents: 1000, DHPushStatus: inventory.DHPushStatusPending, ReceivedAt: &received}
			}
			scope := &mocks.PurchaseMutationScopeMock{WithPurchaseMutationFn: func(c context.Context, _ string, fn func(context.Context) error) error { return fn(c) }}
			guards := &mocks.DHMutationGuardsMock{GetReturnStateFn: func(_ context.Context, id string) (*inventory.ConfirmedReturnState, error) {
				cp := cards[id]
				return &inventory.ConfirmedReturnState{Purchase: &cp}, nil
			}}
			prepared := 0
			var receipts []string
			repo := &mocks.ConfirmedReturnRepositoryMock{
				PrepareDHMutationFn: func(_ context.Context, id string, r inventory.DHMutationRequest) (*inventory.DHMutationAttempt, error) {
					prepared++
					return &inventory.DHMutationAttempt{ID: id + "-attempt", CapturedPurchaseID: id, Kind: r.Kind, Phase: r.Phase, PayloadIdentity: r.PayloadIdentity}, nil
				},
				SettleDHMutationFn: func(_ context.Context, _ string, _ *inventory.DHMutationAttempt, r inventory.DHMutationSettlement) error {
					receipts = append(receipts, r.Receipt)
					return nil
				},
			}
			importer := &mocks.DHPSAImportRotatorMock{KeysLeft: tt.keysLeft}
			importer.PSAImportFn = func(_ context.Context, items []dh.PSAImportItem) (*dh.PSAImportResponse, error) {
				if importer.Calls <= tt.limited {
					r := limit
					r.CertNumber = items[0].CertNumber
					return &dh.PSAImportResponse{Success: true, Results: []dh.PSAImportResult{r}}, nil
				}
				return &dh.PSAImportResponse{Success: true, Results: []dh.PSAImportResult{{CertNumber: items[0].CertNumber, Resolution: dh.PSAImportStatusMatched, DHInventoryID: 77, DHCardID: 54851}}}, nil
			}
			reader := &mocks.PurchaseRepositoryMock{
				GetPurchaseFn: func(_ context.Context, id string) (*inventory.Purchase, error) { cp := cards[id]; return &cp, nil },
				GetPurchasesByDHPushStatusFn: func(context.Context, string, int) ([]inventory.Purchase, error) {
					return []inventory.Purchase{cards["p1"], cards["p2"]}, nil
				},
			}
			events := &mocks.MockEventRecorder{}
			s := NewDHPushScheduler(reader, &mocks.MockDHPushStatusUpdater{}, importer, &mocks.MockDHFieldsUpdater{}, &mocks.DHCardIDSaverMock{}, mocks.NewMockLogger(), DHPushConfig{},
				WithDHPushMutationCoordinator(inventory.NewDHMutationCoordinator(scope, repo), scope, guards, reader),
				WithDHPushConfigLoader(&mocks.InMemoryCampaignStore{}),
				WithDHPushEventRecorder(events))

			s.push(ctx)

			if importer.Calls != tt.wantImports || importer.RotateCalls != tt.wantRotates {
				t.Fatalf("psa_import calls = %d, rotations = %d; want %d, %d", importer.Calls, importer.RotateCalls, tt.wantImports, tt.wantRotates)
			}
			// One attempt per card that reached DH, each settled once: a key
			// retry never leaves an open attempt behind.
			if prepared != len(tt.wantReceipts) || strings.Join(receipts, ",") != strings.Join(tt.wantReceipts, ",") {
				t.Fatalf("prepared = %d, receipts = %v; want %v", prepared, receipts, tt.wantReceipts)
			}
			if len(events.Events) != len(tt.wantReasons) {
				t.Fatalf("events = %+v, want reasons %v", events.Events, tt.wantReasons)
			}
			for i, want := range tt.wantReasons {
				if !strings.Contains(events.Events[i].Notes, want) {
					t.Fatalf("event %d notes = %q, want %q", i, events.Events[i].Notes, want)
				}
			}

			// The next cycle resets rotation and sends imports again.
			before := importer.Calls
			s.push(ctx)
			if importer.ResetCalls != 2 || importer.Calls == before {
				t.Fatalf("next cycle: resets = %d, new imports = %d; want 2 resets and new imports", importer.ResetCalls, importer.Calls-before)
			}
		})
	}
}

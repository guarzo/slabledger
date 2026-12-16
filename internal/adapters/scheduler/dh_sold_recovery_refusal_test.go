package scheduler

import (
	"context"
	"testing"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// With coordination wired, as in production, a sale DH refuses for good is sent
// once and carries its reason; a retryable refusal is sent again next cycle.
func TestDHSoldReconciler_CoordinatedRecoveryStopsAfterTerminalRefusal(t *testing.T) {
	tests := []struct {
		name         string
		dhErr        error
		wantSends    int
		wantConflict string
	}{
		{"already sold", &inventory.DHChannelSaleError{}, 1, "DH already has a sale: item already sold on unknown channel"},
		{"item gone", inventory.ErrDHSaleNotFound, 1, "DH inventory item 9001 no longer exists"},
		{"lock contention", inventory.ErrDHLockContention, 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := mocks.NewInMemoryCampaignStore()
			store.Purchases["p1"] = &inventory.Purchase{ID: "p1", DHInventoryID: 9001, PurchaseDate: "2026-06-01"}
			sale := saleFor("p1")
			store.Sales[sale.ID] = sale

			repo := &mocks.ConfirmedReturnRepositoryMock{
				PrepareDHMutationFn: func(_ context.Context, id string, r inventory.DHMutationRequest) (*inventory.DHMutationAttempt, error) {
					return &inventory.DHMutationAttempt{ID: "a1", CapturedPurchaseID: id, Kind: r.Kind, Phase: r.Phase, Key: r.Key, PayloadIdentity: r.PayloadIdentity}, nil
				},
			}
			scope := &mocks.PurchaseMutationScopeMock{WithPurchaseMutationFn: func(ctx context.Context, _ string, fn func(context.Context) error) error {
				return fn(ctx)
			}}
			recorder := &mocks.DHSaleRecorderMock{
				RecordInventorySaleFn: func(context.Context, inventory.DHSaleRequest) (*inventory.DHSaleResult, error) {
					return nil, tt.dhErr
				},
			}
			s := NewDHSoldReconcilerScheduler(store, store, mocks.NewMockLogger(), DHSoldReconcilerConfig{},
				WithDHSaleHandleRecovery(store, recorder, store, store),
				WithDHSoldMutationCoordinator(inventory.NewDHMutationCoordinator(scope, repo), &mocks.DHMutationGuardsMock{}, store, store))

			s.recoverDHSaleHandles(context.Background())
			s.recoverDHSaleHandles(context.Background())

			if got := len(recorder.RecordedSales()); got != tt.wantSends {
				t.Errorf("sale sent to DH %d times over two cycles, want %d", got, tt.wantSends)
			}
			if got := store.Purchases["p1"].DHSaleConflict; got != tt.wantConflict {
				t.Errorf("DHSaleConflict = %q, want %q", got, tt.wantConflict)
			}
		})
	}
}

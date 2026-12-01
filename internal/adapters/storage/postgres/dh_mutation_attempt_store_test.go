package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
	"github.com/stretchr/testify/require"
)

func TestDHMutationSeparatePreparationDurability(t *testing.T) {
	for _, mode := range []string{"inline sale", "legacy sale"} {
		t.Run(mode, func(t *testing.T) {
			db, store, _, _, id := setupReturnCore(t, "journal-cert", 364577, "")
			ctx := context.Background()
			sales := NewSaleStore(db.DB, mocks.NewMockLogger())
			if mode == "legacy sale" {
				_, err := db.ExecContext(ctx, `INSERT INTO campaign_sales(id,purchase_id,sale_channel,sale_date,created_at,updated_at) VALUES('journal-sale',$1,'local','2026-01-03',now(),now())`, id)
				require.NoError(t, err)
			}
			coordinator := inventory.NewDHMutationCoordinator(store, store)
			prepare := func(c context.Context) (inventory.DHMutationRequest, error) {
				if mode == "inline sale" {
					s, e := sales.GetSaleByPurchaseID(c, id)
					if e != nil {
						e = sales.CreateSale(c, &inventory.Sale{ID: "journal-sale", PurchaseID: id, SaleChannel: inventory.SaleChannelLocal, SaleDate: "2026-01-03", CreatedAt: time.Now(), UpdatedAt: time.Now(), DHIdempotencyKey: "durable-key"})
					}
					if s != nil {
						require.Equal(t, "durable-key", s.DHIdempotencyKey)
					}
					if e != nil {
						return inventory.DHMutationRequest{}, e
					}
				}
				key, err := sales.SetSaleIdempotencyKeyIfAbsent(c, "journal-sale", "durable-key")
				return inventory.DHMutationRequest{Kind: "sale", Phase: "record_sale", Key: key, PayloadIdentity: "sale-journal-sale-v1"}, err
			}
			err := coordinator.Run(ctx, id, prepare, func(c context.Context, a *inventory.DHMutationAttempt) (*inventory.DHMutationSettlement, error) {
				require.Equal(t, "durable-key", a.Key)
				var key string
				require.NoError(t, db.QueryRowContext(ctx, `SELECT dh_idempotency_key FROM campaign_sales WHERE id='journal-sale'`).Scan(&key))
				require.Equal(t, "durable-key", key)
				require.NoError(t, sales.SetSaleDHSaleID(c, "journal-sale", "remote-success", time.Now()))
				return nil, context.DeadlineExceeded
			})
			require.Error(t, err)
			sale, err := sales.GetSaleByPurchaseID(ctx, id)
			require.NoError(t, err)
			require.Equal(t, "durable-key", sale.DHIdempotencyKey)
			require.Empty(t, sale.DHSaleID)
			state, err := store.GetReturnState(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, state.PrecedingAttempt)
			require.Error(t, store.WithPurchaseMutation(ctx, id, func(c context.Context) error { return store.AssertMutationAllowed(c, id) }))
			require.Error(t, coordinator.Run(ctx, id, func(context.Context) (inventory.DHMutationRequest, error) {
				return inventory.DHMutationRequest{Kind: "price", Phase: "patch", PayloadIdentity: "price-2"}, nil
			}, func(context.Context, *inventory.DHMutationAttempt) (*inventory.DHMutationSettlement, error) {
				t.Fatal("incompatible mutation dispatched")
				return nil, nil
			}))
			require.NoError(t, coordinator.Run(ctx, id, prepare, func(c context.Context, a *inventory.DHMutationAttempt) (*inventory.DHMutationSettlement, error) {
				require.Equal(t, state.PrecedingAttempt.ID, a.ID)
				require.NoError(t, sales.SetSaleDHSaleID(c, "journal-sale", "remote-success", time.Now()))
				return &inventory.DHMutationSettlement{Outcome: "succeeded", Receipt: "remote-success"}, nil
			}))
		})
	}
}

func TestExplicitListingRequiresConfirmationBeforeAbandoningStaleAttempt(t *testing.T) {
	db, store, _, _, id := setupReturnCore(t, "stale-list-cert", 364577, "")
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `INSERT INTO dh_mutation_attempts(
		id,purchase_id,captured_purchase_id,dh_inventory_id,cert_number,grader,kind,phase,payload_identity,started_at,listing_retryable
	) VALUES('stale-list', $1,$1,364577,'stale-list-cert','PSA','list','intake_patch_sync','old-list',now()-interval '10 minutes',true)`, id)
	require.NoError(t, err)

	request := inventory.DHMutationRequest{
		Kind: "list", Phase: "intake_patch_sync", PayloadIdentity: "old-list", AllowListingReplay: true,
	}
	err = store.WithPurchaseMutation(ctx, id, func(owned context.Context) error {
		_, prepareErr := store.PrepareDHMutation(owned, id, request)
		return prepareErr
	})
	var conflict *inventory.ReturnConflict
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, "stale_dh_attempt_confirmation_required", conflict.Code)

	request.AbandonStaleListingAttempt = true
	var replacement *inventory.DHMutationAttempt
	err = store.WithPurchaseMutation(ctx, id, func(owned context.Context) error {
		var prepareErr error
		replacement, prepareErr = store.PrepareDHMutation(owned, id, request)
		return prepareErr
	})
	require.NoError(t, err)
	require.NotNil(t, replacement)
	require.NotEqual(t, "stale-list", replacement.ID)

	var outcome, receipt string
	var settled bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT outcome,receipt,settled_at IS NOT NULL FROM dh_mutation_attempts WHERE id='stale-list'`).Scan(&outcome, &receipt, &settled))
	require.Equal(t, "abandoned", outcome)
	require.True(t, settled)
	require.Contains(t, receipt, "abandoned by user")
}

func TestExplicitListingAbandonsStaleAttemptFromReplacedPurchase(t *testing.T) {
	db, store, _, _, id := setupReturnCore(t, "replacement-cert", 364577, "")
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `INSERT INTO dh_mutation_attempts(
		id,purchase_id,captured_purchase_id,dh_inventory_id,cert_number,grader,kind,phase,payload_identity,started_at
	) VALUES('replacement-stale', $1,'deleted-purchase',364577,'replacement-cert','PSA','list','intake_patch_sync','old-list',now()-interval '10 minutes')`, id)
	require.NoError(t, err)

	var replacement *inventory.DHMutationAttempt
	err = store.WithPurchaseMutation(ctx, id, func(owned context.Context) error {
		var prepareErr error
		replacement, prepareErr = store.PrepareDHMutation(owned, id, inventory.DHMutationRequest{
			Kind: "list", Phase: "intake_patch_sync", PayloadIdentity: "old-list",
			AllowListingReplay: true, AbandonStaleListingAttempt: true,
		})
		return prepareErr
	})
	require.NoError(t, err)
	require.NotNil(t, replacement)

	var outcome string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT outcome FROM dh_mutation_attempts WHERE id='replacement-stale'`).Scan(&outcome))
	require.Equal(t, "abandoned", outcome)
}

func TestExplicitListingFreshAttemptStillBlocks(t *testing.T) {
	db, store, _, _, id := setupReturnCore(t, "fresh-list-cert", 364577, "")
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `INSERT INTO dh_mutation_attempts(
		id,purchase_id,captured_purchase_id,dh_inventory_id,cert_number,grader,kind,phase,payload_identity,started_at,listing_retryable
	) VALUES('fresh-list', $1,$1,364577,'fresh-list-cert','PSA','list','intake_patch_sync','fresh-list',clock_timestamp(),true)`, id)
	require.NoError(t, err)

	err = store.WithPurchaseMutation(ctx, id, func(owned context.Context) error {
		_, prepareErr := store.PrepareDHMutation(owned, id, inventory.DHMutationRequest{
			Kind: "list", Phase: "intake_patch_sync", PayloadIdentity: "fresh-list",
			AllowListingReplay: true, AbandonStaleListingAttempt: true,
		})
		return prepareErr
	})
	var conflict *inventory.ReturnConflict
	require.ErrorAs(t, err, &conflict)
	require.Equal(t, "dh_mutation_in_flight", conflict.Code)
}

func TestDHMutationUnkeyedAndDefinitiveRejection(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		blocked bool
	}{
		{"transport uncertain", context.DeadlineExceeded, true},
		{"unknown 422", errors.New("422 unknown provider guard"), true},
		{"unknown 503", errors.New("503 provider outcome unknown"), true},
		{"verified error retains prior uncertainty", &inventory.DHNonMutationError{Code: "inventory_sold", Message: "sold guard", Uncertain: true}, true},
		{"cancellation plus later rejection", errors.Join(context.Canceled, inventory.NewDHNonMutationError("inventory_sold", "sold guard", nil)), true},
		{"source verified sold guard", inventory.NewDHNonMutationError("inventory_sold", "Cannot update item with status 'sold'", nil), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, store, svc, _, id := setupReturnCore(t, "uncertain-cert", 364577, "")
			ctx := context.Background()
			coordinator := inventory.NewDHMutationCoordinator(store, store)
			prepare := func(context.Context) (inventory.DHMutationRequest, error) {
				return inventory.DHMutationRequest{Kind: "listing", Phase: "patch_and_sync", PayloadIdentity: "exact-list-payload"}, nil
			}
			require.Error(t, coordinator.Run(ctx, id, prepare, func(context.Context, *inventory.DHMutationAttempt) (*inventory.DHMutationSettlement, error) {
				return nil, tt.err
			}))
			state, err := store.GetReturnState(ctx, id)
			require.NoError(t, err)
			if tt.blocked {
				require.NotNil(t, state.PrecedingAttempt)
				require.Error(t, coordinator.Run(ctx, id, prepare, func(context.Context, *inventory.DHMutationAttempt) (*inventory.DHMutationSettlement, error) {
					t.Fatal("unkeyed replay")
					return nil, nil
				}))
				_, err = svc.ConfirmReturn(ctx, id, inventory.ConfirmReturnRequest{ReturnConfirmed: true})
				require.ErrorIs(t, err, inventory.ErrReturnConflict)
			} else {
				require.Nil(t, state.PrecedingAttempt)
				require.NoError(t, store.WithPurchaseMutation(ctx, id, func(c context.Context) error { return store.AssertMutationAllowed(c, id) }))
			}
		})
	}
}

func TestDHMutationObservationWatermarks(t *testing.T) {
	db, store, _, _, id := setupReturnCore(t, "observe-cert", 364577, "")
	ctx := context.Background()
	fetched, err := store.ObservationTime(ctx)
	require.NoError(t, err)
	coord := inventory.NewDHMutationCoordinator(store, store)
	require.NoError(t, coord.Run(ctx, id, func(context.Context) (inventory.DHMutationRequest, error) {
		return inventory.DHMutationRequest{Kind: "price", Phase: "patch", PayloadIdentity: "exact-price-20000"}, nil
	}, func(c context.Context, _ *inventory.DHMutationAttempt) (*inventory.DHMutationSettlement, error) {
		_, e := executor(c, db.DB).ExecContext(c, `UPDATE campaign_purchases SET dh_status='listed',dh_listing_price_cents=20000 WHERE id=$1`, id)
		return &inventory.DHMutationSettlement{Outcome: "succeeded", Receipt: "verified-response"}, e
	}))
	applied, err := store.ApplyDHObservation(ctx, id, 364577, fetched, func(context.Context) error { t.Fatal("old observation applied"); return nil })
	require.NoError(t, err)
	require.False(t, applied)
	fresh, err := store.ObservationTime(ctx)
	require.NoError(t, err)
	applied, err = store.ApplyDHObservation(ctx, id, 364577, fresh, func(c context.Context) error {
		return NewPurchaseStore(db.DB, mocks.NewMockLogger()).UpdatePurchaseDHStatus(c, id, "listed")
	})
	require.NoError(t, err)
	require.True(t, applied)
}

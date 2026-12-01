package postgres

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
	"github.com/stretchr/testify/require"
)

func TestEpisodeCaptureRejectsHistoryFromDeletedPurchase(t *testing.T) {
	episode := &inventory.ConfirmedReturnEpisode{
		CapturedPurchaseID: "old-purchase", DHInventoryID: 467301, CertNumber: "162266257", Grader: "PSA",
	}
	require.False(t, episodeCaptureMatches(episode, "current-purchase"))
}

func setupReturnCore(t *testing.T, cert string, target int, order string) (*DB, *ConfirmedReturnStore, *inventory.ConfirmedReturnService, *mocks.DHReturnerMock, string) {
	t.Helper()
	db := setupTestDB(t)
	ctx := context.Background()
	// Retained history is intentionally outside campaign cascades.
	_, err := db.ExecContext(ctx, `TRUNCATE confirmed_dh_returns,dh_mutation_attempts,dh_target_watermarks; INSERT INTO campaigns(id,name,phase,created_at,updated_at) VALUES('return-c','Returns','pending',now(),now())`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO campaign_purchases(id,campaign_id,card_name,cert_number,grader,dh_inventory_id,dh_status,dh_push_status,dh_push_attempts,dh_listing_price_cents,dh_channels_json,reviewed_price_cents,received_at,purchase_date,created_at,updated_at) VALUES('return-p','return-c','Card',$1,'PSA',$2,'in_stock','pending',4,999,'["ebay"]',25000,now(),'2026-01-01',now(),now())`, cert, target)
	require.NoError(t, err)
	if order != "" {
		_, err = db.ExecContext(ctx, `INSERT INTO campaign_sales(id,purchase_id,sale_channel,sale_price_cents,sale_date,order_id,created_at,updated_at) VALUES('old-sale','return-p','ebay',10000,'2026-01-03',$1,now(),now())`, order)
		require.NoError(t, err)
	}
	store := NewConfirmedReturnStore(db.DB)
	fake := &mocks.DHReturnerMock{GetReturnInventoryStatusFn: func(context.Context, int, string) (string, error) { return "sold", nil }}
	n := 0
	svc := inventory.NewConfirmedReturnService(store, store, fake, nil, func() string { n++; return fmt.Sprintf("return-generated-%d", n) })
	return db, store, svc, fake, "return-p"
}

func observedReturnTarget(cert string, id int) *inventory.ReturnTargetIdentity {
	return &inventory.ReturnTargetIdentity{DHInventoryID: id, CertNumber: cert, Grader: "PSA"}
}

func TestConfirmedReturnCoreLifecycle(t *testing.T) {
	tests := []struct {
		name, cert, order string
		target            int
		external          int64
	}{
		{"Charizard already unsold", "160944741", "", 147840, 443},
		{"Spheal already unsold", "162787413", "", 364577, 848},
		{"captured imported sale", "ext-local", "ext-848", 364577, 848},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, store, svc, fake, id := setupReturnCore(t, tt.cert, tt.target, tt.order)
			ctx := context.Background()
			calls := 0
			key := ""
			req := inventory.ConfirmReturnRequest{ReturnConfirmed: true, ExpectedTarget: observedReturnTarget(tt.cert, tt.target)}
			if tt.order != "" {
				sale := "old-sale"
				req.ExpectedSaleID = &sale
			}
			fake.ReturnInventoryToStockFn = func(c context.Context, target int, k string) (*inventory.DHReturnResult, error) {
				calls++
				require.Equal(t, tt.target, target)
				var persisted string
				require.NoError(t, db.QueryRowContext(ctx, `SELECT idempotency_key FROM confirmed_dh_returns WHERE captured_purchase_id=$1`, id).Scan(&persisted))
				require.Equal(t, k, persisted)
				if key == "" {
					key = k
				} else {
					require.Equal(t, key, k)
				}
				if calls == 1 && tt.external == 443 {
					return nil, &inventory.DHReturnError{Code: "sale_attribution_missing", Message: "missing link", Status: 409}
				}
				return &inventory.DHReturnResult{DHInventoryID: target, ItemStatus: "in_stock", ExternalSaleID: tt.external, Restored: calls == 1}, nil
			}
			state, err := svc.ConfirmReturn(ctx, id, req)
			if tt.external == 443 {
				require.Error(t, err)
				require.Equal(t, "sale_attribution_missing", state.Operation.LastError.Code)
				req.OperationID = state.Operation.ID
				state, err = svc.ConfirmReturn(ctx, id, req)
			}
			require.NoError(t, err)
			require.Equal(t, "completed", state.Operation.State)
			require.Equal(t, fmt.Sprintf("ext-%d", tt.external), state.Operation.ReturnedOrderID)
			require.True(t, state.AwaitingListing)
			require.Nil(t, state.Sale)
			p, err := NewPurchaseStore(db.DB, mocks.NewMockLogger()).GetPurchase(ctx, id)
			require.NoError(t, err)
			require.Equal(t, tt.target, p.DHInventoryID)
			require.Equal(t, "in_stock", p.DHStatus)
			require.Equal(t, "matched", p.DHPushStatus)
			require.Zero(t, p.DHPushAttempts)
			require.Zero(t, p.DHListingPriceCents)
			require.Equal(t, "[]", p.DHChannelsJSON)
			require.Equal(t, 25000, p.ReviewedPriceCents)
			require.Empty(t, p.DHUnlistedDetectedAt)
			require.ErrorIs(t, store.WithPurchaseMutation(ctx, id, func(c context.Context) error { return store.AssertMutationAllowed(c, id) }), inventory.ErrReturnConflict)
			before := calls
			require.NoError(t, store.WithPurchaseMutation(ctx, id, func(c context.Context) error { return store.AuthorizeReturnedListing(c, id, state.Operation.ID) }))
			_, err = db.ExecContext(ctx, `UPDATE campaign_purchases SET dh_status='listed' WHERE id=$1`, id)
			require.NoError(t, err)
			replay, err := svc.ConfirmReturn(ctx, id, req)
			require.NoError(t, err)
			require.Equal(t, before, calls)
			require.Equal(t, "listed", replay.Purchase.DHStatus)
			require.False(t, replay.AwaitingListing)
			require.NoError(t, NewPurchaseStore(db.DB, mocks.NewMockLogger()).DeletePurchase(ctx, id))
			var live *string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT purchase_id FROM confirmed_dh_returns WHERE id=$1`, state.Operation.ID).Scan(&live))
			require.Nil(t, live)
			_, err = db.ExecContext(ctx, `INSERT INTO campaign_purchases(id,campaign_id,card_name,cert_number,grader,dh_inventory_id,received_at,purchase_date,created_at,updated_at) VALUES('recreated','return-c','Card',$1,'PSA',$2,now(),'2026-01-01',now(),now())`, tt.cert, tt.target)
			require.NoError(t, err)
			sale := &inventory.Sale{ID: "returned-sale", PurchaseID: "recreated", OrderID: fmt.Sprintf("ext-%d", tt.external), SaleChannel: inventory.SaleChannelEbay, SaleDate: "2026-01-03", CreatedAt: time.Now(), UpdatedAt: time.Now()}
			require.ErrorIs(t, NewSaleStore(db.DB, mocks.NewMockLogger()).CreateSale(ctx, sale), inventory.ErrReturnConflict)
			sale.ID = "new-sale"
			sale.OrderID = "ext-99999"
			require.NoError(t, NewSaleStore(db.DB, mocks.NewMockLogger()).CreateSale(ctx, sale))
		})
	}
}

func TestConfirmedReturnListingRepushesAfterDefinitiveAttributionRejection(t *testing.T) {
	for _, tc := range []struct {
		name           string
		capturedSaleID any
	}{{"null historical sale", nil}, {"old historical sale", "old-sale"}} {
		t.Run(tc.name, func(t *testing.T) {
			const cert = "162266257"
			const target = 467301
			db, store, svc, fake, id := setupReturnCore(t, cert, target, "")
			ctx := context.Background()
			_, err := db.ExecContext(ctx, `INSERT INTO confirmed_dh_returns(id,idempotency_key,captured_purchase_id,dh_inventory_id,cert_number,grader,captured_sale_id,state,completed_at,listing_authorized_at,returned_order_id) VALUES('older-return','older-key','old-purchase',$1,$2,'PSA',$3,'completed',now(),now(),'ext-1101')`, target, cert, tc.capturedSaleID)
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `INSERT INTO dh_mutation_attempts(id,purchase_id,captured_purchase_id,dh_inventory_id,cert_number,grader,kind,phase,payload_identity,started_at,listing_retryable) VALUES('stale-list',$1,$1,$2,$3,'PSA','list','intake_patch_sync','old-list',now()-interval '10 minutes',true)`, id, target, cert)
			require.NoError(t, err)
			ctx = inventory.WithStaleDHListingAttemptConfirmation(ctx)
			fake.ReturnInventoryToStockFn = func(context.Context, int, string) (*inventory.DHReturnResult, error) {
				return nil, &inventory.DHReturnError{Code: "sale_attribution_missing", Message: "sold item has no active sale", Status: 409}
			}

			state, err := svc.ConfirmReturn(ctx, id, inventory.ConfirmReturnRequest{
				ReturnConfirmed: true, ExpectedTarget: observedReturnTarget(cert, target), RepushIfReturnRejected: true,
			})

			require.NoError(t, err)
			require.NotNil(t, state.Operation)
			require.Equal(t, "completed", state.Operation.State)
			require.Equal(t, "repushed_for_listing", state.Outcome)
			p, err := NewPurchaseStore(db.DB, mocks.NewMockLogger()).GetPurchase(ctx, id)
			require.NoError(t, err)
			require.Zero(t, p.DHInventoryID)
			require.Equal(t, inventory.DHPushStatusPending, p.DHPushStatus)
			require.Empty(t, p.DHStatus)
			var open int
			require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FROM dh_mutation_attempts WHERE captured_purchase_id=$1 AND outcome='open'`, id).Scan(&open))
			require.Zero(t, open)
			var abandoned string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT outcome FROM dh_mutation_attempts WHERE id='stale-list'`).Scan(&abandoned))
			require.Equal(t, "abandoned", abandoned)
			fresh, err := store.GetReturnState(ctx, id)
			require.NoError(t, err)
			require.Equal(t, state.Operation.ID, fresh.Operation.ID)
			require.NoError(t, store.WithPurchaseMutation(ctx, id, func(c context.Context) error { return store.AssertMutationAllowed(c, id) }))
		})
	}
}

func TestConfirmedReturnConflictsAndUncertainty(t *testing.T) {
	tests := []struct {
		name, status string
		target       int
		external     int64
		failure      error
	}{
		{"listed replay", "listed", 364577, 848, nil}, {"sold replay", "sold", 364577, 848, nil}, {"unknown replay", "unknown", 364577, 848, nil}, {"wrong target", "in_stock", 3, 848, nil}, {"wrong order", "in_stock", 364577, 9, nil}, {"timeout", "", 0, 0, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, store, svc, fake, id := setupReturnCore(t, "conflict-cert", 364577, "ext-848")
			sale := "old-sale"
			req := inventory.ConfirmReturnRequest{ReturnConfirmed: true, ExpectedSaleID: &sale, ExpectedTarget: observedReturnTarget("conflict-cert", 364577)}
			fake.ReturnInventoryToStockFn = func(context.Context, int, string) (*inventory.DHReturnResult, error) {
				return &inventory.DHReturnResult{DHInventoryID: tt.target, ItemStatus: tt.status, ExternalSaleID: tt.external}, tt.failure
			}
			state, err := svc.ConfirmReturn(context.Background(), id, req)
			require.Error(t, err)
			require.NotNil(t, state.Operation)
			require.NotEqual(t, "completed", state.Operation.State)
			require.ErrorIs(t, NewSaleStore(db.DB, mocks.NewMockLogger()).DeleteSaleByPurchaseID(context.Background(), id), inventory.ErrReturnConflict)
			require.ErrorIs(t, NewPurchaseStore(db.DB, mocks.NewMockLogger()).DeletePurchase(context.Background(), id), inventory.ErrReturnConflict)
			require.ErrorIs(t, NewCampaignStore(db.DB, mocks.NewMockLogger()).DeleteCampaign(context.Background(), "return-c"), inventory.ErrReturnConflict)
			p, e := NewPurchaseStore(db.DB, mocks.NewMockLogger()).GetPurchase(context.Background(), id)
			require.NoError(t, e)
			require.Equal(t, 364577, p.DHInventoryID)
			require.Error(t, store.WithPurchaseMutation(context.Background(), id, func(c context.Context) error { return store.AssertMutationAllowed(c, id) }))
		})
	}
}

func TestConfirmedReturnCompletionRollbackSameKey(t *testing.T) {
	db, store, svc, fake, id := setupReturnCore(t, "rollback-cert", 364577, "ext-848")
	ctx := context.Background()
	key := ""
	// A real DB-side completion failure, not an interface mock swallowing writes.
	_, err := db.ExecContext(ctx, `CREATE FUNCTION fail_return_completion() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.state='completed' THEN RAISE EXCEPTION 'completion unavailable'; END IF; RETURN NEW; END $$; CREATE TRIGGER fail_completion BEFORE UPDATE ON confirmed_dh_returns FOR EACH ROW EXECUTE FUNCTION fail_return_completion()`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DROP TRIGGER IF EXISTS fail_completion ON confirmed_dh_returns; DROP FUNCTION IF EXISTS fail_return_completion()`)
	})
	fake.ReturnInventoryToStockFn = func(_ context.Context, _ int, stringKey string) (*inventory.DHReturnResult, error) {
		if key == "" {
			key = stringKey
		} else {
			require.Equal(t, key, stringKey)
		}
		return &inventory.DHReturnResult{DHInventoryID: 364577, ItemStatus: "in_stock", ExternalSaleID: 848}, nil
	}
	sale := "old-sale"
	req := inventory.ConfirmReturnRequest{ReturnConfirmed: true, ExpectedSaleID: &sale, ExpectedTarget: observedReturnTarget("rollback-cert", 364577)}
	state, err := svc.ConfirmReturn(ctx, id, req)
	require.Error(t, err)
	require.Equal(t, "pending", state.Operation.State)
	require.NotNil(t, state.Operation.ObservedReceipt)
	require.Equal(t, "completion", state.Operation.LastError.Phase)
	require.NotNil(t, state.PrecedingAttempt)
	_, err = db.ExecContext(ctx, `DROP TRIGGER fail_completion ON confirmed_dh_returns; DROP FUNCTION fail_return_completion()`)
	require.NoError(t, err)
	req.OperationID = state.Operation.ID
	state, err = svc.ConfirmReturn(ctx, id, req)
	require.NoError(t, err)
	require.Equal(t, "completed", state.Operation.State)
	require.NoError(t, store.WithPurchaseMutation(ctx, id, func(c context.Context) error { return store.AuthorizeReturnedListing(c, id, state.Operation.ID) }))
	// Lost response and duplicate requests are historical no-ops even after a new sale.
	_, err = db.ExecContext(ctx, `INSERT INTO campaign_sales(id,purchase_id,sale_channel,sale_date,order_id,created_at,updated_at) VALUES('new-current', $1,'ebay','2026-01-04','ext-999',now(),now())`, id)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE campaign_purchases SET dh_status='sold' WHERE id=$1`, id)
	require.NoError(t, err)
	state, err = svc.ConfirmReturn(ctx, id, req)
	require.NoError(t, err)
	require.Equal(t, "new-current", state.Sale.ID)
	require.Equal(t, "sold", state.Purchase.DHStatus)
	bad := "not-current"
	_, err = svc.ConfirmReturn(ctx, id, inventory.ConfirmReturnRequest{ReturnConfirmed: true, ExpectedSaleID: &bad})
	require.ErrorIs(t, err, inventory.ErrReturnConflict)
	fake.ReturnInventoryToStockFn = func(context.Context, int, string) (*inventory.DHReturnResult, error) {
		return &inventory.DHReturnResult{DHInventoryID: 364577, ItemStatus: "in_stock", ExternalSaleID: 999}, nil
	}
	next := "new-current"
	state, err = svc.ConfirmReturn(ctx, id, inventory.ConfirmReturnRequest{ReturnConfirmed: true, ExpectedSaleID: &next, ExpectedTarget: observedReturnTarget("rollback-cert", 364577)})
	require.NoError(t, err)
	require.Equal(t, "ext-999", state.Operation.ReturnedOrderID)
	require.False(t, errors.Is(err, inventory.ErrReturnConflict))
}

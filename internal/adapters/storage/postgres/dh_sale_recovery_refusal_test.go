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

// TestRecoverCoordinatedDHSaleRefusals covers the recovery pass's refusal
// handling: only the two answers that say DH will never record this sale may
// flag the purchase, and flagging must settle the attempt so the open attempt
// cannot fence the flag write afterwards. Everything else propagates with the
// attempt left open and the sale still enrolled in ListSalesNeedingDHRecord.
func TestRecoverCoordinatedDHSaleRefusals(t *testing.T) {
	soldAt := time.Date(2026, 1, 4, 13, 40, 24, 0, time.UTC)
	ebay := "ebay"
	tests := []struct {
		name    string
		dhErr   error
		flagged bool
		want    string
	}{
		{
			name:    "sold on ebay",
			dhErr:   &inventory.DHChannelSaleError{SoldAt: &soldAt, Channel: &ebay},
			flagged: true,
			want:    "DH already has a sale: item already sold on ebay at 2026-01-04T13:40:24Z",
		},
		{
			name:    "sold with no channel detail",
			dhErr:   &inventory.DHChannelSaleError{SoldAt: &soldAt},
			flagged: true,
			want:    "DH already has a sale: item already sold on unknown channel at 2026-01-04T13:40:24Z",
		},
		{
			name:    "inventory item not found",
			dhErr:   fmt.Errorf("dh lookup failed: %w", inventory.ErrDHSaleNotFound),
			flagged: true,
			want:    "DH inventory item 42 no longer exists",
		},
		{
			name:  "lock contention stays open",
			dhErr: inventory.ErrDHLockContention,
		},
		{
			name:  "transport failure stays open",
			dhErr: errors.New("connection reset"),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, store, _, _, id := setupReturnCore(t, "refusal-cert", 42, "ext-848")
			ctx := context.Background()
			_, err := db.ExecContext(ctx, `UPDATE campaign_sales SET order_id='',dh_idempotency_key='' WHERE id='old-sale'`)
			require.NoError(t, err)
			purchases := NewPurchaseStore(db.DB, mocks.NewMockLogger())
			sales := NewSaleStore(db.DB, mocks.NewMockLogger())
			coord := inventory.NewDHMutationCoordinator(store, store)
			remote := &mocks.DHSaleRecorderMock{RecordInventorySaleFn: func(context.Context, inventory.DHSaleRequest) (*inventory.DHSaleResult, error) {
				return nil, tc.dhErr
			}}

			reason, callErr := inventory.RecoverCoordinatedDHSale(ctx, coord, purchases, sales, remote, purchases, id, "old-sale", func() string { return "stable-mint" })

			needDHRecord, err := sales.ListSalesNeedingDHRecord(ctx, 10)
			require.NoError(t, err)
			state, err := store.GetReturnState(ctx, id)
			require.NoError(t, err)
			p, err := purchases.GetPurchase(ctx, id)
			require.NoError(t, err)
			var price int
			var dhSaleID string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT sale_price_cents,dh_sale_id FROM campaign_sales WHERE id='old-sale'`).Scan(&price, &dhSaleID))

			if tc.flagged {
				require.NoError(t, callErr)
				require.Equal(t, tc.want, reason)
				require.Equal(t, tc.want, p.DHSaleConflict)
				require.Empty(t, needDHRecord)
				require.Nil(t, state.PrecedingAttempt)
			} else {
				require.ErrorIs(t, callErr, tc.dhErr)
				require.Empty(t, reason)
				require.Empty(t, p.DHSaleConflict)
				require.Len(t, needDHRecord, 1)
				require.NotNil(t, state.PrecedingAttempt)
			}
			require.Equal(t, 10000, price)
			require.Empty(t, dhSaleID)
		})
	}
}

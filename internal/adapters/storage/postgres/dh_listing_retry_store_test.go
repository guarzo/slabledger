package postgres

import (
	"context"
	"testing"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/stretchr/testify/require"
)

func TestPrepareDHListingFreshFence(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		explicit, changed, returned bool
	}{
		{"explicit", true, false, false}, {"automatic", false, false, false},
		{"changed payload", true, true, false}, {"return hold", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, s, _, _, id := setupReturnCore(t, "retry-cert", 42, "")
			ctx := context.Background()
			req := inventory.DHMutationRequest{Kind: "list", Phase: "intake_patch_sync", PayloadIdentity: "approved"}
			var a *inventory.DHMutationAttempt
			require.NoError(t, s.WithPurchaseMutation(ctx, id, func(c context.Context) error { var e error; a, e = s.PrepareDHMutation(c, id, req); return e }))
			require.False(t, a.Retryable)
			require.NoError(t, s.WithPurchaseMutation(ctx, id, func(c context.Context) error { return s.EnableDHListingRetry(c, id, a) }))
			if tc.returned {
				_, err := db.ExecContext(ctx, `INSERT INTO confirmed_dh_returns(id,idempotency_key,captured_purchase_id,dh_inventory_id,cert_number,grader) VALUES('hold','key',$1,42,'retry-cert','PSA')`, id)
				require.NoError(t, err)
			}
			req.AllowListingReplay = tc.explicit
			if tc.changed {
				req.PayloadIdentity = "different"
			}
			var replay *inventory.DHMutationAttempt
			err := s.WithPurchaseMutation(ctx, id, func(c context.Context) error {
				var prepareErr error
				replay, prepareErr = s.PrepareDHMutation(c, id, req)
				return prepareErr
			})
			require.ErrorIs(t, err, inventory.ErrReturnConflict)
			require.Nil(t, replay)
			var conflict *inventory.ReturnConflict
			require.ErrorAs(t, err, &conflict)
			if tc.explicit {
				require.Equal(t, "dh_mutation_in_flight", conflict.Code)
			} else {
				require.Equal(t, "preceding_dh_mutation_uncertain", conflict.Code)
			}
			var enabled bool
			require.NoError(t, db.QueryRowContext(ctx, "SELECT listing_retryable FROM dh_mutation_attempts WHERE id=$1", a.ID).Scan(&enabled))
			require.True(t, enabled)
		})
	}
}

func TestPrepareDHListingRecreateReusesEligibleAttempt(t *testing.T) {
	db, s, _, _, id := setupReturnCore(t, "recreate-cert", 42, "")
	ctx := context.Background()
	request := inventory.DHMutationRequest{Kind: "list", Phase: "intake_patch_sync", PayloadIdentity: "approved"}
	var attempt *inventory.DHMutationAttempt
	require.NoError(t, s.WithPurchaseMutation(ctx, id, func(c context.Context) error {
		var err error
		attempt, err = s.PrepareDHMutation(c, id, request)
		return err
	}))
	attempt.RecreateAllowed = true
	require.NoError(t, s.WithPurchaseMutation(ctx, id, func(c context.Context) error {
		return s.EnableDHListingRetry(c, id, attempt)
	}))

	request.AllowListingReplay = true
	request.ReplaceFailedListing = true
	var replay *inventory.DHMutationAttempt
	require.NoError(t, s.WithPurchaseMutation(ctx, id, func(c context.Context) error {
		var err error
		replay, err = s.PrepareDHMutation(c, id, request)
		return err
	}))

	require.Equal(t, attempt.ID, replay.ID)
	require.True(t, replay.Replaying)
	var retryable, recreateAllowed bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT listing_retryable,listing_recreate_allowed FROM dh_mutation_attempts WHERE id=$1`, attempt.ID).Scan(&retryable, &recreateAllowed))
	require.False(t, retryable)
	require.False(t, recreateAllowed)
}

func TestDHListingRetryPermission(t *testing.T) {
	for _, tc := range []struct {
		name, kind, phase, key string
		target                 int
		settled                bool
		want                   bool
	}{
		{"list", "list", "intake_patch_sync", "", 42, false, true},
		{"price", "price", "patch", "", 42, false, false},
		{"inline", "list", "intake_patch_sync", "", 0, false, false},
		{"other phase", "list", "other", "", 42, false, false},
		{"keyed list", "list", "intake_patch_sync", "key", 42, false, false},
		{"settled", "list", "intake_patch_sync", "", 42, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, s, _, _, id := setupReturnCore(t, "retry-cert", tc.target, "")
			ctx := context.Background()
			var a *inventory.DHMutationAttempt
			require.NoError(t, s.WithPurchaseMutation(ctx, id, func(c context.Context) error {
				var e error
				a, e = s.PrepareDHMutation(c, id, inventory.DHMutationRequest{Kind: tc.kind, Phase: tc.phase, Key: tc.key, PayloadIdentity: "approved"})
				return e
			}))
			if tc.settled {
				_, e := db.ExecContext(ctx, "UPDATE dh_mutation_attempts SET outcome='succeeded',settled_at=clock_timestamp() WHERE id=$1", a.ID)
				require.NoError(t, e)
			}
			a.RecreateAllowed = tc.want
			err := s.WithPurchaseMutation(ctx, id, func(c context.Context) error { return s.EnableDHListingRetry(c, id, a) })
			if tc.want {
				require.NoError(t, err)
				var allowed bool
				require.NoError(t, db.QueryRowContext(ctx, "SELECT listing_recreate_allowed FROM dh_mutation_attempts WHERE id=$1", a.ID).Scan(&allowed))
				require.True(t, allowed)
			} else {
				require.Error(t, err)
			}
		})
	}
}

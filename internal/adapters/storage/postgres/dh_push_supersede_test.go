package postgres

import (
	"context"
	"testing"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/stretchr/testify/require"
)

// A failed auto-list intake leaves an open list attempt with no DH inventory.
// The scheduler's cert-keyed psa_import may supersede it once stale; anything
// else stays fenced.
func TestPushPSAImportSupersedesStaleIntakeListing(t *testing.T) {
	tests := []struct {
		name         string
		attemptInvID int
		startedAt    string
		wantConflict string
	}{
		{"stale intake is superseded", 0, "now()-interval '10 minutes'", ""},
		{"recent intake stays fenced", 0, "clock_timestamp()", "preceding_dh_mutation_uncertain"},
		{"stale listing of existing inventory stays fenced", 364577, "now()-interval '10 minutes'", "preceding_dh_mutation_uncertain"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, store, _, _, id := setupReturnCore(t, "intake-cert", 0, "")
			ctx := context.Background()
			_, err := db.ExecContext(ctx, `INSERT INTO dh_mutation_attempts(
				id,purchase_id,captured_purchase_id,dh_inventory_id,cert_number,grader,kind,phase,payload_identity,started_at
			) VALUES('intake-list',$1,$1,$2,'intake-cert','PSA','list','intake_patch_sync','list-payload',`+tt.startedAt+`)`, id, tt.attemptInvID)
			require.NoError(t, err)

			var prepared *inventory.DHMutationAttempt
			err = store.WithPurchaseMutation(ctx, id, func(owned context.Context) error {
				var e error
				prepared, e = store.PrepareDHMutation(owned, id, inventory.DHMutationRequest{Kind: "push", Phase: "psa_import", PayloadIdentity: "push-payload"})
				return e
			})

			var outcome, receipt string
			require.NoError(t, db.QueryRowContext(ctx, `SELECT outcome,COALESCE(receipt,'') FROM dh_mutation_attempts WHERE id='intake-list'`).Scan(&outcome, &receipt))
			if tt.wantConflict != "" {
				var conflict *inventory.ReturnConflict
				require.ErrorAs(t, err, &conflict)
				require.Equal(t, tt.wantConflict, conflict.Code)
				require.Equal(t, "open", outcome)
				return
			}
			require.NoError(t, err)
			require.NotEqual(t, "intake-list", prepared.ID)
			require.Equal(t, "push", prepared.Kind)
			require.False(t, prepared.Replaying)
			require.Equal(t, "abandoned", outcome)
			require.Equal(t, "superseded by scheduler psa_import", receipt)
		})
	}
}

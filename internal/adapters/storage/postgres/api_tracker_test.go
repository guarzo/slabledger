package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/guarzo/slabledger/internal/domain/pricing"
)

// TestCountAPICallsByEndpoint backs the PSA quota ledger's daily totals: it
// counts one provider's calls per endpoint from a cut-off, ignoring older rows
// and other providers.
func TestCountAPICallsByEndpoint(t *testing.T) {
	db := requireTestDB(t)
	ctx := context.Background()
	const provider = "psa-count-probe"
	t.Cleanup(func() {
		_, _ = db.ExecContext(ctx, `DELETE FROM api_calls WHERE provider IN ($1, 'other-probe')`, provider)
	})
	tracker := NewDBTracker(db)
	now := time.Now().UTC()
	for _, c := range []pricing.APICallRecord{
		{Provider: provider, Endpoint: "dh_push dh:psa_import key1", Timestamp: now},
		{Provider: provider, Endpoint: "dh_push dh:psa_import key1", Timestamp: now},
		{Provider: provider, Endpoint: "cert_enrich psa:cert_lookup key2", Timestamp: now},
		{Provider: provider, Endpoint: "dh_push dh:psa_import key1", Timestamp: now.Add(-48 * time.Hour)},
		{Provider: "other-probe", Endpoint: "dh_push dh:psa_import key1", Timestamp: now},
	} {
		require.NoError(t, tracker.RecordAPICall(ctx, &c))
	}
	counts, err := tracker.CountAPICallsByEndpoint(ctx, provider, now.Add(-time.Hour))
	require.NoError(t, err)
	require.Equal(t, map[string]int{"dh_push dh:psa_import key1": 2, "cert_enrich psa:cert_lookup key2": 1}, counts)
}

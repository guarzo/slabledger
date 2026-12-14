package psaquota_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/guarzo/slabledger/internal/adapters/clients/psaquota"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// A failed read of a persisted spent marker must not be remembered as "not
// spent": once the store recovers, the marker is honoured.
func TestLedgerSpentRetriesFailedRead(t *testing.T) {
	down := true
	store := &mocks.PSAQuotaStoreMock{}
	store.IsProviderBlockedFn = func(context.Context, string) (bool, time.Time, error) {
		if down {
			return false, time.Time{}, errors.New("db down")
		}
		return true, time.Now().Add(time.Hour), nil
	}
	l := psaquota.NewLedger(store, mocks.NewMockLogger())
	require.False(t, l.Spent(context.Background(), 1))
	down = false
	require.True(t, l.Spent(context.Background(), 1))
}

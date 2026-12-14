package psa

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/guarzo/slabledger/internal/adapters/clients/psaquota"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// TestDoRequest_QuotaLedger: a key DH reported spent is never sent to PSA, a
// 429 retires the key for every caller sharing the ledger, a PSA 500 costs one
// request rather than four, and every request is recorded with its caller.
func TestDoRequest_QuotaLedger(t *testing.T) {
	tests := []struct {
		name         string
		dhSpentKey   int    // key position DH already reported spent; 0 = none
		status       int    // PSA's answer to every request
		wantTokens   []string
		wantSpent    []int
		wantEndpoint string
	}{
		{name: "DH-spent key skipped", dhSpentKey: 1, status: http.StatusOK,
			wantTokens: []string{"k2"}, wantSpent: []int{1}, wantEndpoint: "cert_enrich psa:cert_lookup key2"},
		{name: "429 retires key for every caller", status: http.StatusTooManyRequests,
			wantTokens: []string{"k1", "k2"}, wantSpent: []int{1, 2}, wantEndpoint: "cert_enrich psa:cert_lookup key1"},
		{name: "500 is not retried", status: http.StatusInternalServerError,
			wantTokens: []string{"k1"}, wantSpent: []int{}, wantEndpoint: "cert_enrich psa:cert_lookup key1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var tokens []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tokens = append(tokens, r.Header.Get("Authorization")[len("Bearer "):])
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(`{"PSACert":{"CertNumber":"1","CardGrade":"GEM MT 10"}}`))
			}))
			defer srv.Close()

			store := &mocks.PSAQuotaStoreMock{}
			ledger := psaquota.NewLedger(store, mocks.NewMockLogger())
			ctx := psaquota.WithCaller(context.Background(), "cert_enrich")
			if tt.dhSpentKey > 0 {
				ledger.MarkSpent(ctx, tt.dhSpentKey)
			}
			c := newTestClient(t, srv.URL, "k1", "k2")
			c.quota = ledger

			_, _ = c.GetCert(ctx, "1")
			require.Equal(t, tt.wantTokens, tokens)
			require.Equal(t, tt.wantEndpoint, store.Endpoints()[0])
			require.Len(t, store.Calls, len(tt.wantTokens))
			summary, err := psaquota.NewLedger(store, mocks.NewMockLogger()).Today(ctx, 2)
			require.NoError(t, err)
			require.Equal(t, tt.wantSpent, summary.SpentKeys)
		})
	}
}

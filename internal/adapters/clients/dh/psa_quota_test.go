package dh_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
	"github.com/guarzo/slabledger/internal/adapters/clients/psaquota"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// TestPSAQuotaRetiresSpentKeyForEveryCaller pins the quota contract: once DH
// says a key's daily PSA limit is reached, no caller sends that key again —
// not the next psa_import, not a cert resolve, not a client rebuilt after a
// restart — and with every key spent no request reaches DH at all. Every call
// that forwarded a key is recorded with its caller and key position.
func TestPSAQuotaRetiresSpentKeyForEveryCaller(t *testing.T) {
	spentKeys := map[string]bool{"key-one": true}
	var seen []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-PSA-API-Key")
		if strings.HasSuffix(r.URL.Path, "/psa_import") {
			var body dh.PSAImportRequest
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			key = body.PSAAPIKey
		}
		seen = append(seen, key)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/certs/resolve") {
			_, _ = fmt.Fprint(w, `{"status":"matched"}`)
			return
		}
		if spentKeys[key] {
			_, _ = fmt.Fprint(w, `{"success":true,"results":[{"cert_number":"1","resolution":"psa_error","error":"Daily PSA API limit reached"}]}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"success":true,"results":[{"cert_number":"1","resolution":"matched","dh_card_id":7,"dh_inventory_id":9}]}`)
	}))
	defer server.Close()

	store := &mocks.PSAQuotaStoreMock{}
	newClient := func() *dh.Client {
		return dh.NewClient(server.URL, dh.WithEnterpriseKey("e"), dh.WithPSAKeys("key-one,key-two"), dh.WithRateLimitRPS(1000),
			dh.WithPSAQuota(psaquota.NewLedger(store, mocks.NewMockLogger())))
	}
	ctx := psaquota.WithCaller(context.Background(), "dh_push")
	items := []dh.PSAImportItem{{CertNumber: "1"}}

	c := newClient()
	_, err := c.PSAImport(ctx, items) // key one answers with the daily limit
	require.NoError(t, err)
	_, err = c.PSAImport(ctx, items) // key one is skipped without being sent
	require.NoError(t, err)
	_, err = c.ResolveCert(context.Background(), dh.CertResolveRequest{CertNumber: "1"})
	require.NoError(t, err)
	c.ResetPSAKeyRotation()
	_, err = c.PSAImport(ctx, items) // a rotation reset does not revive it
	require.NoError(t, err)
	_, err = newClient().PSAImport(ctx, items) // nor does a restart
	require.NoError(t, err)
	require.Equal(t, []string{"key-one", "key-two", "key-two", "key-two", "key-two"}, seen)
	require.Equal(t, []string{
		"dh_push dh:psa_import key1", "dh_push dh:psa_import key2", "other dh:cert_resolve key2",
		"dh_push dh:psa_import key2", "dh_push dh:psa_import key2",
	}, store.Endpoints())

	summary, err := newClient().PSAQuotaToday(context.Background())
	require.NoError(t, err)
	require.Equal(t, 5, summary.Total)
	require.Equal(t, 3, summary.ByCaller["dh_push dh:psa_import key2"])
	require.Equal(t, []int{1}, summary.SpentKeys)

	spentKeys["key-two"] = true
	c = newClient()
	_, err = c.PSAImport(ctx, items) // key two now reports its limit too
	require.NoError(t, err)
	require.False(t, c.PSAKeysAvailable(ctx))
	_, err = c.PSAImport(ctx, items)
	require.Error(t, err, "with every key spent PSAImport must not call DH")
	require.Len(t, seen, 6)
}

// A DH 422 whose daily-limit phrase sits past the error text's cut-off still
// retires the key, read from the upstream message.
func TestPSAQuotaLongDailyLimitMessageRetiresKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = fmt.Fprintf(w, `{"error":"%s daily limit reached"}`, strings.Repeat("x", 400))
	}))
	defer server.Close()
	store := &mocks.PSAQuotaStoreMock{}
	c := dh.NewClient(server.URL, dh.WithEnterpriseKey("e"), dh.WithPSAKeys("key-one,key-two"), dh.WithRateLimitRPS(1000),
		dh.WithPSAQuota(psaquota.NewLedger(store, mocks.NewMockLogger())))
	_, err := c.ResolveCert(context.Background(), dh.CertResolveRequest{CertNumber: "1"})
	require.Error(t, err)
	require.Contains(t, store.Blocked, "psa_key_1")
}

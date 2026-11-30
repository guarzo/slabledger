package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/guarzo/slabledger/internal/adapters/httpserver/handlers"
	"github.com/guarzo/slabledger/internal/adapters/scheduler"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
	"github.com/stretchr/testify/require"
)

type routeTestDHOrdersIngester struct {
	calls int
}

func (f *routeTestDHOrdersIngester) RunOnce(_ context.Context, since string) (*scheduler.DHOrdersPollSummary, error) {
	f.calls++
	return &scheduler.DHOrdersPollSummary{Since: since, Matched: 2}, nil
}

func TestDHIngestOrdersRouteRequiresAdminAndReachesHandler(t *testing.T) {
	for _, tc := range []struct {
		name       string
		token      string
		wantStatus int
		wantCalls  int
	}{
		{name: "authenticated admin", token: "fixture", wantStatus: http.StatusOK, wantCalls: 1},
		{name: "unauthenticated", wantStatus: http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logger := mocks.NewMockLogger()
			ingester := &routeTestDHOrdersIngester{}
			dhHandler := handlers.NewDHHandler(handlers.DHHandlerDeps{
				Logger:         logger,
				BaseCtx:        context.Background(),
				OrdersIngester: ingester,
			})
			router := NewRouter(RouterConfig{
				DHHandler:     dhHandler,
				LocalAPIToken: "fixture",
				Logger:        logger,
				SPAHandler:    handlers.NewSPAHandler(logger),
			}).Setup()
			req := httptest.NewRequest(http.MethodPost, "/api/dh/ingest-orders?since=2026-01-01T00:00:00Z", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			resp := httptest.NewRecorder()

			router.ServeHTTP(resp, req)

			require.Equal(t, tc.wantStatus, resp.Code, resp.Body.String())
			require.Equal(t, tc.wantCalls, ingester.calls)
			if tc.wantStatus == http.StatusOK {
				var summary scheduler.DHOrdersPollSummary
				require.NoError(t, json.NewDecoder(resp.Body).Decode(&summary))
				require.Equal(t, "2026-01-01T00:00:00Z", summary.Since)
				require.Equal(t, 2, summary.Matched)
			}
		})
	}
}

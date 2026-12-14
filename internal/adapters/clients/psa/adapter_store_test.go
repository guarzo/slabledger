package psa

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// TestCertAdapter_PersistedCache: a cert answered once by PSA is never fetched
// from PSA again, even by an adapter built after a restart; errors, quota
// replies and empty image answers are not stored.
func TestCertAdapter_PersistedCache(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		images        string
		wantSecondHit int // PSA requests made by the second (restarted) adapter
		wantStored    bool
		wantImages    bool
	}{
		{name: "success is served from the store after restart", status: http.StatusOK,
			images: `[{"IsFrontImage":true,"ImageURL":"f"},{"IsFrontImage":false,"ImageURL":"b"}]`, wantSecondHit: 0, wantStored: true, wantImages: true},
		{name: "empty images are asked again", status: http.StatusOK, images: `[]`, wantSecondHit: 1, wantStored: true},
		{name: "quota reply is not stored", status: http.StatusTooManyRequests, images: `[]`, wantSecondHit: 1}, // the spent key also stops the image call
		{name: "server error is not stored", status: http.StatusInternalServerError, images: `[]`, wantSecondHit: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				w.WriteHeader(tt.status)
				if strings.Contains(r.URL.Path, "GetImagesByCertNumber") {
					_, _ = w.Write([]byte(tt.images))
					return
				}
				_, _ = w.Write([]byte(`{"PSACert":{"CertNumber":"42","Subject":"LUGIA","CardGrade":"GEM MT 10"}}`))
			}))
			defer srv.Close()
			store := &mocks.PSACertStoreMock{}
			lookupBoth := func() {
				a := NewCertAdapter(newTestClient(t, srv.URL), store)
				_, _ = a.LookupCert(context.Background(), "42")
				_, _, _ = a.LookupImages(context.Background(), "42")
			}

			lookupBoth()
			first := hits
			lookupBoth()
			require.Equal(t, tt.wantSecondHit, hits-first)
			require.Equal(t, tt.wantStored, store.Certs["42"].CardName == "LUGIA")
			_, imagesStored := store.Images["42"]
			require.Equal(t, tt.wantImages, imagesStored)
		})
	}
}

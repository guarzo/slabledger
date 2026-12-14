package postgres

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/guarzo/slabledger/internal/domain/inventory"
)

// TestPSACertCacheStore round-trips cert details and image URLs, which share a
// row, and reports absence without an error.
func TestPSACertCacheStore(t *testing.T) {
	db := requireTestDB(t)
	ctx := context.Background()
	const cert = "psa-cache-probe"
	t.Cleanup(func() { _, _ = db.ExecContext(ctx, `DELETE FROM psa_cert_cache WHERE cert_number = $1`, cert) })
	store := NewPSACertCacheStore(db.DB)

	info, err := store.GetCert(ctx, cert)
	require.NoError(t, err)
	require.Nil(t, info)
	_, _, ok, err := store.GetImages(ctx, cert)
	require.NoError(t, err)
	require.False(t, ok)

	want := inventory.CertInfo{CertNumber: cert, CardName: "LUGIA", Grade: 10, Year: "2025", Population: 12}
	require.NoError(t, store.SaveImages(ctx, cert, "front", "back"))
	require.NoError(t, store.SaveCert(ctx, cert, &want))

	got, err := store.GetCert(ctx, cert)
	require.NoError(t, err)
	require.Equal(t, want, *got)
	front, back, ok, err := store.GetImages(ctx, cert)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, []string{"front", "back"}, []string{front, back})
}

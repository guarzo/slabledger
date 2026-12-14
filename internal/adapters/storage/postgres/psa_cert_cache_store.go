package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/guarzo/slabledger/internal/domain/inventory"
)

// PSACertCacheStore persists successful PSA cert and image lookups so a cert
// is fetched from PSA at most once (psa_cert_cache, migration 000055).
type PSACertCacheStore struct {
	db *sql.DB
}

// NewPSACertCacheStore creates a store over db.
func NewPSACertCacheStore(db *sql.DB) *PSACertCacheStore {
	return &PSACertCacheStore{db: db}
}

// GetCert returns the stored cert details, or nil when none are stored.
func (s *PSACertCacheStore) GetCert(ctx context.Context, certNumber string) (*inventory.CertInfo, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT cert_info FROM psa_cert_cache WHERE cert_number = $1 AND cert_info IS NOT NULL`, certNumber).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get psa cert cache: %w", err)
	}
	var info inventory.CertInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("decode psa cert cache: %w", err)
	}
	return &info, nil
}

// SaveCert stores a successful cert lookup.
func (s *PSACertCacheStore) SaveCert(ctx context.Context, certNumber string, info *inventory.CertInfo) error {
	raw, err := json.Marshal(info)
	if err != nil {
		return fmt.Errorf("encode psa cert cache: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO psa_cert_cache (cert_number, cert_info) VALUES ($1, $2)
		ON CONFLICT (cert_number) DO UPDATE SET cert_info = EXCLUDED.cert_info, updated_at = now()`, certNumber, string(raw))
	if err != nil {
		return fmt.Errorf("save psa cert cache: %w", err)
	}
	return nil
}

// GetImages returns the stored image URLs; ok is false when none are stored.
func (s *PSACertCacheStore) GetImages(ctx context.Context, certNumber string) (front, back string, ok bool, err error) {
	var f, b sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT front_image_url, back_image_url FROM psa_cert_cache
		WHERE cert_number = $1 AND (front_image_url IS NOT NULL OR back_image_url IS NOT NULL)`, certNumber).Scan(&f, &b)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, fmt.Errorf("get psa image cache: %w", err)
	}
	return f.String, b.String, true, nil
}

// SaveImages stores a successful image lookup.
func (s *PSACertCacheStore) SaveImages(ctx context.Context, certNumber, front, back string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO psa_cert_cache (cert_number, front_image_url, back_image_url) VALUES ($1, $2, $3)
		ON CONFLICT (cert_number) DO UPDATE SET front_image_url = EXCLUDED.front_image_url,
		back_image_url = EXCLUDED.back_image_url, updated_at = now()`, certNumber, front, back)
	if err != nil {
		return fmt.Errorf("save psa image cache: %w", err)
	}
	return nil
}

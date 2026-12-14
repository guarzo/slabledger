package psa

import (
	"context"
	"fmt"

	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/domain/observability"
)

// CertAdapter wraps a PSA Client to implement inventory.CertLookup.
//
// A single adapter instance is shared by the HTTP handler and the background
// enrichment job (see cmd/slabledger/init_inventory_services.go), so its cache
// spans the whole scan → import → enrich path.
type CertAdapter struct {
	client *Client
	cache  *certCache
	store  CertStore // optional; nil means no persisted cache
}

var _ inventory.CertLookup = (*CertAdapter)(nil)

// CertStore persists successful PSA answers so each cert is fetched from PSA
// at most once, across restarts (postgres.PSACertCacheStore). Errors and quota
// replies are never stored.
type CertStore interface {
	GetCert(ctx context.Context, certNumber string) (*inventory.CertInfo, error)
	SaveCert(ctx context.Context, certNumber string, info *inventory.CertInfo) error
	GetImages(ctx context.Context, certNumber string) (front, back string, ok bool, err error)
	SaveImages(ctx context.Context, certNumber, front, back string) error
}

// NewCertAdapter creates a CertLookup adapter around a PSA client. store may
// be nil.
func NewCertAdapter(client *Client, store CertStore) *CertAdapter {
	return &CertAdapter{client: client, cache: newCertCache(), store: store}
}

// LookupCert resolves a PSA certificate number to card details, reading the
// in-process cache, then the persisted cache, before asking PSA.
func (a *CertAdapter) LookupCert(ctx context.Context, certNumber string) (*inventory.CertInfo, error) {
	if cached, ok := a.cache.get(certNumber); ok {
		return cached, nil
	}
	if a.store != nil {
		if stored, err := a.store.GetCert(ctx, certNumber); err != nil {
			a.client.logger.Warn(ctx, "PSA cert cache read failed", observability.String("cert", certNumber), observability.Err(err))
		} else if stored != nil {
			a.cache.put(certNumber, stored)
			return stored, nil
		}
	}

	info, err := a.client.GetCert(ctx, certNumber)
	if err != nil {
		return nil, fmt.Errorf("PSA cert lookup %s: %w", certNumber, err)
	}

	grade := ParseGrade(info.CardGrade)
	if grade == 0 {
		grade = ParseGrade(info.GradeDescription)
	}

	result := &inventory.CertInfo{
		CertNumber: info.CertNumber,
		CardName:   BuildCardName(info),
		Grade:      grade, // float64 from ParseGrade
		Year:       info.Year,
		Brand:      info.Brand,
		Category:   info.Category,
		Subject:    info.Subject,
		Variety:    info.Variety,
		CardNumber: info.CardNumber,
		Population: info.TotalPopulation,
		PopHigher:  info.PopulationHigher,
	}
	a.cache.put(certNumber, result)
	if a.store != nil {
		if err := a.store.SaveCert(ctx, certNumber, result); err != nil {
			a.client.logger.Warn(ctx, "PSA cert cache write failed", observability.String("cert", certNumber), observability.Err(err))
		}
	}
	return result, nil
}

// LookupImages resolves a PSA certificate number to front/back slab image URLs.
// A persisted answer is served first; an empty PSA answer is not stored, since
// PSA may add images to a cert later.
func (a *CertAdapter) LookupImages(ctx context.Context, certNumber string) (string, string, error) {
	if a.store != nil {
		if front, back, ok, err := a.store.GetImages(ctx, certNumber); err != nil {
			a.client.logger.Warn(ctx, "PSA image cache read failed", observability.String("cert", certNumber), observability.Err(err))
		} else if ok {
			return front, back, nil
		}
	}
	images, err := a.client.GetImages(ctx, certNumber)
	if err != nil {
		return "", "", fmt.Errorf("PSA image lookup %s: %w", certNumber, err)
	}

	var front, back string
	for _, img := range images {
		if img.IsFrontImage {
			front = img.ImageURL
		} else {
			back = img.ImageURL
		}
	}
	if a.store != nil && (front != "" || back != "") {
		if err := a.store.SaveImages(ctx, certNumber, front, back); err != nil {
			a.client.logger.Warn(ctx, "PSA image cache write failed", observability.String("cert", certNumber), observability.Err(err))
		}
	}
	return front, back, nil
}

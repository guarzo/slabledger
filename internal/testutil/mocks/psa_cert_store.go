package mocks

import (
	"context"
	"sync"

	"github.com/guarzo/slabledger/internal/domain/inventory"
)

// PSACertStoreMock is an in-memory psa.CertStore. Entries persist across
// adapters built on the same mock, which is how tests simulate a restart.
// Set any Fn field to override a method.
type PSACertStoreMock struct {
	mu     sync.Mutex
	Certs  map[string]inventory.CertInfo
	Images map[string][2]string

	GetCertFn    func(ctx context.Context, certNumber string) (*inventory.CertInfo, error)
	SaveCertFn   func(ctx context.Context, certNumber string, info *inventory.CertInfo) error
	GetImagesFn  func(ctx context.Context, certNumber string) (string, string, bool, error)
	SaveImagesFn func(ctx context.Context, certNumber, front, back string) error
}

func (m *PSACertStoreMock) GetCert(ctx context.Context, certNumber string) (*inventory.CertInfo, error) {
	if m.GetCertFn != nil {
		return m.GetCertFn(ctx, certNumber)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	info, ok := m.Certs[certNumber]
	if !ok {
		return nil, nil
	}
	return &info, nil
}

func (m *PSACertStoreMock) SaveCert(ctx context.Context, certNumber string, info *inventory.CertInfo) error {
	if m.SaveCertFn != nil {
		return m.SaveCertFn(ctx, certNumber, info)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Certs == nil {
		m.Certs = map[string]inventory.CertInfo{}
	}
	m.Certs[certNumber] = *info
	return nil
}

func (m *PSACertStoreMock) GetImages(ctx context.Context, certNumber string) (string, string, bool, error) {
	if m.GetImagesFn != nil {
		return m.GetImagesFn(ctx, certNumber)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	img, ok := m.Images[certNumber]
	return img[0], img[1], ok, nil
}

func (m *PSACertStoreMock) SaveImages(ctx context.Context, certNumber, front, back string) error {
	if m.SaveImagesFn != nil {
		return m.SaveImagesFn(ctx, certNumber, front, back)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Images == nil {
		m.Images = map[string][2]string{}
	}
	m.Images[certNumber] = [2]string{front, back}
	return nil
}

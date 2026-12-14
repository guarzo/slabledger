package mocks

import (
	"context"
	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
)

type DHPSAImportClientMock struct {
	PSAImportFn func(context.Context, []dh.PSAImportItem) (*dh.PSAImportResponse, error)
	Calls       int
}

func (m *DHPSAImportClientMock) PSAImport(c context.Context, items []dh.PSAImportItem) (*dh.PSAImportResponse, error) {
	m.Calls++
	if m.PSAImportFn != nil {
		return m.PSAImportFn(c, items)
	}
	return &dh.PSAImportResponse{}, nil
}

// DHPSAImportRotatorMock is a DHPSAImportClientMock that also implements
// dh.PSAKeyRotator. It is a separate type so tests that use the plain mock
// never take the rotation path by accident. By default KeysLeft is how many
// rotations succeed before RotatePSAKey reports every key spent; set
// RotatePSAKeyFn or ResetPSAKeyRotationFn to override.
type DHPSAImportRotatorMock struct {
	DHPSAImportClientMock
	RotatePSAKeyFn        func() bool
	ResetPSAKeyRotationFn func()
	PSAKeysAvailableFn    func(ctx context.Context) bool // default: true
	KeysLeft              int
	RotateCalls           int
	ResetCalls            int
}

func (m *DHPSAImportRotatorMock) RotatePSAKey() bool {
	m.RotateCalls++
	if m.RotatePSAKeyFn != nil {
		return m.RotatePSAKeyFn()
	}
	if m.KeysLeft > 0 {
		m.KeysLeft--
		return true
	}
	return false
}

func (m *DHPSAImportRotatorMock) ResetPSAKeyRotation() {
	m.ResetCalls++
	if m.ResetPSAKeyRotationFn != nil {
		m.ResetPSAKeyRotationFn()
	}
}

// PSAKeysAvailable reports whether any PSA key is unspent for the UTC day.
func (m *DHPSAImportRotatorMock) PSAKeysAvailable(ctx context.Context) bool {
	if m.PSAKeysAvailableFn != nil {
		return m.PSAKeysAvailableFn(ctx)
	}
	return true
}

var _ dh.PSAKeyRotator = (*DHPSAImportRotatorMock)(nil)

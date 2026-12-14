package mocks

import (
	"context"
	"sync"
	"time"

	"github.com/guarzo/slabledger/internal/domain/pricing"
)

// PSAQuotaStoreMock is an in-memory psaquota.Store: recorded calls and
// per-provider blocks persist across ledgers built on the same mock, which is
// how tests simulate a restart. Set any Fn field to override a method.
type PSAQuotaStoreMock struct {
	mu      sync.Mutex
	Calls   []pricing.APICallRecord
	Blocked map[string]time.Time

	RecordAPICallFn           func(ctx context.Context, call *pricing.APICallRecord) error
	UpdateRateLimitFn         func(ctx context.Context, provider string, blockedUntil time.Time) error
	IsProviderBlockedFn       func(ctx context.Context, provider string) (bool, time.Time, error)
	CountAPICallsByEndpointFn func(ctx context.Context, provider string, since time.Time) (map[string]int, error)
}

func (m *PSAQuotaStoreMock) RecordAPICall(ctx context.Context, call *pricing.APICallRecord) error {
	if m.RecordAPICallFn != nil {
		return m.RecordAPICallFn(ctx, call)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, *call)
	return nil
}

func (m *PSAQuotaStoreMock) UpdateRateLimit(ctx context.Context, provider string, blockedUntil time.Time) error {
	if m.UpdateRateLimitFn != nil {
		return m.UpdateRateLimitFn(ctx, provider, blockedUntil)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Blocked == nil {
		m.Blocked = map[string]time.Time{}
	}
	m.Blocked[provider] = blockedUntil
	return nil
}

func (m *PSAQuotaStoreMock) IsProviderBlocked(ctx context.Context, provider string) (bool, time.Time, error) {
	if m.IsProviderBlockedFn != nil {
		return m.IsProviderBlockedFn(ctx, provider)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	until, ok := m.Blocked[provider]
	if !ok || !time.Now().Before(until) {
		return false, time.Time{}, nil
	}
	return true, until, nil
}

func (m *PSAQuotaStoreMock) CountAPICallsByEndpoint(ctx context.Context, provider string, since time.Time) (map[string]int, error) {
	if m.CountAPICallsByEndpointFn != nil {
		return m.CountAPICallsByEndpointFn(ctx, provider, since)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	counts := map[string]int{}
	for _, c := range m.Calls {
		if c.Provider == provider && !c.Timestamp.Before(since) {
			counts[c.Endpoint]++
		}
	}
	return counts, nil
}

// Endpoints returns the recorded endpoint labels in call order.
func (m *PSAQuotaStoreMock) Endpoints() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.Calls))
	for i, c := range m.Calls {
		out[i] = c.Endpoint
	}
	return out
}

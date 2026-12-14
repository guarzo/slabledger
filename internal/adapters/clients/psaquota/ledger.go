// Package psaquota counts every call that spends PSA public-API quota, whether
// the app makes it directly or DH makes it with a key we forward, and remembers
// which keys PSA or DH reported spent for the UTC day.
//
// PSA allows 100 calls per key per day. The PSA and DH clients are built from
// the same comma-separated key list, so key position N is the same key in both
// and a limit one caller sees applies to every caller. State lives in the
// database (api_calls, api_rate_limits) because Fly stops and restarts the
// machine many times a day and in-memory state would reset with it.
package psaquota

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/guarzo/slabledger/internal/domain/observability"
	"github.com/guarzo/slabledger/internal/domain/pricing"
)

// Provider is the api_calls.provider value for PSA-spending calls.
const Provider = "psa"

// Store persists call records and per-key spent markers (postgres.DBTracker).
type Store interface {
	RecordAPICall(ctx context.Context, call *pricing.APICallRecord) error
	UpdateRateLimit(ctx context.Context, provider string, blockedUntil time.Time) error
	IsProviderBlocked(ctx context.Context, provider string) (bool, time.Time, error)
	CountAPICallsByEndpoint(ctx context.Context, provider string, since time.Time) (map[string]int, error)
}

// Summary is today's (UTC) PSA quota use, shown by GET /api/dh/status.
type Summary struct {
	Day       string         `json:"day"`
	Total     int            `json:"total"`
	ByCaller  map[string]int `json:"by_caller"` // "<caller> <route> key<N>" -> calls
	SpentKeys []int          `json:"spent_keys"`
}

type callerKey struct{}

// WithCaller labels the PSA-spending calls made with ctx. An outer label wins,
// so a scheduler's label survives the adapters it calls through.
func WithCaller(ctx context.Context, caller string) context.Context {
	if _, ok := ctx.Value(callerKey{}).(string); ok {
		return ctx
	}
	return context.WithValue(ctx, callerKey{}, caller)
}

// IsDailyLimit reports whether a PSA or DH message says a key's daily quota is spent.
func IsDailyLimit(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "daily psa api limit") || strings.Contains(m, "daily limit reached") || strings.Contains(m, "quota exceeded")
}

// Ledger records PSA-spending calls and spent keys. A nil *Ledger is a no-op.
type Ledger struct {
	store  Store
	logger observability.Logger
	mu     sync.Mutex
	spent  map[int]time.Time // key position -> spent until; zero = read from store, not spent
}

// NewLedger creates a ledger backed by store.
func NewLedger(store Store, logger observability.Logger) *Ledger {
	return &Ledger{store: store, logger: logger, spent: map[int]time.Time{}}
}

func keyProvider(pos int) string { return fmt.Sprintf("psa_key_%d", pos) }

// Record logs and stores one PSA-spending call. route names the endpoint
// ("psa:cert_lookup", "dh:psa_import"); pos is the 1-based key position.
func (l *Ledger) Record(ctx context.Context, route string, pos, status int, errMsg string, latency time.Duration) {
	if l == nil {
		return
	}
	caller, ok := ctx.Value(callerKey{}).(string)
	if !ok {
		caller = "other"
	}
	errMsg = errMsg[:min(len(errMsg), 300)]
	l.logger.Info(ctx, "psa quota call", observability.String("caller", caller), observability.String("route", route),
		observability.Int("key", pos), observability.Int("status", status), observability.String("error", errMsg))
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = l.store.RecordAPICall(wctx, &pricing.APICallRecord{Provider: Provider, //nolint:errcheck // the store logs its own failures
		Endpoint: fmt.Sprintf("%s %s key%d", caller, route, pos), StatusCode: status, Error: errMsg,
		LatencyMS: latency.Milliseconds(), Timestamp: time.Now().UTC()})
}

// MarkSpent stops every caller from using key pos until the next UTC midnight.
func (l *Ledger) MarkSpent(ctx context.Context, pos int) {
	if l == nil {
		return
	}
	until := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
	l.mu.Lock()
	l.spent[pos] = until
	l.mu.Unlock()
	l.logger.Warn(ctx, "psa quota: key spent until UTC rollover", observability.Int("key", pos), observability.Time("until", until))
	if err := l.store.UpdateRateLimit(context.WithoutCancel(ctx), keyProvider(pos), until); err != nil {
		l.logger.Warn(ctx, "psa quota: persist spent key failed", observability.Int("key", pos), observability.Err(err))
	}
}

// Spent reports whether key pos is spent for today. The store is read once per
// key per process; after that the in-memory marker answers.
func (l *Ledger) Spent(ctx context.Context, pos int) bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	until, ok := l.spent[pos]
	if !ok {
		blocked, blockedUntil, err := l.store.IsProviderBlocked(ctx, keyProvider(pos))
		if err != nil { // not cached: the next check reads the store again
			l.logger.Warn(ctx, "psa quota: read spent key failed", observability.Int("key", pos), observability.Err(err))
			return false
		}
		if blocked {
			until = blockedUntil
		}
		l.spent[pos] = until
	}
	return time.Now().Before(until)
}

// Today returns today's (UTC) call counts and the spent positions among keys.
func (l *Ledger) Today(ctx context.Context, keys int) (Summary, error) {
	day := time.Now().UTC().Truncate(24 * time.Hour)
	s := Summary{Day: day.Format("2006-01-02"), SpentKeys: []int{}}
	counts, err := l.store.CountAPICallsByEndpoint(ctx, Provider, day)
	if err != nil {
		return s, err
	}
	s.ByCaller = counts
	for _, n := range counts {
		s.Total += n
	}
	for pos := 1; pos <= keys; pos++ {
		if l.Spent(ctx, pos) {
			s.SpentKeys = append(s.SpentKeys, pos)
		}
	}
	return s, nil
}

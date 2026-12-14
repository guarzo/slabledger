package dh

import (
	"context"
	goerrors "errors"
	"fmt"
	"time"

	"github.com/guarzo/slabledger/internal/adapters/clients/httpx"
	"github.com/guarzo/slabledger/internal/adapters/clients/psaquota"
	apperrors "github.com/guarzo/slabledger/internal/domain/errors"
)

// WithPSAQuota records every call that forwards a PSA key and skips keys the
// ledger reports spent for the UTC day.
func WithPSAQuota(l *psaquota.Ledger) ClientOption {
	return func(c *Client) { c.quota = l }
}

// PSAKeysAvailable reports whether any PSA key is not spent for the UTC day.
func (c *Client) PSAKeysAvailable(ctx context.Context) bool {
	for pos := 1; pos <= len(c.psaKeys); pos++ {
		if !c.quota.Spent(ctx, pos) {
			return true
		}
	}
	return false
}

// PSAQuotaToday returns today's PSA-spending call counts and spent keys.
func (c *Client) PSAQuotaToday(ctx context.Context) (psaquota.Summary, error) {
	if c.quota == nil {
		return psaquota.Summary{}, fmt.Errorf("PSA quota ledger not configured")
	}
	return c.quota.Today(ctx, len(c.psaKeys))
}

// notePSACall records one call that forwarded PSA key pos and marks the key
// spent when the answer says its daily limit is reached. msg is DH's per-item
// error, if any; otherwise the call error's text is used.
func (c *Client) notePSACall(ctx context.Context, route string, pos int, start time.Time, err error, msg string) {
	// A missing DH config fails before any request is sent.
	if pos == 0 || apperrors.HasErrorCode(err, apperrors.ErrCodeConfigMissing) {
		return
	}
	status, dailyLimit := 200, false
	if err != nil {
		status = 0
		var upstream *httpx.UpstreamError
		if goerrors.As(err, &upstream) {
			status = upstream.StatusCode
			// err.Error() can cut a long upstream message before the phrase.
			dailyLimit = psaquota.IsDailyLimit(upstream.Message) || psaquota.IsDailyLimit(upstream.Body)
		}
		if msg == "" {
			msg = err.Error()
		}
	}
	c.quota.Record(ctx, route, pos, status, msg, time.Since(start))
	if dailyLimit || psaquota.IsDailyLimit(msg) {
		c.quota.MarkSpent(ctx, pos)
	}
}

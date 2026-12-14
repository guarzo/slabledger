package dh

import (
	"context"
	"encoding/json"
	goerrors "errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/guarzo/slabledger/internal/adapters/clients/httpx"
	"github.com/guarzo/slabledger/internal/adapters/clients/psaquota"
	apperrors "github.com/guarzo/slabledger/internal/domain/errors"
	"github.com/guarzo/slabledger/internal/domain/observability"
)

const (
	defaultTimeout       = 30 * time.Second
	defaultRateLimRPS    = 1
	providerName         = "doubleholo"
	enterpriseAuthHeader = "Authorization"
)

// ClientOption configures a Client after construction.
type ClientOption func(*Client)

// WithLogger sets the logger for structured logging.
func WithLogger(l observability.Logger) ClientOption {
	return func(c *Client) { c.logger = l }
}

// WithRateLimitRPS sets the self-imposed rate limit in requests per second.
func WithRateLimitRPS(rps int) ClientOption {
	return func(c *Client) {
		if rps > 0 {
			c.limiter = rate.NewLimiter(rate.Limit(rps), rps)
		}
	}
}

// WithEnterpriseKey sets the Bearer token for enterprise API endpoints.
func WithEnterpriseKey(key string) ClientOption {
	return func(c *Client) { c.enterpriseKey = key }
}

// WithPSAKeys sets comma-separated PSA API keys for cert resolution.
// Keys are rotated when a PSA rate limit is encountered.
func WithPSAKeys(keys string) ClientOption {
	return func(c *Client) {
		c.psaKeys = parsePSAKeys(keys)
	}
}

// WithPSAQuota records every call that forwards a PSA key and skips keys the
// ledger reports spent for the UTC day.
func WithPSAQuota(l *psaquota.Ledger) ClientOption {
	return func(c *Client) { c.quota = l }
}

// Client provides access to the DH market intelligence API.
type Client struct {
	enterpriseKey string
	psaKeys       []string         // PSA API keys for cert resolution rotation
	psaKeyIndex   int              // current key index; guarded by psaMu
	psaMu         sync.Mutex       // protects psaKeyIndex
	quota         *psaquota.Ledger // optional; nil-safe
	baseURL       string
	httpClient    *httpx.Client
	limiter       *rate.Limiter
	logger        observability.Logger
	timeout       time.Duration
	health        *HealthTracker
}

// NewClient creates a new DH API client.
func NewClient(baseURL string, opts ...ClientOption) *Client {
	config := httpx.DefaultConfig("DH")
	config.DefaultTimeout = defaultTimeout
	httpClient := httpx.NewClient(config)

	c := &Client{
		baseURL:    baseURL,
		httpClient: httpClient,
		limiter:    rate.NewLimiter(rate.Limit(defaultRateLimRPS), defaultRateLimRPS),
		timeout:    defaultTimeout,
		health:     NewHealthTracker(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Health returns the API health tracker for this client.
func (c *Client) Health() *HealthTracker {
	return c.health
}

// recordHealth safely records a success or failure, handling nil tracker.
func (c *Client) recordHealth(success bool) {
	if c.health != nil {
		if success {
			c.health.RecordSuccess()
		} else {
			c.health.RecordFailure()
		}
	}
}

// CardLookup returns card details and market data from the enterprise API.
func (c *Client) CardLookup(ctx context.Context, cardID int) (*CardLookupResponse, error) {
	fullURL := fmt.Sprintf("%s/api/v1/enterprise/cards/lookup?card_id=%d", c.baseURL, cardID)

	var resp CardLookupResponse
	if err := c.doEnterprise(ctx, "GET", fullURL, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Card.ID <= 0 {
		return nil, apperrors.ProviderInvalidResponse(providerName,
			fmt.Errorf("card lookup returned non-positive ID for card_id=%d", cardID))
	}
	return &resp, nil
}

// RecentSales returns recent sales for a card from the enterprise API.
// gradingCompany and grade are required by DH (e.g. "PSA"/10); grade<=0 returns
// a provider-invalid-request error without issuing an HTTP call.
func (c *Client) RecentSales(ctx context.Context, cardID int, gradingCompany string, grade int) ([]RecentSale, error) {
	if grade <= 0 {
		return nil, apperrors.ProviderInvalidRequest(providerName,
			fmt.Errorf("grade required for recent-sales lookup (card_id=%d)", cardID))
	}
	if strings.TrimSpace(gradingCompany) == "" {
		gradingCompany = "PSA"
	}
	fullURL := fmt.Sprintf("%s/api/v1/enterprise/cards/%d/recent-sales?grading_company=%s&grade=%d",
		c.baseURL, cardID, gradingCompany, grade)

	var resp struct {
		Sales []RecentSale `json:"sales"`
	}
	if err := c.doEnterprise(ctx, "GET", fullURL, nil, &resp); err != nil {
		return nil, err
	}
	for i, sale := range resp.Sales {
		if sale.Price <= 0 || strings.TrimSpace(sale.SoldAt) == "" {
			return nil, apperrors.ProviderInvalidResponse(providerName,
				fmt.Errorf("sale[%d] has non-positive price or empty date for card_id=%d", i, cardID))
		}
	}
	return resp.Sales, nil
}

// MarketDataEnterprise fetches market data from enterprise endpoints and
// assembles a MarketDataResponse compatible with existing consumer code.
func (c *Client) MarketDataEnterprise(ctx context.Context, cardID int, grade int) (*MarketDataResponse, error) {
	lookup, err := c.CardLookup(ctx, cardID)
	if err != nil {
		return nil, err
	}

	resp := &MarketDataResponse{
		CardID:    lookup.Card.ID,
		CardTitle: lookup.Card.Name,
	}

	if lookup.MarketData.MidPrice != nil {
		resp.CurrentPrice = *lookup.MarketData.MidPrice
		resp.HasData = true
	}
	if lookup.MarketData.LowPrice != nil {
		resp.PeriodLow = *lookup.MarketData.LowPrice
		resp.HasData = true
	}
	if lookup.MarketData.HighPrice != nil {
		resp.PeriodHigh = *lookup.MarketData.HighPrice
		resp.HasData = true
	}

	sales, err := c.RecentSales(ctx, cardID, "PSA", grade)
	if err != nil {
		if c.logger != nil {
			c.logger.Warn(ctx, "dh: recent sales fetch failed, returning partial market data",
				observability.Int("card_id", cardID), observability.Err(err))
		}
	} else if len(sales) > 0 {
		resp.RecentSales = sales
		resp.HasData = true
	}

	return resp, nil
}

// Suggestions returns AI-generated buy/sell suggestions via the enterprise API.
func (c *Client) Suggestions(ctx context.Context) (*SuggestionsResponse, error) {
	fullURL := fmt.Sprintf("%s/api/v1/enterprise/suggestions", c.baseURL)

	var resp SuggestionsResponse
	if err := c.doEnterprise(ctx, "GET", fullURL, nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// EnterpriseAvailable returns true if the enterprise API key is configured.
func (c *Client) EnterpriseAvailable() bool {
	return c.enterpriseKey != ""
}

// waitForRateLimit waits for the rate limiter and returns context errors unchanged.
func (c *Client) waitForRateLimit(ctx context.Context) error {
	if err := c.limiter.Wait(ctx); err != nil {
		if goerrors.Is(err, context.Canceled) || goerrors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return apperrors.ProviderUnavailable(providerName, err)
	}
	return nil
}

// doEnterprise performs an authenticated enterprise API request with rate limiting.
// body may be nil for bodyless requests (e.g. GET-like deletes).
// extraHeaders are merged into the request (may be nil).
func (c *Client) doEnterprise(ctx context.Context, method, fullURL string, body any, dest any, extraHeaders ...map[string]string) error {
	if !c.EnterpriseAvailable() {
		return apperrors.ConfigMissing("dh_enterprise_api_key", "DH_ENTERPRISE_API_KEY")
	}

	if err := c.waitForRateLimit(ctx); err != nil {
		return err
	}

	var bodyBytes []byte
	if body != nil {
		var err error
		bodyBytes, err = json.Marshal(body)
		if err != nil {
			return apperrors.ProviderInvalidRequest(providerName, err)
		}
	}

	headers := map[string]string{
		enterpriseAuthHeader: "Bearer " + c.enterpriseKey,
		"Accept":             "application/json",
	}
	if len(bodyBytes) > 0 {
		headers["Content-Type"] = "application/json"
	}
	for _, eh := range extraHeaders {
		for k, v := range eh {
			headers[k] = v
		}
	}

	if c.logger != nil {
		c.logger.Debug(ctx, "dh: enterprise request",
			observability.String("method", method),
			observability.String("url", fullURL),
			observability.Int("body_bytes", len(bodyBytes)))
	}

	resp, err := c.httpClient.Do(ctx, httpx.Request{
		Method:  method,
		URL:     fullURL,
		Headers: headers,
		Body:    bodyBytes,
		Timeout: c.timeout,
	})
	if err != nil {
		c.recordHealth(false)
		if c.logger != nil {
			c.logger.Error(ctx, "dh: enterprise request failed",
				observability.String("method", method),
				observability.String("url", fullURL),
				observability.Err(err))
		}
		return err
	}

	if c.logger != nil {
		c.logger.Debug(ctx, "dh: enterprise response",
			observability.Int("status_code", resp.StatusCode),
			observability.Int("body_bytes", len(resp.Body)))
	}

	if dest != nil {
		if err := json.Unmarshal(resp.Body, dest); err != nil {
			c.recordHealth(false)
			return &httpx.RequestError{Phase: httpx.PhaseResponse, Uncertain: true,
				Err: apperrors.ProviderInvalidResponse(providerName, err)}
		}
	}
	c.recordHealth(true)
	return nil
}

func (c *Client) postEnterprise(ctx context.Context, fullURL string, body any, dest any) error {
	return c.doEnterprise(ctx, "POST", fullURL, body, dest)
}

func (c *Client) patchEnterprise(ctx context.Context, fullURL string, body any, dest any, extraHeaders ...map[string]string) error {
	return c.doEnterprise(ctx, "PATCH", fullURL, body, dest, extraHeaders...)
}

func (c *Client) deleteEnterprise(ctx context.Context, fullURL string, body any, dest any) error {
	return c.doEnterprise(ctx, "DELETE", fullURL, body, dest)
}

// currentPSAKey returns the current PSA API key and its 1-based position,
// skipping keys spent for the UTC day, or ("", 0) when none is usable.
func (c *Client) currentPSAKey(ctx context.Context) (string, int) {
	c.psaMu.Lock()
	defer c.psaMu.Unlock()
	for c.psaKeyIndex < len(c.psaKeys) {
		if !c.quota.Spent(ctx, c.psaKeyIndex+1) {
			return c.psaKeys[c.psaKeyIndex], c.psaKeyIndex + 1
		}
		c.psaKeyIndex++
	}
	return "", 0
}

// RotatePSAKey advances to the next PSA API key. Returns true if a usable key
// remains, false once every key was tried or is spent for the day.
func (c *Client) RotatePSAKey() bool {
	c.psaMu.Lock()
	if len(c.psaKeys) <= 1 {
		c.psaMu.Unlock()
		return false
	}
	c.psaKeyIndex++
	c.psaMu.Unlock()
	key, _ := c.currentPSAKey(context.Background())
	return key != ""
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
	if pos == 0 {
		return
	}
	status := 200
	if err != nil {
		status = 0
		var upstream *httpx.UpstreamError
		if goerrors.As(err, &upstream) {
			status = upstream.StatusCode
		}
		if msg == "" {
			msg = err.Error()
		}
	}
	c.quota.Record(ctx, route, pos, status, msg, time.Since(start))
	if psaquota.IsDailyLimit(msg) {
		c.quota.MarkSpent(ctx, pos)
	}
}

// ResetPSAKeyRotation resets the key index to the first key.
func (c *Client) ResetPSAKeyRotation() {
	c.psaMu.Lock()
	defer c.psaMu.Unlock()
	c.psaKeyIndex = 0
}

// PSAKeyRotator can rotate PSA API keys when rate limited.
type PSAKeyRotator interface {
	RotatePSAKey() bool
	ResetPSAKeyRotation()
}

// IsPSARateLimitError returns true if the error indicates DH's cert resolution
// hit a PSA API rate limit. These errors are returned as HTTP 422 and can be
// resolved by rotating to a different PSA API key.
func IsPSARateLimitError(err error) bool {
	if err == nil {
		return false
	}
	var upstream *httpx.UpstreamError
	if goerrors.As(err, &upstream) && upstream.StatusCode == 422 &&
		(IsPSARateLimitMessage(upstream.Message) || IsPSARateLimitMessage(upstream.Body)) {
		return true
	}
	return IsPSARateLimitMessage(err.Error())
}

// IsPSARateLimitMessage reports whether a free-form error/reason string from
// DH indicates a PSA rate-limit condition. psa_import returns rate-limit
// reasons in the per-cert result.error field, and DH does not always set the
// rate_limited flag — "Daily PSA API limit reached" arrives with
// resolution=psa_error and rate_limited=false. Callers in those paths must
// rotate keys on these strings, not just on the boolean flag.
func IsPSARateLimitMessage(msg string) bool {
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "psa api rate limit") ||
		strings.Contains(lower, "daily limit reached") ||
		strings.Contains(lower, "daily psa api limit")
}

// ErrPSAKeysExhausted is returned by UpdateInventoryWithRotation when all
// configured PSA API keys have been rotated through without success. The
// wrapped cause is the final underlying DH error.
var ErrPSAKeysExhausted = goerrors.New("dh: PSA keys exhausted")

// IsPSAAuthError returns true when err is a provider-level auth failure
// (HTTP 401 or 403) surfaced through httpx as apperrors.ErrCodeProviderAuth.
//
// Strictly, this predicate cannot distinguish a rejected X-PSA-API-Key from a
// rejected DH enterprise Bearer token — both surface as ErrCodeProviderAuth.
// UpdateInventoryWithRotation is only invoked from the listing path where the
// PSA header is present, so auth errors there are overwhelmingly PSA-side.
// If the enterprise Bearer is ever revoked, rotation will cycle through all
// PSA keys and return ErrPSAKeysExhausted wrapping the underlying auth error;
// the wrapped cause lets callers disambiguate by inspecting the error body.
func IsPSAAuthError(err error) bool {
	return apperrors.HasErrorCode(err, apperrors.ErrCodeProviderAuth)
}

// UpdateInventoryWithRotation calls doUpdate, rotating PSA API keys on 401
// auth errors and 422 PSA rate-limit errors. rotateFn should be nil when
// the caller doesn't support key rotation (in which case this helper reduces
// to a plain doUpdate call). On exhaustion, returns ErrPSAKeysExhausted
// wrapping the final underlying error.
func UpdateInventoryWithRotation(
	ctx context.Context,
	inventoryID int,
	update InventoryUpdate,
	doUpdate func(context.Context, int, InventoryUpdate) (*InventoryResult, error),
	rotateFn func() bool,
	logger observability.Logger,
	logPrefix string,
) (*InventoryResult, error) {
	resp, err := doUpdate(ctx, inventoryID, update)
	if err == nil || rotateFn == nil {
		return resp, err
	}

	for IsPSAAuthError(err) || IsPSARateLimitError(err) {
		if !rotateFn() {
			return nil, fmt.Errorf("%w: %w", ErrPSAKeysExhausted, err)
		}
		logger.Info(ctx, logPrefix+": PSA key rejected, rotated to next key",
			observability.Int("inventory_id", inventoryID))
		resp, err = doUpdate(ctx, inventoryID, update)
		if err == nil {
			return resp, nil
		}
	}

	return nil, err
}

// ResolveCertWithRotation calls resolve, rotating PSA API keys on rate limit errors.
// rotateFn should be nil when the resolver doesn't support key rotation.
func ResolveCertWithRotation(
	ctx context.Context,
	req CertResolveRequest,
	resolve func(context.Context, CertResolveRequest) (*CertResolution, error),
	rotateFn func() bool,
	logger observability.Logger,
	logPrefix string,
) (*CertResolution, error) {
	resp, err := resolve(ctx, req)
	if err == nil || rotateFn == nil {
		return resp, err
	}

	for IsPSARateLimitError(err) {
		if !rotateFn() {
			return nil, err
		}
		logger.Info(ctx, logPrefix+": PSA key rate limited, rotated to next key",
			observability.String("cert", req.CertNumber))
		resp, err = resolve(ctx, req)
		if err == nil {
			return resp, nil
		}
	}

	return nil, err
}

// parsePSAKeys splits a comma-separated key string into trimmed, non-empty keys.
func parsePSAKeys(raw string) []string {
	var keys []string
	for _, k := range strings.Split(raw, ",") {
		k = strings.TrimSpace(k)
		if k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

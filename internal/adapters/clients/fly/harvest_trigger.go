// Package fly contains narrowly scoped Fly.io platform adapters.
package fly

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/guarzo/slabledger/internal/domain/observability"
)

const (
	defaultMachinesURL = "https://api.machines.dev"
	triggerTimeout     = 10 * time.Second
	triggerCooldown    = 5 * time.Minute
)

// HarvestTrigger starts the single machine belonging to a PSA harvester app.
// It deliberately does not create machines or retry failed harvests.
type HarvestTrigger struct {
	token   string
	app     string
	baseURL string
	client  *http.Client
	logger  observability.Logger
	now     func() time.Time

	mu          sync.Mutex
	lastAttempt time.Time
	lastErr     error
}

// Option customizes a HarvestTrigger.
type Option func(*HarvestTrigger)

// WithBaseURL overrides Fly's Machines API endpoint (used in tests).
func WithBaseURL(url string) Option {
	return func(t *HarvestTrigger) { t.baseURL = strings.TrimRight(url, "/") }
}

// WithHTTPClient overrides the HTTP client used for Fly API calls.
func WithHTTPClient(client *http.Client) Option {
	return func(t *HarvestTrigger) { t.client = client }
}

// WithNow overrides the clock used for trigger coalescing.
func WithNow(now func() time.Time) Option {
	return func(t *HarvestTrigger) { t.now = now }
}

// NewHarvestTrigger builds a start-only behavioral adapter. The token itself is
// an app-scoped Fly deploy token; this code can list and start only the named app.
func NewHarvestTrigger(token, app string, logger observability.Logger, opts ...Option) *HarvestTrigger {
	t := &HarvestTrigger{
		token:   token,
		app:     app,
		baseURL: defaultMachinesURL,
		client:  &http.Client{Timeout: triggerTimeout},
		logger:  logger,
		now:     time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(t)
		}
	}
	return t
}

// Trigger starts the app's one machine when it is stopped. Calls made while a
// request is active or during the cooldown share the prior attempt's outcome.
func (t *HarvestTrigger) Trigger(ctx context.Context) (err error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if !t.lastAttempt.IsZero() && t.now().Sub(t.lastAttempt) < triggerCooldown {
		return t.lastErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	attemptCtx, cancel := context.WithTimeout(ctx, triggerTimeout)
	defer cancel()
	defer func() {
		t.lastAttempt = t.now()
		t.lastErr = err
	}()

	machines, err := t.listMachines(attemptCtx)
	if err != nil {
		return err
	}
	if len(machines) != 1 {
		return fmt.Errorf("fly harvester trigger: expected exactly one machine for %s, got %d", t.app, len(machines))
	}
	machine := machines[0]
	if machineRunning(machine.State) {
		return nil
	}

	status, err := t.startMachine(attemptCtx, machine.ID)
	if err != nil {
		return err
	}
	if status != http.StatusConflict {
		return nil
	}

	// The machine may have won a scheduled start race. A 409 is safe only when
	// a fresh read proves the machine is already running; otherwise fail loud.
	machines, err = t.listMachines(attemptCtx)
	if err != nil {
		return fmt.Errorf("fly harvester trigger: inspect start race: %w", err)
	}
	if len(machines) == 1 && machines[0].ID == machine.ID && machineRunning(machines[0].State) {
		return nil
	}
	return fmt.Errorf("fly harvester trigger: start conflicted and machine did not reach a running state")
}

type machine struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

func machineRunning(state string) bool {
	return state == "started" || state == "starting"
}

func (t *HarvestTrigger) listMachines(ctx context.Context) ([]machine, error) {
	url := t.baseURL + "/v1/apps/" + t.app + "/machines"
	resp, err := t.do(ctx, http.MethodGet, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if err := t.responseError(resp); err != nil {
		return nil, err
	}
	var machines []machine
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&machines); err != nil {
		return nil, fmt.Errorf("fly harvester trigger: decode machines: %w", err)
	}
	return machines, nil
}

func (t *HarvestTrigger) startMachine(ctx context.Context, id string) (int, error) {
	url := t.baseURL + "/v1/apps/" + t.app + "/machines/" + id + "/start"
	resp, err := t.do(ctx, http.MethodPost, url)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusConflict {
		return resp.StatusCode, nil
	}
	if err := t.responseError(resp); err != nil {
		return 0, err
	}
	var result struct {
		Status  string `json:"status"`
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&result); err != nil && err != io.EOF {
		return 0, fmt.Errorf("fly harvester trigger: decode start response: %w", err)
	}
	if result.Status == "error" || result.Error != "" {
		return 0, fmt.Errorf("fly harvester trigger: start returned an error status")
	}
	return resp.StatusCode, nil
}

func (t *HarvestTrigger) do(ctx context.Context, method, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, fmt.Errorf("fly harvester trigger: build %s request: %w", method, err)
	}
	req.Header.Set("Authorization", "Bearer "+t.token)
	req.Header.Set("Accept", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fly harvester trigger: %s: %w", method, err)
	}
	return resp, nil
}

func (t *HarvestTrigger) responseError(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return fmt.Errorf("fly harvester trigger: HTTP %d", resp.StatusCode)
}

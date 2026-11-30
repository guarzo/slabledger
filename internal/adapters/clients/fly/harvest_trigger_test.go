package fly

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guarzo/slabledger/internal/domain/observability"
)

func TestHarvestTrigger(t *testing.T) {
	tests := []struct {
		name         string
		machines     string
		startStatus  int
		startBody    string
		raceMachines []string
		wantErr      bool
		wantList     int32
		wantStart    int32
	}{
		{name: "starts one stopped machine", machines: `[{"id":"m1","state":"stopped"}]`, startStatus: http.StatusOK, wantList: 1, wantStart: 1},
		{name: "running machine needs no start", machines: `[{"id":"m1","state":"started"}]`, wantList: 1},
		{name: "starting machine needs no start", machines: `[{"id":"m1","state":"starting"}]`, wantList: 1},
		{name: "no machines is refused", machines: `[]`, wantErr: true, wantList: 1},
		{name: "multiple machines are refused", machines: `[{"id":"m1","state":"stopped"},{"id":"m2","state":"stopped"}]`, wantErr: true, wantList: 1},
		{name: "list failure is returned", machines: `FlyV1 secret-value`, startStatus: http.StatusInternalServerError, wantErr: true, wantList: 1},
		{name: "start failure is returned", machines: `[{"id":"m1","state":"stopped"}]`, startStatus: http.StatusBadGateway, wantErr: true, wantList: 1, wantStart: 1},
		{name: "2xx start payload error is returned", machines: `[{"id":"m1","state":"stopped"}]`, startStatus: http.StatusOK, startBody: `{"status":"error","message":"secret"}`, wantErr: true, wantList: 1, wantStart: 1},
		{name: "409 race becomes started", machines: `[{"id":"m1","state":"stopped"}]`, startStatus: http.StatusConflict, raceMachines: []string{`[{"id":"m1","state":"started"}]`}, wantList: 2, wantStart: 1},
		{name: "409 race becomes starting", machines: `[{"id":"m1","state":"stopped"}]`, startStatus: http.StatusConflict, raceMachines: []string{`[{"id":"m1","state":"starting"}]`}, wantList: 2, wantStart: 1},
		{name: "409 race remains stopped", machines: `[{"id":"m1","state":"stopped"}]`, startStatus: http.StatusConflict, raceMachines: []string{`[{"id":"m1","state":"stopped"}]`}, wantErr: true, wantList: 2, wantStart: 1},
		{name: "409 race does not trust another machine", machines: `[{"id":"m1","state":"stopped"}]`, startStatus: http.StatusConflict, raceMachines: []string{`[{"id":"m2","state":"started"}]`}, wantErr: true, wantList: 2, wantStart: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var lists atomic.Int32
			var starts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer FlyV1 secret-value" {
					t.Errorf("Authorization = %q", got)
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/v1/apps/slabledger-psa-harvest/machines":
					call := lists.Add(1)
					body := tt.machines
					if call > 1 && len(tt.raceMachines) >= int(call-1) {
						body = tt.raceMachines[call-2]
					}
					if strings.Contains(body, "secret-value") {
						http.Error(w, body, http.StatusInternalServerError)
						return
					}
					_, _ = w.Write([]byte(body))
				case r.Method == http.MethodPost && r.URL.Path == "/v1/apps/slabledger-psa-harvest/machines/m1/start":
					starts.Add(1)
					w.WriteHeader(tt.startStatus)
					body := tt.startBody
					if body == "" && tt.startStatus == http.StatusOK {
						body = `{"previous_state":"stopped"}`
					}
					if body == "" {
						body = `{"error":"FlyV1 secret-value refused"}`
					}
					_, _ = w.Write([]byte(body))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			trigger := NewHarvestTrigger("FlyV1 secret-value", "slabledger-psa-harvest", observability.NewNoopLogger(), WithBaseURL(server.URL))
			err := trigger.Trigger(t.Context())
			if (err != nil) != tt.wantErr {
				t.Fatalf("Trigger() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "FlyV1") {
				t.Fatalf("Trigger() leaked token in error: %v", err)
			}
			if got := lists.Load(); got != tt.wantList {
				t.Fatalf("list calls = %d, want %d", got, tt.wantList)
			}
			if got := starts.Load(); got != tt.wantStart {
				t.Fatalf("start calls = %d, want %d", got, tt.wantStart)
			}
		})
	}
}

func TestHarvestTriggerCoalescesConcurrentAndRecentAttempts(t *testing.T) {
	var lists atomic.Int32
	var starts atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			lists.Add(1)
			_, _ = w.Write([]byte(`[{"id":"m1","state":"stopped"}]`))
		case http.MethodPost:
			starts.Add(1)
			select {
			case <-entered:
			default:
				close(entered)
			}
			<-release
		default:
			t.Errorf("unexpected method %s", r.Method)
		}
	}))
	defer server.Close()

	trigger := NewHarvestTrigger("token", "slabledger-psa-harvest", observability.NewNoopLogger(), WithBaseURL(server.URL))
	const callers = 12
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for range callers {
		go func() {
			defer wg.Done()
			errs <- trigger.Trigger(t.Context())
		}()
	}
	<-entered
	close(release)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Trigger() error: %v", err)
		}
	}
	if lists.Load() != 1 || starts.Load() != 1 {
		t.Fatalf("concurrent calls made list/start %d/%d, want 1/1", lists.Load(), starts.Load())
	}
	if err := trigger.Trigger(t.Context()); err != nil {
		t.Fatalf("cooldown Trigger() error: %v", err)
	}
	if lists.Load() != 1 || starts.Load() != 1 {
		t.Fatalf("cooldown triggered another list/start %d/%d", lists.Load(), starts.Load())
	}
}

func TestHarvestTriggerSharesRecentFailureWithoutRetrying(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "fly unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	trigger := NewHarvestTrigger("token", "app", observability.NewNoopLogger(), WithBaseURL(server.URL))
	first := trigger.Trigger(t.Context())
	second := trigger.Trigger(t.Context())
	if first == nil || second == nil {
		t.Fatalf("Trigger errors = %v / %v, want shared failure", first, second)
	}
	if first.Error() != second.Error() {
		t.Fatalf("second error %q does not match first %q", second, first)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestHarvestTriggerHonorsCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()

	trigger := NewHarvestTrigger("token", "slabledger-psa-harvest", observability.NewNoopLogger(), WithBaseURL(server.URL))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := trigger.Trigger(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Trigger() error = %v, want context.Canceled", err)
	}
}

func TestHarvestTriggerErrorBoundsResponseBody(t *testing.T) {
	body := strings.Repeat("x", 2048)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, body, http.StatusInternalServerError)
	}))
	defer server.Close()

	trigger := NewHarvestTrigger("token", "app", observability.NewNoopLogger(), WithBaseURL(server.URL))
	err := trigger.Trigger(t.Context())
	if err == nil {
		t.Fatal("Trigger() error = nil")
	}
	if got := len(err.Error()); got > 800 {
		t.Fatalf("error length = %d, want bounded error; %q", got, err.Error())
	}
	if !strings.Contains(err.Error(), fmt.Sprint(http.StatusInternalServerError)) {
		t.Fatalf("error %q omits status", err)
	}
}

func TestHarvestTriggerCooldownMeasuredAfterAttempt(t *testing.T) {
	now := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		now = now.Add(6 * time.Minute)
		_, _ = w.Write([]byte(`[{"id":"m1","state":"started"}]`))
	}))
	defer server.Close()

	trigger := NewHarvestTrigger("token", "app", observability.NewNoopLogger(), WithBaseURL(server.URL), WithNow(func() time.Time { return now }))
	if err := trigger.Trigger(t.Context()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * time.Minute)
	if err := trigger.Trigger(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls inside cooldown = %d, want 1", calls.Load())
	}
	now = now.Add(2 * time.Minute)
	if err := trigger.Trigger(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls after cooldown = %d, want 2", calls.Load())
	}
}

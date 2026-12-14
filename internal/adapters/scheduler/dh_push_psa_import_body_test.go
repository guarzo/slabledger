package scheduler

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// TestDHPushPSAImportBodySendsOnlyLanguage checks the request the coordinated
// push sends to DH. Name, set, number and year are PSA's own label text; sent
// as overrides they made DH reject certs whose catalog card reads differently.
func TestDHPushPSAImportBodySendsOnlyLanguage(t *testing.T) {
	tests := []struct {
		name     string
		card     inventory.Purchase
		wantBody string
	}{
		{
			name:     "english card sends no overrides",
			card:     inventory.Purchase{CardName: "LUGIA", SetName: "30C", CardNumber: "149", CardYear: "2026"},
			wantBody: `{"items":[{"cert_number":"181839015","cost_basis_cents":1000,"status":"in_stock"}]}`,
		},
		{
			name:     "inferred language is the only override",
			card:     inventory.Purchase{CardName: "PIKACHU", SetName: "Pokemon Japanese Promo", CardNumber: "25", CardYear: "2020"},
			wantBody: `{"items":[{"cert_number":"181839015","cost_basis_cents":1000,"status":"in_stock","overrides":{"language":"japanese"}}]}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			received := "2026-12-13 03:42:00Z"
			card := tt.card
			card.ID, card.CampaignID, card.CertNumber, card.Grader = "p1", "c1", "181839015", "PSA"
			card.BuyCostCents, card.DHPushStatus, card.ReceivedAt = 1000, inventory.DHPushStatusPending, &received

			scope := &mocks.PurchaseMutationScopeMock{WithPurchaseMutationFn: func(c context.Context, _ string, fn func(context.Context) error) error { return fn(c) }}
			guards := &mocks.DHMutationGuardsMock{GetReturnStateFn: func(context.Context, string) (*inventory.ConfirmedReturnState, error) {
				cp := card
				return &inventory.ConfirmedReturnState{Purchase: &cp}, nil
			}}
			repo := &mocks.ConfirmedReturnRepositoryMock{
				PrepareDHMutationFn: func(_ context.Context, id string, r inventory.DHMutationRequest) (*inventory.DHMutationAttempt, error) {
					return &inventory.DHMutationAttempt{ID: id + "-attempt", CapturedPurchaseID: id, Kind: r.Kind, Phase: r.Phase, PayloadIdentity: r.PayloadIdentity}, nil
				},
				SettleDHMutationFn: func(context.Context, string, *inventory.DHMutationAttempt, inventory.DHMutationSettlement) error {
					return nil
				},
			}
			var body string
			importer := &mocks.DHPSAImportRotatorMock{KeysLeft: 1}
			importer.PSAImportFn = func(_ context.Context, items []dh.PSAImportItem) (*dh.PSAImportResponse, error) {
				b, err := json.Marshal(struct {
					Items []dh.PSAImportItem `json:"items"`
				}{items})
				if err != nil {
					t.Fatal(err)
				}
				body = string(b)
				return &dh.PSAImportResponse{Success: true, Results: []dh.PSAImportResult{{CertNumber: items[0].CertNumber, Resolution: dh.PSAImportStatusMatched, DHInventoryID: 77, DHCardID: 54851}}}, nil
			}
			reader := &mocks.PurchaseRepositoryMock{
				GetPurchaseFn: func(context.Context, string) (*inventory.Purchase, error) { cp := card; return &cp, nil },
				GetPurchasesByDHPushStatusFn: func(context.Context, string, int) ([]inventory.Purchase, error) {
					return []inventory.Purchase{card}, nil
				},
			}
			var mapped []string
			saver := &mocks.DHCardIDSaverMock{SaveExternalIDFn: func(_ context.Context, name, set, number, _, id string) error {
				mapped = append(mapped, name+"|"+set+"|"+number+"="+id)
				return nil
			}}
			s := NewDHPushScheduler(reader, &mocks.MockDHPushStatusUpdater{}, importer, &mocks.MockDHFieldsUpdater{}, saver, mocks.NewMockLogger(), DHPushConfig{},
				WithDHPushMutationCoordinator(inventory.NewDHMutationCoordinator(scope, repo), scope, guards, reader),
				WithDHPushConfigLoader(&mocks.InMemoryCampaignStore{}))

			s.push(context.Background())

			if body != tt.wantBody {
				t.Fatalf("psa_import body = %s\nwant %s", body, tt.wantBody)
			}
			// The card ID mapping is still keyed by our own card fields.
			want := card.CardName + "|" + card.SetName + "|" + card.CardNumber + "=54851"
			if len(mapped) != 1 || mapped[0] != want {
				t.Fatalf("mapping = %v, want [%s]", mapped, want)
			}
		})
	}
}

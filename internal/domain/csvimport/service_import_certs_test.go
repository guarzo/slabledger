package csvimport_test

import (
	"context"
	"math"
	"testing"

	"github.com/guarzo/slabledger/internal/domain/csvimport"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

func seedCertSalePurchases(repo *mocks.InMemoryCampaignStore) {
	campaign := &inventory.Campaign{ID: "camp-1", Name: "Show Campaign", EbayFeePct: 0.1}
	repo.Campaigns["camp-1"] = campaign

	repo.Purchases["purch-1"] = &inventory.Purchase{
		ID: "purch-1", CampaignID: "camp-1", CertNumber: "05442200",
		CardName: "Charizard", BuyCostCents: 10000, PSASourcingFeeCents: 300,
		CLValueCents: 15000, PurchaseDate: "2026-01-01",
	}
	repo.Purchases["purch-2"] = &inventory.Purchase{
		ID: "purch-2", CampaignID: "camp-1", CertNumber: "17979513",
		CardName: "Pikachu", BuyCostCents: 5000, PSASourcingFeeCents: 300,
		CLValueCents: 8000, PurchaseDate: "2026-01-01",
	}
	// already sold
	repo.Purchases["purch-3"] = &inventory.Purchase{
		ID: "purch-3", CampaignID: "camp-1", CertNumber: "6098919001",
		CardName: "Blastoise", BuyCostCents: 8000, PSASourcingFeeCents: 300,
		PurchaseDate: "2026-01-01",
	}
	repo.Sales["sale-3"] = &inventory.Sale{ID: "sale-3", PurchaseID: "purch-3"}
	repo.PurchaseSales["purch-3"] = true
}

func TestImportCertSales_HappyPathWithRounding(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{
		SaleDate:      "2026-03-10",
		SaleChannel:   inventory.SaleChannelEbay,
		NegotiatedPct: 0.72,
		Items: []csvimport.CertSaleItem{
			{CertNumber: "05442200", TheirCompCents: 10000}, // 10000*0.72=7200
			{CertNumber: "17979513", TheirCompCents: 5001},  // 5001*0.72=3600.72 -> round to 3601
		},
	}

	result, err := svc.ImportCertSales(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.Matched) != 2 {
		t.Fatalf("matched: got %d, want 2", len(result.Matched))
	}
	byCert := map[string]csvimport.CertSaleMatch{}
	for _, m := range result.Matched {
		byCert[m.CertNumber] = m
	}
	if got := byCert["05442200"].SalePriceCents; got != 7200 {
		t.Errorf("salePriceCents for 05442200: got %d, want 7200", got)
	}
	if got := byCert["17979513"].SalePriceCents; got != 3601 {
		t.Errorf("salePriceCents for 17979513: got %d, want 3601 (rounded)", got)
	}
	m := byCert["05442200"]
	if m.ShippingCostCents != 600 || m.ShippingCostSource != inventory.ShippingCostEstimated || m.NetProfitCents != -4420 {
		t.Errorf("preview shipping/profit = %d/%q/%d, want 600/estimated/-4420", m.ShippingCostCents, m.ShippingCostSource, m.NetProfitCents)
	}
	wantTotal := 7200 + 3601
	if result.ComputedTotalCents != wantTotal {
		t.Errorf("computedTotalCents: got %d, want %d", result.ComputedTotalCents, wantTotal)
	}
	if result.ReconcileDeltaCents != 0 {
		t.Errorf("reconcileDeltaCents: got %d, want 0 (no TotalReceivedCents supplied)", result.ReconcileDeltaCents)
	}
}

func TestImportCertSales_PctOutOfRange(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	for _, pct := range []float64{0, -0.1, 1.01, 72} {
		req := csvimport.CertSaleImportRequest{
			SaleDate: "2026-03-10", SaleChannel: inventory.SaleChannelEbay,
			NegotiatedPct: pct,
			Items:         []csvimport.CertSaleItem{{CertNumber: "05442200", TheirCompCents: 10000}},
		}
		if _, err := svc.ImportCertSales(context.Background(), req); err == nil {
			t.Errorf("pct %v: expected error, got nil", pct)
		}
	}
}

func TestImportCertSales_MissingSaleDate(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{
		NegotiatedPct: 0.72,
		Items:         []csvimport.CertSaleItem{{CertNumber: "05442200", TheirCompCents: 10000}},
	}
	if _, err := svc.ImportCertSales(context.Background(), req); err == nil {
		t.Error("expected error for missing sale date")
	}
}

func TestImportCertSales_EmptyItems(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{SaleDate: "2026-03-10", NegotiatedPct: 0.72}
	if _, err := svc.ImportCertSales(context.Background(), req); err == nil {
		t.Error("expected error for empty items")
	}
}

func TestImportCertSales_AlreadySold(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{
		SaleDate: "2026-03-10", NegotiatedPct: 0.72,
		Items: []csvimport.CertSaleItem{{CertNumber: "6098919001", TheirCompCents: 10000}},
	}
	result, err := svc.ImportCertSales(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.AlreadySold) != 1 || result.AlreadySold[0].CertNumber != "6098919001" {
		t.Fatalf("alreadySold: got %+v", result.AlreadySold)
	}
	if len(result.Matched) != 0 {
		t.Errorf("matched: got %d, want 0", len(result.Matched))
	}
}

func TestImportCertSales_NotFound(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{
		SaleDate: "2026-03-10", NegotiatedPct: 0.72,
		Items: []csvimport.CertSaleItem{{CertNumber: "00000000", TheirCompCents: 10000}},
	}
	result, err := svc.ImportCertSales(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.NotFound) != 1 || result.NotFound[0].CertNumber != "00000000" {
		t.Fatalf("notFound: got %+v", result.NotFound)
	}
}

func TestImportCertSales_InvalidComp(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{
		SaleDate: "2026-03-10", NegotiatedPct: 0.72,
		Items: []csvimport.CertSaleItem{{CertNumber: "05442200", TheirCompCents: 0}},
	}
	result, err := svc.ImportCertSales(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.NotFound) != 1 || result.NotFound[0].Reason != "invalid_comp" {
		t.Fatalf("notFound: got %+v", result.NotFound)
	}
}

func TestImportCertSales_ReconcileDelta(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{
		SaleDate: "2026-03-10", NegotiatedPct: 0.72,
		TotalReceivedCents: 7000, // computed will be 7200
		Items:              []csvimport.CertSaleItem{{CertNumber: "05442200", TheirCompCents: 10000}},
	}
	result, err := svc.ImportCertSales(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.ReconcileDeltaCents != 200 {
		t.Errorf("reconcileDeltaCents: got %d, want 200", result.ReconcileDeltaCents)
	}
}

func TestImportCertSales_NearDuplicateCerts(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	req := csvimport.CertSaleImportRequest{
		SaleDate: "2026-03-10", NegotiatedPct: 0.72,
		Items: []csvimport.CertSaleItem{
			{CertNumber: "05442200", TheirCompCents: 10000},
			{CertNumber: "05442201", TheirCompCents: 9000}, // equal length, 1 digit different from above
			{CertNumber: "6098919001", TheirCompCents: 4000},
			{CertNumber: "609891900", TheirCompCents: 4000}, // one shorter (deletion) vs above
		},
	}
	result, err := svc.ImportCertSales(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]bool{"05442200": true, "05442201": true, "6098919001": true, "609891900": true}
	if len(result.NearDuplicateCerts) != len(want) {
		t.Fatalf("nearDuplicateCerts: got %v, want 4 entries covering %v", result.NearDuplicateCerts, want)
	}
	for _, c := range result.NearDuplicateCerts {
		if !want[c] {
			t.Errorf("unexpected cert in nearDuplicateCerts: %q", c)
		}
	}
}

func TestImportCertSales_NoFalsePositiveNearDuplicates(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	// Every pair here is genuinely distinct: no two certs are within edit
	// distance 1 of each other (verified by hand below). A stub that flags
	// every submitted cert unconditionally must fail this test. Two pairs
	// are deliberately placed right at the boundary of "not quite a near
	// duplicate," so a threshold that drifts from 1 to 2 also gets caught:
	//
	//   05442200 vs 17979513: same length, 8 substitutions apart
	//   05442200 vs 00000000: same length, 5 substitutions apart
	//   17979513 vs 00000000: same length, 8 substitutions apart
	//   6098919001 vs the 8-digit certs: length differs by 2, never within 1
	//   12345678 vs 12345600: same length, exactly 2 substitutions apart
	//     (positions 6,7: "78" vs "00") — one past the edit-distance-1 line
	//   2222222 vs 22292225: lengths differ by 1, but not a clean single
	//     insertion — deleting the inserted '9' from 22292225 still leaves a
	//     trailing digit ('5') that 2222222 doesn't have, so it takes two
	//     edits (an insertion and a substitution), not one
	req := csvimport.CertSaleImportRequest{
		SaleDate: "2026-03-10", NegotiatedPct: 0.72,
		Items: []csvimport.CertSaleItem{
			{CertNumber: "05442200", TheirCompCents: 10000},
			{CertNumber: "17979513", TheirCompCents: 5000},
			{CertNumber: "00000000", TheirCompCents: 3000},
			{CertNumber: "6098919001", TheirCompCents: 4000},
			{CertNumber: "12345678", TheirCompCents: 2000},
			{CertNumber: "12345600", TheirCompCents: 2000},
			{CertNumber: "2222222", TheirCompCents: 1000},
			{CertNumber: "22292225", TheirCompCents: 1000},
		},
	}
	result, err := svc.ImportCertSales(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(result.NearDuplicateCerts) != 0 {
		t.Fatalf("nearDuplicateCerts: got %v, want none — all submitted certs are genuinely distinct", result.NearDuplicateCerts)
	}
}

var _ = math.Round // silence unused import if edits above ever drop the direct use

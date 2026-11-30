package csvimport_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/guarzo/slabledger/internal/domain/csvimport"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	"github.com/guarzo/slabledger/internal/testutil/mocks"
)

// newOrdersImportService builds an import service straight over the shared
// in-memory store. The orders paths seed purchases directly and never reach back
// through inventory.IntakeSupportService, so unlike the PSA import tests these
// need no inventory service wired alongside.
func newOrdersImportService(repo *mocks.InMemoryCampaignStore, idGen func() string) csvimport.Service {
	return csvimport.NewService(csvimport.Deps{
		Campaigns: repo,
		Purchases: repo,
		Sales:     repo,
		Finance:   repo,
		IDGen:     idGen,
	})
}

func TestImportOrdersSales(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()

	// Set up a campaign and purchases
	campaign := &inventory.Campaign{ID: "camp-1", Name: "Test Campaign", EbayFeePct: 0.1235}
	repo.Campaigns["camp-1"] = campaign

	repo.Purchases["purch-1"] = &inventory.Purchase{
		ID:                  "purch-1",
		CampaignID:          "camp-1",
		CertNumber:          "111111",
		CardName:            "Charizard",
		BuyCostCents:        10000,
		PSASourcingFeeCents: 300,
		GradeValue:          9,
		PurchaseDate:        "2026-01-01",
	}
	repo.Purchases["purch-2"] = &inventory.Purchase{
		ID:                  "purch-2",
		CampaignID:          "camp-1",
		CertNumber:          "222222",
		CardName:            "Pikachu",
		BuyCostCents:        5000,
		PSASourcingFeeCents: 300,
		GradeValue:          10,
		PurchaseDate:        "2026-01-01",
	}
	// purch-3 already sold
	repo.Purchases["purch-3"] = &inventory.Purchase{
		ID:                  "purch-3",
		CampaignID:          "camp-1",
		CertNumber:          "333333",
		CardName:            "Blastoise",
		BuyCostCents:        8000,
		PSASourcingFeeCents: 300,
		GradeValue:          8,
		PurchaseDate:        "2026-01-01",
	}
	repo.Sales["sale-3"] = &inventory.Sale{ID: "sale-3", PurchaseID: "purch-3"}
	repo.PurchaseSales["purch-3"] = true

	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	rows := []csvimport.OrdersExportRow{
		{CertNumber: "111111", Date: "2026-03-10", SalesChannel: inventory.SaleChannelEbay, ProductTitle: "Charizard PSA 9", UnitPrice: 200.00},
		{CertNumber: "333333", Date: "2026-03-11", SalesChannel: inventory.SaleChannelEbay, ProductTitle: "Blastoise PSA 8", UnitPrice: 150.00},
		{CertNumber: "999999", Date: "2026-03-12", SalesChannel: inventory.SaleChannelWebsite, ProductTitle: "Unknown PSA 10", UnitPrice: 50.00},
	}

	result, err := svc.ImportOrdersSales(context.Background(), rows)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// 1 matched (cert 111111)
	if len(result.Matched) != 1 {
		t.Fatalf("matched: got %d, want 1", len(result.Matched))
	}
	m := result.Matched[0]
	if m.CertNumber != "111111" {
		t.Errorf("matched cert: got %q, want 111111", m.CertNumber)
	}
	if m.PurchaseID != "purch-1" {
		t.Errorf("matched purchaseID: got %q, want purch-1", m.PurchaseID)
	}
	if m.SalePriceCents != 20000 {
		t.Errorf("matched salePriceCents: got %d, want 20000", m.SalePriceCents)
	}
	// eBay fee: 12.35% of 20000 = 2470
	if m.SaleFeeCents != 2470 {
		t.Errorf("matched saleFeeCents: got %d, want 2470", m.SaleFeeCents)
	}
	if m.ShippingCostCents != 600 || m.ShippingCostSource != inventory.ShippingCostEstimated {
		t.Errorf("matched shipping: got %d/%q, want 600/estimated", m.ShippingCostCents, m.ShippingCostSource)
	}
	// Net: 20000 - 10000 - 300 - 2470 - 600 = 6630
	if m.NetProfitCents != 6630 {
		t.Errorf("matched netProfit: got %d, want 6630", m.NetProfitCents)
	}

	// 1 already sold (cert 333333)
	if len(result.AlreadySold) != 1 {
		t.Fatalf("alreadySold: got %d, want 1", len(result.AlreadySold))
	}
	if result.AlreadySold[0].CertNumber != "333333" {
		t.Errorf("alreadySold cert: got %q, want 333333", result.AlreadySold[0].CertNumber)
	}

	// 1 not found (cert 999999)
	if len(result.NotFound) != 1 {
		t.Fatalf("notFound: got %d, want 1", len(result.NotFound))
	}
	if result.NotFound[0].CertNumber != "999999" {
		t.Errorf("notFound cert: got %q, want 999999", result.NotFound[0].CertNumber)
	}
}

func TestImportEbayOrdersSales_PreviewsShipping(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	seedCertSalePurchases(repo)
	repo.Purchases["purch-1"].Grader = "PSA"
	svc := newOrdersImportService(repo, func() string { return "gen-id" })
	defer svc.Close()

	result, err := svc.ImportEbayOrdersSales(context.Background(), []csvimport.EbayOrderRow{{CertNumber: "05442200", SalePriceCents: 21000}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Matched) != 1 {
		t.Fatalf("matched %d rows, want 1", len(result.Matched))
	}
	m := result.Matched[0]
	if m.ShippingCostCents != 1600 || m.ShippingCostSource != inventory.ShippingCostEstimated || m.NetProfitCents != 7000 {
		t.Errorf("preview shipping/profit = %d/%q/%d, want 1600/estimated/7000", m.ShippingCostCents, m.ShippingCostSource, m.NetProfitCents)
	}
}

func TestConfirmOrdersSales(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()

	campaign := &inventory.Campaign{ID: "camp-1", Name: "Test Campaign", EbayFeePct: 0.1235}
	repo.Campaigns["camp-1"] = campaign

	repo.Purchases["purch-1"] = &inventory.Purchase{
		ID:                  "purch-1",
		CampaignID:          "camp-1",
		CertNumber:          "111111",
		CardName:            "Charizard",
		BuyCostCents:        10000,
		PSASourcingFeeCents: 300,
		GradeValue:          9,
		PurchaseDate:        "2026-01-01",
	}

	idCounter := 0
	svc := newOrdersImportService(repo, func() string {
		idCounter++
		return fmt.Sprintf("sale-%d", idCounter)
	})
	defer svc.Close()

	items := []csvimport.OrdersConfirmItem{
		{PurchaseID: "purch-1", SaleChannel: inventory.SaleChannelEbay, SaleDate: "2026-03-10", SalePriceCents: 20000},
		{PurchaseID: "purch-bad", SaleChannel: inventory.SaleChannelEbay, SaleDate: "2026-03-10", SalePriceCents: 5000},
	}

	result, err := svc.ConfirmOrdersSales(context.Background(), items)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Created != 1 {
		t.Errorf("created: got %d, want 1", result.Created)
	}
	if result.Failed != 1 {
		t.Errorf("failed: got %d, want 1", result.Failed)
	}

	// Verify the sale was actually created
	s := repo.Sales["sale-1"]
	if s == nil {
		t.Fatal("expected sale-1 to exist in repo")
	}
	if s.NetProfitCents != 6630 || s.ShippingCostCents != 600 || s.ShippingCostSource != inventory.ShippingCostEstimated {
		t.Errorf("confirmed profit/shipping = %d/%d/%q, want 6630/600/estimated", s.NetProfitCents, s.ShippingCostCents, s.ShippingCostSource)
	}
}

func TestConfirmOrdersSales_UpdatesDHStatusForInventoriedItems(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	campaign := &inventory.Campaign{ID: "camp-1", Name: "Test Campaign", EbayFeePct: 0.1235}
	repo.Campaigns["camp-1"] = campaign

	// Purchase with DH state (DHInventoryID != 0)
	repo.Purchases["purch-dh"] = &inventory.Purchase{
		ID:            "purch-dh",
		CampaignID:    "camp-1",
		CertNumber:    "111111",
		CardName:      "Charizard",
		BuyCostCents:  10000,
		GradeValue:    9,
		PurchaseDate:  "2026-01-01",
		DHStatus:      inventory.DHStatusListed,
		DHInventoryID: 12345,
		DHCardID:      54321,
		DHCertStatus:  "verified",
	}

	idCounter := 0
	svc := newOrdersImportService(repo, func() string {
		idCounter++
		return fmt.Sprintf("sale-%d", idCounter)
	})
	defer svc.Close()

	items := []csvimport.OrdersConfirmItem{
		{PurchaseID: "purch-dh", SaleChannel: inventory.SaleChannelEbay, SaleDate: "2026-03-10", SalePriceCents: 20000},
	}

	result, err := svc.ConfirmOrdersSales(context.Background(), items)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Created != 1 {
		t.Errorf("created: got %d, want 1", result.Created)
	}

	// Verify the purchase's DHStatus was updated to "sold"
	p := repo.Purchases["purch-dh"]
	if p.DHStatus != inventory.DHStatusSold {
		t.Errorf("purchase DHStatus: got %q, want %q", p.DHStatus, inventory.DHStatusSold)
	}
}

func TestConfirmOrdersSales_SkipsDHStatusForNonInventoriedItems(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	campaign := &inventory.Campaign{ID: "camp-1", Name: "Test Campaign", EbayFeePct: 0.1235}
	repo.Campaigns["camp-1"] = campaign

	// Purchase without DH state (DHInventoryID == 0)
	repo.Purchases["purch-no-dh"] = &inventory.Purchase{
		ID:            "purch-no-dh",
		CampaignID:    "camp-1",
		CertNumber:    "222222",
		CardName:      "Pikachu",
		BuyCostCents:  5000,
		GradeValue:    10,
		PurchaseDate:  "2026-01-01",
		DHStatus:      inventory.DHStatusListed,
		DHInventoryID: 0, // No DH inventory
	}

	idCounter := 0
	svc := newOrdersImportService(repo, func() string {
		idCounter++
		return fmt.Sprintf("sale-%d", idCounter)
	})
	defer svc.Close()

	items := []csvimport.OrdersConfirmItem{
		{PurchaseID: "purch-no-dh", SaleChannel: inventory.SaleChannelEbay, SaleDate: "2026-03-10", SalePriceCents: 10000},
	}

	result, err := svc.ConfirmOrdersSales(context.Background(), items)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if result.Created != 1 {
		t.Errorf("created: got %d, want 1", result.Created)
	}

	// Verify the purchase's DHStatus was NOT changed (still "listed") because DHInventoryID is 0
	p := repo.Purchases["purch-no-dh"]
	if p.DHStatus != inventory.DHStatusListed {
		t.Errorf("purchase DHStatus: got %q, want %q (should not have changed)", p.DHStatus, inventory.DHStatusListed)
	}
}

func TestConfirmOrdersSales_SetsForcedLiquidation(t *testing.T) {
	repo := mocks.NewInMemoryCampaignStore()
	// Seed an invoice due 2026-06-20
	repo.Invoices["inv1"] = &inventory.Invoice{ID: "inv1", DueDate: "2026-06-20"}

	repo.Campaigns["camp-1"] = &inventory.Campaign{ID: "camp-1", Name: "Test", EbayFeePct: 0.1235}
	repo.Purchases["purch-1"] = &inventory.Purchase{
		ID:           "purch-1",
		CampaignID:   "camp-1",
		CertNumber:   "FL100",
		CardName:     "Charizard",
		BuyCostCents: 10000,
		GradeValue:   9,
		PurchaseDate: "2026-05-01",
	}
	repo.Purchases["purch-2"] = &inventory.Purchase{
		ID:           "purch-2",
		CampaignID:   "camp-1",
		CertNumber:   "FL200",
		CardName:     "Pikachu",
		BuyCostCents: 10000,
		GradeValue:   9,
		PurchaseDate: "2026-05-01",
	}

	var idCounter int
	svc := newOrdersImportService(repo, func() string {
		idCounter++
		return fmt.Sprintf("fl-sale-%d", idCounter)
	})
	defer svc.Close()

	items := []csvimport.OrdersConfirmItem{
		// inperson within 6 days of 2026-06-20 → forced
		{PurchaseID: "purch-1", SaleChannel: inventory.SaleChannelInPerson, SalePriceCents: 20000, SaleDate: "2026-06-16"},
		// ebay in same window → not forced
		{PurchaseID: "purch-2", SaleChannel: inventory.SaleChannelEbay, SalePriceCents: 20000, SaleDate: "2026-06-16"},
	}

	result, err := svc.ConfirmOrdersSales(context.Background(), items)
	if err != nil {
		t.Fatalf("ConfirmOrdersSales: %v", err)
	}
	if result.Created != 2 {
		t.Fatalf("expected 2 created, got %d (errors: %v)", result.Created, result.Errors)
	}

	var sale1, sale2 *inventory.Sale
	for _, s := range repo.Sales {
		switch s.PurchaseID {
		case "purch-1":
			sale1 = s
		case "purch-2":
			sale2 = s
		}
	}

	if sale1 == nil {
		t.Fatal("sale for purch-1 not found")
	}
	if !sale1.ForcedLiquidation {
		t.Errorf("purch-1 ForcedLiquidation = false, want true")
	}
	if sale2 == nil {
		t.Fatal("sale for purch-2 not found")
	}
	if sale2.ForcedLiquidation {
		t.Errorf("purch-2 ForcedLiquidation = true, want false")
	}
}

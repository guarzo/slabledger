package main

import (
	"context"

	"github.com/guarzo/slabledger/internal/adapters/clients/cardladder"
	"github.com/guarzo/slabledger/internal/adapters/clients/dh"
	dhlistingadapter "github.com/guarzo/slabledger/internal/adapters/clients/dhlisting"
	flyclient "github.com/guarzo/slabledger/internal/adapters/clients/fly"
	"github.com/guarzo/slabledger/internal/adapters/clients/psaportal"
	"github.com/guarzo/slabledger/internal/adapters/httpserver/handlers"
	"github.com/guarzo/slabledger/internal/adapters/scheduler"
	"github.com/guarzo/slabledger/internal/adapters/storage/postgres"
	"github.com/guarzo/slabledger/internal/domain/arbitrage"
	"github.com/guarzo/slabledger/internal/domain/auth"
	"github.com/guarzo/slabledger/internal/domain/csvimport"
	"github.com/guarzo/slabledger/internal/domain/demand"
	"github.com/guarzo/slabledger/internal/domain/dhlisting"
	"github.com/guarzo/slabledger/internal/domain/dhpricing"
	"github.com/guarzo/slabledger/internal/domain/export"
	"github.com/guarzo/slabledger/internal/domain/finance"
	"github.com/guarzo/slabledger/internal/domain/inventory"
	liquidation "github.com/guarzo/slabledger/internal/domain/liquidation"
	"github.com/guarzo/slabledger/internal/domain/observability"
	"github.com/guarzo/slabledger/internal/domain/portfolio"
	"github.com/guarzo/slabledger/internal/domain/pricing"
	"github.com/guarzo/slabledger/internal/domain/tuning"
	"github.com/guarzo/slabledger/internal/platform/config"
	"github.com/guarzo/slabledger/internal/platform/crypto"
)

// handlerInputs bundles all values needed to construct HTTP handlers and
// assemble the ServerDependencies struct. Every field is set by runServer
// before calling createHandlers.
type handlerInputs struct {
	ReturnStore          *postgres.ConfirmedReturnStore
	MutationCoordinator  *inventory.DHMutationCoordinator
	ConfirmedReturns     handlers.ConfirmedReturnService
	Cfg                  *config.Config
	Logger               observability.Logger
	DB                   *postgres.DB
	PriceProvImpl        pricing.PriceProvider
	PriceRepo            *postgres.DBTracker
	AuthService          auth.Service
	CampaignsService     inventory.Service
	ImportService        csvimport.Service
	ArbitrageService     arbitrage.Service
	DHPriceSyncService   dhpricing.Service
	PortfolioService     portfolio.Service
	TuningService        tuning.Service
	CampaignStore        *postgres.CampaignStore
	FinanceService       finance.Service
	ExportService        export.Service
	PurchaseStore        *postgres.PurchaseStore
	CardIDMappingRepo    *postgres.CardIDMappingRepository
	IntelRepo            *postgres.MarketIntelligenceRepository
	TrajectoryRepo       *postgres.CardPriceTrajectoryRepository
	SuggestionsRepo      *postgres.DHSuggestionsRepository
	DemandRepo           *postgres.DHDemandRepository
	CLClient             *cardladder.Client
	CLStore              *postgres.CardLadderStore
	DHClient             *dh.Client
	DHEventStore         *postgres.DHEventStore
	DHStore              *postgres.DHStore
	SyncStateRepo        *postgres.SyncStateRepository
	SchedulerResult      *scheduler.BuildResult
	PSARowProvider       *psaportal.SnapshotRowProvider
	PSARowsSnapshotStore *postgres.PSAPortalSnapshotStore
	PendingItemsRepo     *postgres.PendingItemsRepository
	DHTombstoneStore     *postgres.DHCardTombstoneStore
}

// handlerOutputs holds the constructed handlers that are also needed post-
// server for graceful shutdown (Wait calls).
type handlerOutputs struct {
	DHHandler *handlers.DHHandler
}

// createHandlers constructs all HTTP handlers, wires scheduler refresh
// callbacks, and assembles the ServerDependencies struct ready for
// startWebServer. Handler construction order follows the route order defined
// in docs/API.md. When adding new handlers, update docs/API.md in the same commit.
//
// This function sits exactly at the funlen budget (262 lines). Adding to it
// requires splitting it first.
func createHandlers(ctx context.Context, in handlerInputs) (ServerDependencies, handlerOutputs) {
	logger := in.Logger

	// Card Ladder handler
	clHandler := buildCardLadderHandler(in)

	// PSA Sync handler (pending items + admin status)
	var psaSyncHandler *handlers.PSASyncHandler
	if in.PendingItemsRepo != nil {
		var refresher handlers.PSASyncRefresher
		if in.SchedulerResult != nil && in.SchedulerResult.PSASync != nil {
			refresher = in.SchedulerResult.PSASync
		}
		var svc handlers.PSASyncPurchaseCreator
		if in.CampaignsService != nil {
			svc = in.CampaignsService
		}
		var snapInfo handlers.PSASnapshotInfo
		if in.PSARowsSnapshotStore != nil {
			snapInfo = in.PSARowsSnapshotStore
		}
		psaSyncHandler = handlers.NewPSASyncHandler(handlers.PSASyncHandlerConfig{
			PendingRepo:  in.PendingItemsRepo,
			Refresher:    refresher,
			Service:      svc,
			SnapshotInfo: snapInfo,
			Interval:     in.Cfg.PSASync.Interval.String(),
			Logger:       logger,
		})
	}

	// Opportunities (arbitrage endpoints)
	var opportunitiesHandler *handlers.OpportunitiesHandler
	if in.ArbitrageService != nil {
		opportunitiesHandler = handlers.NewOpportunitiesHandler(in.ArbitrageService, logger)
	}

	// DH handler (bulk match + intelligence; nil when client is not configured)
	var dhHandler *handlers.DHHandler
	if in.DHClient != nil && in.DHClient.EnterpriseAvailable() {
		var reconcileOpts []dhlisting.ReconcilerOption
		reconcileOpts = append(reconcileOpts, dhlisting.WithReconcileStatusRepairer(in.PurchaseStore), dhlisting.WithReconcileMutationGuards(in.ReturnStore, in.ReturnStore))
		if in.DHEventStore != nil {
			reconcileOpts = append(reconcileOpts, dhlisting.WithReconcileEventRecorder(in.DHEventStore))
		}
		reconciler, err := dhlisting.NewReconciler(
			dhlistingadapter.NewInventorySnapshotAdapter(in.DHClient),
			in.PurchaseStore,
			in.PurchaseStore,
			logger,
			reconcileOpts...,
		)
		if err != nil {
			logger.Error(ctx, "DH reconciler init failed; admin reconcile endpoint disabled", observability.Err(err))
		}
		var ordersIngester handlers.DHOrdersIngester
		if in.SchedulerResult != nil && in.SchedulerResult.DHOrdersPoll != nil {
			ordersIngester = in.SchedulerResult.DHOrdersPoll
		}
		dhHandler = handlers.NewDHHandler(handlers.DHHandlerDeps{
			MutationRequired: true, MutationCoordinator: in.MutationCoordinator, MutationGuards: in.ReturnStore, CertResolver: in.DHClient,
			CardIDSaver:       in.CardIDMappingRepo,
			PurchaseLister:    in.PurchaseStore,
			InventoryPusher:   in.DHClient,
			DHFieldsUpdater:   in.PurchaseStore,
			PushStatusUpdater: in.PurchaseStore,
			CandidatesSaver:   in.PurchaseStore,
			MappingDeleter:    in.CardIDMappingRepo,
			InventoryDeleter:  in.DHClient,
			DHUnmatcher:       in.PurchaseStore,
			ChannelDelister:   in.DHClient,
			StatusCounter:     in.PurchaseStore,
			PendingLister:     in.PurchaseStore,
			IntelRepo:         in.IntelRepo,
			TrajectoryRepo:    in.TrajectoryRepo,
			SuggestionsRepo:   in.SuggestionsRepo,
			IntelCounter:      in.IntelRepo,
			SuggestCounter:    in.SuggestionsRepo,
			Logger:            logger,
			BaseCtx:           ctx,
			HealthReporter:    in.DHClient,
			PSAQuota:          in.DHClient,
			CountsFetcher:     in.DHClient,
			DHApproveService:  in.CampaignsService,
			MatchConfirmer:    in.DHClient,
			PSAImporter:       in.DHClient,
			Reconciler:        reconciler,
			OrdersIngester:    ordersIngester, // nil-safe; handler returns 503 if unwired
			EventRecorder:     in.DHEventStore,
			SyncStateReader:   in.SyncStateRepo,
			EventCountsStore:  in.DHEventStore,
			EventHistoryStore: in.DHEventStore,
		})
		logger.Info(ctx, "DH handler initialized")
	}

	// Niches handler (DH niche-opportunity leaderboard) and campaign-signals handler.
	// Both share the same demand.Service instance. Requires the DH demand repo;
	// coverage lookup runs against the campaigns DB.
	var nichesHandler *handlers.NichesHandler
	var campaignSignalsHandler *handlers.CampaignSignalsHandler
	if in.DemandRepo != nil {
		coverage := postgres.NewCampaignCoverageLookup(in.DB.DB)
		demandSvc := demand.NewService(in.DemandRepo, coverage).WithLogger(logger)
		nichesHandler = handlers.NewNichesHandler(demandSvc, logger)
		campaignSignalsHandler = handlers.NewCampaignSignalsHandler(demandSvc, logger)
	}

	// Liquidation handler
	var liquidationHandler *handlers.LiquidationHandler
	if in.PurchaseStore != nil && in.CampaignsService != nil {
		liqStore := postgres.NewLiquidationStore(in.DB.DB)
		liqSvc := liquidation.NewService(liqStore, liqStore, in.CampaignsService, logger)
		liquidationHandler = handlers.NewLiquidationHandler(liqSvc, logger)
	}

	// Card catalog handler (CL card catalog search; nil when CL is not configured)
	var cardCatalogHandler *handlers.CardCatalogHandler
	if in.CLClient != nil && in.CLClient.Available() {
		cardCatalogHandler = handlers.NewCardCatalogHandler(in.CLClient, logger)
	}

	// Wire Card Ladder manual refresh into the handler
	if clHandler != nil && in.SchedulerResult != nil && in.SchedulerResult.CardLadderRefresh != nil {
		clHandler.SetRefresher(in.SchedulerResult.CardLadderRefresh)
	}
	if clHandler != nil && in.PurchaseStore != nil {
		clHandler.SetPurchaseLister(in.PurchaseStore)
		clHandler.SetSyncUpdater(in.PurchaseStore)
	}

	// Price hints handler
	priceHintsHandler := handlers.NewPriceHintsHandler(in.CardIDMappingRepo, logger)

	// Pricing diagnostics handler
	pricingDiagRepo := postgres.NewPricingDiagnosticsRepository(in.DB.DB)
	pricingDiagHandler := handlers.NewPricingDiagnosticsHandler(pricingDiagRepo, logger)

	// Price flags handler
	priceFlagsHandler := handlers.NewPriceFlagsHandler(in.CampaignsService, logger)

	// DH reconcile trigger handler (admin-only). Always constructed — the handler
	// is nil-runner-safe (returns 503 "not configured" when the scheduler is
	// missing) so the route stays registered and returns a meaningful status
	// instead of a 404 when DH is disabled.
	var dhReconcileRunner handlers.DHReconcileRunner
	if in.SchedulerResult != nil && in.SchedulerResult.DHReconcile != nil {
		dhReconcileRunner = in.SchedulerResult.DHReconcile
	}
	dhReconcileHandler := handlers.NewDHReconcileHandler(dhReconcileRunner, logger)

	// DH tombstones admin handler. Nil repo → 503 on the endpoints; the route
	// stays registered so the operator gets a meaningful response.
	var dhTombstoneRepo pricing.DHCardTombstoneRepo
	if in.DHTombstoneStore != nil {
		dhTombstoneRepo = in.DHTombstoneStore
	}
	dhTombstonesHandler := handlers.NewDHTombstonesHandler(dhTombstoneRepo, logger)

	deps := ServerDependencies{
		ConfirmedReturnService: in.ConfirmedReturns, DHInventoryRecovery: in.ReturnStore, ShowPrepHandler: buildShowPrepHandler(in),
		ShowPrepWorkerHandler:     buildShowPrepWorkerHandler(in),
		Config:                    in.Cfg,
		Logger:                    logger,
		PriceProv:                 in.PriceProvImpl,
		HealthChecker:             in.PriceRepo,
		APITracker:                in.PriceRepo,
		AuthService:               in.AuthService,
		CampaignsService:          in.CampaignsService,
		ImportService:             in.ImportService,
		ArbitrageService:          in.ArbitrageService,
		PortfolioService:          in.PortfolioService,
		TuningService:             in.TuningService,
		PriceHintsHandler:         priceHintsHandler,
		PricingDiagnosticsHandler: pricingDiagHandler,
		CampaignsRepo:             in.PurchaseStore,
		PricingAPIKey:             in.Cfg.Adapters.PricingAPIKey,
		PriceFlagsHandler:         priceFlagsHandler,
		CardLadderHandler:         clHandler,
		PSASyncHandler:            psaSyncHandler,
		OpportunitiesHandler:      opportunitiesHandler,
		DHHandler:                 dhHandler,
		DHReconcileHandler:        dhReconcileHandler,
		DHTombstonesHandler:       dhTombstonesHandler,
		CardCatalogHandler:        cardCatalogHandler,
		NichesHandler:             nichesHandler,
		CampaignSignalsHandler:    campaignSignalsHandler,
		LiquidationHandler:        liquidationHandler,
	}
	deps.DHListingService = buildHTTPListingService(ctx, in)

	// Wire services from initialization
	deps.ExportService = in.ExportService
	deps.FinanceService = in.FinanceService
	deps.DHPriceSyncService = in.DHPriceSyncService

	wirePSADependencies(ctx, in, logger, &deps)

	out := handlerOutputs{
		DHHandler: dhHandler,
	}
	return deps, out
}

func wirePSADependencies(ctx context.Context, in handlerInputs, logger observability.Logger, deps *ServerDependencies) {
	if in.PSARowProvider != nil {
		deps.PSARowProvider = in.PSARowProvider
	}
	if in.DB != nil {
		deps.PSASnapshotStore = postgres.NewPSACampaignSnapshotStore(in.DB.DB)
		deps.PSAPushQueue = postgres.NewPSACampaignPushQueueStore(in.DB.DB)
		deps.PSACatalogStore = postgres.NewPSAPortalCatalogStore(in.DB.DB)
	}
	if in.Cfg == nil {
		return
	}
	if in.Cfg.PSAPortal.PushSigningKey != "" {
		signer, err := crypto.NewHMACSigner(in.Cfg.PSAPortal.PushSigningKey, in.Cfg.PSAPortal.PushSigningKeyID)
		if err != nil {
			logger.Error(ctx, "PSA push signing key rejected, publish endpoint disabled", observability.Err(err))
		} else {
			deps.PSAApprovalSigner = signer
		}
	}
	deps.PSAHarvestTrigger = buildPSAHarvestTrigger(ctx, in.Cfg, logger)
}

func buildPSAHarvestTrigger(_ context.Context, cfg *config.Config, logger observability.Logger) handlers.PSAHarvestTrigger {
	if cfg == nil || cfg.PSAPortal.HarvestTriggerToken == "" {
		return nil
	}
	return flyclient.NewHarvestTrigger(cfg.PSAPortal.HarvestTriggerToken, "slabledger-psa-harvest", logger)
}

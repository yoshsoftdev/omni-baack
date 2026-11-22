package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofiber/fiber/v2"
	apimiddleware "github.com/omnichannel/omni-chan-v2/internal/api/middleware"
	"github.com/omnichannel/omni-chan-v2/shared/observability"
	"github.com/prometheus/client_golang/prometheus"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/omnichannel/omni-chan-v2/internal/api"
	v1 "github.com/omnichannel/omni-chan-v2/internal/api/v1"
	"github.com/omnichannel/omni-chan-v2/internal/api/v1/handler"
	"github.com/omnichannel/omni-chan-v2/internal/auth"
	"github.com/omnichannel/omni-chan-v2/internal/automation"
	"github.com/omnichannel/omni-chan-v2/internal/campaign"
	"github.com/omnichannel/omni-chan-v2/internal/campaign/delivery"
	camrecipient "github.com/omnichannel/omni-chan-v2/internal/campaign/recipient"
	"github.com/omnichannel/omni-chan-v2/internal/channel"
	"github.com/omnichannel/omni-chan-v2/internal/channelmgmt"
	"github.com/omnichannel/omni-chan-v2/internal/channelsync"
	"github.com/omnichannel/omni-chan-v2/internal/config"
	"github.com/omnichannel/omni-chan-v2/internal/contact"
	"github.com/omnichannel/omni-chan-v2/internal/conversation"
	"github.com/omnichannel/omni-chan-v2/internal/dashboard"
	"github.com/omnichannel/omni-chan-v2/internal/device"
	"github.com/omnichannel/omni-chan-v2/internal/eventconsumer"
	eventconsumeridempotency "github.com/omnichannel/omni-chan-v2/internal/eventconsumer/idempotency"
	"github.com/omnichannel/omni-chan-v2/internal/inbox"
	"github.com/omnichannel/omni-chan-v2/internal/instagram"
	mediamanager "github.com/omnichannel/omni-chan-v2/internal/media"
	"github.com/omnichannel/omni-chan-v2/internal/message"
	metasvc "github.com/omnichannel/omni-chan-v2/internal/meta"
	"github.com/omnichannel/omni-chan-v2/internal/onboarding"
	"github.com/omnichannel/omni-chan-v2/internal/operations"
	"github.com/omnichannel/omni-chan-v2/internal/outbound"
	"github.com/omnichannel/omni-chan-v2/internal/provider"
	"github.com/omnichannel/omni-chan-v2/internal/quickreply"
	"github.com/omnichannel/omni-chan-v2/internal/quota"
	"github.com/omnichannel/omni-chan-v2/internal/rbac"
	"github.com/omnichannel/omni-chan-v2/internal/report"
	"github.com/omnichannel/omni-chan-v2/internal/segment"
	"github.com/omnichannel/omni-chan-v2/internal/storageclient"
	"github.com/omnichannel/omni-chan-v2/internal/tag"
	"github.com/omnichannel/omni-chan-v2/internal/team"
	"github.com/omnichannel/omni-chan-v2/internal/template"
	templateresolver "github.com/omnichannel/omni-chan-v2/internal/template/resolver"
	"github.com/omnichannel/omni-chan-v2/internal/user"
	wsserver "github.com/omnichannel/omni-chan-v2/internal/websocket"
	"github.com/omnichannel/omni-chan-v2/internal/websocket/hub"
	"github.com/omnichannel/omni-chan-v2/internal/workspace"
	"github.com/omnichannel/omni-chan-v2/pkg/broadcastcancel"
	"github.com/omnichannel/omni-chan-v2/pkg/cryptoutil"
	"github.com/omnichannel/omni-chan-v2/pkg/database"
	jwtmanager "github.com/omnichannel/omni-chan-v2/pkg/jwt"
	"github.com/omnichannel/omni-chan-v2/pkg/logger"
	metaclient "github.com/omnichannel/omni-chan-v2/pkg/meta"
	"github.com/omnichannel/omni-chan-v2/pkg/migrate"
	redisclient "github.com/omnichannel/omni-chan-v2/pkg/redis"
	"github.com/omnichannel/omni-chan-v2/pkg/uow"
	"github.com/omnichannel/omni-chan-v2/pkg/workerregistry"
	sharedconfig "github.com/omnichannel/omni-chan-v2/shared/config"
	"github.com/omnichannel/omni-chan-v2/shared/mediatoken"
	sharednats "github.com/omnichannel/omni-chan-v2/shared/nats"
)

// Run builds the backend and runs the given role until SIGINT/SIGTERM.
// All roles share one service graph; each starts only its own workers.
func Run(role Role) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load()
	if err != nil {
		panic(err)
	}

	log := logger.New(cfg.App.Env)
	shutdownTracing := observability.SetupTracing(ctx, "backend-"+string(role), log.Logger)
	defer func() { _ = shutdownTracing(context.Background()) }()
	reg := observability.NewRegistry()
	readiness := map[string]observability.Check{}

	if err := migrate.Up(cfg.Database.URL, "migrations"); err != nil {
		log.Error("migration failed", "error", err)
		os.Exit(1)
	}

	db, err := database.New(ctx, cfg.Database)
	if err != nil {
		log.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	readiness["postgres"] = func(ctx context.Context) error { return db.Pool.Ping(ctx) }

	rdb, err := redisclient.New(ctx, cfg.Redis)
	if err != nil {
		log.Error("redis connection failed", "error", err)
		os.Exit(1)
	}
	defer func() { _ = rdb.Close() }()
	readiness["redis"] = func(ctx context.Context) error { return rdb.Client.Ping(ctx).Err() }

	wsHub := hub.New(log, rdb.Client)
	reg.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "omni_websocket_connections",
		Help: "Open WebSocket connections on this instance.",
	}, func() float64 { return float64(wsHub.ConnectionCount()) }))
	if role == RoleAPI {
		// Only the API holds WebSocket clients; other roles just publish through Redis.
		go func() {
			if err := wsHub.StartRedisSubscriber(ctx); err != nil && ctx.Err() == nil {
				log.Error("websocket redis subscriber stopped", "error", err)
			}
		}()
	}

	jwt := jwtmanager.NewManager(
		cfg.JWT.AccessSecret,
		cfg.JWT.RefreshSecret,
		cfg.JWT.AccessTTL,
	)

	rbacRepo := rbac.NewRepository(db)
	rbacService := rbac.NewService(rbacRepo)
	if err := rbacService.WarmCache(ctx); err != nil {
		log.Error("rbac cache warm failed", "error", err)
		os.Exit(1)
	}

	userRepo := user.NewRepository(db)
	teamRepo := team.NewRepository(db)
	channelRepo := channel.NewRepository(db)
	segmentRepo := segment.NewRepository(db)
	contactRepo := contact.NewRepository(db)
	quotaSvc := quota.NewService(teamRepo, channelRepo, contactRepo)
	refreshRepo := auth.NewRefreshRepository(db)
	authService := auth.NewService(userRepo, teamRepo, refreshRepo, jwt, cfg.JWT)
	authService.SetPermissionSource(rbacService.PermissionsForRole)
	actorResolver := auth.NewResolver(teamRepo, rbacService)

	templateRepo := template.NewRepository(db)
	campaignRepo := campaign.NewRepository(db)

	metaClient := metaclient.NewClient(cfg.Meta.APIVersion)
	metaClient.SetBaseURL(cfg.Meta.GraphBaseURL)
	metaAPI := metasvc.NewGraphClient(metaClient)
	tokenCipher, err := cryptoutil.NewTokenCipherFromBase64(cfg.Meta.TokenEncryptionKey)
	if err != nil {
		log.Error("meta token cipher init failed", "error", err)
		os.Exit(1)
	}
	syncRunRepo := template.NewInMemorySyncRunRepository()
	storageClient := storageclient.New(cfg.StorageService.URL, cfg.NATS.InternalToken)
	metaSyncService := template.NewSyncService(metaClient, channelRepo, templateRepo, syncRunRepo, tokenCipher, log.Logger).
		WithAppID(cfg.Meta.AppID).
		WithStorage(storageClient)
	channelSyncRepo := channelsync.NewRepository(db)
	metaHealthService := metasvc.NewHealthService(metaAPI, metaClient, channelRepo, tokenCipher, metaSyncService, log.Logger)
	metaHealthService.SetAuthorizer(rbacService)
	embeddedSignupSessionRepo := metasvc.NewEmbeddedSignupSessionRepository(db)
	paymentService := metasvc.NewPaymentService(metaAPI, channelRepo, tokenCipher, cfg.Meta, log.Logger)
	paymentService.SetAuthorizer(rbacService)

	workspaceService := workspace.NewService(
		teamRepo, quotaSvc, rbacService,
		channelRepo, templateRepo, contactRepo, campaignRepo,
		workspace.NewSnapshotRepository(db),
		metaSyncService,
		paymentService,
		channelSyncRepo,
	)
	embeddedSignupService := metasvc.NewEmbeddedSignupService(
		metaAPI, channelRepo, embeddedSignupSessionRepo, tokenCipher, cfg.Meta, workspaceService, log.Logger,
	)
	channelService := channel.NewService(channelRepo, teamRepo, quotaSvc, rbacService, tokenCipher, metaAPI)
	channelManagementService := channelmgmt.NewService(channelRepo, teamRepo, rbacService)
	instagramOAuthService := instagram.NewService(channelRepo, teamRepo, rbacService, tokenCipher, metaClient, cfg.Instagram)
	teamService := team.NewService(teamRepo, userRepo, quotaSvc, rbacService)
	segmentService := segment.NewService(segmentRepo, teamRepo, rbacService)

	deviceRepo := device.NewRepository(db)

	tagRepo := tag.NewRepository(db)
	tagService := tag.NewService(tagRepo, teamRepo, rbacService)

	quickReplyRepo := quickreply.NewRepository(db)
	quickReplyService := quickreply.NewService(quickReplyRepo, teamRepo, rbacService)

	contactService := contact.NewService(contactRepo, teamRepo, quotaSvc, rbacService)
	contactLinkRepo := contact.NewLinkRepository(db)
	providerRepo := provider.NewRepository(db)
	providerService := provider.NewService(providerRepo, teamRepo, rbacService)
	contactService.SetProviderRepository(providerRepo)
	contactService.SetLinkRepository(contactLinkRepo)
	waRecipientResolver := camrecipient.NewWhatsAppRecipientResolver(providerRepo)

	conversationRepo := conversation.NewRepository(db)
	conversationService := conversation.NewService(conversationRepo, contactRepo, teamRepo, rbacService)

	inboxSettingsRepo := inbox.NewSettingsRepository(db)
	inboxAssignment := inbox.NewAssignmentEngine(teamRepo, inboxSettingsRepo, conversationRepo)
	inboxRealtime := inbox.NewHubPublisher(wsHub)
	inboxSync := inbox.NewSyncService(conversationRepo, contactRepo, inboxSettingsRepo, inboxAssignment, inboxRealtime)
	inboxListService := inbox.NewListService(conversationService)
	presenceService := inbox.NewPresenceService(inbox.NewPresenceRepository(db))
	collisionStore := inbox.NewRedisCollisionStore(rdb.Client)
	collisionService := inbox.NewCollisionService(collisionStore, inboxRealtime)

	collaborationService := conversation.NewCollaborationService(
		conversation.NewActivityRepository(db),
		conversation.NewNoteRepository(db),
		conversationRepo,
		teamRepo,
		userRepo,
		rbacService,
		conversation.NewHubEventPublisher(func(ctx context.Context, teamID uuid.UUID, eventType string, data json.RawMessage) error {
			return inboxRealtime.PublishTeamEvent(ctx, teamID, inbox.RealtimeEvent{Type: eventType, Data: data})
		}),
	)
	conversationService.SetCollaboration(collaborationService)
	inboxSync.SetCollaboration(collaborationService)
	conversationService.SetInboxSync(inboxSync)

	messageRepo := message.NewRepository(db)
	attachmentRepo := message.NewAttachmentRepository(db)
	mediaTokenIssuer := mediatoken.NewIssuer(cfg.MediaProxy.TokenSecret, cfg.MediaProxy.TokenTTL)
	mediaURLService := message.NewMediaURLService(
		cfg.MediaProxy.TokenSecret,
		cfg.MediaProxy.PublicWebhookBaseURL,
		cfg.MediaProxy.TokenTTL,
	)

	// Shared WhatsApp Media Manager (same factory as broadcast-worker).
	var inboxMediaManager mediamanager.Manager
	if strings.TrimSpace(cfg.StorageService.URL) != "" {
		mediaMetrics := &mediamanager.MemoryMetrics{}
		reg.MustRegister(observability.NewSnapshotCollector("omni", mediaMetrics.Values))
		mediaMgr, mediaErr := mediamanager.NewWhatsAppMediaManagerFromMeta(
			mediamanager.NewPostgresAssetRepository(db),
			mediamanager.NewPostgresProviderMediaCacheRepository(db),
			mediamanager.NewStorageClientObjectStore(storageClient),
			metaClient,
			mediamanager.WithMediaMetrics(mediaMetrics),
			mediamanager.WithMediaLogger(log.Logger),
		)
		if mediaErr != nil {
			log.Error("media manager init failed", "error", mediaErr)
			os.Exit(1)
		}
		inboxMediaManager = mediaMgr
	} else {
		log.Warn("storage service URL empty; WhatsApp attachment EnsureMedia disabled")
	}

	messageService := message.NewService(messageRepo, attachmentRepo, conversationRepo, teamRepo, userRepo, rbacService, &message.OutboundDeps{
		Channels:          channelRepo,
		Contacts:          contactRepo,
		Cipher:            tokenCipher,
		Storage:           storageClient,
		MediaURLs:         mediaURLService,
		WhatsApp:          outbound.NewWhatsAppChannel(metaClient),
		Instagram:         outbound.NewInstagramChannel(metaClient),
		Media:             inboxMediaManager,
		Templates:         templateresolver.New(templateRepo),
		WhatsAppAddresses: waRecipientResolver,
	})
	messageService.SetStatusPublisher(func(ctx context.Context, msg *message.Message, status message.Status) error {
		payload, err := json.Marshal(map[string]any{
			"message_id":        msg.ID.String(),
			"conversation_id":   msg.ConversationID.String(),
			"client_message_id": optionalUUIDString(msg.ClientMessageID),
			"status":            string(status),
			"failure_reason":    msg.FailureReason,
		})
		if err != nil {
			return err
		}
		return inboxRealtime.PublishTeamEvent(ctx, msg.TeamID, inbox.RealtimeEvent{
			Type: inbox.EventMessageStatusUpdate,
			Data: payload,
		})
	})
	windowRecontactService := inbox.NewWindowRecontactService(
		inboxSettingsRepo,
		teamRepo,
		rbacService,
		messageService,
		conversationRepo,
		inboxSync,
		log.Logger,
	)
	autoReplyService := inbox.NewAutoReplyService(
		inboxSettingsRepo,
		teamRepo,
		rbacService,
		messageService,
		conversationRepo,
		inboxSync,
		log.Logger,
	)
	onboardingService := onboarding.NewService(deviceRepo, teamRepo, metaClient)

	channelSyncService := channelsync.NewService(
		channelSyncRepo,
		channelRepo,
		contactRepo,
		conversationRepo,
		messageRepo,
		inboxSync,
		teamRepo,
		metaSyncService,
		metaClient,
		tokenCipher,
		rbacService,
		workspaceService,
	)
	embeddedSignupService.SetPermissionRefresher(channelSyncService)
	embeddedSignupService.SetAuthorizer(rbacService)
	embeddedSignupService.SetBusinessProfiles(metasvc.NewBusinessProfileRepository(db))

	templateService := template.NewService(templateRepo, channelRepo, teamRepo, rbacService, metaSyncService)

	automationRepo := automation.NewRepository(db)
	automationInvoker := automation.NewInvoker(
		automationRepo,
		templateRepo,
		channelRepo,
		contactRepo,
		conversationRepo,
		messageRepo,
		tokenCipher,
		metaClient,
	)
	automationService := automation.NewService(automationRepo, teamRepo, templateRepo, channelRepo, rbacService, automationInvoker)

	campaignTx := uow.NewCampaignRunner(db)
	cancelFlags := broadcastcancel.NewStore(rdb.Client, broadcastcancel.DefaultTTL)
	waResolver := waRecipientResolver
	recipientSnapshots := camrecipient.NewRecipientSnapshotBuilder(waResolver)
	campaignService := campaign.NewService(
		campaignRepo, campaignTx, teamRepo, channelRepo, templateRepo, segmentRepo, rbacService,
		campaign.WithCancelFlags(cancelFlags),
		campaign.WithPaymentChecker(paymentService),
		campaign.WithRecipientSnapshotting(recipientSnapshots, contactRepo, tagRepo),
	)

	operationsRepo := operations.NewRepository(db)
	operationsService := operations.NewService(operationsRepo, operations.NewRedisWorkerCounter(rdb.Client), teamRepo, rbacService)

	reportRepo := report.NewRepository(db)
	reportService := report.NewService(reportRepo, teamRepo, rbacService)
	reportService.SetInboxAnalytics(report.NewInboxAnalyticsRepository(db))

	dashboardRepo := dashboard.NewRepository(db)
	dashboardService := dashboard.NewService(dashboardRepo, teamRepo, workspaceService, rbacService, &dashboardSyncAdapter{channelSyncService})

	deliveryMetrics := &delivery.Metrics{}
	reg.MustRegister(observability.NewSnapshotCollector("omni_reconcile", deliveryMetrics.Snapshot))
	deliveryReconciler := delivery.NewReconciler(campaignRepo, deliveryMetrics, log.Logger, 30*24*time.Hour)

	switch role {
	case RoleScheduler:
		startScheduler(ctx, db, log.Logger, windowRecontactService, deliveryReconciler, channelRepo, metaHealthService)
	case RoleEventConsumer:
		if !cfg.NATS.Enabled {
			log.Error("event-consumer needs NATS_CONSUMER_ENABLED=true")
			os.Exit(1)
		}
		if err := startEventConsumer(ctx, cfg, channelRepo, contactService, conversationService, messageService, templateRepo, onboardingService, channelSyncService, inboxSync, campaignRepo, reportRepo, automationService.Forwarder(), autoReplyService, tokenCipher, metaClient, storageClient, rdb, db, log, reg, readiness); err != nil {
			// A consumer without NATS does nothing; exit so the supervisor restarts it.
			log.Error("event consumer failed to start", "error", err)
			os.Exit(1)
		}
	}
	observability.Serve(ctx, observability.MetricsAddr(role.defaultMetricsAddr()), reg, readiness, log.Logger)
	if role != RoleAPI {
		log.Info("worker started", "role", role)
		<-ctx.Done()
		log.Info("shutting down", "role", role)
		return
	}

	app := api.NewRouter(api.Deps{
		Config: cfg,
		Logger: log,
		DB:     db,
		JWT:    jwt,
		Observability: observability.FiberMiddleware(observability.FiberOptions{
			Metrics: observability.NewHTTPMetrics(reg),
			Log:     log.Logger,
			TeamID: func(c *fiber.Ctx) string {
				if claims, err := apimiddleware.ClaimsFromContext(c); err == nil && claims != nil {
					return claims.TeamID.String()
				}
				return ""
			},
		}),
		V1: v1.Deps{
			Auth:                 handler.NewAuthHandler(authService),
			RegistrationEnabled:  cfg.App.RegistrationEnabled,
			Workspace:            handler.NewWorkspaceHandler(workspaceService),
			Team:                 handler.NewTeamHandler(teamService, rbacService),
			Channel:              handler.NewChannelHandler(channelService, metaHealthService, embeddedSignupService, paymentService, channelSyncService),
			ChannelManagement:    handler.NewChannelManagementHandler(channelManagementService),
			InstagramOAuth:       handler.NewInstagramOAuthHandler(instagramOAuthService),
			Template:             handler.NewTemplateHandler(templateService),
			Contact:              handler.NewContactHandler(contactService),
			Provider:             handler.NewProviderHandler(providerService),
			Segment:              handler.NewSegmentHandler(segmentService),
			Tag:                  handler.NewTagHandler(tagService),
			QuickReply:           handler.NewQuickReplyHandler(quickReplyService),
			Automation:           handler.NewAutomationHandler(automationService, cfg.NATS.InternalToken),
			Campaign:             handler.NewCampaignHandler(campaignService),
			Operations:           handler.NewOperationsHandler(operationsService),
			Report:               handler.NewReportHandler(reportService),
			Conversation:         handler.NewConversationHandler(conversationService, collaborationService),
			ConversationPresence: handler.NewConversationPresenceHandler(collisionService, conversationService, userRepo),
			Inbox:                handler.NewInboxHandler(inboxListService, windowRecontactService, autoReplyService),
			Message:              handler.NewMessageHandler(messageService, conversationService, inboxSync),
			MediaProxy:           handler.NewMediaProxyHandler(mediaTokenIssuer, storageClient, cfg.NATS.InternalToken),
			StorageServiceURL:    cfg.StorageService.URL,
			Dashboard:            handler.NewDashboardHandler(dashboardService),
			Webhook:              handler.NewWebhookHandler(cfg.Meta.VerifyToken),
			Meta:                 metasvc.NewHandler(cfg.Meta),
			ActorResolver:        actorResolver,
			JWT:                  jwt,
		},
	})

	wsserver.Register(app, wsHub, jwt, log, presenceService, collisionService)

	go func() {
		log.Info("server starting", "addr", cfg.HTTP.Addr())
		if err := app.Listen(cfg.HTTP.Addr()); err != nil {
			log.Error("server stopped", "error", err)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = shutdownCtx
	_ = app.Shutdown()
}

func startEventConsumer(
	ctx context.Context,
	cfg *config.Config,
	channelRepo channel.Repository,
	contactService *contact.Service,
	conversationService *conversation.Service,
	messageService *message.Service,
	templateRepo template.Repository,
	onboardingService *onboarding.Service,
	channelSyncService *channelsync.Service,
	inboxSync *inbox.SyncService,
	campaignRepo campaign.Repository,
	reportRepo report.Repository,
	messageForwarder eventconsumer.InboundMessageForwarder,
	autoResponder eventconsumer.InboundAutoResponder,
	tokenCipher *cryptoutil.TokenCipher,
	metaClient *metaclient.Client,
	storageClient *storageclient.Client,
	rdb *redisclient.Client,
	db *database.DB,
	log *logger.Logger,
	metricsReg *prometheus.Registry,
	readiness map[string]observability.Check,
) error {
	slogLog := slog.New(observability.WrapLogHandler(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	// LoadNATS reads the same NATS_* env as the webhook service, including stream retention and replicas.
	natsCfg := sharedconfig.LoadNATS()

	nc, err := sharednats.Connect(natsCfg.URL)
	if err != nil {
		log.Error("nats connect failed", "error", err)
		return fmt.Errorf("nats connect: %w", err)
	}

	// Durable idempotency in Postgres with Redis as a cache (D8): never fall back
	// to process memory, which loses state on restart and is not shared by replicas.
	idempStore := eventconsumeridempotency.NewCachedStore(eventconsumeridempotency.NewPostgresStore(db), eventconsumeridempotency.NewRedisStore(rdb.Client, 24*time.Hour))

	metaSub, err := sharednats.NewMetaSubscriber(nc, natsCfg, slogLog)
	if err != nil {
		log.Error("meta subscriber init failed", "error", err)
		nc.Close()
		return fmt.Errorf("meta subscriber init: %w", err)
	}

	deliveryMetrics := &delivery.Metrics{}
	metricsReg.MustRegister(observability.NewSnapshotCollector("omni", deliveryMetrics.Snapshot))
	deliveryAggregator := delivery.NewReportAggregator(campaignRepo, reportRepo)
	deliveryCompletion := delivery.NewCompletionMonitor(campaignRepo, deliveryMetrics, slogLog)
	deliveryTracker := delivery.NewTracker(campaignRepo, deliveryAggregator, deliveryCompletion, deliveryMetrics, slogLog)

	registry := eventconsumer.NewRegistry(eventconsumer.Deps{
		Channels:         channelRepo,
		Contacts:         contactService,
		Conversations:    conversationService,
		Messages:         messageService,
		MetaMedia:        metaClient,
		InstagramProfile: metaClient,
		TokenCipher:      tokenCipher,
		Storage:          storageClient,
		Templates:        templateRepo,
		ChannelSync:      channelSyncService,
		Inbox:            inboxSync,
		Delivery:         deliveryTracker,
		Forwarder:        messageForwarder,
		AutoResponder:    autoResponder,
		Idempotency:      idempStore,
		DLQ:              metaSub,
		Logger:           slogLog,
	})
	metricsReg.MustRegister(observability.NewSnapshotCollector("omni", registry.Metrics().Snapshot))
	if js, jsErr := nc.JetStream(); jsErr == nil {
		metricsReg.MustRegister(sharednats.NewJetStreamCollector(js, natsCfg.StreamName,
			cfg.NATS.ConsumerName+"-meta"))
	}
	readiness["nats"] = func(context.Context) error {
		if !nc.IsConnected() {
			return errors.New("nats disconnected")
		}
		return nil
	}

	if err := metaSub.Subscribe(ctx, cfg.NATS.ConsumerName+"-meta", registry.HandleCanonical); err != nil {
		log.Error("meta subscribe failed", "error", err)
		nc.Close()
		return fmt.Errorf("meta subscribe: %w", err)
	}

	go func() {
		<-ctx.Done()
		nc.Close()
	}()

	consumerID := cfg.NATS.ConsumerName
	if consumerID == "" {
		consumerID = "event-consumer"
	}
	reg := workerregistry.New(rdb.Client, workerregistry.RoleEventConsumer, consumerID)
	go reg.StartHeartbeat(ctx)

	log.Info("event consumer started", "meta_consumer", cfg.NATS.ConsumerName+"-meta")
	return nil
}

type dashboardSyncAdapter struct {
	svc *channelsync.Service
}

func optionalUUIDString(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	value := id.String()
	return &value
}

func (a *dashboardSyncAdapter) TeamSyncSummary(ctx context.Context, teamID uuid.UUID) (*dashboard.TeamSyncSummary, error) {
	if a.svc == nil {
		return &dashboard.TeamSyncSummary{}, nil
	}
	summary, err := a.svc.TeamSyncSummary(ctx, teamID)
	if err != nil {
		return nil, err
	}
	return &dashboard.TeamSyncSummary{
		LastContactSyncAt:      summary.LastContactSyncAt,
		LastTemplateSyncAt:     summary.LastTemplateSyncAt,
		LastConversationSyncAt: summary.LastConversationSyncAt,
		PermissionStatus:       string(summary.PermissionStatus),
	}, nil
}

package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/omnichannel/omni-chan-v2/internal/campaign/delivery"
	"github.com/omnichannel/omni-chan-v2/internal/channel"
	eventconsumeridempotency "github.com/omnichannel/omni-chan-v2/internal/eventconsumer/idempotency"
	"github.com/omnichannel/omni-chan-v2/internal/inbox"
	metasvc "github.com/omnichannel/omni-chan-v2/internal/meta"
	"github.com/omnichannel/omni-chan-v2/pkg/database"
	"github.com/omnichannel/omni-chan-v2/pkg/leader"
)

// processedEventsRetention must exceed the JetStream stream MaxAge (7 days):
// older events can no longer be redelivered, so their records are dead weight.
const processedEventsRetention = 8 * 24 * time.Hour

const messagingStatusInterval = 6 * time.Hour

// startScheduler starts every periodic job; each tick runs on one replica only.
func startScheduler(ctx context.Context, db *database.DB, log *slog.Logger, recontact *inbox.WindowRecontactService, reconciler *delivery.Reconciler, channels *channel.PostgresRepository, health *metasvc.HealthService) {
	go leader.Every(ctx, db, log, "window-recontact", leader.LockWindowRecontact, recontact.Interval(), recontact.RunOnce)

	go leader.Every(ctx, db, log, "delivery-reconcile", leader.LockDeliveryReconcile, 24*time.Hour, func(ctx context.Context) {
		if err := reconciler.Run(ctx); err != nil {
			log.Error("delivery reconciliation failed", "error", err)
		}
	})

	processed := eventconsumeridempotency.NewPostgresStore(db)
	go leader.Every(ctx, db, log, "purge-processed-events", leader.LockPurgeProcessedEvents, time.Hour, func(ctx context.Context) {
		if n, err := processed.PurgeOlderThan(ctx, processedEventsRetention); err != nil {
			log.Warn("purge processed_events failed", "error", err)
		} else if n > 0 {
			log.Info("purged processed_events", "rows", n)
		}
	})

	// Catches Meta blocks before anyone sends, and clears them once an appeal is accepted.
	go leader.Every(ctx, db, log, "messaging-status", leader.LockMessagingStatus, messagingStatusInterval, func(ctx context.Context) {
		list, err := channels.ListConnectedWhatsApp(ctx)
		if err != nil {
			log.Error("list channels for messaging status failed", "error", err)
			return
		}
		for i := range list {
			if err := health.SyncMessagingStatus(ctx, &list[i]); err != nil {
				log.Warn("messaging status check failed", "channel_id", list[i].ID.String(), "error", err)
			}
		}
	})
}

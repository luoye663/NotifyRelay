// Package app owns the service lifecycle.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/yourname/notifyrelay/internal/auth"
	"github.com/yourname/notifyrelay/internal/channels"
	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/digest"
	"github.com/yourname/notifyrelay/internal/events"
	"github.com/yourname/notifyrelay/internal/httpapi"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/ingest"
	"github.com/yourname/notifyrelay/internal/management"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/providers/builtin"
	"github.com/yourname/notifyrelay/internal/queue"
	"github.com/yourname/notifyrelay/internal/routing"
	"github.com/yourname/notifyrelay/internal/secrets"
	storage "github.com/yourname/notifyrelay/internal/storage/sqlite"
	"github.com/yourname/notifyrelay/internal/templates"
)

const ShutdownTimeout = 30 * time.Second

type App struct {
	logger    *slog.Logger
	server    *http.Server
	ready     atomic.Bool
	db        *storage.Database
	auth      *auth.Service
	ingest    *ingest.Writer
	queue     *queue.Manager
	digest    *digest.Flusher
	providers *providers.Registry
}

func New(logger *slog.Logger, timeSource clock.Clock, generator ids.Generator, db *storage.Database, secretManager *secrets.Manager, templateLocation *time.Location, allowPrivateWebhookTargets bool, config httpapi.Config) (*App, error) {
	application := &App{logger: logger, db: db}
	authService := auth.NewService(storage.AuthStore{DB: db}, timeSource, generator)
	providerRegistry := builtin.MustRegistryWithOptions(builtin.RegistryOptions{AllowPrivateWebhookTargets: allowPrivateWebhookTargets})
	application.providers = providerRegistry
	channelService := channels.NewService(storage.ChannelStore{DB: db}, providerRegistry, secretManager, timeSource, generator)
	queueStore := storage.QueueStore{DB: db}
	queueManager := queue.NewManager(queueStore, providerRegistry, secretManager, timeSource, generator, logger, nil)
	eventBus := events.NewBus()
	queueManager.SetOnCompleted(func(item queue.Completion) {
		eventBus.Publish(events.Event{Type: "delivery.updated", At: item.FinishedAt, Data: map[string]any{"delivery_id": item.DeliveryID, "channel_id": item.ChannelID, "outcome": item.Outcome}})
		eventBus.Publish(events.Event{Type: "queue.stats.updated", At: item.FinishedAt})
		if item.Kind == "test" {
			eventBus.Publish(events.Event{Type: "channel.test.updated", At: item.FinishedAt, Data: map[string]any{"channel_id": item.ChannelID, "delivery_id": item.DeliveryID}})
		}
	})
	queueService := queue.NewService(queueStore, timeSource, generator)
	application.queue = queueManager
	templateEngine := templates.NewEngine(templateLocation)
	templateService := templates.NewService(storage.TemplateStore{DB: db}, providerRegistry, templateEngine, timeSource, generator)
	if err := templateService.Seed(context.Background()); err != nil {
		return nil, err
	}
	application.auth = authService
	digestStore := storage.DigestStore{DB: db}
	application.digest = digest.NewFlusher(digestStore, templateEngine, providerRegistry, timeSource, generator, logger)
	digestService := digest.NewService(digestStore, timeSource)
	managementService := management.New(storage.ManagementStore{DB: db, Secrets: secretManager, Defaults: management.Settings{RetentionDays: 30, BacklogWarningThreshold: 10000, Timezone: templateLocation.String(), AllowPrivateWebhook: allowPrivateWebhookTargets}}, timeSource)
	routeStore := storage.RouteStore{DB: db}
	routeRegistry := routing.NewRegistry(routeStore)
	if err := routeRegistry.Reload(context.Background()); err != nil {
		return nil, err
	}
	routeService := routing.NewService(routeStore, routeRegistry, timeSource, generator)
	channelService.SetOnChange(func(ctx context.Context) error {
		return errors.Join(routeRegistry.Reload(ctx), queueManager.Reload(ctx))
	})
	templateService.SetOnChange(routeRegistry.Reload)
	application.ingest = ingest.NewWriter(storage.IngestStore{DB: db}, routeRegistry, templateEngine, providerRegistry, timeSource, generator, ingest.QueueCapacity)
	application.server = &http.Server{
		Handler:           httpapi.NewRouter(logger, timeSource, generator, application, authService, channelService, providerRegistry, templateService, config, httpapi.Dependencies{Routes: routeService, Ingest: application.ingest, Queue: queueService, Digests: digestService, Management: managementService, Events: eventBus}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return application, nil
}

func (a *App) Ready(ctx context.Context) bool {
	if !a.ready.Load() || a.db == nil {
		return false
	}
	return a.queue != nil && a.queue.Ready() && a.digest != nil && a.digest.Ready() && a.db.CheckReady(ctx) == nil
}

func (a *App) Serve(ctx context.Context, listener net.Listener) error {
	if err := a.queue.Start(ctx); err != nil {
		return err
	}
	if err := a.digest.Start(ctx); err != nil {
		closeCtx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		defer cancel()
		_ = a.queue.Close(closeCtx)
		return err
	}
	a.ready.Store(true)
	a.logger.Info("HTTP server started", "component", "server", "bind", listener.Addr().String())

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- a.server.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		a.ready.Store(false)
		writerCtx, writerCancel := context.WithTimeout(context.Background(), 5*time.Second)
		writerErr := a.ingest.Close(writerCtx)
		writerCancel()
		digestCtx, digestCancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		digestErr := a.digest.Close(digestCtx)
		digestCancel()
		queueCtx, queueCancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		queueErr := a.queue.Close(queueCtx)
		queueCancel()
		if errors.Is(err, http.ErrServerClosed) {
			return errors.Join(writerErr, digestErr, queueErr)
		}
		return errors.Join(err, writerErr, digestErr, queueErr)
	case <-ctx.Done():
		a.ready.Store(false)
		a.logger.Info("HTTP server shutting down", "component", "server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		defer cancel()
		if err := a.server.Shutdown(shutdownCtx); err != nil {
			_ = a.server.Close()
			return err
		}
		if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		a.logger.Info("HTTP server stopped", "component", "server")
		writerCtx, writerCancel := context.WithTimeout(context.Background(), 5*time.Second)
		writerErr := a.ingest.Close(writerCtx)
		writerCancel()
		digestCtx, digestCancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		digestErr := a.digest.Close(digestCtx)
		digestCancel()
		queueCtx, queueCancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		queueErr := a.queue.Close(queueCtx)
		queueCancel()
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
		a.auth.FlushActivity(flushCtx)
		flushCancel()
		return errors.Join(writerErr, digestErr, queueErr)
	}
}

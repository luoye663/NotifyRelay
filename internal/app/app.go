// Package app owns the service lifecycle.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"sync"
	"sync/atomic"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	processconfig "github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/events"
	"github.com/luoye663/NotifyRelay/internal/httpapi"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/maintenance"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/update"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

const ShutdownTimeout = 30 * time.Second

type App struct {
	updates        *update.Manager
	agents         *agent.Hub
	socket         string
	push           *push.Service
	logger         *slog.Logger
	server         *http.Server
	ready          atomic.Bool
	db             *storage.Database
	auth           *auth.Service
	ingest         *ingest.Writer
	queue          *queue.Manager
	digest         *digest.Flusher
	providers      *providers.Registry
	templateEngine *templates.Engine
	maintenance    *maintenance.Service
	metrics        *observability.Metrics
	runtime        *observability.RuntimeMonitor
	disk           *operations.DiskMonitor
	settings       func(context.Context) (management.Settings, error)
	shutdownOnce   sync.Once
	shutdownErr    error
}

type Options struct {
	IngestMemoryBudgetMiB int
	AgentSocket           string
	Push                  push.Options
	DiskProbe             operations.DiskProbe
}

func New(logger *slog.Logger, timeSource clock.Clock, generator ids.Generator, db *storage.Database, secretManager *secrets.Manager, templateLocation *time.Location, allowPrivateWebhookTargets bool, config httpapi.Config, options ...Options) (*App, error) {
	application := &App{logger: logger, db: db}
	var opts Options
	if len(options) > 0 {
		opts = options[0]
	}
	defaults := processconfig.Defaults().Push
	if opts.Push.Bind == "" {
		opts.Push.Bind = defaults.Bind
	}
	if opts.Push.MaxConnections == 0 {
		opts.Push.MaxConnections = defaults.MaxConnections
	}
	authService, err := auth.NewService(context.Background(), storage.AuthStore{DB: db}, timeSource, generator)
	if err != nil {
		return nil, err
	}
	path := db.Path
	if db.Postgres() {
		path = db.DataDir
		if opts.DiskProbe == nil {
			opts.DiskProbe = operations.PostgresProbe{DB: db.Read}
		}
	}
	diskMonitor := operations.NewDiskMonitor(path, opts.DiskProbe)
	diskMonitor.Refresh(context.Background())
	application.disk = diskMonitor
	settingsStore := storage.ManagementStore{
		DB: db, Secrets: secretManager,
		Defaults: management.Settings{
			PushEnabled: opts.Push.Enabled, PushPublicAddr: opts.Push.PublicAddr,
			CompletedDays: 7, DeadDays: 30, AuditDays: 90,
			MaxPendingDeliveries: 200000, MaxOpenDigestBuckets: 10000,
			MaxDatabaseBytes: 5 << 30, MinFreeDiskBytes: 2 << 30, MinFreeDiskPercent: 10,
			Timezone: templateLocation.String(), AllowPrivateWebhook: allowPrivateWebhookTargets,
		},
	}
	runtimeSettings, err := settingsStore.RuntimeSettings(context.Background())
	if err != nil {
		return nil, err
	}
	if runtimeSettings.Timezone != "" && runtimeSettings.Timezone != templateLocation.String() {
		templateLocation, err = time.LoadLocation(runtimeSettings.Timezone)
		if err != nil {
			return nil, err
		}
	}
	providerRegistry, err := builtin.NewRegistryWithOptions(builtin.RegistryOptions{AllowPrivateWebhookTargets: runtimeSettings.AllowPrivateWebhook, OutboundProxyURL: runtimeSettings.OutboundProxyURL, UseOutboundProxy: runtimeSettings.UseOutboundProxy})
	if err != nil {
		return nil, err
	}
	application.providers = providerRegistry
	channelService := channels.NewService(storage.ChannelStore{DB: db}, providerRegistry, secretManager, timeSource, generator)
	queueStore := storage.QueueStore{DB: db, Clock: timeSource}
	queueManager := queue.NewManager(queueStore, providerRegistry, secretManager, timeSource, generator, logger, nil)
	eventBus := events.NewBus()
	application.updates = update.New(db.DataDir)
	report := func(id string, p update.Progress) {
		kind := "agent.update.progress"
		if id == "master" {
			kind = "update.progress"
		}
		eventBus.Publish(events.Event{Type: kind, At: time.Now(), Data: map[string]any{"node_id": id, "progress": p}})
		if p.Task != "" && (p.Stage == "success" || p.Stage == "failed" || p.Stage == "rolled_back") {
			if e := (storage.AuthStore{DB: db}).RecordUpdateResult(context.Background(), id, p.Task, p.Target, p.Stage); e != nil {
				logger.Warn("update audit failed", "error", e)
			}
		}
	}
	application.updates.OnProgress(func(s update.Status) { report("master", s.Progress) })
	report("master", application.updates.Status().Progress)
	metrics := observability.NewDatabaseMetrics(db.Options.Driver)
	application.metrics = metrics
	if db.Read == db.Write {
		metrics.Registry.MustRegister(collectors.NewDBStatsCollector(db.Read, "shared"))
	} else {
		metrics.Registry.MustRegister(collectors.NewDBStatsCollector(db.Read, "read"), collectors.NewDBStatsCollector(db.Write, "write"))
	}
	// 主节点只管理设备和收件箱，设备监听器归属 Agent。
	application.push = push.New(db, secretManager, push.Options{Bind: opts.Push.Bind, WSBind: opts.Push.WSBind, TrustedProxies: opts.Push.TrustedProxies, MaxConnections: opts.Push.MaxConnections}, metrics.Registry, logger)
	application.socket = opts.AgentSocket
	application.agents, err = agent.New(db, application.push, queueManager.AgentsChanged, secretManager, metrics.Registry)
	if err != nil {
		return nil, err
	}
	if err = application.agents.Policy(runtimeSettings); err != nil {
		return nil, err
	}
	application.agents.SetUpdateReporter(report)
	queueManager.SetDispatcher(application.agents)
	application.push.SetOnDevices(func(at time.Time) {
		eventBus.Publish(events.Event{Type: "device.updated", At: at})
	})
	application.push.SetOnReceipts(func(at time.Time) {
		eventBus.Publish(events.Event{Type: "delivery.updated", At: at})
	})
	queueManager.SetMetrics(metrics)
	queueManager.SetOnBatch(func(at time.Time) {
		eventBus.Publish(events.Event{Type: "queue.stats.updated", At: at})
	})
	queueManager.SetOnCompleted(func(item queue.Completion) {
		if item.Outcome == "success" && application.push.Enabled() {
			application.push.Wake(item.ChannelID)
		}
		if !eventBus.HasSubscribers() {
			return
		}
		eventBus.Publish(events.Event{Type: "delivery.updated", At: item.FinishedAt, Data: map[string]any{"delivery_id": item.DeliveryID, "channel_id": item.ChannelID, "outcome": item.Outcome}})
		if item.Kind == "test" {
			eventBus.Publish(events.Event{Type: "channel.test.updated", At: item.FinishedAt, Data: map[string]any{"channel_id": item.ChannelID, "delivery_id": item.DeliveryID}})
		}
	})
	queueService := queue.NewService(queueStore, timeSource, generator)
	queueService.SetOnChange(queueManager.Wake)
	channelService.SetOnTestEnqueued(func(channelID string) { queueManager.Wake(channelID) })
	application.queue = queueManager
	templateEngine := templates.NewEngine(templateLocation)
	application.templateEngine = templateEngine
	templateService := templates.NewService(storage.TemplateStore{DB: db}, providerRegistry, templateEngine, timeSource, generator)
	if err := templateService.Seed(context.Background()); err != nil {
		return nil, err
	}
	application.auth = authService
	digestStore := storage.DigestStore{DB: db}
	application.digest = digest.NewFlusher(digestStore, templateEngine, providerRegistry, timeSource, generator, logger)
	application.digest.SetMetrics(metrics)
	application.digest.SetOnOutput(func(channelID string) { queueManager.Wake(channelID) })
	digestService := digest.NewService(digestStore, timeSource)
	digestService.SetOnChange(application.digest.Notify)
	managementService := management.New(settingsStore, timeSource)
	managementService.Disk = diskMonitor
	managementService.AgentPush = true
	budget := operations.NewIngestBudget(opts.IngestMemoryBudgetMiB, runtimeSettings.IngestMemoryBudgetMiB)
	managementService.IngestBudget = budget
	metrics.TrackIngestMemory(budget)
	managementService.SetPrepareSettings(application.agents.PreparePolicy)
	managementService.SetOnSettingsChanged(func(_ context.Context, updated management.Settings) error {
		return application.applyRuntimeSettings(updated)
	})
	authService.SetTokenRevealTTL(func(ctx context.Context) time.Duration {
		settings, err := managementService.Settings(ctx)
		if err != nil || settings.TokenRevealTTLSeconds <= 0 {
			return auth.DefaultTokenRevealTTL
		}
		return time.Duration(settings.TokenRevealTTLSeconds) * time.Second
	})
	runtimeMonitor := observability.NewRuntimeMonitor(storage.RuntimeStore{DB: db}, timeSource, managementService.Settings, metrics, logger)
	application.runtime = runtimeMonitor
	application.settings = managementService.Settings
	maintenanceService := maintenance.New(db, db.DataDir, timeSource, managementService.Settings, diskMonitor, metrics, eventBus, logger)
	application.maintenance = maintenanceService
	if db.Postgres() {
		application.updates.ConfigurePostgres(diskMonitor, maintenanceService.BackupAvailable())
	}
	routeStore := storage.RouteStore{DB: db}
	routeRegistry := routing.NewRegistry(routeStore)
	if err := routeRegistry.Reload(context.Background()); err != nil {
		return nil, err
	}
	routeService := routing.NewService(routeStore, routeRegistry, timeSource, generator)
	channelService.SetOnStateChange(application.push.ChannelChanged)
	channelService.SetOnChange(func(ctx context.Context) error {
		// 通道变更已提交，管理员关闭页面也要继续同步队列和 Agent 的凭据失效通知。
		ctx = context.WithoutCancel(ctx)
		return errors.Join(routeRegistry.Reload(ctx), queueManager.Reload(ctx))
	})
	templateService.SetOnChange(routeRegistry.Reload)
	application.ingest = ingest.NewWriter(storage.IngestStore{DB: db, Settings: managementService.Settings, Disk: diskMonitor}, routeRegistry, templateEngine, providerRegistry, timeSource, generator, ingest.QueueCapacity, budget)
	application.ingest.SetMetrics(metrics)
	maintenanceService.SetIngestDepth(application.ingest.Depth)
	application.ingest.SetOnCommitted(func(channelIDs []string, digestChanged bool) {
		queueManager.Wake(channelIDs...)
		if digestChanged {
			application.digest.Notify()
		}
	})
	application.server = &http.Server{
		Handler:           httpapi.NewRouter(logger, timeSource, generator, application, authService, channelService, providerRegistry, templateService, config, httpapi.Dependencies{Updates: application.updates, Agents: application.agents, Push: application.push, Routes: routeService, Ingest: application.ingest, Queue: queueService, Digests: digestService, Management: managementService, Events: eventBus, Maintenance: maintenanceService, Metrics: metrics, Runtime: runtimeMonitor}),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return application, nil
}

func (a *App) applyRuntimeSettings(updated management.Settings) error {
	location, err := time.LoadLocation(updated.Timezone)
	if err != nil {
		return err
	}
	reloaded, err := builtin.NewRegistryWithOptions(builtin.RegistryOptions{AllowPrivateWebhookTargets: updated.AllowPrivateWebhook, OutboundProxyURL: updated.OutboundProxyURL, UseOutboundProxy: updated.UseOutboundProxy})
	if err != nil {
		return err
	}
	a.push.EnableMaster(updated.PushEnabled)
	a.providers.Replace(reloaded)
	a.templateEngine.SetLocation(location)
	return nil
}

func (a *App) Ready(ctx context.Context) bool {
	if !a.ready.Load() || a.db == nil {
		return false
	}
	if a.ingest == nil || !a.ingest.Ready() || a.queue == nil || !a.queue.Ready() || a.digest == nil || !a.digest.Ready() || a.db.CheckReady(ctx) != nil {
		return false
	}
	if a.settings == nil {
		return false
	}
	settings, err := a.settings(ctx)
	if err != nil {
		return false
	}
	return a.disk != nil && !operations.EvaluateStorage(a.disk.Snapshot(), settings.MaxDatabaseBytes, settings.MinFreeDiskBytes, settings.MinFreeDiskPercent).Critical
}

func (a *App) Serve(ctx context.Context, listener net.Listener) error {
	startedAt := time.Now()
	a.logger.Info("service startup started", "component", "lifecycle", "phase", "startup")
	ctx, cancelServe := context.WithCancel(ctx)
	defer cancelServe()
	// 试运行阶段只做本地初始化，禁止外部投递或设备接入，失败时可安全恢复快照。
	a.agents.Pause(true)
	if err := a.queue.Start(ctx); err != nil {
		return errors.Join(err, a.shutdown("queue_start_error"))
	}
	if err := a.digest.Start(ctx); err != nil {
		return errors.Join(err, a.shutdown("digest_start_error"))
	}
	settings, err := a.settings(ctx)
	if err != nil {
		return errors.Join(err, listener.Close(), a.shutdown("settings_error"))
	}
	a.push.StartMaster(settings.PushEnabled)
	defer a.push.Close()
	defer a.agents.Close()
	if err := a.agents.StartEmbedded(ctx); err != nil {
		return errors.Join(err, listener.Close(), a.shutdown("embedded_agent_error"))
	}
	if a.socket != "" {
		closeLocal, err := a.agents.ListenLocal(ctx, a.socket)
		if err != nil {
			return errors.Join(err, listener.Close(), a.shutdown("agent_socket_error"))
		}
		defer closeLocal()
	}
	if update.InTrial() {
		a.ready.Store(true)
		ok := a.Ready(ctx)
		a.ready.Store(false)
		if !ok {
			return errors.Join(errors.New("New version failed its startup check"), listener.Close(), a.shutdown("update_not_ready"))
		}
		if err := update.CommitDatabase(ctx, a.db.DataDir, a.db.Options); err != nil {
			return errors.Join(err, listener.Close(), a.shutdown("update_failed"))
		}
		a.updates.Committed()
	}
	a.agents.Pause(false)
	go a.checkUpdates(ctx)
	a.maintenance.Start(ctx)
	a.runtime.Start(ctx)
	a.ready.Store(true)
	a.logger.Info("service ready", "component", "lifecycle", "phase", "ready", "bind", listener.Addr().String(), "duration_ms", time.Since(startedAt).Milliseconds())

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- a.server.Serve(listener)
	}()

	trigger := "server_exit"
	var result error
	select {
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			result = err
		}
	case <-ctx.Done():
		trigger = "signal"
	case <-a.updates.Restarting():
		trigger = "update"
		a.agents.Pause(true)
		cancelServe()
	}
	a.ready.Store(false)
	a.push.Close()
	if trigger != "server_exit" {
		a.logger.Info("HTTP server shutting down", "component", "server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		shutdownErr := a.server.Shutdown(shutdownCtx)
		cancel()
		if shutdownErr != nil {
			_ = a.server.Close()
		}
		serverErr := <-serveErr
		if errors.Is(serverErr, http.ErrServerClosed) {
			serverErr = nil
		}
		result = errors.Join(result, shutdownErr, serverErr)
		if shutdownErr == nil && serverErr == nil {
			a.logger.Info("HTTP server stopped", "component", "server")
		}
	}
	result = errors.Join(result, a.shutdown(trigger))
	if result == nil && trigger == "update" {
		return update.ErrRestart
	}
	return result
}

func (a *App) shutdown(trigger string) error {
	a.shutdownOnce.Do(func() {
		shutdownAt := time.Now()
		a.ready.Store(false)
		a.logger.Info("service shutdown started", "component", "lifecycle", "phase", "shutdown", "trigger", trigger)
		writerCtx, writerCancel := context.WithTimeout(context.Background(), 5*time.Second)
		writerErr := a.ingest.Close(writerCtx)
		writerCancel()
		digestCtx, digestCancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		digestErr := a.digest.Close(digestCtx)
		digestCancel()
		queueCtx, queueCancel := context.WithTimeout(context.Background(), ShutdownTimeout)
		queueErr := a.queue.Close(queueCtx)
		queueCancel()
		maintenanceCtx, maintenanceCancel := context.WithTimeout(context.Background(), 5*time.Second)
		maintenanceErr := a.maintenance.Close(maintenanceCtx)
		maintenanceCancel()
		runtimeCtx, runtimeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		runtimeErr := a.runtime.Close(runtimeCtx)
		runtimeCancel()
		var checkpointErr error
		if !a.db.Postgres() {
			checkpointCtx, checkpointCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, checkpointErr = a.maintenance.Checkpoint(checkpointCtx)
			checkpointCancel()
		}
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
		a.auth.FlushActivity(flushCtx)
		flushCancel()
		a.shutdownErr = errors.Join(writerErr, digestErr, queueErr, maintenanceErr, runtimeErr, checkpointErr)
		a.logger.Info("service shutdown completed", "component", "lifecycle", "phase", "shutdown", "trigger", trigger, "duration_ms", time.Since(shutdownAt).Milliseconds(), "success", a.shutdownErr == nil)
	})
	return a.shutdownErr
}

func (a *App) checkUpdates(ctx context.Context) {
	if !update.Stable(a.updates.Status().Current) {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if s, err := a.settings(ctx); err == nil && s.UpdateInterval > 0 {
			if e := a.updates.Check(ctx, a.agents.GlobalProxy(), false, time.Duration(s.UpdateInterval)*time.Minute); e != nil && ctx.Err() == nil {
				a.logger.Warn("update check failed", "error", e)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

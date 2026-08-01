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
	"github.com/yourname/notifyrelay/internal/httpapi"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/providers/builtin"
	"github.com/yourname/notifyrelay/internal/secrets"
	storage "github.com/yourname/notifyrelay/internal/storage/sqlite"
	"github.com/yourname/notifyrelay/internal/templates"
)

const ShutdownTimeout = 30 * time.Second

type App struct {
	logger *slog.Logger
	server *http.Server
	ready  atomic.Bool
	db     *storage.Database
	auth   *auth.Service
}

func New(logger *slog.Logger, timeSource clock.Clock, generator ids.Generator, db *storage.Database, secretManager *secrets.Manager, templateLocation *time.Location, config httpapi.Config) (*App, error) {
	application := &App{logger: logger, db: db}
	authService := auth.NewService(storage.AuthStore{DB: db}, timeSource, generator)
	providerRegistry := builtin.MustRegistry()
	channelService := channels.NewService(storage.ChannelStore{DB: db}, providerRegistry, secretManager, timeSource, generator)
	templateService := templates.NewService(storage.TemplateStore{DB: db}, providerRegistry, templates.NewEngine(templateLocation), timeSource, generator)
	if err := templateService.Seed(context.Background()); err != nil {
		return nil, err
	}
	application.auth = authService
	application.server = &http.Server{
		Handler:           httpapi.NewRouter(logger, timeSource, generator, application, authService, channelService, providerRegistry, templateService, config),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return application, nil
}

func (a *App) Ready(ctx context.Context) bool {
	if !a.ready.Load() || a.db == nil {
		return false
	}
	return a.db.CheckReady(ctx) == nil
}

func (a *App) Serve(ctx context.Context, listener net.Listener) error {
	a.ready.Store(true)
	a.logger.Info("HTTP server started", "component", "server", "bind", listener.Addr().String())

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- a.server.Serve(listener)
	}()

	select {
	case err := <-serveErr:
		a.ready.Store(false)
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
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
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
		a.auth.FlushActivity(flushCtx)
		flushCancel()
		return nil
	}
}

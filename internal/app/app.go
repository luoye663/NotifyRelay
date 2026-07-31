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

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/httpapi"
	"github.com/yourname/notifyrelay/internal/ids"
)

const ShutdownTimeout = 30 * time.Second

type App struct {
	logger *slog.Logger
	server *http.Server
	ready  atomic.Bool
}

func New(logger *slog.Logger, timeSource clock.Clock, generator ids.Generator) *App {
	application := &App{logger: logger}
	application.server = &http.Server{
		Handler:           httpapi.NewRouter(logger, timeSource, generator, application),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	return application
}

func (a *App) Ready() bool {
	return a.ready.Load()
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
		return nil
	}
}

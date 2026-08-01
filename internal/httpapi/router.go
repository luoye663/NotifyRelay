// Package httpapi assembles the HTTP transport.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/yourname/notifyrelay/internal/auth"
	"github.com/yourname/notifyrelay/internal/channels"
	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/httpapi/admin"
	appmiddleware "github.com/yourname/notifyrelay/internal/httpapi/middleware"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/templates"
)

type Readiness interface {
	Ready(context.Context) bool
}

type Config struct {
	BindLoopback   bool
	SetupToken     string
	TrustedProxies []*net.IPNet
}

func NewRouter(logger *slog.Logger, timeSource clock.Clock, generator ids.Generator, readiness Readiness, authService *auth.Service, channelService *channels.Service, providerRegistry *providers.Registry, templateService *templates.Service, config Config) http.Handler {
	router := chi.NewRouter()
	router.Use(appmiddleware.RequestID(generator, logger))
	router.Use(appmiddleware.Recoverer(logger))
	router.Use(appmiddleware.AccessLog(logger, timeSource))
	router.Use(appmiddleware.BodyLimit(appmiddleware.MaxBodyBytes))

	router.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeStatus(w, http.StatusOK, "ok")
	})
	router.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		if !readiness.Ready(r.Context()) {
			writeStatus(w, http.StatusServiceUnavailable, "not_ready")
			return
		}
		writeStatus(w, http.StatusOK, "ready")
	})
	router.Mount("/api/admin/v1", admin.New(authService, channelService, providerRegistry, templateService, admin.Config{BindLoopback: config.BindLoopback, SetupToken: config.SetupToken, TrustedProxies: config.TrustedProxies}).Routes())

	return router
}

func writeStatus(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": value})
}

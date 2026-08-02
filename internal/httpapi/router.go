// Package httpapi assembles the HTTP transport.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/netip"

	"github.com/go-chi/chi/v5"
	"github.com/yourname/notifyrelay/internal/auth"
	"github.com/yourname/notifyrelay/internal/channels"
	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/digest"
	"github.com/yourname/notifyrelay/internal/events"
	"github.com/yourname/notifyrelay/internal/httpapi/admin"
	appmiddleware "github.com/yourname/notifyrelay/internal/httpapi/middleware"
	publicapi "github.com/yourname/notifyrelay/internal/httpapi/public"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/ingest"
	"github.com/yourname/notifyrelay/internal/maintenance"
	"github.com/yourname/notifyrelay/internal/management"
	"github.com/yourname/notifyrelay/internal/observability"
	"github.com/yourname/notifyrelay/internal/providers"
	"github.com/yourname/notifyrelay/internal/queue"
	"github.com/yourname/notifyrelay/internal/routing"
	"github.com/yourname/notifyrelay/internal/templates"
	webui "github.com/yourname/notifyrelay/web"
)

type Readiness interface {
	Ready(context.Context) bool
}

type Config struct {
	BindLoopback   bool
	SetupToken     string
	TrustedProxies []netip.Prefix
	PublicBaseURL  string
}

type Dependencies struct {
	Routes      *routing.Service
	Ingest      *ingest.Writer
	Queue       *queue.Service
	Digests     *digest.Service
	Management  *management.Service
	Events      *events.Bus
	Maintenance *maintenance.Service
	Metrics     *observability.Metrics
	Runtime     *observability.RuntimeMonitor
}

func NewRouter(logger *slog.Logger, timeSource clock.Clock, generator ids.Generator, readiness Readiness, authService *auth.Service, channelService *channels.Service, providerRegistry *providers.Registry, templateService *templates.Service, config Config, dependencies ...Dependencies) http.Handler {
	router := chi.NewRouter()
	router.Use(appmiddleware.Security(appmiddleware.SecurityConfig{TrustedProxies: config.TrustedProxies, PublicBaseURL: config.PublicBaseURL}))
	router.Use(appmiddleware.RequestID(generator, logger))
	router.Use(appmiddleware.Recoverer(logger))
	router.Use(appmiddleware.AccessLog(logger, timeSource))
	var deps Dependencies
	if len(dependencies) > 0 {
		deps = dependencies[0]
	}
	if deps.Metrics != nil {
		router.Use(appmiddleware.Metrics(deps.Metrics, timeSource))
	}
	router.Use(appmiddleware.APIBodyLimit)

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
	if deps.Metrics != nil {
		router.Handle("/metrics", deps.Metrics.Handler())
	}
	router.Mount("/api/admin/v1", admin.New(authService, channelService, providerRegistry, templateService, admin.Config{BindLoopback: config.BindLoopback, SetupToken: config.SetupToken}, admin.Dependencies{Routes: deps.Routes, Queue: deps.Queue, Digests: deps.Digests, Management: deps.Management, Events: deps.Events, Maintenance: deps.Maintenance, Metrics: deps.Metrics, Runtime: deps.Runtime}).Routes())
	if deps.Ingest != nil {
		router.Mount("/api/v1", publicapi.New(authService, deps.Ingest, timeSource).Routes())
	}
	router.NotFound(webui.Handler().ServeHTTP)

	return router
}

func writeStatus(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": value})
}

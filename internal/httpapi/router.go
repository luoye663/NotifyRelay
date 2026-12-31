// Package httpapi assembles the HTTP transport.
package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/events"
	"github.com/luoye663/NotifyRelay/internal/httpapi/admin"
	appmiddleware "github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	publicapi "github.com/luoye663/NotifyRelay/internal/httpapi/public"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/maintenance"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/update"
	webui "github.com/luoye663/NotifyRelay/web"
)

type Readiness interface {
	Ready(context.Context) bool
}

type Config struct {
	BindLoopback bool
	SetupToken   string
	MetricsToken string
}

type Dependencies struct {
	Updates     *update.Manager
	Agents      *agent.Hub
	Push        *push.Service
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
	router.Use(appmiddleware.Security())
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

	if deps.Agents != nil {
		secure := func(next http.HandlerFunc) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				if !appmiddleware.IsHTTPS(r) {
					http.Error(w, "HTTPS required", http.StatusBadRequest)
					return
				}
				next(w, r)
			}
		}
		router.Get(agent.Path, secure(deps.Agents.ServeHTTP))
		router.Get(wire.DirectoryPath, secure(deps.Agents.Directory))
	}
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
		router.Handle("/metrics", protectMetrics(config.MetricsToken, deps.Metrics.Handler()))
	}
	router.Mount("/api/admin/v1", admin.New(authService, channelService, providerRegistry, templateService, admin.Config{BindLoopback: config.BindLoopback, SetupToken: config.SetupToken}, admin.Dependencies{Updates: deps.Updates, Agents: deps.Agents, Push: deps.Push, Routes: deps.Routes, Queue: deps.Queue, Digests: deps.Digests, Management: deps.Management, Events: deps.Events, Maintenance: deps.Maintenance, Metrics: deps.Metrics, Runtime: deps.Runtime}).Routes())
	if deps.Ingest != nil {
		public := publicapi.New(authService, deps.Ingest, timeSource)
		router.Mount("/api/v1", public.Routes())
		router.Mount("/api/v2", public.RoutesV2())
	}
	router.NotFound(webui.HandlerWithSite(func(ctx context.Context) webui.Site {
		if deps.Management != nil {
			if settings, err := deps.Management.Settings(ctx); err == nil {
				return webui.Site{Title: settings.SiteTitle, Description: settings.SiteDescription}
			}
		}
		return webui.Site{}
	}).ServeHTTP)

	return router
}

func protectMetrics(expectedToken string, next http.Handler) http.Handler {
	token := strings.TrimSpace(expectedToken)
	if token == "" {
		return next
	}
	expected := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		scheme, provided, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || subtle.ConstantTimeCompare([]byte(provided), expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			response.Error(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Metrics authentication failed", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeStatus(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": value})
}

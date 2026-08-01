// Package httpapi assembles the HTTP transport.
package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/yourname/notifyrelay/internal/clock"
	appmiddleware "github.com/yourname/notifyrelay/internal/httpapi/middleware"
	"github.com/yourname/notifyrelay/internal/ids"
)

type Readiness interface {
	Ready(context.Context) bool
}

func NewRouter(logger *slog.Logger, timeSource clock.Clock, generator ids.Generator, readiness Readiness) http.Handler {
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

	return router
}

func writeStatus(w http.ResponseWriter, status int, value string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"status": value})
}

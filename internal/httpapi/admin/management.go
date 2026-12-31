package admin

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/push"
)

func queryInt64(r *http.Request, key string) (int64, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return 0, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < 0 {
		return 0, management.ErrInvalid
	}
	return parsed, nil
}

func queryLimit(r *http.Request) (int, error) {
	value := r.URL.Query().Get("limit")
	if value == "" {
		return 50, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, management.ErrInvalid
	}
	return parsed, nil
}

func (h *Handler) listMessages(w http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r)
	if err != nil {
		managementError(w, r, err)
		return
	}
	from, err := queryInt64(r, "from_ms")
	if err != nil {
		managementError(w, r, err)
		return
	}
	to, err := queryInt64(r, "to_ms")
	if err != nil {
		managementError(w, r, err)
		return
	}
	q := r.URL.Query()
	page, err := h.management.Messages(r.Context(), q.Get("cursor"), limit, management.ListOptions{Query: q.Get("q"), Origin: q.Get("origin"), Status: q.Get("status"), Level: q.Get("level"), Source: q.Get("source"), RouteKey: q.Get("route_key"), FromMS: from, ToMS: to})
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, page)
}
func (h *Handler) getMessage(w http.ResponseWriter, r *http.Request) {
	item, err := h.management.Message(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}
func (h *Handler) cancelMessage(w http.ResponseWriter, r *http.Request) {
	session := currentSession(r)
	client := h.client(r)
	err := h.management.CancelMessage(r.Context(), chi.URLParam(r, "id"), management.Actor{ID: session.UserID, RequestID: client.RequestID, IPAddress: client.IPAddress})
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"cancelled": true})
}
func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	item, err := h.management.Dashboard(r.Context())
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func dashboardRange(r *http.Request, fallback string) (time.Duration, bool) {
	ranges := map[string]time.Duration{"1h": time.Hour, "6h": 6 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}
	value := r.URL.Query().Get("range")
	if value == "" {
		value = fallback
	}
	history, ok := ranges[value]
	return history, ok
}

func (h *Handler) dashboardTrends(w http.ResponseWriter, r *http.Request) {
	history, ok := dashboardRange(r, "24h")
	if !ok {
		managementError(w, r, management.ErrInvalid)
		return
	}
	item, err := h.management.Trends(r.Context(), history)
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) runtimeDashboard(w http.ResponseWriter, r *http.Request) {
	history, ok := dashboardRange(r, "1h")
	if !ok {
		managementError(w, r, management.ErrInvalid)
		return
	}
	item, err := h.runtime.Dashboard(r.Context(), history)
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}
func (h *Handler) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	limit, err := queryLimit(r)
	if err != nil {
		managementError(w, r, err)
		return
	}
	from, err := queryInt64(r, "from_ms")
	if err != nil {
		managementError(w, r, err)
		return
	}
	to, err := queryInt64(r, "to_ms")
	if err != nil {
		managementError(w, r, err)
		return
	}
	q := r.URL.Query()
	page, err := h.management.AuditLogs(r.Context(), q.Get("cursor"), limit, management.ListOptions{Actor: q.Get("actor"), Action: q.Get("action"), Resource: q.Get("resource"), FromMS: from, ToMS: to})
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, page)
}

// 监听地址由部署参数决定，运行状态来自当前进程。两者不接受客户端覆盖。
type settingsView struct {
	IngestMemory *operations.IngestMemory `json:"ingest_memory,omitempty"`
	management.Settings
	ConfirmWSSProxyAccess bool   `json:"confirm_wss_proxy_access,omitempty"`
	PushWSBind            string `json:"push_ws_bind"`
	PushTCPListening      bool   `json:"push_tcp_listening"`
	PushWSListening       bool   `json:"push_ws_listening"`
	PushBind              string `json:"push_bind"`
	PushListening         bool   `json:"push_listening"`
	PushSPKI              string `json:"push_server_spki_sha256,omitempty"`
	PushCertUntil         int64  `json:"push_certificate_expires_at,omitempty"`
}

func (h *Handler) settingsView(item management.Settings) settingsView {
	view := settingsView{Settings: item.Public()}
	if budget := h.management.IngestBudget; budget != nil {
		m := budget.Snapshot()
		view.IngestMemory = &m
	}
	if h.push != nil {
		view.PushBind, view.PushWSBind = h.push.Bind(), h.push.WSBind()
		view.PushTCPListening, view.PushWSListening = h.push.Listening()
		if h.agents != nil {
			view.PushTCPListening, view.PushWSListening = h.agents.Listening()
		}
		view.PushListening = view.PushTCPListening || view.PushWSListening
		view.PushSPKI, view.PushCertUntil = h.push.TLSIdentity()
	}
	return view
}

func (h *Handler) getSettings(w http.ResponseWriter, r *http.Request) {
	item, err := h.management.Settings(r.Context())
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, h.settingsView(item))
}
func (h *Handler) updateSettings(w http.ResponseWriter, r *http.Request) {
	// 旧控制台保存其他设置时会省略新增字段，沿用现值，显式传空字符串才重置网站文案。
	current, err := h.management.Settings(r.Context())
	if err != nil {
		managementError(w, r, err)
		return
	}
	item := settingsView{Settings: management.Settings{
		SiteTitle: current.SiteTitle, SiteDescription: current.SiteDescription,
		IngestMemoryBudgetMiB: current.IngestMemoryBudgetMiB, UpdateInterval: current.UpdateInterval, AgentWSSInnerTLS: current.AgentWSSInnerTLS, PushEnabled: current.PushEnabled, PushPublicAddr: current.PushPublicAddr,
		PushTransportMode: current.PushTransportMode, PushWSSURL: current.PushWSSURL,
		PushWSSInnerTLS: current.PushWSSInnerTLS, PushWSSMaxHeartbeat: current.PushWSSMaxHeartbeat,
	}}
	if !decode(w, r, &item) {
		return
	}
	if (current.PushWSSInnerTLS && !item.PushWSSInnerTLS || current.AgentWSSInnerTLS && !item.AgentWSSInnerTLS) && !item.ConfirmWSSProxyAccess {
		apiError(w, r, http.StatusUnprocessableEntity, "WSS_CONFIRM_REQUIRED", "Disabling inner TLS lets proxies read and modify messages or channel credentials. Explicit confirmation is required")
		return
	}
	session := currentSession(r)
	client := h.client(r)
	updated, err := h.management.UpdateSettings(r.Context(), item.Settings, management.Actor{ID: session.UserID, RequestID: client.RequestID, IPAddress: client.IPAddress})
	if err != nil {
		managementError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, h.settingsView(updated))
}

func managementError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, management.ErrPushWSS):
		apiError(w, r, http.StatusUnprocessableEntity, "INVALID_PUSH_WSS", "Check the connection mode, WSS URL (e.g. wss://push.example.org/v2/push) and heartbeat limit (30–1200 seconds)")
	case errors.Is(err, management.ErrPushAddress):
		apiError(w, r, http.StatusUnprocessableEntity, "INVALID_PUSH_ADDRESS", "Enter a reachable push address such as push.example.org:26549 without a scheme or path")
	case errors.Is(err, push.ErrIdentity):
		apiError(w, r, http.StatusConflict, "PUSH_TLS_FAILED", "Push certificate unavailable. Check system time, database and master key. Settings were not saved")
	case errors.Is(err, push.ErrListen):
		apiError(w, r, http.StatusConflict, "PUSH_BIND_FAILED", "Cannot start the push listener. Check the bind address and ports. Settings were not saved")
	case errors.Is(err, management.ErrInvalid):
		apiErrorReason(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "SETTINGS_INVALID", "Invalid query or settings")
	case errors.Is(err, management.ErrNotFound):
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "RESOURCE_NOT_FOUND", "Resource not found")
	case errors.Is(err, management.ErrConflict):
		apiError(w, r, http.StatusConflict, "STATE_CONFLICT", "Operation not allowed in the current state")
	default:
		internalError(w, r)
	}
}

func (h *Handler) streamEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		apiError(w, r, http.StatusInternalServerError, "STREAM_UNAVAILABLE", "Event stream unavailable")
		return
	}
	session := currentSession(r)
	h.sseMu.Lock()
	if h.sseBySession[session.ID] >= 3 {
		h.sseMu.Unlock()
		apiError(w, r, http.StatusTooManyRequests, "SSE_LIMIT", "Event connection limit reached for this session")
		return
	}
	h.sseBySession[session.ID]++
	if h.metrics != nil {
		h.metrics.SSEConnections.Inc()
	}
	h.sseMu.Unlock()
	defer func() {
		h.sseMu.Lock()
		h.sseBySession[session.ID]--
		if h.sseBySession[session.ID] == 0 {
			delete(h.sseBySession, session.ID)
		}
		if h.metrics != nil {
			h.metrics.SSEConnections.Dec()
		}
		h.sseMu.Unlock()
	}()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	stream, unsubscribe := h.events.Subscribe()
	defer unsubscribe()
	var restarting <-chan struct{}
	if h.updates != nil {
		restarting = h.updates.Restarting()
	}
	heartbeat := time.NewTicker(h.sseHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-restarting:
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		case event, open := <-stream:
			if !open {
				return
			}
			payload, _ := json.Marshal(event)
			eventType := strings.ReplaceAll(event.Type, "\n", "")
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, payload)
			flusher.Flush()
		}
	}
}

// Package admin implements the administrator HTTP API.
package admin

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/events"
	appmiddleware "github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/maintenance"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/turnstile"
	"github.com/luoye663/NotifyRelay/internal/update"
)

type Config struct {
	BindLoopback bool
	SetupToken   string
}
type Handler struct {
	updates      *update.Manager
	agents       *agent.Hub
	push         *push.Service
	auth         *auth.Service
	channels     *channels.Service
	providers    *providers.Registry
	templates    *templates.Service
	routes       *routing.Service
	queue        *queue.Service
	digests      *digest.Service
	management   *management.Service
	maintenance  *maintenance.Service
	metrics      *observability.Metrics
	runtime      *observability.RuntimeMonitor
	events       *events.Bus
	sseMu        sync.Mutex
	sseBySession map[string]int
	sseHeartbeat time.Duration
	config       Config
	turnstile    turnstileVerifier
}
type turnstileVerifier interface {
	Verify(context.Context, string, string, string, string, string) (bool, error)
}
type Dependencies struct {
	Updates     *update.Manager
	Agents      *agent.Hub
	Push        *push.Service
	Routes      *routing.Service
	Queue       *queue.Service
	Digests     *digest.Service
	Management  *management.Service
	Events      *events.Bus
	Maintenance *maintenance.Service
	Metrics     *observability.Metrics
	Runtime     *observability.RuntimeMonitor
}
type sessionKey struct{}

func New(service *auth.Service, channelService *channels.Service, providerRegistry *providers.Registry, templateService *templates.Service, config Config, dependencies ...Dependencies) *Handler {
	handler := &Handler{auth: service, channels: channelService, providers: providerRegistry, templates: templateService, config: config, turnstile: turnstile.New(), sseBySession: map[string]int{}, sseHeartbeat: 20 * time.Second}
	if len(dependencies) > 0 {
		handler.updates = dependencies[0].Updates
		handler.agents = dependencies[0].Agents
		handler.push = dependencies[0].Push
		handler.routes = dependencies[0].Routes
		handler.queue = dependencies[0].Queue
		handler.digests = dependencies[0].Digests
		handler.management = dependencies[0].Management
		handler.events = dependencies[0].Events
		handler.maintenance = dependencies[0].Maintenance
		handler.metrics = dependencies[0].Metrics
		handler.runtime = dependencies[0].Runtime
	}
	return handler
}

func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "ENDPOINT_NOT_FOUND", "Endpoint not found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		apiError(w, r, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
	})
	r.Get("/setup/status", h.setupStatus)
	r.Post("/setup", h.setup)
	r.Post("/auth/login", h.login)
	r.Get("/auth/login-config", h.loginConfig)
	r.Group(func(r chi.Router) {
		r.Use(h.requireSession)
		if h.agents != nil {
			r.Get("/agents/{id}/update", h.agentUpdate)
			r.Get("/agents", h.listAgents)
			r.Get("/agents/performance", h.agentPerformance)
		}
		if h.updates != nil {
			r.Get("/updates", h.updateStatus)
		}
		r.Get("/auth/me", h.me)
		r.Get("/auth/sessions", h.sessions)
		r.Get("/provider-types", h.providerTypes)
		r.Get("/provider-types/{type}", h.providerType)
		r.Get("/channels", h.listChannels)
		r.Get("/channels/{id}", h.getChannel)
		if h.push != nil {
			r.Get("/devices", h.devices)
			r.Get("/channels/{id}/device", h.device)
		}
		r.Get("/channels/{id}/health", h.channelHealth)
		r.Get("/channels/{id}/queue-summary", h.channelQueueSummary)
		r.Get("/templates", h.listTemplates)
		r.Get("/templates/{id}", h.getTemplate)
		if h.routes != nil {
			r.Get("/routes", h.listRoutes)
			r.Get("/routes/{id}", h.getRoute)
		}
		if h.queue != nil {
			r.Get("/deliveries", h.listDeliveries)
			r.Get("/deliveries/{id}", h.getDelivery)
			r.Get("/dead-letters", h.listDeadLetters)
		}
		if h.digests != nil {
			r.Get("/digest-buckets", h.listDigestBuckets)
			r.Get("/digest-buckets/{id}", h.getDigestBucket)
			r.Get("/dashboard/digests", h.digestDashboard)
		}
		if h.management != nil {
			r.Get("/dashboard", h.dashboard)
			r.Get("/dashboard/trends", h.dashboardTrends)
			r.Get("/messages", h.listMessages)
			r.Get("/messages/{id}", h.getMessage)
			r.Get("/audit-logs", h.listAuditLogs)
			r.Get("/settings", h.getSettings)
		}
		if h.runtime != nil {
			r.Get("/dashboard/runtime", h.runtimeDashboard)
		}
		if h.events != nil {
			r.Get("/events", h.streamEvents)
		}
		r.Group(func(r chi.Router) {
			r.Use(h.requireMutation)
			if h.agents != nil {
				r.Post("/agents/{id}/update/{action}", h.agentUpdate)
				r.Post("/agents", h.changeAgent)
			}
			if h.updates != nil {
				r.Post("/updates/{action}", h.changeUpdate)
			}
			r.Post("/auth/logout", h.logout)
			r.Post("/auth/password", h.password)
			r.Post("/auth/re-auth", h.reauth)
			r.Delete("/auth/sessions/{id}", h.deleteSession)
			r.Post("/api-tokens", h.createToken)
			r.Post("/api-tokens/unlock", h.unlockTokenVault)
			r.Post("/api-tokens/lock", h.lockTokenVault)
			r.Put("/api-tokens/{id}", h.updateToken)
			r.Post("/api-tokens/{id}/reveal", h.revealToken)
			r.Post("/api-tokens/{id}/rotate", h.rotateToken)
			r.Post("/api-tokens/{id}/revoke", h.revokeToken)
			r.Delete("/api-tokens/{id}", h.deleteToken)
			r.Post("/channels", h.createChannel)
			if h.push != nil {
				r.Post("/channels/{id}/device/{action}", h.device)
			}
			r.Put("/channels/{id}", h.updateChannel)
			r.Post("/channels/{id}/enable", h.enableChannel)
			r.Post("/channels/{id}/disable", h.disableChannel)
			r.Post("/channels/{id}/archive", h.archiveChannel)
			r.Post("/channels/{id}/clone", h.cloneChannel)
			r.Post("/channels/{id}/test", h.testChannel)
			r.Post("/templates", h.createTemplate)
			r.Put("/templates/{id}", h.updateTemplate)
			r.Delete("/templates/{id}", h.deleteTemplate)
			r.Post("/templates/{id}/clone", h.cloneTemplate)
			r.Post("/templates/{id}/archive", h.archiveTemplate)
			r.Post("/templates/analyze", h.analyzeTemplate)
			r.Post("/templates/preview", h.previewTemplate)
			if h.routes != nil {
				r.Post("/routes", h.createRoute)
				r.Put("/routes/{id}", h.updateRoute)
				r.Delete("/routes/{id}", h.deleteRoute)
				r.Post("/routes/reorder", h.reorderRoutes)
				r.Post("/routes/test-match", h.testRouteMatch)
				r.Post("/routes/preview", h.previewRoute)
				r.Post("/routes/preview-set", h.previewRouteSet)
				r.Post("/routes/apply", h.applyRouteSet)
			}
			if h.queue != nil {
				r.Post("/deliveries/{id}/retry-now", h.retryDelivery)
				r.Post("/deliveries/{id}/replay", h.replayDelivery)
				r.Post("/deliveries/{id}/cancel", h.cancelDelivery)
				r.Post("/dead-letters/replay-batch", h.replayDeadBatch)
				r.Post("/dead-letters/cancel-batch", h.cancelDeadBatch)
			}
			if h.digests != nil {
				r.Post("/digest-buckets/{id}/close", h.closeDigestBucket)
				r.Post("/digest-buckets/{id}/retry", h.retryDigestBucket)
			}
			if h.management != nil {
				r.Post("/messages/{id}/cancel", h.cancelMessage)
				r.Put("/settings", h.updateSettings)
			}
			if h.maintenance != nil {
				r.Post("/maintenance/checkpoint", h.checkpoint)
				r.Post("/maintenance/integrity-check", h.integrityCheck)
				r.Post("/backups", h.createBackup)
			}
		})
		if h.maintenance != nil {
			r.Get("/backups", h.listBackups)
		}
		r.Get("/api-tokens", h.listTokens)
	})
	return r
}

func (h *Handler) loginConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	// 登录前公开的字段单独列出，避免把其他系统设置带入响应。
	var result struct {
		SiteTitle        string `json:"site_title"`
		SiteDescription  string `json:"site_description"`
		TurnstileEnabled bool   `json:"turnstile_enabled"`
		TurnstileSiteKey string `json:"turnstile_site_key"`
	}
	if h.management != nil {
		settings, err := h.management.Settings(r.Context())
		if err != nil {
			internalError(w, r)
			return
		}
		result.SiteTitle = settings.SiteTitle
		result.SiteDescription = settings.SiteDescription
		result.TurnstileEnabled = settings.TurnstileEnabled
		if settings.TurnstileEnabled {
			result.TurnstileSiteKey = settings.TurnstileSiteKey
		}
	}
	response.JSON(w, r, http.StatusOK, result)
}

func (h *Handler) providerTypes(w http.ResponseWriter, r *http.Request) {
	response.JSON(w, r, http.StatusOK, map[string]any{"items": h.providers.Definitions()})
}

func (h *Handler) providerType(w http.ResponseWriter, r *http.Request) {
	provider, err := h.providers.Provider(chi.URLParam(r, "type"))
	if errors.Is(err, providers.ErrProviderNotFound) {
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "PROVIDER_NOT_FOUND", "Provider type not found")
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, provider.Definition())
}

func (h *Handler) setupStatus(w http.ResponseWriter, r *http.Request) {
	available, err := h.auth.SetupStatus(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"available": available, "requires_token": !h.config.BindLoopback})
}
func (h *Handler) setup(w http.ResponseWriter, r *http.Request) {
	if !appmiddleware.ValidSameOrigin(r) {
		_ = h.auth.RecordSecurityAudit(r.Context(), "auth.setup.origin_rejected", "admin_user", "", h.client(r), nil)
		forbidden(w, r, "ORIGIN_REJECTED", "Untrusted request origin")
		return
	}
	client := h.client(r)
	var request struct{ Username, Password, SetupToken string }
	if !decode(w, r, &request) {
		return
	}
	if h.auth.SetupRateLimited(request.Username, client) {
		apiError(w, r, http.StatusTooManyRequests, "SETUP_LOCKED", "Setup temporarily locked. Try again later")
		return
	}
	if h.config.BindLoopback {
		if ip, err := netip.ParseAddr(client.IPAddress); err != nil || !ip.IsLoopback() {
			h.auth.RecordSetupFailure(r.Context(), request.Username, "remote_address", client)
			forbidden(w, r, "SETUP_NOT_ALLOWED", "Setup is restricted to local access")
			return
		}
	} else {
		if !secureStringEqual(request.SetupToken, h.config.SetupToken) || h.config.SetupToken == "" {
			h.auth.RecordSetupFailure(r.Context(), request.Username, "invalid_setup_token", client)
			forbidden(w, r, "SETUP_TOKEN_INVALID", "Invalid setup token")
			return
		}
		h.finishSetup(w, r, request.Username, request.Password, client)
		return
	}
	h.finishSetup(w, r, request.Username, request.Password, client)
}
func (h *Handler) finishSetup(w http.ResponseWriter, r *http.Request, username, password string, client auth.Client) {
	user, credentials, err := h.auth.Setup(r.Context(), username, password, client)
	if err != nil {
		if errors.Is(err, auth.ErrLoginLocked) {
			apiError(w, r, http.StatusTooManyRequests, "SETUP_LOCKED", "Setup temporarily locked. Try again later")
			return
		}
		if errors.Is(err, auth.ErrSetupComplete) {
			_ = h.auth.RecordSecurityAudit(r.Context(), "auth.setup.closed", "admin_user", "", client, nil)
			apiError(w, r, http.StatusConflict, "SETUP_COMPLETE", "Setup already completed")
			return
		}
		validationOrInternal(w, r, err)
		return
	}
	h.setCookies(w, r, credentials.SessionToken, credentials.CSRFToken, credentials.Session.ExpiresAt)
	response.JSON(w, r, http.StatusCreated, map[string]any{"user": userResponse(user.ID, user.Username), "csrf_token": credentials.CSRFToken, "build_info": buildinfo.Current()})
}
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	if !appmiddleware.ValidSameOrigin(r) {
		_ = h.auth.RecordSecurityAudit(r.Context(), "auth.login.origin_rejected", "admin_user", "", h.client(r), nil)
		forbidden(w, r, "ORIGIN_REJECTED", "Untrusted request origin")
		return
	}
	var request struct {
		Username, Password string
		TurnstileToken     string `json:"turnstile_token"`
	}
	if !decode(w, r, &request) {
		return
	}
	client := h.client(r)
	if h.auth.LoginRateLimited(request.Username, client) {
		apiError(w, r, http.StatusTooManyRequests, "LOGIN_LOCKED", "Login temporarily locked. Try again later")
		return
	}
	if h.management != nil {
		settings, err := h.management.Settings(r.Context())
		if err != nil {
			internalError(w, r)
			return
		}
		if settings.TurnstileEnabled {
			proxyURL := ""
			if settings.UseOutboundProxy {
				proxyURL = settings.OutboundProxyURL
			}
			valid, verifyErr := h.turnstile.Verify(r.Context(), request.TurnstileToken, settings.TurnstileSecretKey, client.IPAddress, appmiddleware.RequestHostname(r), proxyURL)
			if verifyErr != nil {
				_ = h.auth.RecordSecurityAudit(r.Context(), "auth.login.turnstile_failed", "admin_user", "", client, map[string]any{"reason": "verification_unavailable"})
				apiError(w, r, http.StatusServiceUnavailable, "TURNSTILE_UNAVAILABLE", "Verification service temporarily unavailable. Try again later")
				return
			}
			if !valid {
				_ = h.auth.RecordSecurityAudit(r.Context(), "auth.login.turnstile_failed", "admin_user", "", client, map[string]any{"reason": "invalid_challenge"})
				apiError(w, r, http.StatusUnauthorized, "TURNSTILE_INVALID", "Verification failed. Verify again")
				return
			}
		}
	}
	user, credentials, err := h.auth.Login(r.Context(), request.Username, request.Password, client)
	if err != nil {
		if errors.Is(err, auth.ErrLoginLocked) {
			apiError(w, r, http.StatusTooManyRequests, "LOGIN_LOCKED", "Login temporarily locked. Try again later")
			return
		}
		if errors.Is(err, auth.ErrInvalidCredentials) {
			apiErrorReason(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "LOGIN_INVALID", "Invalid username or password")
			return
		}
		internalError(w, r)
		return
	}
	h.setCookies(w, r, credentials.SessionToken, credentials.CSRFToken, credentials.Session.ExpiresAt)
	response.JSON(w, r, http.StatusOK, map[string]any{"user": userResponse(user.ID, user.Username), "csrf_token": credentials.CSRFToken, "build_info": buildinfo.Current()})
}
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	session := currentSession(r)
	response.JSON(w, r, http.StatusOK, map[string]any{"user": userResponse(session.UserID, session.Username), "build_info": buildinfo.Current()})
}
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.Logout(r.Context(), currentSession(r), h.client(r)); err != nil {
		internalError(w, r)
		return
	}
	h.clearCookie(w, r)
	response.JSON(w, r, http.StatusOK, map[string]bool{"logged_out": true})
}
func (h *Handler) password(w http.ResponseWriter, r *http.Request) {
	var request struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !decode(w, r, &request) {
		return
	}
	csrf, err := h.auth.ChangePassword(r.Context(), currentSession(r), request.CurrentPassword, request.NewPassword, h.client(r))
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			_ = h.auth.RecordAdminAudit(r.Context(), currentSession(r), "auth.password.failed", "admin_user", currentSession(r).UserID, h.client(r), map[string]any{"reason": "invalid_credentials"})
			apiErrorReason(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "CURRENT_PASSWORD_INVALID", "Incorrect current password")
			return
		}
		validationOrInternal(w, r, err)
		return
	}
	h.setCSRFCookie(w, r, csrf, currentSession(r).ExpiresAt)
	response.JSON(w, r, http.StatusOK, map[string]string{"csrf_token": csrf})
}
func (h *Handler) sessions(w http.ResponseWriter, r *http.Request) {
	items, err := h.auth.Sessions(r.Context(), currentSession(r))
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"items": items})
}
func (h *Handler) deleteSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	deleted, err := h.auth.RevokeSession(r.Context(), currentSession(r), id, h.client(r))
	if err != nil {
		internalError(w, r)
		return
	}
	if !deleted {
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "SESSION_NOT_FOUND", "Session not found")
		return
	}
	if id == currentSession(r).ID {
		h.clearCookie(w, r)
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"revoked": true})
}

type tokenRequest struct {
	Name              string     `json:"name"`
	Scopes            []string   `json:"scopes"`
	AllowedChannelIDs []string   `json:"allowed_channel_ids"`
	DefaultRouteKey   string     `json:"default_route_key"`
	RejectIfNoRoute   bool       `json:"reject_if_no_route"`
	RatePerSecond     *float64   `json:"rate_per_second"`
	Burst             *int       `json:"burst"`
	ExpiresAt         *time.Time `json:"expires_at"`
	Enabled           *bool      `json:"enabled,omitempty"`
}

func (h *Handler) listTokens(w http.ResponseWriter, r *http.Request) {
	items, err := h.auth.ListAPITokens(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	vaultInitialized, err := h.auth.VaultInitialized(r.Context(), currentSession(r).UserID)
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{
		"items":              tokenResponses(items),
		"vault_initialized":  vaultInitialized,
		"reveal_ttl_seconds": int(h.auth.TokenRevealTTL(r.Context()).Seconds()),
	})
}
func (h *Handler) createToken(w http.ResponseWriter, r *http.Request) {
	var request tokenRequest
	if !decode(w, r, &request) {
		return
	}
	rate, burst := 100.0, 200
	if request.RatePerSecond != nil {
		rate = *request.RatePerSecond
	}
	if request.Burst != nil {
		burst = *request.Burst
	}
	item, value, err := h.auth.CreateAPITokenWithOptions(r.Context(), currentSession(r), auth.APITokenOptions{Name: request.Name, Scopes: request.Scopes, AllowedChannelIDs: request.AllowedChannelIDs, DefaultRouteKey: request.DefaultRouteKey, RejectIfNoRoute: request.RejectIfNoRoute, RatePerSecond: rate, Burst: burst, ExpiresAt: request.ExpiresAt, Enabled: true}, h.client(r))
	if err != nil {
		validationOrInternal(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	result := tokenResponse(item)
	result["token"] = value
	response.JSON(w, r, http.StatusCreated, result)
}
func (h *Handler) unlockTokenVault(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Password string `json:"password"`
	}
	if !decode(w, r, &request) {
		return
	}
	unlock, err := h.auth.UnlockTokenVault(r.Context(), currentSession(r), request.Password, h.client(r))
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidCredentials):
			apiErrorReason(w, r, http.StatusUnauthorized, "INVALID_CREDENTIALS", "ADMIN_PASSWORD_INVALID", "Incorrect administrator password")
		case errors.Is(err, auth.ErrLoginLocked):
			apiError(w, r, http.StatusTooManyRequests, "REAUTH_LOCKED", "Password verification temporarily locked. Try again later")
		default:
			internalError(w, r)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, r, http.StatusOK, map[string]any{
		"grant_token":        unlock.GrantToken,
		"expires_at":         unlock.ExpiresAt,
		"expires_in_seconds": unlock.TTLSeconds,
	})
}
func (h *Handler) lockTokenVault(w http.ResponseWriter, r *http.Request) {
	if err := h.auth.LockTokenVault(r.Context(), currentSession(r), r.Header.Get("X-Token-Vault-Grant"), h.client(r)); err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"locked": true})
}
func (h *Handler) revealToken(w http.ResponseWriter, r *http.Request) {
	revealed, err := h.auth.RevealAPIToken(r.Context(), currentSession(r), r.Header.Get("X-Token-Vault-Grant"), chi.URLParam(r, "id"), h.client(r))
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrVaultLocked):
			apiError(w, r, http.StatusForbidden, "VAULT_LOCKED", "Token vault is locked or expired. Enter the administrator password again")
		case errors.Is(err, auth.ErrNotFound):
			apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "TOKEN_NOT_FOUND", "API token not found")
		case errors.Is(err, auth.ErrTokenSecretUnavailable):
			apiError(w, r, http.StatusConflict, "TOKEN_SECRET_UNAVAILABLE", "Legacy and revoked tokens cannot be revealed. Rotate the token to store a new encrypted secret")
		default:
			internalError(w, r)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, r, http.StatusOK, map[string]any{
		"id":         revealed.ID,
		"prefix":     revealed.Prefix,
		"token":      revealed.Token,
		"expires_at": revealed.ExpiresAt,
	})
}
func (h *Handler) updateToken(w http.ResponseWriter, r *http.Request) {
	var request tokenRequest
	if !decode(w, r, &request) {
		return
	}
	enabled := true
	if request.Enabled != nil {
		enabled = *request.Enabled
	}
	rate, burst := 100.0, 200
	if request.RatePerSecond != nil {
		rate = *request.RatePerSecond
	}
	if request.Burst != nil {
		burst = *request.Burst
	}
	item := auth.APIToken{ID: chi.URLParam(r, "id"), Name: request.Name, Scopes: request.Scopes, AllowedChannelIDs: request.AllowedChannelIDs, DefaultRouteKey: request.DefaultRouteKey, RejectIfNoRoute: request.RejectIfNoRoute, RatePerSecond: rate, Burst: burst, ExpiresAt: request.ExpiresAt, Enabled: enabled}
	if err := h.auth.UpdateAPIToken(r.Context(), currentSession(r), item, h.client(r)); err != nil {
		notFoundValidationOrInternal(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"updated": true})
}
func (h *Handler) rotateToken(w http.ResponseWriter, r *http.Request) {
	value, revealable, err := h.auth.RotateAPIToken(r.Context(), currentSession(r), chi.URLParam(r, "id"), h.client(r))
	if err != nil {
		notFoundValidationOrInternal(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, r, http.StatusOK, map[string]any{"token": value, "revealable": revealable})
}
func (h *Handler) revokeToken(w http.ResponseWriter, r *http.Request) {
	changed, err := h.auth.RevokeAPIToken(r.Context(), currentSession(r), chi.URLParam(r, "id"), h.client(r))
	if err != nil {
		internalError(w, r)
		return
	}
	if !changed {
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "TOKEN_INACTIVE", "API token not found or revoked")
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"revoked": true})
}
func (h *Handler) deleteToken(w http.ResponseWriter, r *http.Request) {
	err := h.auth.DeleteAPIToken(r.Context(), currentSession(r), chi.URLParam(r, "id"), h.client(r))
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrNotFound):
			apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "TOKEN_NOT_FOUND", "API token not found")
		case errors.Is(err, auth.ErrTokenNotRevoked):
			apiError(w, r, http.StatusConflict, "TOKEN_NOT_REVOKED", "Only revoked API tokens can be deleted")
		case errors.Is(err, auth.ErrTokenDeleteCooldown):
			apiError(w, r, http.StatusConflict, "TOKEN_DELETE_COOLDOWN", "Wait 24 hours after revocation before deleting an API token")
		default:
			internalError(w, r)
		}
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"deleted": true})
}

func (h *Handler) requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(auth.SessionCookieName)
		if err != nil {
			unauthorized(w, r)
			return
		}
		session, err := h.auth.AuthenticateSession(r.Context(), cookie.Value)
		if err != nil {
			h.clearCookie(w, r)
			unauthorized(w, r)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, session)))
	})
}
func (h *Handler) requireMutation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !appmiddleware.ValidSameOrigin(r) {
			_ = h.auth.RecordAdminAudit(r.Context(), currentSession(r), "auth.origin_rejected", "admin_session", currentSession(r).ID, h.client(r), nil)
			forbidden(w, r, "ORIGIN_REJECTED", "Untrusted request origin")
			return
		}
		if !auth.VerifyCSRF(currentSession(r), r.Header.Get("X-CSRF-Token")) {
			_ = h.auth.RecordAdminAudit(r.Context(), currentSession(r), "auth.csrf_rejected", "admin_session", currentSession(r).ID, h.client(r), nil)
			forbidden(w, r, "CSRF_REJECTED", "CSRF validation failed")
			return
		}
		next.ServeHTTP(w, r)
	})
}
func currentSession(r *http.Request) auth.Session {
	item, _ := r.Context().Value(sessionKey{}).(auth.Session)
	return item
}
func (h *Handler) client(r *http.Request) auth.Client {
	return auth.Client{IPAddress: appmiddleware.ClientIP(r), UserAgent: r.UserAgent(), RequestID: appmiddleware.RequestIDFromContext(r.Context())}
}
func (h *Handler) setCookies(w http.ResponseWriter, r *http.Request, session, csrf string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookieName, Value: session, Path: "/", HttpOnly: true, Secure: appmiddleware.IsHTTPS(r), SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: int(auth.SessionAbsolute.Seconds())})
	h.setCSRFCookie(w, r, csrf, expires)
}
func (h *Handler) setCSRFCookie(w http.ResponseWriter, r *http.Request, value string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{Name: auth.CSRFCookieName, Value: value, Path: "/", HttpOnly: false, Secure: appmiddleware.IsHTTPS(r), SameSite: http.SameSiteStrictMode, Expires: expires, MaxAge: int(auth.SessionAbsolute.Seconds())})
}
func (h *Handler) clearCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: auth.SessionCookieName, Path: "/", HttpOnly: true, Secure: appmiddleware.IsHTTPS(r), SameSite: http.SameSiteStrictMode, Expires: time.Unix(1, 0), MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: auth.CSRFCookieName, Path: "/", HttpOnly: false, Secure: appmiddleware.IsHTTPS(r), SameSite: http.SameSiteStrictMode, Expires: time.Unix(1, 0), MaxAge: -1})
}
func decode(w http.ResponseWriter, r *http.Request, destination any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body too large", nil)
			return false
		}
		response.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON request", nil)
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		response.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON request", nil)
		return false
	}
	return true
}
func userResponse(id, username string) map[string]string {
	return map[string]string{"id": id, "username": username}
}
func tokenResponses(items []auth.APIToken) []map[string]any {
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		result = append(result, tokenResponse(item))
	}
	return result
}
func tokenResponse(item auth.APIToken) map[string]any {
	return map[string]any{"id": item.ID, "name": item.Name, "prefix": item.Prefix, "scopes": item.Scopes, "allowed_channel_ids": item.AllowedChannelIDs, "default_route_key": item.DefaultRouteKey, "reject_if_no_route": item.RejectIfNoRoute, "rate_per_second": item.RatePerSecond, "burst": item.Burst, "enabled": item.Enabled, "revealable": item.Revealable, "expires_at": item.ExpiresAt, "last_used_at": item.LastUsedAt, "created_at": item.CreatedAt, "updated_at": item.UpdatedAt, "revoked_at": item.RevokedAt}
}
func secureStringEqual(left, right string) bool {
	return subtle.ConstantTimeCompare([]byte(left), []byte(right)) == 1
}
func apiErrorReason(w http.ResponseWriter, r *http.Request, status int, code, reason, message string) {
	response.WriteError(w, r, status, response.ErrorBody{Code: code, Reason: reason, Message: message})
}

func fieldErrors(w http.ResponseWriter, r *http.Request, reason, message string, fields providers.ValidationErrors) {
	details := make(map[string]string, len(fields))
	for k, issue := range fields {
		details[k] = issue.Message
	}
	response.WriteError(w, r, http.StatusUnprocessableEntity, response.ErrorBody{Code: "VALIDATION_FAILED", Reason: reason, Message: message, Details: details, FieldErrors: fields})
}

func apiError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	response.Error(w, r, status, code, message, nil)
}
func forbidden(w http.ResponseWriter, r *http.Request, code, message string) {
	apiError(w, r, http.StatusForbidden, code, message)
}
func unauthorized(w http.ResponseWriter, r *http.Request) {
	apiError(w, r, http.StatusUnauthorized, "UNAUTHORIZED", "Administrator login required")
}
func internalError(w http.ResponseWriter, r *http.Request) {
	apiError(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error")
}
func validationOrInternal(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrAllowedChannels) {
		apiErrorReason(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "CHANNEL_ALLOWLIST_INVALID", "Direct delivery requires 1–500 unique system IDs of unarchived channels in allowed_channel_ids")
		return
	}
	var issue auth.InputError
	if errors.As(err, &issue) {
		apiErrorReason(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", issue.Reason, issue.Message)
		return
	}
	internalError(w, r)
}
func notFoundValidationOrInternal(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrNotFound) {
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "RESOURCE_NOT_FOUND", "Resource not found")
		return
	}
	validationOrInternal(w, r, err)
}

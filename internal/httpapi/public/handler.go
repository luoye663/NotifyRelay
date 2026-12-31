// Package public implements bearer-authenticated message ingestion APIs.
package public

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/clock"
	appmiddleware "github.com/luoye663/NotifyRelay/internal/httpapi/middleware"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/ingest"
)

type Handler struct {
	auth    *auth.Service
	writer  *ingest.Writer
	clock   clock.Clock
	limiter *tokenLimiter
	v2      bool
}

func New(authService *auth.Service, writer *ingest.Writer, timeSource clock.Clock) *Handler {
	return &Handler{auth: authService, writer: writer, clock: timeSource, limiter: newTokenLimiter()}
}

// 两个版本使用独立的请求契约，共享同一个令牌限流器。
func (h Handler) RoutesV2() http.Handler {
	h.v2 = true
	return h.Routes()
}

func (h *Handler) messageLocation(id string) string {
	if h.v2 {
		return "/api/v2/messages/" + id
	}
	return "/api/v1/messages/" + id
}

func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/push", h.admit(ingest.MaxSingleBody, h.simplePush))
	r.Post("/push", h.admit(ingest.MaxSingleBody, h.simplePush))
	r.With(h.auth.RequireAPIToken("messages:send")).Post("/messages", h.admit(ingest.MaxSingleBody, h.message))
	r.With(h.auth.RequireAPIToken("messages:send")).Post("/messages/batch", h.admit(ingest.MaxBatchBody, h.batch))
	r.With(h.auth.RequireAPIToken("messages:read:self")).Get("/messages/{id}", h.status)
	return r
}

func (h *Handler) simplePush(w http.ResponseWriter, r *http.Request, a *admission) {
	w.Header().Set("Cache-Control", "no-store")
	values, ok := decodeSimplePush(w, r)
	if !ok {
		return
	}
	token, ok := h.authenticateSimplePush(w, r, values.Get("token"))
	if !ok {
		return
	}
	content, present := values["content"]
	if !present || content[0] == "" {
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "Invalid message parameters", map[string]string{"message": "content is required"})
		return
	}
	input := ingest.MessageInput{Title: values.Get("title"), Content: content[0], GroupKey: values.Get("group_key"), RouteKey: values.Get("route_key")}
	if !h.allow(w, r, token, 1) {
		return
	}
	result, ok := h.submit(w, r, a, token, []ingest.MessageInput{input}, "")
	if ok {
		w.Header().Set("Location", h.messageLocation(result.Messages[0].MessageID))
		response.JSON(w, r, http.StatusAccepted, result.Messages[0])
	}
}

func decodeSimplePush(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	var (
		values url.Values
		err    error
	)
	switch r.Method {
	case http.MethodGet:
		values, err = url.ParseQuery(r.URL.RawQuery)
	case http.MethodPost:
		if r.URL.RawQuery != "" {
			response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Simple POST parameters must be sent as form data", nil)
			return nil, false
		}
		mediaType, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if parseErr != nil || mediaType != "application/x-www-form-urlencoded" {
			response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Simple POST only supports application/x-www-form-urlencoded", nil)
			return nil, false
		}
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			if memoryError(w, r, readErr) {
				return nil, false
			}
			var tooLarge *http.MaxBytesError
			if errors.As(readErr, &tooLarge) {
				response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body too large", nil)
			} else {
				response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Invalid form parameters", nil)
			}
			return nil, false
		}
		values, err = url.ParseQuery(string(body))
	}
	if err != nil {
		response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Invalid simple push parameters", nil)
		return nil, false
	}
	allowed := map[string]bool{"token": true, "title": true, "content": true, "group_key": true, "route_key": true}
	for key, items := range values {
		if !allowed[key] || len(items) != 1 {
			response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Unknown or duplicate simple push parameters", nil)
			return nil, false
		}
	}
	return values, true
}

func (h *Handler) authenticateSimplePush(w http.ResponseWriter, r *http.Request, parameterToken string) (auth.TokenMetadata, bool) {
	ip := auth.RequestClientIP(r)
	if limited, retryAfter := h.auth.APITokenAuthRateLimited(ip); limited {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		response.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "Too many authentication failures. Try again later", nil)
		return auth.TokenMetadata{}, false
	}
	value := parameterToken
	authorization := r.Header.Get("Authorization")
	if authorization != "" {
		scheme, bearerToken, ok := strings.Cut(authorization, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || bearerToken == "" {
			h.auth.RecordAPITokenAuthFailure(ip)
			response.Error(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Invalid API token", nil)
			return auth.TokenMetadata{}, false
		}
		if value != "" && value != bearerToken {
			response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Token parameter does not match Authorization", nil)
			return auth.TokenMetadata{}, false
		}
		value = bearerToken
	}
	item, err := h.auth.AuthenticateAPIToken(r.Context(), value, "messages:send")
	if err != nil {
		if errors.Is(err, auth.ErrScope) {
			response.Error(w, r, http.StatusForbidden, "SCOPE_DENIED", "Insufficient API token permissions", nil)
		} else {
			h.auth.RecordAPITokenAuthFailure(ip)
			response.Error(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "Invalid API token", nil)
		}
		return auth.TokenMetadata{}, false
	}
	return item, true
}

func (h *Handler) message(w http.ResponseWriter, r *http.Request, a *admission) {
	input, ok := h.decodeMessage(w, r)
	if !ok {
		return
	}
	headerKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	bodyKey := strings.TrimSpace(input.IdempotencyKey)
	if headerKey != "" && bodyKey != "" && headerKey != bodyKey {
		response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Idempotency-Key header does not match idempotency_key in the body", nil)
		return
	}
	token, _ := auth.APITokenFromContext(r.Context())
	if !h.allow(w, r, token, 1) {
		return
	}
	result, ok := h.submit(w, r, a, token, []ingest.MessageInput{input}, headerKey)
	if ok {
		w.Header().Set("Location", h.messageLocation(result.Messages[0].MessageID))
		response.JSON(w, r, http.StatusAccepted, result.Messages[0])
	}
}

func (h *Handler) decodeMessage(w http.ResponseWriter, r *http.Request) (ingest.MessageInput, bool) {
	contentType := strings.TrimSpace(r.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = "application/json"
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Only application/json or text/plain is supported", nil)
		return ingest.MessageInput{}, false
	}
	switch mediaType {
	case "application/json":
		if h.v2 {
			var request messageV2
			if !decodeJSONV2(w, r, &request) {
				return ingest.MessageInput{}, false
			}
			return request.input(w, r, -1)
		}
		var input ingest.MessageInput
		return input, decode(w, r, &input)
	case "text/plain":
		return decodePlainTextMessage(w, r)
	default:
		response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Only application/json or text/plain is supported", nil)
		return ingest.MessageInput{}, false
	}
}

func decodePlainTextMessage(w http.ResponseWriter, r *http.Request) (ingest.MessageInput, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		response.Error(w, r, http.StatusBadRequest, "INVALID_QUERY", "Invalid query parameters", nil)
		return ingest.MessageInput{}, false
	}
	allowed := map[string]bool{
		"title":          true,
		"route_key":      true,
		"level":          true,
		"source":         true,
		"group_key":      true,
		"content_format": true,
	}
	for key, items := range values {
		if !allowed[key] || len(items) != 1 {
			response.Error(w, r, http.StatusBadRequest, "INVALID_QUERY", "Unknown or duplicate plain text query parameters", nil)
			return ingest.MessageInput{}, false
		}
	}
	body, readErr := io.ReadAll(r.Body)
	if readErr != nil {
		if memoryError(w, r, readErr) {
			return ingest.MessageInput{}, false
		}
		var tooLarge *http.MaxBytesError
		if errors.As(readErr, &tooLarge) {
			response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body too large", nil)
		} else {
			response.Error(w, r, http.StatusBadRequest, "INVALID_BODY", "Cannot read request body", nil)
		}
		return ingest.MessageInput{}, false
	}
	content := string(body)
	if content == "" {
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "Invalid message parameters", map[string]string{"message": "content is required"})
		return ingest.MessageInput{}, false
	}
	paramOrHeader := func(queryKey, headerKey string) string {
		if items, ok := values[queryKey]; ok && items[0] != "" {
			return items[0]
		}
		return r.Header.Get(headerKey)
	}
	return ingest.MessageInput{
		Title:         paramOrHeader("title", "X-Title"),
		Content:       content,
		ContentFormat: strings.TrimSpace(paramOrHeader("content_format", "X-Content-Format")),
		Level:         strings.TrimSpace(paramOrHeader("level", "X-Level")),
		Source:        strings.TrimSpace(paramOrHeader("source", "X-Source")),
		GroupKey:      paramOrHeader("group_key", "X-Group-Key"),
		RouteKey:      strings.TrimSpace(paramOrHeader("route_key", "X-Route-Key")),
	}, true
}

func (h *Handler) batch(w http.ResponseWriter, r *http.Request, a *admission) {
	if contentType := strings.TrimSpace(r.Header.Get("Content-Type")); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Batch requests require application/json", nil)
			return
		}
	}
	var messages []ingest.MessageInput
	if h.v2 {
		request := batchRequest[messageV2]{Atomic: new(true)}
		if !decodeJSONV2(w, r, &request) || !request.valid(w, r) {
			return
		}
		messages = make([]ingest.MessageInput, len(request.Messages))
		for i := range request.Messages {
			input, ok := request.Messages[i].input(w, r, i)
			if !ok {
				return
			}
			messages[i] = input
		}
	} else {
		var request batchRequest[ingest.MessageInput]
		if !decode(w, r, &request) || !request.valid(w, r) {
			return
		}
		messages = request.Messages
	}
	token, _ := auth.APITokenFromContext(r.Context())
	if !h.allow(w, r, token, len(messages)) {
		return
	}
	result, ok := h.submit(w, r, a, token, messages, "")
	if ok {
		response.JSON(w, r, http.StatusAccepted, map[string]any{"items": result.Messages})
	}
}

type batchRequest[T any] struct {
	Atomic   *bool `json:"atomic"`
	Messages []T   `json:"messages"`
}

func (request *batchRequest[T]) valid(w http.ResponseWriter, r *http.Request) bool {
	if request.Atomic == nil || !*request.Atomic || len(request.Messages) == 0 || len(request.Messages) > ingest.MaxBatchMessages {
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "Batch requests require atomic=true and 1 to 500 messages", nil)
		return false
	}
	return true
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	token, _ := auth.APITokenFromContext(r.Context())
	item, err := h.writer.Status(r.Context(), token.ID, chi.URLParam(r, "id"))
	if err != nil {
		if errors.Is(err, ingest.ErrNotFound) {
			response.Error(w, r, http.StatusNotFound, "NOT_FOUND", "Message not found", nil)
			return
		}
		response.Error(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error", nil)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) submit(w http.ResponseWriter, r *http.Request, a *admission, token auth.TokenMetadata, inputs []ingest.MessageInput, headerKey string) (ingest.Result, bool) {
	defaultKey := token.DefaultRouteKey
	if h.v2 {
		defaultKey = strings.TrimSpace(defaultKey)
	}
	for i := range inputs {
		if h.v2 {
			inputs[i].RouteKey = strings.TrimSpace(inputs[i].RouteKey)
		}
		if inputs[i].RouteKey == "" {
			inputs[i].RouteKey = defaultKey
		}
	}
	resultCh := make(chan ingest.Result, 1)
	rawAlso := r.URL.Query().Get("also_apply_routes")
	also := false
	if !h.v2 && rawAlso != "" {
		parsed, rerr := strconv.ParseBool(rawAlso)
		if rerr != nil {
			response.Error(w, r, http.StatusBadRequest, "INVALID_QUERY", "Invalid also_apply_routes", nil)
			return ingest.Result{}, false
		}
		also = parsed
		for _, input := range inputs {
			if input.AlsoApplyRoutes != nil && *input.AlsoApplyRoutes != also {
				response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "also_apply_routes differs between query and body", nil)
				return ingest.Result{}, false
			}
		}
	}
	command := ingest.Command{Memory: a.Reservation, Auth: token, Inputs: inputs, Atomic: true, Options: ingest.Options{AlsoApplyRoutes: also}, RequestID: appmiddleware.RequestIDFromContext(r.Context()), CallerIP: auth.RequestClientIP(r), HeaderIdempotencyKey: strings.TrimSpace(headerKey), ResultCh: resultCh}
	if err := h.writer.Submit(command); err != nil {
		writeIngestError(w, r, err)
		return ingest.Result{}, false
	}
	a.submitted = true
	select {
	case result := <-resultCh:
		if result.Err != nil {
			writeIngestError(w, r, result.Err)
			return result, false
		}
		return result, true
	case <-r.Context().Done():
		return ingest.Result{}, false
	}
}
func (h *Handler) allow(w http.ResponseWriter, r *http.Request, token auth.TokenMetadata, cost int) bool {
	allowed, burstExceeded, remaining, retryAfter := h.limiter.Allow(token.ID, token.RatePerSecond, token.Burst, cost, h.clock.Now())
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(token.Burst))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(max(0, remaining)))
	if allowed {
		return true
	}
	if burstExceeded {
		response.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "Message count exceeds the API token burst limit", map[string]string{
			"reason": "burst_exceeded",
			"burst":  strconv.Itoa(token.Burst),
			"cost":   strconv.Itoa(cost),
		})
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	response.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "API token rate limit exceeded", nil)
	return false
}
func writeIngestError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ingest.ErrValidation):
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "Invalid message parameters", map[string]string{"message": err.Error()})
	case errors.Is(err, ingest.ErrDirectScope):
		response.Error(w, r, http.StatusForbidden, "DIRECT_CHANNEL_DENIED", "Direct delivery is not enabled for this token", map[string]string{"required_scope": "messages:send:direct"})
	case errors.Is(err, ingest.ErrRoutesAndDirectScope):
		response.Error(w, r, http.StatusForbidden, "DIRECT_CHANNEL_DENIED", "This token cannot apply routes with direct delivery. Use direct delivery alone or grant the required permission", map[string]string{"required_scope": "messages:send:routes-and-direct"})
	case errors.Is(err, ingest.ErrPermission):
		response.Error(w, r, http.StatusForbidden, "DIRECT_CHANNEL_DENIED", "Invalid or unauthorized channel ID. Use the short ID or system ID from Channels instead of the channel name", nil)
	case errors.Is(err, ingest.ErrChannelArchived):
		response.Error(w, r, http.StatusConflict, "CHANNEL_ARCHIVED", "The channel is archived", nil)
	case errors.Is(err, ingest.ErrDirectTemplate):
		response.Error(w, r, http.StatusUnprocessableEntity, "DIRECT_TEMPLATE_UNAVAILABLE", "No template available for this channel. Create or enable a template for its provider", nil)
	case errors.Is(err, ingest.ErrChannelDisabled):
		response.Error(w, r, http.StatusConflict, "CHANNEL_DISABLED", "The channel is disabled", nil)
	case errors.Is(err, ingest.ErrIdempotencyConflict):
		response.Error(w, r, http.StatusConflict, "IDEMPOTENCY_KEY_CONFLICT", "Idempotency key already used for a different request", nil)
	case errors.Is(err, ingest.ErrNoRoute):
		response.Error(w, r, http.StatusUnprocessableEntity, "NO_ROUTE_MATCHED", "No matching route", nil)
	case errors.Is(err, ingest.ErrTemplateRender):
		response.Error(w, r, http.StatusUnprocessableEntity, "TEMPLATE_RENDER_FAILED", "Template rendering failed. Check metadata variables", map[string]string{"message": err.Error()})
	case errors.Is(err, ingest.ErrDigestWindowClosed):
		response.Error(w, r, http.StatusConflict, "DIGEST_WINDOW_CLOSED", "Digest window closed", nil)
	case errors.Is(err, ingest.ErrMemoryLimit):
		response.Error(w, r, http.StatusRequestEntityTooLarge, "INGEST_MEMORY_LIMIT_EXCEEDED", "Request exceeds the ingest memory budget", nil)
	case errors.Is(err, ingest.ErrOverloaded), errors.Is(err, ingest.ErrClosed):
		w.Header().Set("Retry-After", "1")
		response.Error(w, r, http.StatusServiceUnavailable, "QUEUE_INGEST_OVERLOADED", "Ingest queue busy", nil)
	case errors.Is(err, ingest.ErrProtected):
		w.Header().Set("Retry-After", "1")
		response.Error(w, r, http.StatusServiceUnavailable, "INGEST_PROTECTED", "Ingestion temporarily unavailable", nil)
	default:
		response.Error(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "Internal server error", nil)
	}
}
func decode(w http.ResponseWriter, r *http.Request, destination any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(destination); err != nil {
		if memoryError(w, r, err) {
			return false
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Request body too large", nil)
		} else {
			response.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON request", nil)
		}
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		if memoryError(w, r, err) {
			return false
		}
		response.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "Invalid JSON request", nil)
		return false
	}
	return true
}

type bucket struct {
	tokens  float64
	updated time.Time
}
type tokenLimiter struct {
	mu    sync.Mutex
	items map[string]bucket
}

func newTokenLimiter() *tokenLimiter { return &tokenLimiter{items: map[string]bucket{}} }
func (l *tokenLimiter) Allow(id string, rate float64, burst, cost int, now time.Time) (allowed, burstExceeded bool, remaining, retryAfterSec int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	item, ok := l.items[id]
	if !ok {
		item = bucket{tokens: float64(burst), updated: now}
	} else {
		item.tokens = min(float64(burst), item.tokens+now.Sub(item.updated).Seconds()*rate)
		item.updated = now
	}
	if cost > burst {
		l.items[id] = item
		return false, true, int(math.Floor(item.tokens)), 0
	}
	if item.tokens < float64(cost) {
		l.items[id] = item
		wait := 1
		if rate > 0 {
			wait = max(1, int(math.Ceil((float64(cost)-item.tokens)/rate)))
		}
		return false, false, int(math.Floor(item.tokens)), wait
	}
	item.tokens -= float64(cost)
	l.items[id] = item
	return true, false, int(math.Floor(item.tokens)), 0
}

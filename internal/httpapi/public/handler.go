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
	r.Get("/push", h.simplePush)
	r.Post("/push", h.simplePush)
	r.With(h.auth.RequireAPIToken("messages:send")).Post("/messages", h.message)
	r.With(h.auth.RequireAPIToken("messages:send")).Post("/messages/batch", h.batch)
	r.With(h.auth.RequireAPIToken("messages:read:self")).Get("/messages/{id}", h.status)
	return r
}

func (h *Handler) simplePush(w http.ResponseWriter, r *http.Request) {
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
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "消息参数不合法", map[string]string{"message": "content 不能为空"})
		return
	}
	input := ingest.MessageInput{Title: values.Get("title"), Content: content[0], GroupKey: values.Get("group_key"), RouteKey: values.Get("route_key")}
	if !h.allow(w, r, token, 1) {
		return
	}
	result, ok := h.submit(w, r, token, []ingest.MessageInput{input}, "")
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
			response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "POST 简化推送参数必须放在表单中", nil)
			return nil, false
		}
		mediaType, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if parseErr != nil || mediaType != "application/x-www-form-urlencoded" {
			response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "POST 简化推送仅支持 application/x-www-form-urlencoded", nil)
			return nil, false
		}
		body, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(readErr, &tooLarge) {
				response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "请求体过大", nil)
			} else {
				response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "表单参数不合法", nil)
			}
			return nil, false
		}
		values, err = url.ParseQuery(string(body))
	}
	if err != nil {
		response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "简化推送参数不合法", nil)
		return nil, false
	}
	allowed := map[string]bool{"token": true, "title": true, "content": true, "group_key": true, "route_key": true}
	for key, items := range values {
		if !allowed[key] || len(items) != 1 {
			response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "简化推送包含未知或重复参数", nil)
			return nil, false
		}
	}
	return values, true
}

func (h *Handler) authenticateSimplePush(w http.ResponseWriter, r *http.Request, parameterToken string) (auth.TokenMetadata, bool) {
	ip := auth.RequestClientIP(r)
	if limited, retryAfter := h.auth.APITokenAuthRateLimited(ip); limited {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		response.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "认证失败次数过多，请稍后重试", nil)
		return auth.TokenMetadata{}, false
	}
	value := parameterToken
	authorization := r.Header.Get("Authorization")
	if authorization != "" {
		scheme, bearerToken, ok := strings.Cut(authorization, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || bearerToken == "" {
			h.auth.RecordAPITokenAuthFailure(ip)
			response.Error(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "API Token 无效", nil)
			return auth.TokenMetadata{}, false
		}
		if value != "" && value != bearerToken {
			response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Token 参数与 Authorization 不一致", nil)
			return auth.TokenMetadata{}, false
		}
		value = bearerToken
	}
	item, err := h.auth.AuthenticateAPIToken(r.Context(), value, "messages:send")
	if err != nil {
		if errors.Is(err, auth.ErrScope) {
			response.Error(w, r, http.StatusForbidden, "SCOPE_DENIED", "API Token 权限不足", nil)
		} else {
			h.auth.RecordAPITokenAuthFailure(ip)
			response.Error(w, r, http.StatusUnauthorized, "INVALID_TOKEN", "API Token 无效", nil)
		}
		return auth.TokenMetadata{}, false
	}
	return item, true
}

func (h *Handler) message(w http.ResponseWriter, r *http.Request) {
	input, ok := h.decodeMessage(w, r)
	if !ok {
		return
	}
	headerKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	bodyKey := strings.TrimSpace(input.IdempotencyKey)
	if headerKey != "" && bodyKey != "" && headerKey != bodyKey {
		response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "Idempotency-Key 请求头与请求体 idempotency_key 不一致", nil)
		return
	}
	token, _ := auth.APITokenFromContext(r.Context())
	if !h.allow(w, r, token, 1) {
		return
	}
	result, ok := h.submit(w, r, token, []ingest.MessageInput{input}, headerKey)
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
		response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "仅支持 application/json 或 text/plain", nil)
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
		response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "仅支持 application/json 或 text/plain", nil)
		return ingest.MessageInput{}, false
	}
}

func decodePlainTextMessage(w http.ResponseWriter, r *http.Request) (ingest.MessageInput, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		response.Error(w, r, http.StatusBadRequest, "INVALID_QUERY", "查询参数不合法", nil)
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
			response.Error(w, r, http.StatusBadRequest, "INVALID_QUERY", "纯文本消息包含未知或重复查询参数", nil)
			return ingest.MessageInput{}, false
		}
	}
	body, readErr := io.ReadAll(r.Body)
	if readErr != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(readErr, &tooLarge) {
			response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "请求体过大", nil)
		} else {
			response.Error(w, r, http.StatusBadRequest, "INVALID_BODY", "请求体读取失败", nil)
		}
		return ingest.MessageInput{}, false
	}
	content := string(body)
	if content == "" {
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "消息参数不合法", map[string]string{"message": "content 不能为空"})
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

func (h *Handler) batch(w http.ResponseWriter, r *http.Request) {
	if contentType := strings.TrimSpace(r.Header.Get("Content-Type")); contentType != "" {
		mediaType, _, err := mime.ParseMediaType(contentType)
		if err != nil || mediaType != "application/json" {
			response.Error(w, r, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "批量接口仅支持 application/json", nil)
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
	result, ok := h.submit(w, r, token, messages, "")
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
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "批量请求必须 atomic=true 且包含 1 到 500 条消息", nil)
		return false
	}
	return true
}

func (h *Handler) status(w http.ResponseWriter, r *http.Request) {
	token, _ := auth.APITokenFromContext(r.Context())
	item, err := h.writer.Status(r.Context(), token.ID, chi.URLParam(r, "id"))
	if err != nil {
		if errors.Is(err, ingest.ErrNotFound) {
			response.Error(w, r, http.StatusNotFound, "NOT_FOUND", "消息不存在", nil)
			return
		}
		response.Error(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "服务器内部错误", nil)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) submit(w http.ResponseWriter, r *http.Request, token auth.TokenMetadata, inputs []ingest.MessageInput, headerKey string) (ingest.Result, bool) {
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
			response.Error(w, r, http.StatusBadRequest, "INVALID_QUERY", "also_apply_routes 不合法", nil)
			return ingest.Result{}, false
		}
		also = parsed
		for _, input := range inputs {
			if input.AlsoApplyRoutes != nil && *input.AlsoApplyRoutes != also {
				response.Error(w, r, http.StatusBadRequest, "INVALID_PARAMS", "also_apply_routes 查询参数与请求体不一致", nil)
				return ingest.Result{}, false
			}
		}
	}
	command := ingest.Command{Auth: token, Inputs: inputs, Atomic: true, Options: ingest.Options{AlsoApplyRoutes: also}, RequestID: appmiddleware.RequestIDFromContext(r.Context()), CallerIP: auth.RequestClientIP(r), HeaderIdempotencyKey: strings.TrimSpace(headerKey), ResultCh: resultCh}
	if err := h.writer.Submit(command); err != nil {
		w.Header().Set("Retry-After", "1")
		response.Error(w, r, http.StatusServiceUnavailable, "QUEUE_INGEST_OVERLOADED", "接入队列繁忙", nil)
		return ingest.Result{}, false
	}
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
		response.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "请求消息数量超过 API Token 单次突发上限", map[string]string{
			"reason": "burst_exceeded",
			"burst":  strconv.Itoa(token.Burst),
			"cost":   strconv.Itoa(cost),
		})
		return false
	}
	w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	response.Error(w, r, http.StatusTooManyRequests, "RATE_LIMITED", "API Token 请求频率过高", nil)
	return false
}
func writeIngestError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ingest.ErrValidation):
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "消息参数不合法", map[string]string{"message": err.Error()})
	case errors.Is(err, ingest.ErrDirectScope):
		response.Error(w, r, http.StatusForbidden, "DIRECT_CHANNEL_DENIED", "当前令牌未开启直接投递权限", map[string]string{"required_scope": "messages:send:direct"})
	case errors.Is(err, ingest.ErrRoutesAndDirectScope):
		response.Error(w, r, http.StatusForbidden, "DIRECT_CHANNEL_DENIED", "当前令牌不允许直发时同时应用路由，请改为仅直发或开启对应权限", map[string]string{"required_scope": "messages:send:routes-and-direct"})
	case errors.Is(err, ingest.ErrPermission):
		response.Error(w, r, http.StatusForbidden, "DIRECT_CHANNEL_DENIED", "通道 ID 无效或不在允许列表中，请从通知通道复制短 ID 或系统 ID，勿填通道名称", nil)
	case errors.Is(err, ingest.ErrChannelArchived):
		response.Error(w, r, http.StatusConflict, "CHANNEL_ARCHIVED", "指定的通知通道已归档", nil)
	case errors.Is(err, ingest.ErrDirectTemplate):
		response.Error(w, r, http.StatusUnprocessableEntity, "DIRECT_TEMPLATE_UNAVAILABLE", "指定通道没有可用的消息模板，请为该服务提供方创建或启用模板", nil)
	case errors.Is(err, ingest.ErrChannelDisabled):
		response.Error(w, r, http.StatusConflict, "CHANNEL_DISABLED", "指定的通知通道已停用", nil)
	case errors.Is(err, ingest.ErrIdempotencyConflict):
		response.Error(w, r, http.StatusConflict, "IDEMPOTENCY_KEY_CONFLICT", "幂等键已用于不同请求", nil)
	case errors.Is(err, ingest.ErrNoRoute):
		response.Error(w, r, http.StatusUnprocessableEntity, "NO_ROUTE_MATCHED", "没有匹配路由", nil)
	case errors.Is(err, ingest.ErrTemplateRender):
		response.Error(w, r, http.StatusUnprocessableEntity, "TEMPLATE_RENDER_FAILED", "模板渲染失败，请检查 metadata 自定义变量", map[string]string{"message": err.Error()})
	case errors.Is(err, ingest.ErrDigestWindowClosed):
		response.Error(w, r, http.StatusConflict, "DIGEST_WINDOW_CLOSED", "摘要窗口已关闭", nil)
	case errors.Is(err, ingest.ErrProtected), errors.Is(err, ingest.ErrOverloaded), errors.Is(err, ingest.ErrClosed):
		w.Header().Set("Retry-After", "1")
		response.Error(w, r, http.StatusServiceUnavailable, "INGEST_PROTECTED", "接入暂不可用", nil)
	default:
		response.Error(w, r, http.StatusInternalServerError, "INTERNAL_ERROR", "服务器内部错误", nil)
	}
}
func decode(w http.ResponseWriter, r *http.Request, destination any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
	if err := decoder.Decode(destination); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			response.Error(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "请求体过大", nil)
		} else {
			response.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求 JSON 不合法", nil)
		}
		return false
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		response.Error(w, r, http.StatusBadRequest, "INVALID_JSON", "请求 JSON 不合法", nil)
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

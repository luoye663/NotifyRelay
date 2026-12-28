package admin

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/providers"
)

type channelRequest struct {
	AgentGroups     []string       `json:"agent_groups,omitempty"`
	ShortID         string         `json:"short_id,omitempty"`
	Name            string         `json:"name"`
	ProviderType    string         `json:"provider_type"`
	Config          map[string]any `json:"config"`
	RatePerSecond   *float64       `json:"rate_per_second,omitempty"`
	Burst           *int           `json:"burst,omitempty"`
	MaxConcurrency  *int           `json:"max_concurrency,omitempty"`
	TimeoutMS       *int           `json:"timeout_ms,omitempty"`
	MaxAttempts     *int           `json:"max_attempts,omitempty"`
	ClearSecretKeys []string       `json:"clear_secret_keys,omitempty"`
}

type channelUpdateRequest struct {
	AgentGroups     []string       `json:"agent_groups,omitempty"`
	ShortID         *string        `json:"short_id,omitempty"`
	Name            *string        `json:"name,omitempty"`
	ProviderType    *string        `json:"provider_type,omitempty"`
	Config          map[string]any `json:"config,omitempty"`
	RatePerSecond   *float64       `json:"rate_per_second,omitempty"`
	Burst           *int           `json:"burst,omitempty"`
	MaxConcurrency  *int           `json:"max_concurrency,omitempty"`
	TimeoutMS       *int           `json:"timeout_ms,omitempty"`
	MaxAttempts     *int           `json:"max_attempts,omitempty"`
	ClearSecretKeys []string       `json:"clear_secret_keys,omitempty"`
}

func (h *Handler) listChannels(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("view") == "summary" {
		items, err := h.channels.ListSummaries(r.Context())
		if err != nil {
			internalError(w, r)
			return
		}
		response.JSON(w, r, http.StatusOK, map[string]any{"items": items})
		return
	}
	items, err := h.channels.List(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) getChannel(w http.ResponseWriter, r *http.Request) {
	item, err := h.channels.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) createChannel(w http.ResponseWriter, r *http.Request) {
	var request channelRequest
	if !decode(w, r, &request) {
		return
	}
	item, err := h.channels.Create(r.Context(), channels.CreateInput{AgentGroups: request.AgentGroups, ShortID: request.ShortID, Name: request.Name, ProviderType: request.ProviderType, Config: request.Config, RatePerSecond: request.RatePerSecond, Burst: request.Burst, MaxConcurrency: request.MaxConcurrency, TimeoutMS: request.TimeoutMS, MaxAttempts: request.MaxAttempts}, h.channelActor(r))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusCreated, item)
}

func (h *Handler) updateChannel(w http.ResponseWriter, r *http.Request) {
	var request channelUpdateRequest
	if !decode(w, r, &request) {
		return
	}
	item, err := h.channels.Update(r.Context(), chi.URLParam(r, "id"), channels.UpdateInput{AgentGroups: request.AgentGroups, ShortID: request.ShortID, Name: request.Name, ProviderType: request.ProviderType, Config: request.Config, ClearSecretKeys: request.ClearSecretKeys, RatePerSecond: request.RatePerSecond, Burst: request.Burst, MaxConcurrency: request.MaxConcurrency, TimeoutMS: request.TimeoutMS, MaxAttempts: request.MaxAttempts}, h.channelActor(r))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) enableChannel(w http.ResponseWriter, r *http.Request) {
	h.channelAction(w, r, h.channels.Enable)
}
func (h *Handler) disableChannel(w http.ResponseWriter, r *http.Request) {
	var request struct {
		PendingPolicy string `json:"pending_policy"`
	}
	if !decode(w, r, &request) {
		return
	}
	result, err := h.channels.Disable(r.Context(), chi.URLParam(r, "id"), request.PendingPolicy, h.channelActor(r))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, result)
}
func (h *Handler) archiveChannel(w http.ResponseWriter, r *http.Request) {
	h.channelAction(w, r, h.channels.Archive)
}

func (h *Handler) channelAction(w http.ResponseWriter, r *http.Request, action func(context.Context, string, channels.Actor) error) {
	if err := action(r.Context(), chi.URLParam(r, "id"), h.channelActor(r)); err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"updated": true})
}

func (h *Handler) cloneChannel(w http.ResponseWriter, r *http.Request) {
	item, err := h.channels.Clone(r.Context(), chi.URLParam(r, "id"), h.channelActor(r))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusCreated, item)
}

func (h *Handler) testChannel(w http.ResponseWriter, r *http.Request) {
	deliveryID, err := h.channels.Test(r.Context(), chi.URLParam(r, "id"), h.channelActor(r))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusAccepted, map[string]string{"delivery_id": deliveryID, "status": "pending"})
}

func (h *Handler) channelHealth(w http.ResponseWriter, r *http.Request) {
	health, err := h.channels.Health(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, health)
}

func (h *Handler) channelQueueSummary(w http.ResponseWriter, r *http.Request) {
	item, err := h.channels.QueueSummary(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		h.channelError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) channelActor(r *http.Request) channels.Actor {
	session, client := currentSession(r), h.client(r)
	return channels.Actor{ID: session.UserID, RequestID: client.RequestID, IPAddress: client.IPAddress}
}

func (h *Handler) channelError(w http.ResponseWriter, r *http.Request, err error) {
	var fields providers.ValidationErrors
	switch {
	case errors.Is(err, channels.ErrShortIDInvalid):
		apiError(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "通道短 ID 仅支持 1–64 位英文字母、数字、横线和下划线")
	case errors.Is(err, channels.ErrVersionConflict):
		apiError(w, r, http.StatusConflict, "CHANNEL_VERSION_CONFLICT", "通道配置已变更，请刷新后重试")
	case errors.Is(err, channels.ErrShortIDTaken):
		apiError(w, r, http.StatusConflict, "CHANNEL_SHORT_ID_TAKEN", "此 ID 已被使用或保留，请更换通道短 ID")
	case errors.Is(err, channels.ErrUnpaired):
		apiError(w, r, http.StatusConflict, "DEVICE_UNPAIRED", "请先在「管理设备」中完成扫码配对")
	case errors.Is(err, channels.ErrNotFound):
		apiError(w, r, http.StatusNotFound, "NOT_FOUND", "通道不存在")
	case errors.Is(err, channels.ErrArchived):
		apiError(w, r, http.StatusConflict, "CHANNEL_ARCHIVED", "归档通道不允许此操作")
	case errors.Is(err, channels.ErrProviderImmutable):
		apiError(w, r, http.StatusConflict, "PROVIDER_TYPE_IMMUTABLE", "Provider 类型创建后不可修改")
	case errors.Is(err, channels.ErrInvalid):
		apiError(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "通道字段不合法")
	case errors.As(err, &fields):
		response.Error(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "Provider 配置不合法", fields)
	default:
		internalError(w, r)
	}
}

package admin

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/push"
)

func (h *Handler) device(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, id, action := r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, "action")
	actor := h.channelActor(r)
	var data any
	var err error
	switch action {
	case "":
		data, err = h.push.Status(ctx, id)
	case "pair", "routes":
		if !h.requireReauth(w, r) {
			return
		}
		if action == "routes" {
			data, err = h.push.UpdateCode(ctx, id, actor)
		} else {
			var pair push.Pairing
			pair, err = h.push.Pair(ctx, id, actor)
			data = pair
			if pair.Version == 4 {
				// 线路和指纹由授权目录提供，配对码只携带发现节点所需的字段。
				data = map[string]any{"version": pair.Version, "master_url": "https://" + r.Host, "device_id": pair.DeviceID, "secret": pair.Secret, "expires_at": pair.Expires}
			}
		}
	case "revoke", "cancel", "disconnect":
		if action == "revoke" {
			if !h.requireReauth(w, r) {
				return
			}
			if err = h.channels.RevokeDevice(ctx, id, actor); err != nil {
				h.channelError(w, r, err)
				return
			}
		} else {
			err = h.push.Manage(ctx, id, action, actor)
		}
		data = map[string]bool{"updated": true}
	default:
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "ACTION_NOT_FOUND", "Operation not found")
		return
	}
	if errors.Is(err, push.ErrState) {
		apiError(w, r, http.StatusConflict, "DEVICE_CONFLICT", "Push is disabled or the device state changed. Refresh and try again")
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, data)
}

func (h *Handler) devices(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	items, err := h.push.Devices(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	tcp, ws := h.push.Listening()
	if h.agents != nil {
		tcp, ws = h.agents.Listening()
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"items": items, "tcp_listening": tcp, "ws_listening": ws})
}

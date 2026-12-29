package admin

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/queue"
)

func (h *Handler) listDeliveries(w http.ResponseWriter, r *http.Request)  { h.deliveryList(w, r, false) }
func (h *Handler) listDeadLetters(w http.ResponseWriter, r *http.Request) { h.deliveryList(w, r, true) }
func (h *Handler) deliveryList(w http.ResponseWriter, r *http.Request, dead bool) {
	limit, err := queryLimit(r)
	if err != nil {
		deliveryError(w, r, queue.ErrInvalid)
		return
	}
	cursor, err := management.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		deliveryError(w, r, queue.ErrInvalid)
		return
	}
	from, err := queryInt64(r, "from_ms")
	if err != nil {
		deliveryError(w, r, queue.ErrInvalid)
		return
	}
	to, err := queryInt64(r, "to_ms")
	if err != nil {
		deliveryError(w, r, queue.ErrInvalid)
		return
	}
	q := r.URL.Query()
	items, err := h.queue.List(r.Context(), queue.ListOptions{Dead: dead, Cursor: cursor, Limit: limit, Status: q.Get("status"), Channel: q.Get("channel"), Provider: q.Get("provider"), MessageID: q.Get("message_id"), FromMS: from, ToMS: to})
	if err != nil {
		deliveryError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, items)
}
func (h *Handler) getDelivery(w http.ResponseWriter, r *http.Request) {
	item, err := h.queue.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		deliveryError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}
func (h *Handler) retryDelivery(w http.ResponseWriter, r *http.Request) {
	if err := h.queue.RetryNow(r.Context(), chi.URLParam(r, "id"), h.queueActor(r)); err != nil {
		deliveryError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"queued": true})
}
func (h *Handler) replayDelivery(w http.ResponseWriter, r *http.Request) {
	id, err := h.queue.Replay(r.Context(), chi.URLParam(r, "id"), h.queueActor(r))
	if err != nil {
		deliveryError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusCreated, map[string]string{"delivery_id": id})
}
func (h *Handler) cancelDelivery(w http.ResponseWriter, r *http.Request) {
	if err := h.queue.Cancel(r.Context(), chi.URLParam(r, "id"), h.queueActor(r)); err != nil {
		deliveryError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"cancelled": true})
}
func (h *Handler) replayDeadBatch(w http.ResponseWriter, r *http.Request) { h.deadBatch(w, r, true) }
func (h *Handler) cancelDeadBatch(w http.ResponseWriter, r *http.Request) { h.deadBatch(w, r, false) }
func (h *Handler) deadBatch(w http.ResponseWriter, r *http.Request, replay bool) {
	var request struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &request) {
		return
	}
	ids, err := h.queue.Batch(r.Context(), request.IDs, replay, h.queueActor(r))
	if err != nil {
		deliveryError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"delivery_ids": ids, "count": len(request.IDs)})
}
func (h *Handler) queueActor(r *http.Request) queue.Actor {
	session := currentSession(r)
	client := h.client(r)
	return queue.Actor{ID: session.UserID, RequestID: client.RequestID, IPAddress: client.IPAddress}
}
func deliveryError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, queue.ErrNotFound):
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "DELIVERY_NOT_FOUND", "Delivery not found")
	case errors.Is(err, queue.ErrConflict):
		apiError(w, r, http.StatusConflict, "DELIVERY_STATE_CONFLICT", "Operation not allowed in the current delivery state")
	case errors.Is(err, queue.ErrInvalid):
		apiErrorReason(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "DELIVERY_INPUT_INVALID", "Invalid delivery parameters")
	default:
		internalError(w, r)
	}
}

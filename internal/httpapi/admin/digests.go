package admin

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
)

func (h *Handler) listDigestBuckets(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := h.digests.List(r.Context(), r.URL.Query().Get("status"), limit)
	if err != nil {
		digestError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]any{"items": items})
}

func (h *Handler) getDigestBucket(w http.ResponseWriter, r *http.Request) {
	item, err := h.digests.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		digestError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) closeDigestBucket(w http.ResponseWriter, r *http.Request) {
	if err := h.digests.Close(r.Context(), chi.URLParam(r, "id"), h.digestActor(r)); err != nil {
		digestError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"due": true})
}

func (h *Handler) retryDigestBucket(w http.ResponseWriter, r *http.Request) {
	if err := h.digests.Retry(r.Context(), chi.URLParam(r, "id"), h.digestActor(r)); err != nil {
		digestError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"queued": true})
}

func (h *Handler) digestDashboard(w http.ResponseWriter, r *http.Request) {
	item, err := h.digests.Dashboard(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}

func (h *Handler) digestActor(r *http.Request) digest.Actor {
	session := currentSession(r)
	client := h.client(r)
	return digest.Actor{ID: session.UserID, RequestID: client.RequestID, IPAddress: client.IPAddress}
}

func digestError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, digest.ErrNotFound):
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "DIGEST_NOT_FOUND", "Digest bucket not found")
	case errors.Is(err, digest.ErrConflict):
		apiError(w, r, http.StatusConflict, "DIGEST_STATE_CONFLICT", "Operation not allowed in the current digest bucket state")
	case errors.Is(err, digest.ErrInvalid):
		apiErrorReason(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "DIGEST_QUERY_INVALID", "Invalid digest query parameters")
	default:
		internalError(w, r)
	}
}

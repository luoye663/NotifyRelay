package admin

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/routing"
)

func (h *Handler) listRoutes(w http.ResponseWriter, r *http.Request) {
	set, err := h.routes.LoadSet(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, struct {
		routing.Set
		Revision int64 `json:"revision"`
	}{set, h.routes.Revision()})
}
func (h *Handler) getRoute(w http.ResponseWriter, r *http.Request) {
	item, err := h.routes.Get(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, routing.ErrNotFound) {
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "ROUTE_NOT_FOUND", "Route not found")
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}
func (h *Handler) createRoute(w http.ResponseWriter, r *http.Request) {
	var input routing.Rule
	if !decode(w, r, &input) {
		return
	}
	item, err := h.routes.Create(r.Context(), input, h.routeActor(r))
	if err != nil {
		routeError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusCreated, item)
}
func (h *Handler) updateRoute(w http.ResponseWriter, r *http.Request) {
	var input routing.Rule
	if !decode(w, r, &input) {
		return
	}
	item, err := h.routes.Update(r.Context(), chi.URLParam(r, "id"), input, h.routeActor(r))
	if err != nil {
		routeError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, item)
}
func (h *Handler) deleteRoute(w http.ResponseWriter, r *http.Request) {
	if err := h.routes.Delete(r.Context(), chi.URLParam(r, "id"), h.routeActor(r)); err != nil {
		routeError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"deleted": true})
}
func (h *Handler) reorderRoutes(w http.ResponseWriter, r *http.Request) {
	var request struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &request) {
		return
	}
	if err := h.routes.Reorder(r.Context(), request.IDs, h.routeActor(r)); err != nil {
		routeError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, map[string]bool{"reordered": true})
}
func (h *Handler) testRouteMatch(w http.ResponseWriter, r *http.Request) {
	var message routing.Message
	if !decode(w, r, &message) {
		return
	}
	if message.Metadata == nil {
		message.Metadata = map[string]any{}
	}
	result := h.routes.Test(message)
	if err := h.auth.RecordAdminAudit(r.Context(), currentSession(r), "route.test_match", "route", "preview", h.client(r), nil); err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, http.StatusOK, result)
}
func (h *Handler) previewRoute(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Rule    routing.Rule    `json:"rule"`
		Message routing.Message `json:"message"`
	}
	if !decode(w, r, &request) {
		return
	}
	result, err := routing.Preview(request.Rule, request.Message)
	if err != nil {
		routeError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, result)
}
func (h *Handler) previewRouteSet(w http.ResponseWriter, r *http.Request) {
	var request struct {
		routing.Set
		Message *routing.Message `json:"message"`
	}
	if !decode(w, r, &request) {
		return
	}
	if request.Message == nil {
		routeError(w, r, routing.ErrInvalid)
		return
	}
	result, err := h.routes.PreviewSet(r.Context(), request.Set, *request.Message)
	if err != nil {
		routeError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, result)
}
func (h *Handler) applyRouteSet(w http.ResponseWriter, r *http.Request) {
	var set routing.Set
	if !decode(w, r, &set) {
		return
	}
	saved, err := h.routes.ApplySet(r.Context(), set, h.routeActor(r))
	if err != nil {
		routeError(w, r, err)
		return
	}
	response.JSON(w, r, http.StatusOK, saved)
}
func (h *Handler) routeActor(r *http.Request) routing.Actor {
	session := currentSession(r)
	client := h.client(r)
	return routing.Actor{ID: session.UserID, RequestID: client.RequestID, IPAddress: client.IPAddress}
}
func routeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, routing.ErrSetConflict) {
		apiError(w, r, http.StatusConflict, "ROUTE_VERSION_CONFLICT", "Route configuration changed. Reload before editing")
		return
	}
	if errors.Is(err, routing.ErrNotFound) {
		apiErrorReason(w, r, http.StatusNotFound, "NOT_FOUND", "ROUTE_NOT_FOUND", "Route not found")
		return
	}
	if errors.Is(err, routing.ErrInvalid) {
		var issue *routing.RuleError
		if errors.As(err, &issue) {
			response.WriteError(w, r, http.StatusUnprocessableEntity, response.ErrorBody{Code: "VALIDATION_FAILED", Reason: "ROUTE_RULE_INVALID", Params: map[string]string{"index": strconv.Itoa(issue.Index + 1), "max": strconv.Itoa(routing.MaxEnabledRules)}, Message: fmt.Sprintf("Invalid rule %d. Check conditions, channels and templates. At most %d rules may be enabled", issue.Index+1, routing.MaxEnabledRules), Details: map[string]string{"rule_index": strconv.Itoa(issue.Index)}})
			return
		}
		apiErrorReason(w, r, http.StatusUnprocessableEntity, "VALIDATION_FAILED", "ROUTE_INVALID", "Invalid routing rule")
		return
	}
	if errors.Is(err, routing.ErrInUse) {
		apiError(w, r, http.StatusConflict, "ROUTE_IN_USE", "Routes with digest history cannot be deleted")
		return
	}
	internalError(w, r)
}

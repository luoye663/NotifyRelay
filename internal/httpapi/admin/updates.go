package admin

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/update"
)

type updateRequest struct {
	Target string `json:"target_version"`
	Task   string `json:"task_id"`
}

func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	response.JSON(w, r, http.StatusOK, h.updates.Status())
}

func (h *Handler) authorizeUpdate(w http.ResponseWriter, r *http.Request, id, action string) (updateRequest, bool) {
	var req updateRequest
	if action != "restart" && action != "download" && action != "cancel" {
		apiErrorReason(w, r, 404, "NOT_FOUND", "UPDATE_ACTION_NOT_FOUND", "Unknown update action")
		return req, false
	}
	if !decode(w, r, &req) {
		return req, false
	}
	if !update.Stable(req.Target) || len(req.Task) > 128 {
		apiError(w, r, 422, "INVALID_UPDATE", "Invalid update parameters")
		return req, false
	}
	if action == "download" {
		req.Task = ""
	}
	if action == "restart" && !h.requireReauth(w, r) {
		return req, false
	}
	// 重启可能立即结束进程，先持久化管理员请求，结果由各实例的切换日志记录。
	if e := h.auth.RecordAdminAudit(r.Context(), currentSession(r), "update.request."+action, "instance", id, h.client(r), map[string]any{"version": req.Target, "task": req.Task}); e != nil {
		internalError(w, r)
		return req, false
	}
	return req, true
}

func (h *Handler) changeUpdate(w http.ResponseWriter, r *http.Request) {
	action := chi.URLParam(r, "action")
	proxy := ""
	if h.agents != nil {
		proxy = h.agents.GlobalProxy()
	}
	if action == "check" {
		_ = h.updates.Check(r.Context(), proxy, true, 0)
		h.updateStatus(w, r)
		return
	}
	req, ok := h.authorizeUpdate(w, r, "master", action)
	if !ok {
		return
	}
	if action == "download" && req.Target != h.updates.Status().Latest {
		apiError(w, r, 409, "UPDATE_CHANGED", "Check for updates again")
		return
	}
	if e := h.updates.Action(action, req.Target, req.Task, proxy); e != nil {
		apiError(w, r, 409, "UPDATE_CONFLICT", e.Error())
		return
	}
	h.updateStatus(w, r)
}

func (h *Handler) agentUpdate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id, action := chi.URLParam(r, "id"), chi.URLParam(r, "action")
	status, e := h.agents.UpdateStatus(id)
	if e != nil {
		apiError(w, r, 409, "AGENT_UNAVAILABLE", e.Error())
		return
	}
	if r.Method == http.MethodGet {
		response.JSON(w, r, 200, status)
		return
	}
	req, ok := h.authorizeUpdate(w, r, id, action)
	if !ok {
		return
	}
	if e = h.agents.Update(id, action, req.Target, req.Task); e != nil {
		apiError(w, r, 409, "UPDATE_CONFLICT", e.Error())
		return
	}
	response.JSON(w, r, 202, status)
}

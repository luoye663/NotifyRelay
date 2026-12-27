package admin

import (
	"net/http"

	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
)

func (h *Handler) listAgents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	item, err := h.agents.Overview(r.Context())
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, 200, item)
}

func (h *Handler) changeAgent(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var c agent.Change
	if !decode(w, r, &c) {
		return
	}
	out, err := h.agents.Change(r.Context(), c, h.channelActor(r))
	if err != nil {
		apiError(w, r, 422, "AGENT_INVALID", "请检查节点名称、能力、地址和分组，名称须唯一且只能删除空组")
		return
	}
	response.JSON(w, r, 200, out)
}

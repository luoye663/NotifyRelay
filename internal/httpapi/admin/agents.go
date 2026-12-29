package admin

import (
	"errors"
	"net/http"

	"github.com/luoye663/NotifyRelay/internal/agent"
	"github.com/luoye663/NotifyRelay/internal/httpapi/response"
	"github.com/luoye663/NotifyRelay/internal/push"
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
	if errors.Is(err, push.ErrListen) {
		apiError(w, r, 422, "PUSH_LISTEN_FAILED", "Embedded agent could not start listening. Check whether the TCP and WSS ports are in use")
		return
	}
	if err != nil {
		apiError(w, r, 422, "AGENT_INVALID", "Check the agent name, capabilities, address and group. Names must be unique. Only empty groups can be deleted")
		return
	}
	response.JSON(w, r, 200, out)
}

func (h *Handler) agentPerformance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	out, err := h.agents.Performance(r.Context(), r.URL.Query().Get("channel_id"))
	if errors.Is(err, agent.ErrInput) {
		apiError(w, r, 422, "AGENT_CHANNEL_INVALID", "Select an external delivery channel")
		return
	}
	if err != nil {
		internalError(w, r)
		return
	}
	response.JSON(w, r, 200, out)
}

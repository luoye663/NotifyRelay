package agent

import (
	"encoding/json"
	"net/http"

	"github.com/luoye663/NotifyRelay/internal/push/wire"
)

func (h *Hub) Directory(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if h.push == nil {
		http.NotFound(w, r)
		return
	}
	id, key, ok := h.push.DirectoryChannel(r)
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	rows, err := h.db.Read.QueryContext(r.Context(), `SELECT n.config,g.name,n.spki FROM agents n JOIN agent_groups g ON n.group_id=g.id JOIN channels c ON c.id=? WHERE (n.auth_public_key IS NOT NULL OR n.embedded_enabled=1) AND c.archived_at_ms IS NULL AND g.id IN (SELECT value FROM `+h.db.JSONEach()+`(c.agent_groups)) ORDER BY n.name`, id)
	if err != nil {
		http.Error(w, "unavailable", 503)
		return
	}
	defer rows.Close()
	result := []wire.Node{}
	for rows.Next() {
		var raw, group, pin string
		var n Node
		if rows.Scan(&raw, &group, &pin) != nil || json.Unmarshal([]byte(raw), &n) != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		if !n.Push || n.Draining {
			continue
		}
		v := n.Routes()
		item := wire.Node{ID: n.ID, Name: n.Name, Group: group, GroupID: n.GroupID, Priority: n.Priority, Mode: v.Mode, Address: v.Address, WSSURL: v.WSSURL, MaxHeartbeat: v.MaxHeartbeat, ServerSPKI: pin}
		if !v.WS() {
			item.MaxHeartbeat = 1200
		}
		h.mu.Lock()
		item.InnerTLS = n.phoneTLS(h.pushInner)
		if p := h.peers[n.ID]; p != nil {
			item.Online = h.pushEnabled && p.pushReady && p.Err() == nil
			item.RTT = p.rtt.Load()
		}
		h.mu.Unlock()
		result = append(result, item)
	}
	if rows.Err() != nil {
		http.Error(w, "unavailable", 503)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	body, err := json.Marshal(map[string]any{"nodes": result})
	if err != nil {
		http.Error(w, "unavailable", 503)
		return
	}
	w.Header().Set("X-Directory-Proof", wire.DirectoryProof(key, r.Header.Get("X-Device-ID"), r.Header.Get("X-Directory-Nonce"), body))
	w.Write(body)
}
